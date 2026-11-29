package implementations

import (
	"runtime"
	"sync"
	"time"

	sharedUtilities "github.com/PChaparro/serpentarius/internal/modules/shared/utilities"
)

// pdfMetrics holds request-level counters and per-interval latencies.
type pdfMetrics struct {
	mu sync.Mutex

	rendersStarted int64
	rendersOK      int64
	rendersFailed  int64
	renderTimeouts int64
	outputBytes    int64

	intervalStarted   int64
	intervalOK        int64
	intervalFailed    int64
	intervalTimeouts  int64
	intervalOutput    int64
	intervalRenderMS  int64
	intervalRenderMax int64
	intervalPoolMS    int64
	intervalPoolMax   int64
}

// pdfMetricsSnapshot is a point-in-time view of the cumulative request counters.
type pdfMetricsSnapshot struct {
	rendersStarted int64
	rendersOK      int64
	rendersFailed  int64
	renderTimeouts int64
	outputBytes    int64
}

// pdfMetricsInterval is the delta since the previous metrics log.
type pdfMetricsInterval struct {
	RendersStarted  int64
	RendersOK       int64
	RendersFailed   int64
	RenderTimeouts  int64
	OutputBytes     int64
	RenderTotalMS   int64
	RenderMaxMS     int64
	PoolWaitTotalMS int64
	PoolWaitMaxMS   int64
}

// startRender counts a started item render.
func (m *pdfMetrics) startRender() {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.rendersStarted++
	m.intervalStarted++
}

// finishRenderArgs holds the inputs for finishRender.
type finishRenderArgs struct {
	DurationMS int64
	Healthy    bool
}

// finishRender records an item duration and whether it succeeded.
func (m *pdfMetrics) finishRender(args finishRenderArgs) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if args.DurationMS > m.intervalRenderMax {
		m.intervalRenderMax = args.DurationMS
	}
	m.intervalRenderMS += args.DurationMS

	if args.Healthy {
		m.rendersOK++
		m.intervalOK++
		return
	}

	m.rendersFailed++
	m.intervalFailed++
}

// observePoolWait records how long an item waited for a page.
func (m *pdfMetrics) observePoolWait(milliseconds int64) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if milliseconds > m.intervalPoolMax {
		m.intervalPoolMax = milliseconds
	}
	m.intervalPoolMS += milliseconds
}

// addRenderTimeout counts an item whose context deadline expired.
func (m *pdfMetrics) addRenderTimeout() {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.renderTimeouts++
	m.intervalTimeouts++
}

// addOutputBytes adds the size of a completed PDF.
func (m *pdfMetrics) addOutputBytes(bytes int64) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.outputBytes += bytes
	m.intervalOutput += bytes
}

// snapshot reads the cumulative counters.
func (m *pdfMetrics) snapshot() pdfMetricsSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()

	return pdfMetricsSnapshot{
		rendersStarted: m.rendersStarted,
		rendersOK:      m.rendersOK,
		rendersFailed:  m.rendersFailed,
		renderTimeouts: m.renderTimeouts,
		outputBytes:    m.outputBytes,
	}
}

// takeInterval returns the metrics accumulated since the previous call and resets them.
func (m *pdfMetrics) takeInterval() pdfMetricsInterval {
	m.mu.Lock()
	defer m.mu.Unlock()

	interval := pdfMetricsInterval{
		RendersStarted:  m.intervalStarted,
		RendersOK:       m.intervalOK,
		RendersFailed:   m.intervalFailed,
		RenderTimeouts:  m.intervalTimeouts,
		OutputBytes:     m.intervalOutput,
		RenderTotalMS:   m.intervalRenderMS,
		RenderMaxMS:     m.intervalRenderMax,
		PoolWaitTotalMS: m.intervalPoolMS,
		PoolWaitMaxMS:   m.intervalPoolMax,
	}

	m.intervalStarted = 0
	m.intervalOK = 0
	m.intervalFailed = 0
	m.intervalTimeouts = 0
	m.intervalOutput = 0
	m.intervalRenderMS = 0
	m.intervalRenderMax = 0
	m.intervalPoolMS = 0
	m.intervalPoolMax = 0

	return interval
}

