package implementations

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/PChaparro/serpentarius/internal/modules/pdf/domain/definitions"
	"github.com/PChaparro/serpentarius/internal/modules/pdf/infrastructure/implementations/rodpool"
	sharedInfrastructure "github.com/PChaparro/serpentarius/internal/modules/shared/infrastructure"
	sharedUtilities "github.com/PChaparro/serpentarius/internal/modules/shared/utilities"
)

// minWarmBrowsers keeps one empty browser ready to avoid cold-start latency.
const minWarmBrowsers = 1

// poolCloseTimeout bounds how long a browser or page close may hang before the
// launcher is killed.
const poolCloseTimeout = 5 * time.Second

// PDFGeneratorRod renders request items with the rod page pool and finalizes
// them with pdfcpu.
type PDFGeneratorRod struct {
	pool            *rodpool.Pool
	renderer        *pdfRenderer
	merger          *pdfMerger
	metrics         *pdfMetrics
	tempDir         string
	mode            sharedInfrastructure.PDFSingleItemMode
	metricsInterval time.Duration
	metricsStop     chan struct{}
	metricsDone     chan struct{}
	metricsStopOnce sync.Once
}

var (
	pdfGeneratorInstance definitions.PDFGenerator
	pdfGeneratorOnce     sync.Once
)

