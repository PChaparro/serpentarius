package e2e

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	slowAssetDelay     = 3 * time.Second
	loadClientTimeout  = 2 * time.Minute
	loadRetryAfterWait = "1"

	admissionFullMessage  = "The service is at capacity. Please retry shortly."
	queueFullMessage      = "The PDF render queue is full"
	acquireTimeoutMessage = "No PDF renderer became available in time"
)

// loadGuard skips the load suite unless it is explicitly enabled.
func loadGuard(t *testing.T) {
	t.Helper()

	if os.Getenv("SERPENTARIUS_LOAD_E2E") != "1" {
		t.Skip("set SERPENTARIUS_LOAD_E2E=1 to run the load suite")
	}
}

// slowAssetServerResult exposes the asset server and its first-request signal.
type slowAssetServerResult struct {
	Server  *httptest.Server
	Started <-chan struct{}
}

// slowAssetServer holds every page load until slowAssetDelay elapses.
func slowAssetServer(t *testing.T) slowAssetServerResult {
	t.Helper()

	started := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}

		time.Sleep(slowAssetDelay)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(onePixelPNG)
	}))
	t.Cleanup(server.Close)

	return slowAssetServerResult{Server: server, Started: started}
}

// heavyHTML builds a large document that also waits on a slow asset.
func heavyHTML(assetURL string) string {
	var builder strings.Builder

	builder.WriteString("<!doctype html><html><body>")
	for index := range 50 {
		fmt.Fprintf(&builder, "<section style=\"page-break-after: always\"><h1>Section %d</h1><p>%s</p></section>",
			index, strings.Repeat("Load test content. ", 100))
	}
	fmt.Fprintf(&builder, "<img src=%q />", assetURL+"/slow.png")
	builder.WriteString("</body></html>")

	return builder.String()
}

// loadPayloadArgs holds the inputs for building a load request.
type loadPayloadArgs struct {
	Bucket    string
	Key       string
	HTML      string
	ItemCount int
	Namespace string
}

// buildLoadPayload serializes a load request without test dependencies.
func buildLoadPayload(args loadPayloadArgs) ([]byte, error) {
	items := make([]map[string]any, 0, args.ItemCount)
	for range args.ItemCount {
		items = append(items, map[string]any{"bodyHTML": args.HTML})
	}

	payload := map[string]any{
		"items": items,
		"output": map[string]any{
			"bucket": args.Bucket,
			"key":    args.Key,
		},
		"cache": map[string]any{
			"namespace": args.Namespace,
		},
	}

	return json.Marshal(payload)
}

// loadPayload serializes the request body for the load scenarios.
func loadPayload(t testing.TB, args loadPayloadArgs) []byte {
	t.Helper()

	body, err := buildLoadPayload(args)
	require.NoError(t, err)

	return body
}

// lightPDFBody builds a small request used to probe server health.
func lightPDFBody(t testing.TB) []byte {
	t.Helper()

	return loadPayload(t, loadPayloadArgs{
		Bucket:    TestBucket,
		Key:       "load/health.pdf",
		HTML:      "<p>healthy</p>",
		ItemCount: 1,
		Namespace: fmt.Sprintf("load-health-%d", time.Now().UnixNano()),
	})
}

// loadEnvArgs holds the inputs for the load server environment.
type loadEnvArgs struct {
	Dir       string
	Overrides map[string]string
}

// loadEnv builds the environment shared by the load scenarios.
func loadEnv(args loadEnvArgs) map[string]string {
	env := map[string]string{
		"PDF_METRICS_INTERVAL_SECONDS": "1",
		"PDF_TEMP_DIR":                 args.Dir,
	}
	for key, value := range args.Overrides {
		env[key] = value
	}

	return env
}

// sendConcurrentArgs holds the inputs for a simultaneous request burst.
type sendConcurrentArgs struct {
	Count   int
	Request postPDFArgs
	Client  *http.Client
}

// sendConcurrent fires the requests at the same time and returns their results.
func sendConcurrent(args sendConcurrentArgs) []postPDFResult {
	results := make([]postPDFResult, args.Count)
	start := make(chan struct{})
	var waitGroup sync.WaitGroup

	waitGroup.Add(args.Count)
	for index := range args.Count {
		go func() {
			defer waitGroup.Done()
			<-start

			request := args.Request
			request.Client = args.Client
			results[index] = doPDF(request)
		}()
	}

	close(start)
	waitGroup.Wait()

	return results
}

// loadStatusCounts groups load results by the classes the suite asserts.
type loadStatusCounts struct {
	OK          int
	Unavailable int
	ServerError int
	Other       int
	Transport   int
}

