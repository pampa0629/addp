package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/addp/transfer/cmd/app"

	"errors"

	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/logger"

	"github.com/addp/common/schema"
	"github.com/addp/transfer/internal/config"

	transferRepo "github.com/addp/transfer/internal/repository"
)

// @title           ADDP Transfer API
// @version         1.0
// @host      localhost:8083
// @BasePath  /api/v1/transfer
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization

func main() {
	// 设置本地时区为 Asia/Shanghai (CST)
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		log.Printf("⚠️  无法加载时区，使用系统默认时区: %v", err)
	} else {
		time.Local = loc
		log.Printf("✅ 时区已设置为: %s", loc.String())
	}

	if len(os.Args) > 1 {
		cfg := config.LoadControlPlane()

		if len(os.Args) != 2 || os.Args[1] != "prepare-database" {
			fmt.Fprintln(os.Stderr, "expected prepare-database")
			os.Exit(2)
		}
		db, err := bootstrap.OpenPlatformInstallation(cfg.PlatformDatabase(), "transfer")
		if err != nil {
			log.Fatal(err)
		}
		if err := transferRepo.PrepareDatabase(db); err != nil {
			var pending *schema.PendingMySQLTriggers
			if errors.As(err, &pending) {
				if err := pending.WriteSQL(os.Stdout, "transfer"); err != nil {
					log.Fatal(err)
				}
				os.Exit(3)
			}
			log.Fatal(err)
		}
		return
	}

	logLevel := os.Getenv("LOG_LEVEL")
	if logLevel == "" {
		logLevel = "info"
	}

	logger.Init(logger.Options{
		Level: logLevel,

		AddSource:      true,
		RedirectStdLog: true,
	})
	logger.L().Info("transfer backend starting",
		"version", "0.0.20",
		"log_level", logLevel,
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
