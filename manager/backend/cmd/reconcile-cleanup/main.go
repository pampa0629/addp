// Command reconcile-cleanup closes one formally verified Manager generation
// hold. It is intentionally explicit and refuses generic unknown effects.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/manager/internal/repository"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func main() {
	dsn := flag.String("dsn", os.Getenv("MANAGER_POSTGRES_RECONCILE_DSN"), "Manager PostgreSQL DSN")
	tenant := flag.Uint("tenant-id", 0, "tenant owning the execution")
	executionID := flag.String("execution-id", "", "unknown generation execution UUID")
	reason := flag.String("reason", "", "formal reconciliation reason")
	flag.Parse()
	if *dsn == "" || *tenant == 0 || *executionID == "" || *reason == "" {
		fmt.Fprintln(os.Stderr, "dsn, tenant-id, execution-id and reason are required")
		os.Exit(2)
	}
	db, err := bootstrap.OpenPostgreSQLDSN(*dsn, &gorm.Config{Logger: logger.Discard})
	if err != nil {
		fmt.Fprintln(os.Stderr, "open Manager PostgreSQL failed, check the platform provider and DSN")
		os.Exit(1)
	}
	if err := repository.ReconcileUnknownGeneration(context.Background(), db, repository.UnknownGenerationReconciliation{
		TenantID:    uint(*tenant),
		ExecutionID: *executionID,
		Reason:      *reason,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "reconcile unknown generation: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("reconciled execution %s\n", *executionID)
}
