package middlewares

import (
	"net/http"

	sharedErrors "github.com/PChaparro/serpentarius/internal/modules/shared/domain/errors"
	"github.com/gin-gonic/gin"
)

// BodyLimitMiddleware rejects request bodies larger than maxBytes and limits reads from the body.
func BodyLimitMiddleware(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if maxBytes <= 0 {
			c.Next()
			return
		}

		if c.Request.ContentLength > maxBytes {
			abortRequestTooLarge(abortRequestTooLargeArgs{
				Context:  c,
				MaxBytes: maxBytes,
			})
			return
		}

		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		c.Next()
	}
}

// abortRequestTooLargeArgs holds the arguments for abortRequestTooLarge.
type abortRequestTooLargeArgs struct {
	Context  *gin.Context
	MaxBytes int64
}

// abortRequestTooLarge aborts the request with the shared request-too-large domain error.
func abortRequestTooLarge(args abortRequestTooLargeArgs) {
	code := sharedErrors.PDFRequestTooLargeErrorCode
	metadata := map[string]any{}
	if args.MaxBytes > 0 {
		metadata["max_bytes"] = args.MaxBytes
	}

	_ = args.Context.Error(sharedErrors.NewGenericDomainError(sharedErrors.CreateDomainErrorArguments{
		Code:     &code,
		Message:  "Request body is too large",
		Metadata: metadata,
	}))
	args.Context.Abort()
}
