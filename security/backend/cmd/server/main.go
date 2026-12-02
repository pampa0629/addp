package main

import (
	"context"
	"github.com/addp/common/dataprotection"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	commonclient "github.com/addp/common/client"
	commonconfig "github.com/addp/common/config"
	"github.com/addp/common/modulelifecycle"
	_ "github.com/addp/security/i18n"
	"github.com/addp/security/internal/api"
	"github.com/addp/security/internal/config"
	"github.com/addp/security/internal/repository"
	"github.com/addp/security/internal/service"
)

// @title ADDP Security API
// @version 1.0
// @host localhost:8194
// @BasePath /api/v1/security
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
func main() {
	cfg := config.Load()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(os.Args) > 1 {
		if len(os.Args) != 2 || os.Args[1] != "prepare-database" {
			log.Fatal("usage: security-backend [prepare-database]")
		}
		if err := repository.PrepareDatabase(ctx, cfg.PlatformDatabase()); err != nil {
			log.Fatalf("Security database preparation failed: %v", err)
		}
		return
	}
	db, err := repository.OpenRuntime(cfg.PlatformDatabase())
	if err != nil {
		log.Fatalf("Security platform database initialization failed: %v", err)
	}
	if err := service.ReconcileGraphOwnerProjections(ctx, db, time.Now().UTC()); err != nil {
		log.Fatalf("Security Graph owner projection initialization failed: %v", err)
	}
	tokenSource, err := commonclient.NewOAuthServiceTokenSource(cfg.SystemURL, "addp-security", cfg.ServiceClientSecret, nil)
	if err != nil {
		log.Fatalf("Security service token source failed: %v", err)
	}
	systemClient := commonclient.NewSystemServiceClient(cfg.SystemURL, tokenSource, nil)
	metaClient := commonclient.NewMetaClient(cfg.MetaURL, tokenSource)
	definitions := service.NewDefinitionService(db)
	enrollments := service.NewEnrollmentService(db, func(ctx context.Context, tenantID uint, raw string) (*dataprotection.SelectedItemIdentity, error) {
		return metaClient.WithTenantID(tenantID).ResolveProtectionItem(ctx, raw)
	})
	discoveries := service.NewDiscoveryService(db, nil)
	assessments := service.NewAssessmentService(db, func(tenantID uint) service.SecurityFactsReader { return metaClient.WithTenantID(tenantID) })
	policies := service.NewPolicyService(db)
	exemptions := service.NewExemptionService(db)
	accessRequests := service.NewAccessRequestService(db, func(ctx context.Context, tenantID int64, ids []int64) (map[int64]string, error) {
		actors, err := systemClient.WithTenantID(uint(tenantID)).ResolveSecurityAccessActors(ctx, ids)
		if err != nil {
			return nil, err
		}
		result := make(map[int64]string, len(actors))
		for _, actor := range actors {
			result[actor.ID] = actor.DisplayName
		}
		return result, nil
	})
	if err := accessRequests.BackfillActorSnapshots(ctx); err != nil {
		log.Fatalf("Security protection access actor snapshot backfill failed: %v", err)
	}
	lifecycle := modulelifecycle.NewBusiness("security", commonclient.ModuleRuntimeRoleBackend)
	router := api.SetupRouter(definitions, enrollments, discoveries, assessments, policies, exemptions, accessRequests, cfg.SystemURL, lifecycle)
	listener, err := net.Listen("tcp", ":"+cfg.Port)
	if err != nil {
		log.Fatalf("Security listener failed: %v", err)
	}
	go func() {
		if err := router.RunListener(listener); err != nil {
			log.Printf("Security server stopped: %v", err)
			stop()
		}
	}()
	serviceURL := commonconfig.BuildServiceURL(commonconfig.GetServiceHost(), cfg.Port)
	registration := systemClient.RegisterAndHeartbeat(ctx, &commonclient.ModuleRegistrationRequest{ModuleName: "security", ModuleURL: serviceURL, HealthCheckURL: serviceURL + "/health/ready", Metadata: map[string]interface{}{"module": "security"}})
	lifecycle.AttachRegistration(registration)
	modulelifecycle.CancelRuntimeOnFatal(registration, stop)
	<-ctx.Done()
	<-registration.Done()
}
