package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/addp/common/buildinfo"
	commonclient "github.com/addp/common/client"
	commonexecution "github.com/addp/common/execution"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/security/internal/config"
	"github.com/addp/security/internal/repository"
	"github.com/addp/security/internal/service"
	securityworker "github.com/addp/security/internal/worker"
	"github.com/google/uuid"
)

func main() {
	cfg := config.Load()
	runtimeCtx, cancelRuntime := context.WithCancel(context.Background())
	defer cancelRuntime()
	ctx, stop := signal.NotifyContext(runtimeCtx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	tokens, err := commonclient.NewOAuthServiceTokenSource(cfg.SystemURL, "addp-security", cfg.ServiceClientSecret, nil)
	if err != nil {
		log.Fatalf("Security worker token source failed: %v", err)
	}
	db, err := repository.OpenRuntime(cfg.PlatformDatabase())
	if err != nil {
		log.Fatalf("Security platform database initialization failed: %v", err)
	}
	if err := service.ReconcileGraphOwnerProjections(ctx, db, time.Now().UTC()); err != nil {
		log.Fatalf("Security Graph owner projection initialization failed: %v", err)
	}
	metaClient := commonclient.NewMetaClient(cfg.MetaURL, tokens)
	discoveries := service.NewDiscoveryService(db, func(tenantID uint) service.SecurityFactsReader { return metaClient.WithTenantID(tenantID) })
	if _, err := service.ReconcileStructuredOwnerProjections(ctx, db, time.Now().UTC()); err != nil {
		log.Fatalf("Security structured owner projection reconciliation failed: %v", err)
	}
	workerID := fmt.Sprintf("security-%d-%s", os.Getpid(), uuid.NewString())
	runner, err := securityworker.NewDiscoveryRunner(discoveries, workerID)
	if err != nil {
		log.Fatalf("Security discovery runner configuration failed: %v", err)
	}
	client := commonclient.NewSystemServiceClient(cfg.SystemURL, tokens, nil)
	registration := client.RegisterAndHeartbeat(runtimeCtx, &commonclient.ModuleRegistrationRequest{ModuleName: "security", InstanceID: buildinfo.ProcessInstanceID(), Role: commonclient.ModuleRuntimeRoleWorker, Metadata: map[string]interface{}{"module": "security", "role": "worker", "runtime_name": commonexecution.TaskTypeSensitiveDataDiscovery, "capacity": 1, "capabilities": map[string]interface{}{"detection": map[string]interface{}{"enabled": true}}}})
	modulelifecycle.CancelRuntimeOnFatal(registration, cancelRuntime)
	runner.Run(runtimeCtx, ctx, modulelifecycle.WorkerClaimGate(registration.IsRegistered))
	cancelRuntime()
	<-registration.Done()
}
