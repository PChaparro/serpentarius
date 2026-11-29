package infrastructure

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// validPDFEnvironment returns the minimum valid configuration for PDF settings.
func validPDFEnvironment() EnvironmentSpec {
	return EnvironmentSpec{
		MaxChromiumBrowsers:           1,
		MaxChromiumTabsPerBrowser:     4,
		MaxChromiumTabIdleSeconds:     30,
		MaxChromiumBrowserIdleSeconds: 300,
		MaxPDFHTMLBytes:               5,
		MaxPDFJSONBodyBytes:           12,
		PDFAcquireTimeoutSeconds:      10,
		PDFItemTimeoutSeconds:         90,
		PDFSingleItemMode:             PDFSingleItemModeOptimize,
		PDFMetricsIntervalSeconds:     60,
		MaxPDFPageRenders:             100,
		MaxPDFPageAgeSeconds:          1800,
		MaxPDFBrowserRenders:          500,
		MaxPDFBrowserAgeSeconds:       7200,
	}
}

// TestValidateEnvironmentRejectsInvalidPDFConfig verifies startup validation for PDF limits.
func TestValidateEnvironmentRejectsInvalidPDFConfig(t *testing.T) {
	validEnv := validPDFEnvironment()
	require.NoError(t, validateEnvironment(&validEnv))

	cases := []struct {
		name   string
		mutate func(env *EnvironmentSpec)
	}{
		{name: "json body below html", mutate: func(env *EnvironmentSpec) { env.MaxPDFJSONBodyBytes = env.MaxPDFHTMLBytes - 1 }},
		{name: "zero item timeout", mutate: func(env *EnvironmentSpec) { env.PDFItemTimeoutSeconds = 0 }},
		{name: "invalid single item mode", mutate: func(env *EnvironmentSpec) { env.PDFSingleItemMode = "merge" }},
		{name: "item concurrency above capacity", mutate: func(env *EnvironmentSpec) { env.MaxPDFItemConcurrencyPerRequest = 5 }},
		{name: "zero browser idle", mutate: func(env *EnvironmentSpec) { env.MaxChromiumBrowserIdleSeconds = 0 }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := validPDFEnvironment()
			tc.mutate(&env)
			assert.Error(t, validateEnvironment(&env))
		})
	}
}
