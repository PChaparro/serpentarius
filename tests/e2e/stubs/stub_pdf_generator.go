package stubs

import (
	"bytes"
	"context"
	"io"
	"sync"

	"github.com/PChaparro/serpentarius/internal/modules/pdf/domain/definitions"
	"github.com/PChaparro/serpentarius/internal/modules/pdf/domain/dto"
)

// defaultStubPDFBytes is the minimal payload returned when PDFBytes is empty.
// It only carries the %PDF- magic header; semantic PDF asserts inject payloads
// per test via PDFBytes.
var defaultStubPDFBytes = []byte("%PDF-1.4 stub\n%%EOF")

// StubPDFGenerator is a test double for definitions.PDFGenerator.
// GenerateCalls counts renders so cache HIT/MISS tests can assert the
// non-regeneration feature (the only allowed stub-call counting).
type StubPDFGenerator struct {
	mu            sync.Mutex
	GenerateCalls int
	LastRequest   *dto.PDFGenerationDTO
	PDFBytes      []byte // payload returned per call; defaults to defaultStubPDFBytes
	ReturnError   error  // when set, GeneratePDF returns this error
}

// GeneratePDF records the call and returns the configured payload.
func (s *StubPDFGenerator) GeneratePDF(args definitions.GeneratePDFArgs) (definitions.GeneratePDFResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.GenerateCalls++
	s.LastRequest = args.Request

	if s.ReturnError != nil {
		return definitions.GeneratePDFResult{}, s.ReturnError
	}

	payload := s.PDFBytes
	if len(payload) == 0 {
		payload = defaultStubPDFBytes
	}

	return definitions.GeneratePDFResult{
		Reader: io.NopCloser(bytes.NewReader(payload)),
		Size:   int64(len(payload)),
	}, nil
}

// Shutdown releases nothing for the stub.
func (s *StubPDFGenerator) Shutdown(ctx context.Context) error {
	return nil
}

// Reset clears all captured state. Call it in SetupTest when the stub is
// shared across tests within the same suite.
func (s *StubPDFGenerator) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.GenerateCalls = 0
	s.LastRequest = nil
	s.PDFBytes = nil
	s.ReturnError = nil
}
