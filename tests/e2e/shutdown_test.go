package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// onePixelPNG is a valid 1x1 PNG served by the slow asset server.
var onePixelPNG = []byte{
	0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
	0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1F, 0x15, 0xC4,
	0x89, 0x00, 0x00, 0x00, 0x0A, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9C, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0D, 0x0A, 0x2D, 0xB4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE,
	0x42, 0x60, 0x82,
}

// syncBuffer is a concurrency-safe buffer for the subprocess output.
type syncBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *syncBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buffer.Write(data)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buffer.String()
}

// findLogEntryArgs holds the inputs for findLogEntry.
type findLogEntryArgs struct {
	Logs    *syncBuffer
	Message string
}

// findLogEntry returns the first JSON log line with the given message.
func findLogEntry(args findLogEntryArgs) (map[string]any, bool) {
	for _, line := range strings.Split(args.Logs.String(), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		if entry["message"] == args.Message {
			return entry, true
		}
	}

	return nil, false
}

// chromiumPIDs lists running Chromium processes by PID.
func chromiumPIDs(t *testing.T) map[string]struct{} {
	t.Helper()

	entries, err := os.ReadDir("/proc")
	require.NoError(t, err)

	pids := make(map[string]struct{})
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}

		cmdline, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil {
			continue
		}

		if strings.Contains(string(cmdline), "chromium") {
			pids[entry.Name()] = struct{}{}
		}
	}

	return pids
}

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

	repoRoot, err := filepath.Abs("../..")
	require.NoError(t, err)

	binary := filepath.Join(t.TempDir(), "serpentarius-http")
	build := exec.Command("go", "build", "-o", binary, "./cmd/http")
	build.Dir = repoRoot
	buildOutput, err := build.CombinedOutput()
	require.NoError(t, err, "build cmd/http: %s", buildOutput)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())

	logs := &syncBuffer{}

	server := exec.Command(binary)
	server.Env = append(os.Environ(),
		"ENVIRONMENT=test",
		fmt.Sprintf("PORT=%d", port),
		"PDF_METRICS_INTERVAL_SECONDS=1",
	)
	server.Stdout = logs
	server.Stderr = logs
	require.NoError(t, server.Start())

	t.Cleanup(func() {
		if server.Process != nil {
			_ = server.Process.Kill()
		}
	})

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := &http.Client{Timeout: 30 * time.Second}

	require.Eventually(t, func() bool {
		response, err := client.Get(baseURL + "/")
		if err != nil {
			return false
		}
		_ = response.Body.Close()
		return true
	}, 20*time.Second, 100*time.Millisecond)

	html := fmt.Sprintf(`<html><body><img src="%s/asset.png"></body></html>`, assetServer.URL)
	payload := newValidPDFPayload()
	payload["items"] = []any{map[string]any{"bodyHTML": html}}
	payload["output"].(map[string]any)["key"] = fmt.Sprintf("shutdown/%d.pdf", time.Now().UnixNano())

	body, err := json.Marshal(payload)
	require.NoError(t, err)

	request, err := http.NewRequest(http.MethodPost, baseURL+"/api/v1/pdf", bytes.NewReader(body))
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
		_, ok := findLogEntry(findLogEntryArgs{Logs: logs, Message: "pdf_pool_metrics"})
		return ok
	}, 15*time.Second, 100*time.Millisecond)

	require.NoError(t, server.Process.Signal(syscall.SIGTERM))

	require.Eventually(t, func() bool {
		_, ok := findLogEntry(findLogEntryArgs{Logs: logs, Message: "http_server_shutdown_started"})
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

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- server.Wait()
	}()

	select {
	case err := <-waitCh:
		require.NoError(t, err, "server must exit cleanly on SIGTERM")
	case <-time.After(30 * time.Second):
		t.Fatal("server did not exit after SIGTERM")
	}

	for _, message := range []string{
		"pdf_pool_config",
		"pdf_render_started",
		"pdf_item_rendered",
		"pdf_render_completed",
		"pdf_pool_metrics",
		"http_server_shutdown_completed",
	} {
		_, ok := findLogEntry(findLogEntryArgs{Logs: logs, Message: message})
		require.True(t, ok, "missing log message %q", message)
	}

	config, ok := findLogEntry(findLogEntryArgs{Logs: logs, Message: "pdf_pool_config"})
	require.True(t, ok, "missing pdf_pool_config log")
	require.NotEmpty(t, config["sizing_source"], "config log must report the sizing source")
	require.NotContains(t, logs.String(), authToken(t), "logs must not expose the auth secret")

	completed, ok := findLogEntry(findLogEntryArgs{Logs: logs, Message: "pdf_request_completed"})
	require.True(t, ok, "missing pdf_request_completed log")
	require.NotEmpty(t, completed["request_id"], "completed request must carry request_id")
	require.NotEmpty(t, completed["pdf_bytes"], "completed request must carry pdf_bytes")

	require.Eventually(t, func() bool {
		after := chromiumPIDs(t)
		for pid := range after {
			if _, existed := chromiumBefore[pid]; !existed {
				return false
			}
		}
		return true
	}, 10*time.Second, 100*time.Millisecond, "shutdown must not leave Chromium processes behind")
}