// countLoadStatuses classifies every result.
func countLoadStatuses(results []postPDFResult) loadStatusCounts {
	var counts loadStatusCounts

	for _, result := range results {
		switch {
		case result.Err != nil:
			counts.Transport++
		case result.StatusCode == http.StatusOK:
			counts.OK++
		case result.StatusCode == http.StatusServiceUnavailable:
			counts.Unavailable++
		case result.StatusCode >= 500:
			counts.ServerError++
		default:
			counts.Other++
		}
	}

	return counts
}

// logLoadCounts records the status distribution for the run.
func logLoadCounts(t *testing.T, counts loadStatusCounts) {
	t.Helper()

	t.Logf("statuses: ok=%d unavailable=%d server_error=%d other=%d transport=%d",
		counts.OK, counts.Unavailable, counts.ServerError, counts.Other, counts.Transport)
}

// retryAfterArgs holds the results checked for a Retry-After header.
type retryAfterArgs struct {
	Results []postPDFResult
}

// requireRetryAfter asserts the header on every 503 response.
func requireRetryAfter(t *testing.T, args retryAfterArgs) {
	t.Helper()

	for _, result := range args.Results {
		if result.StatusCode != http.StatusServiceUnavailable {
			continue
		}

		require.Equal(t, loadRetryAfterWait, result.Header.Get("Retry-After"))
	}
}

// loadErrorResponse mirrors the HTTP error envelope.
type loadErrorResponse struct {
	Message  string         `json:"message"`
	Metadata map[string]any `json:"metadata"`
}

// requireRejectionArgs holds the rejected results and their expected message.
type requireRejectionArgs struct {
	Results  []postPDFResult
	Message  string
	Metadata map[string]any
}

// requireRejectionMessage asserts the message and metadata of every 503.
func requireRejectionMessage(t *testing.T, args requireRejectionArgs) {
	t.Helper()

	rejected := 0
	for _, result := range args.Results {
		if result.StatusCode != http.StatusServiceUnavailable {
			continue
		}

		rejected++

		var payload loadErrorResponse
		require.NoError(t, json.Unmarshal(result.Body, &payload), "invalid error body: %s", result.Body)
		require.Equal(t, args.Message, payload.Message)

		for key, expected := range args.Metadata {
			require.EqualValues(t, expected, payload.Metadata[key])
		}
	}

	require.Positive(t, rejected, "expected at least one rejected request")
}

// durationsOf extracts the observed latencies from the results.
func durationsOf(results []postPDFResult) []time.Duration {
	durations := make([]time.Duration, 0, len(results))
	for _, result := range results {
		durations = append(durations, result.Duration)
	}

	return durations
}

// percentileArgs holds the inputs for computing one latency percentile.
type percentileArgs struct {
	Durations  []time.Duration
	Percentile int
}

// percentile returns the requested percentile using the nearest-rank method.
func percentile(args percentileArgs) time.Duration {
	if len(args.Durations) == 0 {
		return 0
	}

	sorted := append([]time.Duration(nil), args.Durations...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i] < sorted[j]
	})

	rank := (len(sorted)*args.Percentile + 99) / 100
	if rank < 1 {
		rank = 1
	}
	if rank > len(sorted) {
		rank = len(sorted)
	}

	return sorted[rank-1]
}

// latencySummaryArgs holds the inputs for logging a latency summary.
type latencySummaryArgs struct {
	Label     string
	Durations []time.Duration
}

// logLatencySummary reports p50, p95, p99 and the maximum.
func logLatencySummary(t *testing.T, args latencySummaryArgs) {
	t.Helper()

	t.Logf("%s: p50=%s p95=%s p99=%s max=%s",
		args.Label,
		percentile(percentileArgs{Durations: args.Durations, Percentile: 50}),
		percentile(percentileArgs{Durations: args.Durations, Percentile: 95}),
		percentile(percentileArgs{Durations: args.Durations, Percentile: 99}),
		percentile(percentileArgs{Durations: args.Durations, Percentile: 100}),
	)
}

// stopServerArgs holds the server and the Chromium snapshot to compare against.
type stopServerArgs struct {
	Process  *serverProcess
	Existing map[string]struct{}
}

// stopServerAndCheckChromium drains the server and asserts no new Chromium survives.
func stopServerAndCheckChromium(t *testing.T, args stopServerArgs) {
	t.Helper()

	args.Process.Stop(t)
	requireNoNewChromium(t, requireNoNewChromiumArgs{
		Existing: args.Existing,
		Message:  "load test left Chromium processes running",
	})
}

