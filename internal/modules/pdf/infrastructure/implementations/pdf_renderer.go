package implementations

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/PChaparro/serpentarius/internal/modules/pdf/domain/dto"
	"github.com/PChaparro/serpentarius/internal/modules/pdf/infrastructure/implementations/rodpool"
	sharedErrors "github.com/PChaparro/serpentarius/internal/modules/shared/domain/errors"
	sharedUtilities "github.com/PChaparro/serpentarius/internal/modules/shared/utilities"
	"github.com/go-rod/rod"
	"github.com/rs/xid"
)

// waitForPageAssetsScript forces lazy images to load and waits for fonts and images.
const waitForPageAssetsScript = `async () => {
	await document.fonts.ready;
	const images = Array.from(document.images);
	for (const image of images) {
		image.loading = "eager";
	}
	await Promise.allSettled(images.map(image => {
		if (image.complete) {
			return Promise.resolve();
		}
		return new Promise(resolve => {
			image.addEventListener("load", resolve, { once: true });
			image.addEventListener("error", resolve, { once: true });
		});
	}));
}`

// pdfRenderer renders request items to PDF files with a fixed number of workers.
type pdfRenderer struct {
	pool        *rodpool.Pool
	metrics     *pdfMetrics
	concurrency int
	itemTimeout time.Duration
}

// renderPDFArgs holds the inputs for rendering every item of one request.
type renderPDFArgs struct {
	RequestID string
	Request   *dto.PDFGenerationDTO
	Directory string
}

// render renders all items into Directory and returns their paths in request order.
func (r *pdfRenderer) render(args renderPDFArgs) ([]string, error) {
	itemCount := len(args.Request.Items)
	paths := make([]string, itemCount)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var (
		firstErr error
		errMu    sync.Mutex
	)
	fail := func(err error) {
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
			cancel()
		}
		errMu.Unlock()
	}

	jobs := make(chan int)
	workers := max(1, min(r.concurrency, itemCount))

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				if ctx.Err() != nil {
					continue
				}

				path, err := r.renderItem(renderItemArgs{
					Context:   ctx,
					RequestID: args.RequestID,
					Item:      args.Request.Items[index],
					ItemIndex: index,
					Directory: args.Directory,
				})
				if err != nil {
					fail(err)
					continue
				}

				paths[index] = path
			}
		}()
	}

producer:
	for index := range itemCount {
		select {
		case jobs <- index:
		case <-ctx.Done():
			break producer
		}
	}
	close(jobs)
	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	return paths, nil
}

// renderItemArgs holds the inputs for rendering one item.
type renderItemArgs struct {
	Context   context.Context
	RequestID string
	Item      dto.PDFItem
	ItemIndex int
	Directory string
}

