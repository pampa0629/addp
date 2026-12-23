package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	commonauth "github.com/addp/common/authorization"
	applog "github.com/addp/common/logger"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/addp/common/middleware/logging"
	"github.com/addp/common/middleware/requestid"
	"github.com/addp/common/runtimelog"
	secretcipher "github.com/addp/common/secretcipher"
	"github.com/addp/system/internal/iam"
	iamoauth "github.com/addp/system/internal/iam/oauth"
	"github.com/addp/system/internal/middleware"

	"github.com/addp/system/internal/migration"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/addp/system/internal/service"
	"github.com/addp/system/internal/testsupport"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/ory/fosite"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestIAMOAuthClientCredentialsAuthContextAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("ADDP_SYSTEM_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("set ADDP_SYSTEM_POSTGRES_TEST_DSN to a disposable PostgreSQL 15+ database")
	}
	testsupport.RequireDisposablePostgresDSN(t, dsn)
	conn, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	conn.RuntimeParams["search_path"] = "system,public"
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: stdlib.OpenDB(*conn)}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer func() {
			if err := sqlDB.Close(); err != nil {
				t.Error(err)
			}
		}()
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if err := db.WithContext(cleanup).Exec("DROP SCHEMA IF EXISTS system CASCADE").Error; err != nil {
			t.Error("clean OAuth client credentials fixture", err)
			return
		}
		var remaining int64
		if err := db.WithContext(cleanup).Raw("SELECT count(*) FROM pg_namespace WHERE nspname='system'").Scan(&remaining).Error; err != nil || remaining != 0 {
			t.Errorf("OAuth fixture residual=%d error=%v", remaining, err)
		}
	})
	if err := db.Exec(`DROP SCHEMA IF EXISTS system CASCADE`).Error; err != nil {
		t.Fatalf("reset IAM OAuth client credentials test schema: %v", err)
	}
	// Provision, unchanged-secret validation and rotation each process every
	// built-in BCrypt secret. Allow the complete batch under the race detector.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := migration.NewRunner(dsn).Run(ctx); err != nil {
		t.Fatalf("apply IAM migrations: %v", err)
	}

	t.Run("request_audit_single_insert_and_outer_rollback", func(t *testing.T) {
		const hook = "test:observe_request_audit"
		var standalone, transactional int
		if err := db.Callback().Create().Before("gorm:create").Register(hook, func(tx *gorm.DB) {
			if _, ok := tx.Statement.Dest.(*iam.AuditLog); ok {
				if tx.Statement.ConnPool == sqlDB {
					standalone++
				} else {
					transactional++
				}
			}
		}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Callback().Create().Remove(hook) })
		repo := iam.NewRepository(db)
		r := gin.New()
		r.Use(requestid.RequestIDMiddleware(), middleware.LoggerMiddleware(iam.NewAuditWriter(repo)))
		r.POST("/api/v1/system/oauth/token", func(c *gin.Context) { c.AbortWithStatus(http.StatusServiceUnavailable) })
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/system/oauth/token", nil))
		id := rec.Header().Get(requestid.RequestIDHeader)
		if id == "" || rec.Code != http.StatusServiceUnavailable || standalone != 1 {
			t.Fatalf("early rejection status=%d standalone inserts=%d", rec.Code, standalone)
		}
		var event iam.AuditLog
		if err := db.Where("request_id = ?", id).First(&event).Error; err != nil || event.EventName != "oauth.token.failed" || event.HTTPStatus == nil || *event.HTTPStatus != 503 {
			t.Fatalf("expected failed token audit: %v", err)
		}
		event.ID = 0
		rollback := errors.New("abort outer transaction")
		err := repo.Transaction(ctx, func(tx *iam.Repository) error {
			if err := tx.CreateAuditLog(ctx, &event); err != nil {
				return err
			}
			return rollback
		})
		if !errors.Is(err, rollback) || transactional != 1 {
			t.Fatalf("transactional inserts=%d err=%v", transactional, err)
		}
		event.ID = 0
		event.HTTPStatus = nil // invalid partial HTTP metadata
		if err := repo.CreateAuditLog(ctx, &event); err == nil {
			t.Fatal("audit constraint failure not reported")
		}
		var count int64
		if err := db.Model(&iam.AuditLog{}).Where("request_id = ?", id).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("persisted audits=%d err=%v", count, err)
		}
	})

	secrets := testBuiltinServiceClientSecrets("initial")
	const aiClient = "addp-ai-workflow"
	secrets[aiClient] = "workflow-0123456789abcdef0123456789abcdef"
	secrets["addp-prometheus"] = "prometheus-0123456789abcdef0123456789abcdef"
	provisioner, err := iam.NewServiceCredentialProvisioner(iam.NewRepository(db), nil)
	if err != nil {
		t.Fatalf("create service credential provisioner: %v", err)
	}
	if err := provisioner.Apply(ctx, secrets); err != nil {
		t.Fatalf("provision service credentials: %v", err)
	}
	var managerPrincipalID, metaPrincipalID, tenantID, otherTenantID, managerRoleID, metaRoleID int64
	var storedHash string
	if err := db.Raw(`
		SELECT service_principal.id, oauth_client.client_secret_hash
		FROM system.service_principals service_principal
		JOIN system.oauth_clients oauth_client ON oauth_client.service_principal_id = service_principal.id
		WHERE service_principal.name = 'addp-manager'
	`).Row().Scan(&managerPrincipalID, &storedHash); err != nil {
		t.Fatalf("load provisioned manager service client: %v", err)
	}
	if storedHash == secrets["addp-manager"] || bcrypt.CompareHashAndPassword([]byte(storedHash), []byte(secrets["addp-manager"])) != nil {
		t.Fatal("manager service client secret was not stored exclusively as a BCrypt hash")
	}
	if err := db.Raw(`INSERT INTO system.tenants (code, name, status) VALUES ('service-token', 'Service Token', 'active') RETURNING id`).Scan(&tenantID).Error; err != nil {
		t.Fatalf("create service token tenant: %v", err)
	}
	if err := db.Raw(`INSERT INTO system.tenants (code, name, status) VALUES ('service-token-other', 'Service Token Other', 'active') RETURNING id`).Scan(&otherTenantID).Error; err != nil {
		t.Fatalf("create other service token tenant: %v", err)
	}
	if err := db.Exec(`INSERT INTO system.tenant_memberships (tenant_id, principal_id, status, source_type, joined_at, created_by_principal_id) VALUES (?, ?, 'active', 'bootstrap', now(), ?)`, tenantID, managerPrincipalID, managerPrincipalID).Error; err != nil {
		t.Fatalf("create manager runtime membership: %v", err)
	}
	if err := db.Raw(`SELECT id FROM system.roles WHERE tenant_id IS NULL AND role_key = 'tenant.manager_runtime'`).Scan(&managerRoleID).Error; err != nil {
		t.Fatalf("load manager runtime role: %v", err)
	}
	if err := db.Exec(`INSERT INTO system.role_assignments (principal_id, role_id, scope_type, tenant_id, status, valid_from, source_type, grant_reason) VALUES (?, ?, 'tenant', ?, 'active', now(), 'bootstrap', 'test runtime')`, managerPrincipalID, managerRoleID, tenantID).Error; err != nil {
		t.Fatalf("create manager runtime assignment: %v", err)
	}
	if err := db.Raw(`SELECT id FROM system.service_principals WHERE name = 'addp-meta'`).Scan(&metaPrincipalID).Error; err != nil {
		t.Fatalf("load Meta service principal: %v", err)
	}
	if err := db.Raw(`SELECT id FROM system.roles WHERE tenant_id IS NULL AND role_key = 'tenant.meta_runtime'`).Scan(&metaRoleID).Error; err != nil {
		t.Fatalf("load Meta runtime role: %v", err)
	}
	for _, runtimeTenantID := range []int64{tenantID, otherTenantID} {
		if err := db.Exec(`INSERT INTO system.tenant_memberships (tenant_id, principal_id, status, source_type, joined_at, created_by_principal_id) VALUES (?, ?, 'active', 'bootstrap', now(), ?)`, runtimeTenantID, metaPrincipalID, metaPrincipalID).Error; err != nil {
			t.Fatalf("create Meta runtime membership for tenant %d: %v", runtimeTenantID, err)
		}
		if err := db.Exec(`INSERT INTO system.role_assignments (principal_id, role_id, scope_type, tenant_id, status, valid_from, source_type, grant_reason) VALUES (?, ?, 'tenant', ?, 'active', now(), 'bootstrap', 'test runtime')`, metaPrincipalID, metaRoleID, runtimeTenantID).Error; err != nil {
			t.Fatalf("create Meta runtime assignment for tenant %d: %v", runtimeTenantID, err)
		}
	}

	runtime, err := NewIAMRuntime(db, testIAMRuntimeConfig(), testIAMSecurityPolicy())
	if err != nil {
		t.Fatalf("NewIAMRuntime() error = %v", err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	var completion bytes.Buffer
	applog.Init(applog.Options{Writer: &completion})
	t.Cleanup(func() { applog.Init(applog.Options{}) })
	tokenDiagnostics := func(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		for _, line := range bytes.Split(completion.Bytes(), []byte("\n")) {
			var event struct {
				Msg         string `json:"msg"`
				ID          string `json:"request_id"`
				Diagnostics struct {
					Token map[string]any `json:"oauth_issuance"`
				} `json:"diagnostics"`
			}
			entry := runtimelog.Normalize(runtimelog.Options{}, "stdout", line, 1, false)
			if json.Unmarshal([]byte(entry.Message), &event) == nil && event.Msg == "http.request.completed" && event.ID != "" && event.ID == response.Header().Get(requestid.RequestIDHeader) && event.Diagnostics.Token != nil {
				if bytes.Contains(line, []byte(secrets["addp-manager"])) || bytes.Contains(line, []byte("addp-manager")) || bytes.Contains(line, []byte("addp_at_")) || strings.Contains(response.Body.String(), "diagnostics") {
					t.Fatal("token diagnostics boundary violated")
				}
				for key, value := range event.Diagnostics.Token {
					if strings.HasSuffix(key, "_ns") {
						if n, ok := value.(float64); !ok || n < 0 {
							t.Fatalf("invalid captured duration %s", key)
						}
					}
				}
				return event.Diagnostics.Token
			}
		}
		t.Fatal("missing correlated token diagnostics")
		return nil
	}
	router.Use(logging.LoggingMiddleware(), requestid.RequestIDMiddleware(), middleware.LoggerMiddleware(iam.NewAuditWriter(iam.NewRepository(db))), runtime.OAuthFailureAudit)
	router.POST("/api/v1/system/oauth/token", runtime.OAuthHandler.Token)

	t.Run("invalid_client_does_not_begin_issuance", func(t *testing.T) {
		response := performIAMOAuthClientCredentialsRequest(t, router, "invalid-client-secret", tenantID)
		diag := tokenDiagnostics(t, response)
		if response.Code != http.StatusUnauthorized || !strings.Contains(response.Body.String(), "invalid_client") || diag["client_compare_ns"] == nil || diag["transaction_begin_ns"] != nil || diag["audit_persisted"] != true || diag["failed_stage"] != "access_request" {
			t.Fatalf("invalid secret status=%d stage=%q", response.Code, diag["failed_stage"])
		}
	})
	t.Run("canceled_token_rolls_back_and_audits_once", func(t *testing.T) {
		counts := func() [3]int64 {
			var out [3]int64
			if err := db.Raw(`SELECT (SELECT count(*) FROM system.access_tokens),
                (SELECT count(*) FROM system.refresh_token_families),
                (SELECT count(*) FROM system.audit_logs WHERE event_name='oauth.token.issued')`).Row().Scan(&out[0], &out[1], &out[2]); err != nil {
				t.Fatal(err)
			}
			return out
		}
		before := counts()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		const hook = "test:cancel_after_token_insert"
		inserted := false
		if err := db.Callback().Create().After("gorm:create").Register(hook, func(tx *gorm.DB) {
			if _, ok := tx.Statement.Dest.(*iam.AccessToken); ok && tx.Error == nil && tx.RowsAffected == 1 {
				inserted = true
				cancel()
			}
		}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Callback().Create().Remove(hook) })
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			router.ServeHTTP(w, r.WithContext(ctx))
		})
		response := performIAMOAuthClientCredentialsRequest(t, handler, secrets["addp-manager"], tenantID)
		if !inserted || response.Code != http.StatusServiceUnavailable || strings.Contains(response.Body.String(), "access_token") {
			t.Fatalf("inserted=%v status=%d", inserted, response.Code)
		}
		diag := tokenDiagnostics(t, response)
		if diag["request_canceled"] != true || diag["audit_persisted"] != true || diag["failed_stage"] != "lifespan_clock" || diag["failure_audit_ns"] == nil || diag["transaction_rollback_ns"] == nil || diag["transaction_commit_ns"] != nil {
			t.Fatalf("unexpected rollback diagnostics for stage %q, canceled=%t persisted=%t", diag["failed_stage"], diag["request_canceled"], diag["audit_persisted"])
		}
		if after := counts(); after != before {
			t.Fatalf("canceled issue persisted state: %v -> %v", before, after)
		}
		var total, failed int
		if err := db.Raw(`SELECT count(*), count(*) FILTER (WHERE event_name='oauth.token.failed'
            AND http_status=503 AND details->>'grant_type'='client_credentials' AND context_type IS NULL)
            FROM system.audit_logs WHERE request_id=?`, response.Header().Get(requestid.RequestIDHeader)).Row().Scan(&total, &failed); err != nil {
			t.Fatal(err)
		}
		if total != 1 || failed != 1 {
			t.Fatalf("canceled token audits total=%d failed=%d", total, failed)
		}
	})

	t.Run("continuous worker receives only the CDC target connection authority", func(t *testing.T) {
		const worker = "addp-transfer-continuous-worker"
		for _, machine := range []struct{ clientID, role string }{
			{worker, "tenant.transfer_continuous_worker_runtime"}, {"addp-transfer", "tenant.transfer_runtime"},
		} {
			if err := db.Exec(`INSERT INTO system.tenant_memberships
				(tenant_id,principal_id,status,source_type,joined_at,created_by_principal_id)
				SELECT ?,id,'active','bootstrap',now(),id FROM system.service_principals WHERE name=?`, tenantID, machine.clientID).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec(`INSERT INTO system.role_assignments
				(principal_id,role_id,scope_type,tenant_id,status,valid_from,source_type,grant_reason)
				SELECT s.id,r.id,'tenant',?,'active',now(),'bootstrap','test runtime'
				FROM system.service_principals s JOIN system.roles r ON r.role_key=? AND r.tenant_id IS NULL
				WHERE s.name=?`, tenantID, machine.role, machine.clientID).Error; err != nil {
				t.Fatal(err)
			}
		}
		tokenFor := func(name string) string {
			return decodeIAMAccessToken(t, performIAMOAuthClientCredentialsFormRequest(t, router, name, secrets[name],
				url.Values{"tenant_id": {strconv.FormatInt(tenantID, 10)}}))
		}
		workerToken := tokenFor(worker)
		workerActor, err := runtime.AuthContextService.ResolveAccessToken(ctx, workerToken)
		if err != nil || len(workerActor.Authorization.RoleAssignments) != 1 ||
			!slices.Equal(workerActor.Authorization.RoleAssignments[0].Permissions, []string{"system.transfer_cdc_target_connection.read"}) {
			t.Fatalf("unexpected continuous worker authority: %v", err)
		}
		product := SetupRouter(db, testIAMRuntimeConfig(), fixtureRouterRedis(t), service.NewModuleRegistryService(repository.NewModuleRegistryRepository(db)))
		for _, c := range []struct {
			token, path string
			status      int
		}{
			{workerToken, "target-connection", http.StatusServiceUnavailable}, // The test has no external Transfer owner.
			{tokenFor("addp-transfer"), "target-connection", http.StatusForbidden},
			{workerToken, "target-prepare", http.StatusForbidden},
		} {
			request := httptest.NewRequest(http.MethodPost, "/api/v1/system/runtime/cdc-tasks/17/"+c.path,
				strings.NewReader(`{"execution_id":"9d1e190a-283f-4fb2-8373-83741fe2d0e3","claim_proof":"41f9a93f-1616-4eca-9d11-41f414affc16"}`))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer "+c.token)
			w := httptest.NewRecorder()
			product.ServeHTTP(w, request)
			if w.Code != c.status {
				t.Fatalf("%s: status=%d want=%d", c.path, w.Code, c.status)
			}
		}
	})

	observerSecret := "node-138-observer-test-credential-0123456789"
	for attempt := 0; attempt < 2; attempt++ {
		if err := provisioner.ProvisionLogObserver(ctx, "node-138", observerSecret); err != nil {
			t.Fatal(err)
		}
	}
	if err := provisioner.ProvisionLogObserver(ctx, "node-102", observerSecret); err == nil {
		t.Fatal("shared observer secret accepted")
	}
	nodeToken := decodeIAMAccessToken(t, performIAMOAuthPlatformClientCredentialsRequest(t, router, "addp-log-observer-node-138", observerSecret))
	nodeActor, err := runtime.AuthContextService.ResolveAccessToken(ctx, nodeToken)
	if err != nil {
		t.Fatal(err)
	}
	observerRoles := nodeActor.Authorization.RoleAssignments
	if len(observerRoles) != 1 || observerRoles[0].RoleKey != "platform.log_observer_runtime" || len(observerRoles[0].Permissions) != 2 || !slices.Contains(observerRoles[0].Permissions, "system.module_log_source.create") || !slices.Contains(observerRoles[0].Permissions, "monitor.log_observation.create") {
		t.Fatal("node observer permissions differ")
	}
	if err := provisioner.ProvisionLogObserver(ctx, "node-138", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.AuthContextService.ResolveAccessToken(ctx, nodeToken); err == nil {
		t.Fatal("revoked node token accepted")
	}
	publisherSecret := "independent-manager-deployment-secret-0123456789"
	if err := provisioner.ProvisionPublisher(ctx, "addp-manager-publisher", publisherSecret); err != nil {
		t.Fatal(err)
	}
	publisherToken := decodeIAMAccessToken(t, performIAMOAuthPlatformClientCredentialsRequest(t, router, "addp-manager-publisher", publisherSecret))
	publisherContext, err := runtime.AuthContextService.ResolveAccessToken(ctx, publisherToken)
	if err != nil {
		t.Fatal(err)
	}
	assignments := publisherContext.Authorization.RoleAssignments
	if publisherContext.Context.Type != "platform" || len(assignments) != 1 || !slices.Equal(assignments[0].Permissions, []string{"system.module_declaration.publish"}) {
		t.Fatalf("unexpected module publisher authority: %+v", assignments)
	}

	t.Run("publisher and runtime enforce module and operation ownership", func(t *testing.T) {
		productRouter := SetupRouter(db, testIAMRuntimeConfig(), fixtureRouterRedis(t), service.NewModuleRegistryService(repository.NewModuleRegistryRepository(db)))
		runtimeToken := decodeIAMAccessToken(t, performIAMOAuthPlatformClientCredentialsRequest(t, router, "addp-manager", secrets["addp-manager"]))
		for _, c := range []struct{ token, method, path, body string }{
			{runtimeToken, "GET", "/runtime/modules/watch?revision=0&wait_seconds=0", ""},
			{publisherToken, "GET", "/deployment/module_declarations/meta", ""},
			{publisherToken, "POST", "/deployment/module_declarations", `{"module_name":"meta","route_prefix":"/meta"}`},
			{runtimeToken, "GET", "/deployment/module_declarations/manager", ""},
			{runtimeToken, "POST", "/deployment/module_declarations", `{"module_name":"manager","route_prefix":"/manager"}`},
			{publisherToken, "POST", "/runtime/modules", `{}`},
			{publisherToken, "PUT", "/platform/modules/manager", `{"version":1,"enabled":false}`},
		} {
			req := httptest.NewRequest(c.method, "/api/v1/system"+c.path, strings.NewReader(c.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+c.token)
			response := httptest.NewRecorder()
			productRouter.ServeHTTP(response, req)
			if response.Code != http.StatusForbidden {
				t.Fatalf("%s %s: status %d body %s", c.method, c.path, response.Code, response.Body.String())
			}
		}
		gatewayToken := decodeIAMAccessToken(t, performIAMOAuthPlatformClientCredentialsRequest(t, router, "addp-gateway", secrets["addp-gateway"]))
		req := httptest.NewRequest("GET", "/api/v1/system/runtime/modules/watch?revision=0&wait_seconds=0", nil)
		req.Header.Set("Authorization", "Bearer "+gatewayToken)
		response := httptest.NewRecorder()
		productRouter.ServeHTTP(response, req)
		var snapshot struct{ Endpoints []json.RawMessage }
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &snapshot) != nil || snapshot.Endpoints == nil {
			t.Fatalf("Gateway watch: status %d body %s", response.Code, response.Body.String())
		}
	})

	wrongTenantResponse := performIAMOAuthClientCredentialsRequest(t, router, secrets["addp-manager"], otherTenantID)
	if wrongTenantResponse.Code != http.StatusBadRequest {
		t.Fatalf("wrong tenant token status = %d body=%s", wrongTenantResponse.Code, wrongTenantResponse.Body.String())
	}
	tokenResponse := performIAMOAuthClientCredentialsRequest(t, router, secrets["addp-manager"], tenantID)
	diag := tokenDiagnostics(t, tokenResponse)
	if diag["request_canceled"] != false || diag["audit_persisted"] != true || diag["failed_stage"] != nil || diag["failure_audit_ns"] != nil || diag["transaction_rollback_ns"] != nil {
		t.Fatal("unexpected success diagnostics")
	}
	for _, key := range strings.Fields("access_request client_lookup client_compare transaction_begin principal_lock service_eligibility access_response family_lookup issuance_clock family_lock family_insert audit_identity access_insert lifespan_clock transaction_audit transaction_commit") {
		if n, ok := diag[key+"_ns"].(float64); !ok || n < 0 {
			t.Errorf("missing or invalid stage %s", key)
		}
	}
	t.Logf("service token timings (ns) lookup=%.0f compare=%.0f lock=%.0f insert=%.0f audit=%.0f", diag["client_lookup_ns"], diag["client_compare_ns"], diag["principal_lock_ns"], diag["access_insert_ns"], diag["transaction_audit_ns"])
	if tokenResponse.Code != http.StatusOK {
		t.Fatalf("client credentials token status = %d body=%s", tokenResponse.Code, tokenResponse.Body.String())
	}
	var tokenPayload struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		Scope        string `json:"scope"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(tokenResponse.Body.Bytes(), &tokenPayload); err != nil {
		t.Fatalf("decode client credentials token: %v", err)
	}
	if !strings.HasPrefix(tokenPayload.AccessToken, "addp_at_") || tokenPayload.RefreshToken != "" ||
		!strings.EqualFold(tokenPayload.TokenType, "bearer") || tokenPayload.Scope != "addp.api" || tokenPayload.ExpiresIn <= 0 || tokenPayload.ExpiresIn > 300 {
		t.Fatalf("client credentials token payload = %#v", tokenPayload)
	}
	authContext, err := runtime.AuthContextService.ResolveAccessToken(ctx, tokenPayload.AccessToken)
	if err != nil {
		t.Fatalf("resolve service access token: %v", err)
	}
	if authContext.Principal.Type != "service_principal" || authContext.Context.Type != "tenant" ||
		authContext.Context.TenantID == nil || *authContext.Context.TenantID != strconv.FormatInt(tenantID, 10) ||
		authContext.Authentication.AssuranceLevel != "not_applicable" || len(authContext.Authentication.Methods) != 1 || authContext.Authentication.Methods[0] != "service_secret" ||
		authContext.Token.Type != "service_access_token" || authContext.Client.ClientID == nil || *authContext.Client.ClientID != "addp-manager" {
		t.Fatalf("service AuthContext = %#v", authContext)
	}
	if len(authContext.Authorization.RoleAssignments) != 1 || authContext.Authorization.RoleAssignments[0].RoleKey != "tenant.manager_runtime" ||
		!slices.Equal(authContext.Authorization.RoleAssignments[0].Permissions, []string{
			"audit.tenant_event.create",
			"inference.runtime.execute",
			"meta.authorization_facts.read",
			"meta.catalog.read",
			"meta.scan_task.execute",
			"security.protection_projection.read",
			"security.protection_projection.update",
			"system.cleanup_authorization.execute",
			"system.engine.read",
			"system.engine_access_initial_grant.execute",
			"system.engine_catalog.read",
			"system.engine_descriptor.read",
			"system.execution_authorization.execute",
			"system.iceberg_read.create",
			"system.manager_parquet_content.execute",
			"system.manager_pg_read_check.execute",
			"transfer.execution.create",
			"transfer.execution.read",
			"transfer.task.create",
			"transfer.task.execute",
			"transfer.task.read",
		}) {
		t.Fatalf("service authorization = %#v", authContext.Authorization)
	}
	if !commonauth.HasContextPermissions(*authContext, "system.engine_access_initial_grant.execute") {
		t.Fatal("Manager runtime lacks its approved upload initial Grant permission")
	}
	for _, permission := range []string{
		"system.iceberg_read.read",
		"system.engine_access_grant.create",
		"system.engine_access_delegation.create",
		"system.engine_access_fulfillment.create",
		"catalog.sharing_decision.create",
		"manager.data_item.read",
		"manager.content.read",
	} {
		if commonauth.HasContextPermissions(*authContext, permission) {
			t.Fatalf("upload initial Grant permission acquired unrelated authority %q", permission)
		}
	}
	var refreshTokenCount int64
	if err := db.Raw(`SELECT count(*) FROM system.refresh_tokens refresh_token JOIN system.refresh_token_families family ON family.id = refresh_token.family_id WHERE family.principal_id = ? AND family.client_id = 'addp-manager'`, managerPrincipalID).Scan(&refreshTokenCount).Error; err != nil {
		t.Fatalf("count service refresh tokens: %v", err)
	}
	if refreshTokenCount != 0 {
		t.Fatalf("service refresh token count = %d, want 0", refreshTokenCount)
	}
	var tokenAuditCount int64
	if err := db.Raw(`
		SELECT count(*) FROM system.audit_logs
		WHERE event_name = 'oauth.token.issued'
		  AND principal_id = ?
		  AND context_type = 'tenant'
		  AND tenant_id = ?
		  AND details->>'client_id' = 'addp-manager'
		  AND details->>'grant_type' = 'client_credentials'
		  AND details->>'scope' = 'addp.api'
	`, managerPrincipalID, tenantID).Scan(&tokenAuditCount).Error; err != nil {
		t.Fatalf("count service token audit: %v", err)
	}
	if tokenAuditCount != 1 {
		t.Fatalf("service token audit count = %d, want 1", tokenAuditCount)
	}
	assertServiceEngineReadBoundariesAgainstPostgres(t, db, runtime, router, secrets, tenantID, otherTenantID)
	exerciseSystemBasisCredential(t, ctx, db, runtime, router, secrets, tenantID)

	platformTokenResponse := performIAMOAuthPlatformClientCredentialsRequest(t, router, "addp-meta", secrets["addp-meta"])
	if platformTokenResponse.Code != http.StatusOK {
		t.Fatalf("platform client credentials token status = %d body=%s", platformTokenResponse.Code, platformTokenResponse.Body.String())
	}
	var platformTokenPayload struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(platformTokenResponse.Body.Bytes(), &platformTokenPayload); err != nil {
		t.Fatalf("decode platform client credentials token: %v", err)
	}
	platformAuthContext, err := runtime.AuthContextService.ResolveAccessToken(ctx, platformTokenPayload.AccessToken)
	if err != nil {
		t.Fatalf("resolve platform service access token: %v", err)
	}
	if platformAuthContext.Principal.Type != "service_principal" || platformAuthContext.Context.Type != "platform" ||
		platformAuthContext.Context.TenantID != nil || platformAuthContext.Context.TenantMembershipID != nil ||
		len(platformAuthContext.Authorization.RoleAssignments) != 1 ||
		platformAuthContext.Authorization.RoleAssignments[0].RoleKey != "platform.meta_runtime" {
		t.Fatalf("platform service AuthContext = %#v", platformAuthContext)
	}
	if response := performIAMOAuthClientCredentialsFormRequest(t, router, "addp-meta", secrets["addp-meta"], url.Values{
		"context_type": {"platform"},
		"tenant_id":    {strconv.FormatInt(tenantID, 10)},
	}); response.Code != http.StatusBadRequest {
		t.Fatalf("ambiguous service context status = %d body=%s", response.Code, response.Body.String())
	}

	aiToken := decodeIAMAccessToken(t, performIAMOAuthPlatformClientCredentialsRequest(t, router, aiClient, secrets[aiClient]))
	aiActor, err := runtime.AuthContextService.ResolveAccessToken(ctx, aiToken)
	if err != nil || aiActor.Context.Type != "platform" || len(aiActor.Authorization.RoleAssignments) != 1 ||
		!slices.Equal(aiActor.Authorization.RoleAssignments[0].Permissions, []string{"system.runtime_registry.update"}) {
		t.Fatalf("unexpected AI Workflow authority: %v", err)
	}
	if response := performIAMOAuthClientCredentialsFormRequest(t, router, aiClient, secrets[aiClient], url.Values{"tenant_id": {strconv.FormatInt(tenantID, 10)}}); response.Code == http.StatusOK {
		t.Fatal("AI Workflow obtained a tenant token")
	}

	for _, machine := range []struct {
		clientID, role string
		permissions    []string
	}{
		{aiClient, "tenant.ai_workflow_runtime", []string{"inference.oriented_detection.execute", "inference.prompt_segment.execute", "inference.semantic_segment.execute"}},
		{"addp-inference", "tenant.inference_runtime", []string{"develop.detection_execution.read", "develop.prompt_execution.read", "develop.semantic_execution.read"}},
	} {
		if err := db.Exec(`INSERT INTO system.tenant_memberships
				(tenant_id,principal_id,status,source_type,joined_at,created_by_principal_id)
				SELECT ?,id,'active','bootstrap',now(),id FROM system.service_principals WHERE name=?`, tenantID, machine.clientID).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(`INSERT INTO system.role_assignments
				(principal_id,role_id,scope_type,tenant_id,status,valid_from,source_type,grant_reason)
				SELECT s.id,r.id,'tenant',?,'active',now(),'bootstrap','test runtime'
				FROM system.service_principals s JOIN system.roles r ON r.role_key=? AND r.tenant_id IS NULL
				WHERE s.name=?`, tenantID, machine.role, machine.clientID).Error; err != nil {
			t.Fatal(err)
		}
		token := decodeIAMAccessToken(t, performIAMOAuthClientCredentialsFormRequest(t, router, machine.clientID, secrets[machine.clientID], url.Values{"tenant_id": {strconv.FormatInt(tenantID, 10)}}))
		actor, err := runtime.AuthContextService.ResolveAccessToken(ctx, token)
		if err != nil || actor.Context.Type != "tenant" || len(actor.Authorization.RoleAssignments) != 1 || !slices.Equal(actor.Authorization.RoleAssignments[0].Permissions, machine.permissions) {
			t.Fatalf("unexpected tenant authority for %s: %v", machine.clientID, err)
		}
		if r := performIAMOAuthClientCredentialsFormRequest(t, router, machine.clientID, secrets[machine.clientID], url.Values{"tenant_id": {strconv.FormatInt(otherTenantID, 10)}}); r.Code == http.StatusOK {
			t.Fatalf("unbound tenant accepted %s", machine.clientID)
		}
	}

	prometheusResponse := performIAMOAuthPlatformClientCredentialsRequest(t, router, "addp-prometheus", secrets["addp-prometheus"])
	if prometheusResponse.Code != http.StatusOK {
		t.Fatalf("Prometheus platform grant status=%d body=%s", prometheusResponse.Code, prometheusResponse.Body.String())
	}
	var prometheusToken struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(prometheusResponse.Body.Bytes(), &prometheusToken); err != nil || prometheusToken.AccessToken == "" {
		t.Fatalf("Prometheus token: %v", err)
	}
	prometheusContext, err := runtime.AuthContextService.ResolveAccessToken(ctx, prometheusToken.AccessToken)
	if err != nil {
		t.Fatalf("Prometheus AuthContext: %v", err)
	}
	if prometheusContext.Context.Type != "platform" || prometheusContext.Principal.Type != "service_principal" || prometheusContext.Token.Type != "service_access_token" || prometheusContext.Delegation != nil || len(prometheusContext.Authorization.RoleAssignments) != 1 || !slices.Equal(prometheusContext.Authorization.RoleAssignments[0].Permissions, []string{"monitor.metrics_discovery.read"}) {
		t.Fatalf("Prometheus context=%#v", prometheusContext)
	}
	tenantPrometheus := performIAMOAuthClientCredentialsFormRequest(t, router, "addp-prometheus", secrets["addp-prometheus"], url.Values{"tenant_id": {strconv.FormatInt(tenantID, 10)}})
	if tenantPrometheus.Code == http.StatusOK {
		t.Fatal("Prometheus obtained Tenant credential")
	}

	if os.Getenv("ADDP_REDIS_CORE_REQUIRED") == "1" {
		t.Run("Redis core outage preserves Token and grant facts", func(t *testing.T) {
			testSystemRedisBoundaryAgainstPostgres(t, db, runtime, secrets["addp-manager"], tenantID)
		})
	}

	rotatedSecrets := testBuiltinServiceClientSecrets("rotated")
	if err := provisioner.Apply(ctx, rotatedSecrets); err != nil {
		t.Fatalf("rotate service credentials: %v", err)
	}
	if _, err := runtime.AuthContextService.ResolveAccessToken(ctx, aiToken); err == nil {
		t.Fatal("AI Workflow token remained valid after credential removal")
	}
	if _, err := runtime.AuthContextService.ResolveAccessToken(ctx, prometheusToken.AccessToken); err == nil {
		t.Fatal("Prometheus token remained valid after optional credential removal")
	}
	if _, err := runtime.AuthContextService.ResolveAccessToken(ctx, tokenPayload.AccessToken); err == nil {
		t.Fatal("service token remained valid after credential rotation")
	}
	if response := performIAMOAuthClientCredentialsRequest(t, router, secrets["addp-manager"], tenantID); response.Code != http.StatusUnauthorized {
		t.Fatalf("old service secret status = %d body=%s", response.Code, response.Body.String())
	}
	if err := db.Exec(`UPDATE system.principals SET status = 'suspended' WHERE id = ?`, managerPrincipalID).Error; err != nil {
		t.Fatalf("suspend manager service principal: %v", err)
	}
	if response := performIAMOAuthClientCredentialsRequest(t, router, rotatedSecrets["addp-manager"], tenantID); response.Code != http.StatusBadRequest {
		t.Fatalf("suspended service principal token status = %d body=%s", response.Code, response.Body.String())
	}
	// Disabling log collection revokes only its optional service credential.
	var observerPrincipalID, observerVersion int64
	if err := db.Raw(`SELECT s.id,p.authorization_version FROM system.service_principals s JOIN system.principals p ON p.id=s.id WHERE s.name='addp-log-observer'`).Row().Scan(&observerPrincipalID, &observerVersion); err != nil {
		t.Fatal(err)
	}
	rotatedSecrets["addp-log-observer"] = ""
	if err := provisioner.Apply(ctx, rotatedSecrets); err != nil {
		t.Fatal(err)
	}
	var observerStatus, metaStatus string
	var revokedVersion int64
	if err := db.Raw(`SELECT c.status,p.authorization_version FROM system.oauth_clients c JOIN system.principals p ON p.id=c.service_principal_id WHERE c.client_id='addp-log-observer'`).Row().Scan(&observerStatus, &revokedVersion); err != nil {
		t.Fatal(err)
	}
	if err := db.Raw(`SELECT status FROM system.oauth_clients WHERE client_id='addp-meta'`).Row().Scan(&metaStatus); err != nil {
		t.Fatal(err)
	}
	if observerStatus != "disabled" || revokedVersion <= observerVersion || metaStatus != "active" {
		t.Fatalf("observer=%s version=%d/%d business=%s", observerStatus, revokedVersion, observerVersion, metaStatus)
	}
	assertServiceGrantSerialization(t, db, tenantID, metaPrincipalID)
	assertServiceTokenDatabaseClockAgainstPostgres(t, db, router, rotatedSecrets["addp-meta"], tenantID)
}

// A concurrent tenant mutation must not change the principal version between
// loading the grant and creating its token family. Probe from a second session.
func assertServiceGrantSerialization(t *testing.T, db *gorm.DB, tenantID, principalID int64) {
	t.Helper()
	storage, err := iamoauth.NewStorage(db, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client, err := storage.GetClient(t.Context(), "addp-meta")
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"tenant", "platform"} {
		t.Run("serialize_service_grant_"+scope, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			tx, err := storage.BeginTX(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer storage.Rollback(tx)
			request := &fosite.AccessRequest{GrantTypes: fosite.Arguments{"client_credentials"}, Request: fosite.Request{
				Client: client, Session: iamoauth.NewIAMSession(), RequestedScope: fosite.Arguments{"addp.api"}, RequestedAudience: fosite.Arguments{"addp.api"},
			}}
			kind, id := "platform", ""
			if scope == "tenant" {
				kind, id = "", strconv.FormatInt(tenantID, 10)
			}
			if err := storage.PopulateServiceCredentialSession(tx, request, kind, id); err != nil {
				t.Fatal(err)
			}
			err = db.WithContext(ctx).Exec("SELECT id FROM system.principals WHERE id = ? FOR UPDATE NOWAIT", principalID).Error
			var lockErr *pgconn.PgError
			if !errors.As(err, &lockErr) || lockErr.Code != "55P03" {
				t.Fatalf("expected competing principal writer to encounter lock_not_available, got %v", err)
			}
		})
	}
}

// Shift only this test connection's explicit clock projections. The host and
// shared PostgreSQL clocks remain untouched.
func assertServiceTokenDatabaseClockAgainstPostgres(t *testing.T, db *gorm.DB, router http.Handler, secret string, tenantID int64) {
	t.Helper()
	for _, test := range []struct {
		name           string
		issuedOffset   int
		responseOffset int
		status         int
	}{
		{"database_ahead", 600, 600, http.StatusOK},
		{"database_behind", -60, -60, http.StatusOK},
		{"issuance_takes_time", 0, 30, http.StatusOK},
		{"less_than_one_second", 0, 299, http.StatusServiceUnavailable},
		{"issuance_expired", 0, 301, http.StatusServiceUnavailable},
		{"clock_moved_backwards", 0, -10, http.StatusServiceUnavailable},
	} {
		for _, contextType := range []string{"platform", "tenant"} {
			t.Run(test.name+"/"+contextType, func(t *testing.T) {
				counts := func() [3]int64 {
					var values [3]int64
					for i, table := range []string{"system.access_tokens", "system.refresh_token_families", "system.audit_logs"} {
						query := db.Table(table)
						if i == 2 {
							query = query.Where("event_name = ?", "oauth.token.issued")
						}
						if err := query.Count(&values[i]).Error; err != nil {
							t.Fatal(err)
						}
					}
					return values
				}
				before := counts()
				const callback = "test:service_token_database_clock"
				if err := db.Callback().Row().Before("gorm:row").Register(callback, func(query *gorm.DB) {
					sql := query.Statement.SQL.String()
					sql = strings.ReplaceAll(sql, "transaction_timestamp()", fmt.Sprintf("(transaction_timestamp() + interval '%d seconds')", test.issuedOffset))
					sql = strings.ReplaceAll(sql, "clock_timestamp()", fmt.Sprintf("(clock_timestamp() + interval '%d seconds')", test.responseOffset))
					query.Statement.SQL.Reset()
					query.Statement.SQL.WriteString(sql)
				}); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Callback().Row().Remove(callback) })
				form := url.Values{"context_type": {"platform"}}
				if contextType == "tenant" {
					form = url.Values{"tenant_id": {strconv.FormatInt(tenantID, 10)}}
				}
				response := performIAMOAuthClientCredentialsFormRequest(t, router, "addp-meta", secret, form)
				var payload struct {
					ExpiresIn int64  `json:"expires_in"`
					Error     string `json:"error"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
					t.Fatal(err)
				}
				if response.Code != test.status {
					t.Fatalf("status=%d, want %d; expires_in=%d error=%s", response.Code, test.status, payload.ExpiresIn, payload.Error)
				}
				if test.status == http.StatusOK {
					maximum := int64(300 - (test.responseOffset - test.issuedOffset))
					if payload.ExpiresIn < maximum-10 || payload.ExpiresIn > maximum {
						t.Fatalf("expires_in=%d, want database-relative lifetime in [%d,%d]", payload.ExpiresIn, maximum-10, maximum)
					}
				} else {
					if payload.Error != "temporarily_unavailable" {
						t.Fatalf("error=%s", payload.Error)
					}
					if after := counts(); after != before {
						t.Fatalf("failed issuance changed token/family/success-audit counts: before=%v after=%v", before, after)
					}
				}
			})
		}
	}
}

