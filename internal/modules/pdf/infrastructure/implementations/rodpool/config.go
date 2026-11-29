package rodpool

import (
	"fmt"
	"time"
)

// Config configures a Pool. Capacity, timeout and recycle values are required;
// the environment layer resolves defaults and auto sizing before constructing a Pool.
type Config struct {
	ChromiumBinaryPath string
	Sandbox            bool
	Browsers           int
	TabsPerBrowser     int
	// MinBrowsers keeps at least this many empty browsers warm instead of
	// closing them on the browser idle timeout.
	MinBrowsers        int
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

// validate rejects incomplete or impossible configurations.
func (c Config) validate() error {
	if c.Browsers < 1 {
		return fmt.Errorf("%w: browsers must be one or greater", ErrInvalidConfig)
	}
	if c.TabsPerBrowser < 1 {
		return fmt.Errorf("%w: tabs per browser must be one or greater", ErrInvalidConfig)
	}
	if c.MinBrowsers < 0 {
		return fmt.Errorf("%w: minimum browsers must not be negative", ErrInvalidConfig)
	}
	if c.MinBrowsers > c.Browsers {
		return fmt.Errorf("%w: minimum browsers must not exceed browsers", ErrInvalidConfig)
	}
	if c.QueueMax < 1 {
		return fmt.Errorf("%w: queue max must be one or greater", ErrInvalidConfig)
	}
	if c.AcquireTimeout <= 0 {
		return fmt.Errorf("%w: acquire timeout must be greater than zero", ErrInvalidConfig)
	}
	if c.PageIdleTimeout <= 0 {
		return fmt.Errorf("%w: page idle timeout must be greater than zero", ErrInvalidConfig)
	}
	if c.BrowserIdleTimeout <= 0 {
		return fmt.Errorf("%w: browser idle timeout must be greater than zero", ErrInvalidConfig)
	}
	if c.CloseTimeout <= 0 {
		return fmt.Errorf("%w: close timeout must be greater than zero", ErrInvalidConfig)
	}
	if c.PageMaxRenders < 1 {
		return fmt.Errorf("%w: page max renders must be one or greater", ErrInvalidConfig)
	}
	if c.PageMaxAge <= 0 {
		return fmt.Errorf("%w: page max age must be greater than zero", ErrInvalidConfig)
	}
	if c.BrowserMaxRenders < 1 {
		return fmt.Errorf("%w: browser max renders must be one or greater", ErrInvalidConfig)
	}
	if c.BrowserMaxAge <= 0 {
		return fmt.Errorf("%w: browser max age must be greater than zero", ErrInvalidConfig)
	}

	return nil
}

func (c Config) capacity() int {
	return c.Browsers * c.TabsPerBrowser
}
