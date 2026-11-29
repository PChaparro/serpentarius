package middlewares

import (
	sharedErrors "github.com/PChaparro/serpentarius/internal/modules/shared/domain/errors"
	"github.com/gin-gonic/gin"
)

// AdmissionMiddleware limits the number of PDF requests executing at the same time.
func AdmissionMiddleware(maxInflight int) gin.HandlerFunc {
	if maxInflight < 1 {
		maxInflight = 1
	}

	slots := make(chan struct{}, maxInflight)

	return func(c *gin.Context) {
		select {
		case slots <- struct{}{}:
			defer func() {
				<-slots
			}()
			c.Next()
		default:
			code := sharedErrors.PDFAdmissionFullErrorCode
			_ = c.Error(sharedErrors.NewGenericDomainError(sharedErrors.CreateDomainErrorArguments{
				Code:    &code,
				Message: "The service is at capacity. Please retry shortly.",
				Metadata: map[string]any{
					"max_inflight": maxInflight,
				},
			}))
			c.Abort()
		}
	}
}
