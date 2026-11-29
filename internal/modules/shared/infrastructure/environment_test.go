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
		{name: "negative browsers", mutate: func(env *EnvironmentSpec) { env.MaxChromiumBrowsers = -1 }},
		{name: "negative tabs per browser", mutate: func(env *EnvironmentSpec) { env.MaxChromiumTabsPerBrowser = -1 }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := validPDFEnvironment()
			tc.mutate(&env)
			assert.Error(t, validateEnvironment(&env))
		})
	}
}

// TestPDFPoolSizingResolvesAutoCapacity verifies the approved auto-sizing table.
func TestPDFPoolSizingResolvesAutoCapacity(t *testing.T) {
	cases := []struct {
		name string
		args resolvePDFPoolSizingArgs
		want PDFPoolSizing
	}{
		{
			name: "auto one slot",
			args: resolvePDFPoolSizingArgs{Slots: 1},
			want: PDFPoolSizing{Browsers: 1, TabsPerBrowser: 1, Source: PDFPoolSizingSourceAuto},
		},
		{
			name: "auto four slots",
			args: resolvePDFPoolSizingArgs{Slots: 4},
			want: PDFPoolSizing{Browsers: 2, TabsPerBrowser: 2, Source: PDFPoolSizingSourceAuto},
		},
		{
			name: "auto eight slots",
			args: resolvePDFPoolSizingArgs{Slots: 8},
			want: PDFPoolSizing{Browsers: 4, TabsPerBrowser: 2, Source: PDFPoolSizingSourceAuto},
		},
		{
			name: "explicit browsers and tabs",
			args: resolvePDFPoolSizingArgs{Slots: 8, Browsers: 2, TabsPerBrowser: 3},
			want: PDFPoolSizing{Browsers: 2, TabsPerBrowser: 3, Source: PDFPoolSizingSourceEnv},
		},
		{
			name: "derive tabs from browsers",
			args: resolvePDFPoolSizingArgs{Slots: 8, Browsers: 2},
			want: PDFPoolSizing{Browsers: 2, TabsPerBrowser: 2, Source: PDFPoolSizingSourceMixed},
		},
		{
			name: "derive browsers from tabs",
			args: resolvePDFPoolSizingArgs{Slots: 8, TabsPerBrowser: 4},
			want: PDFPoolSizing{Browsers: 2, TabsPerBrowser: 4, Source: PDFPoolSizingSourceMixed},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, resolvePDFPoolSizing(tc.args))
		})
	}
}

// TestValidateEnvironmentAcceptsAutoCapacity verifies zero capacity values are valid.
func TestValidateEnvironmentAcceptsAutoCapacity(t *testing.T) {
	env := validPDFEnvironment()
	env.MaxChromiumBrowsers = 0
	env.MaxChromiumTabsPerBrowser = 0

	require.NoError(t, validateEnvironment(&env))
	require.GreaterOrEqual(t, env.PDFPoolCapacity(), 1)
}
