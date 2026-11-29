package rodpool

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type acquireResult struct {
	lease *Lease
	err   error
}

func chromiumPath(t *testing.T) string {
	t.Helper()

	if path := os.Getenv("CHROMIUM_BINARY_PATH"); path != "" {
		return path
	}

	for _, candidate := range []string{"/usr/bin/chromium", "/usr/bin/chromium-browser"} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}

	t.Skip("Chromium binary not found; set CHROMIUM_BINARY_PATH")
	return ""
}

// newTestPool builds a one-page pool that is shut down when the test ends.
func newTestPool(t *testing.T, mutate func(config *Config)) *Pool {
	t.Helper()

	config := Config{
		ChromiumBinaryPath: chromiumPath(t),
		Sandbox:            false,
		Browsers:           1,
		TabsPerBrowser:     1,
		QueueMax:           1,
		AcquireTimeout:     3 * time.Second,
		PageIdleTimeout:    time.Minute,
		BrowserIdleTimeout: time.Minute,
		CloseTimeout:       5 * time.Second,
		PageMaxRenders:     100,
		PageMaxAge:         time.Hour,
		BrowserMaxRenders:  500,
		BrowserMaxAge:      time.Hour,
	}
	if mutate != nil {
		mutate(&config)
	}

	pool, err := New(config)
	require.NoError(t, err)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		require.NoError(t, pool.Shutdown(ctx))
	})

	return pool
}

// acquire takes a lease or fails the test.
func acquire(t *testing.T, pool *Pool) *Lease {
	t.Helper()

	lease, err := pool.Acquire(context.Background())
	require.NoError(t, err)

	return lease
}

// waitForQueueDepth blocks until the pool reports the expected number of waiters.
func waitForQueueDepth(t *testing.T, pool *Pool, depth int) {
	t.Helper()

	require.Eventually(t, func() bool {
		return pool.Metrics().QueueDepth == depth
	}, 5*time.Second, 10*time.Millisecond)
}

func TestPoolReusesIdlePage(t *testing.T) {
	pool := newTestPool(t, nil)

	lease := acquire(t, pool)
	targetID := lease.Page.TargetID
	lease.Release(ReleaseArgs{Healthy: true})

	snapshot := pool.Metrics()
	require.Equal(t, int64(1), snapshot.ReleasesIdle)
	require.Equal(t, 1, snapshot.PagesIdle)

	next := acquire(t, pool)
	require.Equal(t, targetID, next.Page.TargetID)
	next.Release(ReleaseArgs{Healthy: true})
}

func TestLeaseReleaseIsIdempotent(t *testing.T) {
	pool := newTestPool(t, func(config *Config) {
		config.AcquireTimeout = 200 * time.Millisecond
	})

	lease := acquire(t, pool)

	released := make(chan struct{})
	go func() {
		lease.Release(ReleaseArgs{Healthy: true})
		lease.Release(ReleaseArgs{Healthy: true})
		close(released)
	}()

	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("second Release blocked")
	}

	require.Equal(t, int64(1), pool.Metrics().ReleasesIdle)

	next := acquire(t, pool)
	extra, err := pool.Acquire(context.Background())
	if extra != nil {
		extra.Release(ReleaseArgs{Healthy: true})
	}
	require.ErrorIs(t, err, ErrAcquireTimeout)

	next.Release(ReleaseArgs{Healthy: true})
}

func TestPoolWakeWaiterOnRelease(t *testing.T) {
	pool := newTestPool(t, nil)

	lease := acquire(t, pool)
	targetID := lease.Page.TargetID

	waiter := make(chan acquireResult, 1)
	go func() {
		next, err := pool.Acquire(context.Background())
		waiter <- acquireResult{
			lease: next,
			err:   err,
		}
	}()

	waitForQueueDepth(t, pool, 1)
	lease.Release(ReleaseArgs{Healthy: true})

	select {
	case result := <-waiter:
		require.NoError(t, result.err)
		require.Equal(t, targetID, result.lease.Page.TargetID)
		result.lease.Release(ReleaseArgs{Healthy: true})
	case <-time.After(10 * time.Second):
		t.Fatal("waiter did not receive the released page")
	}
}