// startMetrics launches the periodic pool metrics logger when enabled.
func (g *PDFGeneratorRod) startMetrics() {
	if g.metricsInterval <= 0 {
		return
	}

	g.metricsStop = make(chan struct{})
	g.metricsDone = make(chan struct{})

	go g.logMetricsLoop()
}

// stopMetrics stops the periodic logger and waits for it to exit.
func (g *PDFGeneratorRod) stopMetrics() {
	if g.metricsStop == nil {
		return
	}

	g.metricsStopOnce.Do(func() {
		close(g.metricsStop)
	})
	<-g.metricsDone
}

// logMetricsLoop logs pool and render metrics every interval.
func (g *PDFGeneratorRod) logMetricsLoop() {
	defer close(g.metricsDone)

	ticker := time.NewTicker(g.metricsInterval)
	defer ticker.Stop()

	lastPool := g.pool.Metrics()

	for {
		select {
		case <-ticker.C:
			interval := g.metrics.takeInterval()
			acquire := g.pool.TakeAcquireWaitInterval()
			pool := g.pool.Metrics()

			acquireTimeouts := counterDelta(counterDeltaArgs{
				Current:  pool.AcquireTimeouts,
				Previous: lastPool.AcquireTimeouts,
			})
			closeTimeouts := counterDelta(counterDeltaArgs{
				Current:  pool.CloseTimeouts,
				Previous: lastPool.CloseTimeouts,
			})
			evictions := counterDelta(counterDeltaArgs{
				Current:  pool.Evictions,
				Previous: lastPool.Evictions,
			})
			acquireRejected := counterDelta(counterDeltaArgs{
				Current:  pool.AcquireRejected,
				Previous: lastPool.AcquireRejected,
			})

			sharedUtilities.GetLogger().WithFields(map[string]any{
				"goroutines":          runtime.NumGoroutine(),
				"browsers_active":     pool.Browsers,
				"pages_total":         pool.Pages,
				"pages_in_use":        pool.Pages - pool.PagesIdle,
				"pages_idle":          pool.PagesIdle,
				"queue_depth":         pool.QueueDepth,
				"queue_capacity":      pool.QueueCapacity,
				"renders_started":     interval.RendersStarted,
				"renders_ok":          interval.RendersOK,
				"renders_failed":      interval.RendersFailed,
				"timeouts":            acquireTimeouts + interval.RenderTimeouts + closeTimeouts,
				"acquire_timeouts":    acquireTimeouts,
				"render_timeouts":     interval.RenderTimeouts,
				"close_timeouts":      closeTimeouts,
				"evictions":           evictions,
				"acquire_rejected":    acquireRejected,
				"acquire_wait_ms_avg": average(averageArgs{Total: acquire.TotalMS, Count: acquire.Acquires}),
				"acquire_wait_ms_max": acquire.MaxMS,
				"render_ms_avg":       average(averageArgs{Total: interval.RenderTotalMS, Count: interval.RendersStarted}),
				"render_ms_max":       interval.RenderMaxMS,
				"pool_wait_ms_avg":    average(averageArgs{Total: interval.PoolWaitTotalMS, Count: interval.RendersStarted}),
				"pool_wait_ms_max":    interval.PoolWaitMaxMS,
				"output_bytes":        interval.OutputBytes,
			}).Info("pdf_pool_metrics")

			lastPool = pool
		case <-g.metricsStop:
			return
		}
	}
}

// counterDeltaArgs holds the inputs for counterDelta.
type counterDeltaArgs struct {
	Current  int64
	Previous int64
}

// counterDelta returns the non-negative increase since the previous snapshot.
func counterDelta(args counterDeltaArgs) int64 {
	if args.Current < args.Previous {
		return args.Current
	}

	return args.Current - args.Previous
}

// averageArgs holds the inputs for average.
type averageArgs struct {
	Total int64
	Count int64
}

// average returns the mean of total over count, or zero when count is zero.
func average(args averageArgs) int64 {
	if args.Count <= 0 {
		return 0
	}

	return args.Total / args.Count
}
