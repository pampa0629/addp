package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/addp/asset/internal/models"
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/infra/database/databasetest"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fakeGrantCatalog struct {
	resolution   commonClient.CatalogReferenceResolution
	beforeReturn func()
}

func (catalog fakeGrantCatalog) ResolveReferences(_ context.Context, _ uint, ids []uuid.UUID) ([]commonClient.CatalogReferenceResolution, error) {
	resolution := catalog.resolution
	resolution.ID = ids[0]
	if catalog.beforeReturn != nil {
		catalog.beforeReturn()
	}
	return []commonClient.CatalogReferenceResolution{resolution}, nil
}

type fakeGrantOwner struct {
	fulfilled    int
	revoked      int
	failure      error
	beforeReturn func()
}

type recordNotFoundCaptureLogger struct {
	recordNotFoundCount int
}

func (capture *recordNotFoundCaptureLogger) LogMode(logger.LogLevel) logger.Interface      { return capture }
func (capture *recordNotFoundCaptureLogger) Info(context.Context, string, ...interface{})  {}
func (capture *recordNotFoundCaptureLogger) Warn(context.Context, string, ...interface{})  {}
func (capture *recordNotFoundCaptureLogger) Error(context.Context, string, ...interface{}) {}
func (capture *recordNotFoundCaptureLogger) Trace(_ context.Context, _ time.Time, _ func() (string, int64), err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		capture.recordNotFoundCount++
	}
}

func (owner *fakeGrantOwner) FulfillAssetGrant(_ context.Context, _ uint, _ int64, _ commonClient.WorkbenchAssetResourceGrantRequest) (*commonClient.WorkbenchAssetResourceGrantResponse, error) {
	owner.fulfilled++
	if owner.beforeReturn != nil {
		owner.beforeReturn()
	}
	return &commonClient.WorkbenchAssetResourceGrantResponse{}, owner.failure
}

func (owner *fakeGrantOwner) RevokeAssetGrant(_ context.Context, _ uint, _ int64, _ commonClient.WorkbenchAssetResourceGrantRequest) (*commonClient.WorkbenchAssetResourceGrantResponse, error) {
	owner.revoked++
	if owner.beforeReturn != nil {
		owner.beforeReturn()
	}
	return &commonClient.WorkbenchAssetResourceGrantResponse{}, owner.failure
}

func TestGrantFulfillmentReconcilesOwnerRuleAndRevocation(t *testing.T) {
	db := openGrantFulfillmentTestDB(t)
	now := time.Date(2026, 8, 27, 8, 0, 0, 0, time.UTC)
	authorization, applicationID := seedPendingApplicationAuthorization(t, db, now)
	resourceID := uuid.New()
	owner := &fakeGrantOwner{}
	reconciler := &GrantFulfillmentService{
		db: db,
		catalog: fakeGrantCatalog{resolution: commonClient.CatalogReferenceResolution{
			ID: uuid.New(), Found: true, Selectable: true, Publishable: true,
			EntryType: "data_application", SourceModule: "workbench", SourceType: "data_application", SourceIdentity: resourceID.String(),
		}},
		owner: owner,
		now:   func() time.Time { return now },
	}

	processed, err := reconciler.ReconcileOnce(context.Background())
	if err != nil || !processed || owner.fulfilled != 1 {
		t.Fatalf("fulfill processed=%v owner=%#v err=%v", processed, owner, err)
	}
	if err := db.First(&authorization, authorization.ID).Error; err != nil {
		t.Fatal(err)
	}
	if authorization.Status != models.AuthorizationStatusEffective || authorization.TargetResourceID != resourceID.String() || authorization.FulfilledAt == nil {
		t.Fatalf("effective authorization = %#v", authorization)
	}

	if err := NewApplicationService(db, NewAuthorizationService(db)).RevokeByApplication(7, 22, applicationID); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if err := db.Model(&models.Authorization{}).Where("id = ?", authorization.ID).Update("next_attempt_at", now).Error; err != nil {
		t.Fatal(err)
	}
	processed, err = reconciler.ReconcileOnce(context.Background())
	if err != nil || !processed || owner.revoked != 1 {
		t.Fatalf("revoke processed=%v owner=%#v err=%v", processed, owner, err)
	}
	if err := db.First(&authorization, authorization.ID).Error; err != nil {
		t.Fatal(err)
	}
	if authorization.Status != models.AuthorizationStatusRevoked || authorization.RevokedAt == nil {
		t.Fatalf("revoked authorization = %#v", authorization)
	}
}

