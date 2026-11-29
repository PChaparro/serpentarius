package implementations

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/PChaparro/serpentarius/internal/modules/pdf/domain/dto"
	"github.com/PChaparro/serpentarius/internal/modules/pdf/infrastructure/implementations/rodpool"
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
	concurrency int
	itemTimeout time.Duration
}

// renderPDFArgs holds the inputs for rendering every item of one request.
type renderPDFArgs struct {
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
	Item      dto.PDFItem
	ItemIndex int
	Directory string
}

// renderItem renders one item to a PDF file and returns its path.
func (r *pdfRenderer) renderItem(args renderItemArgs) (string, error) {
	itemCtx, cancel := context.WithTimeout(args.Context, r.itemTimeout)
	defer cancel()

	lease, err := r.pool.Acquire(itemCtx)
	if err != nil {
		return "", fmt.Errorf("error acquiring page for item %d: %w", args.ItemIndex, err)
	}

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

	path := filepath.Join(args.Directory, fmt.Sprintf("item_%02d_%s.pdf", args.ItemIndex, xid.New().String()))
	file, err := os.Create(path)
	if err != nil {
		reason = "create item file"
		return "", fmt.Errorf("error creating item %d PDF file: %w", args.ItemIndex, err)
	}

	if _, err := io.Copy(file, stream); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		reason = "write item file"
		return "", fmt.Errorf("error writing item %d PDF file: %w", args.ItemIndex, err)
	}

	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		reason = "close item file"
		return "", fmt.Errorf("error closing item %d PDF file: %w", args.ItemIndex, err)
	}

	healthy = true
	return path, nil
}

// waitForPageAssets waits for fonts and images after the document load event.
func waitForPageAssets(page *rod.Page) error {
	_, err := page.Eval(waitForPageAssetsScript)
	return err
}
