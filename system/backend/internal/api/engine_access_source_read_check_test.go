package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	auth "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	engineplugin "github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/middleware"
	"github.com/addp/system/internal/models"
	"github.com/gin-gonic/gin"
)

type sourceReadCheckFixture struct {
	calls          int
	err            error
	incomplete     bool
	credential     string
	expectedSource bool
	historyVersion int64
}

func (f *sourceReadCheckFixture) CheckManagerParquetRead(_ context.Context, tenantID int64, request client.ManagerParquetReadCheckRequest) (*engineaccess.SourceReadCheck, error) {
	f.calls++
	if tenantID != 3 || request.UserCredential != "addp_rat_test" || request.Target.StringPath() != "lake/geo/points.parquet" || request.EngineVersion != 1 {
		return nil, commonapi.ErrForbidden
	}
	return &engineaccess.SourceReadCheck{ObservedAt: time.Now()}, nil
}

func (f *sourceReadCheckFixture) CheckManagerPGRead(ctx context.Context, tenantID int64, request client.ManagerPGReadCheckRequest, preview bool) (*engineaccess.SourceReadCheck, error) {
	f.calls++
	if tenantID != 3 || request.UserCredential != "addp_at_test" {
		return nil, commonapi.ErrForbidden
	}
	return &engineaccess.SourceReadCheck{ObservedAt: time.Now()}, nil
}

func (f *sourceReadCheckFixture) ObserveCurrentSourceRead(ctx context.Context, credential string, request engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error) {
	f.calls++
	if _, ok := iam.AuthenticatedRequestIdentity(ctx, credential); !ok {
		return nil, errors.New("route did not pass its credential-bound entry identity")
	}
	expected := f.credential
	if expected == "" {
		expected = "addp_at_test"
	}
	if credential != expected || len(request.Targets) != 1 || request.Targets[0].EngineID != 12 {
		return nil, errors.New("unexpected trusted consumer input")
	}
	if f.historyVersion != 0 && (request.GitHistoryEngineVersion == nil || *request.GitHistoryEngineVersion != f.historyVersion) {
		return nil, errors.New("missing history engine version")
	}
	if f.expectedSource && (request.ExpectedSource == nil || request.ExpectedSource.Validate() != nil) {
		return nil, errors.New("expected source missing")
	}
	if f.err != nil {
		return nil, f.err
	}
	if f.incomplete {
		return &engineaccess.SourceReadCheck{}, nil
	}
	return &engineaccess.SourceReadCheck{ObservedAt: time.Date(2026, 10, 4, 0, 0, 0, 0, time.UTC)}, nil
}

func sourceReadCheckRouter(t *testing.T, f *sourceReadCheckFixture, current auth.AuthContext) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	authenticate, err := middleware.NewIAMAuthenticationMiddleware(iamActorResolver{authContext: &current})
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	userCredential, err := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeFirstPartyAccess, middleware.IAMTokenTypeOAuthAccess)
	if err != nil {
		t.Fatal(err)
	}
	businessCredential, err := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeFirstPartyAccess, middleware.IAMTokenTypeOAuthAccess, middleware.IAMTokenTypeDelegatedAccess, middleware.IAMTokenTypeServiceAccess)
	if err != nil {
		t.Fatal(err)
	}
	serviceCredential, err := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeServiceAccess)
	if err != nil {
		t.Fatal(err)
	}
	runtime := &IAMRuntime{Authentication: authenticate, UserAccessCredential: userCredential, BusinessCredential: businessCredential, ServiceCredential: serviceCredential}
	if err := RegisterEngineAccessSourceReadCheckRoutes(router.Group("/api/v1/system"), runtime, &EngineAccessSourceReadCheckHandler{service: f, decryptConnection: func(engine *models.Engine) (models.ConnectionInfo, error) { return engine.ConnectionInfo, nil }}); err != nil {
		t.Fatal(err)
	}
	// Register the actual adjacent production routes. No handler dependency may
	// be reached by a Manager preview delegate, even with System permissions.
	if err := RegisterIAMMigratedBusinessRoutes(router.Group("/api/v1/system"), runtime, &EngineHandler{}, &APIConsumerHandler{}, &CleanupHandler{}); err != nil {
		t.Fatal(err)
	}
	return router
}