// TestLoadSaturation fills the admission window and checks clean rejection.
func TestLoadSaturation(t *testing.T) {
	loadGuard(t)
	requireChromium(t)

	existing := chromiumPIDs(t)
	process := startServerProcess(t, startServerProcessArgs{
		Env: loadEnv(loadEnvArgs{
			Dir: t.TempDir(),
			Overrides: map[string]string{
				"MAX_CHROMIUM_BROWSERS":         "2",
				"MAX_CHROMIUM_TABS_PER_BROWSER": "2",
				"MAX_PDF_INFLIGHT_REQUESTS":     "4",
				"PDF_ACQUIRE_TIMEOUT_SECONDS":   "10",
				"PDF_ITEM_TIMEOUT_SECONDS":      "90",
			},
		}),
	})

	asset := slowAssetServer(t)
	body := loadPayload(t, loadPayloadArgs{
		Bucket:    TestBucket,
		Key:       "load/saturation.pdf",
		HTML:      heavyHTML(asset.Server.URL),
		ItemCount: 1,
		Namespace: fmt.Sprintf("load-saturation-%d", time.Now().UnixNano()),
	})
	client := &http.Client{Timeout: loadClientTimeout}

	results := sendConcurrent(sendConcurrentArgs{
		Count: 64,
		Request: postPDFArgs{
			BaseURL: process.BaseURL,
			Token:   authToken(t),
			Body:    body,
		},
		Client: client,
	})

	counts := countLoadStatuses(results)
	logLoadCounts(t, counts)
	require.Zero(t, counts.Transport, "saturation produced transport errors")
	require.Zero(t, counts.Other, "saturation produced unexpected statuses")
	require.Zero(t, counts.ServerError, "saturation produced server errors")
	require.Equal(t, 4, counts.OK)
	require.Equal(t, 60, counts.Unavailable)
	requireRetryAfter(t, retryAfterArgs{Results: results})
	requireRejectionMessage(t, requireRejectionArgs{
		Results:  results,
		Message:  admissionFullMessage,
		Metadata: map[string]any{"max_inflight": 4},
	})
	logLatencySummary(t, latencySummaryArgs{Label: "saturation", Durations: durationsOf(results)})

	healthy := postPDF(t, postPDFArgs{
		BaseURL: process.BaseURL,
		Token:   authToken(t),
		Body:    lightPDFBody(t),
		Client:  client,
	})
	require.Equal(t, http.StatusOK, healthy.StatusCode, "server must stay healthy after saturation: %s", healthy.Body)

	stopServerAndCheckChromium(t, stopServerArgs{Process: process, Existing: existing})
}

// TestLoadQueueFull checks that a full pool queue is rejected immediately.
func TestLoadQueueFull(t *testing.T) {
	loadGuard(t)
	requireChromium(t)

	existing := chromiumPIDs(t)
	process := startServerProcess(t, startServerProcessArgs{
		Env: loadEnv(loadEnvArgs{
			Dir: t.TempDir(),
			Overrides: map[string]string{
				"MAX_CHROMIUM_BROWSERS":         "1",
				"MAX_CHROMIUM_TABS_PER_BROWSER": "1",
				"MAX_PDF_INFLIGHT_REQUESTS":     "8",
				"MAX_PDF_POOL_QUEUE_WAITERS":    "1",
				"PDF_ACQUIRE_TIMEOUT_SECONDS":   "5",
				"PDF_ITEM_TIMEOUT_SECONDS":      "90",
			},
		}),
	})

	asset := slowAssetServer(t)
	body := loadPayload(t, loadPayloadArgs{
		Bucket:    TestBucket,
		Key:       "load/queue-full.pdf",
		HTML:      heavyHTML(asset.Server.URL),
		ItemCount: 1,
		Namespace: fmt.Sprintf("load-queue-full-%d", time.Now().UnixNano()),
	})
	client := &http.Client{Timeout: loadClientTimeout}

	results := sendConcurrent(sendConcurrentArgs{
		Count: 6,
		Request: postPDFArgs{
			BaseURL: process.BaseURL,
			Token:   authToken(t),
			Body:    body,
		},
		Client: client,
	})

	counts := countLoadStatuses(results)
	logLoadCounts(t, counts)
	require.Zero(t, counts.Transport, "queue-full produced transport errors")
	require.Zero(t, counts.Other, "queue-full produced unexpected statuses")
	require.Zero(t, counts.ServerError, "queue-full produced server errors instead of 503")
	require.Equal(t, 2, counts.OK)
	require.Equal(t, 4, counts.Unavailable)
	requireRetryAfter(t, retryAfterArgs{Results: results})
	requireRejectionMessage(t, requireRejectionArgs{
		Results: results,
		Message: queueFullMessage,
	})
	logLatencySummary(t, latencySummaryArgs{Label: "queue-full", Durations: durationsOf(results)})

	healthy := postPDF(t, postPDFArgs{
		BaseURL: process.BaseURL,
		Token:   authToken(t),
		Body:    lightPDFBody(t),
		Client:  client,
	})
	require.Equal(t, http.StatusOK, healthy.StatusCode, "server must stay healthy after a full queue: %s", healthy.Body)

	stopServerAndCheckChromium(t, stopServerArgs{Process: process, Existing: existing})
}

