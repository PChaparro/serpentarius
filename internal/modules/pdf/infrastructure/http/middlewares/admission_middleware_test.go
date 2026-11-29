package middlewares

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	sharedMiddlewares "github.com/PChaparro/serpentarius/internal/modules/shared/infrastructure/http/middlewares"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestAdmissionMiddlewareRejectsWhenFull verifies the 503 + Retry-After response and slot release.
func TestAdmissionMiddlewareRejectsWhenFull(t *testing.T) {
	gin.SetMode(gin.TestMode)

	entered := make(chan struct{})
	release := make(chan struct{})
	var enteredOnce sync.Once

	router := gin.New()
	router.Use(sharedMiddlewares.ErrorHandlerMiddleware(), AdmissionMiddleware(1))
	router.POST("/", func(c *gin.Context) {
		enteredOnce.Do(func() { close(entered) })
		<-release
		c.Status(http.StatusOK)
	})

	server := httptest.NewServer(router)
	defer server.Close()

	firstStatus := make(chan int, 1)
	go func() {
		response, err := http.Post(server.URL+"/", "application/json", nil)
		if err != nil {
			firstStatus <- 0
			return
		}
		defer response.Body.Close()
		_, _ = io.Copy(io.Discard, response.Body)
		firstStatus <- response.StatusCode
	}()

	<-entered

	response, err := http.Post(server.URL+"/", "application/json", nil)
	require.NoError(t, err)
	defer response.Body.Close()

	require.Equal(t, http.StatusServiceUnavailable, response.StatusCode)
	require.Equal(t, "1", response.Header.Get("Retry-After"))

	close(release)
	require.Equal(t, http.StatusOK, <-firstStatus)

	thirdResponse, err := http.Post(server.URL+"/", "application/json", nil)
	require.NoError(t, err)
	defer thirdResponse.Body.Close()

	require.Equal(t, http.StatusOK, thirdResponse.StatusCode)
}
