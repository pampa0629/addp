package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/service/internal/config"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"github.com/addp/service/internal/service"
)

// Only replace the database execution. Authentication, grants, source snapshot
// decoding and response encoding use the same paths as the published endpoints.
type item53Executor struct {
	*service.QueryExecutorService
	t         *testing.T
	sourceErr error
}

func (e item53Executor) ExecuteQuery(_ context.Context, q *models.QueryService, _ *models.QueryExecutionRequest) (*models.QueryExecutionResult, error) {
	if snapshot := q.SourceSnapshot(); snapshot == nil || snapshot.Source == nil || snapshot.Source.ItemID != 53 {
		e.t.Fatal("unexpected query source")
	}
	if e.sourceErr != nil {
		return nil, e.sourceErr
	}
	return &models.QueryExecutionResult{Data: []map[string]any{{"id": 17, "geom": `{"type":"Point","coordinates":[120,35]}`}}, FeatureIDs: []string{"row17"}}, nil
}

func (e item53Executor) ExecuteOGCQuery(ctx context.Context, q *models.QueryService, r *models.QueryExecutionRequest) (*models.QueryExecutionResult, error) {
	if strings.Join(r.Select, ",") != "id,geom" {
		e.t.Fatalf("unexpected OGC selection %v", r.Select)
	}
	return e.ExecuteQuery(ctx, q, r)
}

