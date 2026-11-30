package engineaccess

import (
	"context"
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	"gorm.io/gorm"
)

func exerciseCDCTargetScope(t *testing.T, db *gorm.DB, tenant, admin int64, engine models.Engine, newUser func(*testing.T, time.Duration) (userProvenance, time.Time), delegate func(*testing.T, int64, time.Time) *Delegation) {
	t.Run("CDC target approval requires current user permission and target management scope", func(t *testing.T) {
		ctx := context.Background()
		s := NewService(NewRepository(db), nil)
		identity := iam.NewRepository(db)
		roles := iam.NewTenantRoleService(identity, testDatabaseClock(t, db))
		user, expires := newUser(t, time.Hour)
		actor := Actor{TenantID: tenant, PrincipalID: user.PrincipalID, MembershipID: user.MembershipID, AuthorizationVersion: user.AuthorizationVersion, TokenExpiresAt: expires}
		assertDenied := func() {
			t.Helper()
			if observation, err := s.GetCDCTargetApprovalScope(ctx, actor, int64(engine.ID)); observation != nil || !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatalf("scope=%+v error=%v", observation, err)
			}
		}
		role, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: tenant, RoleKey: "custom.cdc_target", Name: "CDC target approver", PermissionKeys: []string{"transfer.cdc_target.approve"}, ActorPrincipalID: admin})
		if err != nil {
			t.Fatal(err)
		}
		assertDenied()
		if _, err = roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{TenantID: tenant, MembershipID: user.MembershipID, RoleIDs: []int64{role.ID}, ActorPrincipalID: admin, Reason: "CDC approval fixture"}); err != nil {
			t.Fatal(err)
		}
		principal, err := identity.GetPrincipal(ctx, user.PrincipalID)
		if err != nil {
			t.Fatal(err)
		}
		actor.AuthorizationVersion = principal.AuthorizationVersion
		assertDenied()
		grant := delegate(t, user.MembershipID, expires.Add(-time.Second))
		result, err := s.GetCDCTargetApprovalScope(ctx, actor, int64(engine.ID))
		if err != nil || result == nil || result.EngineVersion <= 0 || result.Operator.PrincipalID != actor.PrincipalID || result.TenantID != tenant || result.EngineID != int64(engine.ID) {
			t.Fatalf("scope=%+v error=%v", result, err)
		}
		if err := db.Model(grant).Updates(map[string]any{"status": "revoked", "version": grant.Version + 1, "revoked_at": gorm.Expr("clock_timestamp()"), "revoked_by_principal_id": admin, "revoked_reason": "CDC scope fixture"}).Error; err != nil {
			t.Fatal(err)
		}
		assertDenied()
	})
}
