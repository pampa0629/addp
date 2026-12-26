package service

import (
	"context"
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestQueryAccessAllowsGrantAndRevoke(t *testing.T) {
	db := openQueryServiceCreateTestDB(t)
	if err := db.AutoMigrate(&models.ApplicationManager{}, &models.ServiceManager{}); err != nil {
		t.Fatal(err)
	}
	query := &models.QueryService{
		TenantID: 7, ServiceName: "member-query-access", Title: "Member query access",
		ConfigType: "sql", DataConfig: models.JSONB{}, Protocols: models.JSONB{},
		Status: "active", CreatedBy: 11,
	}
	if err := db.Select("TenantID", "ServiceName", "Title", "ConfigType", "Status", "OwnerMembershipID", "CreatedBy", "DataConfig", "Protocols").Create(query).Error; err != nil {
		t.Fatal(err)
	}
	access := NewQueryAccess(db, nil)
	caller := models.ServiceActor{Tenant: 7, Principal: 99, Membership: 23}
	otherTenant := models.ServiceActor{Tenant: 8, Principal: 99, Membership: 23}
	grant := &models.QueryAccessRule{
		TenantID: 7, QueryServiceID: query.ID, MembershipID: 23, OwnerID: 11,
		Permission: invokeQuery, Effect: "allow", GrantedAt: time.Now().UTC(),
	}
	if err := db.Create(grant).Error; err != nil {
		t.Fatal(err)
	}
	if !access.Allows(context.Background(), caller, query.ID) {
		t.Fatal("active member grant should allow query execution")
	}
	if access.Allows(context.Background(), otherTenant, query.ID) {
		t.Fatal("grant must not cross tenant boundary")
	}
	if err := db.Create(&models.ApplicationManager{TenantID: 7, ServiceType: models.ConsumerServiceTypeQuery, ServiceID: query.ID, MembershipID: 31}).Error; err != nil {
		t.Fatal(err)
	}
	if err := access.Change(repository.WithActor(t.Context(), models.ServiceActor{Tenant: 7, Principal: 99, Membership: 31}), 7, 99, query.ID, 23, false); !errors.Is(err, commonapi.ErrForbidden) || !access.Allows(t.Context(), caller, query.ID) {
		t.Fatal("application manager changed member access")
	}
	if err := access.Change(repository.WithActor(t.Context(), models.ServiceActor{Tenant: 7, Principal: 11, Membership: 1}), 7, 11, query.ID, 23, false); err != nil {
		t.Fatal(err)
	}
	if access.Allows(context.Background(), caller, query.ID) {
		t.Fatal("revoked member grant should deny query execution")
	}
}

func TestQueryAccessAllowsActiveAssetGrantAndRejectsExpiryAndRevocation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS service").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE service.query_services (
		source_revision TEXT NOT NULL DEFAULT '',
		version INTEGER NOT NULL DEFAULT 1,
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		service_name TEXT NOT NULL,
		title TEXT NOT NULL,
		description TEXT,
		keywords TEXT,
		config_type TEXT NOT NULL,
		engine_id INTEGER,
		runtime_engine_id INTEGER,
		schema_name TEXT,
		table_name TEXT,
		sql_query TEXT,
		named_parameters JSON NOT NULL DEFAULT '[]',
		data_config JSON NOT NULL DEFAULT '{}',
		protocols JSON NOT NULL DEFAULT '{}',
		status TEXT NOT NULL DEFAULT 'active',
		public_access BOOLEAN DEFAULT FALSE,
		max_features INTEGER,
		error_message TEXT,
		owner_membership_id INTEGER NOT NULL DEFAULT 0,
		created_by INTEGER NOT NULL,
		created_at DATETIME,
		updated_at DATETIME
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE service.query_asset_grants (
		id TEXT PRIMARY KEY,
		tenant_id INTEGER NOT NULL,
		query_service_id INTEGER NOT NULL,
		membership_id INTEGER NOT NULL,
		principal_id INTEGER NOT NULL,
		permission TEXT NOT NULL,
		effect TEXT NOT NULL,
		source_module TEXT NOT NULL,
		source_identity TEXT NOT NULL,
		contract_fingerprint TEXT NOT NULL,
		expires_at DATETIME,
		revoked_at DATETIME,
		created_at DATETIME,
		updated_at DATETIME,
		UNIQUE (tenant_id, source_module, source_identity)
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE service.service_managers (
		tenant_id INTEGER NOT NULL, service_type TEXT NOT NULL, service_id INTEGER NOT NULL, membership_id INTEGER NOT NULL
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE service.query_access_rules (
		tenant_id INTEGER NOT NULL, query_service_id INTEGER NOT NULL, membership_id INTEGER NOT NULL,
		permission TEXT NOT NULL, effect TEXT NOT NULL, revoked_at DATETIME
	)`).Error; err != nil {
		t.Fatal(err)
	}
	query := &models.QueryService{TenantID: 7, ServiceName: "asset-query-access", Title: "Asset query access", ConfigType: "sql", DataConfig: models.JSONB{}, Protocols: models.JSONB{}, Status: "active", CreatedBy: 11}
	if err := db.Create(query).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	grant := &models.QueryAssetGrant{
		ID:       uuid.New(),
		TenantID: 7, QueryServiceID: query.ID, MembershipID: 23, PrincipalID: 91,
		Permission: models.QueryAssetGrantPermission, Effect: models.QueryAssetGrantEffectAllow,
		SourceModule: models.QueryAssetGrantSourceAsset, SourceIdentity: "73",
		ContractFingerprint: "sha256:contract", ExpiresAt: ptrTime(now.Add(time.Hour)),
	}
	if err := db.Create(grant).Error; err != nil {
		t.Fatal(err)
	}
	access := NewQueryAccess(db, nil)
	actor := models.ServiceActor{Tenant: 7, Principal: 91, Membership: 23}
	if !access.Allows(context.Background(), actor, query.ID) {
		t.Fatal("active Asset grant should allow query execution")
	}
	if access.AllowsForIntent(context.Background(), actor, query.ID, "export") {
		t.Fatal("Asset query offering must not allow export")
	}
	if access.AllowsForIntent(context.Background(), actor, query.ID, "ogc") {
		t.Fatal("Asset query offering must not allow OGC access")
	}
	if access.Allows(context.Background(), models.ServiceActor{Tenant: 8, Principal: 91, Membership: 23}, query.ID) {
		t.Fatal("Asset grant must not cross tenant boundary")
	}
	if err := db.Model(grant).Update("expires_at", now.Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	if access.Allows(context.Background(), actor, query.ID) {
		t.Fatal("expired Asset grant should deny query execution")
	}
	if err := db.Model(grant).Update("revoked_at", now).Error; err != nil {
		t.Fatal(err)
	}
	if access.Allows(context.Background(), actor, query.ID) {
		t.Fatal("revoked Asset grant should deny query execution")
	}
}

func TestQueryAssetGrantRevokeDoesNotRequireCurrentServiceContract(t *testing.T) {
	db := openQueryServiceCreateTestDB(t)
	if err := db.Exec(`CREATE TABLE service.query_asset_grants (
		id TEXT PRIMARY KEY,
		tenant_id INTEGER NOT NULL,
		query_service_id INTEGER NOT NULL,
		membership_id INTEGER NOT NULL,
		principal_id INTEGER NOT NULL,
		permission TEXT NOT NULL,
		effect TEXT NOT NULL,
		source_module TEXT NOT NULL,
		source_identity TEXT NOT NULL,
		contract_fingerprint TEXT NOT NULL,
		expires_at DATETIME,
		revoked_at DATETIME,
		created_at DATETIME,
		updated_at DATETIME,
		UNIQUE (tenant_id, source_module, source_identity)
	)`).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	svc := NewQueryAssetGrantService(db, nil)
	svc.now = func() time.Time { return now }
	expiresAt := now.Add(time.Hour)
	request := models.AssetQueryResourceGrantRequest{
		ResourceType: models.QueryAssetGrantResourceType, ResourceID: "53",
		SubjectType: models.QueryAssetGrantSubjectType, SubjectID: "42", SubjectPrincipalID: "91",
		Permission: models.QueryAssetGrantPermission, ContractFingerprint: "sha256:old-contract", ExpiresAt: &expiresAt,
	}
	response, err := svc.Revoke(context.Background(), 7, "73", request)
	if err != nil {
		t.Fatal(err)
	}
	if response.Status != models.QueryAssetGrantStatusRevoked || response.SourceIdentity != "73" {
		t.Fatalf("revocation response = %+v", response)
	}
}

func ptrTime(value time.Time) *time.Time { return &value }
