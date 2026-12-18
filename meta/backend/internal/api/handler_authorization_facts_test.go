package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	commonauth "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/logger"
	commonAuth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/middleware/logging"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/service"
	"github.com/gin-gonic/gin"
)

func authorizationFactsProjection(clientID, tenantID, tokenType, permission string) commonauth.AuthContext {
	now, membership := time.Now().UTC(), "1"
	projection := commonauth.AuthContext{SchemaVersion: commonauth.AuthContextSchemaVersion,
		Principal:      commonauth.AuthPrincipal{Type: "service_principal", ID: "3"},
		Context:        commonauth.AuthSessionContext{Type: "tenant", TenantID: &tenantID, TenantMembershipID: &membership},
		Authentication: commonauth.AuthenticationFacts{Methods: []string{"service_secret"}, AssuranceLevel: "not_applicable", AuthenticatedAt: now},
		Client:         commonauth.ClientConstraints{ClientID: &clientID, Audiences: []string{"addp.api"}, ScopeMode: "restricted", Scopes: []string{"addp.api"}},
		Organization:   commonauth.OrganizationContext{Departments: []commonauth.DepartmentMembership{}, ProjectGroups: []commonauth.ProjectGroupMembership{}},
		Authorization:  commonauth.AuthorizationFacts{AuthorizationVersion: "1", RoleAssignments: []commonauth.RoleAssignment{}},
		Token:          commonauth.TokenFacts{Type: tokenType, IssuedAt: now, ExpiresAt: now.Add(time.Hour)}}
	if permission != "" {
		projection.Authorization.RoleAssignments = []commonauth.RoleAssignment{{AssignmentID: "1", RoleKey: "tenant.system_runtime", SourceType: "bootstrap", ValidFrom: now.Add(-time.Minute), Scope: commonauth.AssignmentScope{Type: "tenant", TenantID: &tenantID}, Permissions: []string{permission}}}
	}
	if tokenType == "first_party_access_token" {
		projection.Principal.Type = "user"
		projection.Authentication.Methods, projection.Authentication.AssuranceLevel = []string{"password"}, "aal1"
		projection.Client.ScopeMode, projection.Client.Scopes = "unrestricted", []string{}
	}
	return projection
}

