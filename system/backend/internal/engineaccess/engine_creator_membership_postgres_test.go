package engineaccess

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/schema"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/testsupport"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestEngineCreatorMembershipLifecycleAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("ADDP_SYSTEM_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable System PostgreSQL gate")
	}
	testsupport.RequireDisposablePostgresDSN(t, dsn)
	ctx := context.Background()
	if deadline, ok := t.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	cleanup := func() {
		if err := db.Exec("DROP SCHEMA IF EXISTS system CASCADE; DROP SCHEMA IF EXISTS common CASCADE").Error; err != nil {
			t.Error(err)
		}
	}
	cleanup()
	defer cleanup()
	if err := migration.NewRunner(dsn).Run(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migration.NewRunner(dsn).Run(ctx); err != nil {
		t.Fatal(err)
	}
	if err := schema.InitializeCommon(db); err != nil {
		t.Fatal(err)
	}

	identity := iam.NewRepository(db)
	admin := &iam.Principal{PrincipalType: iam.PrincipalTypeUser, Status: iam.PrincipalStatusActive, AuthorizationVersion: 1}
	if err := identity.Transaction(ctx, func(tx *iam.Repository) error {
		if err := tx.CreatePrincipal(ctx, admin); err != nil {
			return err
		}
		return tx.CreateUser(ctx, &iam.User{ID: admin.ID, DisplayName: "Engine membership administrator"})
	}); err != nil {
		t.Fatal(err)
	}
	tenant, err := iam.NewPlatformTenantService(identity, time.Now).Create(ctx, iam.CreateTenantInput{
		Code: "engine_creator_membership", Name: "Engine creator membership", InitialAdministratorPrincipalID: admin.ID, ActorPrincipalID: admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	adminMembership, err := identity.LockTenantMembership(ctx, tenant.ID, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	delegationRole, err := identity.GetActiveBuiltinRoleByKey(ctx, "tenant.engine_access_delegation_administrator")
	if err != nil {
		t.Fatal(err)
	}
	// Seed the high-risk role as a fixture fact. The production assignment path
	// correctly requires step-up authentication for a self-grant.
	var grantedAt time.Time
	if err := db.Raw("SELECT clock_timestamp()").Scan(&grantedAt).Error; err != nil {
		t.Fatal(err)
	}
	grantReason := "Explicit engine management takeover fixture"
	if err := db.Create(&iam.RoleAssignment{
		PrincipalID: admin.ID, RoleID: delegationRole.ID, ScopeType: "tenant", TenantID: &tenant.ID,
		Status: "active", ValidFrom: grantedAt, SourceType: "manual", CreatedByPrincipalID: &admin.ID,
		GrantReason: &grantReason,
	}).Error; err != nil {
		t.Fatal(err)
	}
	creator := &iam.Principal{PrincipalType: iam.PrincipalTypeUser, Status: iam.PrincipalStatusActive, AuthorizationVersion: 1}
	if err := identity.Transaction(ctx, func(tx *iam.Repository) error {
		if err := tx.CreatePrincipal(ctx, creator); err != nil {
			return err
		}
		return tx.CreateUser(ctx, &iam.User{ID: creator.ID, DisplayName: "Engine creator"})
	}); err != nil {
		t.Fatal(err)
	}
	creatorMembership, err := iam.NewTenantMembershipService(identity, time.Now).EstablishMembership(ctx, iam.EstablishTenantMembershipInput{
		TenantID: tenant.ID, PrincipalID: creator.ID, SourceType: iam.TenantMembershipSourceManual, CreatedByPrincipalID: &admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	tenantID := uint(tenant.ID)
	creatorID := uint(creator.ID)
	creatorMembershipID := uint(creatorMembership.Membership.ID)
	engine := &models.Engine{
		Name: "Membership-bound engine", EngineType: "postgresql", TenantID: &tenantID,
		CreatedBy: &creatorID, CreatedByMembershipID: &creatorMembershipID,
		LifecycleState: models.EngineLifecycleActive,
		ConnectionInfo: models.ConnectionInfo{"host": "engine-creator.invalid", "port": 5432, "database": "fixture", "user": "reader"},
		IdentityKey:    models.JSONString(`{"host":"engine-creator.invalid","port":"5432","database":"fixture"}`),
	}
	if err := db.Table("system.engines").Create(engine).Error; err != nil {
		t.Fatal(err)
	}

	check := func(membershipID int64) error {
		tx := db.Begin()
		if tx.Error != nil {
			return tx.Error
		}
		defer tx.Rollback()
		repo := NewRepository(tx)
		scope, err := repo.lockManagementScope(ctx, tenant.ID, int64(engine.ID), membershipID)
		if err != nil {
			return err
		}
		var now time.Time
		if err := tx.Raw("SELECT clock_timestamp()").Scan(&now).Error; err != nil {
			return err
		}
		return scope.check(now)
	}
	if err := check(creatorMembership.Membership.ID); err != nil {
		t.Fatalf("active creator membership should manage the engine: %v", err)
	}
	if _, err := iam.NewTenantMembershipService(identity, time.Now).EndMembership(ctx, iam.ChangeTenantMembershipInput{
		TenantID: tenant.ID, PrincipalID: creator.ID, Reason: "creator lifecycle fixture",
	}); err != nil {
		t.Fatal(err)
	}
	if err := check(creatorMembership.Membership.ID); !errors.Is(err, commonapi.ErrForbidden) {
		t.Fatalf("ended creator membership still manages engine: %v", err)
	}

	other := &iam.Principal{PrincipalType: iam.PrincipalTypeUser, Status: iam.PrincipalStatusActive, AuthorizationVersion: 1}
	if err := identity.Transaction(ctx, func(tx *iam.Repository) error {
		if err := tx.CreatePrincipal(ctx, other); err != nil {
			return err
		}
		return tx.CreateUser(ctx, &iam.User{ID: other.ID, DisplayName: "Replacement membership"})
	}); err != nil {
		t.Fatal(err)
	}
	otherMembership, err := iam.NewTenantMembershipService(identity, time.Now).EstablishMembership(ctx, iam.EstablishTenantMembershipInput{
		TenantID: tenant.ID, PrincipalID: other.ID, SourceType: iam.TenantMembershipSourceManual, CreatedByPrincipalID: &admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := check(otherMembership.Membership.ID); !errors.Is(err, commonapi.ErrForbidden) {
		t.Fatalf("different membership inherited engine management: %v", err)
	}
	if err := check(adminMembership.ID); err != nil {
		t.Fatalf("engine delegation administrator could not take over engine management: %v", err)
	}
}
