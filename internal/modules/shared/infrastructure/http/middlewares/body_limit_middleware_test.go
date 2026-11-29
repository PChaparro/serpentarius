package middlewares

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// bodyLimitTestPayload is the minimal request shape read by the validation middleware.
type bodyLimitTestPayload struct {
	Value string `json:"value" validate:"required"`
}

// newBodyLimitTestRouter builds a minimal router with the error handler, body limit and validation.
func newBodyLimitTestRouter(maxBytes int64) *gin.Engine {
	gin.SetMode(gin.TestMode)

	router := gin.New()
	router.Use(
		ErrorHandlerMiddleware(),
		BodyLimitMiddleware(maxBytes),
		RequestValidationMiddleware(bodyLimitTestPayload{}),
	)
	router.POST("/", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	return router
}

// TestBodyLimitMiddlewareRejectsOversizedUnknownLengthBody verifies that chunked or unknown-length
// bodies are still bounded by MaxBytesReader and converted to a 413 by the validation middleware.
func TestBodyLimitMiddlewareRejectsOversizedUnknownLengthBody(t *testing.T) {
	router := newBodyLimitTestRouter(10)
	body := `{"value":"` + strings.Repeat("a", 11) + `"}`
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	request.ContentLength = -1
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	require.Equal(t, http.StatusRequestEntityTooLarge, response.Code)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &payload))
	require.Equal(t, "Request body is too large", payload["message"])
}
