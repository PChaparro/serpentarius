package rodpool

import (
	"fmt"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/rs/xid"
)

// browserInstance tracks one Chromium process and the page slots reserved in it.
type browserInstance struct {
	id             string
	launcher       *launcher.Launcher
	browser        *rod.Browser
	pages          map[*pageInstance]struct{}
	slots          int
	renders        int
	createdAt      time.Time
	idleTimer      *time.Timer
	idleGeneration uint64
	removed        bool
	closeOnce      sync.Once
}

// newBrowser launches Chromium and connects rod to its control endpoint.
func newBrowser(config Config) (*browserInstance, error) {
	browserLauncher := launcher.New().
		Headless(true).
		Leakless(true).
		NoSandbox(!config.Sandbox).
		Set("disable-gpu", "1").
		Set("disable-dev-shm-usage", "1").
		Set("disable-extensions", "1")
	if config.ChromiumBinaryPath != "" {
		browserLauncher = browserLauncher.Bin(config.ChromiumBinaryPath)
	}

	controlURL, err := browserLauncher.Launch()
	if err != nil {
		browserLauncher.Kill()
		return nil, fmt.Errorf("launch Chromium: %w", err)
	}

	browser := rod.New().ControlURL(controlURL)
	if err := browser.Connect(); err != nil {
		browserLauncher.Kill()
		return nil, fmt.Errorf("connect to Chromium: %w", err)
	}

	return &browserInstance{
		id:        xid.New().String(),
		launcher:  browserLauncher,
		browser:   browser,
		pages:     make(map[*pageInstance]struct{}),
		createdAt: time.Now(),
	}, nil
}

func (b *browserInstance) close() {
	b.closeOnce.Do(func() {
		_ = b.browser.Close()
	})
}

func (b *browserInstance) kill() {
	b.launcher.Kill()
}

// healthy pings the browser before evicting it, so a dead CDP connection is
// treated as a browser failure rather than a single poisoned page.
func (b *browserInstance) healthy(timeout time.Duration) bool {
	_, err := b.browser.Timeout(timeout).Version()
	return err == nil
}

func (b *browserInstance) recyclable(config Config) bool {
	return b.renders >= config.BrowserMaxRenders || time.Since(b.createdAt) >= config.BrowserMaxAge
}