func TestGrantFulfillmentRetainsPendingStateForRetry(t *testing.T) {
	db := openGrantFulfillmentTestDB(t)
	now := time.Date(2026, 8, 27, 8, 0, 0, 0, time.UTC)
	authorization, _ := seedPendingApplicationAuthorization(t, db, now)
	resourceID := uuid.New()
	owner := &fakeGrantOwner{failure: errors.New("owner unavailable")}
	reconciler := &GrantFulfillmentService{
		db: db,
		catalog: fakeGrantCatalog{resolution: commonClient.CatalogReferenceResolution{
			ID: uuid.New(), Found: true, Selectable: true, Publishable: true,
			EntryType: "data_application", SourceModule: "workbench", SourceType: "data_application", SourceIdentity: resourceID.String(),
		}},
		owner: owner, now: func() time.Time { return now },
	}
	if processed, err := reconciler.ReconcileOnce(context.Background()); !processed || err == nil {
		t.Fatalf("processed=%v err=%v", processed, err)
	}
	if err := db.First(&authorization, authorization.ID).Error; err != nil {
		t.Fatal(err)
	}
	if authorization.Status != models.AuthorizationStatusPending || authorization.FulfillmentAttempt != 1 || authorization.FulfillmentLastError != "owner unavailable" || authorization.NextAttemptAt == nil {
		t.Fatalf("retry authorization = %#v", authorization)
	}
}

func TestGrantFulfillmentLateResponses(t *testing.T) {
	checkLateGrantResponses(t, openGrantFulfillmentTestDB)
}

func checkLateGrantResponses(t *testing.T, open func(*testing.T) *gorm.DB) {
	for _, phase := range []string{"catalog", "revocation_during_resolution", "fulfill", "revoke", "failure"} {
		t.Run(phase, func(t *testing.T) {
			db := open(t)
			now := time.Now().UTC().Truncate(time.Microsecond)
			row, _ := seedPendingApplicationAuthorization(t, db, now)
			if phase == "revoke" {
				if err := db.Model(&row).Update("status", models.AuthorizationStatusRevocationPending).Error; err != nil {
					t.Fatal(err)
				}
			}
			clock := func() time.Time { return now }
			catalog := fakeGrantCatalog{resolution: commonClient.CatalogReferenceResolution{
				Found: true, Publishable: true, EntryType: "data_application", SourceModule: "workbench",
				SourceType: "data_application", SourceIdentity: uuid.NewString(),
			}}
			newOwner := &fakeGrantOwner{}
			newer := &GrantFulfillmentService{db: db, now: clock, catalog: catalog, owner: newOwner}
			// Resume the first replica only after the second has claimed the retry.
			retry := func() {
				now = now.Add(grantRetryDelay(1))
				processed, err := newer.ReconcileOnce(t.Context())
				if !processed || (err != nil) != (newOwner.failure != nil) {
					t.Fatalf("retry processed=%v err=%v", processed, err)
				}
			}
			oldOwner := &fakeGrantOwner{}
			oldCatalog := catalog
			switch phase {
			case "catalog":
				oldCatalog.resolution.SourceIdentity = uuid.NewString()
				oldCatalog.beforeReturn = retry
			case "revocation_during_resolution":
				oldCatalog.beforeReturn = func() {
					if err := NewAuthorizationService(db).Revoke(uint(row.TenantID), 22, row.ID); err != nil {
						t.Fatal(err)
					}
				}
			case "failure":
				oldOwner.failure = errors.New("late failure")
				oldOwner.beforeReturn = retry
			default:
				newOwner.failure = errors.New("retry unavailable")
				oldOwner.beforeReturn = retry
			}
			older := &GrantFulfillmentService{db: db, now: clock, catalog: oldCatalog, owner: oldOwner}
			processed, err := older.ReconcileOnce(t.Context())
			if !processed || !errors.Is(err, oldOwner.failure) {
				t.Fatalf("first processed=%v err=%v", processed, err)
			}
			var got models.Authorization
			if err := db.First(&got, row.ID).Error; err != nil {
				t.Fatal(err)
			}
			if phase == "revocation_during_resolution" {
				if got.Status != models.AuthorizationStatusRevocationPending || got.FulfillmentAttempt != 1 ||
					got.TargetResourceID != "" || oldOwner.fulfilled != 0 {
					t.Fatalf("stale resolution after revocation: %s target=%s calls=%d", got.Status, got.TargetResourceID, oldOwner.fulfilled)
				}
				return
			}
			if got.FulfillmentAttempt != 2 || got.TargetResourceID != catalog.resolution.SourceIdentity ||
				(phase == "catalog" && oldOwner.fulfilled != 0) {
				t.Fatalf("stale target or owner call: attempt=%d target=%s calls=%d", got.FulfillmentAttempt, got.TargetResourceID, oldOwner.fulfilled)
			}
			if newOwner.failure == nil {
				if got.Status != models.AuthorizationStatusEffective || got.FulfillmentLastError != "" {
					t.Fatalf("retry success overwritten: %s %q", got.Status, got.FulfillmentLastError)
				}
			} else if got.Status != row.Status || got.NextAttemptAt == nil || got.FulfillmentLastError != newOwner.failure.Error() {
				t.Fatalf("retry state overwritten: %s %q", got.Status, got.FulfillmentLastError)
			}
		})
	}
}

