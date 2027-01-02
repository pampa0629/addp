// Command knowledge-admit handles a single private admission exchange. It
// never listens for requests, claims work or starts the indexer.
package main

import (
	"context"
	"errors"
	"os"

	"github.com/addp/knowledge/executor"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var errLogin = errors.New("dedicated Knowledge login required")

func main() {
	// Neither connection diagnostics nor exchanged frames belong in logs.
	if len(os.Args) != 1 || run(os.Getenv("KNOWLEDGE_DSN")) != nil {
		os.Exit(1)
	}
}

func run(dsn string) error {
	if dsn == "" {
		return errLogin
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	pool.SetMaxOpenConns(1)
	// Admission is supported only for a dedicated Knowledge login. In
	// particular a privileged connection with SET ROLE is not equivalent.
	var dedicated bool
	if err := pool.QueryRow("SELECT session_user = 'addp_knowledge' AND current_user = session_user").Scan(&dedicated); err != nil {
		return err
	}
	if !dedicated {
		return errLogin
	}
	return executor.Admit(context.Background(), db, os.Stdin, os.Stdout)
}
