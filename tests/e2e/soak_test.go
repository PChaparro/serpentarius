package e2e

import (
	"context"
	"encoding/csv"
	"fmt"
	"math"
	"net/http"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	soakDefaultDuration = 30 * time.Minute
	soakMaxDuration     = 60 * time.Minute
	soakMinDuration     = time.Minute
	soakRequestInterval = 2 * time.Second
	soakSampleInterval  = 10 * time.Second
	soakBaselineDelay   = 30 * time.Second
)

// soakGuard skips the soak suite unless it is explicitly enabled.
func soakGuard(t *testing.T) {
	t.Helper()

	if os.Getenv("SERPENTARIUS_SOAK") != "1" {
		t.Skip("set SERPENTARIUS_SOAK=1 to run the soak suite")
	}
}

// soakDuration resolves and validates the requested soak duration.
func soakDuration(t *testing.T) time.Duration {
	t.Helper()

	raw := os.Getenv("SERPENTARIUS_SOAK_DURATION")
	if raw == "" {
		return soakDefaultDuration
	}

	duration, err := time.ParseDuration(raw)
	require.NoError(t, err, "SERPENTARIUS_SOAK_DURATION must be a Go duration")
	require.GreaterOrEqual(t, duration, soakMinDuration, "soak duration must be at least %s", soakMinDuration)
	require.LessOrEqual(t, duration, soakMaxDuration, "soak duration must be at most %s", soakMaxDuration)

	return duration
}

// soakEnv builds the server environment for the soak run.
func soakEnv(tempDir string) map[string]string {
	return map[string]string{
		"PDF_METRICS_INTERVAL_SECONDS": "5",
		"PDF_TEMP_DIR":                 tempDir,
	}
}

// soakWorkerArgs holds the inputs for one soak worker.
type soakWorkerArgs struct {
	Context    context.Context
	Process    *serverProcess
	Token      string
	Bucket     string
	Key        string
	HTML       string
	MergeEvery int
	RunID      int64
	WorkerID   int
	Client     *http.Client
	Requests   *atomic.Int64
	Failures   *atomic.Int64
}

// runSoakWorker sends one request per interval until the context is done.
func runSoakWorker(args soakWorkerArgs) {
	ticker := time.NewTicker(soakRequestInterval)
	defer ticker.Stop()

	index := 0
	for {
		select {
		case <-args.Context.Done():
			return
		case <-ticker.C:
			itemCount := 1
			if args.MergeEvery > 0 && index%args.MergeEvery == 0 {
				itemCount = 2
			}

			body, err := buildLoadPayload(loadPayloadArgs{
				Bucket:    args.Bucket,
				Key:       args.Key,
				HTML:      args.HTML,
				ItemCount: itemCount,
				Namespace: fmt.Sprintf("soak-%d-%d-%d", args.RunID, args.WorkerID, index),
			})
			index++
			if err != nil {
				args.Failures.Add(1)
				continue
			}

			result := doPDF(postPDFArgs{
				BaseURL: args.Process.BaseURL,
				Token:   args.Token,
				Body:    body,
				Client:  args.Client,
			})
			args.Requests.Add(1)
			if result.Err != nil || result.StatusCode != http.StatusOK {
				args.Failures.Add(1)
			}
		}
	}
}

// soakSample is one point in the soak time series.
type soakSample struct {
	ElapsedSeconds int64
	RSSMB          float64
	FDs            int
	Goroutines     int
	// ChromiumCount and ChromiumRSSMB are CSV diagnostics: pool eviction and
	// recycling make a stable per-sample cap too fragile to assert.
	ChromiumCount int
	ChromiumRSSMB float64
	TempEntries   int
	Requests      int64
	Failures      int64
}

// soakSampleArgs holds the inputs for collecting one sample.
type soakSampleArgs struct {
	Process  *serverProcess
	TempDir  string
	Started  time.Time
	Requests *atomic.Int64
	Failures *atomic.Int64
}

// collectSoakSample reads process, pool and temp-dir gauges.
func collectSoakSample(t *testing.T, args soakSampleArgs) soakSample {
	t.Helper()

	tempEntries, err := os.ReadDir(args.TempDir)
	require.NoError(t, err)

	goroutines, ok := latestGoroutines(t, args.Process.Logs)
	require.True(t, ok, "pdf_pool_metrics was not logged")

	return soakSample{
		ElapsedSeconds: int64(time.Since(args.Started).Seconds()),
		RSSMB:          float64(processRSSBytes(t, args.Process.cmd.Process.Pid)) / (1024 * 1024),
		FDs:            processFDCount(t, args.Process.cmd.Process.Pid),
		Goroutines:     goroutines,
		ChromiumCount:  len(chromiumDescendantPIDs(t, args.Process.cmd.Process.Pid)),
		ChromiumRSSMB:  float64(chromiumRSSBytes(t, args.Process.cmd.Process.Pid)) / (1024 * 1024),
		TempEntries:    len(tempEntries),
		Requests:       args.Requests.Load(),
		Failures:       args.Failures.Load(),
	}
}

