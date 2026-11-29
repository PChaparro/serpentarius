package middlewares

import (
	"errors"
	"net/http"
	"strconv"

	sharedErrors "github.com/PChaparro/serpentarius/internal/modules/shared/domain/errors"
	sharedUtilities "github.com/PChaparro/serpentarius/internal/modules/shared/utilities"
	"github.com/gin-gonic/gin"
)

// errorHTTPMapping describes the HTTP response for a domain error code.
type errorHTTPMapping struct {
	statusCode        int
	retryAfterSeconds int
}

// domainErrorCodeToHTTPMapping maps error codes to HTTP response metadata.
var domainErrorCodeToHTTPMapping = map[string]errorHTTPMapping{
	sharedErrors.PDFRequestTooLargeErrorCode:    {statusCode: http.StatusRequestEntityTooLarge},
	sharedErrors.PDFAdmissionFullErrorCode:      {statusCode: http.StatusServiceUnavailable, retryAfterSeconds: 1},
	sharedErrors.PDFPoolQueueFullErrorCode:      {statusCode: http.StatusServiceUnavailable, retryAfterSeconds: 1},
	sharedErrors.PDFPoolAcquireTimeoutErrorCode: {statusCode: http.StatusServiceUnavailable, retryAfterSeconds: 1},
	sharedErrors.PDFRenderTimeoutErrorCode:      {statusCode: http.StatusGatewayTimeout},
	sharedErrors.PDFBrowserUnavailableErrorCode: {statusCode: http.StatusBadGateway},
	sharedErrors.PDFRenderFailedErrorCode:       {statusCode: http.StatusInternalServerError},
}

// ErrorHandlerMiddleware is a Gin middleware that handles errors returned by the application
// and sends appropriate HTTP responses to the client.
func ErrorHandlerMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()

		if len(c.Errors) > 0 {
			err := c.Errors[0]

			sharedUtilities.
				GetLogger().
				WithError(err.Err).
				Error("An error occurred while processing the request")

			var domainErr sharedErrors.DomainError
			if errors.As(err.Err, &domainErr) {
				// Handle domain errors
				domainErrorCode := domainErr.Code()

				mapping, isErrorCodeMapped := domainErrorCodeToHTTPMapping[domainErrorCode]
				if !isErrorCodeMapped {
					// If the error code is not mapped, use the default error code
					mapping.statusCode = http.StatusInternalServerError
				}

				if mapping.retryAfterSeconds > 0 {
					c.Header("Retry-After", strconv.Itoa(mapping.retryAfterSeconds))
				}

				c.JSON(mapping.statusCode, gin.H{
					"message":  domainErr.Message(),
					"metadata": domainErr.Metadata(),
				})
			} else {
				// Handle unexpected errors
				c.JSON(500, gin.H{
					"message": "There was an error processing your request",
					// "error":   err.Err.Error(),
				})
			}
		}
	}
}
