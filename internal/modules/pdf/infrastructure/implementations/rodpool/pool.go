package rodpool

import (
	"context"
	"errors"
	"sync"
	"time"

	sharedUtilities "github.com/PChaparro/serpentarius/internal/modules/shared/utilities"
)

const (
	// maxPageCreateAttempts bounds retries after a browser eviction or a failed
	// browser/page creation, so a broken runtime cannot loop forever.
	maxPageCreateAttempts = 2
	// waitForIdleInterval is the polling period used while shutting down.
	waitForIdleInterval = 5 * time.Millisecond
)

// Pool manages Chromium browsers and pages behind a fixed-capacity semaphore.
type Pool struct {
	config   Config
	tokens   chan struct{}
	closedCh chan struct{}
	changed  chan struct{}

	mu              sync.Mutex
	closed          bool
	waiting         int
	pageCount       int
	browserCount    int
	pendingBrowsers int
	idle            []*pageInstance
	browsers        map[string]*browserInstance
	metrics         poolMetrics
}

// New validates the configuration and returns an empty pool.
func New(config Config) (*Pool, error) {
	if err := config.validate(); err != nil {
		return nil, err
	}

	pool := &Pool{
		config:   config,
		tokens:   make(chan struct{}, config.capacity()),
		closedCh: make(chan struct{}),
		changed:  make(chan struct{}),
		browsers: make(map[string]*browserInstance),
	}
	for range config.capacity() {
		pool.tokens <- struct{}{}
	}

	return pool, nil
}

// Acquire waits for a free page and returns its lease.
func (p *Pool) Acquire(ctx context.Context) (lease *Lease, err error) {
	if ctx == nil {
		ctx = context.Background()
	}

	acquireCtx, cancel := context.WithTimeout(ctx, p.config.AcquireTimeout)
	defer cancel()

	started := time.Now()
	defer func() {
		if err == nil {
			p.metrics.observeAcquireWait(time.Since(started).Milliseconds())
		}
	}()

	if err := p.acquireToken(acquireCtx); err != nil {
		p.metrics.acquireRejected.Add(1)
		if errors.Is(err, ErrAcquireTimeout) {
			p.metrics.acquireTimeouts.Add(1)
		}
		return nil, err
	}

	lease, err = p.acquirePage(acquireCtx)
	if err != nil {
		p.putToken()
		p.metrics.acquireRejected.Add(1)
		if errors.Is(err, ErrAcquireTimeout) {
			p.metrics.acquireTimeouts.Add(1)
		}
		return nil, err
	}

	p.metrics.acquires.Add(1)
	p.metrics.intervalAcquires.Add(1)
	return lease, nil
}

// Shutdown rejects new acquisitions and closes every browser once active leases
// are released. If ctx expires first, it forces the remaining resources closed.
func (p *Pool) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.closedCh)
	}
	p.mu.Unlock()

	if err := p.waitForIdle(ctx); err != nil {
		p.forceClose("shutdown deadline")
		return err
	}

	p.mu.Lock()
	pages, browsers := p.collectAllLocked()
	p.mu.Unlock()

	for _, page := range pages {
		p.closePage(closePageArgs{
			page:   page,
			reason: "shutdown",
		})
	}
	for _, browser := range browsers {
		p.closeBrowser(closeBrowserArgs{
			browser: browser,
			reason:  "shutdown",
		})
	}

	return nil
}

// Metrics returns the current gauges and cumulative counters.
func (p *Pool) Metrics() Snapshot {
	p.mu.Lock()
	pages := 0
	for _, browser := range p.browsers {
		pages += len(browser.pages)
	}
	snapshot := Snapshot{
		Browsers:      p.browserCount,
		Pages:         pages,
		PagesIdle:     len(p.idle),
		QueueDepth:    p.waiting,
		QueueCapacity: p.config.QueueMax,
	}
	p.mu.Unlock()

	snapshot.Acquires = p.metrics.acquires.Load()
	snapshot.AcquireTimeouts = p.metrics.acquireTimeouts.Load()
	snapshot.AcquireWaitTotalMS = p.metrics.acquireWaitMS.Load()
	snapshot.AcquireWaitMaxMS = p.metrics.acquireWaitMax.Load()
	snapshot.ReleasesIdle = p.metrics.releasesIdle.Load()
	snapshot.ReleasesDropped = p.metrics.releasesDropped.Load()
	snapshot.AcquireRejected = p.metrics.acquireRejected.Load()
	snapshot.Evictions = p.metrics.evictions.Load()
	snapshot.CloseTimeouts = p.metrics.closeTimeouts.Load()

	return snapshot
}

