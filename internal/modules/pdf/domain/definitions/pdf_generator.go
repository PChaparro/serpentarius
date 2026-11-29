package definitions

import (
	"context"
	"io"

	"github.com/PChaparro/serpentarius/internal/modules/pdf/domain/dto"
)

// GeneratePDFArgs holds the inputs of a PDF generation request.
type GeneratePDFArgs struct {
	Request   *dto.PDFGenerationDTO
	RequestID string
}

// GeneratePDFResult holds the generated PDF stream and its size in bytes.
type GeneratePDFResult struct {
	Reader io.ReadCloser
	Size   int64
}

// PDFGenerator generates a PDF for a request and releases its pool resources.
type PDFGenerator interface {
	// GeneratePDF generates the PDF described by args. The caller owns
	// Result.Reader and must close it after consuming the stream.
	GeneratePDF(args GeneratePDFArgs) (GeneratePDFResult, error)
	// Shutdown stops accepting new work and closes idle and active resources.
	Shutdown(ctx context.Context) error
}