// renderItem renders one item to a PDF file and returns its path.
func (r *pdfRenderer) renderItem(args renderItemArgs) (path string, err error) {
	started := time.Now()

	itemCtx, cancel := context.WithTimeout(args.Context, r.itemTimeout)
	defer cancel()

	// Runs after the metrics and lease defers so they observe the raw failure.
	defer func() {
		if err == nil {
			return
		}

		err = asRenderDomainError(renderErrorArgs{
			Err:       err,
			Context:   itemCtx,
			ItemIndex: args.ItemIndex,
		})
	}()

	r.metrics.startRender()

	var (
		targetID string
		pdfBytes int64
		poolWait int64
		leased   bool
	)

	defer func() {
		duration := time.Since(started).Milliseconds()

		if leased && itemCtx.Err() == context.DeadlineExceeded {
			r.metrics.addRenderTimeout()
		}

		r.metrics.finishRender(finishRenderArgs{
			DurationMS: duration,
			Healthy:    err == nil,
		})

		if err != nil {
			return
		}

		sharedUtilities.GetLogger().WithFields(map[string]any{
			"request_id":     args.RequestID,
			"item_index":     args.ItemIndex,
			"page_target_id": targetID,
			"pool_wait_ms":   poolWait,
			"duration_ms":    duration,
			"pdf_bytes":      pdfBytes,
		}).Info("pdf_item_rendered")
	}()

	waitStarted := time.Now()
	lease, err := r.pool.Acquire(itemCtx)
	poolWait = time.Since(waitStarted).Milliseconds()
	r.metrics.observePoolWait(poolWait)
	if err != nil {
		return "", fmt.Errorf("error acquiring page for item %d: %w", args.ItemIndex, err)
	}

	leased = true
	targetID = string(lease.Page.TargetID)
	healthy := false
	reason := "render failed"
	defer func() {
		lease.Release(rodpool.ReleaseArgs{
			Healthy: healthy,
			Reason:  reason,
		})
	}()

	page := lease.Page.Context(itemCtx)
	if err := page.SetDocumentContent(args.Item.BodyHTML); err != nil {
		reason = "set document content"
		return "", fmt.Errorf("error setting document content for item %d: %w", args.ItemIndex, err)
	}

	if err := page.WaitLoad(); err != nil {
		reason = "wait load"
		return "", fmt.Errorf("error waiting for item %d to load: %w", args.ItemIndex, err)
	}

	if err := waitForPageAssets(page); err != nil {
		reason = "wait assets"
		return "", fmt.Errorf("error waiting for item %d assets: %w", args.ItemIndex, err)
	}

	stream, err := page.PDF(buildPDFOptions(args.Item.Config))
	if err != nil {
		reason = "print to PDF"
		return "", fmt.Errorf("error rendering item %d to PDF: %w", args.ItemIndex, err)
	}
	defer func() {
		_ = stream.Close()
	}()

	itemPath := filepath.Join(args.Directory, fmt.Sprintf("item_%02d_%s.pdf", args.ItemIndex, xid.New().String()))
	file, err := os.Create(itemPath)
	if err != nil {
		reason = "create item file"
		return "", fmt.Errorf("error creating item %d PDF file: %w", args.ItemIndex, err)
	}

	written, err := io.Copy(file, stream)
	if err != nil {
		_ = file.Close()
		_ = os.Remove(itemPath)
		reason = "write item file"
		return "", fmt.Errorf("error writing item %d PDF file: %w", args.ItemIndex, err)
	}
	pdfBytes = written

	if err := file.Close(); err != nil {
		_ = os.Remove(itemPath)
		reason = "close item file"
		return "", fmt.Errorf("error closing item %d PDF file: %w", args.ItemIndex, err)
	}

	healthy = true
	return itemPath, nil
}

// renderErrorArgs holds the inputs for converting a render failure into a domain error.
type renderErrorArgs struct {
	Err       error
	Context   context.Context
	ItemIndex int
}

// asRenderDomainError converts render and pool failures into errors the HTTP layer maps.
func asRenderDomainError(args renderErrorArgs) error {
	var domainErr sharedErrors.DomainError
	if errors.As(args.Err, &domainErr) {
		return args.Err
	}

	code := sharedErrors.PDFRenderFailedErrorCode
	message := "The PDF could not be rendered"

	switch {
	case errors.Is(args.Err, rodpool.ErrQueueFull):
		code = sharedErrors.PDFPoolQueueFullErrorCode
		message = "The PDF render queue is full"
	case errors.Is(args.Err, rodpool.ErrAcquireTimeout):
		code = sharedErrors.PDFPoolAcquireTimeoutErrorCode
		message = "No PDF renderer became available in time"
	case args.Context != nil && args.Context.Err() == context.DeadlineExceeded:
		code = sharedErrors.PDFRenderTimeoutErrorCode
		message = "The PDF render exceeded its time limit"
	case errors.Is(args.Err, rodpool.ErrPoolClosed):
		code = sharedErrors.PDFBrowserUnavailableErrorCode
		message = "PDF rendering is unavailable"
	}

	return sharedErrors.NewGenericDomainError(sharedErrors.CreateDomainErrorArguments{
		Code:     &code,
		Message:  message,
		Metadata: map[string]any{"item_index": args.ItemIndex},
	})
}

// waitForPageAssets waits for fonts and images after the document load event.
func waitForPageAssets(page *rod.Page) error {
	_, err := page.Eval(waitForPageAssetsScript)
	return err
}
