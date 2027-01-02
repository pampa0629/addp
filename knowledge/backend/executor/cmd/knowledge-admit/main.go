// Command knowledge-admit handles a single private admission exchange. It
// never listens for requests, claims work or starts the indexer.
package main

import (
	"context"
	"os"

	"github.com/addp/knowledge/executor"
	"github.com/addp/knowledge/executor/internal/privatedb"
	"gorm.io/gorm"
)

func main() {
	// Neither connection diagnostics nor exchanged frames belong in logs.
	ctx := context.Background()
	if len(os.Args) != 1 || privatedb.WithLogin(ctx, os.Getenv("KNOWLEDGE_DSN"), func(db *gorm.DB) error {
		return executor.Admit(ctx, db, os.Stdin, os.Stdout)
	}) != nil {
		os.Exit(1)
	}
}
