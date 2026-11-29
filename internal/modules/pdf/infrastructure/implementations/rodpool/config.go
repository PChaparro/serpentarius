package rodpool

import (
	"fmt"
	"runtime"
	"time"
)

const (
	defaultAcquireTimeout     = 10 * time.Second
	defaultPageIdleTimeout    = 30 * time.Second
	defaultBrowserIdleTimeout = 5 * time.Minute
	defaultCloseTimeout       = 5 * time.Second
	defaultPageMaxRenders     = 100
	defaultPageMaxAge         = 30 * time.Minute
	defaultBrowserMaxRenders  = 500
	defaultBrowserMaxAge      = 2 * time.Hour
)

// Config configures a Pool. Browsers and TabsPerBrowser are derived from
// GOMAXPROCS when zero, QueueMax defaults to twice the pool capacity, and zero
// durations or render limits select the package defaults.
type Config struct {
	ChromiumBinaryPath string
	Sandbox            bool
	Browsers           int
	TabsPerBrowser     int
	QueueMax           int
	AcquireTimeout     time.Duration
	PageIdleTimeout    time.Duration
	BrowserIdleTimeout time.Duration
	CloseTimeout       time.Duration
	PageMaxRenders     int
	PageMaxAge         time.Duration
	BrowserMaxRenders  int
	BrowserMaxAge      time.Duration
}

// resolve validates the configuration and fills the derived or default values.
func (c Config) resolve() (Config, error) {
	if c.Browsers < 0 {
		return Config{}, fmt.Errorf("%w: browsers must not be negative", ErrInvalidConfig)
	}
	if c.TabsPerBrowser < 0 {
		return Config{}, fmt.Errorf("%w: tabs per browser must not be negative", ErrInvalidConfig)
	}
	if c.QueueMax < 0 {
		return Config{}, fmt.Errorf("%w: queue max must not be negative", ErrInvalidConfig)
	}
	if c.AcquireTimeout < 0 {
		return Config{}, fmt.Errorf("%w: acquire timeout must not be negative", ErrInvalidConfig)
	}
	if c.PageIdleTimeout < 0 {
		return Config{}, fmt.Errorf("%w: page idle timeout must not be negative", ErrInvalidConfig)
	}
	if c.BrowserIdleTimeout < 0 {
		return Config{}, fmt.Errorf("%w: browser idle timeout must not be negative", ErrInvalidConfig)
	}
	if c.CloseTimeout < 0 {
		return Config{}, fmt.Errorf("%w: close timeout must not be negative", ErrInvalidConfig)
	}
	if c.PageMaxRenders < 0 {
		return Config{}, fmt.Errorf("%w: page max renders must not be negative", ErrInvalidConfig)
	}
	if c.PageMaxAge < 0 {
		return Config{}, fmt.Errorf("%w: page max age must not be negative", ErrInvalidConfig)
	}
	if c.BrowserMaxRenders < 0 {
		return Config{}, fmt.Errorf("%w: browser max renders must not be negative", ErrInvalidConfig)
	}
	if c.BrowserMaxAge < 0 {
		return Config{}, fmt.Errorf("%w: browser max age must not be negative", ErrInvalidConfig)
	}

	c.resolveCapacity()

	if c.QueueMax == 0 {
		c.QueueMax = max(8, 2*c.capacity())
	}
	if c.AcquireTimeout == 0 {
		c.AcquireTimeout = defaultAcquireTimeout
	}
	if c.PageIdleTimeout == 0 {
		c.PageIdleTimeout = defaultPageIdleTimeout
	}
	if c.BrowserIdleTimeout == 0 {
		c.BrowserIdleTimeout = defaultBrowserIdleTimeout
	}
	if c.CloseTimeout == 0 {
		c.CloseTimeout = defaultCloseTimeout
	}
	if c.PageMaxRenders == 0 {
		c.PageMaxRenders = defaultPageMaxRenders
	}
	if c.PageMaxAge == 0 {
		c.PageMaxAge = defaultPageMaxAge
	}
	if c.BrowserMaxRenders == 0 {
		c.BrowserMaxRenders = defaultBrowserMaxRenders
	}
	if c.BrowserMaxAge == 0 {
		c.BrowserMaxAge = defaultBrowserMaxAge
	}

	return c, nil
}

// resolveCapacity derives browsers and tabs per browser from GOMAXPROCS when
// either value is left at zero.
func (c *Config) resolveCapacity() {
	if c.Browsers != 0 && c.TabsPerBrowser != 0 {
		return
	}

	slots := max(1, runtime.GOMAXPROCS(0))
	switch {
	case c.Browsers == 0 && c.TabsPerBrowser == 0:
		c.Browsers = min(4, max(1, slots/2))
		c.TabsPerBrowser = min(2, max(1, ceilDiv(slots, c.Browsers)))
	case c.Browsers == 0:
		c.Browsers = min(4, max(1, ceilDiv(slots, c.TabsPerBrowser)))
	default:
		c.TabsPerBrowser = min(2, max(1, ceilDiv(slots, c.Browsers)))
	}
}

func (c Config) capacity() int {
	return c.Browsers * c.TabsPerBrowser
}

func ceilDiv(dividend, divisor int) int {
	return (dividend + divisor - 1) / divisor
}
