package rodpool

import "sync/atomic"

// Snapshot is a point-in-time view of pool gauges and cumulative counters.
type Snapshot struct {
	Browsers           int
	Pages              int
	PagesIdle          int
	QueueDepth         int
	QueueCapacity      int
	Acquires           int64
	AcquireTimeouts    int64
	AcquireWaitTotalMS int64
	AcquireWaitMaxMS   int64
	ReleasesIdle       int64
	ReleasesDropped    int64
	AcquireRejected    int64
	Evictions          int64
	CloseTimeouts      int64
}

// poolMetrics holds counters that do not need the pool mutex.
type poolMetrics struct {
	acquires               atomic.Int64
	acquireTimeouts        atomic.Int64
	acquireWaitMS          atomic.Int64
	acquireWaitMax         atomic.Int64
	intervalAcquires       atomic.Int64
	intervalAcquireWaitMS  atomic.Int64
	intervalAcquireWaitMax atomic.Int64
	releasesIdle           atomic.Int64
	releasesDropped        atomic.Int64
	acquireRejected        atomic.Int64
	evictions              atomic.Int64
	closeTimeouts          atomic.Int64
}

// AcquireWaitInterval carries the acquire latency accumulated since the last read.
type AcquireWaitInterval struct {
	Acquires int64
	TotalMS  int64
	MaxMS    int64
}

// TakeAcquireWaitInterval returns and resets the acquire latency interval.
func (p *Pool) TakeAcquireWaitInterval() AcquireWaitInterval {
	return AcquireWaitInterval{
		Acquires: p.metrics.intervalAcquires.Swap(0),
		TotalMS:  p.metrics.intervalAcquireWaitMS.Swap(0),
		MaxMS:    p.metrics.intervalAcquireWaitMax.Swap(0),
	}
}

// observeAcquireWait records a successful acquire wait and keeps the maximum.
func (m *poolMetrics) observeAcquireWait(milliseconds int64) {
	m.acquireWaitMS.Add(milliseconds)
	m.intervalAcquireWaitMS.Add(milliseconds)
	updateMax(updateMaxArgs{
		Maximum:      &m.acquireWaitMax,
		Milliseconds: milliseconds,
	})
	updateMax(updateMaxArgs{
		Maximum:      &m.intervalAcquireWaitMax,
		Milliseconds: milliseconds,
	})
}

// updateMaxArgs holds the inputs for updateMax.
type updateMaxArgs struct {
	Maximum      *atomic.Int64
	Milliseconds int64
}

// updateMax stores Milliseconds when it is greater than the current Maximum.
func updateMax(args updateMaxArgs) {
	for {
		current := args.Maximum.Load()
		if args.Milliseconds <= current {
			return
		}
		if args.Maximum.CompareAndSwap(current, args.Milliseconds) {
			return
		}
	}
}
