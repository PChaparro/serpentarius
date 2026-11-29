package e2e

import (
	"context"
	"fmt"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/PChaparro/serpentarius/internal/modules/pdf/application/use_cases"
	"github.com/PChaparro/serpentarius/internal/modules/pdf/infrastructure/http/controllers"
	"github.com/PChaparro/serpentarius/internal/modules/pdf/infrastructure/http/requests"
	pdfImplementations "github.com/PChaparro/serpentarius/internal/modules/pdf/infrastructure/implementations"
	sharedMiddlewares "github.com/PChaparro/serpentarius/internal/modules/shared/infrastructure/http/middlewares"
	sharedImplementations "github.com/PChaparro/serpentarius/internal/modules/shared/infrastructure/implementations"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// newRealEngine builds the production-shaped engine for real renders: error
// middleware and POST /api/v1/pdf behind auth and validation, with the
// controller wired to the rod generator, S3 storage, Redis cache and xxhash.
func newRealEngine() (*gin.Engine, *pdfImplementations.PDFGeneratorRod, error) {
	generator, err := pdfImplementations.NewPDFGeneratorRod()
	if err != nil {
		return nil, nil, err
	}

	useCase := use_cases.GeneratePDFUseCase{
		PDFGenerator:     generator,
		CloudStorage:     sharedImplementations.NewS3CloudStorage(),
		PathCacheStorage: sharedImplementations.NewRedisCacheStorage(),
		HashGenerator:    sharedImplementations.GetXxHashGenerator(),
		IDGenerator:      sharedImplementations.GetXIDGenerator(),
	}
	controller := &controllers.GeneratePDFController{UseCase: useCase}

	engine := gin.Default()
	engine.Use(sharedMiddlewares.ErrorHandlerMiddleware())
	apiV1 := engine.Group("/api/v1")
	pdfGroup := apiV1.Group("/pdf")
	pdfGroup.POST(
		"",
		sharedMiddlewares.AuthMiddleware(),
		sharedMiddlewares.RequestValidationMiddleware(requests.GeneratePDFRequest{}),
		controller.Handle,
	)

	return engine, generator, nil
}

var (
	sharedRealServerOnce sync.Once
	sharedRealServer     *httptest.Server
	sharedRealEngine     *pdfImplementations.PDFGeneratorRod
	sharedRealServerErr  error
)

// sharedRealServerURL starts the shared real engine once per run and returns
// its URL.
func sharedRealServerURL(t *testing.T) string {
	t.Helper()

	requireChromium(t)

	sharedRealServerOnce.Do(func() {
		engine, generator, err := newRealEngine()
		if err != nil {
			sharedRealServerErr = err
			return
		}

		sharedRealEngine = generator
		sharedRealServer = httptest.NewServer(engine)
		fmt.Printf("Shared real engine ready at %s\n", sharedRealServer.URL)
	})

	require.NoError(t, sharedRealServerErr, "shared real engine must start")
	require.NotNil(t, sharedRealServer, "shared real engine must be running")

	return sharedRealServer.URL
}

// closeSharedRealServer stops the shared real engine and drains its page pool.
func closeSharedRealServer() {
	if sharedRealServer != nil {
		sharedRealServer.Close()
	}

	if sharedRealEngine == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := sharedRealEngine.Shutdown(ctx); err != nil {
		fmt.Printf("WARN: Failed to shut down shared real engine: %v\n", err)
	}
}
