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

// PDFGeneratorRod renders request items with the rod page pool and finalizes
// them with pdfcpu.
type PDFGeneratorRod struct {
	pool     *rodpool.Pool
	renderer *pdfRenderer
	merger   *pdfMerger
	tempDir  string
	mode     sharedInfrastructure.PDFSingleItemMode
}

var (
	pdfGeneratorInstance definitions.PDFGenerator
	pdfGeneratorOnce     sync.Once
)

// NewPDFGeneratorRod builds a PDF generator with its own page pool.
func NewPDFGeneratorRod() (*PDFGeneratorRod, error) {
	env := sharedInfrastructure.GetEnvironment()

	pool, err := rodpool.New(rodpool.Config{
		ChromiumBinaryPath: env.ChromiumBinaryPath,
		Sandbox:            env.ChromiumSandbox,
		Browsers:           env.MaxChromiumBrowsers,
		TabsPerBrowser:     env.MaxChromiumTabsPerBrowser,
		QueueMax:           env.EffectivePDFPoolQueueWaiters(),
		AcquireTimeout:     time.Duration(env.PDFAcquireTimeoutSeconds) * time.Second,
		PageIdleTimeout:    time.Duration(env.MaxChromiumTabIdleSeconds) * time.Second,
		BrowserIdleTimeout: time.Duration(env.MaxChromiumBrowserIdleSeconds) * time.Second,
		PageMaxRenders:     env.MaxPDFPageRenders,
		PageMaxAge:         time.Duration(env.MaxPDFPageAgeSeconds) * time.Second,
		BrowserMaxRenders:  env.MaxPDFBrowserRenders,
		BrowserMaxAge:      time.Duration(env.MaxPDFBrowserAgeSeconds) * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("error creating PDF pool: %w", err)
	}

	return &PDFGeneratorRod{
		pool: pool,
		renderer: &pdfRenderer{
			pool:        pool,
			concurrency: env.EffectivePDFItemConcurrencyPerRequest(),
			itemTimeout: time.Duration(env.PDFItemTimeoutSeconds) * time.Second,
		},
		merger:  &pdfMerger{},
		tempDir: env.PDFTempDir,
		mode:    env.PDFSingleItemMode,
	}, nil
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
func (g *PDFGeneratorRod) GeneratePDF(args definitions.GeneratePDFArgs) (definitions.GeneratePDFResult, error) {
	startedAt := time.Now()

	requestDir, err := os.MkdirTemp(g.tempDir, "pdf_request_")
	if err != nil {
		return definitions.GeneratePDFResult{}, fmt.Errorf("error creating request temp directory: %w", err)
	}

	itemPaths, err := g.renderer.render(renderPDFArgs{
		Request:   args.Request,
		Directory: requestDir,
	})
	if err != nil {
		_ = os.RemoveAll(requestDir)
		return definitions.GeneratePDFResult{}, err
	}

	finalPath, err := g.merger.finalize(finalizePDFArgs{
		Directory:      requestDir,
		ItemPaths:      itemPaths,
		SingleItemMode: g.mode,
	})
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

	sharedUtilities.GetLogger().
		WithField("request_id", args.RequestID).
		WithField("items", len(itemPaths)).
		WithField("mode", string(g.mode)).
		WithField("pdf_bytes", info.Size()).
		WithField("duration_ms", time.Since(startedAt).Milliseconds()).
		Info("PDF request rendered")

	return definitions.GeneratePDFResult{
		Reader: &cleanupFile{
			file: file,
			dir:  requestDir,
		},
		Size: info.Size(),
	}, nil
}

// Shutdown closes the page pool, waiting for active leases until ctx expires.
func (g *PDFGeneratorRod) Shutdown(ctx context.Context) error {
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
