// Command monolith runs the four-module prototype on an installed site.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/addp/common/config"
	gateway "github.com/addp/gateway/cmd/app"
	manager "github.com/addp/manager/cmd/app"
	meta "github.com/addp/meta/cmd/app"
	system "github.com/addp/system/cmd/app"
	"github.com/gin-gonic/gin"
)

func main() {
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: monolith")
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
	if err := serve(ctx, system.Run, map[string]func(context.Context) error{
		"gateway": gateway.Run, "meta": meta.Run, "manager": manager.Run,
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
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
