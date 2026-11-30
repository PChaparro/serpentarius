package infrastructure

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/joho/godotenv"
	"github.com/kelseyhightower/envconfig"
)

const (
	ENVIRONMENT_PRODUCTION  = "production"
	ENVIRONMENT_DEVELOPMENT = "development"
	ENVIRONMENT_TEST        = "test"
)

// PDFSingleItemMode selects how a single-item PDF request is finalized.
type PDFSingleItemMode string

const (
	// PDFSingleItemModeOptimize optimizes the single PDF without merging.
	PDFSingleItemModeOptimize PDFSingleItemMode = "optimize"
	// PDFSingleItemModeFast returns the single PDF without pdfcpu optimization.
	PDFSingleItemModeFast PDFSingleItemMode = "fast"
)

const (
	// Auto-sizing bounds keep one instance within a few Chromium processes.
	autoDefaultBrowsersMax   = 4
	autoDefaultTabsMax       = 2
	autoBrowsersSlotsDivisor = 2

	// Derived request limits add headroom over pool capacity without
	// unbounded queues or per-request fan-out.
	pdfInflightRequestsFloor     = 4
	pdfQueueWaitersFloor         = 8
	pdfCapacityHeadroomFactor    = 2
	pdfItemConcurrencyDefaultMax = 4
	pdfItemConcurrencyDivisor    = 2
)

// PDFPoolSizingSource reports how the effective pool capacity was resolved.
type PDFPoolSizingSource string

const (
	// PDFPoolSizingSourceAuto derives both capacity values from GOMAXPROCS.
	PDFPoolSizingSourceAuto PDFPoolSizingSource = "auto"
	// PDFPoolSizingSourceEnv uses both capacity values from the environment.
	PDFPoolSizingSourceEnv PDFPoolSizingSource = "env"
	// PDFPoolSizingSourceMixed uses one value from the environment and derives the other.
	PDFPoolSizingSourceMixed PDFPoolSizingSource = "mixed"
)

// PDFPoolSizing holds the effective browser and page counts for the PDF pool.
type PDFPoolSizing struct {
	Browsers       int
	TabsPerBrowser int
	Source         PDFPoolSizingSource
}

