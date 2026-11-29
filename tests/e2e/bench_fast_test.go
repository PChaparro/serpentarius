package e2e

import "testing"

// BenchmarkPDFSingleItemFast measures one statement without pdfcpu optimization.
// This benchmark exists only to decide whether fast mode earns its place; delete
// it together with PDF_SINGLE_ITEM_MODE=fast if the mode is removed.
func BenchmarkPDFSingleItemFast(b *testing.B) {
	runPDFBenchmark(b, runPDFBenchmarkArgs{
		Env: map[string]string{
			"PDF_SINGLE_ITEM_MODE": "fast",
		},
		Key:       "benchmarks/single-item-fast.pdf",
		ItemCount: 1,
	})
}
