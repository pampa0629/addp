package service

import (
	"context"
	"testing"
	"time"

	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openTileGrantTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS service").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE service.tile_asset_grants (
		id TEXT PRIMARY KEY, tenant_id INTEGER NOT NULL, tile_service_id INTEGER NOT NULL, membership_id INTEGER NOT NULL,
		principal_id INTEGER NOT NULL, permission TEXT NOT NULL, effect TEXT NOT NULL, source_module TEXT NOT NULL,
		source_identity TEXT NOT NULL, contract_fingerprint TEXT NOT NULL, expires_at DATETIME, revoked_at DATETIME,
		created_at DATETIME, updated_at DATETIME, UNIQUE (tenant_id, source_module, source_identity)
	)`).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func TestTileAssetGrantRepositoryIsIdempotentAndChecksExpiry(t *testing.T) {
	db := openTileGrantTestDB(t)
	repo := repository.NewTileAssetGrantRepository(db)
	expires := time.Now().UTC().Add(time.Hour)
	input := models.TileAssetGrant{TenantID: 7, TileServiceID: 11, MembershipID: 23, PrincipalID: 91, ContractFingerprint: "sha256:tile", ExpiresAt: &expires}
	first, err := repo.Fulfill(input)
	if err != nil {
		t.Fatal(err)
	}
	second, err := repo.Fulfill(input)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID {
		t.Fatalf("idempotent fulfill changed id: %s != %s", first.ID, second.ID)
	}
	conflict := input
	conflict.MembershipID = 24
	if _, err := repo.Fulfill(conflict); err != repository.ErrTileAssetGrantConflict {
		t.Fatalf("conflict error = %v", err)
	}
	allowed, err := repo.Allows(7, 11, 23, time.Now().UTC())
	if err != nil || !allowed {
		t.Fatalf("active grant allowed=%v err=%v", allowed, err)
	}
	allowed, err = repo.Allows(8, 11, 23, time.Now().UTC())
	if err != nil || allowed {
		t.Fatalf("cross-tenant grant allowed=%v err=%v", allowed, err)
	}
	if err := db.Model(&models.TileAssetGrant{}).Where("id = ?", first.ID).Update("expires_at", time.Now().UTC().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	allowed, err = repo.Allows(7, 11, 23, time.Now().UTC())
	if err != nil || allowed {
		t.Fatalf("expired grant allowed=%v err=%v", allowed, err)
	}
}

func TestTileAssetGrantServiceRevokeDoesNotRevalidateCurrentTile(t *testing.T) {
	db := openTileGrantTestDB(t)
	svc := NewTileAssetGrantService(db, nil)
	now := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	expires := now.Add(time.Hour)
	request := models.AssetTileResourceGrantRequest{
		ResourceType: models.TileAssetGrantResourceType, ResourceID: "53",
		SubjectType: models.TileAssetGrantSubjectType, SubjectID: "42", SubjectPrincipalID: "91",
		Permission: models.TileAssetGrantPermission, ContractFingerprint: "sha256:old-tile", ExpiresAt: &expires,
	}
	input := models.TileAssetGrant{ID: uuid.New(), TenantID: 7, TileServiceID: 53, MembershipID: 42, PrincipalID: 91, Permission: models.TileAssetGrantPermission, Effect: models.TileAssetGrantEffectAllow, SourceModule: models.TileAssetGrantSourceAsset, SourceIdentity: "73", ContractFingerprint: "sha256:old-tile", ExpiresAt: &expires}
	if err := db.Create(&input).Error; err != nil {
		t.Fatal(err)
	}
	response, err := svc.Revoke(context.Background(), 7, "73", request)
	if err != nil {
		t.Fatal(err)
	}
	if response.Status != models.TileAssetGrantStatusRevoked || response.SourceIdentity != "73" {
		t.Fatalf("response = %+v", response)
	}
}
