//go:build trino_admission

package engineaccess

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/addp/common/schema"
	systemAuthorization "github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/testsupport"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// The relay has only a loopback socket in the disposable Trino namespace.
// It exercises the actual IAM and source Grant services against their migrated
// PostgreSQL database. The service-only HTTP wrapper and Meta facts are fixtures.
func TestTrinoSourceAuthority(t *testing.T) {
	dsn := os.Getenv("ADDP_TRINO_SYSTEM_TEST_DSN")
	testsupport.RequireDisposablePostgresDSN(t, dsn)
	ctx := t.Context()
	if err := migration.NewRunner(dsn).Run(ctx); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.InitializeCommon(db); err != nil {
		t.Fatal(err)
	}
	identity := iam.NewRepository(db)
	createUser := func(label string) *iam.Principal {
		t.Helper()
		user := &iam.Principal{PrincipalType: iam.PrincipalTypeUser, Status: iam.PrincipalStatusActive, AuthorizationVersion: 1}
		if err := identity.Transaction(ctx, func(tx *iam.Repository) error {
			if err := tx.CreatePrincipal(ctx, user); err != nil {
				return err
			}
			return tx.CreateUser(ctx, &iam.User{ID: user.ID, DisplayName: label})
		}); err != nil {
			t.Fatal(err)
		}
		return user
	}
	admin := createUser("Trino admission administrator")
	tenant, err := iam.NewPlatformTenantService(identity, time.Now).Create(ctx, iam.CreateTenantInput{
		Code: "trino_admission", Name: "Trino admission", InitialAdministratorPrincipalID: admin.ID, ActorPrincipalID: admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	adminMember, err := identity.LockTenantMembership(ctx, tenant.ID, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	admin, err = identity.GetPrincipal(ctx, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	user := createUser("Trino admission reader")
	membership, err := iam.NewTenantMembershipService(identity, time.Now).EstablishMembership(ctx, iam.EstablishTenantMembershipInput{
		TenantID: tenant.ID, PrincipalID: user.ID, SourceType: iam.TenantMembershipSourceManual,
	})
	if err != nil {
		t.Fatal(err)
	}
	roles := iam.NewTenantRoleService(identity, time.Now)
	role, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{TenantID: tenant.ID, RoleKey: "custom.trino_read", Name: "Trino query",
		PermissionKeys: []string{"develop.task.execute", "develop.data_read.execute"}, ActorPrincipalID: admin.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{
		TenantID: tenant.ID, MembershipID: membership.Membership.ID, RoleIDs: []int64{role.ID}, ActorPrincipalID: admin.ID, Reason: "Isolated query fixture",
	}); err != nil {
		t.Fatal(err)
	}
	tokens, err := iam.NewTokenFamilyService(identity, iam.BrowserSessionConfig{AccessTokenTTL: 10 * time.Minute, ResourceTicketOwners: []string{"manager"}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := iam.NewContextSelectionService(identity, tokens)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := selection.BeginContextSelection(ctx, iam.BeginContextSelectionInput{PrincipalID: user.ID,
		Authentication: iam.SessionAuthentication{Methods: []string{"password"}, AssuranceLevel: iam.AssuranceLevelAAL1, AuthenticatedAt: time.Now().UTC().Add(-time.Second)},
	})
	if err != nil {
		t.Fatal(err)
	}
	session := selected.Session
	if selected.Challenge != nil {
		session, err = selection.ConsumeContextSelection(ctx, iam.ConsumeContextSelectionInput{
			SelectionTicket: selected.Challenge.SelectionTicket,
			Choice:          iam.ContextSelectionChoice{Type: iam.ContextTypeTenant, TenantMembershipID: &membership.Membership.ID},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if session == nil {
		t.Fatal("missing isolated tenant session")
	}

	tenantID := uint(tenant.ID)
	engines := []models.Engine{
		{ID: 11, Name: "PostgreSQL proof", EngineType: "postgresql", Version: 2, ConnectionInfo: models.ConnectionInfo{"host": "postgres", "port": 5432, "database": "addp_test", "user": "registration_reader"}},
		{ID: 12, Name: "MySQL proof", EngineType: "mysql", Version: 3, ConnectionInfo: models.ConnectionInfo{"host": "mysql", "port": 3306, "database": "addp_test", "user": "registration_reader"}},
		{ID: 13, Name: "ClickHouse proof", EngineType: "clickhouse", Version: 4, ConnectionInfo: models.ConnectionInfo{"host": "clickhouse", "port": 9000, "database": "default", "user": "default"}},
		{ID: 21, Name: "Trino proof", EngineType: "trino", Version: 1, ConnectionInfo: models.ConnectionInfo{"host": "127.0.0.1", "port": 8443, "protocol": "https"}},
	}
	var scope []iam.ExecutionEngineAccessScope
	for _, engine := range engines {
		engine.TenantID, engine.LifecycleState, engine.ConnectionStatus = &tenantID, "active", "online"
		key, err := json.Marshal(engine.ConnectionInfo)
		if err != nil {
			t.Fatal(err)
		}
		engine.IdentityKey = models.JSONString(key)
		if err := db.Table("system.engines").Create(&engine).Error; err != nil {
			t.Fatal(err)
		}
		scope = append(scope, iam.ExecutionEngineAccessScope{EngineID: int64(engine.ID), Effects: []string{"read"}})
	}
	// The approved endpoint stays at connection version 1 after a capability refresh.
	if err := db.Table("system.engines").Where("id = ? AND tenant_id = ?", 21, tenant.ID).UpdateColumn("version", 2).Error; err != nil {
		t.Fatal(err)
	}
	withdraw, err := roles.CreateRole(ctx, iam.CreateTenantRoleInput{
		TenantID: tenant.ID, RoleKey: "custom.trino_fixture_withdraw", Name: "Withdraw the isolated source Grant",
		PermissionKeys: []string{systemAuthorization.PermissionSystemEngineAccessGrantRevoke}, ActorPrincipalID: admin.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	stepUpUntil := time.Now().UTC().Add(10 * time.Minute)
	if _, err := roles.CreateAssignments(ctx, iam.CreateTenantRoleAssignmentsInput{
		TenantID: tenant.ID, MembershipID: adminMember.ID, RoleIDs: []int64{withdraw.ID},
		ActorPrincipalID: admin.ID, Reason: "Withdraw only the isolated source fixture Grant",
		AssuranceLevel: iam.AssuranceLevelAAL2, StepUpExpiresAt: &stepUpUntil,
	}); err != nil {
		t.Fatal(err)
	}
	admin, err = identity.GetPrincipal(ctx, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{12, 13} {
		if err := db.Create(&Delegation{
			TenantID: tenant.ID, EngineID: id, TenantMembershipID: adminMember.ID, Status: "active", Version: 1,
			GrantedByPrincipalID: admin.ID, GrantedAt: time.Now().UTC().Add(-time.Second), ExpiresAt: time.Now().UTC().Add(10 * time.Minute),
			GrantReason: "Isolated source fixture withdrawal only",
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	executions, err := iam.NewExecutionAuthorizationService(identity)
	if err != nil {
		t.Fatal(err)
	}
	trace := "trino-ordinary-source-admission"
	issued, err := executions.Issue(ctx, iam.IssueExecutionAuthorizationInput{
		SourceAccessToken: session.AccessToken, Audience: execution.AudienceTrino, ExecutionID: uuid.New(),
		Accesses: scope, ExpiresIn: 3 * time.Minute, Audit: iam.AuditMetadata{RequestID: &trace},
	})
	if err != nil {
		t.Fatal(err)
	}
	async, err := executions.Issue(ctx, iam.IssueExecutionAuthorizationInput{
		SourceAccessToken: session.AccessToken, Audience: execution.AudienceTrino, ExecutionID: uuid.New(),
		Accesses: scope, ExpiresIn: 3 * time.Minute, Audit: iam.AuditMetadata{RequestID: &trace},
	})
	if err != nil {
		t.Fatal(err)
	}
	pending := execution.TaskExecution{
		TenantID: int(tenant.ID), ExecutionID: async.ExecutionID.String(), Module: execution.ModuleDevelop,
		TaskType: execution.TaskTypeQuery, Source: execution.ModuleDevelop, Status: execution.ExecutionStatusPending,
		TriggerType: execution.TriggerTypeManual, ActorPrincipalID: &async.ActorPrincipalID,
		ActorTenantMembershipID: &async.TenantMembershipID, IssuedAuthorizationVersion: &async.IssuedAuthorizationVersion,
		ExecutionAuthorizationID: &async.ID, AuthorizationExpiresAt: &async.ExpiresAt,
	}
	if err := db.WithContext(ctx).Create(&pending).Error; err != nil {
		t.Fatal(err)
	}
	_, lease, err := execution.ClaimNext(ctx, db, execution.ClaimOptions{
		Module: execution.ModuleDevelop, TaskType: execution.TaskTypeQuery, Source: execution.ModuleDevelop,
		WorkerID: "trino-admission", LeaseDuration: 2 * time.Minute, RequireAuthorization: true,
	})
	if err != nil || lease == nil || lease.ExecutionID != pending.ExecutionID {
		t.Fatalf("claim Trino execution: %v", err)
	}
	paths := []plugin.EngineCatalogPath{
		plugin.TabularItemPath(11, "schema", "public", "orders"),
		plugin.TabularItemPath(12, "database", "addp_test", "customers"),
		plugin.TabularItemPath(13, "database", "default", "original"),
	}
	repo := NewRepository(db)
	service := NewService(repo, nil).WithAuthorizationFactsReader(testMetaFacts{paths: paths})
	actor := Actor{TenantID: tenant.ID, PrincipalID: admin.ID, MembershipID: adminMember.ID,
		AuthorizationVersion: admin.AuthorizationVersion, TokenExpiresAt: time.Now().Add(10 * time.Minute)}
	grant := func(ctx context.Context, path plugin.EngineCatalogPath) (uuid.UUID, error) {
		bound := testReadBindings(path)[0]
		key := uuid.New()
		row, err := prepareIndependentGrant(CreateIndependentGrantInput{
			Actor: actor, EngineID: int64(path.EngineID), RequestID: key, CatalogPath: path,
			ItemFingerprint: bound.ItemFingerprint, ExpectedBoundaryHash: bound.BoundaryHash,
			RecipientType: "user", RecipientID: user.ID, Action: "read", ExpiryMode: authorization.SharingExpiryUntilRevoked,
			Reason: "Precise Trino source fixture",
		})
		if err != nil {
			return uuid.Nil, err
		}
		return key, repo.insertSourceGrant(ctx, row)
	}
	grants := make(map[int64]uuid.UUID)
	restore := func(ctx context.Context) error {
		for _, path := range paths {
			id := int64(path.EngineID)
			if grants[id] == uuid.Nil {
				key, err := grant(ctx, path)
				if err != nil {
					return err
				}
				grants[id] = key
			}
		}
		return nil
	}
	if err := restore(ctx); err != nil {
		t.Fatal(err)
	}
	var revokeEngine int64 = 12
	expectedReads, err := plugin.NewQueryReadSet(paths...)
	if err != nil {
		t.Fatal(err)
	}
	expectedSources := map[string]client.TrinoCatalogSource{
		"11": {Catalog: "pg_source", EngineType: "postgresql", Host: "postgres", Port: 5432, Database: "addp_test", User: "registration_reader"},
		"13": {Catalog: "ch_source", EngineType: "clickhouse", Host: "clickhouse", Port: 9000, Database: "default", User: "default"},
		"12": {Catalog: "mysql_source", EngineType: "mysql", Host: "mysql", Port: 3306, Database: "addp_test", User: "registration_reader"},
	}
	raw, err := dbbridge.GenerateCapabilities("trino")
	if err != nil {
		t.Fatal(err)
	}
	caps := models.JSONString(raw)
	target := models.EngineRuntimeDescriptor{
		ID: 21, Version: 2, ConnectionVersion: 1, Name: engines[3].Name, EngineType: "trino", Capabilities: &caps,
		LifecycleState: "active", ConnectionStatus: "online",
		RuntimeEndpoint: &models.EngineRuntimeEndpoint{Protocol: "https", Host: "127.0.0.1", Port: 8443},
	}

	// Fixture control and observations are serial. The two routes share exactly
	// the same immutable authorization and the same database-backed Grant state.
	calls, allowed, denied, stale, revokeAt := 0, 0, 0, 0, 0
	handler := http.NewServeMux()
	var mu sync.Mutex
	handler.HandleFunc("GET /api/v1/system/runtime/engine-descriptors/21", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(target)
	})
	handler.HandleFunc("POST /fixture/scenario", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		n, err := strconv.Atoi(r.URL.Query().Get("revoke_at"))
		if err != nil || n < 0 || n > 2 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		id, err := strconv.ParseInt(r.URL.Query().Get("revoke_engine"), 10, 64)
		if err != nil || (id != 12 && id != 13) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		revokeEngine = id
		if err := restore(r.Context()); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		version, err := strconv.Atoi(r.URL.Query().Get("pg_version"))
		if err != nil || (version != 2 && version != 3) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if err := db.WithContext(r.Context()).Table("system.engines").Where("id = ? AND tenant_id = ?", 11, tenant.ID).UpdateColumns(map[string]any{"version": version + 10, "connection_version": version}).Error; err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		calls, allowed, denied, stale, revokeAt = 0, 0, 0, 0, n
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("POST /fixture/complete", func(w http.ResponseWriter, r *http.Request) {
		if err := execution.CompleteWithLease(r.Context(), db, *lease, execution.ExecutionStatusSuccess, nil); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	handler.HandleFunc("GET /fixture/observations", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]int{"calls": calls, "allowed": allowed, "denied": denied, "stale": stale})
	})
	handler.HandleFunc("POST /api/v1/system/engine-access/read-observations/develop-query", func(w http.ResponseWriter, r *http.Request) {
		var request client.DevelopQueryReadRequest
		mu.Lock()
		defer mu.Unlock()
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Validate() != nil ||
			request.EngineID != "21" || request.EngineVersion != "2" ||
			!reflect.DeepEqual(request.ReadSet, expectedReads) || !reflect.DeepEqual(request.TrinoSources, expectedSources) ||
			!reflect.DeepEqual(request.SourceVersions, map[string]string{"11": "2", "12": "3", "13": "4"}) {
			t.Error("expected exact Trino source bound paths and versions")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		calls++
		if calls == revokeAt {
			if _, err := service.RevokeGrant(r.Context(), RevokeGrantInput{
				Actor: actor, EngineID: revokeEngine, RequestID: grants[revokeEngine], Reason: "Withdraw only the selected probe table Grant", Audit: iam.AuditMetadata{RequestID: &trace},
			}); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			delete(grants, revokeEngine)
		}
		result, err := service.CheckDevelopQueryRead(r.Context(), tenant.ID, request)
		if errors.Is(err, commonapi.ErrForbidden) {
			denied++
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if errors.Is(err, client.ErrTrinoSourceBindingStale) {
			stale++
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]string{"error_code": client.TrinoSourceBindingStaleCode})
			return
		}
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		allowed++
		_ = json.NewEncoder(w).Encode(result)
	})
	listener, err := net.Listen("tcp", "127.0.0.1:8445")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	go server.Serve(listener)
	t.Cleanup(func() { _ = server.Close() })
	b, err := json.Marshal(map[string]interface{}{
		"TenantID": tenant.ID, "AuthorizationID": issued.ID, "ExecutionID": issued.ExecutionID.String(), "Credential": session.AccessToken,
		"AsyncAuthorizationID": async.ID, "Lease": lease,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("/state/identity.tmp", b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename("/state/identity.tmp", "/state/identity.json"); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 1000; attempt++ {
		if _, err := os.Stat("/state/done"); err == nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("Develop authority fixture did not finish")
}
