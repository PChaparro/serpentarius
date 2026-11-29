package middlewares

import (
	"github.com/PChaparro/serpentarius/internal/modules/pdf/infrastructure/http/requests"
	sharedErrors "github.com/PChaparro/serpentarius/internal/modules/shared/domain/errors"
	sharedMiddlewares "github.com/PChaparro/serpentarius/internal/modules/shared/infrastructure/http/middlewares"
	"github.com/gin-gonic/gin"
)

// HTMLSizeMiddleware rejects requests whose combined BodyHTML exceeds maxBytes.
func HTMLSizeMiddleware(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		request := sharedMiddlewares.GetValidatedRequest(c).(*requests.GeneratePDFRequest)

		var htmlBytes int64
		for _, item := range request.Items {
			htmlBytes += int64(len(item.BodyHTML))
		}

		if maxBytes > 0 && htmlBytes > maxBytes {
			code := sharedErrors.PDFRequestTooLargeErrorCode
			_ = c.Error(sharedErrors.NewGenericDomainError(sharedErrors.CreateDomainErrorArguments{
				Code:    &code,
				Message: "Request HTML is too large",
				Metadata: map[string]any{
					"actual_bytes": htmlBytes,
					"max_bytes":    maxBytes,
				},
			}))
			c.Abort()
			return
		}

		c.Next()
	}
}
