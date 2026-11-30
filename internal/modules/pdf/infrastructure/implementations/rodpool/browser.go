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

// chromiumDisableFeatures lists Chromium features disabled at launch. Most stop
// background requests to vendor services; site-per-process and TranslateUI
// repeat rod's defaults because Chromium only honors the last --disable-features
// switch.
var chromiumDisableFeatures = []string{
	// Disables strict site isolation to reduce renderer processes; rod sets this by default.
	"site-per-process",
	// Legacy name of the translate UI feature; rod disables it by default.
	"TranslateUI",
	// Disables page translation (the current name for the old TranslateUI feature).
	"Translate",
	// Disables Media Router (Cast) and its device discovery.
	"MediaRouter",
	// Prevents downloading optimization hints on startup.
	"OptimizationHints",
	// Disables optimization target prediction and its model downloads.
	"OptimizationTargetPrediction",
	// Prevents network time queries to Google's time service on startup.
	"NetworkTimeServiceQuerying",
	// Disables the network quality estimator.
	"NetworkQualityEstimator",
	// Prevents AI Mode eligibility requests on startup.
	"AimEnabled",
	// Prevents preconnects to the default search engine on startup.
	"PreconnectToSearch",
	// Disables autofill server communication.
	"AutofillServerCommunication",
}

// chromiumEnableFeatures keeps rod's default network service features.
var chromiumEnableFeatures = []string{
	// Enables Chromium's network service; rod sets this by default.
	"NetworkService",
	// Runs the network service in the browser process; rod sets this by default.
	"NetworkServiceInProcess",
}

// newLauncher builds the Chromium launcher. Besides the rendering flags, it
// disables the recurring background services that keep an idle browser sending
// vendor requests: serverless platforms such as Railway sleep a service after a
// period without outbound packets, so those requests keep the whole service
// awake.
func newLauncher(config Config) *launcher.Launcher {
	browserLauncher := launcher.New().
		// Runs Chromium without a visible UI or display server.
		Headless(true).
		// Kills the browser if the Go process exits, preventing orphaned Chromium processes.
		Leakless(true).
		// Disables the OS sandbox when the environment disables it.
		NoSandbox(!config.Sandbox).
		// Disables GPU hardware acceleration.
		Set("disable-gpu", "1").
		// Uses /tmp instead of /dev/shm for shared memory, which is often too small in containers.
		Set("disable-dev-shm-usage", "1").
		// Disables extensions.
		Set("disable-extensions", "1").
		// Disables several subsystems that perform background network requests.
		Set("disable-background-networking").
		// Stops the component updater from downloading components such as CRL sets and hyphenation dictionaries.
		Set("disable-component-update").
		// Disables Domain Reliability Monitoring reports.
		Set("disable-domain-reliability").
		// Skips the first-run search engine choice screen.
		Set("disable-search-engine-choice-screen").
		// Disables the background features listed in chromiumDisableFeatures.
		Set("disable-features", chromiumDisableFeatures...).
		// Keeps rod's default network service features from chromiumEnableFeatures.
		Set("enable-features", chromiumEnableFeatures...).
		// Points GCM check-in at about:blank so Chromium does not register with Google's push service.
		Set("gcm-checkin-url", "about:blank").
		// Skips the default-browser check and its infobar.
		Set("no-default-browser-check").
		// Disables hyperlink auditing (`<a ping>`) requests.
		Set("no-pings")

	if config.ChromiumBinaryPath != "" {
		// Uses the configured Chromium executable instead of rod's default.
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
