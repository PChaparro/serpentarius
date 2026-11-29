package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/PChaparro/serpentarius/tests/e2e/helpers"
	"github.com/stretchr/testify/require"
)

// benchmarkEnv is the fixed pool used to compare render modes without queueing.
func benchmarkEnv() map[string]string {
	return map[string]string{
		"MAX_CHROMIUM_BROWSERS":                "1",
		"MAX_CHROMIUM_TABS_PER_BROWSER":        "1",
		"MAX_PDF_INFLIGHT_REQUESTS":            "1",
		"MAX_PDF_ITEM_CONCURRENCY_PER_REQUEST": "1",
		"PDF_METRICS_INTERVAL_SECONDS":         "1",
	}
}

// benchmarkBodyArgs holds the inputs for one benchmark request body.
type benchmarkBodyArgs struct {
	Bucket    string
	Key       string
	HTML      string
	ItemCount int
	Namespace string
}

// benchmarkBody serializes one request with a unique cache namespace so every
// iteration renders instead of hitting the always-on path cache.
func benchmarkBody(t testing.TB, args benchmarkBodyArgs) []byte {
	t.Helper()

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

	body, err := json.Marshal(payload)
	require.NoError(t, err)

	return body
}

// reportBenchmarkArgs holds the inputs for reporting benchmark metrics.
type reportBenchmarkArgs struct {
	Benchmark *testing.B
	Process   *serverProcess
	Total     time.Duration
	Object    helpers.HeadObjectResult
}

// reportBenchmarkMetrics reports HTTP latency and the observed process costs.
func reportBenchmarkMetrics(args reportBenchmarkArgs) {
	b := args.Benchmark

	serverRSS := processRSSBytes(b, args.Process.cmd.Process.Pid)
	chromiumRSS := chromiumRSSBytes(b, args.Process.cmd.Process.Pid)
	var goroutines int
	require.Eventually(b, func() bool {
		var ok bool
		goroutines, ok = latestGoroutines(b, args.Process.Logs)
		return ok
	}, 5*time.Second, 100*time.Millisecond, "pdf_pool_metrics was not logged")

	b.ReportMetric(float64(args.Total)/float64(b.N)/float64(time.Millisecond), "http-ms/op")
	b.ReportMetric(float64(args.Object.ContentLength)/1024, "pdf-KB")
	b.ReportMetric(float64(serverRSS)/(1024*1024), "server-rss-MB")
	b.ReportMetric(float64(chromiumRSS)/(1024*1024), "chromium-rss-MB")
	b.ReportMetric(float64(goroutines), "goroutines")
}

// runPDFBenchmarkArgs holds the inputs for one benchmark run.
type runPDFBenchmarkArgs struct {
	Env       map[string]string
	Key       string
	ItemCount int
}

// runPDFBenchmark exercises one request shape against the real server.
func runPDFBenchmark(b *testing.B, args runPDFBenchmarkArgs) {
	b.Helper()

	requireChromium(b)

	tempDir := b.TempDir()
	env := benchmarkEnv()
	env["PDF_TEMP_DIR"] = tempDir
	for key, value := range args.Env {
		env[key] = value
	}

	existingChromium := chromiumPIDs(b)
	process := startServerProcess(b, startServerProcessArgs{Env: env})
	client := &http.Client{Timeout: 2 * time.Minute}
	token := authToken(b)
	html := helpers.RenderStatementTemplate(b, helpers.StatementTemplateArgs{
		Marker: b.Name(),
	}).HTML
	runID := time.Now().UnixNano()

	warmup := postPDF(b, postPDFArgs{
		BaseURL: process.BaseURL,
		Token:   token,
		Body: benchmarkBody(b, benchmarkBodyArgs{
			Bucket:    TestBucket,
			Key:       args.Key,
			HTML:      html,
			ItemCount: args.ItemCount,
			Namespace: fmt.Sprintf("bench-warmup-%d", runID),
		}),
		Client: client,
	})
	require.Equal(b, http.StatusOK, warmup.StatusCode, "warm-up failed: %s", warmup.Body)

	var total time.Duration
	b.ResetTimer()
	for index := range b.N {
		result := postPDF(b, postPDFArgs{
			BaseURL: process.BaseURL,
			Token:   token,
			Body: benchmarkBody(b, benchmarkBodyArgs{
				Bucket:    TestBucket,
				Key:       args.Key,
				HTML:      html,
				ItemCount: args.ItemCount,
				Namespace: fmt.Sprintf("bench-%d-%d", runID, index),
			}),
			Client: client,
		})
		total += result.Duration
		require.Equal(b, http.StatusOK, result.StatusCode, "request failed: %s", result.Body)
	}
	b.StopTimer()

	object := helpers.HeadObject(b, helpers.HeadObjectArgs{
		Bucket: TestBucket,
		Key:    args.Key,
	})
	require.Equal(b, "application/pdf", object.ContentType)
	require.Greater(b, object.ContentLength, int64(0))

	reportBenchmarkMetrics(reportBenchmarkArgs{
		Benchmark: b,
		Process:   process,
		Total:     total,
		Object:    object,
	})

	process.Stop(b)
	requireNoNewChromium(b, requireNoNewChromiumArgs{
		Existing: existingChromium,
		Message:  "benchmark left Chromium processes running",
	})
}

// BenchmarkPDFSingleItemOptimize measures one statement rendered and optimized.
func BenchmarkPDFSingleItemOptimize(b *testing.B) {
	runPDFBenchmark(b, runPDFBenchmarkArgs{
		Env: map[string]string{
			"PDF_SINGLE_ITEM_MODE": "optimize",
		},
		Key:       "benchmarks/single-item-optimize.pdf",
		ItemCount: 1,
	})
}

// BenchmarkPDFMergeTwoItems measures two statements merged into one PDF.
func BenchmarkPDFMergeTwoItems(b *testing.B) {
	runPDFBenchmark(b, runPDFBenchmarkArgs{
		Env: map[string]string{
			"PDF_SINGLE_ITEM_MODE": "optimize",
		},
		Key:       "benchmarks/merge-two-items.pdf",
		ItemCount: 2,
	})
}