// acquireToken enforces the queue limit before blocking for capacity.
func (p *Pool) acquireToken(ctx context.Context) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrPoolClosed
	}
	if p.waiting >= p.config.QueueMax {
		p.mu.Unlock()
		return ErrQueueFull
	}

	select {
	case <-p.tokens:
		p.mu.Unlock()
		return nil
	default:
	}

	p.waiting++
	p.mu.Unlock()

	select {
	case <-p.tokens:
	case <-p.closedCh:
		p.decreaseWaiting()
		return ErrPoolClosed
	case <-ctx.Done():
		p.decreaseWaiting()
		return ErrAcquireTimeout
	}

	p.decreaseWaiting()

	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		p.putToken()
		return ErrPoolClosed
	}

	return nil
}

func (p *Pool) decreaseWaiting() {
	p.mu.Lock()
	p.waiting--
	p.mu.Unlock()
}

func (p *Pool) putToken() {
	p.tokens <- struct{}{}
}

// notifyLocked wakes callers waiting for page capacity. The caller must hold p.mu.
func (p *Pool) notifyLocked() {
	close(p.changed)
	p.changed = make(chan struct{})
}

// waitForCapacity blocks until another acquisition, release or eviction changes
// what can be reserved. The caller must not hold p.mu.
func (p *Pool) waitForCapacity(ctx context.Context) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrPoolClosed
	}
	changed := p.changed
	p.mu.Unlock()

	select {
	case <-changed:
		return nil
	case <-p.closedCh:
		return ErrPoolClosed
	case <-ctx.Done():
		return ErrAcquireTimeout
	}
}

func (p *Pool) acquirePage(ctx context.Context) (*Lease, error) {
	var lastErr error
	attempts := 0

	for {
		if ctx.Err() != nil {
			return nil, ErrAcquireTimeout
		}

		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, ErrPoolClosed
		}
		if page := p.takeIdleLocked(); page != nil {
			p.mu.Unlock()
			return p.newLease(page), nil
		}
		reservation, err := p.reserveLocked()
		p.mu.Unlock()
		if errors.Is(err, errNoCapacity) {
			if waitErr := p.waitForCapacity(ctx); waitErr != nil {
				return nil, waitErr
			}
			continue
		}
		if err != nil {
			return nil, err
		}

		browser := reservation.browser
		if reservation.newBrowser {
			browser, err = newBrowser(p.config)
			if err != nil {
				p.abortReservation(reservation)
				lastErr = err
				attempts++
				if attempts >= maxPageCreateAttempts {
					return nil, lastErr
				}
				continue
			}
		}

		page, err := newPage(browser)
		if err != nil {
			if reservation.newBrowser {
				p.abortReservation(reservation)
				p.closeBrowser(closeBrowserArgs{
					browser: browser,
					reason:  "page creation failed",
				})
			} else {
				p.evictBrowser(evictBrowserArgs{
					browser: browser,
					reason:  "page creation failed",
				})
			}
			lastErr = err
			attempts++
			if attempts >= maxPageCreateAttempts {
				return nil, lastErr
			}
			continue
		}

		if err := p.commitPage(commitPageArgs{
			reservation: reservation,
			browser:     browser,
			page:        page,
		}); err != nil {
			p.closePage(closePageArgs{
				page:   page,
				reason: "page commit failed",
			})
			if reservation.newBrowser {
				p.closeBrowser(closeBrowserArgs{
					browser: browser,
					reason:  "page commit failed",
				})
			}
			lastErr = err
			attempts++
			if attempts >= maxPageCreateAttempts {
				return nil, lastErr
			}
			continue
		}

		return p.newLease(page), nil
	}
}