// EnvironmentSpec holds the configuration for the application environment.
type EnvironmentSpec struct {
	Environment string `split_words:"true" default:"development"` // App environment (development/production)

	// HTTP server
	Port int `split_words:"true" default:"3001"` // HTTP server port

	// Chromium
	ChromiumBinaryPath string `split_words:"true" default:"/usr/bin/chromium-browser"` // Path to Chromium binary
	// ChromiumSandbox enables Chromium's namespace sandbox. Keep it enabled unless the
	// runtime blocks user namespaces (some managed container platforms do).
	ChromiumSandbox bool `split_words:"true" default:"true"` // Enable Chromium sandbox

	// Concurrency
	MaxChromiumBrowsers           int `split_words:"true" default:"0"`   // Max concurrent Chromium browsers; 0 derives from GOMAXPROCS
	MaxChromiumTabsPerBrowser     int `split_words:"true" default:"0"`   // Max tabs per browser; 0 derives from GOMAXPROCS
	MaxChromiumTabIdleSeconds     int `split_words:"true" default:"30"`  // Max seconds a tab can be idle
	MaxChromiumBrowserIdleSeconds int `split_words:"true" default:"300"` // Max seconds a browser can stay warm without pages
	MinWarmChromiumBrowsers       int `split_words:"true" default:"1"`   // Empty browsers kept warm while idle; 0 closes every idle browser

	// PDF request limits
	MaxPDFHTMLBytes        int64 `split_words:"true" envconfig:"MAX_PDF_HTML_BYTES" default:"5242880"`       // Max combined BodyHTML bytes per request (5 MiB)
	MaxPDFJSONBodyBytes    int64 `split_words:"true" envconfig:"MAX_PDF_JSON_BODY_BYTES" default:"12582912"` // Max raw JSON body bytes per request (12 MiB)
	MaxPDFInflightRequests int   `split_words:"true" default:"0"`                                            // Max concurrent HTTP PDF requests; 0 derives from pool capacity
	MaxPDFPoolQueueWaiters int   `split_words:"true" default:"0"`                                            // Max waiters in the page pool queue; 0 derives from pool capacity

	// PDF execution
	MaxPDFItemConcurrencyPerRequest int               `split_words:"true" default:"0"`        // Max concurrent items per request; 0 derives from pool capacity
	PDFAcquireTimeoutSeconds        int               `split_words:"true" default:"10"`       // Max seconds to acquire a page
	PDFItemTimeoutSeconds           int               `split_words:"true" default:"90"`       // Max seconds per item
	PDFSingleItemMode               PDFSingleItemMode `split_words:"true" default:"optimize"` // Single-item mode: optimize or fast
	PDFMetricsIntervalSeconds       int               `split_words:"true" default:"60"`       // Metrics log interval; 0 disables it
	PDFTempDir                      string            `split_words:"true" default:""`         // Temp dir for PDF files; empty uses os.TempDir()

	// PDF page and browser recycling
	MaxPDFPageRenders       int `split_words:"true" default:"100"`  // Max renders per page before recycling
	MaxPDFPageAgeSeconds    int `split_words:"true" default:"1800"` // Max page age before recycling
	MaxPDFBrowserRenders    int `split_words:"true" default:"500"`  // Max renders per browser before recycling
	MaxPDFBrowserAgeSeconds int `split_words:"true" default:"7200"` // Max browser age before recycling

	// AWS S3
	AwsS3EndpointURL   string `split_words:"true" default:"https://s3.amazonaws.com"` // S3 endpoint URL
	AwsAccessKeyID     string `required:"true" split_words:"true"`                    // S3 access key
	AwsSecretAccessKey string `required:"true" split_words:"true"`                    // S3 secret key
	AwsRegion          string `split_words:"true" default:"us-east-1"`                // S3 region

	// Redis
	RedisHost     string `required:"true" split_words:"true"` // Redis host
	RedisPort     string `split_words:"true" default:"6379"`  // Redis port
	RedisPassword string `required:"true" split_words:"true"` // Redis password
	RedisDB       int    `split_words:"true" default:"0"`     // Redis DB number
	// RedisIdleTimeoutMinutes closes the Redis client after this many minutes
	// without activity. 0 disables the idle close; negative values are invalid.
	RedisIdleTimeoutMinutes int `split_words:"true" default:"0"`

	// Authentication
	AuthSecret string `required:"true" split_words:"true"` // Secret for JWT auth
}

var (
	environment     *EnvironmentSpec
	environmentOnce sync.Once
)

// GetEnvironment returns a singleton instance of the EnvironmentSpec.
func GetEnvironment() *EnvironmentSpec {
	environmentOnce.Do(func() {
		loadFromEnvFile()
		initializeEnvironmentInstance()
	})

	return environment
}

// loadFromEnvFile loads environment variables from a .env file if not in production.
// The test environment (ENVIRONMENT=test) never touches the filesystem: TestMain
// sets every required variable explicitly, so a missing .env must not log.Fatal.
func loadFromEnvFile() {
	execEnvironment := os.Getenv("ENVIRONMENT")

	if execEnvironment == ENVIRONMENT_PRODUCTION || execEnvironment == ENVIRONMENT_TEST {
		return
	}

	// Try to find .env file starting from current directory and going up
	envPath := findEnvFile()
	err := godotenv.Load(envPath)
	if err != nil {
		log.Fatal("[ERROR] ", err.Error())
	}
}

// findEnvFile searches for .env file starting from current directory and going up to root
func findEnvFile() string {
	dir, err := os.Getwd()
	if err != nil {
		return ".env" // fallback to current directory
	}

	for {
		envPath := filepath.Join(dir, ".env")
		if _, err := os.Stat(envPath); err == nil {
			return envPath
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			break // reached root directory
		}
		dir = parent
	}

	return ".env" // fallback to current directory
}

// initializeEnvironmentInstance initializes the EnvironmentSpec instance with environment variables.
func initializeEnvironmentInstance() {
	environment = &EnvironmentSpec{}

	if err := applyEnvironmentConfig(environment); err != nil {
		log.Fatal("[ERROR] ", err.Error())
	}
}

