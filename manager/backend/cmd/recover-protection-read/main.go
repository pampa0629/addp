// Command recover-protection-read releases one explicitly verified stale
// Manager protection read registration. It never performs tenant-wide cleanup.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"

	commonConfig "github.com/addp/common/config"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/manager/internal/config"
	"github.com/addp/manager/internal/repository"
)

func main() {
	commonConfig.LoadEnv()
	tenant := flag.Int64("tenant-id", 0, "tenant owning the read")
	readID := flag.String("read-id", "", "exact protection read ID")
	instanceID := flag.String("process-instance-id", "", "exact stopped Manager process instance ID")
	flag.Parse()
	if *tenant <= 0 || *readID == "" || *instanceID == "" {
		log.Fatal("tenant-id, read-id and process-instance-id are required")
	}
	db, err := bootstrap.OpenPlatformInstallation(config.PlatformDatabase(), "manager")
	if err != nil {
		log.Fatalf("open Manager database: %v", err)
	}
	pool, err := db.DB()
	if err != nil {
		log.Fatalf("open Manager database pool: %v", err)
	}
	defer pool.Close()
	if err := repository.RecoverStoppedProtectionRead(context.Background(), db, repository.ProtectionReadRecovery{
		TenantID: *tenant, ReadID: *readID, ProcessInstanceID: *instanceID,
	}); err != nil {
		log.Fatal(err)
	}
	fmt.Fprintf(os.Stdout, "recovered protection read %s for tenant %d\n", *readID, *tenant)
}
