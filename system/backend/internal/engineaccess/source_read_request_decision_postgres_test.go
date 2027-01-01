package engineaccess

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataitem/authorizationfacts"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// exerciseSourceReadRequestDecisions covers the System-side decision boundary
// for Knowledge's source-read application flow. The source request is seeded
// directly because this test targets the operator decision path, not Meta's
// catalog authorization proof.
func exerciseSourceReadRequestDecisions(t *testing.T, db *gorm.DB, base engineplugin.EngineCatalogPath, roles *iam.TenantRoleService, tenantID, adminID int64,
	newUser func(*testing.T, time.Duration) (userProvenance, time.Time), seedDelegation func(*testing.T, int64, time.Time) *Delegation) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	// A PDF object has a native identity. A filesystem file would instead
	// require scanned composition facts and cannot use the table fixture.
	if err := db.Exec("UPDATE system.engines SET engine_type='minio' WHERE id=? AND tenant_id=?", base.EngineID, tenantID).Error; err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Exec("UPDATE system.engines SET engine_type='postgresql' WHERE id=? AND tenant_id=?", base.EngineID, tenantID).Error; err != nil {
			t.Error(err)
		}
	}()
	path := engineplugin.ObjectItemPath(base.EngineID, "documents", "source-read-decision.pdf")
	facts := exactNativeObjectFacts(t, path)
	reader := bindingFactsReaderFunc(func(_ context.Context, tenant uint, fp string) (*authorizationfacts.AuthorizationFacts, error) {
		if int64(tenant) != tenantID || fp != facts.ItemFingerprint {
			return nil, commonapi.ErrNotFound
		}
		return &facts, nil
	})
	rawPath, err := json.Marshal(path)
	if err != nil {
		t.Fatal(err)
	}

	operator, operatorExpiry := newUser(t, time.Hour)
	seedDelegation(t, operator.MembershipID, operatorExpiry.Add(-time.Second))
	role, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{
		TenantID: tenantID, RoleKey: "custom.source_read_request_decider", Name: "Source read request decider",
		PermissionKeys:   []string{authorization.PermissionSystemEngineAccessGrantCreate, authorization.PermissionSystemEngineAccessGrantApprove},
		ActorPrincipalID: adminID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{
		TenantID: tenantID, MembershipID: operator.MembershipID, RoleIDs: []int64{role.ID},
		ActorPrincipalID: adminID, Reason: "Source read decision fixture",
	}); err != nil {
		t.Fatal(err)
	}
	principal, err := iam.NewRepository(db).GetPrincipal(ctx, operator.PrincipalID)
	if err != nil {
		t.Fatal(err)
	}
	clock := testDatabaseClock(t, db)
	operator.AuthorizationVersion = principal.AuthorizationVersion
	operatorActor := Actor{TenantID: tenantID, PrincipalID: operator.PrincipalID, MembershipID: operator.MembershipID,
		AuthorizationVersion: operator.AuthorizationVersion, TokenExpiresAt: clock().Add(10 * time.Minute)}

	requester, _ := newUser(t, time.Hour)
	requesterActor := Actor{TenantID: tenantID, PrincipalID: requester.PrincipalID, MembershipID: requester.MembershipID,
		AuthorizationVersion: requester.AuthorizationVersion, TokenExpiresAt: clock().Add(10 * time.Minute)}
	newRequest := func(t *testing.T) *SourceReadRequest {
		t.Helper()
		// Each decision has a distinct requester and pending relation.
		applicant, _ := newUser(t, time.Hour)
		now := clock()
		return &SourceReadRequest{
			RequestID: uuid.New(), TenantID: tenantID, EngineID: int64(base.EngineID), ItemID: 49855,
			CatalogPath: rawPath, SourceLocator: "addp://engine/source-read-decision/documents/source-read-decision.pdf",
			ItemFingerprint: facts.ItemFingerprint, BoundaryHash: *facts.BoundaryHash,
			Purpose: "knowledge indexing", Reason: "request source read", RequestedAction: SourceReadRequestActionRead,
			ExpiryMode: SourceReadRequestExpiryUntilRevoked, Status: "pending",
			RequesterPrincipalID: applicant.PrincipalID, RequesterMembershipID: applicant.MembershipID,
			RequesterAuthorizationVersion: applicant.AuthorizationVersion, RequestedAt: now, UpdatedAt: now,
		}
	}
	insert := func(row *SourceReadRequest) {
		t.Helper()
		if err := db.WithContext(ctx).Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	grantCount := func(id uuid.UUID) int64 {
		t.Helper()
		var count int64
		if err := db.WithContext(ctx).Table("system.engine_access_grants").Where("request_id = ?", id).Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		return count
	}
	service := NewService(NewRepository(db), func(*models.Engine) bool { return true }).
		WithAuthorizationFactsReader(reader).
		WithIndependentTargetVerifier(independentVerifierFunc(func(c context.Context, tenant int64, target engineplugin.EngineCatalogPath) (int64, error) {
			engine, err := NewRepository(db).engine(c, tenant, int64(target.EngineID), false)
			if err != nil {
				return 0, err
			}
			return engine.Version, nil
		}))
	decision := func(id uuid.UUID, actor Actor) SourceReadRequestDecisionInput {
		return SourceReadRequestDecisionInput{Actor: actor, RequestID: id, Reason: "reviewed by System operator"}
	}

	t.Run("duplicate pending requests reuse the first intent", func(t *testing.T) {
		input := SourceReadRequestInput{
			Actor: requesterActor, RequestID: uuid.New(), EngineID: int64(base.EngineID), ItemID: 49855,
			CatalogPath: path, SourceLocator: "addp://engine/source-read-decision/documents/duplicate.pdf",
			Purpose: "knowledge indexing", Reason: "request source read",
		}
		first, err := service.CreateSourceReadRequest(ctx, input)
		if err != nil || first == nil || !first.Created || first.Request == nil || first.Request.RequestID != input.RequestID {
			t.Fatalf("first request=%+v err=%v", first, err)
		}
		input.RequestID = uuid.New()
		second, err := service.CreateSourceReadRequest(ctx, input)
		if err != nil || second == nil || second.Created || second.Request == nil || second.Request.RequestID == input.RequestID || second.Request.RequestID != first.Request.RequestID {
			t.Fatalf("duplicate request=%+v err=%v", second, err)
		}
		if _, err := service.CancelSourceReadRequest(ctx, requesterActor, first.Request.RequestID, iam.AuditMetadata{}); err != nil {
			t.Fatalf("cleanup duplicate request: %v", err)
		}
	})

	t.Run("operator permission and tenant boundary", func(t *testing.T) {
		row := newRequest(t)
		insert(row)
		foreign := operatorActor
		foreign.TenantID++
		for _, decide := range []func(context.Context, SourceReadRequestDecisionInput) (*SourceReadRequestDecisionResult, error){service.ApproveSourceReadRequest, service.RejectSourceReadRequest} {
			_, err := decide(ctx, decision(row.RequestID, foreign))
			if !errors.Is(err, commonapi.ErrNotFound) {
				t.Fatalf("foreign tenant decision leaked request: %v", err)
			}
		}
		noPermission, expiry := newUser(t, time.Hour)
		seedDelegation(t, noPermission.MembershipID, expiry.Add(-time.Second))
		noPermissionActor := Actor{TenantID: tenantID, PrincipalID: noPermission.PrincipalID, MembershipID: noPermission.MembershipID,
			AuthorizationVersion: noPermission.AuthorizationVersion, TokenExpiresAt: clock().Add(10 * time.Minute)}
		for _, decide := range []func(context.Context, SourceReadRequestDecisionInput) (*SourceReadRequestDecisionResult, error){service.ApproveSourceReadRequest, service.RejectSourceReadRequest} {
			_, err := decide(ctx, decision(row.RequestID, noPermissionActor))
			if !errors.Is(err, commonapi.ErrForbidden) {
				t.Fatalf("decision without approval permission was accepted: %v", err)
			}
		}
	})

	t.Run("rejected and cancelled requests cannot be decided again", func(t *testing.T) {
		rejected := newRequest(t)
		insert(rejected)
		result, err := service.RejectSourceReadRequest(ctx, decision(rejected.RequestID, operatorActor))
		if err != nil || result == nil || result.Request == nil || result.Request.Status != "rejected" {
			t.Fatalf("reject=%+v err=%v", result, err)
		}
		if got := grantCount(rejected.RequestID); got != 0 {
			t.Fatalf("reject created grant count=%d", got)
		}
		for _, decide := range []func(context.Context, SourceReadRequestDecisionInput) (*SourceReadRequestDecisionResult, error){service.RejectSourceReadRequest, service.ApproveSourceReadRequest} {
			_, err := decide(ctx, decision(rejected.RequestID, operatorActor))
			if !errors.Is(err, ErrSourceReadRequestDecisionConflict) {
				t.Fatalf("repeat decision error=%v", err)
			}
		}

		cancelled := newRequest(t)
		insert(cancelled)
		applicant := Actor{TenantID: tenantID, PrincipalID: cancelled.RequesterPrincipalID, MembershipID: cancelled.RequesterMembershipID,
			AuthorizationVersion: cancelled.RequesterAuthorizationVersion, TokenExpiresAt: clock().Add(10 * time.Minute)}
		if _, err := service.CancelSourceReadRequest(ctx, applicant, cancelled.RequestID, iam.AuditMetadata{}); err != nil {
			t.Fatal(err)
		}
		for _, decide := range []func(context.Context, SourceReadRequestDecisionInput) (*SourceReadRequestDecisionResult, error){service.RejectSourceReadRequest, service.ApproveSourceReadRequest} {
			_, err := decide(ctx, decision(cancelled.RequestID, operatorActor))
			if !errors.Is(err, ErrSourceReadRequestDecisionConflict) {
				t.Fatalf("cancelled decision error=%v", err)
			}
		}
	})

	t.Run("approval issues one grant and is not replayable", func(t *testing.T) {
		row := newRequest(t)
		insert(row)
		result, err := service.ApproveSourceReadRequest(ctx, decision(row.RequestID, operatorActor))
		if err != nil || result == nil || result.Request == nil || result.Request.Status != "approved" || result.Grant == nil {
			t.Fatalf("approve=%+v err=%v", result, err)
		}
		if got := grantCount(row.RequestID); got != 1 {
			t.Fatalf("approval grant count=%d", got)
		}
		if _, err := service.ApproveSourceReadRequest(ctx, decision(row.RequestID, operatorActor)); !errors.Is(err, ErrSourceReadRequestDecisionConflict) {
			t.Fatalf("repeated approval error=%v", err)
		}
		if got := grantCount(row.RequestID); got != 1 {
			t.Fatalf("repeated approval changed grant count=%d", got)
		}
	})

	t.Run("grant insert rolls back when request state changes", func(t *testing.T) {
		row := newRequest(t)
		insert(row)
		rollbackService := NewService(NewRepository(db), func(*models.Engine) bool { return true }).
			WithAuthorizationFactsReader(reader).
			WithIndependentTargetVerifier(independentVerifierFunc(func(c context.Context, tenant int64, target engineplugin.EngineCatalogPath) (int64, error) {
				if err := db.WithContext(c).Model(&SourceReadRequest{}).Where("request_id = ?", row.RequestID).Update("status", "cancelled").Error; err != nil {
					return 0, err
				}
				engine, err := NewRepository(db).engine(c, tenant, int64(target.EngineID), false)
				if err != nil {
					return 0, err
				}
				return engine.Version, nil
			}))
		_, err := rollbackService.ApproveSourceReadRequest(ctx, decision(row.RequestID, operatorActor))
		if !errors.Is(err, ErrSourceReadRequestDecisionConflict) {
			t.Fatalf("state race error=%v", err)
		}
		if got := grantCount(row.RequestID); got != 0 {
			t.Fatalf("rolled-back decision left grant count=%d", got)
		}
		var current SourceReadRequest
		if err := db.WithContext(ctx).Where("request_id = ?", row.RequestID).Take(&current).Error; err != nil {
			t.Fatal(err)
		}
		if current.Status != "cancelled" {
			t.Fatalf("request state changed unexpectedly: %s", current.Status)
		}
	})
}