// takeIdleLocked pops the most recently released page so the warmest one is reused first.
func (p *Pool) takeIdleLocked() *pageInstance {
	for len(p.idle) > 0 {
		last := len(p.idle) - 1
		page := p.idle[last]
		p.idle = p.idle[:last]

		if page.idleTimer != nil {
			page.idleTimer.Stop()
			page.idleTimer = nil
		}
		page.idleGeneration++

		if _, tracked := page.browser.pages[page]; !tracked {
			continue
		}

		page.leased = true
		page.renders++
		page.browser.renders++

		return page
	}

	return nil
}

// reserveLocked books capacity before the browser and page are created outside the lock.
func (p *Pool) reserveLocked() (*pageReservation, error) {
	if p.pageCount >= p.config.capacity() {
		return nil, errNoCapacity
	}

	for _, browser := range p.browsers {
		if browser.slots < p.config.TabsPerBrowser {
			browser.slots++
			p.pageCount++

			return &pageReservation{browser: browser}, nil
		}
	}

	if p.browserCount+p.pendingBrowsers < p.config.Browsers {
		p.pendingBrowsers++
		p.pageCount++

		return &pageReservation{newBrowser: true}, nil
	}

	return nil, errNoCapacity
}

func (p *Pool) abortReservation(reservation *pageReservation) {
	p.mu.Lock()
	defer func() {
		p.notifyLocked()
		p.mu.Unlock()
	}()

	if reservation.newBrowser {
		p.pendingBrowsers--
		p.pageCount--
		return
	}
	if reservation.browser.removed {
		return
	}

	reservation.browser.slots--
	p.pageCount--
}

// pageReservation identifies the page slot booked by reserveLocked.
type pageReservation struct {
	browser    *browserInstance
	newBrowser bool
}

// commitPage publishes the page or rolls back the reservation when the pool closed.
func (p *Pool) commitPage(args commitPageArgs) error {
	p.mu.Lock()
	defer func() {
		p.notifyLocked()
		p.mu.Unlock()
	}()

	if p.closed {
		if args.reservation.newBrowser {
			p.pendingBrowsers--
			p.pageCount--
		} else if !args.browser.removed {
			args.browser.slots--
			p.pageCount--
		}

		return ErrPoolClosed
	}
	if !args.reservation.newBrowser && args.browser.removed {
		return errBrowserEvicted
	}

	if args.reservation.newBrowser {
		p.pendingBrowsers--
		p.browserCount++
		args.browser.slots++
		p.browsers[args.browser.id] = args.browser
	}

	if args.browser.idleTimer != nil {
		args.browser.idleTimer.Stop()
		args.browser.idleTimer = nil
	}

	args.browser.pages[args.page] = struct{}{}
	args.browser.renders++
	args.page.leased = true
	args.page.renders++

	return nil
}

// commitPageArgs carries the reservation, browser and page to publish.
type commitPageArgs struct {
	reservation *pageReservation
	browser     *browserInstance
	page        *pageInstance
}

func (p *Pool) newLease(page *pageInstance) *Lease {
	return &Lease{
		Page: page.page,
		release: func(args ReleaseArgs) {
			p.releasePage(releasePageArgs{
				page: page,
				args: args,
			})
		},
	}
}

