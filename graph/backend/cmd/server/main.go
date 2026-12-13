package main

// @title           ADDP Graph API
// @version         1.0
// @description     全域数据平台 - 知识图谱模块 API | All Domain Data Platform - Knowledge Graph Module API

// @host      localhost:8186
// @BasePath  /api/v1/graph

// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Type "Bearer" followed by a space and JWT token.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/schema"
	"github.com/addp/graph/cmd/app"

	commonConfig "github.com/addp/common/config"
	"github.com/addp/graph/internal/config"
	"github.com/addp/graph/internal/repository"
)

func main() {
	if len(os.Args) > 1 {
		cfg := config.Load()

		if len(os.Args) != 2 || os.Args[1] != "prepare-database" {
			fmt.Fprintln(os.Stderr, "expected prepare-database")
			os.Exit(2)
		}
		db, err := bootstrap.OpenPlatformInstallation(cfg.PlatformDatabase(), "graph")
		if err != nil {
			log.Fatal(err)
		}
		if err := repository.PrepareDatabase(db); err != nil {
			var pending *schema.PendingMySQLTriggers
			if errors.As(err, &pending) {
				if err := pending.WriteSQL(os.Stdout, "graph"); err != nil {
					log.Fatal(err)
				}
				os.Exit(3)
			}
			log.Fatal(err)
		}
		return
	}
	commonConfig.InitLogger(nil)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