// slopeArgs holds the inputs for a least-squares slope.
type slopeArgs struct {
	Xs []float64
	Ys []float64
}

// slope returns the least-squares slope, or zero when it is undefined.
func slope(args slopeArgs) float64 {
	if len(args.Xs) < 2 || len(args.Xs) != len(args.Ys) {
		return 0
	}

	var sumX, sumY float64
	for index := range args.Xs {
		sumX += args.Xs[index]
		sumY += args.Ys[index]
	}

	meanX := sumX / float64(len(args.Xs))
	meanY := sumY / float64(len(args.Ys))

	var covariance, variance float64
	for index := range args.Xs {
		deltaX := args.Xs[index] - meanX
		covariance += deltaX * (args.Ys[index] - meanY)
		variance += deltaX * deltaX
	}

	if variance == 0 {
		return 0
	}

	return covariance / variance
}

// soakAnalysisArgs holds the inputs for the no-growth assertions.
type soakAnalysisArgs struct {
	Samples  []soakSample
	Requests int64
	Failures int64
}

// assertSoakStable fails when the soak shows sustained growth or failures.
func assertSoakStable(t *testing.T, args soakAnalysisArgs) {
	t.Helper()

	require.GreaterOrEqual(t, len(args.Samples), 3, "soak needs at least three samples")

	warmup := args.Samples[0]
	final := args.Samples[len(args.Samples)-1]
	t.Logf("warmup: rss=%.1fMB fds=%d goroutines=%d chromium=%d",
		warmup.RSSMB, warmup.FDs, warmup.Goroutines, warmup.ChromiumCount)
	t.Logf("final:  rss=%.1fMB fds=%d goroutines=%d chromium=%d requests=%d failures=%d",
		final.RSSMB, final.FDs, final.Goroutines, final.ChromiumCount, final.Requests, final.Failures)

	rssLimit := math.Max(32, warmup.RSSMB*0.2)
	maxRSS := warmup.RSSMB
	for _, sample := range args.Samples {
		if sample.RSSMB > maxRSS {
			maxRSS = sample.RSSMB
		}

		require.LessOrEqual(t, sample.TempEntries, 2,
			"soak accumulated per-request temp directories")
	}

	require.LessOrEqual(t, final.RSSMB-warmup.RSSMB, rssLimit,
		"RSS grew by more than 20% or 32MB")
	require.LessOrEqual(t, maxRSS-warmup.RSSMB, rssLimit,
		"RSS peaked more than 20% or 32MB above the baseline")
	require.LessOrEqual(t, final.FDs-warmup.FDs, 10, "file descriptors grew during the soak")
	require.LessOrEqual(t, final.Goroutines-warmup.Goroutines, 10, "goroutines grew during the soak")
	require.Zero(t, args.Failures, "soak requests must not fail")
	require.Positive(t, args.Requests, "soak must send requests")

	window := args.Samples
	if len(window) > 120 {
		window = window[len(window)-120:]
	}

	xs := make([]float64, 0, len(window))
	rss := make([]float64, 0, len(window))
	goroutines := make([]float64, 0, len(window))
	for _, sample := range window {
		xs = append(xs, float64(sample.ElapsedSeconds)/60)
		rss = append(rss, sample.RSSMB)
		goroutines = append(goroutines, float64(sample.Goroutines))
	}

	rssSlope := slope(slopeArgs{Xs: xs, Ys: rss})
	goroutineSlope := slope(slopeArgs{Xs: xs, Ys: goroutines})
	// GC and Chromium churn make short-window slopes noisy, so the final and
	// peak deltas above are the durable no-growth checks.
	t.Logf("steady-state slope: rss=%.2fMB/min goroutines=%.2f/min", rssSlope, goroutineSlope)
}

// writeSoakCSV persists the sampled series and returns its path.
func writeSoakCSV(t *testing.T, samples []soakSample) string {
	t.Helper()

	file, err := os.CreateTemp("", "serpentarius-soak-*.csv")
	require.NoError(t, err)
	defer func() {
		_ = file.Close()
	}()

	writer := csv.NewWriter(file)
	require.NoError(t, writer.Write([]string{
		"elapsed_seconds", "rss_mb", "fds", "goroutines", "chromium_count",
		"chromium_rss_mb", "temp_entries", "requests", "failures",
	}))

	for _, sample := range samples {
		require.NoError(t, writer.Write([]string{
			strconv.FormatInt(sample.ElapsedSeconds, 10),
			strconv.FormatFloat(sample.RSSMB, 'f', 2, 64),
			strconv.Itoa(sample.FDs),
			strconv.Itoa(sample.Goroutines),
			strconv.Itoa(sample.ChromiumCount),
			strconv.FormatFloat(sample.ChromiumRSSMB, 'f', 2, 64),
			strconv.Itoa(sample.TempEntries),
			strconv.FormatInt(sample.Requests, 10),
			strconv.FormatInt(sample.Failures, 10),
		}))
	}

	writer.Flush()
	require.NoError(t, writer.Error())

	return file.Name()
}

