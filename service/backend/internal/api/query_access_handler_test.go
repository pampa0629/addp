package api

import (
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

func TestQueryMemberAccessRoutes(t *testing.T) {
	db := tileProtocolTestDB(t)
	if err := db.AutoMigrate(&models.QueryAccessRule{}, &models.ApplicationManager{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE service.query_services (id INTEGER PRIMARY KEY, tenant_id INTEGER, service_name TEXT, status TEXT, public_access BOOLEAN, protocols BLOB, created_by INTEGER)").Error; err != nil {
		t.Fatal(err)
	}
	protocols := []byte(`{"rest_api":{"enabled":true,"formats":["json"]},"ogc_features":{"enabled":true}}`)
	if err := db.Exec("INSERT INTO service.query_services VALUES (1,7,'private','active',0,?,1),(2,7,'other','active',0,?,1),(3,8,'foreign','active',0,?,1),(4,7,'public','active',1,?,1)", protocols, protocols, protocols, protocols).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.ApplicationManager{TenantID: 7, ServiceType: "query", ServiceID: 1, MembershipID: 4}).Error; err != nil {
		t.Fatal(err)
	}
	system := mapAuthorityFixture(t, "supermap_iserver", nil, nil, nil)
	defer system.Close()
	tenantClient := client.NewSystemServiceClient(system.URL, apiRoleTestTokens{}, system.Client())
	queries := service.NewQueryServiceService(repository.NewQueryServiceRepository(db), nil, nil, "")
	access := service.NewQueryAccess(db, tenantClient)
	h := NewQueryServiceHandler(queries, nil)
	h.SetQueryAccess(access)
	ogc := NewOGCFeaturesHandler(queries, nil, "")
	ogc.SetQueryAccess(access)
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
	const owner = "publisher_no_execute"
	const viewer = "viewer"
	call("GET", features, "", "", 401)
	call("GET", "/ogc/features/public", "", "", 200)
	call("GET", features, "publisher", "", 200)
	call("GET", features, owner, "", 403)
	call("GET", "/ogc/features/foreign", "publisher", "", 403)
	call("GET", grants, "publisher", "", 403)
	call("POST", search, "other_publisher", `{"search":"Map"}`, 403)
	call("PUT", rule, "other_publisher", "", 403)
	call("POST", search, owner, `{"search":"Map","tenant_id":8}`, 400)
	if !strings.Contains(call("POST", search, owner, `{"search":"Map"}`, 200), `"username":"map_user"`) {
		t.Fatal("member search failed")
	}
	for _, allow := range []bool{false, true, false, true, false} {
		if allow {
			call("PUT", rule, owner, "", 204)
			if !strings.Contains(call("GET", grants, owner, "", 200), `"membership_id":"4"`) {
				t.Fatal("grant missing")
			}
			call("GET", features, viewer, "", 200)
			// Malformed JSON reaches the REST decoder only after authorization.
			call("POST", rest, viewer, "{", 400)
			call("POST", rest, viewer, `{"require_untransformed":true}`, 403)
			call("GET", "/api/v1/service/consumer/services", viewer, "", 403)
			call("GET", "/ogc/features/other", viewer, "", 403)
			call("GET", features, owner, "", 403)
			call("DELETE", rule, "other_publisher", "", 403)
			call("DELETE", rule, owner, "", 204)
		} else {
			call("GET", features, viewer, "", 403)
			call("POST", rest, viewer, "{", 403)
			if strings.Contains(call("GET", grants, owner, "", 200), "membership_id") {
				t.Fatal("inactive grant listed")
			}
		}
	}
}