// applyEnvironmentConfig loads environment variables into env and validates the resulting configuration.
func applyEnvironmentConfig(env *EnvironmentSpec) error {
	if err := envconfig.Process("", env); err != nil {
		return err
	}

	return validateEnvironment(env)
}

// PDFPoolCapacity returns the resolved maximum number of pages that can be leased at once.
func (env *EnvironmentSpec) PDFPoolCapacity() int {
	sizing := env.PDFPoolSizing()
	return sizing.Browsers * sizing.TabsPerBrowser
}

// PDFPoolSizing resolves the browser and page counts, deriving missing values from GOMAXPROCS.
func (env *EnvironmentSpec) PDFPoolSizing() PDFPoolSizing {
	return resolvePDFPoolSizing(resolvePDFPoolSizingArgs{
		Slots:          max(1, runtime.GOMAXPROCS(0)),
		Browsers:       env.MaxChromiumBrowsers,
		TabsPerBrowser: env.MaxChromiumTabsPerBrowser,
	})
}

// resolvePDFPoolSizingArgs holds the inputs for resolvePDFPoolSizing.
type resolvePDFPoolSizingArgs struct {
	Slots          int
	Browsers       int
	TabsPerBrowser int
}

// resolvePDFPoolSizing derives missing capacity values from the available slots.
func resolvePDFPoolSizing(args resolvePDFPoolSizingArgs) PDFPoolSizing {
	sizing := PDFPoolSizing{
		Browsers:       args.Browsers,
		TabsPerBrowser: args.TabsPerBrowser,
		Source:         PDFPoolSizingSourceEnv,
	}

	switch {
	case args.Browsers == 0 && args.TabsPerBrowser == 0:
		sizing.Source = PDFPoolSizingSourceAuto
	case args.Browsers == 0 || args.TabsPerBrowser == 0:
		sizing.Source = PDFPoolSizingSourceMixed
	}

	if sizing.Browsers == 0 && sizing.TabsPerBrowser == 0 {
		sizing.Browsers = min(autoDefaultBrowsersMax, max(1, args.Slots/autoBrowsersSlotsDivisor))
		sizing.TabsPerBrowser = min(autoDefaultTabsMax, max(1, ceilDiv(args.Slots, sizing.Browsers)))

		return sizing
	}

	if sizing.Browsers == 0 {
		sizing.Browsers = min(autoDefaultBrowsersMax, max(1, ceilDiv(args.Slots, sizing.TabsPerBrowser)))
	}

	if sizing.TabsPerBrowser == 0 {
		sizing.TabsPerBrowser = min(autoDefaultTabsMax, max(1, ceilDiv(args.Slots, sizing.Browsers)))
	}

	return sizing
}

// ceilDiv returns the smallest integer greater than or equal to dividend/divisor.
func ceilDiv(dividend, divisor int) int {
	return (dividend + divisor - 1) / divisor
}

// EffectivePDFMaxInflightRequests returns the configured request limit or a value derived from pool capacity.
func (env *EnvironmentSpec) EffectivePDFMaxInflightRequests() int {
	if env.MaxPDFInflightRequests > 0 {
		return env.MaxPDFInflightRequests
	}

	return max(pdfInflightRequestsFloor, pdfCapacityHeadroomFactor*env.PDFPoolCapacity())
}

// EffectivePDFPoolQueueWaiters returns the configured queue limit or a value derived from pool capacity.
func (env *EnvironmentSpec) EffectivePDFPoolQueueWaiters() int {
	if env.MaxPDFPoolQueueWaiters > 0 {
		return env.MaxPDFPoolQueueWaiters
	}

	return max(pdfQueueWaitersFloor, pdfCapacityHeadroomFactor*env.PDFPoolCapacity())
}

// EffectivePDFItemConcurrencyPerRequest returns the configured per-request item limit or a value derived from pool capacity.
func (env *EnvironmentSpec) EffectivePDFItemConcurrencyPerRequest() int {
	if env.MaxPDFItemConcurrencyPerRequest > 0 {
		return env.MaxPDFItemConcurrencyPerRequest
	}

	return min(pdfItemConcurrencyDefaultMax, max(1, env.PDFPoolCapacity()/pdfItemConcurrencyDivisor))
}