func TestGitHistoryReadRoute(t *testing.T) {
	target := gitplugin.FilePath(gitplugin.RefPath(12, []string{"team"}, "repo", "branch", "main"), "README.md")
	fixture := &sourceReadCheckFixture{historyVersion: 8}
	server := httptest.NewServer(sourceReadCheckRouter(t, fixture, sourceReadCheckAuth()))
	defer server.Close()
	consumer := client.NewSystemServiceClient(server.URL, nil, server.Client())
	if err := consumer.ObserveGitHistoryRead(t.Context(), "addp_at_test", target, 8); err != nil || fixture.calls != 1 {
		t.Fatalf("Manager history check: %v, calls=%d", err, fixture.calls)
	}
	body, err := json.Marshal(map[string]any{"targets": []engineplugin.EngineCatalogPath{target}, "git_history_engine_version": "8"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		route, credential string
		status            int
	}{
		{"/read-observations/current-source", "addp_dat_test", 403},
		{"/read-checks/transfer-topic", "addp_at_test", 400},
	} {
		current := sourceReadCheckAuth()
		if tc.credential == "addp_dat_test" {
			current.Token.Type = middleware.IAMTokenTypeDelegatedAccess
			current.Client.Audiences, current.Client.ScopeMode, current.Client.Scopes = []string{"manager"}, "restricted", []string{"data.preview"}
			current.Delegation = &auth.DelegationFacts{DelegatedByClientID: *current.Client.ClientID, AgentRunID: "run", ToolCallID: "call"}
		} else {
			current.Authorization.RoleAssignments[0].Permissions = []string{"transfer.task.execute"}
		}
		denied := &sourceReadCheckFixture{credential: tc.credential}
		request := httptest.NewRequest("POST", "/api/v1/system/engine-access"+tc.route, strings.NewReader(string(body)))
		request.Header.Set("Authorization", "Bearer "+tc.credential)
		response := httptest.NewRecorder()
		sourceReadCheckRouter(t, denied, current).ServeHTTP(response, request)
		if response.Code != tc.status || denied.calls != 0 {
			t.Fatalf("%s: status=%d calls=%d", tc.route, response.Code, denied.calls)
		}
	}
}

func TestManagedFileExpectedSourceRouteRejectsDelegatesAndMachines(t *testing.T) {
	primary := engineplugin.FileItemPath(12, "models/model.ifc")
	composition, err := authorizationfacts.NewFileCompositionBoundary("ifc", []authorizationfacts.FileCompositionRef{{Target: primary, Role: "model", Required: true, Primary: true}})
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(engineaccess.SourceReadCheckRequest{Targets: []engineplugin.EngineCatalogPath{primary}, ExpectedSource: &client.ManagerFileExpectedSource{EngineVersion: "1", FileComposition: *composition}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tokenType := range []string{middleware.IAMTokenTypeFirstPartyAccess, middleware.IAMTokenTypeDelegatedAccess, middleware.IAMTokenTypeServiceAccess} {
		t.Run(tokenType, func(t *testing.T) {
			current := sourceReadCheckAuth()
			current.Token.Type = tokenType
			credential := "addp_at_test"
			if tokenType == middleware.IAMTokenTypeDelegatedAccess {
				credential = "addp_dat_test"
				current.Client.Audiences, current.Client.ScopeMode, current.Client.Scopes = []string{"manager"}, "restricted", []string{"data.preview"}
				current.Delegation = &auth.DelegationFacts{DelegatedByClientID: *current.Client.ClientID, AgentRunID: "run", ToolCallID: "call"}
			}
			fixture := &sourceReadCheckFixture{credential: credential, expectedSource: true}
			router := sourceReadCheckRouter(t, fixture, current)
			request := httptest.NewRequest("POST", "/api/v1/system/engine-access/read-observations/current-source", strings.NewReader(string(body)))
			request.Header.Set("Authorization", "Bearer "+credential)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if tokenType == middleware.IAMTokenTypeFirstPartyAccess {
				if response.Code != 200 || fixture.calls != 1 {
					t.Fatalf("human request rejected %d %s", response.Code, response.Body.String())
				}
			} else if (response.Code != 401 && response.Code != 403) || fixture.calls != 0 {
				t.Fatalf("non-human expected-source reached service %d %d", response.Code, fixture.calls)
			}
		})
	}
}

func TestSourceReadCheckDelegatedRouteContract(t *testing.T) {
	body, err := json.Marshal(engineaccess.SourceReadCheckRequest{Targets: []engineplugin.EngineCatalogPath{engineplugin.TabularItemPath(12, "schema", "public", "C")}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name          string
		mutate        func(*auth.AuthContext)
		status, calls int
	}{
		{"exact delegate", func(*auth.AuthContext) {}, 200, 1},
		{"another owner", func(c *auth.AuthContext) { c.Client.Audiences = []string{"develop"} }, 403, 0},
		{"another Tool", func(c *auth.AuthContext) { c.Client.Scopes = []string{"data.download"} }, 403, 0},
		{"missing function permission", func(c *auth.AuthContext) { c.Authorization.RoleAssignments = []auth.RoleAssignment{} }, 403, 0},
		{"expired", func(c *auth.AuthContext) {
			c.Token.IssuedAt = time.Now().Add(-time.Minute)
			c.Token.ExpiresAt = time.Now().Add(-time.Second)
		}, 401, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := sourceReadCheckAuth()
			current.Authorization.RoleAssignments[0].Permissions = append(current.Authorization.RoleAssignments[0].Permissions, "system.engine.read", "system.engine_catalog.read")
			current.Token.Type = middleware.IAMTokenTypeDelegatedAccess
			current.Client.Audiences = []string{"manager"}
			current.Client.ScopeMode = "restricted"
			current.Client.Scopes = []string{"data.preview"}
			current.Delegation = &auth.DelegationFacts{DelegatedByClientID: *current.Client.ClientID, AgentRunID: "preview-run", ToolCallID: "preview-call"}
			tc.mutate(&current)
			fixture := &sourceReadCheckFixture{credential: "addp_dat_test"}
			router := sourceReadCheckRouter(t, fixture, current)
			request := httptest.NewRequest("POST", "/api/v1/system/engine-access/read-observations/current-source", strings.NewReader(string(body)))
			request.Header.Set("Authorization", "Bearer addp_dat_test")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != tc.status || fixture.calls != tc.calls {
				t.Fatalf("status=%d calls=%d body=%s", response.Code, fixture.calls, response.Body.String())
			}
			if tc.status == 200 {
				for _, ordinaryPath := range []string{"/engines", "/engines/12", "/engine-catalog/engines", "/engine-types"} {
					ordinary := httptest.NewRequest("GET", "/api/v1/system"+ordinaryPath, nil)
					ordinary.Header.Set("Authorization", "Bearer addp_dat_test")
					denied := httptest.NewRecorder()
					router.ServeHTTP(denied, ordinary)
					if denied.Code != 403 || fixture.calls != 1 {
						t.Fatalf("preview delegate expanded to %s: status=%d calls=%d", ordinaryPath, denied.Code, fixture.calls)
					}
				}
			}
		})
	}
}

func sourceReadCheckAuth() auth.AuthContext {
	current := testIAMActorContext("tenant")
	current.Authorization.RoleAssignments = []auth.RoleAssignment{{AssignmentID: "1", RoleKey: "custom.preview", SourceType: "manual", ValidFrom: time.Now().Add(-time.Minute),
		Scope: auth.AssignmentScope{Type: "tenant", TenantID: current.Context.TenantID}, Permissions: []string{engineaccess.ManagerPreviewReadPermission}}}
	return current
}

func TestSourceReadCheckRouteContract(t *testing.T) {
	for _, path := range []string{"/api/v1/system/engine-access/read-observations/current-source", "/api/v1/system/engine-access/read-checks/develop-workflow-result", "/api/v1/system/engine-access/read-checks/transfer-field-recommendation", "/api/v1/system/engine-access/read-checks/transfer-topic"} {
		t.Run(path, func(t *testing.T) { testSourceReadCheckRouteContract(t, path) })
	}
}

func testSourceReadCheckRouteContract(t *testing.T, path string) {
	target := engineplugin.TabularItemPath(12, "schema", "public", "C")
	body, err := json.Marshal(engineaccess.SourceReadCheckRequest{Targets: []engineplugin.EngineCatalogPath{target}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, method, suffix, body string
		err                        error
		incomplete                 bool
		status, calls              int
	}{
		{"current observation", "POST", "", string(body), nil, false, 200, 1},
		{"empty", "POST", "", `{}`, nil, false, 400, 0},
		{"self reported Tenant", "POST", "", `{"targets":[],"tenant_id":3}`, nil, false, 400, 0},
		{"self reported permission", "POST", "", `{"targets":[],"required_permissions":[]}`, nil, false, 400, 0},
		{"query identity", "POST", "?tenant_id=3", string(body), nil, false, 400, 0},
		{"multiple bodies", "POST", "", string(body) + `{}`, nil, false, 400, 0},
		{"no history GET", "GET", "", "", nil, false, 404, 0},
		{"no rule coverage", "POST", "", string(body), commonapi.ErrForbidden, false, 403, 1},
		{"credential expired", "POST", "", string(body), commonapi.ErrUnauthorized, false, 401, 1},
		{"database failure", "POST", "", string(body), errors.New("private database failure"), false, 500, 1},
		{"incomplete observation", "POST", "", string(body), nil, true, 500, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := &sourceReadCheckFixture{err: tc.err, incomplete: tc.incomplete}
			current := sourceReadCheckAuth()
			if strings.HasSuffix(path, "transfer-topic") {
				current.Authorization.RoleAssignments[0].Permissions = []string{"transfer.task.execute"}
			}
			if strings.HasSuffix(path, "transfer-field-recommendation") {
				current.Authorization.RoleAssignments[0].Permissions = []string{"transfer.task.create"}
			}
			if strings.HasSuffix(path, "develop-workflow-result") {
				current.Authorization.RoleAssignments[0].Permissions = []string{"develop.data_read.execute", "develop.task.read"}
			}
			router := sourceReadCheckRouter(t, fixture, current)
			request := httptest.NewRequest(tc.method, path+tc.suffix, strings.NewReader(tc.body))
			request.Header.Set("Authorization", "Bearer addp_at_test")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != tc.status || fixture.calls != tc.calls {
				t.Fatalf("status=%d calls=%d body=%s", response.Code, fixture.calls, response.Body.String())
			}
			if tc.status == 200 {
				var result map[string]any
				if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || len(result) != 1 || result["observed_at"] == nil || response.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("cacheable or expanded observation: %s %v", response.Body.String(), err)
				}
			}
			if strings.Contains(response.Body.String(), "private database") || strings.Contains(response.Body.String(), "addp_at_test") {
				t.Fatal("private details or credential leaked")
			}
		})
	}
	for _, current := range []auth.AuthContext{testIAMActorContext("tenant"), testIAMActorContext("platform"), testIAMServiceActorContext("tenant", "addp-manager")} {
		fixture := &sourceReadCheckFixture{}
		router := sourceReadCheckRouter(t, fixture, current)
		request := httptest.NewRequest("POST", path, strings.NewReader(string(body)))
		request.Header.Set("Authorization", "Bearer addp_at_test")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != 403 || fixture.calls != 0 {
			t.Fatalf("unqualified context reached consumer: %d/%d", response.Code, fixture.calls)
		}
	}
}

func TestProfileResultRouteDoesNotAcceptPreviewDelegate(t *testing.T) {
	current := sourceReadCheckAuth()
	current.Token.Type = middleware.IAMTokenTypeDelegatedAccess
	current.Client.Audiences = []string{"manager"}
	current.Client.ScopeMode = "restricted"
	current.Client.Scopes = []string{"data.preview"}
	current.Delegation = &auth.DelegationFacts{DelegatedByClientID: *current.Client.ClientID, AgentRunID: "run", ToolCallID: "tool"}
	fixture := &sourceReadCheckFixture{}
	router := sourceReadCheckRouter(t, fixture, current)
	body, _ := json.Marshal(engineaccess.SourceReadCheckRequest{Targets: []engineplugin.EngineCatalogPath{engineplugin.TabularItemPath(12, "schema", "public", "C")}})
	request := httptest.NewRequest("POST", "/api/v1/system/engine-access/read-checks/manager-pg-profile-result", strings.NewReader(string(body)))
	request.Header.Set("Authorization", "Bearer addp_dat_test")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != 403 || fixture.calls != 0 {
		t.Fatalf("preview delegate entered result: %d/%d", response.Code, fixture.calls)
	}
}

func (f *sourceReadCheckFixture) CheckDevelopWorkflowResultRead(ctx context.Context, credential string, request engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error) {
	return f.ObserveCurrentSourceRead(ctx, credential, request)
}

func (f *sourceReadCheckFixture) CheckTransferTopicRead(ctx context.Context, credential string, request engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error) {
	return f.CheckTransferFieldRecommendationRead(ctx, credential, request)
}
func (f *sourceReadCheckFixture) CheckTransferTopicExecution(ctx context.Context, actor engineaccess.Actor, request client.TransferTopicReadRequest) (*engineaccess.SourceReadCheck, error) {
	f.calls++
	return &engineaccess.SourceReadCheck{ObservedAt: time.Now()}, f.err
}

func TestTransferTopicExecutionIdentity(t *testing.T) {
	for _, path := range []string{"read-checks/transfer-topic-execution", "write-checks/transfer-table"} {
		t.Run(path, func(t *testing.T) { testBoundedIdentity(t, path) })
	}
}
func testBoundedIdentity(t *testing.T, path string) {
	for _, scenario := range []string{"allowed", "other-client", "human", "no-permission", "wrong-field", "query", "denied"} {
		t.Run(scenario, func(t *testing.T) {
			current := sourceReadCheckAuth()
			current.Principal.Type = "service_principal"
			current.Token.Type = middleware.IAMTokenTypeServiceAccess
			id := "addp-transfer"
			current.Client.ClientID = &id
			current.Authorization.RoleAssignments[0].Permissions = []string{"system.execution_authorization.execute"}
			f := &sourceReadCheckFixture{}
			body := `{"execution_id":"abc"}`
			route := "/api/v1/system/engine-access/" + path
			status, calls := 403, 0
			switch scenario {
			case "allowed":
				status, calls = 200, 1
			case "other-client":
				id = "addp-manager"
			case "human":
				current = sourceReadCheckAuth()
				current.Authorization.RoleAssignments[0].Permissions = []string{"system.execution_authorization.execute"}
			case "no-permission":
				current.Authorization.RoleAssignments[0].Permissions = []string{"system.engine.read"}
			case "query":
				route += "?tenant_id=2"
				status = 400
			case "wrong-field":
				body = `{"principal_id":7}`
				status = 400
			case "denied":
				f.err = commonapi.ErrForbidden
				calls = 1
			}
			req := httptest.NewRequest("POST", route, strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer addp_at_test")
			resp := httptest.NewRecorder()
			sourceReadCheckRouter(t, f, current).ServeHTTP(resp, req)
			if resp.Code != status || f.calls != calls {
				t.Fatalf("status %d calls %d", resp.Code, f.calls)
			}
		})
	}
}

func (f *sourceReadCheckFixture) CheckTransferFieldRecommendationRead(ctx context.Context, credential string, request engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error) {
	return f.ObserveCurrentSourceRead(ctx, credential, request)
}

func (f *sourceReadCheckFixture) AuthorizeTransferFieldConnection(ctx context.Context, tenantID int64, request client.TransferFieldConnectionRequest) (*models.Engine, error) {
	f.calls++
	return &models.Engine{ConnectionInfo: models.ConnectionInfo{"host": "fixture"}}, nil
}

func (f *sourceReadCheckFixture) CheckServiceMapRenderRead(_ context.Context, tenant int64, request client.ServiceMapRenderReadRequest) (*engineaccess.SourceReadCheck, error) {
	f.calls++
	if tenant <= 0 || request.PublisherID != 41 || len(request.Targets) != 2 {
		return nil, errors.New("unexpected map render input")
	}
	if f.err != nil {
		return nil, f.err
	}
	return &engineaccess.SourceReadCheck{ObservedAt: time.Now()}, nil
}

func (f *sourceReadCheckFixture) CheckServiceMapRecipient(_ context.Context, tenant, membership int64) error {
	f.calls++
	if tenant <= 0 || membership != 42 {
		return commonapi.ErrForbidden
	}
	return f.err
}

func (f *sourceReadCheckFixture) ServiceMembers(_ context.Context, tenant int64, req client.ServiceMemberLookup) ([]client.ServiceMember, error) {
	f.calls++
	if tenant != 3 || req.Search != "Map" {
		return nil, commonapi.ErrBadRequest
	}
	return []client.ServiceMember{{MembershipID: 42, DisplayName: "Map"}}, f.err
}

func TestServiceMapReadRequiresQualifiedTenantService(t *testing.T) {
	const routes = "/api/v1/system/engine-access/read-checks/"
	for _, action := range []string{"render", "check", "search", "service-source", "service-source-publication"} {
		for _, scenario := range []string{"allowed", "human", "other-client", "no-permission", "source-denied"} {
			t.Run(action+"/"+scenario, func(t *testing.T) {
				current := sourceReadCheckAuth()
				current.Principal.Type = "service_principal"
				current.Token.Type = middleware.IAMTokenTypeServiceAccess
				clientID := "addp-service"
				current.Client.ClientID = &clientID
				current.Authorization.RoleAssignments[0].Permissions = []string{"system.service_map_access.execute"}
				f := &sourceReadCheckFixture{}
				switch scenario {
				case "human":
					current.Principal.Type, current.Token.Type = "user", middleware.IAMTokenTypeFirstPartyAccess
				case "other-client":
					clientID = "addp-meta"
				case "no-permission":
					current.Authorization.RoleAssignments[0].Permissions = nil
				case "source-denied":
					f.err = commonapi.ErrForbidden
				}
				route, body, expected := routes+"service-map-recipient/42", "", http.StatusNoContent
				method := "GET"
				if action == "search" {
					method, route, body, expected = "POST", routes+"service-members", `{"search":"Map"}`, http.StatusOK
				}
				if action == "service-source" || action == "service-source-publication" {
					method, route, expected, body = "POST", routes+action, http.StatusOK, `{"service_id":53}`
					if action == "service-source-publication" {
						body = `{"source":{"service_id":53},"user_credential":"fixture"}`
					}
				}
				if action == "render" {
					method = "POST"
					var err error
					raw, err := json.Marshal(client.ServiceMapRenderReadRequest{
						PublisherID: 41, Targets: []engineplugin.EngineCatalogPath{
							engineplugin.FileItemPath(12, "maps/China.smwu"), engineplugin.FileItemPath(12, "maps/China400.udb"),
						},
					})
					if err != nil {
						t.Fatal(err)
					}
					route, body, expected = routes+"service-map-render", string(raw), http.StatusOK
				}
				req := httptest.NewRequest(method, route, strings.NewReader(body))
				req.Header.Set("Authorization", "Bearer addp_at_test")
				resp := httptest.NewRecorder()
				sourceReadCheckRouter(t, f, current).ServeHTTP(resp, req)
				switch scenario {
				case "allowed":
					if resp.Code != expected || f.calls != 1 || resp.Header().Get("Cache-Control") != "no-store" {
						t.Fatalf("status=%d calls=%d body=%s", resp.Code, f.calls, resp.Body.String())
					}
				case "source-denied":
					if resp.Code != 403 || f.calls != 1 {
						t.Fatalf("status=%d calls=%d body=%s", resp.Code, f.calls, resp.Body.String())
					}
				default:
					if resp.Code < 400 || f.calls != 0 {
						t.Fatalf("status=%d calls=%d body=%s", resp.Code, f.calls, resp.Body.String())
					}
				}
			})
		}
	}
}

func (f *sourceReadCheckFixture) CheckServiceMapPublishRead(ctx context.Context, credential string, request engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error) {
	return f.ObserveCurrentSourceRead(ctx, credential, request)
}

func TestApplicationGrantRejectsUnqualifiedWriters(t *testing.T) {
	for _, scenario := range []string{"human", "other-client", "no-permission"} {
		t.Run(scenario, func(t *testing.T) {
			current := sourceReadCheckAuth()
			current.Principal.Type = "service_principal"
			current.Token.Type = middleware.IAMTokenTypeServiceAccess
			clientID := "addp-service"
			current.Client.ClientID = &clientID
			current.Authorization.RoleAssignments[0].Permissions = []string{"system.service_application_access.execute"}
			switch scenario {
			case "human":
				clientID = "addp-web"
				current.Principal.Type, current.Token.Type = "user", middleware.IAMTokenTypeFirstPartyAccess
			case "other-client":
				clientID = "addp-meta"
			case "no-permission":
				current.Authorization.RoleAssignments[0].Permissions = []string{"system.service_map_access.execute"}
			}
			router := sourceReadCheckRouter(t, &sourceReadCheckFixture{}, current)
			for _, method := range []string{"PUT", "DELETE"} {
				req := httptest.NewRequest(method, "/api/v1/system/service-applications/query/1/4", nil)
				req.Header.Set("Authorization", "Bearer addp_at_test")
				resp := httptest.NewRecorder()
				router.ServeHTTP(resp, req)
				if resp.Code != http.StatusForbidden {
					t.Fatalf("%s status %d", method, resp.Code)
				}
			}
		})
	}
}

func TestIAMConsumerAdministrationRejectsServiceGrants(t *testing.T) {
	current := sourceReadCheckAuth()
	current.Authorization.RoleAssignments[0].Permissions = []string{"iam.api_consumer.create", "iam.api_consumer.update"}
	router := sourceReadCheckRouter(t, &sourceReadCheckFixture{}, current)
	for method, path := range map[string]string{"POST": "/tenant/api-consumers", "PUT": "/tenant/api-consumers/4"} {
		req := httptest.NewRequest(method, "/api/v1/system"+path, strings.NewReader(`{"name":"GIS","service_grants":[{"service_type":"query","service_id":1}]}`))
		req.Header.Set("Authorization", "Bearer addp_at_test")
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		if resp.Code != http.StatusBadRequest || !strings.Contains(resp.Body.String(), "service_grants") {
			t.Fatalf("%s status %d body %s", method, resp.Code, resp.Body)
		}
	}
}

func (f *sourceReadCheckFixture) CheckTransferTableWrite(ctx context.Context, actor engineaccess.Actor, request client.TransferTableWriteRequest) (*client.TransferWriteDecision, error) {
	f.calls++
	return &client.TransferWriteDecision{}, f.err
}

func (f *sourceReadCheckFixture) CheckServiceSource(_ context.Context, tenant int64, src client.ServiceSource) (*engineaccess.SourceReadCheck, error) {
	if tenant <= 0 || src.ServiceID != 53 {
		return nil, commonapi.ErrBadRequest
	}
	f.calls++
	return &engineaccess.SourceReadCheck{ObservedAt: time.Now()}, f.err
}

func (f *sourceReadCheckFixture) IssueServiceSource(ctx context.Context, tenant int64, req client.ServiceSourcePublication) (*engineaccess.SourceReadCheck, error) {
	if req.UserCredential != "fixture" {
		return nil, commonapi.ErrBadRequest
	}
	return f.CheckServiceSource(ctx, tenant, req.Source)
}
