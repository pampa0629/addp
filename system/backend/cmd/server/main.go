package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/schema"
	"github.com/addp/system/cmd/app"
	"github.com/gin-gonic/gin"
)

// @title           ADDP System API
// @version         1.0

// @host      localhost:8180
// @BasePath  /api/v1/system

// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Type "Bearer" followed by a space and an ADDP opaque access token.
func main() {
	if len(os.Args) == 2 && os.Args[1] == "check-database" {
		if err := app.CheckDatabase(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "prepare-database" {
		strictHistory := len(os.Args) == 4 && os.Args[2] == "system" && os.Args[3] == "--require-complete-history"
		if len(os.Args) != 3 && !strictHistory {
			fmt.Fprintln(os.Stderr, "expected prepare-database common or prepare-database system [--require-complete-history]")
			os.Exit(2)
		}
		err := prepareDatabase(os.Args[2], os.Stdout, strictHistory)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			var pending *schema.PendingMySQLTriggers
			if errors.As(err, &pending) {
				os.Exit(3)
			}
			os.Exit(1)
		}
		return
	}

	if len(os.Args) > 1 && (os.Args[1] == "provision-log-observer" || os.Args[1] == "provision-module-publisher" || os.Args[1] == "publish-module-declaration") {
		if err := runModuleDeployment(os.Args[1:], os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "unknown System command")
		os.Exit(2)
	}
	// 加载根目录统一的环境变量
	commonConfig.LoadEnv()
	commonConfig.InitLogger(nil)

	if os.Getenv("ENV") == "production" {
		gin.SetMode(gin.ReleaseMode)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx, nil); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