// validateEnvironment rejects settings that would produce invalid runtime behavior.
func validateEnvironment(env *EnvironmentSpec) error {
	if env.RedisIdleTimeoutMinutes < 0 {
		return fmt.Errorf("REDIS_IDLE_TIMEOUT_MINUTES must be zero or greater")
	}

	if env.MaxChromiumBrowsers < 0 {
		return fmt.Errorf("MAX_CHROMIUM_BROWSERS must be zero or greater")
	}

	if env.MaxChromiumTabsPerBrowser < 0 {
		return fmt.Errorf("MAX_CHROMIUM_TABS_PER_BROWSER must be zero or greater")
	}

	if env.PDFPoolCapacity() < 1 {
		return fmt.Errorf("PDF pool capacity must be one or greater")
	}

	if env.MaxChromiumTabIdleSeconds < 1 {
		return fmt.Errorf("MAX_CHROMIUM_TAB_IDLE_SECONDS must be one or greater")
	}

	if env.MaxChromiumBrowserIdleSeconds < 1 {
		return fmt.Errorf("MAX_CHROMIUM_BROWSER_IDLE_SECONDS must be one or greater")
	}

	if env.MinWarmChromiumBrowsers < 0 {
		return fmt.Errorf("MIN_WARM_CHROMIUM_BROWSERS must be zero or greater")
	}

	if env.MaxPDFHTMLBytes < 1 {
		return fmt.Errorf("MAX_PDF_HTML_BYTES must be one or greater")
	}

	if env.MaxPDFJSONBodyBytes < env.MaxPDFHTMLBytes {
		return fmt.Errorf("MAX_PDF_JSON_BODY_BYTES must be greater than or equal to MAX_PDF_HTML_BYTES")
	}

	if env.MaxPDFInflightRequests < 0 {
		return fmt.Errorf("MAX_PDF_INFLIGHT_REQUESTS must be zero or greater")
	}

	if env.MaxPDFPoolQueueWaiters < 0 {
		return fmt.Errorf("MAX_PDF_POOL_QUEUE_WAITERS must be zero or greater")
	}

	if env.MaxPDFItemConcurrencyPerRequest < 0 {
		return fmt.Errorf("MAX_PDF_ITEM_CONCURRENCY_PER_REQUEST must be zero or greater")
	}

	if env.MaxPDFItemConcurrencyPerRequest > env.PDFPoolCapacity() {
		return fmt.Errorf("MAX_PDF_ITEM_CONCURRENCY_PER_REQUEST must not exceed PDF pool capacity")
	}

	if env.PDFAcquireTimeoutSeconds < 1 {
		return fmt.Errorf("PDF_ACQUIRE_TIMEOUT_SECONDS must be one or greater")
	}

	if env.PDFItemTimeoutSeconds < 1 {
		return fmt.Errorf("PDF_ITEM_TIMEOUT_SECONDS must be one or greater")
	}

	switch env.PDFSingleItemMode {
	case PDFSingleItemModeOptimize, PDFSingleItemModeFast:
	default:
		return fmt.Errorf("PDF_SINGLE_ITEM_MODE must be optimize or fast")
	}

	if env.PDFMetricsIntervalSeconds < 0 {
		return fmt.Errorf("PDF_METRICS_INTERVAL_SECONDS must be zero or greater")
	}

	if env.MaxPDFPageRenders < 1 {
		return fmt.Errorf("MAX_PDF_PAGE_RENDERS must be one or greater")
	}

	if env.MaxPDFPageAgeSeconds < 1 {
		return fmt.Errorf("MAX_PDF_PAGE_AGE_SECONDS must be one or greater")
	}

	if env.MaxPDFBrowserRenders < 1 {
		return fmt.Errorf("MAX_PDF_BROWSER_RENDERS must be one or greater")
	}

	if env.MaxPDFBrowserAgeSeconds < 1 {
		return fmt.Errorf("MAX_PDF_BROWSER_AGE_SECONDS must be one or greater")
	}

	return nil
}