// NewPDFGeneratorRod builds a PDF generator with its own page pool.
func NewPDFGeneratorRod() (*PDFGeneratorRod, error) {
	env := sharedInfrastructure.GetEnvironment()
	sizing := env.PDFPoolSizing()

	pool, err := rodpool.New(rodpool.Config{
		ChromiumBinaryPath: env.ChromiumBinaryPath,
		Sandbox:            env.ChromiumSandbox,
		Browsers:           sizing.Browsers,
		TabsPerBrowser:     sizing.TabsPerBrowser,
		MinBrowsers:        minWarmBrowsers,
		QueueMax:           env.EffectivePDFPoolQueueWaiters(),
		AcquireTimeout:     time.Duration(env.PDFAcquireTimeoutSeconds) * time.Second,
		PageIdleTimeout:    time.Duration(env.MaxChromiumTabIdleSeconds) * time.Second,
		BrowserIdleTimeout: time.Duration(env.MaxChromiumBrowserIdleSeconds) * time.Second,
		CloseTimeout:       poolCloseTimeout,
		PageMaxRenders:     env.MaxPDFPageRenders,
		PageMaxAge:         time.Duration(env.MaxPDFPageAgeSeconds) * time.Second,
		BrowserMaxRenders:  env.MaxPDFBrowserRenders,
		BrowserMaxAge:      time.Duration(env.MaxPDFBrowserAgeSeconds) * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("error creating PDF pool: %w", err)
	}

	metrics := &pdfMetrics{}
	generator := &PDFGeneratorRod{
		pool: pool,
		renderer: &pdfRenderer{
			pool:        pool,
			metrics:     metrics,
			concurrency: env.EffectivePDFItemConcurrencyPerRequest(),
			itemTimeout: time.Duration(env.PDFItemTimeoutSeconds) * time.Second,
		},
		merger:          &pdfMerger{},
		metrics:         metrics,
		tempDir:         env.PDFTempDir,
		mode:            env.PDFSingleItemMode,
		metricsInterval: time.Duration(env.PDFMetricsIntervalSeconds) * time.Second,
	}
	generator.startMetrics()

	return generator, nil
}

// GetPDFGeneratorRod returns the shared PDF generator, creating it on first use.
func GetPDFGeneratorRod() definitions.PDFGenerator {
	pdfGeneratorOnce.Do(func() {
		if pdfGeneratorInstance == nil {
			generator, err := NewPDFGeneratorRod()
			if err != nil {
				panic(fmt.Sprintf("failed to initialize PDF generator: %v", err))
			}

			pdfGeneratorInstance = generator
		}
	})

	return pdfGeneratorInstance
}

// SetPDFGeneratorForTesting replaces the singleton with a test double (must be called before GetPDFGeneratorRod).
func SetPDFGeneratorForTesting(generator definitions.PDFGenerator) {
	pdfGeneratorInstance = generator
}

// GeneratePDF renders every item, finalizes the document and returns its stream.
func (g *PDFGeneratorRod) GeneratePDF(args definitions.GeneratePDFArgs) (result definitions.GeneratePDFResult, err error) {
	startedAt := time.Now()

	defer func() {
		if err == nil {
			return
		}

		sharedUtilities.GetLogger().
			WithField("request_id", args.RequestID).
			WithField("items", len(args.Request.Items)).
			WithField("duration_ms", time.Since(startedAt).Milliseconds()).
			WithError(err).
			Error("pdf_render_failed")
	}()

	sharedUtilities.GetLogger().
		WithField("request_id", args.RequestID).
		WithField("items", len(args.Request.Items)).
		WithField("mode", string(g.mode)).
		Info("pdf_render_started")

	requestDir, err := os.MkdirTemp(g.tempDir, "pdf_request_")
	if err != nil {
		return definitions.GeneratePDFResult{}, fmt.Errorf("error creating request temp directory: %w", err)
	}

	renderStarted := time.Now()
	itemPaths, err := g.renderer.render(renderPDFArgs{
		RequestID: args.RequestID,
		Request:   args.Request,
		Directory: requestDir,
	})
	renderMS := time.Since(renderStarted).Milliseconds()
	if err != nil {
		_ = os.RemoveAll(requestDir)
		return definitions.GeneratePDFResult{}, err
	}

	mergeStarted := time.Now()
	finalPath, err := g.merger.finalize(finalizePDFArgs{
		Directory:      requestDir,
		ItemPaths:      itemPaths,
		SingleItemMode: g.mode,
	})
	mergeMS := time.Since(mergeStarted).Milliseconds()
	if err != nil {
		_ = os.RemoveAll(requestDir)
		return definitions.GeneratePDFResult{}, err
	}

	info, err := os.Stat(finalPath)
	if err != nil {
		_ = os.RemoveAll(requestDir)
		return definitions.GeneratePDFResult{}, fmt.Errorf("error stating generated PDF: %w", err)
	}

	file, err := os.Open(finalPath)
	if err != nil {
		_ = os.RemoveAll(requestDir)
		return definitions.GeneratePDFResult{}, fmt.Errorf("error opening generated PDF: %w", err)
	}

	g.metrics.addOutputBytes(info.Size())

	sharedUtilities.GetLogger().
		WithField("request_id", args.RequestID).
		WithField("items", len(itemPaths)).
		WithField("mode", string(g.mode)).
		WithField("render_ms", renderMS).
		WithField("merge_ms", mergeMS).
		WithField("pdf_bytes", info.Size()).
		WithField("duration_ms", time.Since(startedAt).Milliseconds()).
		Info("pdf_render_completed")

	return definitions.GeneratePDFResult{
		Reader: &cleanupFile{
			file: file,
			dir:  requestDir,
		},
		Size: info.Size(),
	}, nil
}

// Shutdown stops the metrics logger and closes the page pool, waiting for
// active leases until ctx expires.
func (g *PDFGeneratorRod) Shutdown(ctx context.Context) error {
	g.stopMetrics()

	return g.pool.Shutdown(ctx)
}

// cleanupFile removes the request temp directory when the stream is closed.
type cleanupFile struct {
	file *os.File
	dir  string
	once sync.Once
	err  error
}

// Read reads from the generated PDF file.
func (f *cleanupFile) Read(buffer []byte) (int, error) {
	return f.file.Read(buffer)
}

// Seek changes the read offset so uploads can compute checksums and retry.
func (f *cleanupFile) Seek(offset int64, whence int) (int64, error) {
	return f.file.Seek(offset, whence)
}

// Close closes the file and removes the request directory. Repeated calls
// return the first result.
func (f *cleanupFile) Close() error {
	f.once.Do(func() {
		closeErr := f.file.Close()
		removeErr := os.RemoveAll(f.dir)
		f.err = errors.Join(closeErr, removeErr)
	})

	return f.err
}
