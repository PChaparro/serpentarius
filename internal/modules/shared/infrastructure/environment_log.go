package infrastructure

import (
	"runtime"

	sharedUtilities "github.com/PChaparro/serpentarius/internal/modules/shared/utilities"
)

// maxRecommendedPoolCapacity is the absolute page-count warning threshold.
// Above it, even small documents can exhaust a memory-constrained instance,
// regardless of how many CPUs the host reports.
const maxRecommendedPoolCapacity = 8

// LogPDFPoolConfig logs the effective PDF pool and request limits once at startup.
func (env *EnvironmentSpec) LogPDFPoolConfig() {
	sizing := env.PDFPoolSizing()
	slots := max(1, runtime.GOMAXPROCS(0))
	capacity := sizing.Browsers * sizing.TabsPerBrowser

	sharedUtilities.GetLogger().WithFields(map[string]any{
		"browsers":                 sizing.Browsers,
		"tabs_per_browser":         sizing.TabsPerBrowser,
		"capacity":                 capacity,
		"sizing_source":            sizing.Source,
		"queue_waiters_max":        env.EffectivePDFPoolQueueWaiters(),
		"max_inflight_requests":    env.EffectivePDFMaxInflightRequests(),
		"item_concurrency":         env.EffectivePDFItemConcurrencyPerRequest(),
		"acquire_timeout_seconds":  env.PDFAcquireTimeoutSeconds,
		"item_timeout_seconds":     env.PDFItemTimeoutSeconds,
		"tab_idle_seconds":         env.MaxChromiumTabIdleSeconds,
		"browser_idle_seconds":     env.MaxChromiumBrowserIdleSeconds,
		"page_max_renders":         env.MaxPDFPageRenders,
		"page_max_age_seconds":     env.MaxPDFPageAgeSeconds,
		"browser_max_renders":      env.MaxPDFBrowserRenders,
		"browser_max_age_seconds":  env.MaxPDFBrowserAgeSeconds,
		"max_html_bytes":           env.MaxPDFHTMLBytes,
		"max_json_body_bytes":      env.MaxPDFJSONBodyBytes,
		"single_item_mode":         env.PDFSingleItemMode,
		"temp_dir":                 env.PDFTempDir,
		"metrics_interval_seconds": env.PDFMetricsIntervalSeconds,
		"gomaxprocs":               slots,
	}).Info("pdf_pool_config")

	if capacity > pdfCapacityHeadroomFactor*slots || capacity > maxRecommendedPoolCapacity {
		sharedUtilities.GetLogger().WithFields(map[string]any{
			"capacity":   capacity,
			"gomaxprocs": slots,
		}).Warn("pdf_pool_capacity_exceeds_cpu_guidance")
	}
}
