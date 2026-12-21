package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	commonClient "github.com/addp/common/client"
	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/schema"
	"github.com/addp/meta/cmd/app"
	"github.com/addp/meta/internal/config"
	"github.com/addp/meta/internal/repository"
	"github.com/addp/meta/internal/service"
	"gorm.io/gorm"
)

// @title           ADDP Meta API
// @version         1.0
// @host      localhost:8082
// @BasePath  /api/v1/meta
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "prepare-database" {
			fmt.Fprintln(os.Stderr, "expected prepare-database with no arguments")
			os.Exit(2)
		}
		if err := prepareDatabase(); err != nil {
			var pending *schema.PendingMySQLTriggers
			if errors.As(err, &pending) {
				fmt.Fprintln(os.Stderr, err)
				if err := pending.WriteSQL(os.Stdout, "meta"); err != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(1)
				}
				os.Exit(3)
			}
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	// 加载根目录统一的环境变量
	commonConfig.LoadEnv()

	commonConfig.InitLogger(nil)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Deployment injects the selected provider and installation credentials.
// Standard output is reserved for the DBA SQL returned by this command.
func prepareDatabase() error {
	provider := commonConfig.GetEnv("ADDP_INFRA_DATABASE_PROVIDER", "postgres")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if provider == "postgres" {
		cfg := config.LoadConfig()
		cfg.DBUser = os.Getenv("ADDP_DATABASE_DEPLOY_USER")
		cfg.DBPassword = os.Getenv("ADDP_DATABASE_DEPLOY_PASSWORD")
		if cfg.DBUser == "" || cfg.DBPassword == "" {
			return fmt.Errorf("Meta PostgreSQL preparation requires installation credentials")
		}
		dial, err := repository.OpenPostgresInstallation(cfg)
		if err != nil {
			return err
		}
		pool, err := dial.DB()
		if err != nil {
			return err
		}
		defer pool.Close()
		return repository.PreparePostgres(dial.WithContext(ctx), func(tx *gorm.DB) error {
			return service.RetireCollectionApproval(ctx, tx, func(ctx context.Context, tenantID, engineID uint) (*commonModels.Engine, error) {
				tokens, err := commonClient.NewOAuthServiceTokenSource(cfg.SystemServiceURL, "addp-meta", cfg.ServiceClientSecret, nil)
				if err != nil {
					return nil, err
				}
				return commonClient.NewSystemServiceClient(cfg.SystemServiceURL, tokens, nil).WithTenantID(tenantID).GetEngine(ctx, engineID)
			})
		})
	}
	if !database.UsesMySQLDialect(provider) {
		return fmt.Errorf("unsupported platform database provider %q", provider)
	}
	db, err := platformmysql.OpenInstallation("meta")
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	return repository.PrepareMySQL(db.WithContext(ctx))
}