func TestQueryMemberAccessRoutes(t *testing.T) {
	db := tileProtocolTestDB(t)
	if err := db.AutoMigrate(&models.QueryAccessRule{}, &models.ApplicationManager{}, &models.ServiceManager{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE service.query_services (id INTEGER PRIMARY KEY, tenant_id INTEGER, service_name TEXT, status TEXT, public_access BOOLEAN, config_type TEXT, engine_id INTEGER, table_name TEXT, created_at DATETIME, data_config BLOB, protocols BLOB, created_by INTEGER, owner_membership_id INTEGER DEFAULT 0)").Error; err != nil {
		t.Fatal(err)
	}
	protocols := []byte(`{"rest_api":{"enabled":true,"formats":["json","csv"]},"ogc_features":{"enabled":true}}`)
	ogcOnlyProtocols := []byte(`{"ogc_features":{"enabled":true}}`)
	if err := db.Exec("INSERT INTO service.query_services (id,tenant_id,service_name,status,public_access,protocols,created_by) VALUES (1,7,'private','active',0,?,1),(2,7,'other','active',0,?,1),(3,8,'foreign','active',0,?,1),(4,7,'public','active',1,?,1),(5,7,'ogc-only','active',0,?,1)", protocols, protocols, protocols, protocols, ogcOnlyProtocols).Error; err != nil {
		t.Fatal(err)
	}
	dataConfig := []byte(`{"allowed_fields":["id","geom"],"stable_key":["id"],"source_snapshot":{"dependency_hash":"test-53","source":{"item_id":53},"table":{"fields":[{"name":"id","type":"bigint"},{"name":"geom","type":"geometry"},{"name":"private_note","type":"string"}]},"spatial":{"primary_geometry_column":"geom","geometry_columns":[{"name":"geom"}]}}}`)
	if err := db.Exec("UPDATE service.query_services SET config_type='table', engine_id=91, table_name='source53',data_config=? WHERE id IN (1,5)", dataConfig).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.ApplicationManager{TenantID: 7, ServiceType: "query", ServiceID: 1, MembershipID: 4}).Error; err != nil {
		t.Fatal(err)
	}
	authority := mapAuthorityFixture(t, "supermap_iserver", nil, nil, nil, nil)
	defer authority.Close()
	// Membership 6 is valid. Simulate a transfer while the member check is in flight.
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/system/engines/91" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":91,"tenant_id":7,"engine_type":"postgresql"}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/service-map-recipient/6") {
			if err := db.Exec("UPDATE service.query_services SET owner_membership_id=4 WHERE id=2").Error; err != nil {
				t.Error(err)
			}
		}
		authority.Config.Handler.ServeHTTP(w, r)
	}))
	defer system.Close()
	tenantClient := client.NewSystemServiceClient(system.URL, apiRoleTestTokens{}, system.Client())
	queries := service.NewQueryServiceService(repository.NewQueryServiceRepository(db), nil, nil, "")
	access := service.NewQueryAccess(db, tenantClient)
	h := NewQueryServiceHandler(queries, nil)
	h.SetQueryAccess(access)
	ogc := NewOGCFeaturesHandler(queries, nil, "")
	ogc.SetQueryAccess(access)
	fixture := &item53Executor{QueryExecutorService: &service.QueryExecutorService{}, t: t}
	h.executorSvc, ogc.executorSvc = fixture, fixture
	cfg := &config.Config{}
	cfg.SystemServiceURL = system.URL
	router := SetupRouter(cfg, db, nil, h, ogc, nil, nil, nil, nil, nil, nil, NewConsumerCatalogHandler(nil), nil, nil, nil, tenantClient, nil, nil, nil, modulelifecycle.NewStandalone("service"))
	call := func(method, path, token, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer addp_at_"+token)
		}
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s as %s: %d want %d, %s", method, path, token, w.Code, want, w.Body.String())
		}
		if want == 200 && w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("cacheable response: %s", path)
		}
		return w.Body.String()
	}
	const grants = "/api/v1/service/query/1/access-grants"
	const search = grants + "/member-search"
	const rule = grants + "/4"
	const rest = "/api/query/private/query"
	const features = "/ogc/features/private"
	// A valid application grant reaches the real compiler. The excluded
	// column must be refused before a database connection, even for export.
	t.Run("API consumer output scope", func(t *testing.T) {
		h.executorSvc = service.NewQueryExecutorService(client.NewSystemClient(system.URL, apiRoleTestTokens{}), tenantClient, []byte(strings.Repeat("k", 32)))
		defer func() { h.executorSvc = fixture }()
		for _, format := range []string{"json", "csv"} {
			r := httptest.NewRequest("POST", rest, strings.NewReader(`{"select":["private_note"],"format":"`+format+`"}`))
			r.Header.Set("X-API-Key", "addp_api_example")
			r.Header.Set("Content-Type", "application/json")
			if format == "csv" {
				r.Header.Set(service.ConsumerQueryIntentHeader, "export")
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			if w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_structured_query") || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("unexpected %s response: %d %s", format, w.Code, w.Body.String())
			}
		}
	})
	const owner = "publisher_no_execute"
	const viewer = "viewer"
	call("GET", features, "", "", 401)
	call("GET", "/ogc/features/public", "", "", 200)
	call("GET", features, "publisher", "", 200)
	call("GET", "/ogc/features/ogc-only", "publisher", "", 200)
	call("POST", "/api/query/ogc-only/query", "publisher", "{}", 501)
	call("GET", features, owner, "", 403)
	call("GET", "/ogc/features/foreign", "publisher", "", 403)
	call("GET", grants, "publisher", "", 403)
	call("POST", search, "other_publisher", `{"search":"Map"}`, 403)
	call("PUT", rule, "other_publisher", "", 403)
	call("POST", search, owner, `{"search":"Map","tenant_id":8}`, 400)
	if !strings.Contains(call("POST", search, owner, `{"search":"Map"}`, 200), `"username":"map_user"`) {
		t.Fatal("member search failed")
	}
	const items = features + "/collections/private/items"
	for denial, code := range map[error]int{service.ErrSourceDenied: 403, service.ErrSourceUnavailable: 503} {
		fixture.sourceErr = denial
		call("GET", items, "publisher", "", code)
		call("POST", rest, "publisher", "{}", code)
	}
	fixture.sourceErr = nil
	for _, allow := range []bool{false, true, false, true, false} {
		if allow {
			call("PUT", rule, owner, "", 204)
			if !strings.Contains(call("GET", grants, owner, "", 200), `"membership_id":"4"`) {
				t.Fatal("grant missing")
			}
			call("GET", features, viewer, "", 403)
			call("GET", features, "other_publisher", "", 200)
			if !strings.Contains(call("GET", items, "other_publisher", "", 200), "row17") || !strings.Contains(call("POST", rest, "other_publisher", "{}", 200), `"id":17`) {
				t.Fatal("missing item 53 result")
			}
			// Malformed JSON reaches the REST decoder only after authorization.
			call("POST", rest, "other_publisher", "{", 400)
			call("POST", rest, viewer, `{"require_untransformed":true}`, 403)
			call("GET", "/api/v1/service/consumer/services", viewer, "", 403)
			call("GET", "/ogc/features/other", viewer, "", 403)
			call("GET", features, owner, "", 403)
			call("DELETE", rule, "other_publisher", "", 403)
			call("DELETE", rule, owner, "", 204)
		} else {
			call("GET", features, viewer, "", 403)
			call("POST", rest, viewer, "{", 403)
			call("GET", features, "other_publisher", "", 403)
			call("POST", rest, "other_publisher", "{}", 403)
			call("GET", items, "other_publisher", "", 403)
			if strings.Contains(call("GET", grants, owner, "", 200), "membership_id") {
				t.Fatal("inactive grant listed")
			}
		}
	}

	const mgmt = "/api/v1/service/management/query/1"
	const manager = mgmt + "/managers/4"
	const next = "other_publisher"
	call("GET", mgmt, next, "", 403)
	for _, path := range []string{"/api/v1/service/query/1", "/api/v1/service/query"} {
		summary := call("GET", path, next, "", 200)
		if !strings.Contains(summary, `"service_name":"private"`) || strings.Contains(summary, "source_snapshot") || strings.Contains(summary, `"can_manage":true`) || strings.Contains(summary, `"service_name":"other"`) {
			t.Fatal(summary)
		}
	}
	call("GET", "/api/v1/service/query/2", next, "", 403)
	call("GET", mgmt, "publisher", "", 200)
	call("PUT", manager, "viewer", "", 403)
	call("PUT", manager, "publisher", "", 204)
	call("GET", mgmt, next, "", 200)
	call("GET", features, next, "", 200)
	call("GET", grants, next, "", 200)
	call("PUT", mgmt+"/managers/6", next, "", 403)
	call("PUT", mgmt+"/owner/6", next, "", 403)
	call("DELETE", "/api/v1/service/query/1", next, "", 403)
	call("DELETE", manager, "publisher", "", 204)
	call("GET", features, next, "", 403)
	call("PUT", manager, "publisher", "", 204)
	call("PUT", mgmt+"/owner/4", "publisher", "", 204)
	call("GET", features, "publisher", "", 403)
	call("GET", grants, owner, "", 403)
	call("PUT", manager, "publisher", "", 403)
	if result := call("GET", mgmt, next, "", 200); !strings.Contains(result, `"owner":true`) || !strings.Contains(result, `"managers":[]`) {
		t.Fatalf("owner handoff: %s", result)
	}
	call("GET", features, next, "", 200)
	call("GET", "/ogc/features/other", next, "", 403)
	call("PUT", "/api/v1/service/query/2/access-grants/6", owner, "", 403)
	if grants := call("GET", "/api/v1/service/query/2/access-grants", next, "", 200); strings.Contains(grants, "membership_id") {
		t.Fatalf("stale owner granted access: %s", grants)
	}
}
