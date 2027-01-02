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

type command struct {
	tenant int
	target string
	check  bool
}

func parse(args []string) (command, error) {
	if len(args) == 1 && args[0] == "--check" {
		return command{check: true}, nil
	}
	if len(args) < 1 || len(args) > 2 {
		return command{}, executor.ErrScope
	}
	id, err := strconv.Atoi(args[0])
	if err != nil || id <= 0 || strconv.Itoa(id) != args[0] {
		return command{}, executor.ErrScope
	}
	cmd := command{tenant: id}
	if len(args) == 2 {
		target, err := uuid.Parse(args[1])
		if err != nil || target == uuid.Nil || target.String() != args[1] {
			return command{}, executor.ErrScope
		}
		cmd.target = args[1]
	}
	return cmd, nil
}

func run(ctx context.Context, args []string) error {
	cmd, err := parse(args)
	if err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	r := executor.Runner{BackendDir: dir, ExecutionID: cmd.target, Worker: "knowledge-" + uuid.NewString(), LeaseDuration: 3 * time.Minute}
	return privatedb.WithLogin(ctx, os.Getenv("KNOWLEDGE_DSN"), func(db *gorm.DB) error {
		if cmd.check {
			pdf, err := r.Check(ctx)
			if err != nil {
				return err
			}
			status := "ready-text"
			if pdf {
				status = "ready-pdf"
			}
			_, err = fmt.Fprintln(os.Stdout, status)
			return err
		}
		id, err := r.RunNext(ctx, db, cmd.tenant)
		if id != "" {
			// A claimed ID is not an acknowledgement of publication.
			_, writeErr := fmt.Fprintln(os.Stdout, id)
			return errors.Join(err, writeErr)
		}
		return err
	})
}
