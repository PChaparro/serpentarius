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

// chromiumDisableFeatures lists Chromium features that keep contacting vendor
// services in the background. Chromium only honors the last --disable-features
// switch, so this list must also repeat rod's defaults.
var chromiumDisableFeatures = []string{
	"site-per-process",
	"TranslateUI",
	"Translate",
	"MediaRouter",
	"OptimizationHints",
	"OptimizationTargetPrediction",
	"NetworkTimeServiceQuerying",
	"NetworkQualityEstimator",
	"AimEnabled",
	"PreconnectToSearch",
	"AutofillServerCommunication",
}

// chromiumEnableFeatures keeps rod's default network service features.
var chromiumEnableFeatures = []string{
	"NetworkService",
	"NetworkServiceInProcess",
}

// newLauncher builds the Chromium launcher. Besides the rendering flags, it
// disables the background services that keep an idle browser sending vendor
// requests: serverless platforms such as Railway only sleep a service after
// ten minutes without outbound packets, so those requests keep the whole
// service awake.
func newLauncher(config Config) *launcher.Launcher {
	browserLauncher := launcher.New().
		Headless(true).
		Leakless(true).
		NoSandbox(!config.Sandbox).
		Set("disable-gpu", "1").
		Set("disable-dev-shm-usage", "1").
		Set("disable-extensions", "1").
		Set("disable-background-networking").
		Set("disable-component-update").
		Set("disable-domain-reliability").
		Set("disable-search-engine-choice-screen").
		Set("disable-features", chromiumDisableFeatures...).
		Set("enable-features", chromiumEnableFeatures...).
		Set("gcm-checkin-url", "about:blank").
		Set("no-default-browser-check").
		Set("no-pings")

	if config.ChromiumBinaryPath != "" {
		browserLauncher = browserLauncher.Bin(config.ChromiumBinaryPath)
	}

	return browserLauncher
}

// newBrowser launches Chromium and connects rod to its control endpoint.
func newBrowser(config Config) (*browserInstance, error) {
	browserLauncher := newLauncher(config)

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
