// Package rodpool manages a bounded set of Chromium browsers and pages.
// Callers borrow a page through a Lease and must release it when done.
package rodpool

import "errors"

var (
	// ErrPoolClosed reports that the pool no longer accepts acquisitions.
	ErrPoolClosed = errors.New("rodpool: pool is closed")
	// ErrQueueFull reports that the acquisition queue reached its limit.
	ErrQueueFull = errors.New("rodpool: queue is full")
	// ErrAcquireTimeout reports that no page became available in time.
	ErrAcquireTimeout = errors.New("rodpool: acquire timed out")
	// ErrInvalidConfig reports an unusable pool configuration.
	ErrInvalidConfig = errors.New("rodpool: invalid config")

	errNoCapacity     = errors.New("rodpool: no page capacity available")
	errBrowserEvicted = errors.New("rodpool: browser was evicted")
)
