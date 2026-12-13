package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/addp/workbench/cmd/app"

	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/schema"
	"github.com/addp/workbench/internal/config"
	"github.com/addp/workbench/internal/repository"
)

// @title ADDP Workbench API
// @version 1.0
// @host localhost:8193
// @BasePath /api/v1/workbench
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
func main() {
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "prepare-database" {
			fmt.Fprintln(os.Stderr, "expected prepare-database")
			os.Exit(2)
		}
		db, err := bootstrap.OpenPlatformInstallation(config.PlatformDatabase(), "workbench")
		if err == nil {
			err = repository.Migrate(db)
		}
		if err != nil {
			var pending *schema.PendingMySQLTriggers
			if errors.As(err, &pending) {
				if err := pending.WriteSQL(os.Stdout, "workbench"); err != nil {
					log.Fatal(err)
				}
				os.Exit(3)
			}
			log.Fatal(err)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
