package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	"github.com/addp/manager/cmd/app"
	"github.com/addp/manager/internal/config"
	"github.com/addp/manager/internal/repository"
	"github.com/addp/manager/internal/service"
)

// @title           ADDP Manager API
// @version         1.0
// @host      localhost:8081
// @BasePath  /api/v1/manager
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization

func main() {
	if len(os.Args) == 2 && os.Args[1] == "prepare-database" {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		index, target, err := config.SearchTarget()
		if err != nil {
			log.Fatal(err)
		}
		if err := repository.PrepareDatabase(ctx, config.PlatformDatabase(), index, target.BindingTarget(), service.ReconcileDeployedSearchProtection); err != nil {
			var pending *schema.PendingMySQLTriggers
			if errors.As(err, &pending) {
				fmt.Fprintln(os.Stderr, err)
				if err := pending.WriteSQL(os.Stdout, "manager"); err != nil {
					log.Fatal(err)
				}
				os.Exit(3)
			}
			log.Fatal(err)
		}
		return
	}
	// 加载根目录统一的环境变量
	commonConfig.LoadEnv()

	// 加载配置
	if len(os.Args) > 1 {
		cfg := config.Load()
		recoverWrite := len(os.Args) == 5 && os.Args[2] == "recover-write"
		if os.Args[1] != "maintain-search" || (!recoverWrite && len(os.Args) != 4) {
			log.Fatal("usage: manager-backend prepare-database | maintain-search clear|rebuild OPERATION_UUID | maintain-search recover-write TENANT_ID DELIVERY_UUID")
		}
		db, err := bootstrap.OpenPlatformInstallation(database.Config{Host: cfg.DBHost, Port: cfg.DBPort, DBName: cfg.DBName, Schema: "manager"}, "manager")
		if err != nil {
			log.Fatal(err)
		}
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		if recoverWrite {
			tenant, err := strconv.ParseInt(os.Args[3], 10, 64)
			if err != nil || tenant <= 0 {
				log.Fatal("invalid tenant ID")
			}
			uid, err := service.RecoverSearchWrite(ctx, db, cfg, tenant, os.Args[4])
			if err != nil {
				log.Fatalf("Manager receipt recovery failed: %v", err)
			}
			log.Printf("Manager recovered delivery %s task %d; awaiting normal reconciliation", os.Args[4], uid)
			return
		}
		if err := service.MaintainSearch(ctx, db, cfg, os.Args[2], os.Args[3]); err != nil {
			log.Fatalf("Manager index maintenance %s: %v", os.Args[3], err)
		}
		log.Printf("Manager index maintenance %s completed", os.Args[3])
		return
	}
	commonConfig.InitLogger(nil)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
