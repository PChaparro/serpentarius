package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	netHttp "net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	pdfImplementations "github.com/PChaparro/serpentarius/internal/modules/pdf/infrastructure/implementations"
	"github.com/PChaparro/serpentarius/internal/modules/shared/infrastructure"
	sharedHttp "github.com/PChaparro/serpentarius/internal/modules/shared/infrastructure/http"
	sharedUtilities "github.com/PChaparro/serpentarius/internal/modules/shared/utilities"
)

// shutdownTimeout bounds the HTTP drain and the PDF pool drain.
const shutdownTimeout = 20 * time.Second

// httpReadHeaderTimeout bounds how long a client may take to send headers.
const httpReadHeaderTimeout = 10 * time.Second

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// run starts the HTTP server and drains it and the PDF pool on SIGINT/SIGTERM.
func run() error {
	env := infrastructure.GetEnvironment()
	env.LogPDFPoolConfig()

	router := sharedHttp.RegisterRoutes()
	generator := pdfImplementations.GetPDFGeneratorRod()

	server := &netHttp.Server{
		Addr:              fmt.Sprintf(":%d", env.Port),
		Handler:           router,
		ReadHeaderTimeout: httpReadHeaderTimeout,
	}

	signalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serverErrCh := make(chan error, 1)
	go func() {
		serverErrCh <- server.ListenAndServe()
	}()

	sharedUtilities.GetLogger().
		WithField("port", env.Port).
		Info("http_server_started")

	select {
	case err := <-serverErrCh:
		if err != nil && !errors.Is(err, netHttp.ErrServerClosed) {
			return fmt.Errorf("error starting server: %w", err)
		}
		return nil
	case <-signalCtx.Done():
	}

	sharedUtilities.GetLogger().Info("http_server_shutdown_started")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	// Closing the pool first wakes handlers blocked on Acquire and rejects new
	// renders, so the HTTP drain below cannot wait on them.
	poolErrCh := make(chan error, 1)
	go func() {
		poolErrCh <- generator.Shutdown(shutdownCtx)
	}()

	serverErr := server.Shutdown(shutdownCtx)
	poolErr := <-poolErrCh

	if serverErr != nil {
		_ = server.Close()
	}

	if err := errors.Join(serverErr, poolErr); err != nil {
		return fmt.Errorf("error shutting down server: %w", err)
	}

	sharedUtilities.GetLogger().Info("http_server_shutdown_completed")

	return nil
}
