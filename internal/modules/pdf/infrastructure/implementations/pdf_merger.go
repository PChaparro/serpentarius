package implementations

import (
	"fmt"
	"os"
	"path/filepath"

	sharedInfrastructure "github.com/PChaparro/serpentarius/internal/modules/shared/infrastructure"
	pdfProcessingAPI "github.com/pdfcpu/pdfcpu/pkg/api"
	pdfProcessingModel "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/rs/xid"
)

// pdfMerger finalizes rendered item PDFs into the document returned to the caller.
type pdfMerger struct{}

// finalizePDFArgs holds the inputs for finalizing a rendered request.
type finalizePDFArgs struct {
	Directory      string
	ItemPaths      []string
	SingleItemMode sharedInfrastructure.PDFSingleItemMode
}

// finalize optimizes a single item or merges multiple items into one PDF and
// removes the item files it consumed. The returned path lives in Directory.
func (m *pdfMerger) finalize(args finalizePDFArgs) (string, error) {
	if len(args.ItemPaths) == 0 {
		return "", fmt.Errorf("no PDF items to finalize")
	}

	conf := *pdfProcessingModel.NewDefaultConfiguration()
	conf.CreateBookmarks = false
	conf.OptimizeBeforeWriting = true

	if len(args.ItemPaths) == 1 {
		if args.SingleItemMode == sharedInfrastructure.PDFSingleItemModeFast {
			return args.ItemPaths[0], nil
		}

		outputPath := filepath.Join(args.Directory, "optimized_"+xid.New().String()+".pdf")
		if err := pdfProcessingAPI.OptimizeFile(args.ItemPaths[0], outputPath, &conf); err != nil {
			return "", fmt.Errorf("error optimizing PDF: %w", err)
		}

		if err := os.Remove(args.ItemPaths[0]); err != nil {
			return "", fmt.Errorf("error removing optimized source PDF: %w", err)
		}

		return outputPath, nil
	}

	outputPath := filepath.Join(args.Directory, "merged_"+xid.New().String()+".pdf")
	if err := pdfProcessingAPI.MergeCreateFile(args.ItemPaths, outputPath, false, &conf); err != nil {
		return "", fmt.Errorf("error merging PDFs: %w", err)
	}

	for _, itemPath := range args.ItemPaths {
		if err := os.Remove(itemPath); err != nil {
			return "", fmt.Errorf("error removing merged source PDF: %w", err)
		}
	}

	return outputPath, nil
}
