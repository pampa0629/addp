package repository

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/schema"
	"github.com/addp/inference/internal/config"
	"github.com/addp/inference/internal/migration"
	"github.com/addp/inference/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const legacyDeploymentID = "00000000-0000-4000-8000-000000000001"

// The gate first checks a fresh install, then leaves a populated v1 schema
// for the normal prepare-database and restricted runtime checks.
func TestInferencePrepareV1Fixture(t *testing.T) {
	if os.Getenv("ADDP_TEST_INFERENCE_EMPTY_INSTALL") != "1" {
		t.Skip("requires empty gate-owned installation database")
	}
	db, err := bootstrap.OpenPlatformInstallation(config.PlatformDatabase(), "inference")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var tables int64
	if err := db.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = 'inference'").Scan(&tables).Error; err != nil || tables != 0 {
		t.Fatalf("expected empty Inference schema, tables=%d err=%v", tables, err)
	}
	if err := migration.Prepare(); err != nil {
		t.Fatal(err)
	}
	if err := schema.Require(db, "inference", migration.Version); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ALTER TABLE inference.model_deployments DROP COLUMN verified_cpu").Error; err != nil {
		t.Fatal(err)
	}
	if result := db.Exec("UPDATE inference.startup_schema_revision SET version = 1"); result.Error != nil || result.RowsAffected != 1 {
		t.Fatalf("prepare v1 revision: rows=%d err=%v", result.RowsAffected, result.Error)
	}
	legacy := models.ModelDeployment{ID: legacyDeploymentID, ProviderConnectionID: uuid.NewString(), Name: "legacy-cpu",
		UpstreamModel: strings.Repeat("a", 64), Operations: []byte(`["semantic_segment"]`), Modalities: []byte(`["image"]`)}
	if err := db.Omit("VerifiedCPU").Create(&legacy).Error; err != nil {
		t.Fatal(err)
	}
}

func TestInferencePlatformStore(t *testing.T) {
	if os.Getenv("ADDP_TEST_INFERENCE_PLATFORM") != "1" {
		t.Skip("requires gate-owned platform database")
	}
	db, err := bootstrap.OpenPlatformRuntime(config.PlatformDatabase(), "inference", &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := schema.Require(db, "inference", migration.Version); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	store := NewStore(db)
	p := models.ProviderConnection{ID: uuid.NewString(), Name: "provider", ScopeType: "platform", AdapterType: "test", Endpoint: "https://example.invalid"}
	if err := store.CreateProvider(ctx, &p, []models.ProviderTenantGrant{{ProviderConnectionID: p.ID, TenantID: 1}}); err != nil {
		t.Fatal(err)
	}
	d := models.ModelDeployment{ID: uuid.NewString(), ProviderConnectionID: p.ID, Name: "model", UpstreamModel: "test", Operations: []byte(`["chat"]`), Modalities: []byte(`["text"]`)}
	if err := store.CreateDeployment(ctx, &d); err != nil {
		t.Fatal(err)
	}
	read, err := store.GetDeployment(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	if json.Unmarshal(read.Operations, &ops) != nil || len(ops) != 1 || ops[0] != "chat" {
		t.Fatal("lost operations")
	}
	cpu, err := store.GetDeployment(ctx, legacyDeploymentID)
	if err != nil || cpu.Name != "legacy-cpu" || cpu.UpstreamModel != strings.Repeat("a", 64) || cpu.VerifiedCPU != nil {
		t.Fatalf("expected intact unverified v1 deployment after upgrade: %+v, err %v", cpu, err)
	}
	facts := models.CPUVerification{Digest: cpu.UpstreamModel, InstanceMarkers: true}
	for i := 0; i < 2; i++ {
		if err := store.RecordCPUVerification(ctx, cpu.ID, facts); err != nil {
			t.Fatal(err)
		}
	}
	wrong := models.CPUVerification{Digest: strings.Repeat("b", 64)}
	if err := store.RecordCPUVerification(ctx, cpu.ID, wrong); !IsNotFound(err) {
		t.Fatalf("wrong digest: %v", err)
	}
	cpu.Status = models.StatusDisabled
	if err := store.SaveDeployment(ctx, cpu); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordCPUVerification(ctx, cpu.ID, facts); !IsNotFound(err) {
		t.Fatalf("disabled: %v", err)
	}
	saved, err := store.GetDeployment(ctx, cpu.ID)
	if err != nil || saved.VerifiedCPU == nil || *saved.VerifiedCPU != facts || saved.Status != models.StatusDisabled {
		t.Fatalf("lost verification after concurrent edit: %+v, err %v", saved, err)
	}
	a, b := uint(1), uint(2)
	for _, sc := range []struct {
		owner     string
		tenant    *uint
		duplicate bool
	}{{"platform", nil, false}, {"tenant", &a, false}, {"tenant", &b, false}, {"platform", nil, true}, {"tenant", &a, true}} {
		profile := models.ModelProfile{ID: uuid.NewString(), Name: "profile", Code: "same-code", ScopeType: sc.owner, TenantID: sc.tenant, ModelDeploymentID: d.ID}
		err := store.CreateProfile(ctx, &profile)
		if (err != nil) != sc.duplicate {
			t.Fatalf("scope %s duplicate %t: %v", sc.owner, sc.duplicate, err)
		}
	}
	if _, err := store.RotateCredential(ctx, p.ID, "new-ciphertext", "set", 1); err != nil {
		t.Fatal(err)
	}
	var audit models.CredentialAudit
	if err := db.Where("provider_connection_id=?", p.ID).First(&audit).Error; err != nil || audit.OldVersion != 0 || audit.NewVersion != 1 {
		t.Fatalf("credential audit: %v", err)
	}
	// A too-long audit action must undo the provider write in the same transaction.
	if _, err := store.RotateCredential(ctx, p.ID, "uncommitted", "too-long-for-action-column", 1); err == nil {
		t.Fatal("expected audit write rejection")
	}
	readProvider, err := store.GetProvider(ctx, p.ID, false)
	if err != nil || readProvider.CredentialVersion != 1 || readProvider.CredentialCiphertext != "new-ciphertext" {
		t.Fatalf("credential rollback: %v", err)
	}
}