func TestMetaAuthorizationFactsRuntimeGuardAndReadOnlyQuery(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	root := models.MetaNode{TenantID: 7, EngineID: 2, NodeType: "server", Name: "PG"}
	if err := db.Create(&root).Error; err != nil {
		t.Fatal(err)
	}
	parent := models.MetaNode{TenantID: 7, EngineID: 2, ParentNodeID: &root.ID, NodeType: "schema", Name: "outdoor", FullName: "outdoor", Depth: 1}
	if err := db.Create(&parent).Error; err != nil {
		t.Fatal(err)
	}
	item := models.MetaItem{TenantID: 7, EngineID: 2, NodeID: parent.ID, ItemType: "table", Name: "persons", FullName: "outdoor.persons", Attributes: models.JSONMap{"item": map[string]any{"layout": "single"}, "storage": map[string]any{"schema_name": "outdoor"}}}
	item.Fingerprint = commonmodels.GenerateItemFingerprint(2, item.FullName)
	if err := db.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	handler := &Handler{metadataQueryService: service.NewMetadataQueryService(db)}
	for _, test := range []struct {
		client, tenant, token, permission, suffix string
		want                                      int
	}{
		{"addp-system", "7", "service_access_token", "meta.authorization_facts.read", "", 200},
		{"addp-catalog", "7", "service_access_token", "meta.authorization_facts.read", "", 200},
		{"addp-catalog", "7", "service_access_token", "", "", 403},
		{"addp-catalog", "8", "service_access_token", "meta.authorization_facts.read", "", 200},
		{"addp-catalog", "7", "service_access_token", "meta.authorization_facts.read", "?tenant_id=8", 400},
		{"addp-security", "7", "service_access_token", "meta.authorization_facts.read", "", 403},
		{"addp-manager", "7", "service_access_token", "meta.authorization_facts.read", "", 200},
		{"addp-manager", "7", "service_access_token", "", "", 403},
		{"addp-manager", "8", "service_access_token", "meta.authorization_facts.read", "", 200},
		{"addp-manager", "7", "service_access_token", "meta.authorization_facts.read", "?tenant_id=8", 400},
		{"addp-system", "7", "service_access_token", "", "", 403},
		{"addp-web", "7", "first_party_access_token", "meta.authorization_facts.read", "", 403},
		{"addp-system", "8", "service_access_token", "meta.authorization_facts.read", "", 200},
		{"addp-system", "7", "service_access_token", "meta.authorization_facts.read", "?tenant_id=8", 400},
	} {
		t.Run(test.client+test.tenant+test.suffix+test.permission, func(t *testing.T) {
			projection := authorizationFactsProjection(test.client, test.tenant, test.token, test.permission)
			router := gin.New()
			router.Use(commoni18n.I18nMiddleware(), func(c *gin.Context) {
				if err := commonAuth.SetAuthContextForGin(c, projection); err != nil {
					t.Fatal(err)
				}
				c.Next()
			})
			api := router.Group("/api/v1/meta")
			api.Use(commonAuth.MustNewContextGuard("tenant"))
			registerDataItemAuthorizationFactsRoute(api, handler)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/meta/runtime/data-items/authorization-facts/query"+test.suffix, bytes.NewBufferString(`{"fingerprints":["`+item.Fingerprint+`"]}`)))
			if response.Code != test.want {
				t.Fatalf("status=%d want=%d body=%s", response.Code, test.want, response.Body.String())
			}
			if test.want == 200 {
				var batch authorizationfacts.AuthorizationFactsBatch
				if json.Unmarshal(response.Body.Bytes(), &batch) != nil || batch.Validate(authorizationfacts.AuthorizationFactsQuery{Fingerprints: []string{item.Fingerprint}}) != nil {
					t.Fatal("unbound response")
				}
				if (test.tenant == "8") != (batch.Data[0].Facts == nil) {
					t.Fatal("cross-tenant or missing facts confused")
				}
			}
			if test.want == 200 && response.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("cacheable facts")
			}
		})
	}
	var count int64
	if err := db.Model(&models.MetaItem{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("query changed metadata", err)
	}
	var logs bytes.Buffer
	logger.Init(logger.Options{Writer: &logs})
	t.Cleanup(func() { logger.Init(logger.Options{}) })
	router := gin.New()
	router.Use(logging.LoggingMiddleware())

	router.Use(commoni18n.I18nMiddleware(), func(c *gin.Context) {
		if err := commonAuth.SetAuthContextForGin(c, authorizationFactsProjection("addp-system", "7", "service_access_token", "meta.authorization_facts.read")); err != nil {
			t.Fatal(err)
		}
		c.Next()
	})
	registerDataItemAuthorizationFactsRoute(router.Group("/api/v1/meta"), handler)
	query := authorizationfacts.AuthorizationFactsQuery{Fingerprints: []string{item.Fingerprint}}
	for i := 1; i < authorizationfacts.MaxAuthorizationFactsQueryItems; i++ {
		query.Fingerprints = append(query.Fingerprints, fmt.Sprintf("%064x", i))
	}
	fullBody, err := json.Marshal(query)
	if err != nil || len(fullBody) > authorizationfacts.MaxAuthorizationFactsQueryBytes {
		t.Fatalf("full batch cannot fit request budget: bytes=%d err=%v", len(fullBody), err)
	}
	response := httptest.NewRecorder()
	padding := strings.Repeat(" ", authorizationfacts.MaxAuthorizationFactsQueryBytes-len(fullBody))
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/meta/runtime/data-items/authorization-facts/query", strings.NewReader(padding+string(fullBody))))
	var entry struct {
		Diagnostics map[string]int `json:"diagnostics"`
	}
	if json.Unmarshal(logs.Bytes(), &entry) != nil || len(entry.Diagnostics) != 1 || entry.Diagnostics["fingerprint_count"] != len(query.Fingerprints) || strings.Contains(logs.String(), item.Fingerprint) {
		t.Fatal("expected only the batch size in facts diagnostics")
	}
	var fullBatch authorizationfacts.AuthorizationFactsBatch
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &fullBatch) != nil || fullBatch.Validate(query) != nil || fullBatch.Data[0].Facts == nil {
		t.Fatalf("full batch rejected at the wire budget: status=%d", response.Code)
	}
	query.Fingerprints = append(query.Fingerprints, fmt.Sprintf("%064x", authorizationfacts.MaxAuthorizationFactsQueryItems))
	overLimit, err := json.Marshal(query)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		body string
		want int
	}{
		{`{}`, 400}, {`{"fingerprints":[]}`, 400},
		{`{"fingerprints":["` + item.Fingerprint + `","` + item.Fingerprint + `"]}`, 400},
		{`{"fingerprints":["` + item.Fingerprint + `"],"tenant_id":8}`, 400},
		{`{"fingerprints":[],"fingerprints":["` + item.Fingerprint + `"]}`, 400},
		{string(overLimit), 400},
		{strings.Repeat(" ", authorizationfacts.MaxAuthorizationFactsQueryBytes) + `{}`, 413},
	} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/meta/runtime/data-items/authorization-facts/query", strings.NewReader(test.body)))
		if response.Code != test.want {
			t.Fatalf("invalid query status=%d want=%d", response.Code, test.want)
		}
	}
	legacy := httptest.NewRecorder()
	router.ServeHTTP(legacy, httptest.NewRequest(http.MethodGet, "/api/v1/meta/runtime/data-items/"+item.Fingerprint+"/authorization-facts", nil))
	if legacy.Code != 404 {
		t.Fatal("legacy single-item HTTP route retained")
	}
}
