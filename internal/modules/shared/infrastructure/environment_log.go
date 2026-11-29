package infrastructure

import (
	sharedUtilities "github.com/PChaparro/serpentarius/internal/modules/shared/utilities"
)

// LogPDFPoolConfig logs the effective PDF pool and request limits once at startup.
func (env *EnvironmentSpec) LogPDFPoolConfig() {
	sharedUtilities.GetLogger().WithFields(map[string]any{
		"browsers":                 env.MaxChromiumBrowsers,
		"tabs_per_browser":         env.MaxChromiumTabsPerBrowser,
		"capacity":                 env.PDFPoolCapacity(),
		"queue_waiters_max":        env.EffectivePDFPoolQueueWaiters(),
		"max_inflight_requests":    env.EffectivePDFMaxInflightRequests(),
		"item_concurrency":         env.EffectivePDFItemConcurrencyPerRequest(),
		"acquire_timeout_seconds":  env.PDFAcquireTimeoutSeconds,
		"item_timeout_seconds":     env.PDFItemTimeoutSeconds,
		"tab_idle_seconds":         env.MaxChromiumTabIdleSeconds,
		"browser_idle_seconds":     env.MaxChromiumBrowserIdleSeconds,
		"max_html_bytes":           env.MaxPDFHTMLBytes,
		"max_json_body_bytes":      env.MaxPDFJSONBodyBytes,
		"single_item_mode":         env.PDFSingleItemMode,
		"metrics_interval_seconds": env.PDFMetricsIntervalSeconds,
	}).Info("pdf_pool_config")
}
