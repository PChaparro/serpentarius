package main

import (
	"fmt"
	"log"

	"github.com/PChaparro/serpentarius/internal/modules/shared/infrastructure"
	"github.com/PChaparro/serpentarius/internal/modules/shared/infrastructure/http"
)

func main() {
	env := infrastructure.GetEnvironment()
	env.LogPDFPoolConfig()

	router := http.RegisterRoutes()

	if err := router.Run(fmt.Sprintf(":%d", env.Port)); err != nil {
		log.Fatalf("Error starting server: %v", err)
	}
}