// TestLoadAcquireTimeout checks that waiting too long for a page maps to 503.
func TestLoadAcquireTimeout(t *testing.T) {
	loadGuard(t)
	requireChromium(t)

	existing := chromiumPIDs(t)
	process := startServerProcess(t, startServerProcessArgs{
		Env: loadEnv(loadEnvArgs{
			Dir: t.TempDir(),
			Overrides: map[string]string{
				"MAX_CHROMIUM_BROWSERS":         "1",
				"MAX_CHROMIUM_TABS_PER_BROWSER": "1",
				"MAX_PDF_INFLIGHT_REQUESTS":     "8",
				"MAX_PDF_POOL_QUEUE_WAITERS":    "8",
				"PDF_ACQUIRE_TIMEOUT_SECONDS":   "2",
				"PDF_ITEM_TIMEOUT_SECONDS":      "90",
			},
		}),
	})

	asset := slowAssetServer(t)
	body := loadPayload(t, loadPayloadArgs{
		Bucket:    TestBucket,
		Key:       "load/acquire-timeout.pdf",
		HTML:      heavyHTML(asset.Server.URL),
		ItemCount: 1,
		Namespace: fmt.Sprintf("load-acquire-timeout-%d", time.Now().UnixNano()),
	})
	client := &http.Client{Timeout: loadClientTimeout}

	results := sendConcurrent(sendConcurrentArgs{
		Count: 3,
		Request: postPDFArgs{
			BaseURL: process.BaseURL,
			Token:   authToken(t),
			Body:    body,
		},
		Client: client,
	})

	counts := countLoadStatuses(results)
	logLoadCounts(t, counts)
	require.Zero(t, counts.Transport, "acquire-timeout produced transport errors")
	require.Zero(t, counts.Other, "acquire-timeout produced unexpected statuses")
	require.Zero(t, counts.ServerError, "acquire-timeout produced server errors instead of 503")
	require.Equal(t, 1, counts.OK)
	require.Equal(t, 2, counts.Unavailable)
	requireRetryAfter(t, retryAfterArgs{Results: results})
	requireRejectionMessage(t, requireRejectionArgs{
		Results: results,
		Message: acquireTimeoutMessage,
	})
	logLatencySummary(t, latencySummaryArgs{Label: "acquire-timeout", Durations: durationsOf(results)})

	healthy := postPDF(t, postPDFArgs{
		BaseURL: process.BaseURL,
		Token:   authToken(t),
		Body:    lightPDFBody(t),
		Client:  client,
	})
	require.Equal(t, http.StatusOK, healthy.StatusCode, "server must stay healthy after acquire timeouts: %s", healthy.Body)

	stopServerAndCheckChromium(t, stopServerArgs{Process: process, Existing: existing})
}