func TestGrantFulfillmentEmptyQueueDoesNotEmitRecordNotFound(t *testing.T) {
	db := openGrantFulfillmentTestDB(t)
	capture := &recordNotFoundCaptureLogger{}
	db = db.Session(&gorm.Session{Logger: capture})
	reconciler := &GrantFulfillmentService{db: db, now: func() time.Time {
		return time.Date(2026, 8, 27, 8, 0, 0, 0, time.UTC)
	}}

	processed, err := reconciler.ReconcileOnce(context.Background())
	if err != nil || processed {
		t.Fatalf("empty queue processed=%v err=%v", processed, err)
	}
	if capture.recordNotFoundCount != 0 {
		t.Fatalf("empty queue emitted %d record-not-found traces", capture.recordNotFoundCount)
	}
}

func TestGrantFulfillmentClaimAgainstPostgres(t *testing.T) {
	checkLateGrantResponses(t, openAssetServicePostgresTestDB)
	db := openAssetServicePostgresTestDB(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	want, _ := seedPendingApplicationAuthorization(t, db, now)
	clock := func() time.Time { return now }
	second := &GrantFulfillmentService{db: db, now: clock}
	var retryAt time.Time

	// Keep the first claim uncommitted so the second connection encounters its row lock.
	err := db.Transaction(func(tx *gorm.DB) error {
		first := &GrantFulfillmentService{db: tx, now: clock}
		claimed, err := first.claimOne(t.Context())
		if err != nil || claimed == nil || claimed.ID != want.ID || claimed.FulfillmentAttempt != 1 || claimed.NextAttemptAt == nil {
			t.Fatalf("first claim = %+v, err = %v", claimed, err)
		}
		retryAt = *claimed.NextAttemptAt
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if duplicate, err := second.claimOne(ctx); err != nil || duplicate != nil {
			t.Fatalf("claim while locked = %+v, err = %v", duplicate, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	now = retryAt.Add(-time.Microsecond)
	if early, err := second.claimOne(t.Context()); err != nil || early != nil {
		t.Fatalf("claim before retry time = %+v, err = %v", early, err)
	}
	now = retryAt
	retried, err := second.claimOne(t.Context())
	if err != nil || retried == nil || retried.ID != want.ID || retried.FulfillmentAttempt != 2 {
		t.Fatalf("claim at retry time = %+v, err = %v", retried, err)
	}
}

func seedPendingApplicationAuthorization(t *testing.T, db *gorm.DB, now time.Time) (models.Authorization, int64) {
	t.Helper()
	typeDefinition := models.TypeDefinition{TenantID: 0, Name: "Data application", Code: "application", Enabled: true}
	if err := db.Create(&typeDefinition).Error; err != nil {
		t.Fatal(err)
	}
	asset := models.Asset{TenantID: 7, Name: "Orders app", TypeID: typeDefinition.ID, Status: "published", OwnerID: 11, CreatedBy: 11}
	if err := db.Create(&asset).Error; err != nil {
		t.Fatal(err)
	}
	component := models.AssetComponent{TenantID: 7, AssetID: asset.ID, CatalogEntryID: uuid.New(), Role: models.AssetComponentRolePrimary}
	if err := db.Create(&component).Error; err != nil {
		t.Fatal(err)
	}
	application := models.Application{TenantID: 7, AssetID: asset.ID, ApplicantID: 91, Status: "approved"}
	if err := db.Create(&application).Error; err != nil {
		t.Fatal(err)
	}
	expiresAt := now.Add(time.Hour)
	authorization := models.Authorization{
		TenantID: 7, AssetID: asset.ID, ApplicationID: &application.ID, UserID: 91,
		Status: models.AuthorizationStatusPending, ExpiresAt: &expiresAt, NextAttemptAt: &now,
	}
	if err := db.Create(&authorization).Error; err != nil {
		t.Fatal(err)
	}
	return authorization, application.ID
}

func openGrantFulfillmentTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS asset").Error; err != nil {
		t.Fatal(err)
	}
	statements := []string{
		`CREATE TABLE asset.type_definitions (
			id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, name TEXT NOT NULL, code TEXT NOT NULL,
			icon_url TEXT, description TEXT, enabled BOOLEAN, sort_order INTEGER, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE asset.assets (
			id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, name TEXT NOT NULL, description TEXT,
			type_id INTEGER NOT NULL, category_id INTEGER, tags TEXT, status TEXT, owner_id INTEGER, version INTEGER,
			published_at DATETIME, created_by INTEGER, updated_by INTEGER, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE asset.asset_components (
			id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, asset_id INTEGER NOT NULL,
			catalog_entry_id TEXT NOT NULL, role TEXT NOT NULL, sort_order INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE asset.applications (
			id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, asset_id INTEGER NOT NULL,
			applicant_id INTEGER NOT NULL, reason TEXT, duration_day INTEGER, status TEXT, reviewer_id INTEGER,
			review_note TEXT, reviewed_at DATETIME, expires_at DATETIME, created_at DATETIME, updated_at DATETIME)`,
		`CREATE TABLE asset.authorizations (
			id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, asset_id INTEGER NOT NULL,
			application_id INTEGER NOT NULL, user_id INTEGER NOT NULL, status TEXT NOT NULL DEFAULT 'pending',
			target_module TEXT NOT NULL DEFAULT '', target_resource_type TEXT NOT NULL DEFAULT '', target_resource_id TEXT NOT NULL DEFAULT '',
			expires_at DATETIME, fulfillment_attempt INTEGER NOT NULL DEFAULT 0, fulfillment_last_error TEXT NOT NULL DEFAULT '',
			next_attempt_at DATETIME, fulfilled_at DATETIME, revoked_at DATETIME, revoked_by INTEGER,
			created_at DATETIME, updated_at DATETIME)`,
	}
	for _, statement := range statements {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestGrantClaimSkipsBusyAuthorizationAndHonorsExpiry(t *testing.T) {
	db := openGrantFulfillmentTestDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	busy, _ := seedPendingApplicationAuthorization(t, db, now)
	seedPendingApplicationAuthorization(t, db, now.Add(time.Hour))
	expired, _ := seedPendingApplicationAuthorization(t, db, now.Add(-time.Hour))
	if err := db.Model(&expired).Update("status", models.AuthorizationStatusEffective).Error; err != nil {
		t.Fatal(err)
	}
	databasetest.SimulateOceanBaseLocks(t, db, busy.ID)
	svc := &GrantFulfillmentService{db: db, now: func() time.Time { return now }}
	got, err := svc.claimOne(t.Context())
	if err != nil || got == nil || got.ID != expired.ID || got.Status != models.AuthorizationStatusRevocationPending || got.FulfillmentAttempt != 1 || got.NextAttemptAt == nil || !got.NextAttemptAt.After(now) {
		t.Fatalf("expired grant: %+v, %v", got, err)
	}
	if got, err := svc.claimOne(t.Context()); err != nil || got != nil {
		t.Fatalf("claimed before retry: %+v, %v", got, err)
	}
}

type fakeTileGrantOwner struct {
	fulfilled int
	revoked   int
}

func (owner *fakeTileGrantOwner) FulfillAssetGrant(_ context.Context, _ uint, _ int64, request commonClient.ServiceTileAssetResourceGrantRequest) (*commonClient.ServiceTileAssetResourceGrantResponse, error) {
	owner.fulfilled++
	if request.ResourceType != commonClient.ServiceTileResourceType || request.ResourceID != "53" || request.SubjectID != "42" {
		return nil, errors.New("unexpected tile grant request")
	}
	return &commonClient.ServiceTileAssetResourceGrantResponse{ID: uuid.NewString(), SourceIdentity: "73", Status: commonClient.ServiceTileGrantStatusActive, ContractFingerprint: request.ContractFingerprint}, nil
}

func (owner *fakeTileGrantOwner) RevokeAssetGrant(_ context.Context, _ uint, _ int64, request commonClient.ServiceTileAssetResourceGrantRequest) (*commonClient.ServiceTileAssetResourceGrantResponse, error) {
	owner.revoked++
	return &commonClient.ServiceTileAssetResourceGrantResponse{ID: uuid.NewString(), SourceIdentity: "73", Status: commonClient.ServiceTileGrantStatusRevoked, ContractFingerprint: request.ContractFingerprint}, nil
}

func TestGrantFulfillmentReconcilesServiceTileOffering(t *testing.T) {
	db := openGrantFulfillmentTestDB(t)
	if err := db.Exec(`CREATE TABLE asset.authorization_provider_bindings (
		authorization_id INTEGER PRIMARY KEY, tenant_id INTEGER NOT NULL, subject_membership_id INTEGER NOT NULL,
		contract_fingerprint TEXT NOT NULL, created_at DATETIME, updated_at DATETIME)`).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	expires := now.Add(time.Hour)
	applicationID := int64(73)
	authorization := models.Authorization{TenantID: 7, AssetID: 11, ApplicationID: &applicationID, UserID: 91, Status: models.AuthorizationStatusPending, TargetModule: "service", TargetResourceType: "tile_service", TargetResourceID: "53", ExpiresAt: &expires, NextAttemptAt: &now}
	if err := db.Create(&authorization).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.AuthorizationProviderBinding{AuthorizationID: authorization.ID, TenantID: 7, SubjectMembershipID: 42, ContractFingerprint: "sha256:tile"}).Error; err != nil {
		t.Fatal(err)
	}
	owner := &fakeTileGrantOwner{}
	reconciler := &GrantFulfillmentService{db: db, tileOwner: owner, now: func() time.Time { return now }}
	processed, err := reconciler.ReconcileOnce(context.Background())
	if err != nil || !processed || owner.fulfilled != 1 {
		t.Fatalf("processed=%v owner=%#v err=%v", processed, owner, err)
	}
	if err := db.First(&authorization, authorization.ID).Error; err != nil {
		t.Fatal(err)
	}
	if authorization.Status != models.AuthorizationStatusEffective || authorization.FulfilledAt == nil {
		t.Fatalf("authorization = %#v", authorization)
	}
}
