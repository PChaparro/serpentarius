package rodpool

import "sync/atomic"

// Snapshot is a point-in-time view of pool gauges and cumulative counters.
type Snapshot struct {
	Browsers        int
	Pages           int
	PagesIdle       int
	QueueDepth      int
	QueueCapacity   int
	Acquires        int64
	ReleasesIdle    int64
	ReleasesDropped int64
	AcquireRejected int64
	Evictions       int64
	CloseTimeouts   int64
}

// poolMetrics holds counters that do not need the pool mutex.
type poolMetrics struct {
	acquires        atomic.Int64
	releasesIdle    atomic.Int64
	releasesDropped atomic.Int64
	acquireRejected atomic.Int64
	evictions       atomic.Int64
	closeTimeouts   atomic.Int64
}
