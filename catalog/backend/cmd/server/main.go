package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/addp/catalog/cmd/app"

	"github.com/addp/catalog/internal/config"
	"github.com/addp/catalog/internal/repository"
	"github.com/addp/catalog/internal/service"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/schema"
	"gorm.io/gorm"
)

// @title ADDP Catalog API
// @version 1.0
// @host localhost:8192
// @BasePath /api/v1/catalog
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
func main() {
	if len(os.Args) > 1 {
		cfg, err := config.LoadConfig()
		if err != nil {
			log.Fatalf("Failed to load Catalog config: %v", err)
		}

		if len(os.Args) == 3 && os.Args[1] == "audit-search" {
			tenantID, err := strconv.ParseInt(os.Args[2], 10, 64)
			if err != nil || tenantID <= 0 {
				fmt.Fprintln(os.Stderr, "expected a positive tenant ID")
				os.Exit(2)
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			if err := auditSearch(ctx, cfg, tenantID); err != nil {
				log.Fatal(err)
			}
			return
		}
		if len(os.Args) != 2 || os.Args[1] != "prepare-database" {
			fmt.Fprintln(os.Stderr, "expected prepare-database or audit-search <tenant-id>")
			os.Exit(2)
		}
		db, err := bootstrap.OpenPlatformInstallation(cfg.PlatformDatabase(), "catalog")
		if err != nil {
			log.Fatal(err)
		}
		if err := repository.PrepareDatabase(db); err != nil {
			var pending *schema.PendingMySQLTriggers
			if errors.As(err, &pending) {
				if err := pending.WriteSQL(os.Stdout, "catalog"); err != nil {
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

// This one-shot command starts neither the projection worker nor reconciliation.
func auditSearch(ctx context.Context, cfg *config.Config, tenantID int64) error {
	index, err := service.OpenCatalogSearchAuditReader(cfg.SearchIndex)
	if err != nil {
		return err
	}
	db, err := bootstrap.OpenPlatformRuntime(cfg.PlatformDatabase(), "catalog", &gorm.Config{})
	if err != nil {
		return err
	}
	if err := schema.Require(db.WithContext(ctx), "catalog", repository.SchemaVersion); err != nil {
		return err
	}
	report, err := service.AuditSearch(ctx, db, index, tenantID)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(report)
}