func (p *Pool) releasePage(args releasePageArgs) {
	page := args.page

	p.mu.Lock()
	if _, tracked := page.browser.pages[page]; !tracked {
		p.mu.Unlock()
		p.putToken()
		return
	}

	reuse := args.args.Healthy &&
		!p.closed &&
		!page.recyclable(p.config) &&
		!page.browser.recyclable(p.config)

	if reuse {
		// The idle page stays tracked and keeps its slot; only a discarded page
		// frees capacity or starts the browser idle timer.
		page.leased = false
		page.idleGeneration++
		generation := page.idleGeneration
		p.idle = append(p.idle, page)
		page.idleTimer = time.AfterFunc(p.config.PageIdleTimeout, func() {
			p.expireIdlePage(pageIdleExpiryArgs{
				page:       page,
				generation: generation,
			})
		})
		p.notifyLocked()
		p.mu.Unlock()

		p.metrics.releasesIdle.Add(1)
		p.putToken()
		return
	}

	delete(page.browser.pages, page)
	page.browser.slots--
	p.pageCount--

	if page.browser.slots == 0 {
		p.scheduleBrowserIdleLocked(page.browser)
	}
	p.notifyLocked()
	p.mu.Unlock()

	p.closePage(closePageArgs{
		page:   page,
		reason: args.args.Reason,
	})
	p.metrics.releasesDropped.Add(1)

	if !args.args.Healthy && !page.browser.healthy(p.config.CloseTimeout) {
		p.evictBrowser(evictBrowserArgs{
			browser: page.browser,
			reason:  "unresponsive browser",
		})
	}

	p.putToken()
}

// releasePageArgs carries the page and the caller's release outcome.
type releasePageArgs struct {
	page *pageInstance
	args ReleaseArgs
}

func (p *Pool) expireIdlePage(args pageIdleExpiryArgs) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}

	page := args.page
	if _, tracked := page.browser.pages[page]; !tracked {
		p.mu.Unlock()
		return
	}
	if page.leased || page.idleGeneration != args.generation {
		p.mu.Unlock()
		return
	}

	p.removeIdleLocked(page)
	page.idleTimer = nil
	delete(page.browser.pages, page)
	page.browser.slots--
	p.pageCount--

	if page.browser.slots == 0 {
		p.scheduleBrowserIdleLocked(page.browser)
	}
	p.notifyLocked()
	p.mu.Unlock()

	p.closePage(closePageArgs{
		page:   page,
		reason: "page idle timeout",
	})
	p.metrics.releasesDropped.Add(1)
}

// pageIdleExpiryArgs identifies an idle page and the timer that fired for it.
type pageIdleExpiryArgs struct {
	page       *pageInstance
	generation uint64
}

func (p *Pool) removeIdleLocked(page *pageInstance) {
	for index := len(p.idle) - 1; index >= 0; index-- {
		if p.idle[index] != page {
			continue
		}

		p.idle = append(p.idle[:index], p.idle[index+1:]...)
		return
	}
}

func (p *Pool) scheduleBrowserIdleLocked(browser *browserInstance) {
	browser.idleGeneration++
	generation := browser.idleGeneration
	if browser.idleTimer != nil {
		browser.idleTimer.Stop()
	}
	browser.idleTimer = time.AfterFunc(p.config.BrowserIdleTimeout, func() {
		p.expireIdleBrowser(browserIdleExpiryArgs{
			browser:    browser,
			generation: generation,
		})
	})
}

func (p *Pool) expireIdleBrowser(args browserIdleExpiryArgs) {
	browser := args.browser

	p.mu.Lock()
	if p.closed || browser.removed || browser.slots > 0 || browser.idleGeneration != args.generation {
		p.mu.Unlock()
		return
	}
	if _, exists := p.browsers[browser.id]; !exists {
		p.mu.Unlock()
		return
	}

	if len(p.browsers) <= p.config.MinBrowsers {
		browser.idleTimer = nil
		p.mu.Unlock()
		return
	}

	delete(p.browsers, browser.id)
	p.browserCount--
	browser.removed = true
	browser.idleTimer = nil
	p.notifyLocked()
	p.mu.Unlock()

	p.closeBrowser(closeBrowserArgs{
		browser: browser,
		reason:  "browser idle timeout",
	})
}

// browserIdleExpiryArgs identifies a browser and the timer that fired for it.
type browserIdleExpiryArgs struct {
	browser    *browserInstance
	generation uint64
}