// TestLoadRenderTimeout checks that an item exceeding its deadline maps to 504.
func TestLoadRenderTimeout(t *testing.T) {
	loadGuard(t)
	requireChromium(t)

	existing := chromiumPIDs(t)
	process := startServerProcess(t, startServerProcessArgs{
		Env: loadEnv(loadEnvArgs{
			Dir: t.TempDir(),
			Overrides: map[string]string{
				"MAX_CHROMIUM_BROWSERS":         "1",
				"MAX_CHROMIUM_TABS_PER_BROWSER": "1",
				"MAX_PDF_INFLIGHT_REQUESTS":     "4",
				"MAX_PDF_POOL_QUEUE_WAITERS":    "4",
				"PDF_ACQUIRE_TIMEOUT_SECONDS":   "10",
				"PDF_ITEM_TIMEOUT_SECONDS":      "2",
			},
		}),
	})

	client := &http.Client{Timeout: loadClientTimeout}
	warmup := postPDF(t, postPDFArgs{
		BaseURL: process.BaseURL,
		Token:   authToken(t),
		Body:    lightPDFBody(t),
		Client:  client,
	})
	require.Equal(t, http.StatusOK, warmup.StatusCode, "warm-up failed: %s", warmup.Body)

	asset := slowAssetServer(t)
	body := loadPayload(t, loadPayloadArgs{
		Bucket:    TestBucket,
		Key:       "load/render-timeout.pdf",
		HTML:      heavyHTML(asset.Server.URL),
		ItemCount: 1,
		Namespace: fmt.Sprintf("load-render-timeout-%d", time.Now().UnixNano()),
	})

	result := postPDF(t, postPDFArgs{
		BaseURL: process.BaseURL,
		Token:   authToken(t),
		Body:    body,
		Client:  client,
	})
	require.Equal(t, http.StatusGatewayTimeout, result.StatusCode,
		"slow render must time out with 504, got %d: %s", result.StatusCode, result.Body)

	healthy := postPDF(t, postPDFArgs{
		BaseURL: process.BaseURL,
		Token:   authToken(t),
		Body:    lightPDFBody(t),
		Client:  client,
	})
	require.Equal(t, http.StatusOK, healthy.StatusCode, "server must recover after a render timeout: %s", healthy.Body)

	stopServerAndCheckChromium(t, stopServerArgs{Process: process, Existing: existing})
}

// TestLoadBrowserCrash kills Chromium during a render and checks pool recovery.
func TestLoadBrowserCrash(t *testing.T) {
	loadGuard(t)
	requireChromium(t)

	existing := chromiumPIDs(t)
	process := startServerProcess(t, startServerProcessArgs{
		Env: loadEnv(loadEnvArgs{
			Dir: t.TempDir(),
			Overrides: map[string]string{
				"MAX_CHROMIUM_BROWSERS":         "1",
				"MAX_CHROMIUM_TABS_PER_BROWSER": "1",
				"MAX_PDF_INFLIGHT_REQUESTS":     "4",
				"MAX_PDF_POOL_QUEUE_WAITERS":    "4",
				"PDF_ACQUIRE_TIMEOUT_SECONDS":   "10",
				"PDF_ITEM_TIMEOUT_SECONDS":      "30",
			},
		}),
	})

	client := &http.Client{Timeout: loadClientTimeout}
	warmup := postPDF(t, postPDFArgs{
		BaseURL: process.BaseURL,
		Token:   authToken(t),
		Body:    lightPDFBody(t),
		Client:  client,
	})
	require.Equal(t, http.StatusOK, warmup.StatusCode, "warm-up failed: %s", warmup.Body)

	asset := slowAssetServer(t)
	body := loadPayload(t, loadPayloadArgs{
		Bucket:    TestBucket,
		Key:       "load/browser-crash.pdf",
		HTML:      heavyHTML(asset.Server.URL),
		ItemCount: 1,
		Namespace: fmt.Sprintf("load-browser-crash-%d", time.Now().UnixNano()),
	})

	resultChannel := make(chan postPDFResult, 1)
	token := authToken(t)
	go func() {
		resultChannel <- doPDF(postPDFArgs{
			BaseURL: process.BaseURL,
			Token:   token,
			Body:    body,
			Client:  client,
		})
	}()

	select {
	case <-asset.Started:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "render never requested the slow asset")
	}

	pids := chromiumDescendantPIDs(t, process.cmd.Process.Pid)
	require.NotEmpty(t, pids, "no Chromium process was running to crash")
	for _, pid := range pids {
		err := syscall.Kill(pid, syscall.SIGKILL)
		if err != nil && !errors.Is(err, syscall.ESRCH) {
			require.NoError(t, err)
		}
	}

	var crashed postPDFResult
	select {
	case crashed = <-resultChannel:
	case <-time.After(30 * time.Second):
		require.FailNow(t, "request hung after the Chromium crash")
	}
	require.NotEqual(t, http.StatusOK, crashed.StatusCode, "crashed render must not succeed")
	require.NotEqual(t, 0, crashed.StatusCode, "crashed render must return an HTTP error, not a transport error: %v", crashed.Err)

	require.Eventually(t, func() bool {
		recovered := doPDF(postPDFArgs{
			BaseURL: process.BaseURL,
			Token:   authToken(t),
			Body:    lightPDFBody(t),
			Client:  client,
		})

		return recovered.Err == nil && recovered.StatusCode == http.StatusOK
	}, 60*time.Second, time.Second, "pool did not recover after the Chromium crash")

	stopServerAndCheckChromium(t, stopServerArgs{Process: process, Existing: existing})
}