func assertServiceEngineReadBoundariesAgainstPostgres(
	t *testing.T,
	db *gorm.DB,
	runtime *IAMRuntime,
	oauthRouter *gin.Engine,
	secrets map[string]string,
	tenantID, otherTenantID int64,
) {
	t.Helper()
	if err := db.Exec(`SET search_path TO system`).Error; err != nil {
		t.Fatalf("set System search_path: %v", err)
	}
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatalf("migrate engine table for contract test: %v", err)
	}
	encryptionKey := []byte("0123456789abcdef0123456789abcdef")
	encryptedPassword, err := secretcipher.Encrypt("meta-plain-password", encryptionKey)
	if err != nil {
		t.Fatalf("encrypt engine password: %v", err)
	}
	engineTenantID := uint(tenantID)
	engine := &models.Engine{
		TenantID: &engineTenantID, Name: "Meta PostgreSQL", EngineType: "postgresql",
		EngineOrigin: "general", LifecycleState: models.EngineLifecycleActive,
		ConnectionInfo: models.ConnectionInfo{
			"host": "postgres.internal", "port": float64(5432), "password": encryptedPassword,
		},
	}
	engineRepository := repository.NewEngineRepository(db)
	if err := engineRepository.Create(engine); err != nil {
		t.Fatalf("create encrypted engine: %v", err)
	}
	engineHandler := NewEngineHandler(service.NewEngineService(engineRepository, encryptionKey, nil))
	routes := oauthRouter.Group("/api/v1/system")
	if err := RegisterIAMMigratedBusinessRoutes(routes, runtime, engineHandler, &APIConsumerHandler{}, NewCleanupHandler(nil)); err != nil {
		t.Fatal(err)
	}
	descriptorRuntime := *runtime
	descriptorRuntime.ExecutionAuthorizationHandler = &IAMExecutionAuthorizationHandler{}
	descriptorRuntime.TaskAuthorizationSubjectHandler = &IAMTaskAuthorizationSubjectHandler{}
	if err := RegisterIAMServiceRuntimeRoutes(routes, &descriptorRuntime, NewModuleRegistryHandler(nil, nil), NewTaskProviderHandler(nil), engineHandler); err != nil {
		t.Fatal(err)
	}

	for client, role := range map[string]string{"addp-quality": "tenant.quality_runtime", "addp-spark": "tenant.spark_runtime"} {
		if err := db.Exec(`INSERT INTO system.tenant_memberships (tenant_id, principal_id, status, source_type, joined_at)
		SELECT ?, id, 'active', 'bootstrap', now() FROM system.service_principals WHERE name=?`, tenantID, client).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(`INSERT INTO system.role_assignments (principal_id, role_id, scope_type, tenant_id, status, valid_from, source_type)
		SELECT s.id, r.id, 'tenant', ?, 'active', now(), 'bootstrap' FROM system.service_principals s CROSS JOIN system.roles r
		WHERE s.name=? AND r.tenant_id IS NULL AND r.role_key=?`, tenantID, client, role).Error; err != nil {
			t.Fatal(err)
		}
		tenantServiceToken := performIAMOAuthClientCredentialsFormRequest(t, oauthRouter, client, secrets[client], url.Values{
			"tenant_id": {strconv.FormatInt(tenantID, 10)},
		})
		if tenantServiceToken.Code != http.StatusOK {
			t.Fatalf("%s tenant token status = %d", client, tenantServiceToken.Code)
		}
		headers := map[string]string{"Authorization": "Bearer " + decodeIAMAccessToken(t, tenantServiceToken)}
		if client == "addp-quality" {
			for _, path := range []string{"/runtime/engine-descriptors", fmt.Sprintf("/runtime/engine-descriptors/%d", engine.ID)} {
				res := performIAMJSONRequest(t, oauthRouter, http.MethodGet, "/api/v1/system"+path, nil, headers)
				if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), engine.Name) || strings.Contains(res.Body.String(), "connection_info") {
					t.Fatalf("Quality descriptor %s: status=%d or unexpected descriptor fields", path, res.Code)
				}
			}
		}
		detailResponse := performIAMJSONRequest(t, oauthRouter, http.MethodGet, fmt.Sprintf("/api/v1/system/engines/%d", engine.ID), nil, headers)
		if detailResponse.Code != http.StatusForbidden {
			t.Fatalf("%s general engine detail status = %d, want 403", client, detailResponse.Code)
		}

	}

	tenantToken := performIAMOAuthClientCredentialsFormRequest(t, oauthRouter, "addp-meta", secrets["addp-meta"], url.Values{
		"tenant_id": {strconv.FormatInt(tenantID, 10)},
	})
	if tenantToken.Code != http.StatusOK {
		t.Fatalf("Meta tenant token status = %d body=%s", tenantToken.Code, tenantToken.Body.String())
	}
	accessToken := decodeIAMAccessToken(t, tenantToken)
	response := performIAMJSONRequest(
		t,
		oauthRouter,
		http.MethodGet,
		fmt.Sprintf("/api/v1/system/engines/%d", engine.ID),
		nil,
		map[string]string{"Authorization": "Bearer " + accessToken},
	)
	if response.Code != http.StatusOK {
		t.Fatalf("Meta engine detail status = %d body=%s", response.Code, response.Body.String())
	}
	var detail struct {
		ConnectionInfo map[string]interface{} `json:"connection_info"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode Meta engine detail: %v", err)
	}
	if detail.ConnectionInfo["password"] != "meta-plain-password" {
		t.Fatalf("Meta engine password = %#v, want decrypted connection detail", detail.ConnectionInfo["password"])
	}

	otherTenantToken := performIAMOAuthClientCredentialsFormRequest(t, oauthRouter, "addp-meta", secrets["addp-meta"], url.Values{
		"tenant_id": {strconv.FormatInt(otherTenantID, 10)},
	})
	if otherTenantToken.Code != http.StatusOK {
		t.Fatalf("other Tenant Meta token status = %d body=%s", otherTenantToken.Code, otherTenantToken.Body.String())
	}
	crossTenant := performIAMJSONRequest(
		t,
		oauthRouter,
		http.MethodGet,
		fmt.Sprintf("/api/v1/system/engines/%d", engine.ID),
		nil,
		map[string]string{"Authorization": "Bearer " + decodeIAMAccessToken(t, otherTenantToken)},
	)
	if crossTenant.Code != http.StatusForbidden {
		t.Fatalf("cross-tenant engine detail status = %d, want 403, body=%s", crossTenant.Code, crossTenant.Body.String())
	}

	userContext := testIAMActorContext("tenant")
	formattedTenantID := strconv.FormatInt(tenantID, 10)
	userContext.Context.TenantID = &formattedTenantID
	userRouter := gin.New()
	userRouter.Use(func(c *gin.Context) {
		if err := sharedauth.SetAuthContextForGin(c, userContext); err != nil {
			t.Fatal(err)
		}
		c.Next()
	})
	userRouter.GET("/engines/:id", engineHandler.GetByID)
	userResponse := performIAMJSONRequest(t, userRouter, http.MethodGet, fmt.Sprintf("/engines/%d", engine.ID), nil, nil)
	if userResponse.Code != http.StatusOK {
		t.Fatalf("user engine detail status = %d body=%s", userResponse.Code, userResponse.Body.String())
	}
	if err := json.Unmarshal(userResponse.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode user engine detail: %v", err)
	}
	if detail.ConnectionInfo["password"] == "meta-plain-password" || detail.ConnectionInfo["password"] == encryptedPassword {
		t.Fatalf("user engine detail leaked password: %#v", detail.ConnectionInfo["password"])
	}
}

func decodeIAMAccessToken(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var payload struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode access token: %v", err)
	}
	return payload.AccessToken
}

func performIAMOAuthClientCredentialsRequest(t *testing.T, router http.Handler, secret string, tenantID int64) *httptest.ResponseRecorder {
	t.Helper()
	return performIAMOAuthClientCredentialsFormRequest(t, router, "addp-manager", secret, url.Values{
		"tenant_id": {strconv.FormatInt(tenantID, 10)},
	})
}

func performIAMOAuthPlatformClientCredentialsRequest(t *testing.T, router http.Handler, clientID, secret string) *httptest.ResponseRecorder {
	t.Helper()
	return performIAMOAuthClientCredentialsFormRequest(t, router, clientID, secret, url.Values{
		"context_type": {"platform"},
	})
}

func performIAMOAuthClientCredentialsFormRequest(t *testing.T, router http.Handler, clientID, secret string, contextForm url.Values) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{
		"grant_type": {"client_credentials"},
		"scope":      {"addp.api"},
		"audience":   {"addp.api"},
	}
	for key, values := range contextForm {
		form[key] = append([]string(nil), values...)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/system/oauth/token", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.SetBasicAuth(clientID, secret)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func testBuiltinServiceClientSecrets(prefix string) map[string]string {
	return map[string]string{
		"addp-system":                     "",
		"addp-jupyter":                    "",
		"addp-supermap":                   "",
		"addp-agent":                      prefix + "-agent-0123456789abcdef0123456789abcdef",
		"addp-asset":                      prefix + "-asset-0123456789abcdef0123456789abcdef",
		"addp-catalog":                    prefix + "-catalog-0123456789abcdef0123456789abcdef",
		"addp-workbench":                  prefix + "-workbench-0123456789abcdef0123456789abcdef",
		"addp-copilot":                    prefix + "-copilot-0123456789abcdef0123456789abcdef",
		"addp-ontology":                   prefix + "-ontology-0123456789abcdef0123456789abcdef",
		"addp-develop":                    prefix + "-develop-0123456789abcdef0123456789abcdef",
		"addp-ai-workflow":                "",
		"addp-knowledge":                  "",
		"addp-document":                   prefix + "-document-0123456789abcdef0123456789abcdef",
		"addp-duckdb":                     prefix + "-duckdb-0123456789abcdef0123456789abcdef",
		"addp-gateway":                    prefix + "-gateway-0123456789abcdef0123456789abcdef",
		"addp-graph":                      prefix + "-graph-0123456789abcdef0123456789abcdef",
		"addp-geopython":                  prefix + "-geopython-0123456789abcdef0123456789abcdef",
		"addp-manager":                    prefix + "-manager-0123456789abcdef0123456789abcdef",
		"addp-inference":                  prefix + "-inference-0123456789abcdef0123456789abcdef",
		"addp-meta":                       prefix + "-meta-0123456789abcdef0123456789abcdef",
		"addp-model":                      prefix + "-model-0123456789abcdef0123456789abcdef",
		"addp-model3d":                    prefix + "-model3d-0123456789abcdef0123456789abcdef",
		"addp-monitor":                    prefix + "-monitor-0123456789abcdef0123456789abcdef",
		"addp-prometheus":                 "",
		"addp-log-observer":               prefix + "-log-observer-0123456789abcdef0123456789",
		"addp-orchestrator":               prefix + "-orchestrator-0123456789abcdef0123456789abcdef",
		"addp-portal":                     prefix + "-portal-0123456789abcdef0123456789abcdef",
		"addp-quality":                    prefix + "-quality-0123456789abcdef0123456789abcdef",
		"addp-security":                   prefix + "-security-0123456789abcdef0123456789abcdef",
		"addp-pointcloud":                 prefix + "-pointcloud-0123456789abcdef0123456789abcdef",
		"addp-service":                    prefix + "-service-0123456789abcdef0123456789abcdef",
		"addp-standard":                   prefix + "-standard-0123456789abcdef0123456789abcdef",
		"addp-spark":                      prefix + "-spark-0123456789abcdef0123456789abcdef",
		"addp-transfer":                   prefix + "-transfer-0123456789abcdef0123456789abcdef",
		"addp-transfer-continuous-worker": prefix + "-cdc-worker-0123456789abcdef0123456789",
	}
}

func TestIAMOAuthHandlerDeviceTokenRevocationAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("ADDP_SYSTEM_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("set ADDP_SYSTEM_POSTGRES_TEST_DSN to a disposable PostgreSQL 15+ database")
	}
	testsupport.RequireDisposablePostgresDSN(t, dsn)
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`DROP SCHEMA IF EXISTS system CASCADE`).Error; err != nil {
		t.Fatalf("reset IAM OAuth handler test schema: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := migration.NewRunner(dsn).Run(ctx); err != nil {
		t.Fatalf("apply IAM migrations: %v", err)
	}

	runtime, err := NewIAMRuntime(db, testIAMRuntimeConfig(), testIAMSecurityPolicy())
	if err != nil {
		t.Fatalf("NewIAMRuntime() error = %v", err)
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(runtime.OAuthFailureAudit)
	router.POST("/api/v1/system/oauth/device/code", runtime.OAuthHandler.DeviceCode)
	router.POST("/api/v1/system/oauth/token", runtime.OAuthHandler.Token)
	router.POST("/api/v1/system/oauth/revoke", runtime.OAuthHandler.Revoke)

	invalidDeviceResponse := performIAMOAuthFormRequest(t, router, "/api/v1/system/oauth/device/code", url.Values{
		"client_id": []string{"addp-cli"},
		"scope":     []string{"addp.api"},
	})
	if invalidDeviceResponse.Code != http.StatusBadRequest {
		t.Fatalf("invalid device code status = %d body=%s", invalidDeviceResponse.Code, invalidDeviceResponse.Body.String())
	}

	deviceResponse := performIAMOAuthFormRequest(t, router, "/api/v1/system/oauth/device/code", url.Values{
		"client_id": []string{"addp-cli"},
		"scope":     []string{"addp.api"},
		"audience":  []string{"addp.api"},
	})
	if deviceResponse.Code != http.StatusOK {
		t.Fatalf("device code status = %d body=%s", deviceResponse.Code, deviceResponse.Body.String())
	}
	var devicePayload struct {
		DeviceCode string `json:"device_code"`
		UserCode   string `json:"user_code"`
	}
	decodeIAMResponse(t, deviceResponse, &devicePayload)
	if !strings.HasPrefix(devicePayload.DeviceCode, "addp_dc_") || devicePayload.UserCode == "" {
		t.Fatalf("device response = %#v", devicePayload)
	}

	principalID, tenantID, membershipID, authorizationVersion := seedIAMOAuthHandlerIdentity(t, db)
	authContext := iamOAuthHandlerAuthContext(
		principalID,
		tenantID,
		membershipID,
		authorizationVersion,
	)
	if err := runtime.ConsentBridge.DecideDeviceAuthorization(ctx, iamoauth.DeviceAuthorizationDecisionInput{
		UserCode:    devicePayload.UserCode,
		Approve:     true,
		AuthContext: authContext,
		Audit:       iam.AuditMetadata{},
	}); err != nil {
		t.Fatalf("DecideDeviceAuthorization() error = %v", err)
	}
	time.Sleep(6 * time.Second)

	tokenResponse := performIAMOAuthFormRequest(t, router, "/api/v1/system/oauth/token", url.Values{
		"grant_type":  []string{"urn:ietf:params:oauth:grant-type:device_code"},
		"client_id":   []string{"addp-cli"},
		"device_code": []string{devicePayload.DeviceCode},
	})
	if tokenResponse.Code != http.StatusOK {
		t.Fatalf("token status = %d body=%s", tokenResponse.Code, tokenResponse.Body.String())
	}
	var tokenPayload struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	decodeIAMResponse(t, tokenResponse, &tokenPayload)
	if !strings.HasPrefix(tokenPayload.AccessToken, "addp_at_") ||
		!strings.HasPrefix(tokenPayload.RefreshToken, "addp_rt_") {
		t.Fatalf("token response = %#v", tokenPayload)
	}

	t.Run("failed_revocation_audit_is_not_success_and_rolls_back", func(t *testing.T) {
		const callback = "test:reject_oauth_revocation_audit"
		observed := false
		if err := db.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
			if event, ok := tx.Statement.Dest.(*iam.AuditLog); ok && event.EventName == "oauth.token.revoked" {
				observed = true
				tx.AddError(errors.New("private revocation audit failure"))
			}
		}); err != nil {
			t.Fatal(err)
		}
		defer db.Callback().Create().Remove(callback)
		response := performIAMOAuthFormRequest(t, router, "/api/v1/system/oauth/revoke", url.Values{
			"client_id": {"addp-cli"}, "token": {tokenPayload.AccessToken}, "token_type_hint": {"access_token"},
		})
		if !observed || response.Code != http.StatusInternalServerError {
			t.Fatalf("audit fault observed=%v status=%d body=%s", observed, response.Code, response.Body.String())
		}
		var failure struct {
			Error string `json:"error"`
		}
		decodeIAMResponse(t, response, &failure)
		if failure.Error != "server_error" || strings.Contains(response.Body.String(), "private revocation audit failure") {
			t.Fatalf("unsafe failed revocation: %s", response.Body.String())
		}
		var revokedFamilies int64
		if err := db.Raw(`SELECT count(*) FROM system.refresh_token_families WHERE principal_id = ? AND client_id = 'addp-cli' AND auth_type = 'oauth' AND revoked_at IS NOT NULL`, principalID).Scan(&revokedFamilies).Error; err != nil || revokedFamilies != 0 {
			t.Fatalf("failed revocation changed families: count=%d err=%v", revokedFamilies, err)
		}
		var successAudits int64
		if err := db.Raw(`SELECT count(*) FROM system.audit_logs WHERE event_name='oauth.token.revoked'`).Scan(&successAudits).Error; err != nil || successAudits != 0 {
			t.Fatalf("failed revocation wrote success audit: count=%d err=%v", successAudits, err)
		}
	})

	revokeResponse := performIAMOAuthFormRequest(t, router, "/api/v1/system/oauth/revoke", url.Values{
		"client_id":       []string{"addp-cli"},
		"token":           []string{tokenPayload.AccessToken},
		"token_type_hint": []string{"access_token"},
	})
	if revokeResponse.Code != http.StatusOK {
		t.Fatalf("revoke status = %d body=%s", revokeResponse.Code, revokeResponse.Body.String())
	}

	for _, eventName := range []string{
		"oauth.device.code.failed",
		"oauth.device.code.issued",
		"oauth.device.authorization.approved",
		"oauth.token.issued",
		"oauth.token.revoked",
	} {
		var count int64
		if err := db.Raw(`SELECT count(*) FROM system.audit_logs WHERE event_name = ?`, eventName).
			Scan(&count).Error; err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("audit event %q count = %d, want 1", eventName, count)
		}
	}
	var revokedFamilies int64
	if err := db.Raw(`
		SELECT count(*) FROM system.refresh_token_families
		WHERE principal_id = ? AND client_id = 'addp-cli'
		  AND auth_type = 'oauth' AND revoked_at IS NOT NULL
	`, principalID).Scan(&revokedFamilies).Error; err != nil {
		t.Fatal(err)
	}
	if revokedFamilies != 1 {
		t.Fatalf("revoked OAuth family count = %d, want 1", revokedFamilies)
	}
	t.Run("device grant decisions", func(t *testing.T) { exerciseDeviceGrant(t, db, authContext) })
}

func performIAMOAuthFormRequest(
	t *testing.T,
	router http.Handler,
	path string,
	form url.Values,
) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func seedIAMOAuthHandlerIdentity(t *testing.T, db *gorm.DB) (int64, int64, int64, int64) {
	t.Helper()
	var principalID, tenantID, membershipID, authorizationVersion int64
	if err := db.Raw(`
		INSERT INTO system.principals (principal_type, status)
		VALUES ('user', 'active') RETURNING id
	`).Scan(&principalID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO system.users (id, display_name) VALUES (?, 'OAuth Handler User')`, principalID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Raw(`
		INSERT INTO system.tenants (code, name, description, status)
		VALUES ('oauth-handler', 'OAuth Handler', '', 'active') RETURNING id
	`).Scan(&tenantID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Raw(`
		INSERT INTO system.tenant_memberships
		    (tenant_id, principal_id, status, source_type, joined_at, created_by_principal_id)
		VALUES (?, ?, 'active', 'manual', now(), ?) RETURNING id
	`, tenantID, principalID, principalID).Scan(&membershipID).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Raw(`SELECT authorization_version FROM system.principals WHERE id = ?`, principalID).
		Scan(&authorizationVersion).Error; err != nil {
		t.Fatal(err)
	}
	return principalID, tenantID, membershipID, authorizationVersion
}

func iamOAuthHandlerAuthContext(
	principalID int64,
	tenantID int64,
	membershipID int64,
	authorizationVersion int64,
) commonauth.AuthContext {
	now := time.Now().UTC()
	principalIDText := strconv.FormatInt(principalID, 10)
	tenantIDText := strconv.FormatInt(tenantID, 10)
	membershipIDText := strconv.FormatInt(membershipID, 10)
	clientID := "addp-web"
	return commonauth.AuthContext{
		SchemaVersion: commonauth.AuthContextSchemaVersion,
		Principal:     commonauth.AuthPrincipal{Type: "user", ID: principalIDText},
		Context: commonauth.AuthSessionContext{
			Type:               "tenant",
			TenantID:           &tenantIDText,
			TenantMembershipID: &membershipIDText,
		},
		Authentication: commonauth.AuthenticationFacts{
			Methods:         []string{"password"},
			AssuranceLevel:  "aal1",
			AuthenticatedAt: now.Add(-time.Minute),
		},
		Client: commonauth.ClientConstraints{
			ClientID:  &clientID,
			Audiences: []string{"addp.api"},
			ScopeMode: "unrestricted",
			Scopes:    []string{},
		},
		Organization: commonauth.OrganizationContext{
			Departments:   []commonauth.DepartmentMembership{},
			ProjectGroups: []commonauth.ProjectGroupMembership{},
		},
		Authorization: commonauth.AuthorizationFacts{
			AuthorizationVersion: strconv.FormatInt(authorizationVersion, 10),
			RoleAssignments:      []commonauth.RoleAssignment{},
		},
		Token: commonauth.TokenFacts{
			Type:      "first_party_access_token",
			IssuedAt:  now.Add(-time.Minute),
			ExpiresAt: now.Add(14 * time.Minute),
		},
	}
}
