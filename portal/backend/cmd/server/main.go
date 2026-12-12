package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/addp/portal/cmd/app"
)

// @title           ADDP Portal API
// @version         1.0
// @host      localhost:8184
// @BasePath  /api/v1/portal
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization

func main() {

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
