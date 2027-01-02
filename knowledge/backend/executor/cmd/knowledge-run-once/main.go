// Command knowledge-run-once handles at most one bound execution for a tenant.
// Invoke only from the deployment-owned knowledge/backend directory.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/addp/knowledge/executor"
	"github.com/addp/knowledge/executor/internal/privatedb"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		// Database and child diagnostics can contain private material.
		os.Exit(1)
	}
}

func tenantID(args []string) (int, error) {
	if len(args) != 1 {
		return 0, executor.ErrScope
	}
	id, err := strconv.Atoi(args[0])
	if err != nil || id <= 0 || strconv.Itoa(id) != args[0] {
		return 0, executor.ErrScope
	}
	return id, nil
}

func run(ctx context.Context, args []string) error {
	tenant, err := tenantID(args)
	if err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	r := executor.Runner{BackendDir: dir, Worker: "knowledge-" + uuid.NewString(), LeaseDuration: 3 * time.Minute}
	return privatedb.WithLogin(ctx, os.Getenv("KNOWLEDGE_DSN"), func(db *gorm.DB) error {
		id, err := r.RunNext(ctx, db, tenant)
		if id != "" {
			// A claimed ID is not an acknowledgement of publication.
			_, writeErr := fmt.Fprintln(os.Stdout, id)
			return errors.Join(err, writeErr)
		}
		return err
	})
}
