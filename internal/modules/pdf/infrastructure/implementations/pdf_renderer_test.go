package implementations

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/PChaparro/serpentarius/internal/modules/pdf/domain/dto"
	"github.com/PChaparro/serpentarius/internal/modules/pdf/infrastructure/implementations/rodpool"
	"github.com/stretchr/testify/require"
)

// chromiumBinaryPath returns the local Chromium binary or skips the test.
func chromiumBinaryPath(t *testing.T) string {
	t.Helper()

	if path := os.Getenv("CHROMIUM_BINARY_PATH"); path != "" {
		return path
	}

	for _, path := range []string{"/usr/bin/chromium", "/usr/bin/chromium-browser"} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}

	t.Skip("Chromium binary not found; set CHROMIUM_BINARY_PATH")

	return ""
}

// newRendererTestPool builds a one-page pool for renderer tests.
func newRendererTestPool(t *testing.T) *rodpool.Pool {
	t.Helper()

	pool, err := rodpool.New(rodpool.Config{
		ChromiumBinaryPath: chromiumBinaryPath(t),
		Browsers:           1,
		TabsPerBrowser:     1,
		QueueMax:           1,
		AcquireTimeout:     10 * time.Second,
		PageIdleTimeout:    time.Minute,
		BrowserIdleTimeout: time.Minute,
		CloseTimeout:       5 * time.Second,
		PageMaxRenders:     100,
		PageMaxAge:         time.Hour,
		BrowserMaxRenders:  500,
		BrowserMaxAge:      time.Hour,
	})
	require.NoError(t, err)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		require.NoError(t, pool.Shutdown(ctx))
	})

	return pool
}

// TestRenderTimeoutIsCounted verifies item deadlines are counted separately
// from pool acquisition timeouts.
func TestRenderTimeoutIsCounted(t *testing.T) {
	pool := newRendererTestPool(t)

	warm := &pdfRenderer{pool: pool, concurrency: 1, itemTimeout: time.Minute, metrics: &pdfMetrics{}}
	_, err := warm.render(renderPDFArgs{
		Request:   &dto.PDFGenerationDTO{Items: []dto.PDFItem{{BodyHTML: "<p>warm</p>"}}},
		Directory: t.TempDir(),
		RequestID: "warm",
	})
	require.NoError(t, err)

	release := make(chan struct{})
	var releaseOnce sync.Once
	assetServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("not reached"))
	}))
	t.Cleanup(func() {
		releaseOnce.Do(func() {
			close(release)
		})
		assetServer.Close()
	})

	metrics := &pdfMetrics{}
	renderer := &pdfRenderer{
		pool:        pool,
		concurrency: 1,
		itemTimeout: time.Second,
		metrics:     metrics,
	}

	html := fmt.Sprintf(`<html><body><img src=%q></body></html>`, assetServer.URL+"/asset.png")
	_, err = renderer.render(renderPDFArgs{
		Request:   &dto.PDFGenerationDTO{Items: []dto.PDFItem{{BodyHTML: html}}},
		Directory: t.TempDir(),
		RequestID: "timeout",
	})
	require.Error(t, err)

	snapshot := metrics.snapshot()
	require.Equal(t, int64(1), snapshot.rendersStarted)
	require.Equal(t, int64(1), snapshot.rendersFailed)
	require.Equal(t, int64(1), snapshot.renderTimeouts)
}