func TestPoolFillsCapacityConcurrently(t *testing.T) {
	pool := newTestPool(t, func(config *Config) {
		// Waiters only exercise the capacity wake-up path while the queue can
		// hold all of them; otherwise they fail immediately with ErrQueueFull.
		config.TabsPerBrowser = 4
		config.QueueMax = 8
		config.AcquireTimeout = 20 * time.Second
	})

	const leaseCount = 4
	leases := make(chan *Lease, leaseCount)
	errs := make(chan error, leaseCount)

	var wg sync.WaitGroup
	for range leaseCount {
		wg.Add(1)
		go func() {
			defer wg.Done()

			lease, err := pool.Acquire(context.Background())
			if err != nil {
				errs <- err
				return
			}

			leases <- lease
		}()
	}
	wg.Wait()
	close(leases)
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}

	count := 0
	targets := make(map[string]struct{}, leaseCount)
	for lease := range leases {
		count++
		targets[string(lease.Page.TargetID)] = struct{}{}
		lease.Release(ReleaseArgs{Healthy: true})
	}

	require.Equal(t, leaseCount, count)
	require.Len(t, targets, leaseCount)
	require.Equal(t, leaseCount, pool.Metrics().PagesIdle)
}

func TestPoolRejectsWhenQueueFull(t *testing.T) {
	pool := newTestPool(t, nil)

	lease := acquire(t, pool)

	waiter := make(chan error, 1)
	go func() {
		next, err := pool.Acquire(context.Background())
		if next != nil {
			next.Release(ReleaseArgs{Healthy: true})
		}
		waiter <- err
	}()

	waitForQueueDepth(t, pool, 1)

	_, err := pool.Acquire(context.Background())
	require.ErrorIs(t, err, ErrQueueFull)

	lease.Release(ReleaseArgs{Healthy: true})

	select {
	case err := <-waiter:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("waiter did not receive the released page")
	}
}

func TestPoolTimeoutDoesNotLeakCapacity(t *testing.T) {
	pool := newTestPool(t, func(config *Config) {
		config.AcquireTimeout = 200 * time.Millisecond
	})

	lease := acquire(t, pool)

	_, err := pool.Acquire(context.Background())
	require.ErrorIs(t, err, ErrAcquireTimeout)
	require.Equal(t, int64(1), pool.Metrics().AcquireRejected)
	require.Equal(t, int64(1), pool.Metrics().AcquireTimeouts)

	lease.Release(ReleaseArgs{Healthy: true})

	next := acquire(t, pool)
	next.Release(ReleaseArgs{Healthy: true})
}

func TestPoolReplacesKilledBrowser(t *testing.T) {
	pool := newTestPool(t, func(config *Config) {
		config.CloseTimeout = 2 * time.Second
	})

	lease := acquire(t, pool)
	targetID := lease.Page.TargetID

	pool.mu.Lock()
	var victim *browserInstance
	for _, browser := range pool.browsers {
		victim = browser
	}
	pool.mu.Unlock()
	require.NotNil(t, victim)

	victim.kill()
	lease.Release(ReleaseArgs{
		Healthy: false,
		Reason:  "test kill",
	})

	next := acquire(t, pool)
	require.NotEqual(t, targetID, next.Page.TargetID)
	require.GreaterOrEqual(t, pool.Metrics().Evictions, int64(1))
	next.Release(ReleaseArgs{Healthy: true})
}

