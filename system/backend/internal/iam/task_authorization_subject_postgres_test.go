package iam

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/testsupport"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestTaskAuthorizationSubjectAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("ADDP_SYSTEM_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("requires standard System IAM PostgreSQL gate")
	}
	testsupport.RequireDisposablePostgresDSN(t, dsn)
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := db.Exec("DROP SCHEMA IF EXISTS system CASCADE; DROP SCHEMA IF EXISTS common CASCADE").Error; err != nil {
		t.Fatal(err)
	}
	if err := migration.NewRunner(dsn).Run(ctx); err != nil {
		t.Fatal(err)
	}
	repo := NewRepository(db)
	svc, _ := NewTaskAuthorizationSubjectService(repo)
	audit := AuditMetadata{RequestID: stringPointer("transfer-task-authorization")}
	identities := NewIdentityService(repo, nil)
	members := NewTenantMembershipService(repo, testFixtureDatabaseClock(t, db))
	tenant := createContextSelectionTenant(t, ctx, members, "schedule-subject", audit)
	user := createContextSelectionUser(t, ctx, identities, "schedule-user", audit)
	membership := establishContextSelectionMembership(t, ctx, members, tenant.ID, user.PrincipalID, audit)
	role, err := NewTenantRoleService(repo, time.Now).CreateRole(ctx, CreateTenantRoleInput{TenantID: tenant.ID, RoleKey: "tenant.schedule_transfer_test", Name: "Transfer schedule", PermissionKeys: []string{"transfer.task.execute", "system.execution_authorization.create"}, ActorPrincipalID: user.PrincipalID, Audit: audit})
	if err != nil {
		t.Fatal(err)
	}
	assignment := insertRoleAssignment(t, db, user.PrincipalID, role.RoleKey, "tenant", &tenant.ID, nil, nil, time.Now().Add(-time.Minute), nil, "manual")
	var principal Principal
	if err := db.First(&principal, user.PrincipalID).Error; err != nil {
		t.Fatal(err)
	}
	input := AuthorizeTaskSubjectInput{OwnerModule: "transfer", TaskType: "sync", TaskRef: uuid.New(), DefinitionHash: strings.Repeat("a", 64), TenantID: tenant.ID, PrincipalID: user.PrincipalID, TenantMembershipID: membership.Membership.ID, AuthorizationVersion: principal.AuthorizationVersion, Audit: audit}
	subject, err := svc.Authorize(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	var runtimeID int64
	if err := db.Raw("SELECT id FROM system.service_principals WHERE name='addp-transfer'").Scan(&runtimeID).Error; err != nil {
		t.Fatal(err)
	}
	resolve := ResolveTaskSubjectInput{SubjectID: subject.ID, AuthorizedAt: &subject.AuthorizedAt, OwnerModule: "transfer", TaskType: "sync", TaskRef: input.TaskRef, DefinitionHash: input.DefinitionHash, TenantID: tenant.ID, ServicePrincipalID: runtimeID, ServiceClientID: "addp-transfer", Audit: audit}
	current, err := svc.Resolve(ctx, resolve)
	if err != nil || current.PrincipalID != user.PrincipalID || current.TenantMembershipID != membership.Membership.ID || current.AuthorizationVersion != principal.AuthorizationVersion || current.ExecutionAuthorizationVersion != principal.AuthorizationVersion {
		t.Fatalf("resolve: %#v %v", current, err)
	}
	for _, scenario := range []string{"client", "tenant", "hash", "owner_type", "missing_time", "older_version", "membership", "principal", "expired_permission"} {
		t.Run(scenario, func(t *testing.T) {
			r := resolve
			switch scenario {
			case "client":
				r.ServiceClientID = "addp-orchestrator"
			case "tenant":
				r.TenantID++
			case "hash":
				r.DefinitionHash = strings.Repeat("b", 64)
			case "owner_type":
				r.TaskType = "orchestration"
			case "missing_time":
				r.AuthorizedAt = nil
			case "older_version":
				if err := db.Model(&Principal{}).Where("id=?", user.PrincipalID).Update("authorization_version", principal.AuthorizationVersion-1).Error; err != nil {
					t.Fatal(err)
				}
				defer db.Model(&Principal{}).Where("id=?", user.PrincipalID).Update("authorization_version", principal.AuthorizationVersion)
			case "membership":
				if err := db.Model(&TenantMembership{}).Where("id=?", membership.Membership.ID).Update("status", "suspended").Error; err != nil {
					t.Fatal(err)
				}
				defer db.Model(&TenantMembership{}).Where("id=?", membership.Membership.ID).Update("status", "active")
			case "principal":
				if err := db.Model(&Principal{}).Where("id=?", user.PrincipalID).Update("status", "suspended").Error; err != nil {
					t.Fatal(err)
				}
				defer db.Model(&Principal{}).Where("id=?", user.PrincipalID).Update("status", "active")
			case "expired_permission":
				expiringUser := createContextSelectionUser(t, ctx, identities, "expiring-schedule-user", audit)
				expiringMembership := establishContextSelectionMembership(t, ctx, members, tenant.ID, expiringUser.PrincipalID, audit)
				now, err := repo.CurrentDatabaseTime(ctx)
				if err != nil {
					t.Fatal(err)
				}
				expires := now.Add(2 * time.Second)
				insertRoleAssignment(t, db, expiringUser.PrincipalID, role.RoleKey, "tenant", &tenant.ID, nil, nil, now.Add(-time.Minute), &expires, "manual")
				var actor Principal
				if err := db.First(&actor, expiringUser.PrincipalID).Error; err != nil {
					t.Fatal(err)
				}
				expiringInput := input
				expiringInput.TaskRef = uuid.New()
				expiringInput.PrincipalID = actor.ID
				expiringInput.TenantMembershipID = expiringMembership.Membership.ID
				expiringInput.AuthorizationVersion = actor.AuthorizationVersion
				expiring, err := svc.Authorize(ctx, expiringInput)
				if err != nil {
					t.Fatal(err)
				}
				r.SubjectID = expiring.ID
				r.AuthorizedAt = &expiring.AuthorizedAt
				r.TaskRef = expiring.TaskRef
				for {
					now, err = repo.CurrentDatabaseTime(ctx)
					if err != nil {
						t.Fatal(err)
					}
					if !now.Before(expires) {
						break
					}
					time.Sleep(25 * time.Millisecond)
				}

			}
			if _, err := svc.Resolve(ctx, r); err == nil {
				t.Fatal("invalid current task authorization resolved")
			} else if errors.Is(err, ErrTaskAuthorizationRevoked) != (scenario == "membership" || scenario == "principal" || scenario == "expired_permission") {
				t.Fatalf("incorrect revocation classification: %v", err)
			}
		})
	}
	if err := db.First(&principal, user.PrincipalID).Error; err != nil {
		t.Fatal(err)
	}
	input.AuthorizationVersion = principal.AuthorizationVersion
	// A user with only Transfer execute cannot authorize an orchestration.
	other := input
	other.OwnerModule = "orchestrator"
	other.TaskType = "orchestration"
	other.TaskRef = uuid.New()
	if _, err := svc.Authorize(ctx, other); err == nil {
		t.Fatal("Transfer execution permission authorized Orchestrator")
	}
	// Owner/type constraints are enforced by PostgreSQL as well as the service.
	invalid := TaskAuthorizationSubject{OwnerModule: "transfer", TaskType: "orchestration", TaskRef: uuid.New(), DefinitionHash: input.DefinitionHash, TenantID: tenant.ID, PrincipalID: user.PrincipalID, TenantMembershipID: membership.Membership.ID, AuthorizationVersion: principal.AuthorizationVersion, AuthorizedAt: time.Now(), CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := db.Create(&invalid).Error; err == nil {
		t.Fatal("database admitted unsupported owner/type pair")
	}
	// Reauthorization binds the updated definition; the old hash cannot resolve.
	input.DefinitionHash = strings.Repeat("c", 64)
	newer, err := svc.Authorize(ctx, input)
	if err != nil || newer.ID != subject.ID {
		t.Fatalf("replace subject: %#v %v", newer, err)
	}
	if _, err := svc.Resolve(ctx, resolve); err == nil {
		t.Fatal("old definition hash still resolved")
	}
	resolve.DefinitionHash = input.DefinitionHash
	if _, err := svc.Resolve(ctx, resolve); !errors.Is(err, ErrExecutionAuthorizationPermissionDenied) {
		t.Fatalf("earlier binding with current hash: %v", err)
	}
	resolve.AuthorizedAt = &newer.AuthorizedAt
	if _, err := svc.Resolve(ctx, resolve); err != nil {
		t.Fatal(err)
	}
	t.Run("foreign_role_change_then_local_revocation", func(t *testing.T) {
		peer := createContextSelectionTenant(t, ctx, members, "schedule-peer", audit)
		establishContextSelectionMembership(t, ctx, members, peer.ID, user.PrincipalID, audit)
		roles := NewTenantRoleService(repo, nil)
		peerRole, err := roles.CreateRole(ctx, CreateTenantRoleInput{TenantID: peer.ID, RoleKey: "tenant.schedule_peer", Name: "Peer", PermissionKeys: []string{"transfer.task.execute", "system.execution_authorization.create"}, ActorPrincipalID: user.PrincipalID, Audit: audit})
		if err != nil {
			t.Fatal(err)
		}
		insertRoleAssignment(t, db, user.PrincipalID, peerRole.RoleKey, "tenant", &peer.ID, nil, nil, time.Now().Add(-time.Minute), nil, "manual")
		if err := db.First(&principal, user.PrincipalID).Error; err != nil {
			t.Fatal(err)
		}
		got, err := svc.Resolve(ctx, resolve)
		if err != nil || got.AuthorizationVersion != newer.AuthorizationVersion || got.ExecutionAuthorizationVersion != principal.AuthorizationVersion || got.ExecutionAuthorizationVersion <= got.AuthorizationVersion || got.TenantMembershipID != newer.TenantMembershipID || !got.AuthorizedAt.Equal(newer.AuthorizedAt) {
			t.Fatalf("unexpected cross-tenant resolution: %+v %v", got, err)
		}
		if _, err := svc.Authorize(ctx, input); !errors.Is(err, ErrExecutionAuthorizationUnavailable) {
			t.Fatalf("stale User authorized: %v", err)
		}
		if _, err := roles.RevokeAssignment(ctx, RevokeTenantRoleAssignmentInput{TenantID: tenant.ID, ActorPrincipalID: user.PrincipalID, AssignmentID: assignment, Reason: "scheduled role revoked", Audit: audit}); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Resolve(ctx, resolve); !errors.Is(err, ErrTaskAuthorizationRevoked) {
			t.Fatalf("peer permission replaced local qualification: %v", err)
		}
	})
	var denies int64
	if err := db.Model(&AuditLog{}).Where("event_name=?", "iam.task_authorization.resolve_denied").Count(&denies).Error; err != nil || denies < 6 {
		t.Fatalf("missing durable denial audits: %d %v", denies, err)
	}
	var grants int64
	if err := db.Table("system.role_permissions rp").Joins("JOIN system.permissions p ON p.id=rp.permission_id").Joins("JOIN system.roles r ON r.id=rp.role_id").Where("p.permission_key=? AND r.role_key=?", "system.task_authorization.execute", "tenant.transfer_runtime").Count(&grants).Error; err != nil || grants != 1 {
		t.Fatalf("runtime resolve permission=%d %v", grants, err)
	}
}
