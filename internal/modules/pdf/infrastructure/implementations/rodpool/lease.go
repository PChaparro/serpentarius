package rodpool

import (
	"sync"

	"github.com/go-rod/rod"
)

// Lease grants exclusive use of a page. Release must be called when the work
// that uses Page finishes.
type Lease struct {
	Page *rod.Page

	release func(ReleaseArgs)
	once    sync.Once
}

// ReleaseArgs describes how the leased page leaves the pool.
type ReleaseArgs struct {
	// Healthy reports whether the page can be reused.
	Healthy bool
	// Reason identifies why an unhealthy page is discarded.
	Reason string
}

// Release returns the page to the pool. Repeated calls have no effect.
func (l *Lease) Release(args ReleaseArgs) {
	if l == nil {
		return
	}

	l.once.Do(func() {
		l.release(args)
	})
}
