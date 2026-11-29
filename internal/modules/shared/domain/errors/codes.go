package errors

// Shared domain error codes live here as they are introduced. Convention:
// const EntityNotFoundErrorCode = "ENTITY_NOT_FOUND"

const (
	// PDFRequestTooLargeErrorCode indicates that the request body or HTML content exceeds its limit.
	PDFRequestTooLargeErrorCode = "PDF_REQUEST_TOO_LARGE"
	// PDFAdmissionFullErrorCode indicates that the service has reached its in-flight request limit.
	PDFAdmissionFullErrorCode = "PDF_ADMISSION_FULL"
	// PDFPoolQueueFullErrorCode indicates that the page pool queue has reached its limit.
	PDFPoolQueueFullErrorCode = "PDF_POOL_QUEUE_FULL"
	// PDFPoolAcquireTimeoutErrorCode indicates that a page could not be acquired before the deadline.
	PDFPoolAcquireTimeoutErrorCode = "PDF_POOL_ACQUIRE_TIMEOUT"
	// PDFRenderTimeoutErrorCode indicates that a PDF render exceeded its deadline.
	PDFRenderTimeoutErrorCode = "PDF_RENDER_TIMEOUT"
	// PDFBrowserUnavailableErrorCode indicates that Chromium is unavailable.
	PDFBrowserUnavailableErrorCode = "PDF_BROWSER_UNAVAILABLE"
	// PDFRenderFailedErrorCode indicates an internal PDF render failure.
	PDFRenderFailedErrorCode = "PDF_RENDER_FAILED"
)
