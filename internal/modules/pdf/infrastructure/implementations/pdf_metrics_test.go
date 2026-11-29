package implementations

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPDFMetricsIntervalResets verifies latencies and counters are reported as
// deltas, not cumulative values.
func TestPDFMetricsIntervalResets(t *testing.T) {
	metrics := &pdfMetrics{}

	metrics.startRender()
	metrics.finishRender(finishRenderArgs{DurationMS: 25, Healthy: true})
	metrics.observePoolWait(10)
	metrics.addOutputBytes(1024)

	first := metrics.takeInterval()
	require.Equal(t, int64(1), first.RendersStarted)
	require.Equal(t, int64(1), first.RendersOK)
	require.Equal(t, int64(25), first.RenderTotalMS)
	require.Equal(t, int64(25), first.RenderMaxMS)
	require.Equal(t, int64(10), first.PoolWaitTotalMS)
	require.Equal(t, int64(10), first.PoolWaitMaxMS)
	require.Equal(t, int64(1024), first.OutputBytes)

	second := metrics.takeInterval()
	require.Zero(t, second.RendersStarted)
	require.Zero(t, second.RenderTotalMS)
	require.Zero(t, second.PoolWaitTotalMS)
	require.Zero(t, second.OutputBytes)
}