func TestPoolShutdownWaitsForLease(t *testing.T) {
	pool := newTestPool(t, nil)

	lease := acquire(t, pool)

	shutdown := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		shutdown <- pool.Shutdown(ctx)
	}()

	require.Eventually(t, func() bool {
		pending, err := pool.Acquire(context.Background())
		if pending != nil {
			pending.Release(ReleaseArgs{Healthy: true})
		}
		return errors.Is(err, ErrPoolClosed)
	}, 5*time.Second, 10*time.Millisecond)

	lease.Release(ReleaseArgs{Healthy: true})

	select {
	case err := <-shutdown:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("shutdown did not finish after the lease was released")
	}
}

func TestPoolShutdownDeadlineForcesClose(t *testing.T) {
	pool := newTestPool(t, func(config *Config) {
		config.CloseTimeout = 2 * time.Second
	})

	lease := acquire(t, pool)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	err := pool.Shutdown(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	_, err = pool.Acquire(context.Background())
	require.ErrorIs(t, err, ErrPoolClosed)

	lease.Release(ReleaseArgs{Healthy: true})
}

func TestPoolExpiresIdlePageAndBrowser(t *testing.T) {
	pool := newTestPool(t, func(config *Config) {
		config.PageIdleTimeout = 100 * time.Millisecond
		config.BrowserIdleTimeout = 100 * time.Millisecond
	})

	lease := acquire(t, pool)
	lease.Release(ReleaseArgs{Healthy: true})

	require.Eventually(t, func() bool {
		snapshot := pool.Metrics()
		return snapshot.Pages == 0 && snapshot.Browsers == 0
	}, 10*time.Second, 50*time.Millisecond)
}

func TestPoolKeepsMinimumBrowserWarm(t *testing.T) {
	pool := newTestPool(t, func(config *Config) {
		config.MinBrowsers = 1
		config.PageIdleTimeout = 100 * time.Millisecond
		config.BrowserIdleTimeout = 100 * time.Millisecond
	})

	lease := acquire(t, pool)
	lease.Release(ReleaseArgs{Healthy: true})

	require.Eventually(t, func() bool {
		snapshot := pool.Metrics()
		return snapshot.Pages == 0 && snapshot.Browsers == 1
	}, 10*time.Second, 50*time.Millisecond)

	require.Never(t, func() bool {
		return pool.Metrics().Browsers == 0
	}, 300*time.Millisecond, 50*time.Millisecond)
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	valid := Config{
		Browsers:           1,
		TabsPerBrowser:     1,
		QueueMax:           1,
		AcquireTimeout:     time.Second,
		PageIdleTimeout:    time.Minute,
		BrowserIdleTimeout: time.Minute,
		CloseTimeout:       time.Second,
		PageMaxRenders:     1,
		PageMaxAge:         time.Minute,
		BrowserMaxRenders:  1,
		BrowserMaxAge:      time.Minute,
	}

	cases := map[string]func(*Config){
		"zero browsers":             func(c *Config) { c.Browsers = 0 },
		"zero tabs per browser":     func(c *Config) { c.TabsPerBrowser = 0 },
		"negative minimum browsers": func(c *Config) { c.MinBrowsers = -1 },
		"minimum above browsers":    func(c *Config) { c.MinBrowsers = 2 },
		"zero queue max":            func(c *Config) { c.QueueMax = 0 },
		"zero acquire timeout":      func(c *Config) { c.AcquireTimeout = 0 },
		"zero page idle timeout":    func(c *Config) { c.PageIdleTimeout = 0 },
		"zero browser idle timeout": func(c *Config) { c.BrowserIdleTimeout = 0 },
		"zero close timeout":        func(c *Config) { c.CloseTimeout = 0 },
		"zero page max renders":     func(c *Config) { c.PageMaxRenders = 0 },
		"zero page max age":         func(c *Config) { c.PageMaxAge = 0 },
		"zero browser max renders":  func(c *Config) { c.BrowserMaxRenders = 0 },
		"zero browser max age":      func(c *Config) { c.BrowserMaxAge = 0 },
	}

	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			config := valid
			mutate(&config)

			_, err := New(config)
			require.ErrorIs(t, err, ErrInvalidConfig)
		})
	}
}
