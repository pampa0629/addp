package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/addp/asset/cmd/app"

	"github.com/addp/asset/internal/config"
	"github.com/addp/asset/internal/repository"
	"github.com/addp/asset/internal/service"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/schema"
	"gorm.io/gorm"
)

// @title ADDP Asset API
// @version 1.0
// @description ADDP 资产目录、发布、申请、授权和评价 API | ADDP asset directory, publishing, application, authorization and rating API
// @BasePath /api/v1/asset
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization

func main() {
	if len(os.Args) > 1 {
		cfg, err := config.LoadConfig()
		if err != nil {
			log.Fatalf("Failed to load config: %v", err)
		}

		if len(os.Args) == 2 && os.Args[1] == "check-database" {
			db, err := bootstrap.OpenPlatformRuntime(cfg.PlatformDatabase(), "asset", &gorm.Config{})
			if err != nil {
				log.Fatal(err)
			}
			if err := app.CheckDatabaseVersion(db); err != nil {
				log.Fatal(err)
			}
			return
		}
		if len(os.Args) != 2 || os.Args[1] != "prepare-database" {
			fmt.Fprintln(os.Stderr, "expected prepare-database or check-database")
			os.Exit(2)
		}
		db, err := bootstrap.OpenPlatformInstallation(cfg.PlatformDatabase(), "asset")
		if err != nil {
			log.Fatal(err)
		}
		if err := repository.PrepareDatabase(db, func(tx *gorm.DB) error { return service.NewTypeService(tx).SeedBuiltinTypes() }); err != nil {
			var pending *schema.PendingMySQLTriggers
			if errors.As(err, &pending) {
				if err := pending.WriteSQL(os.Stdout, "asset"); err != nil {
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
