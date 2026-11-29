package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestServerDrainsInflightRequestOnSIGTERM builds the real binary, starts a
// render blocked on a remote asset and asserts SIGTERM drains it, the process
// exits cleanly and the request and pool metrics are logged.
func TestServerDrainsInflightRequestOnSIGTERM(t *testing.T) {
	if os.Getenv("SERPENTARIUS_PROCESS_E2E") != "1" {
		t.Skip("set SERPENTARIUS_PROCESS_E2E=1 to run the process-level shutdown test")
	}

	requireChromium(t)

	chromiumBefore := chromiumPIDs(t)

	assetStarted := make(chan struct{}, 1)
	releaseAsset := make(chan struct{})
	var releaseOnce sync.Once

	assetServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case assetStarted <- struct{}{}:
		default:
		}

		<-releaseAsset
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(onePixelPNG)
	}))
	t.Cleanup(assetServer.Close)
	t.Cleanup(func() {
		releaseOnce.Do(func() {
			close(releaseAsset)
		})
	})

	process := startServerProcess(t, startServerProcessArgs{
		Env: map[string]string{"PDF_METRICS_INTERVAL_SECONDS": "1"},
	})

	client := &http.Client{Timeout: 30 * time.Second}

	html := fmt.Sprintf(`<html><body><img src="%s/asset.png"></body></html>`, assetServer.URL)
	payload := newValidPDFPayload()
	payload["items"] = []any{map[string]any{"bodyHTML": html}}
	payload["output"].(map[string]any)["key"] = fmt.Sprintf("shutdown/%d.pdf", time.Now().UnixNano())

	body, err := json.Marshal(payload)
	require.NoError(t, err)

	request, err := http.NewRequest(http.MethodPost, process.BaseURL+pdfEndpointPath, bytes.NewReader(body))
	require.NoError(t, err)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+authToken(t))

	responseCh := make(chan *http.Response, 1)
	requestErrCh := make(chan error, 1)
	go func() {
		response, err := client.Do(request)
		if err != nil {
			requestErrCh <- err
			return
		}
		responseCh <- response
	}()

	select {
	case <-assetStarted:
	case err := <-requestErrCh:
		t.Fatalf("render failed before reaching the asset: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("render never requested the slow asset")
	}

	require.Eventually(t, func() bool {
		_, ok := findLogEntry(findLogEntryArgs{Logs: process.Logs, Message: pdfPoolMetricsMessage})
		return ok
	}, 15*time.Second, 100*time.Millisecond)

	process.Signal(t, syscall.SIGTERM)

	require.Eventually(t, func() bool {
		_, ok := findLogEntry(findLogEntryArgs{Logs: process.Logs, Message: "http_server_shutdown_started"})
		return ok
	}, 10*time.Second, 50*time.Millisecond)

	releaseOnce.Do(func() {
		close(releaseAsset)
	})

	select {
	case err := <-requestErrCh:
		t.Fatalf("in-flight request failed during shutdown: %v", err)
	case response := <-responseCh:
		defer func() {
			_ = response.Body.Close()
		}()
		require.Equal(t, http.StatusOK, response.StatusCode, "in-flight request must finish during shutdown")
	case <-time.After(30 * time.Second):
		t.Fatal("in-flight request did not finish during shutdown")
	}

	require.NoError(t, process.Wait(t, 30*time.Second), "server must exit cleanly on SIGTERM")

	for _, message := range []string{
		"pdf_pool_config",
		"pdf_render_started",
		"pdf_item_rendered",
		"pdf_render_completed",
		pdfPoolMetricsMessage,
		"http_server_shutdown_completed",
	} {
		_, ok := findLogEntry(findLogEntryArgs{Logs: process.Logs, Message: message})
		require.True(t, ok, "missing log message %q", message)
	}

	config, ok := findLogEntry(findLogEntryArgs{Logs: process.Logs, Message: "pdf_pool_config"})
	require.True(t, ok, "missing pdf_pool_config log")
	require.NotEmpty(t, config["sizing_source"], "config log must report the sizing source")
	require.NotContains(t, process.Logs.String(), authToken(t), "logs must not expose the auth secret")

	completed, ok := findLogEntry(findLogEntryArgs{Logs: process.Logs, Message: "pdf_request_completed"})
	require.True(t, ok, "missing pdf_request_completed log")
	require.NotEmpty(t, completed["request_id"], "completed request must carry request_id")
	require.NotEmpty(t, completed["pdf_bytes"], "completed request must carry pdf_bytes")

	requireNoNewChromium(t, requireNoNewChromiumArgs{
		Existing: chromiumBefore,
		Message:  "shutdown must not leave Chromium processes behind",
	})
}
