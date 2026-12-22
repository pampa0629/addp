// Command monolith runs the modular monolith on an installed site.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	asset "github.com/addp/asset/cmd/app"
	catalog "github.com/addp/catalog/cmd/app"
	"github.com/addp/common/config"
	develop "github.com/addp/develop/backend/cmd/app"
	gateway "github.com/addp/gateway/cmd/app"
	graph "github.com/addp/graph/cmd/app"
	manager "github.com/addp/manager/cmd/app"
	meta "github.com/addp/meta/cmd/app"
	model "github.com/addp/model/cmd/app"
	monitor "github.com/addp/monitor/cmd/app"
	ontology "github.com/addp/ontology/cmd/app"
	orchestrator "github.com/addp/orchestrator/cmd/app"
	portal "github.com/addp/portal/cmd/app"
	quality "github.com/addp/quality/cmd/app"
	service "github.com/addp/service/cmd/app"
	standard "github.com/addp/standard/cmd/app"
	system "github.com/addp/system/cmd/app"
	transfer "github.com/addp/transfer/cmd/app"
	workbench "github.com/addp/workbench/cmd/app"
	"github.com/gin-gonic/gin"
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "compose" {
		if err := writeCompose(os.Stdin, os.Stdout, os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: monolith [compose IMAGE]")
		os.Exit(2)
	}
	config.LoadEnv()
	if os.Getenv("DB_SCHEMA") != "" {
		fmt.Fprintln(os.Stderr, "monolith requires DB_SCHEMA to be unset so each module selects its own schema")
		os.Exit(2)
	}
	config.InitLogger(nil)
	if os.Getenv("ENV") == "production" {
		gin.SetMode(gin.ReleaseMode)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := serve(ctx, system.Run, modules())
	if ctx.Err() != nil {
		log.Println("收到停止信号，ADDP 单体正在退出")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func modules() map[string]func(context.Context) error {
	return map[string]func(context.Context) error{
		"asset":        asset.Run,
		"catalog":      catalog.Run,
		"develop":      develop.Run,
		"gateway":      gateway.Run,
		"graph":        graph.Run,
		"manager":      manager.Run,
		"meta":         meta.Run,
		"model":        model.Run,
		"monitor":      monitor.Run,
		"ontology":     ontology.Run,
		"orchestrator": orchestrator.Run,
		"portal":       portal.Run,
		"quality":      quality.Run,
		"service":      service.Run,
		"standard":     standard.Run,
		"transfer":     transfer.RunMonolith,
		"workbench":    workbench.Run,
	}
}

// System must outlive its clients so they can surrender their leases.
func serve(parent context.Context, runSystem func(context.Context, func()) error, clients map[string]func(context.Context) error) error {
	systemCtx, stopSystem := context.WithCancel(context.WithoutCancel(parent))
	defer stopSystem()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	listening := make(chan struct{})
	systemDone := make(chan error, 1)
	go func() {
		systemDone <- runSystem(systemCtx, func() { close(listening) })
		cancel()
	}()
	select {
	case <-listening:
	case <-ctx.Done():
		stopSystem()
		return <-systemDone
	}
	results := make(chan error, len(clients))
	for name, run := range clients {
		go func() {
			err := run(ctx)
			if err == nil && ctx.Err() == nil {
				err = errors.New("module stopped unexpectedly")
			}
			if err != nil {
				err = fmt.Errorf("%s: %w", name, err)
			}
			results <- err
			cancel()
		}()
	}
	var result error
	for range clients {
		result = errors.Join(result, <-results)
	}
	stopSystem()
	return errors.Join(result, <-systemDone)
}
