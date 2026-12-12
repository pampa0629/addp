package iam

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/schema"
	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/testsupport"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type developFileOwnerFixture map[string]*client.DevelopFileExecutionFacts

func (f developFileOwnerFixture) ReadFileExecution(_ context.Context, tenant uint, id string) (*client.DevelopFileExecutionFacts, error) {
	v := f[id]
	if v == nil || v.TenantID != strconv.FormatUint(uint64(tenant), 10) {
		return nil, commonapi.ErrNotFound
	}
	return v.Clone(), nil
}

// Real EA storage, credentials, roles, common claim, audits and migration.
// Owner and Meta/source-rule preparation are explicit test doubles. This is
// not GeoPackage admission, actual source-Grant acceptance, OAuth flow or T4.
func TestDevelopFileAuthorizationAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("ADDP_SYSTEM_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("standard System IAM PostgreSQL gate only")
	}
	testsupport.RequireDisposablePostgresDSN(t, dsn)
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := db.DB()
	t.Cleanup(func() { _ = pool.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	if err := db.Exec("DROP SCHEMA IF EXISTS system CASCADE; DROP SCHEMA IF EXISTS common CASCADE").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Exec("DROP SCHEMA IF EXISTS common CASCADE; DROP SCHEMA IF EXISTS system CASCADE").Error; err != nil {
			t.Error(err)
		}
	})
	if err := migration.NewRunner(dsn).Run(ctx); err != nil {
		t.Fatal(err)
	}
	if err := schema.InitializeCommon(db); err != nil {
		t.Fatal(err)
	}
	exerciseDevelopFileAuthorization(t, ctx, db)
}
func TestDevelopFileChildAuthorizationAgainstMySQL(t *testing.T) {
	if os.Getenv("ADDP_TEST_MYSQL_DEVELOP_FILE_AUTHORIZATION") != "1" {
		t.Skip("requires isolated System MySQL installation")
	}
	db, err := bootstrap.OpenPlatformRuntime(database.Config{Schema: "system"}, "system", &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exerciseDevelopFileAuthorization(t, t.Context(), db)
}
func exerciseDevelopFileAuthorization(t *testing.T, ctx context.Context, db *gorm.DB) {
	t.Helper()
	repo := NewRepository(db)
	audit := AuditMetadata{RequestID: stringPointer("develop-file-test")}
	user := createContextSelectionUser(t, ctx, NewIdentityService(repo, nil), "develop-file-user", audit)
	members := NewTenantMembershipService(repo, nil)
	tenant := createContextSelectionTenant(t, ctx, members, "develop-file", audit)
	member := establishContextSelectionMembership(t, ctx, members, tenant.ID, user.PrincipalID, audit)
	now, err := repo.internalTaskDatabaseTime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	insertRoleAssignment(t, db, user.PrincipalID, "tenant.data_engineer", "tenant", &tenant.ID, nil, nil, now.Add(-time.Minute), nil, "manual")
	approvalRole, err := NewTenantRoleService(repo, time.Now).CreateRole(ctx, CreateTenantRoleInput{
		TenantID: tenant.ID, RoleKey: "tenant.file_create_approver_fixture", Name: "File create approver fixture",
		PermissionKeys: []string{"system.develop_file_create_approval.create"}, ActorPrincipalID: user.PrincipalID, Audit: audit,
	})
	if err != nil {
		t.Fatal(err)
	}
	insertRoleAssignment(t, db, user.PrincipalID, approvalRole.RoleKey, "tenant", &tenant.ID, nil, nil, now.Add(-time.Minute), nil, "manual")
	var principal Principal
	if err := db.First(&principal, user.PrincipalID).Error; err != nil {
		t.Fatal(err)
	}
	tokens, err := NewTokenFamilyService(repo, BrowserSessionConfig{ResourceTicketOwners: []string{"manager"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := NewContextSelectionService(repo, tokens)
	if err != nil {
		t.Fatal(err)
	}
	session, err := selection.BeginContextSelection(ctx, BeginContextSelectionInput{PrincipalID: user.PrincipalID, Authentication: SessionAuthentication{Methods: []string{"password"}, AssuranceLevel: AssuranceLevelAAL1, AuthenticatedAt: now}, Audit: audit})
	if err != nil || session.Session == nil {
		t.Fatal(session, err)
	}
	userToken := session.Session.AccessToken
	var runtimeID int64
	if err := db.Raw("SELECT id FROM system.service_principals WHERE name='addp-develop'").Scan(&runtimeID).Error; err != nil || runtimeID == 0 {
		t.Fatal(err)
	}
	runtimeMember := establishContextSelectionMembership(t, ctx, members, tenant.ID, runtimeID, audit)
	insertRoleAssignment(t, db, runtimeID, "tenant.develop_runtime", "tenant", &tenant.ID, nil, nil, now.Add(-time.Minute), nil, "bootstrap")
	hash, _ := bcrypt.GenerateFromPassword([]byte("develop-file-fixture-secret-32-bytes"), bcrypt.MinCost)
	if err := db.Exec("UPDATE system.oauth_clients SET client_secret_hash=?,status='active' WHERE client_id='addp-develop'", string(hash)).Error; err != nil {
		t.Fatal(err)
	}
	var runtimePrincipal Principal
	if err := db.First(&runtimePrincipal, runtimeID).Error; err != nil {
		t.Fatal(err)
	}
	protocol := uuid.New()
	family := &RefreshTokenFamily{ProtocolRequestID: &protocol, PrincipalID: runtimeID, ContextType: ContextTypeTenant, TenantMembershipID: &runtimeMember.Membership.ID, IssuedAuthorizationVersion: runtimePrincipal.AuthorizationVersion, ClientID: "addp-develop", AuthType: "oauth", Audiences: DBStringList{"addp.api"}, Scopes: DBStringList{"addp.api"}, AuthenticationMethods: DBStringList{"service_secret"}, AssuranceLevel: AssuranceLevelNotApplicable, AuthenticatedAt: now, ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}
	if err := repo.CreateRefreshTokenFamily(ctx, family); err != nil {
		t.Fatal(err)
	}
	serviceToken := "addp_at_develop_file_fixture"
	serviceCredential := &AccessToken{TokenHash: hashOpaqueToken(serviceToken), FamilyID: family.ID, ExpiresAt: now.Add(30 * time.Minute), CreatedAt: now}
	if err := repo.CreateAccessToken(ctx, serviceCredential); err != nil {
		t.Fatal(err)
	}
	serviceType, tenantType := PrincipalTypeServicePrincipal, ContextTypeTenant
	serviceAudit := AuditMetadata{PrincipalID: &runtimeID, PrincipalType: &serviceType, ContextType: &tenantType, TenantID: &tenant.ID, RequestID: stringPointer("develop-file-service-test")}
	var engineID int64
	if db.Dialector.Name() == "mysql" {
		if err := db.Exec("INSERT INTO system.engines(tenant_id,name,engine_type,connection_info,identity_key) VALUES (?, 'Develop file NFS','nfs',?,?)", tenant.ID, `{"server":"fixture-nfs","export_path":"/fixture"}`, `{"server":"fixture-nfs","export_path":"/fixture"}`).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Raw("SELECT id FROM system.engines WHERE name='Develop file NFS' AND tenant_id=?", tenant.ID).Row().Scan(&engineID); err != nil {
			t.Fatal(err)
		}
	} else {
		engineID = insertEngineFixture(t, db, tenant.ID, "Develop file NFS", "nfs", plugin.ConnectionInfo{"server": "fixture-nfs", "export_path": "/fixture"}, false)
	}
	path := plugin.FileItemPath(uint(engineID), "sources/A.gpkg")
	tiffPath := plugin.FileItemPath(uint(engineID), "sources/reference.tif")
	weightsPath := plugin.FileItemPath(uint(engineID), "sources/weights.tif")
	owner := developFileOwnerFixture{}
	allowed := true
	targetSnapshots := 0
	var createGrants map[int]DevelopFileCreateGrant
	var currentGrants map[uuid.UUID]bool
	var sourceExpiresAt *time.Time // Explicit source-rule double; never a real GPKG Grant.
	prepare := func(ctx context.Context, auth *ExecutionAuthorization, intent execution.DevelopFileIntent) (*DevelopFileReadPreparation, error) {
		refs := make([]execution.DevelopFileSourceReference, 0, len(intent.Sources))
		for _, source := range intent.Sources {
			format := "geopackage"
			if reflect.DeepEqual(source.Target, tiffPath) || reflect.DeepEqual(source.Target, weightsPath) {
				format = "tiff"
			} else if !reflect.DeepEqual(source.Target, path) {
				return nil, commonapi.ErrForbidden
			}
			refs = append(refs, execution.DevelopFileSourceReference{Target: source.Target,
				ItemFingerprint: commonmodels.GenerateItemFingerprint(uint(engineID), source.Target.StringPath()),
				Format:          format, BoundaryHash: strings.Repeat("a", 64), EngineVersion: "1"})
		}
		var version []string
		for range intent.Targets {
			version = append(version, "1")
		}
		scope, err := execution.NewDevelopBoundFileScope(intent, refs, version)
		if err != nil {
			return nil, err
		}
		return &DevelopFileReadPreparation{Scope: *scope, CreateGrants: createGrants, Verify: func(ctx context.Context, tx *gorm.DB, current *ExecutionAuthorization, source *plugin.EngineCatalogPath) (*DevelopFileReadObservation, error) {
			if !allowed || !reflect.DeepEqual(current.DevelopFileScope, scope) {
				return nil, commonapi.ErrForbidden
			}
			stamp, err := NewRepository(tx).internalTaskDatabaseTime(ctx)
			if err != nil {
				return nil, err
			}
			out := &DevelopFileReadObservation{ObservedAt: stamp, CurrentCreateGrants: currentGrants, ExpiresAt: sourceExpiresAt}
			if source != nil {
				if !slices.ContainsFunc(refs, func(ref execution.DevelopFileSourceReference) bool { return reflect.DeepEqual(*source, ref.Target) }) {
					return nil, commonapi.ErrForbidden
				}
				tenantID := uint(tenant.ID)
				out.Engine = &commonmodels.Engine{ID: uint(engineID), TenantID: &tenantID, EngineType: "nfs", Version: 1, LifecycleState: "active", ConnectionInfo: commonmodels.ConnectionInfo{"server": "fixture-only"}}
			}
			return out, nil
		}, TargetSnapshot: func(context.Context, *gorm.DB, execution.DevelopBoundFileTarget) (*commonmodels.Engine, error) {
			targetSnapshots++
			tenantID := uint(tenant.ID)
			return &commonmodels.Engine{ID: uint(engineID), TenantID: &tenantID, EngineType: "nfs", Version: 1,
				LifecycleState: "active", ConnectionInfo: commonmodels.ConnectionInfo{"server": "fixture-target-only"}}, nil
		}}, nil
	}
	svc := NewDevelopFileAuthorizationService(repo, owner, prepare)
	newPending := func(t *testing.T, save bool, extra ...execution.DevelopFileTargetIntent) (*client.DevelopFileExecutionFacts, uuid.UUID) {
		t.Helper()
		id := uuid.New()
		by := int(user.PrincipalID)
		record := execution.TaskExecution{ExecutionID: id.String(), TenantID: int(tenant.ID), Module: "develop", Source: "develop", TaskType: "workflow", ExecutionBoundary: "bounded", Status: "pending", TriggerType: "manual", TriggeredBy: &by, ActorPrincipalID: &user.PrincipalID, ActorTenantMembershipID: &member.Membership.ID, IssuedAuthorizationVersion: &principal.AuthorizationVersion, MaxAttempts: 1, ExecutionConfig: commonmodels.JSONMap{"content": map[string]any{"workflow_definition": map[string]any{"name": "fixture-only"}}, "value": json.Number("9007199254740993"), "display_language": "en"}}
		if err := db.Create(&record).Error; err != nil {
			t.Fatal(err)
		}
		var stored struct{ ExecutionConfig json.RawMessage }
		if err := db.Raw("SELECT execution_config FROM common.task_executions WHERE execution_id=?", id.String()).Scan(&stored).Error; err != nil {
			t.Fatal(err)
		}
		raw := stored.ExecutionConfig
		var target []execution.DevelopFileTargetIntent
		if save {
			target = []execution.DevelopFileTargetIntent{{NodeID: "save", Target: plugin.FileItemPath(uint(engineID), "outputs/result.gpkg"), Mode: "fail"}}
		}
		intent, err := execution.NewDevelopFileIntent(raw, 1, 45, []execution.DevelopFileSourceIntent{{NodeID: "load", Target: path}}, append(target, extra...), nil)
		if err != nil {
			t.Fatal(err)
		}
		facts := &client.DevelopFileExecutionFacts{SchemaVersion: client.DevelopFileExecutionSchema, ExecutionID: id.String(), TenantID: strconv.FormatInt(tenant.ID, 10), Actor: client.DevelopFileExecutionActor{PrincipalID: strconv.FormatInt(user.PrincipalID, 10), TenantMembershipID: strconv.FormatInt(member.Membership.ID, 10), AuthorizationVersion: strconv.FormatInt(principal.AuthorizationVersion, 10)}, ConfigJSON: raw, Intent: *intent, AdmissionState: "pending"}
		owner[id.String()] = facts
		return facts, id
	}
	for _, sourceCount := range []int{1, 2} {
		for _, output := range []string{"GeoPackage", "COG", "two COGs"} {
			t.Run("manual "+strconv.Itoa(sourceCount)+" TIFF sources seal their exact new "+output, func(t *testing.T) {
				facts, id := newPending(t, true)
				facts.Intent.Sources[0].Target = tiffPath
				if output != "GeoPackage" {
					facts.Intent.Targets[0].Target = plugin.FileItemPath(uint(engineID), "outputs/result.tif")
				}
				if output == "two COGs" {
					facts.Intent.Targets = append(facts.Intent.Targets, execution.DevelopFileTargetIntent{NodeID: "save_two", Target: plugin.FileItemPath(uint(engineID), "outputs/second.tiff"), Mode: "fail"})
				}
				if sourceCount == 2 {
					facts.Intent.Sources = append(facts.Intent.Sources, execution.DevelopFileSourceIntent{NodeID: "weights", Target: weightsPath})
				}
				digest, err := facts.Intent.Digest()
				if err != nil {
					t.Fatal(err)
				}
				issued, err := svc.Issue(ctx, IssueDevelopFileAuthorizationInput{SourceAccessToken: userToken, ExecutionID: id, IntentDigest: digest, Audit: audit})
				if err != nil {
					t.Fatal("TIFF issuance", err)
				}
				var stored ExecutionAuthorization
				if err := db.First(&stored, issued.Authorization.ID).Error; err != nil {
					t.Fatal("read sealed authorization", err)
				}
				scope := stored.DevelopFileScope
				if scope == nil || scope.ValidateAgainstIntent(facts.Intent) != nil || len(scope.Sources) != sourceCount ||
					slices.ContainsFunc(scope.Sources, func(ref execution.DevelopFileSourceReference) bool { return ref.Format != "tiff" }) || stored.SealedAt == nil {
					t.Fatal("stored scope does not seal the TIFF sources and exact output", scope)
				}
			})
		}
	}
	issue := func(t *testing.T, save bool, extra ...execution.DevelopFileTargetIntent) (*client.DevelopFileExecutionFacts, *client.IssuedDevelopFileAuthorization, IssueDevelopFileAuthorizationInput) {
		t.Helper()
		facts, id := newPending(t, save, extra...)
		digest, _ := facts.Intent.Digest()
		input := IssueDevelopFileAuthorizationInput{SourceAccessToken: userToken, ExecutionID: id, IntentDigest: digest, Audit: audit}
		issued, err := svc.Issue(ctx, input)
		if err != nil {
			t.Fatal("issue", err)
		}
		facts.AuthorizationID = issued.Authorization.ID
		facts.BoundScope = issued.Scope.Clone()
		facts.ScopeDigest = issued.ScopeDigest
		authorizationID, _ := strconv.ParseInt(issued.Authorization.ID, 10, 64)
		if err := db.Table("common.task_executions").Where("execution_id=?", id.String()).Updates(map[string]any{"execution_authorization_id": authorizationID, "authorization_expires_at": issued.Authorization.ExpiresAt}).Error; err != nil {
			t.Fatal(err)
		}
		return facts, issued, input
	}

	for _, trigger := range []string{"manual", "scheduled"} {
		t.Run(trigger+" child uses current actor private scope and exact parent claim", func(t *testing.T) {
			facts, id := newPending(t, false)
			stamp, err := repo.internalTaskDatabaseTime(ctx)
			if err != nil {
				t.Fatal(err)
			}
			parentExpiry := stamp.Add(time.Minute)
			ownerName, token, triggered := "orchestrator-fixture", uuid.NewString(), int(user.PrincipalID)
			parent := execution.TaskExecution{ExecutionID: uuid.NewString(), TenantID: int(tenant.ID), Module: "orchestrator", Source: "orchestrator", TaskType: "orchestration", ExecutionBoundary: "bounded", Status: "running", TriggerType: trigger, Attempt: 1, MaxAttempts: 1, StartedAt: &stamp, LeaseOwner: &ownerName, LeaseToken: &token, LeaseExpiresAt: &parentExpiry, TriggeredBy: &triggered, ActorPrincipalID: &user.PrincipalID, ActorTenantMembershipID: &member.Membership.ID, IssuedAuthorizationVersion: &principal.AuthorizationVersion, ExecutionConfig: commonmodels.JSONMap{}}
			if err := db.Create(&parent).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Table("common.task_executions").Where("execution_id=?", id.String()).Updates(map[string]any{"source": "orchestrator", "parent_execution_id": parent.ExecutionID, "trigger_type": trigger}).Error; err != nil {
				t.Fatal(err)
			}
			frozen, err := execution.NewDevelopFileParent(parent.ExecutionID, parent.Attempt, token)
			if err != nil {
				t.Fatal(err)
			}
			facts.Intent.Parent = frozen
			digest, err := facts.Intent.Digest()
			if err != nil || facts.Validate() != nil {
				t.Fatal("parent intent", err)
			}
			input := IssueDevelopFileAuthorizationInput{SourceAccessToken: serviceToken, ExecutionID: id, IntentDigest: digest, Audit: serviceAudit}
			// A user's root token cannot be substituted for the trusted service origin.
			userInput := input
			userInput.SourceAccessToken = userToken
			userInput.Audit = audit
			if got, err := svc.Issue(ctx, userInput); err == nil || got != nil {
				t.Fatal("root user issued child scope")
			}
			issued, err := svc.Issue(ctx, input)
			if err != nil || issued == nil {
				t.Fatal("issue child file authorization", err)
			}
			authID, _ := strconv.ParseInt(issued.Authorization.ID, 10, 64)
			facts.AuthorizationID, facts.ScopeDigest, facts.BoundScope = issued.Authorization.ID, issued.ScopeDigest, issued.Scope.Clone()
			if err := db.Table("common.task_executions").Where("execution_id=?", id.String()).Updates(map[string]any{"execution_authorization_id": authID, "authorization_expires_at": issued.Authorization.ExpiresAt}).Error; err != nil {
				t.Fatal(err)
			}
			check := CheckDevelopFileInput{ServiceAccessToken: serviceToken, AuthorizationID: authID, ExecutionID: id, TenantID: tenant.ID, ExpectedAttempt: 1, ScopeDigest: issued.ScopeDigest, Audit: serviceAudit}
			admission, _, err := svc.Check(ctx, check)
			if err != nil || admission == nil {
				t.Fatalf("missing child admission: %v", err)
			}
			if admission.State != "ready" || admission.ExpiresAt.After(parentExpiry) {
				t.Fatalf("child admission state=%s, expires_at=%s, parent_expires_at=%s", admission.State, admission.ExpiresAt, parentExpiry)
			}
			_, lease, err := execution.ClaimPending(ctx, db, execution.PendingIdentity{ExecutionID: facts.ExecutionID, TenantID: int(tenant.ID), Module: "develop", TaskType: "workflow", Source: "orchestrator"}, execution.ClaimOptions{Module: "develop", TaskType: "workflow", WorkerID: "private-child-fixture", LeaseDuration: 10 * time.Second, RequireAuthorization: true}, nil)
			if err != nil || lease == nil {
				t.Fatal("child claim", err)
			}
			facts.AdmissionState = "ready"
			check.LeaseToken, check.Source = uuid.MustParse(lease.Token), &path
			_, access, err := svc.Check(ctx, check)
			if err != nil || access == nil || !reflect.DeepEqual(access.Source, path) || access.Engine == nil || access.Engine.ID != uint(engineID) || access.ExpiresAt.After(parentExpiry) {
				t.Fatal("child private read scope or expiry", err)
			}
			wrong := check
			wrong.LeaseToken = uuid.New()
			if _, got, err := svc.Check(ctx, wrong); err == nil || got != nil {
				t.Fatal("wrong child lease accepted")
			}
			other := plugin.FileItemPath(uint(engineID), "sources/not-bound.gpkg")
			wrong = check
			wrong.Source = &other
			if _, got, err := svc.Check(ctx, wrong); err == nil || got != nil {
				t.Fatal("unbound source accepted")
			}
			generic, _ := NewExecutionAuthorizationService(repo)
			if value, err := generic.AuthorizeEngineAccess(ctx, AuthorizeExecutionEngineAccessInput{AuthorizationID: authID, ExecutionID: id, EngineID: engineID, RequiredEffects: []string{"read"}, ServicePrincipalID: runtimeID, ServiceClientID: "addp-develop", TenantID: tenant.ID, Audit: serviceAudit}); err == nil || value != nil {
				t.Fatal("file authorization accepted for generic engine access")
			}
			for _, change := range []struct {
				column  string
				value   any
				restore any
			}{
				{"lease_token", uuid.NewString(), token}, {"attempt", 2, 1}, {"trigger_type", map[string]string{"manual": "scheduled", "scheduled": "manual"}[trigger], trigger},
				{"status", "failed", "running"}, {"lease_expires_at", stamp.Add(-time.Second), parentExpiry},
			} {
				t.Run(change.column, func(t *testing.T) {
					if err := db.Table("common.task_executions").Where("execution_id=?", parent.ExecutionID).UpdateColumn(change.column, change.value).Error; err != nil {
						t.Fatal(err)
					}
					if _, got, err := svc.Check(ctx, check); err == nil || got != nil {
						t.Fatal("invalid parent accepted")
					}
					if err := db.Table("common.task_executions").Where("execution_id=?", parent.ExecutionID).UpdateColumn(change.column, change.restore).Error; err != nil {
						t.Fatal(err)
					}
				})
			}
			if err := db.Model(&ExecutionAuthorization{}).Where("id=?", authID).Updates(map[string]any{"revoked_at": time.Now().UTC(), "revoked_reason": "user_requested"}).Error; err != nil {
				t.Fatal(err)
			}
			if _, got, err := svc.Check(ctx, check); err == nil || got != nil {
				t.Fatal("revoked child accepted")
			}
		})
	}
	approverCredential := func(t *testing.T, principalID int64) string {
		t.Helper()
		current, err := repo.internalTaskDatabaseTime(ctx)
		if err != nil {
			t.Fatal(err)
		}
		selected, err := selection.BeginContextSelection(ctx, BeginContextSelectionInput{PrincipalID: principalID,
			Authentication: SessionAuthentication{Methods: []string{"password"}, AssuranceLevel: AssuranceLevelAAL1, AuthenticatedAt: current}, Audit: audit})
		if err != nil || selected.Session == nil {
			t.Fatal(selected, err)
		}
		return selected.Session.AccessToken
	}
	newApprover := func(t *testing.T, name string, permitted bool) (string, int64) {
		t.Helper()
		person := createContextSelectionUser(t, ctx, NewIdentityService(repo, nil), name, audit)
		m := establishContextSelectionMembership(t, ctx, members, tenant.ID, person.PrincipalID, audit)
		if permitted {
			insertRoleAssignment(t, db, person.PrincipalID, approvalRole.RoleKey, "tenant", &tenant.ID, nil, nil, now.Add(-time.Minute), nil, "manual")
		}
		return approverCredential(t, person.PrincipalID), m.Membership.ID
	}
	t.Run("D8 TIFF to COG directory grant and manual approval stay bound", func(t *testing.T) {
		old := svc.prepareCreateApprover
		t.Cleanup(func() { svc.SetCreateApproverPreparer(old); createGrants = nil; currentGrants = nil; allowed = true })
		approver, memberID := newApprover(t, "d8-create-approver", true)
		svc.SetCreateApproverPreparer(func(_ context.Context, _ *gorm.DB, tid, mid int64, target execution.DevelopBoundFileTarget) (func(time.Time) (*time.Time, error), error) {
			if tid != tenant.ID || mid != memberID {
				return nil, commonapi.ErrForbidden
			}
			return func(time.Time) (*time.Time, error) { return nil, nil }, nil
		})
		for _, mixed := range []bool{false, true} {
			createGrants = nil
			facts, id := newPending(t, true)
			facts.Intent.Sources[0].Target = tiffPath
			facts.Intent.Targets[0].Target = plugin.FileItemPath(uint(engineID), "outputs/d8.tif")
			if mixed {
				facts.Intent.Targets = append(facts.Intent.Targets, execution.DevelopFileTargetIntent{NodeID: "save_two", Target: plugin.FileItemPath(uint(engineID), "other/length.tif"), Mode: "fail"})
			}
			digest, err := facts.Intent.Digest()
			if err != nil {
				t.Fatal(err)
			}
			issued, err := svc.Issue(ctx, IssueDevelopFileAuthorizationInput{SourceAccessToken: userToken, ExecutionID: id, IntentDigest: digest, Audit: audit})
			if err != nil {
				t.Fatal(err)
			}
			facts.AuthorizationID = issued.Authorization.ID
			facts.BoundScope = issued.Scope.Clone()
			facts.ScopeDigest = issued.ScopeDigest
			authID, _ := strconv.ParseInt(facts.AuthorizationID, 10, 64)
			if err := db.Table("common.task_executions").Where("execution_id=?", id.String()).Updates(map[string]any{"execution_authorization_id": authID, "authorization_expires_at": issued.Authorization.ExpiresAt}).Error; err != nil {
				t.Fatal(err)
			}
			check := CheckDevelopFileInput{ServiceAccessToken: serviceToken, AuthorizationID: authID, ExecutionID: id, TenantID: tenant.ID, ExpectedAttempt: 1, ScopeDigest: issued.ScopeDigest, Audit: serviceAudit}
			n := len(facts.Intent.Targets)
			observe := func(want string) *client.DevelopFileAdmissionObservation {
				t.Helper()
				got, access, err := svc.Check(ctx, check)
				if err != nil || access != nil || got == nil || got.State != want || !got.ValidApprovals(n) {
					t.Fatalf("want %s got %+v %v", want, got, err)
				}
				return got
			}
			if *observe("awaiting_approval").ApprovedCount != 0 {
				t.Fatal("ungranted targets admitted")
			}
			grant := DevelopFileCreateGrant{RequestID: uuid.New(), OperatorPrincipalID: user.PrincipalID, OperatorMembershipID: member.Membership.ID, OperatorAuthorizationVersion: principal.AuthorizationVersion, ExpiresAt: issued.Authorization.ExpiresAt.Add(-2 * time.Second)}
			createGrants = map[int]DevelopFileCreateGrant{0: grant}
			currentGrants = map[uuid.UUID]bool{grant.RequestID: true}
			allowed = false
			if got, _, err := svc.Check(ctx, check); err == nil || got != nil {
				t.Fatal("create bypassed missing source read")
			}
			allowed = true
			manual := ApproveDevelopFileCreateInput{UserAccessToken: approver, AuthorizationID: authID, ScopeDigest: issued.ScopeDigest, ExpiresAt: issued.Authorization.ExpiresAt.Add(-time.Second), Audit: audit}
			var manualID string
			if mixed {
				partial := observe("awaiting_approval")
				if !slices.Equal(partial.PendingTargetIndices, []int{1}) || !partial.ApprovalDeadline.Equal(grant.ExpiresAt) {
					t.Fatal("incorrect partial state", partial)
				}
				manual.TargetIndex = 1
				receipt, err := svc.ApproveCreate(ctx, manual)
				if err != nil {
					t.Fatal(err)
				}
				manualID = receipt.ApprovalID
			}
			ids := observe("ready").ApprovalIDs
			if ids[0] == grant.RequestID.String() || mixed && ids[1] != manualID || !slices.Equal(ids, observe("ready").ApprovalIDs) {
				t.Fatal("unstable ordered bindings", ids)
			}
			currentGrants = nil
			observe("rejected")
			grant.RequestID = uuid.New()
			createGrants[0] = grant
			currentGrants = map[uuid.UUID]bool{grant.RequestID: true}
			observe("rejected")
			manual.TargetIndex = 0
			if receipt, err := svc.ApproveCreate(ctx, manual); err == nil || receipt != nil {
				t.Fatal("replaced revoked grant with manual approval")
			}
		}
	})
	t.Run("every frozen target must be independently approved before claim", func(t *testing.T) {
		first, firstMember := newApprover(t, "dual-target-first", true)
		second, secondMember := newApprover(t, "dual-target-second", true)
		membersTarget := execution.DevelopFileTargetIntent{NodeID: "members", Target: plugin.FileItemPath(uint(engineID), "outputs/members.gpkg"), Mode: "fail"}
		two, bound, issueInput := issue(t, true, membersTarget)
		authID, _ := strconv.ParseInt(two.AuthorizationID, 10, 64)
		check := CheckDevelopFileInput{ServiceAccessToken: serviceToken, AuthorizationID: authID, ExecutionID: issueInput.ExecutionID, TenantID: tenant.ID,
			ExpectedAttempt: 1, ScopeDigest: bound.ScopeDigest, Audit: serviceAudit}
		approve := ApproveDevelopFileCreateInput{UserAccessToken: first, AuthorizationID: authID, ScopeDigest: bound.ScopeDigest, ExpiresAt: bound.Authorization.ExpiresAt.Add(-time.Second), Audit: audit}
		// Grant management over the two exact targets to the fixture approvers.
		rollbackAtFinalCheck := true
		old := svc.prepareCreateApprover
		t.Cleanup(func() { svc.SetCreateApproverPreparer(old) })
		svc.SetCreateApproverPreparer(func(_ context.Context, _ *gorm.DB, tid, member int64, target execution.DevelopBoundFileTarget) (func(time.Time) (*time.Time, error), error) {
			if tid != tenant.ID || (member != firstMember && member != secondMember) || bound.Scope.TargetIndex(target.Target) < 0 {
				return nil, commonapi.ErrForbidden
			}
			checked := false
			return func(time.Time) (*time.Time, error) {
				if checked && rollbackAtFinalCheck {
					return nil, ErrExecutionAuthorizationPermissionDenied
				}
				checked = true
				return nil, nil
			}, nil
		})
		var notices int64
		svc.SetCreateApprovalNotifier(func(ctx context.Context, tid int64, id uuid.UUID) error {
			notices++
			var committed int64
			// Use the pool, outside the approval transaction. Both databases must
			// already expose the new decision when the wake is published.
			if err := db.WithContext(ctx).Model(&developFileCreateApproval{}).Where("authorization_id = ?", authID).Count(&committed).Error; err != nil || committed != notices || tid != tenant.ID || id != issueInput.ExecutionID {
				t.Errorf("approval notification before commit or wrong binding: count=%d notices=%d tenant=%d id=%v err=%v", committed, notices, tid, id, err)
			}
			return errors.New("notification unavailable")
		})
		t.Cleanup(func() { svc.SetCreateApprovalNotifier(nil) })
		if obs, access, err := svc.Check(ctx, check); err != nil || access != nil || obs == nil || obs.State != "awaiting_approval" || !obs.ValidApprovals(2) || !slices.Equal(obs.PendingTargetIndices, []int{0, 1}) || notices != 0 {
			t.Fatal("pre-approval admission", obs, access, err, notices)
		}
		approve.TargetIndex = 1
		if receipt, err := svc.ApproveCreate(ctx, approve); !errors.Is(err, ErrExecutionAuthorizationPermissionDenied) || receipt != nil || notices != 0 {
			t.Fatal("rolled-back approval emitted a hint", receipt, err, notices)
		}
		rollbackAtFinalCheck = false
		secondReceipt, err := svc.ApproveCreate(ctx, approve)
		if err != nil {
			t.Fatal(err)
		}
		if obs, access, err := svc.Check(ctx, check); err != nil || access != nil || obs == nil || obs.State != "awaiting_approval" || !obs.ValidApprovals(2) || !slices.Equal(obs.PendingTargetIndices, []int{0}) || !obs.ApprovalDeadline.Equal(secondReceipt.ExpiresAt) {
			t.Fatal(obs, access, err)
		}
		if _, err := svc.ApproveCreate(ctx, approve); !errors.Is(err, ErrExecutionAuthorizationConflict) {
			t.Fatal("repeated second approval consumed the missing first target")
		}
		approve.TargetIndex = 2
		if _, err := svc.ApproveCreate(ctx, approve); err == nil {
			t.Fatal("unfrozen target approved")
		}
		approve.TargetIndex, approve.UserAccessToken = 0, second
		firstReceipt, err := svc.ApproveCreate(ctx, approve)
		if err != nil {
			t.Fatal(err)
		}
		if notices != 2 {
			t.Fatalf("expected only the two committed approvals to notify, got %d", notices)
		}
		obs, access, err := svc.Check(ctx, check)
		if err != nil || access != nil || obs == nil || obs.State != "ready" || !reflect.DeepEqual(obs.ApprovalIDs, []string{firstReceipt.ApprovalID, secondReceipt.ApprovalID}) {
			t.Fatal(obs, access, err)
		}
		_, lease, err := execution.ClaimPending(ctx, db, execution.PendingIdentity{ExecutionID: two.ExecutionID, TenantID: int(tenant.ID), Module: "develop", TaskType: "workflow", Source: "develop"}, execution.ClaimOptions{Module: "develop", TaskType: "workflow", WorkerID: "two-file-test", LeaseDuration: time.Minute, RequireAuthorization: true}, nil)
		if err != nil || lease == nil {
			t.Fatal("fully approved execution not claimed", err)
		}
		two.AdmissionState = "ready"
		check.LeaseToken, check.Source = uuid.MustParse(lease.Token), &path
		if _, access, err := svc.Check(ctx, check); err != nil || access == nil {
			t.Fatal("source check after both approvals", err)
		}
		check.Source = nil
		snapshotsBefore := targetSnapshots
		t.Cleanup(func() { targetSnapshots = snapshotsBefore })
		for index, approval := range obs.ApprovalIDs {
			request := client.DevelopFilePublicationRequest{TargetIndex: index, ExecutionID: two.ExecutionID, Attempt: 1, LeaseToken: lease.Token, ScopeDigest: bound.ScopeDigest, ApprovalID: approval, OperationID: uuid.NewString(), Stage: client.DevelopFilePublicationPrepare}
			two.Publications = append(two.Publications, client.DevelopFilePublicationFacts{ApprovalID: approval, Request: plugin.NewFilePublicationRequest{OperationID: request.OperationID, Target: bound.Scope.Targets[index].Target, SizeBytes: 8192, SHA256: strings.Repeat("a", 64)}})
			originalPath := two.Publications[index].Request.Target
			two.Publications[index].Request.Target = plugin.FileItemPath(originalPath.EngineID, "outputs/not-approved.gpkg")
			if value, err := svc.AuthorizePublication(ctx, check, request); err == nil || value != nil {
				t.Fatal("authorized publication outside the approved paths")
			}
			two.Publications[index].Request.Target = originalPath
			other := request
			other.ApprovalID = obs.ApprovalIDs[1-index]
			if value, err := svc.AuthorizePublication(ctx, check, other); err == nil || value != nil {
				t.Fatal("used sibling approval for own target")
			}
			if value, err := svc.AuthorizePublication(ctx, check, request); err != nil || value == nil || value.Engine == nil {
				t.Fatal("missing original prepare", index, err)
			}
			if value, err := svc.AuthorizePublication(ctx, check, request); !errors.Is(err, ErrExecutionAuthorizationConflict) || value != nil {
				t.Fatal("repeated prepare authorized", err)
			}
			request.Stage, request.PreparationDigest = client.DevelopFilePublicationRelease, strings.Repeat("b", 64)
			two.Publications[index].PreparationDigest = request.PreparationDigest
			if value, err := svc.AuthorizePublication(ctx, check, request); err != nil || value == nil || value.Engine != nil {
				t.Fatal("missing original release", index, err)
			}
			history, err := svc.ReadPublicationHistory(ctx, check, uuid.MustParse(request.OperationID))
			if err != nil || history == nil || history.ApprovalID != approval || history.ReleasedAt == nil {
				t.Fatal("unbound per-file history", index, err)
			}
		}
	})
	if db.Dialector.Name() == "mysql" {
		return
	}
	t.Run("direct scheduled root is not a trusted parent child", func(t *testing.T) {
		facts, id := newPending(t, false)
		if err := db.Table("common.task_executions").Where("execution_id=?", id.String()).UpdateColumn("trigger_type", "scheduled").Error; err != nil {
			t.Fatal(err)
		}
		digest, _ := facts.Intent.Digest()
		if got, err := svc.Issue(ctx, IssueDevelopFileAuthorizationInput{SourceAccessToken: userToken, ExecutionID: id, IntentDigest: digest, Audit: audit}); err == nil || got != nil {
			t.Fatal("scheduled root received file authorization")
		}
	})
	t.Run("readonly original issuance admission claim and deadline", func(t *testing.T) {
		facts, issued, input := issue(t, false)
		recovered, err := svc.Issue(ctx, input)
		if err != nil || recovered.Authorization.ID != issued.Authorization.ID || !recovered.Authorization.ExpiresAt.Equal(issued.Authorization.ExpiresAt) {
			t.Fatal("recovery changed original authorization", err)
		}
		id, _ := strconv.ParseInt(issued.Authorization.ID, 10, 64)
		check := CheckDevelopFileInput{ServiceAccessToken: serviceToken, AuthorizationID: id, ExecutionID: input.ExecutionID, TenantID: tenant.ID, ExpectedAttempt: 1, ScopeDigest: issued.ScopeDigest, Audit: serviceAudit}
		admission, access, err := svc.Check(ctx, check)
		if err != nil || access != nil || admission == nil || admission.State != "ready" || len(admission.ApprovalIDs) != 0 {
			t.Fatal("admission", admission, err)
		}
		var pending ExecutionAuthorization
		if err := db.First(&pending, id).Error; err != nil || pending.DevelopFileBusinessDeadline != nil {
			t.Fatal("pending manufactured a business deadline", err)
		}
		if err := db.Model(&ExecutionAuthorization{}).Where("id=?", id).UpdateColumn("develop_file_business_deadline", time.Now().Add(time.Second)).Error; err == nil {
			t.Fatal("pending deadline write accepted")
		}
		_, lease, err := execution.ClaimPending(ctx, db, execution.PendingIdentity{ExecutionID: facts.ExecutionID, TenantID: int(tenant.ID), Module: "develop", TaskType: "workflow", Source: "develop"}, execution.ClaimOptions{Module: "develop", TaskType: "workflow", WorkerID: "develop-file-test", LeaseDuration: 10 * time.Second, RequireAuthorization: true}, nil)
		if err != nil || lease == nil {
			t.Fatal("claim", err)
		}
		if err := db.Exec("UPDATE common.task_executions SET started_at=started_at-interval '12 seconds' WHERE execution_id=?", facts.ExecutionID).Error; err != nil {
			t.Fatal(err)
		}
		facts.AdmissionState = "ready"
		check.LeaseToken = uuid.MustParse(lease.Token)
		check.Source = &path
		_, access, err = svc.Check(ctx, check)
		if err != nil || access == nil || access.Engine == nil {
			t.Fatal("source access", err)
		}
		var start time.Time
		if err := db.Raw("SELECT started_at FROM common.task_executions WHERE execution_id=?", facts.ExecutionID).Scan(&start).Error; err != nil {
			t.Fatal(err)
		}
		fixed := start.Add(45 * time.Second)
		if !access.BusinessDeadline.Equal(fixed) || !access.ExpiresAt.Before(fixed) {
			t.Fatal("business deadline conflated with short lease or renewed from now", access)
		}
		firstWindow := access.ExpiresAt
		if err := execution.RenewLease(ctx, db, *lease, time.Minute); err != nil {
			t.Fatal(err)
		}
		_, renewed, err := svc.Check(ctx, check)
		if err != nil || renewed == nil || !renewed.BusinessDeadline.Equal(fixed) || !renewed.ExpiresAt.After(firstWindow) {
			t.Fatal("renewal failed to preserve fixed business deadline", renewed, err)
		}
		var sealed ExecutionAuthorization
		if err := db.First(&sealed, id).Error; err != nil || sealed.DevelopFileBusinessDeadline == nil || !sealed.DevelopFileBusinessDeadline.Equal(fixed) {
			t.Fatal("business deadline was not sealed in original EA", err)
		}
		for _, value := range []any{nil, fixed.Add(time.Second), fixed.Add(-time.Second)} {
			if err := db.Model(&ExecutionAuthorization{}).Where("id=?", id).UpdateColumn("develop_file_business_deadline", value).Error; err == nil {
				t.Fatal("sealed business deadline changed", value)
			}
		}
		for _, mutate := range []func(*CheckDevelopFileInput){func(i *CheckDevelopFileInput) { i.ExpectedAttempt = 2 }, func(i *CheckDevelopFileInput) { i.LeaseToken = uuid.New() }, func(i *CheckDevelopFileInput) { i.TenantID++ }, func(i *CheckDevelopFileInput) { i.ScopeDigest = strings.Repeat("b", 64) }, func(i *CheckDevelopFileInput) {
			p := plugin.FileItemPath(uint(engineID), "sources/neighbor.gpkg")
			i.Source = &p
		}} {
			bad := check
			mutate(&bad)
			if a, b, err := svc.Check(ctx, bad); err == nil || a != nil || b != nil {
				t.Fatal("foreign binding or attempt accepted")
			}
		}
		allowed = false
		if _, access, err := svc.Check(ctx, check); err == nil || access != nil {
			t.Fatal("stale source observation accepted")
		}
		allowed = true
		if err := db.Table("common.task_executions").Where("execution_id=?", facts.ExecutionID).Update("execution_config", gorm.Expr("execution_config || '{\"changed\":true}'::jsonb")).Error; err != nil {
			t.Fatal(err)
		}
		if _, access, err := svc.Check(ctx, check); err == nil || access != nil {
			t.Fatal("changed common configuration accepted")
		}
		if err := db.Exec("UPDATE common.task_executions SET execution_config=CAST(? AS jsonb), started_at=clock_timestamp()-interval '46 seconds' WHERE execution_id=?", string(facts.ConfigJSON), facts.ExecutionID).Error; err != nil {
			t.Fatal(err)
		}
		if _, access, err := svc.Check(ctx, check); err == nil || access != nil {
			t.Fatal("expired original claim budget accepted")
		}
		if err := db.Exec("UPDATE system.execution_authorizations SET develop_file_scope=jsonb_set(develop_file_scope,'{intent_digest}',to_jsonb(?::text)) WHERE id=?", strings.Repeat("b", 64), id).Error; err == nil {
			t.Fatal("sealed scope mutation accepted")
		}
		generic, _ := NewExecutionAuthorizationService(repo)
		if value, err := generic.AuthorizeEngineAccess(ctx, AuthorizeExecutionEngineAccessInput{AuthorizationID: id, ExecutionID: input.ExecutionID, EngineID: engineID, RequiredEffects: []string{"read"}, ServicePrincipalID: runtimeID, ServiceClientID: "addp-develop", TenantID: tenant.ID, Audit: serviceAudit}); err == nil || value != nil {
			t.Fatal("scope downgraded to generic engine access")
		}
	})
	t.Run("saved purpose requires write permission while readonly stays available", func(t *testing.T) {
		reader := createContextSelectionUser(t, ctx, NewIdentityService(repo, nil), "develop-file-readonly", audit)
		readerMember := establishContextSelectionMembership(t, ctx, members, tenant.ID, reader.PrincipalID, audit)
		role, err := NewTenantRoleService(repo, time.Now).CreateRole(ctx, CreateTenantRoleInput{TenantID: tenant.ID, RoleKey: "tenant.file_readonly_fixture", Name: "File readonly fixture", PermissionKeys: []string{"develop.task.execute", "develop.data_read.execute"}, ActorPrincipalID: user.PrincipalID, Audit: audit})
		if err != nil {
			t.Fatal(err)
		}
		insertRoleAssignment(t, db, reader.PrincipalID, role.RoleKey, "tenant", &tenant.ID, nil, nil, now.Add(-time.Minute), nil, "manual")
		var current Principal
		if err := db.First(&current, reader.PrincipalID).Error; err != nil {
			t.Fatal(err)
		}
		session, err := selection.BeginContextSelection(ctx, BeginContextSelectionInput{PrincipalID: reader.PrincipalID, Authentication: SessionAuthentication{Methods: []string{"password"}, AssuranceLevel: AssuranceLevelAAL1, AuthenticatedAt: now}, Audit: audit})
		if err != nil || session.Session == nil {
			t.Fatal("readonly credential", err)
		}
		for _, save := range []bool{true, false} {
			facts, id := newPending(t, save)
			facts.Actor = client.DevelopFileExecutionActor{PrincipalID: strconv.FormatInt(reader.PrincipalID, 10), TenantMembershipID: strconv.FormatInt(readerMember.Membership.ID, 10), AuthorizationVersion: strconv.FormatInt(current.AuthorizationVersion, 10)}
			if err := db.Table("common.task_executions").Where("execution_id=?", id).Updates(map[string]any{"actor_principal_id": reader.PrincipalID, "actor_tenant_membership_id": readerMember.Membership.ID, "issued_authorization_version": current.AuthorizationVersion, "triggered_by": reader.PrincipalID}).Error; err != nil {
				t.Fatal(err)
			}
			digest, _ := facts.Intent.Digest()
			issued, err := svc.Issue(ctx, IssueDevelopFileAuthorizationInput{SourceAccessToken: session.Session.AccessToken, ExecutionID: id, IntentDigest: digest, Audit: audit})
			if save {
				if !errors.Is(err, ErrExecutionAuthorizationPermissionDenied) || issued != nil {
					t.Fatal("save without write permission was issued", issued, err)
				}
				var count int64
				if err := db.Model(&ExecutionAuthorization{}).Where("execution_id=?", id).Count(&count).Error; err != nil || count != 0 {
					t.Fatal("refused save persisted an EA", count, err)
				}
			} else if err != nil || issued == nil {
				t.Fatal("read-only use required write permission", err)
			}
		}
	})
	t.Run("save cannot fake publication approval", func(t *testing.T) {
		_, issued, input := issue(t, true)
		id, _ := strconv.ParseInt(issued.Authorization.ID, 10, 64)
		a, b, err := svc.Check(ctx, CheckDevelopFileInput{ServiceAccessToken: serviceToken, AuthorizationID: id, ExecutionID: input.ExecutionID, TenantID: tenant.ID, ExpectedAttempt: 1, ScopeDigest: issued.ScopeDigest, Audit: serviceAudit})
		if err != nil || a == nil || a.State != "awaiting_approval" || len(a.ApprovalIDs) != 0 || b != nil {
			t.Fatal("invented publication readiness", err)
		}
	})
	t.Run("human approval binds one original pending without activating it", func(t *testing.T) {
		first, firstMember := newApprover(t, "file-create-approver-first", true)
		second, secondMember := newApprover(t, "file-create-approver-second", true)
		noScope, _ := newApprover(t, "file-create-approver-no-scope", true)
		noPermission, _ := newApprover(t, "file-create-approver-no-permission", false)
		otherTenant := createContextSelectionTenant(t, ctx, members, "develop-file-foreign", audit)
		foreignPerson := createContextSelectionUser(t, ctx, NewIdentityService(repo, nil), "file-create-approver-foreign", audit)
		establishContextSelectionMembership(t, ctx, members, otherTenant.ID, foreignPerson.PrincipalID, audit)
		foreignRole, err := NewTenantRoleService(repo, time.Now).CreateRole(ctx, CreateTenantRoleInput{
			TenantID: otherTenant.ID, RoleKey: "tenant.foreign_file_approver", Name: "Foreign file create approver fixture",
			PermissionKeys: []string{"system.develop_file_create_approval.create"}, ActorPrincipalID: foreignPerson.PrincipalID, Audit: audit,
		})
		if err != nil {
			t.Fatal(err)
		}
		insertRoleAssignment(t, db, foreignPerson.PrincipalID, foreignRole.RoleKey, "tenant", &otherTenant.ID, nil, nil, now.Add(-time.Minute), nil, "manual")
		foreign := approverCredential(t, foreignPerson.PrincipalID)
		facts, issued, input := issue(t, true)
		id, _ := strconv.ParseInt(issued.Authorization.ID, 10, 64)
		allowManagement := true
		var managementExpiry *time.Time
		svc.SetCreateApproverPreparer(func(_ context.Context, _ *gorm.DB, gotTenant, gotMembership int64, target execution.DevelopBoundFileTarget) (func(time.Time) (*time.Time, error), error) {
			if gotTenant != tenant.ID || (gotMembership != firstMember && gotMembership != secondMember) ||
				!reflect.DeepEqual(target, issued.Scope.Targets[0]) || !allowManagement {
				return nil, commonapi.ErrForbidden
			}
			return func(time.Time) (*time.Time, error) { return managementExpiry, nil }, nil
		})

		for _, token := range []string{userToken, serviceToken, noPermission, noScope, foreign} {
			if value, err := svc.ReadCreateApprovalContext(ctx, ReadDevelopFileCreateApprovalContextInput{UserAccessToken: token, ExecutionID: uuid.MustParse(facts.ExecutionID)}); err == nil || value != nil {
				t.Fatal("unauthorized context disclosed")
			}
		}
		var approvalCountBefore, auditCountBefore int64
		db.Model(&developFileCreateApproval{}).Count(&approvalCountBefore)
		db.Model(&AuditLog{}).Count(&auditCountBefore)
		for range 2 {
			value, err := svc.ReadCreateApprovalContext(ctx, ReadDevelopFileCreateApprovalContextInput{UserAccessToken: first, ExecutionID: uuid.MustParse(facts.ExecutionID)})
			if err != nil || value == nil {
				t.Fatal(value, err)
			}
			if value.AuthorizationID != issued.Authorization.ID || value.ExecutionID != facts.ExecutionID || value.TenantID != issued.Authorization.TenantID || value.ActorPrincipalID != issued.Authorization.ActorPrincipalID || value.ScopeDigest != issued.ScopeDigest || value.ExpectedAttempt != 1 || value.State != "awaiting_approval" || value.Approval != nil || !reflect.DeepEqual(value.Target, issued.Scope.Targets[0]) || !value.AuthorizationExpiresAt.Equal(issued.Authorization.ExpiresAt) || value.ObservedAt.IsZero() {
				t.Fatal("approval view changed original binding", value)
			}
		}
		var approvalCountAfter, auditCountAfter int64
		db.Model(&developFileCreateApproval{}).Count(&approvalCountAfter)
		db.Model(&AuditLog{}).Count(&auditCountAfter)
		if approvalCountBefore != approvalCountAfter || auditCountBefore != auditCountAfter {
			t.Fatal("read created approval or audit")
		}
		req := ApproveDevelopFileCreateInput{AuthorizationID: id, ScopeDigest: issued.ScopeDigest,
			ExpiresAt: issued.Authorization.ExpiresAt.Add(-time.Second), Audit: audit}
		for _, token := range []string{userToken, serviceToken, noPermission, noScope, foreign} {
			req.UserAccessToken = token
			if value, err := svc.ApproveCreate(ctx, req); err == nil || value != nil {
				t.Fatal("unauthorized approval was recorded")
			}
		}
		req.UserAccessToken = first
		for _, expiry := range []time.Time{now.Add(-time.Minute), issued.Authorization.ExpiresAt.Add(time.Second)} {
			bad := req
			bad.ExpiresAt = expiry
			if value, err := svc.ApproveCreate(ctx, bad); err == nil || value != nil {
				t.Fatal("invalid expiry was approved")
			}
		}
		bad := req
		bad.ScopeDigest = strings.Repeat("f", 64)
		if value, err := svc.ApproveCreate(ctx, bad); err == nil || value != nil {
			t.Fatal("different scope was approved")
		}
		type result struct {
			value *DevelopFileCreateApprovalReceipt
			err   error
		}
		results := make(chan result, 2)
		for _, token := range []string{first, second} {
			proposed := req
			proposed.UserAccessToken = token
			go func() {
				value, err := svc.ApproveCreate(ctx, proposed)
				results <- result{value, err}
			}()
		}
		var winner *DevelopFileCreateApprovalReceipt
		for i := 0; i < 2; i++ {
			got := <-results
			if got.err == nil && got.value != nil && winner == nil {
				winner = got.value
			} else if !errors.Is(got.err, ErrExecutionAuthorizationConflict) || got.value != nil {
				t.Fatal("approval uniqueness failed", got.err)
			}
		}
		var persisted developFileCreateApproval
		if err := db.Where("authorization_id=?", id).Take(&persisted).Error; err != nil || winner == nil ||
			persisted.ID.String() != winner.ApprovalID || persisted.ScopeDigest != issued.ScopeDigest || !persisted.ExpiresAt.Equal(req.ExpiresAt) {
			t.Fatal("original approval missing", err)
		}
		view, readErr := svc.ReadCreateApprovalContext(ctx, ReadDevelopFileCreateApprovalContextInput{UserAccessToken: first, ExecutionID: uuid.MustParse(facts.ExecutionID)})
		if readErr != nil || view == nil || view.State != "approved" || view.Approval == nil || view.Approval.ApprovalID != winner.ApprovalID || !view.Approval.ApprovedAt.Equal(winner.ApprovedAt) || !view.Approval.ExpiresAt.Equal(winner.ExpiresAt) {
			t.Fatal("committed approval view differs", view, readErr)
		}
		var count int64
		if err := db.Model(&AuditLog{}).Where("event_name=? AND entity_id=?", "iam.develop_file_create_approval.created", persisted.ID.String()).Count(&count).Error; err != nil || count != 1 {
			t.Fatal("approval audit missing", err, count)
		}
		check := CheckDevelopFileInput{ServiceAccessToken: serviceToken, AuthorizationID: id,
			ExecutionID: input.ExecutionID, TenantID: tenant.ID, ExpectedAttempt: 1, ScopeDigest: issued.ScopeDigest, Audit: serviceAudit}
		allowManagement = false
		a, b, err := svc.Check(ctx, check)
		if err != nil || a == nil || a.State != "rejected" || len(a.ApprovalIDs) != 0 || b != nil {
			t.Fatal("lost management scope reported ready", a, err)
		}
		allowManagement = true
		current, err := repo.internalTaskDatabaseTime(ctx)
		if err != nil {
			t.Fatal(err)
		}
		managementDeadline := current.Add(20 * time.Second)
		managementExpiry = &managementDeadline
		a, b, err = svc.Check(ctx, check)
		var stillPending execution.TaskExecution
		if dbErr := db.Where("execution_id=?", facts.ExecutionID).Take(&stillPending).Error; dbErr != nil {
			t.Fatal(dbErr)
		}
		if err != nil || a == nil || a.State != "ready" || !reflect.DeepEqual(a.ApprovalIDs, []string{winner.ApprovalID}) || a.ExpiresAt.After(winner.ExpiresAt) ||
			!a.ExpiresAt.Equal(managementDeadline) || b != nil || stillPending.Status != "pending" || stillPending.StartedAt != nil {
			t.Fatal("approval observation changed the original execution or omitted the approval", a, err)
		}
		_, lease, err := execution.ClaimPending(ctx, db, execution.PendingIdentity{ExecutionID: facts.ExecutionID, TenantID: int(tenant.ID), Module: "develop", TaskType: "workflow", Source: "develop"},
			execution.ClaimOptions{Module: "develop", TaskType: "workflow", WorkerID: "approved-file-test", LeaseDuration: time.Minute, RequireAuthorization: true}, nil)
		if err != nil || lease == nil {
			t.Fatal("fixture claim failed", err)
		}
		facts.AdmissionState = "ready"
		check.Source, check.LeaseToken = &path, uuid.New()
		if a, b, err := svc.Check(ctx, check); err == nil || a != nil || b != nil {
			t.Fatal("invalid lease used the approval")
		}
		check.LeaseToken = uuid.MustParse(lease.Token)
		operation := uuid.NewString()
		publicationCheck := check
		publicationCheck.Source = nil
		request := client.DevelopFilePublicationRequest{ExecutionID: facts.ExecutionID, Attempt: 1, LeaseToken: lease.Token,
			ScopeDigest: issued.ScopeDigest, ApprovalID: winner.ApprovalID, OperationID: operation, Stage: client.DevelopFilePublicationPrepare}
		facts.Publications = []client.DevelopFilePublicationFacts{{ApprovalID: winner.ApprovalID,
			Request: plugin.NewFilePublicationRequest{OperationID: operation, Target: issued.Scope.Targets[0].Target,
				SizeBytes: 8192, SHA256: strings.Repeat("a", 64)}}}
		if value, err := svc.AuthorizePublication(ctx, publicationCheck, request); err == nil || value != nil || targetSnapshots != 0 {
			t.Fatal("target preparation created the source-read deadline")
		}
		if a, b, err := svc.Check(ctx, check); err != nil || a != nil || b == nil || b.Engine == nil || b.Engine.ID != uint(engineID) ||
			!b.BusinessDeadline.Equal(managementDeadline) || b.ExpiresAt.After(managementDeadline) {
			t.Fatal("approved running read did not return the exact source", err)
		}
		release := request
		release.Stage, release.PreparationDigest = client.DevelopFilePublicationRelease, strings.Repeat("c", 64)
		facts.Publications[0].PreparationDigest = release.PreparationDigest
		if value, err := svc.AuthorizePublication(ctx, publicationCheck, release); err == nil || value != nil || targetSnapshots != 0 {
			t.Fatal("release worked before preparation admission")
		}
		facts.Publications[0].PreparationDigest = ""
		badRequest := request
		badRequest.OperationID = uuid.NewString()
		if value, err := svc.AuthorizePublication(ctx, publicationCheck, badRequest); err == nil || value != nil {
			t.Fatal("unregistered operation obtained target connection")
		}
		staleCheck, staleRequest := publicationCheck, request
		staleCheck.LeaseToken = uuid.New()
		staleRequest.LeaseToken = staleCheck.LeaseToken.String()
		if value, err := svc.AuthorizePublication(ctx, staleCheck, staleRequest); err == nil || value != nil || targetSnapshots != 0 {
			t.Fatal("wrong lease obtained the target connection")
		}
		prepareReceipt, err := svc.AuthorizePublication(ctx, publicationCheck, request)
		if err != nil || prepareReceipt == nil || prepareReceipt.Engine == nil || prepareReceipt.Engine.ConnectionInfo["server"] != "fixture-target-only" ||
			targetSnapshots != 1 || !prepareReceipt.BusinessDeadline.Equal(managementDeadline) {
			t.Fatal("exact preparation failed", err)
		}
		staged, err := svc.ReadPublicationHistory(ctx, publicationCheck, uuid.MustParse(operation))
		if err != nil || staged == nil || staged.ReleasedAt != nil || staged.PreparationDigest != "" ||
			!staged.PrepareAdmittedAt.Equal(prepareReceipt.ObservedAt) || targetSnapshots != 1 {
			t.Fatal("prepare history is missing or claims release", err)
		}

		if value, err := svc.AuthorizePublication(ctx, publicationCheck, request); !errors.Is(err, ErrExecutionAuthorizationConflict) || value != nil || targetSnapshots != 1 {
			t.Fatal("lost preparation response could be replayed", err)
		}
		if value, err := svc.AuthorizePublication(ctx, publicationCheck, release); err == nil || value != nil {
			t.Fatal("release accepted without a trusted prepared receipt")
		}
		facts.Publications[0].PreparationDigest = release.PreparationDigest
		facts.Publications[0].Request.SizeBytes++
		if value, err := svc.AuthorizePublication(ctx, publicationCheck, release); !errors.Is(err, ErrExecutionAuthorizationConflict) || value != nil {
			t.Fatal("changed output bytes released the original operation", err)
		}
		facts.Publications[0].Request.SizeBytes--
		allowManagement = false
		if value, err := svc.AuthorizePublication(ctx, publicationCheck, release); err == nil || value != nil {
			t.Fatal("revoked management scope released the operation")
		}
		allowManagement = true
		type publicationResult struct {
			value *client.DevelopFilePublicationObservation
			err   error
		}
		releases := make(chan publicationResult, 2)
		for i := 0; i < 2; i++ {
			go func() {
				value, err := svc.AuthorizePublication(ctx, publicationCheck, release)
				releases <- publicationResult{value, err}
			}()
		}
		successes := 0
		for i := 0; i < 2; i++ {
			result := <-releases
			if result.err == nil && result.value != nil && result.value.Engine == nil && result.value.PreparationDigest == release.PreparationDigest {
				successes++
			} else if !errors.Is(result.err, ErrExecutionAuthorizationConflict) || result.value != nil {
				t.Fatal("invalid concurrent release result", result.err)
			}
		}
		if successes != 1 || targetSnapshots != 1 {
			t.Fatal("release was not unique or returned another connection", successes)
		}
		operationID := uuid.MustParse(operation)
		isolated := *svc
		isolated.owner = nil
		isolated.prepare = nil
		if history, err := isolated.ReadPublicationHistory(ctx, publicationCheck, uuid.New()); history != nil || !errors.Is(err, ErrExecutionAuthorizationPermissionDenied) {
			t.Fatal("unregistered operation disclosed history", err)
		}
		allowManagement = false
		if a, b, err := svc.Check(ctx, check); err == nil || a != nil || b != nil {
			t.Fatal("running read reused a stale approval scope")
		}
		allowManagement = true
		if err := db.Model(&developFileCreateApproval{}).Where("id=?", persisted.ID).
			Updates(map[string]any{"approved_at": now.Add(-time.Minute), "expires_at": now.Add(-time.Second)}).Error; err != nil {
			t.Fatal(err)
		}
		if a, b, err := svc.Check(ctx, check); err == nil || a != nil || b != nil {
			t.Fatal("expired original approval returned a source connection")
		}
		if err := db.Model(&developFileCreateApproval{}).Where("id=?", persisted.ID).
			Updates(map[string]any{"approved_at": persisted.ApprovedAt, "expires_at": persisted.ExpiresAt}).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := repo.IncrementPrincipalAuthorizationVersion(ctx, persisted.ApproverPrincipalID); err != nil {
			t.Fatal(err)
		}
		if a, b, err := svc.Check(ctx, check); err == nil || a != nil || b != nil {
			t.Fatal("invalidated approver identity returned a source connection")
		}
		if err := db.Model(&ExecutionAuthorization{}).Where("id=?", publicationCheck.AuthorizationID).
			Updates(map[string]any{"revoked_at": gorm.Expr("clock_timestamp()"), "revoked_reason": "test revocation"}).Error; err != nil {
			t.Fatal(err)
		}
		history, historyErr := isolated.ReadPublicationHistory(ctx, publicationCheck, operationID)
		digest, digestErr := client.DevelopFilePublicationRequestDigest(facts.Publications[0].Request)
		if historyErr != nil || digestErr != nil || history == nil || history.ReleasedAt == nil ||
			history.PreparationDigest != release.PreparationDigest || history.RequestDigest != digest ||
			history.ApprovalID != winner.ApprovalID || history.OperationID != operation ||
			history.ScopeDigest != issued.ScopeDigest || history.Attempt != 1 || targetSnapshots != 1 {
			t.Fatal("original release history unavailable after revocation or attempted to obtain a connection", historyErr)
		}
		recoveryCalls := 0
		svc.SetRecoveryEngine(func(_ context.Context, _ *gorm.DB, tenant int64, target execution.DevelopBoundFileTarget) (*commonmodels.Engine, error) {
			recoveryCalls++
			if tenant != publicationCheck.TenantID || !reflect.DeepEqual(target, issued.Scope.Targets[0]) {
				t.Fatal("recovery changed original target")
			}
			tenantID := uint(tenant)
			return &commonmodels.Engine{ID: target.Target.EngineID, TenantID: &tenantID, Version: 2, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonmodels.ConnectionInfo{"server": "recovery-only"}}, nil
		})
		recovered, err := svc.PublicationRecoveryAccess(ctx, publicationCheck, operationID)
		if err != nil || recovered == nil || recovered.History.OperationID != operation ||
			recovered.Engine.ConnectionInfo["server"] != "recovery-only" || recovered.ExpiresAt.Sub(recovered.ObservedAt) > 15*time.Second || recoveryCalls != 1 {
			t.Fatal("revoked original operation not recoverable", err)
		}
		originalSize := facts.Publications[0].Request.SizeBytes
		facts.Publications[0].Request.SizeBytes++
		if value, err := svc.PublicationRecoveryAccess(ctx, publicationCheck, operationID); value != nil || err == nil || recoveryCalls != 1 {
			t.Fatal("retargeted recovery obtained connection")
		}
		facts.Publications[0].Request.SizeBytes = originalSize

	})
	t.Run("wrong owner actor and rejected before issuance", func(t *testing.T) {
		facts, id := newPending(t, false)
		digest, _ := facts.Intent.Digest()
		input := IssueDevelopFileAuthorizationInput{SourceAccessToken: userToken, ExecutionID: id, IntentDigest: digest, Audit: audit}
		original := facts.Actor.PrincipalID
		facts.Actor.PrincipalID = "999999"
		if value, err := svc.Issue(ctx, input); err == nil || value != nil {
			t.Fatal("wrong Owner actor accepted")
		}
		facts.Actor.PrincipalID = original
		facts.AdmissionState = "rejected"
		if value, err := svc.Issue(ctx, input); err == nil || value != nil {
			t.Fatal("rejected unissued execution accepted")
		}
	})
	for _, bound := range []string{"ea", "role", "membership"} {
		t.Run("earlier "+bound+" bounds fixed business deadline", func(t *testing.T) {
			originalUser, originalMember, originalPrincipal, originalToken := user, member, principal, userToken
			defer func() {
				user, member, principal, userToken = originalUser, originalMember, originalPrincipal, originalToken
			}()
			stamp, err := repo.internalTaskDatabaseTime(ctx)
			if err != nil {
				t.Fatal(err)
			}
			cap := stamp.Add(5 * time.Minute)
			var membershipExpiry, roleExpiry *time.Time
			if bound == "role" {
				roleExpiry = &cap
			}
			if bound == "membership" {
				membershipExpiry = &cap
			}
			user = createContextSelectionUser(t, ctx, NewIdentityService(repo, nil), "deadline-"+bound, audit)
			member, err = members.EstablishMembership(ctx, EstablishTenantMembershipInput{TenantID: tenant.ID, PrincipalID: user.PrincipalID, SourceType: TenantMembershipSourceManual, CreatedByPrincipalID: &user.PrincipalID, ExpiresAt: membershipExpiry, Audit: audit})
			if err != nil {
				t.Fatal(err)
			}
			insertRoleAssignment(t, db, user.PrincipalID, "tenant.data_engineer", "tenant", &tenant.ID, nil, nil, stamp.Add(-time.Minute), roleExpiry, "manual")
			principal = Principal{}
			if err := db.First(&principal, user.PrincipalID).Error; err != nil {
				t.Fatal(err)
			}
			selected, err := selection.BeginContextSelection(ctx, BeginContextSelectionInput{PrincipalID: user.PrincipalID, Authentication: SessionAuthentication{Methods: []string{"password"}, AssuranceLevel: AssuranceLevelAAL1, AuthenticatedAt: stamp}, Audit: audit})
			if err != nil || selected.Session == nil {
				t.Fatal("select bounded user", err)
			}
			userToken = selected.Session.AccessToken
			facts, executionID := newPending(t, false)
			facts.Intent.TimeoutSeconds = 3600
			digest, _ := facts.Intent.Digest()
			issued, err := svc.Issue(ctx, IssueDevelopFileAuthorizationInput{SourceAccessToken: userToken, ExecutionID: executionID, IntentDigest: digest, Audit: audit})
			if err != nil {
				t.Fatal("issue bounded user", err)
			}
			id, _ := strconv.ParseInt(issued.Authorization.ID, 10, 64)
			facts.AuthorizationID = issued.Authorization.ID
			facts.BoundScope = issued.Scope.Clone()
			facts.ScopeDigest = issued.ScopeDigest
			facts.AdmissionState = "ready"
			if err := db.Table("common.task_executions").Where("execution_id=?", facts.ExecutionID).Updates(map[string]any{"execution_authorization_id": id, "authorization_expires_at": issued.Authorization.ExpiresAt}).Error; err != nil {
				t.Fatal(err)
			}
			_, lease, err := execution.ClaimPending(ctx, db, execution.PendingIdentity{ExecutionID: facts.ExecutionID, TenantID: int(tenant.ID), Module: "develop", TaskType: "workflow", Source: "develop"}, execution.ClaimOptions{Module: "develop", TaskType: "workflow", WorkerID: "deadline-person-test", LeaseDuration: time.Minute, RequireAuthorization: true}, nil)
			if err != nil || lease == nil {
				t.Fatal(err)
			}
			_, access, err := svc.Check(ctx, CheckDevelopFileInput{ServiceAccessToken: serviceToken, AuthorizationID: id, ExecutionID: executionID, TenantID: tenant.ID, ExpectedAttempt: 1, ScopeDigest: issued.ScopeDigest, LeaseToken: uuid.MustParse(lease.Token), Source: &path, Audit: serviceAudit})
			if bound == "ea" {
				cap = issued.Authorization.ExpiresAt
			}
			if err != nil || access == nil || !access.BusinessDeadline.Equal(cap) || !access.ExpiresAt.Before(cap) {
				t.Fatal("earlier human/EA cap ignored", bound, access, err)
			}
		})
	}
	t.Run("earlier source eligibility is sealed and later renewal cannot extend it", func(t *testing.T) {
		stamp, err := repo.internalTaskDatabaseTime(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cap := stamp.Add(30 * time.Second)
		sourceExpiresAt = &cap
		defer func() { sourceExpiresAt = nil }()
		facts, issued, input := issue(t, false)
		id, _ := strconv.ParseInt(issued.Authorization.ID, 10, 64)
		_, lease, err := execution.ClaimPending(ctx, db, execution.PendingIdentity{ExecutionID: facts.ExecutionID, TenantID: int(tenant.ID), Module: "develop", TaskType: "workflow", Source: "develop"}, execution.ClaimOptions{Module: "develop", TaskType: "workflow", WorkerID: "deadline-cap-test", LeaseDuration: time.Minute, RequireAuthorization: true}, nil)
		if err != nil || lease == nil {
			t.Fatal(err)
		}
		facts.AdmissionState = "ready"
		check := CheckDevelopFileInput{ServiceAccessToken: serviceToken, AuthorizationID: id, ExecutionID: input.ExecutionID, TenantID: tenant.ID, ExpectedAttempt: 1, ScopeDigest: issued.ScopeDigest, LeaseToken: uuid.MustParse(lease.Token), Source: &path, Audit: serviceAudit}
		shortBearer := "addp_at_short_develop_file_deadline_fixture"
		shortFamily := *family
		shortFamily.ID = 0
		shortProtocol := uuid.New()
		shortFamily.ProtocolRequestID = &shortProtocol
		if err := repo.CreateRefreshTokenFamily(ctx, &shortFamily); err != nil {
			t.Fatal(err)
		}
		shortToken := &AccessToken{TokenHash: hashOpaqueToken(shortBearer), FamilyID: shortFamily.ID, ExpiresAt: stamp.Add(5 * time.Second), CreatedAt: stamp}
		if err := repo.CreateAccessToken(ctx, shortToken); err != nil {
			t.Fatal(err)
		}
		check.ServiceAccessToken = shortBearer
		_, first, err := svc.Check(ctx, check)
		if err != nil || first == nil || !first.BusinessDeadline.Equal(cap) || !first.ExpiresAt.Equal(shortToken.ExpiresAt) {
			t.Fatal("source cap not sealed", first, err)
		}
		sourceExpiresAt = nil
		check.ServiceAccessToken = serviceToken
		_, renewed, err := svc.Check(ctx, check)
		if err != nil || renewed == nil || !renewed.BusinessDeadline.Equal(cap) {
			t.Fatal("source renewal extended original deadline", renewed, err)
		}
		shorter := cap.Add(-time.Second)
		sourceExpiresAt = &shorter
		_, narrowed, err := svc.Check(ctx, check)
		if err != nil || narrowed == nil || !narrowed.BusinessDeadline.Equal(cap) || narrowed.ExpiresAt.After(shorter) {
			t.Fatal("current shorter source eligibility ignored", narrowed, err)
		}
		if err := db.Model(&ExecutionAuthorization{}).Where("id=?", id).Updates(map[string]any{"revoked_at": gorm.Expr("clock_timestamp()"), "revoked_reason": "test revocation"}).Error; err != nil {
			t.Fatal("fixed deadline prevented revocation", err)
		}
		if a, b, err := svc.Check(ctx, check); err == nil || a != nil || b != nil {
			t.Fatal("revoked EA accepted")
		}
	})
	t.Run("deadline crossed during audit returns no connection", func(t *testing.T) {
		facts, id := newPending(t, false)
		facts.Intent.TimeoutSeconds = 1
		digest, _ := facts.Intent.Digest()
		issued, err := svc.Issue(ctx, IssueDevelopFileAuthorizationInput{SourceAccessToken: userToken, ExecutionID: id, IntentDigest: digest, Audit: audit})
		if err != nil {
			t.Fatal(err)
		}
		authID, _ := strconv.ParseInt(issued.Authorization.ID, 10, 64)
		facts.AuthorizationID = issued.Authorization.ID
		facts.BoundScope = issued.Scope.Clone()
		facts.ScopeDigest = issued.ScopeDigest
		facts.AdmissionState = "ready"
		if err := db.Table("common.task_executions").Where("execution_id=?", id.String()).Updates(map[string]any{"execution_authorization_id": authID, "authorization_expires_at": issued.Authorization.ExpiresAt}).Error; err != nil {
			t.Fatal(err)
		}
		_, lease, err := execution.ClaimPending(ctx, db, execution.PendingIdentity{ExecutionID: id.String(), TenantID: int(tenant.ID), Module: "develop", TaskType: "workflow", Source: "develop"}, execution.ClaimOptions{Module: "develop", TaskType: "workflow", WorkerID: "develop-file-audit-test", LeaseDuration: time.Minute, RequireAuthorization: true}, nil)
		if err != nil || lease == nil {
			t.Fatal(err)
		}
		const callback = "fixture:develop-file-deadline-after-audit"
		reached := false
		if err := db.Callback().Create().After("gorm:create").Register(callback, func(tx *gorm.DB) {
			if log, ok := tx.Statement.Dest.(*AuditLog); ok && log.EventName == "iam.execution_authorization.consumed" && log.EntityID != nil && *log.EntityID == issued.Authorization.ID {
				reached = tx.Error == nil
				tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Exec("SELECT pg_sleep(GREATEST(EXTRACT(EPOCH FROM (started_at+interval '1 second'-clock_timestamp()))+0.03,0)) FROM common.task_executions WHERE execution_id=?", id.String()).Error)
			}
		}); err != nil {
			t.Fatal(err)
		}
		defer db.Callback().Create().Remove(callback)
		a, b, err := svc.Check(ctx, CheckDevelopFileInput{ServiceAccessToken: serviceToken, AuthorizationID: authID, ExecutionID: id, TenantID: tenant.ID, ExpectedAttempt: 1, ScopeDigest: issued.ScopeDigest, LeaseToken: uuid.MustParse(lease.Token), Source: &path, Audit: serviceAudit})
		if !reached || !errors.Is(err, ErrExecutionAuthorizationUnavailable) || a != nil || b != nil {
			t.Fatal("audit wait admitted expired connection", reached, err)
		}
	})
	t.Run("current service credential revocation", func(t *testing.T) {
		_, issued, input := issue(t, false)
		id, _ := strconv.ParseInt(issued.Authorization.ID, 10, 64)
		stamp, err := repo.internalTaskDatabaseTime(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&AccessToken{}).Where("id=?", serviceCredential.ID).Updates(map[string]any{"revoked_at": stamp}).Error; err != nil {
			t.Fatal(err)
		}
		a, b, err := svc.Check(ctx, CheckDevelopFileInput{ServiceAccessToken: serviceToken, AuthorizationID: id, ExecutionID: input.ExecutionID, TenantID: tenant.ID, ExpectedAttempt: 1, ScopeDigest: issued.ScopeDigest, Audit: serviceAudit})
		if err == nil || a != nil || b != nil {
			t.Fatal("revoked machine credential accepted")
		}
	})
}
