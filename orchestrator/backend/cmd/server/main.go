package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/addp/orchestrator/cmd/app"

	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/orchestrator/internal/config"
	"github.com/addp/orchestrator/internal/service"
)

// @title           ADDP Orchestrator API
// @version         1.0
// @host      localhost:8084
// @BasePath  /api/v1/orchestrator
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization

func main() {
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "prepare-database" {
			fmt.Fprintln(os.Stderr, "expected prepare-database")
			os.Exit(2)
		}
		db, err := bootstrap.OpenPlatformInstallation(config.PlatformDatabase(), "orchestrator")
		if err != nil {
			log.Fatal(err)
		}
		if err := service.PrepareSchema(db); err != nil {
			log.Fatal(err)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := app.Run(ctx)
	if ctx.Err() != nil {
		log.Println("收到停止信号，Orchestrator 正在退出")
	}
	if err != nil {
		log.Fatal(err)
	}
}