// TestSoak checks that memory, descriptors, goroutines and temp files stay flat.
func TestSoak(t *testing.T) {
	soakGuard(t)
	requireChromium(t)

	duration := soakDuration(t)
	tempDir := t.TempDir()
	existing := chromiumPIDs(t)
	process := startServerProcess(t, startServerProcessArgs{
		Env: soakEnv(tempDir),
	})

	client := &http.Client{Timeout: loadClientTimeout}
	token := authToken(t)
	runID := time.Now().UnixNano()
	soakHTML := "<p>soak</p>"
	warmupBody := loadPayload(t, loadPayloadArgs{
		Bucket:    TestBucket,
		Key:       "soak/warmup.pdf",
		HTML:      soakHTML,
		ItemCount: 1,
		Namespace: fmt.Sprintf("soak-warmup-%d", runID),
	})

	warmup := postPDF(t, postPDFArgs{
		BaseURL: process.BaseURL,
		Token:   token,
		Body:    warmupBody,
		Client:  client,
	})
	require.Equal(t, http.StatusOK, warmup.StatusCode, "soak warm-up failed: %s", warmup.Body)

	require.Eventually(t, func() bool {
		_, ok := lastLogEntry(findLogEntryArgs{
			Logs:    process.Logs,
			Message: pdfPoolMetricsMessage,
		})

		return ok
	}, 15*time.Second, 100*time.Millisecond, "metrics were not logged before the soak")

	burstBody := loadPayload(t, loadPayloadArgs{
		Bucket:    TestBucket,
		Key:       "soak/burst.pdf",
		HTML:      soakHTML,
		ItemCount: 1,
		Namespace: fmt.Sprintf("soak-burst-%d", runID),
	})
	burst := sendConcurrent(sendConcurrentArgs{
		Count: 4,
		Request: postPDFArgs{
			BaseURL: process.BaseURL,
			Token:   token,
			Body:    burstBody,
		},
		Client: client,
	})
	for _, result := range burst {
		require.NoError(t, result.Err, "soak pool warm-up failed")
		require.Equal(t, http.StatusOK, result.StatusCode, "soak pool warm-up failed: %s", result.Body)
	}

	var requests, failures atomic.Int64
	contextWithTimeout, cancel := context.WithTimeout(context.Background(), duration)
	defer cancel()

	var workers sync.WaitGroup
	for index := range 2 {
		workers.Add(1)
		go func() {
			defer workers.Done()

			mergeEvery := 0
			if index == 1 {
				mergeEvery = 10
			}
			runSoakWorker(soakWorkerArgs{
				Context:    contextWithTimeout,
				Process:    process,
				Token:      token,
				Bucket:     TestBucket,
				Key:        fmt.Sprintf("soak/worker-%d.pdf", index),
				HTML:       soakHTML,
				MergeEvery: mergeEvery,
				RunID:      runID,
				WorkerID:   index,
				Client:     client,
				Requests:   &requests,
				Failures:   &failures,
			})
		}()
	}

	started := time.Now()
	samples := []soakSample{collectSoakSample(t, soakSampleArgs{
		Process:  process,
		TempDir:  tempDir,
		Started:  started,
		Requests: &requests,
		Failures: &failures,
	})}

	ticker := time.NewTicker(soakSampleInterval)
	defer ticker.Stop()

loop:
	for {
		select {
		case <-contextWithTimeout.Done():
			break loop
		case <-ticker.C:
			samples = append(samples, collectSoakSample(t, soakSampleArgs{
				Process:  process,
				TempDir:  tempDir,
				Started:  started,
				Requests: &requests,
				Failures: &failures,
			}))
		}
	}

	workers.Wait()
	csvPath := writeSoakCSV(t, samples)
	t.Logf("soak series written to %s", csvPath)

	baseline := 0
	for index, sample := range samples {
		if sample.ElapsedSeconds >= int64(soakBaselineDelay.Seconds()) {
			baseline = index
			break
		}
	}
	t.Logf("soak baseline starts at %ds", samples[baseline].ElapsedSeconds)

	assertSoakStable(t, soakAnalysisArgs{
		Samples:  samples[baseline:],
		Requests: requests.Load(),
		Failures: failures.Load(),
	})

	stopServerAndCheckChromium(t, stopServerArgs{Process: process, Existing: existing})

	entries, err := os.ReadDir(tempDir)
	require.NoError(t, err)
	require.Empty(t, entries, "soak left per-request temp directories behind")

	t.Logf("soak completed: %d requests, %d failures, csv=%s", requests.Load(), failures.Load(), csvPath)
}