func (p *Pool) evictBrowser(args evictBrowserArgs) {
	browser := args.browser

	p.mu.Lock()
	if _, exists := p.browsers[browser.id]; !exists {
		p.mu.Unlock()
		return
	}

	delete(p.browsers, browser.id)
	p.browserCount--
	browser.removed = true
	p.pageCount -= browser.slots
	browser.slots = 0
	if browser.idleTimer != nil {
		browser.idleTimer.Stop()
		browser.idleTimer = nil
	}

	pages := make([]*pageInstance, 0, len(browser.pages))
	for page := range browser.pages {
		delete(browser.pages, page)
		if page.idleTimer != nil {
			page.idleTimer.Stop()
			page.idleTimer = nil
		}
		pages = append(pages, page)
	}

	keptIdle := p.idle[:0]
	for _, page := range p.idle {
		if page.browser != browser {
			keptIdle = append(keptIdle, page)
		}
	}
	p.idle = keptIdle
	p.notifyLocked()
	p.mu.Unlock()

	p.metrics.evictions.Add(1)
	for _, page := range pages {
		p.closePage(closePageArgs{
			page:   page,
			reason: args.reason,
		})
	}
	p.closeBrowser(closeBrowserArgs{
		browser: browser,
		reason:  args.reason,
	})
}

// evictBrowserArgs carries the browser to evict and the reason.
type evictBrowserArgs struct {
	browser *browserInstance
	reason  string
}

// closePage closes a page, killing the browser if the close hangs.
func (p *Pool) closePage(args closePageArgs) {
	done := make(chan struct{})
	go func() {
		args.page.close()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(p.config.CloseTimeout):
		p.metrics.closeTimeouts.Add(1)
		sharedUtilities.GetLogger().
			WithField("reason", args.reason).
			Warn("Page close timed out; killing its browser")
		args.page.browser.kill()
	}
}

// closePageArgs carries the page to close and the reason.
type closePageArgs struct {
	page   *pageInstance
	reason string
}

// closeBrowser closes a browser, killing its process if the close hangs.
func (p *Pool) closeBrowser(args closeBrowserArgs) {
	done := make(chan struct{})
	go func() {
		args.browser.close()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(p.config.CloseTimeout):
		p.metrics.closeTimeouts.Add(1)
		sharedUtilities.GetLogger().
			WithField("reason", args.reason).
			Warn("Browser close timed out; killing the process")
		args.browser.kill()
	}
}

// closeBrowserArgs carries the browser to close and the reason.
type closeBrowserArgs struct {
	browser *browserInstance
	reason  string
}

// waitForIdle polls the token count because a returned token is the only signal
// that a lease is fully released; the channel has no completion event.
func (p *Pool) waitForIdle(ctx context.Context) error {
	ticker := time.NewTicker(waitForIdleInterval)
	defer ticker.Stop()

	for {
		if len(p.tokens) == cap(p.tokens) {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (p *Pool) forceClose(reason string) {
	p.mu.Lock()
	pages, browsers := p.collectAllLocked()
	p.mu.Unlock()

	for _, page := range pages {
		p.closePage(closePageArgs{
			page:   page,
			reason: reason,
		})
	}
	for _, browser := range browsers {
		p.closeBrowser(closeBrowserArgs{
			browser: browser,
			reason:  reason,
		})
	}
}

// collectAllLocked detaches every resource so it can be closed without the mutex.
func (p *Pool) collectAllLocked() ([]*pageInstance, []*browserInstance) {
	pages := make([]*pageInstance, 0, p.pageCount)
	p.idle = nil

	browsers := make([]*browserInstance, 0, len(p.browsers))
	for id, browser := range p.browsers {
		browser.removed = true
		if browser.idleTimer != nil {
			browser.idleTimer.Stop()
			browser.idleTimer = nil
		}
		for page := range browser.pages {
			if page.idleTimer != nil {
				page.idleTimer.Stop()
				page.idleTimer = nil
			}
			pages = append(pages, page)
		}
		browser.pages = nil
		browser.slots = 0

		browsers = append(browsers, browser)
		delete(p.browsers, id)
	}

	p.browserCount = 0
	p.pageCount = 0

	return pages, browsers
}
