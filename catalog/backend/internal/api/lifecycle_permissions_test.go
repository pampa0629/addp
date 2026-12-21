package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/addp/catalog/internal/models"
	"github.com/addp/catalog/internal/repository"
	"github.com/addp/catalog/internal/service"
	commonauth "github.com/addp/common/authorization"
	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/client"
	"github.com/addp/common/modulelifecycle"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type lifecycleRevisionResolver struct{}

func (lifecycleRevisionResolver) ValidateElementReference(context.Context, int64, int64) error {
	return nil
}
func (lifecycleRevisionResolver) ResolveExactElementRevisions(context.Context, int64, []int64) (map[int64]*client.ElementRevisionBinding, error) {
	return map[int64]*client.ElementRevisionBinding{12: {ElementID: 11, RevisionID: 12, Status: "published"}}, nil
}
func (lifecycleRevisionResolver) ListPublishedElementRevisions(context.Context, int64, int64) ([]client.ElementRevisionResponse, error) {
	return nil, fmt.Errorf("unexpected revision listing")
}

func TestPostgresLifecycleRoutesUseCurrentVisibilityAndIndependentPermissions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dsn := os.Getenv("CATALOG_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("CATALOG_POSTGRES_TEST_DSN is not set")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	db = db.Begin()
	if db.Error != nil {
		t.Fatal(db.Error)
	}
	defer db.Rollback()
	if err := repository.Migrate(db); err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	if err := db.Create(&models.Entry{ID: id, TenantID: 7, EntryType: models.EntryTypeDataItem, EntryStatus: models.EntryStatusActive,
		GovernanceStatus: models.GovernanceStatusDeprecated, Visibility: models.VisibilityTenant, Version: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.SourceBinding{ID: uuid.New(), TenantID: 7, CatalogEntryID: id, SourceModule: models.SourceModuleMeta,
		SourceType: models.SourceTypeDataItem, SourceIdentity: uuid.NewString(), SourceStatus: models.SourceStatusActive,
		SourceVersion: "00000000000000000001", IsCurrent: true, ObservedSnapshot: map[string]interface{}{"name": "C"}}).Error; err != nil {
		t.Fatal(err)
	}
	permissions := []string{}
	tenant := "7"
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/system/auth/context" {
			t.Errorf("unexpected System request %s", r.URL.Path)
		}
		authContext := authtest.NewTenantUserAuthContext(tenant, "100", permissions)
		if len(permissions) == 0 {
			authContext.Authorization.RoleAssignments = []commonauth.RoleAssignment{}
		}
		if err := commonauth.ValidateAuthContext(authContext); err != nil {
			t.Errorf("invalid test AuthContext: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(authContext)
	}))
	defer system.Close()
	router := SetupRouter(system.URL, modulelifecycle.NewStandalone("catalog"), service.NewEntryService(db, nil, nil).WithDataDictionaryResolvers(nil, lifecycleRevisionResolver{}), nil, nil, nil, nil, nil)
	call := func(method, path, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/catalog/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer addp_at_test")
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != want {
			t.Fatalf("%s status=%d want=%d body=%s", path, response.Code, want, response.Body.String())
		}
		return response.Body.Bytes()
	}
	request := func(path, body string, want int) {
		t.Helper()
		call(http.MethodPut, "entries/"+id.String()+path, body, want)
	}
	curationID := uuid.New()
	if err := db.Create(&models.Entry{ID: curationID, TenantID: 7, EntryType: models.EntryTypeDataItem, EntryStatus: models.EntryStatusActive,
		GovernanceStatus: models.GovernanceStatusDiscovered, Visibility: models.VisibilityInventory, Version: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.SourceBinding{ID: uuid.New(), TenantID: 7, CatalogEntryID: curationID, SourceModule: models.SourceModuleMeta,
		SourceType: models.SourceTypeDataItem, SourceIdentity: uuid.NewString(), SourceStatus: models.SourceStatusActive,
		SourceVersion: "00000000000000000001", IsCurrent: true, ObservedSnapshot: map[string]interface{}{"name": "Discovered"}, ObservedAt: time.Now().UTC()}).Error; err != nil {
		t.Fatal(err)
	}
	ordinaryUpdate := func(granted []string, want int) {
		t.Helper()
		permissions = granted
		call(http.MethodPut, "entries/"+curationID.String(), `{"version":1,"governance_status":"discovered","visibility":"inventory"}`, want)
	}
	ordinaryUpdate(nil, http.StatusForbidden)
	ordinaryUpdate([]string{"catalog.entry.read"}, http.StatusForbidden)
	tenant = "8"
	ordinaryUpdate([]string{"catalog.entry.update"}, http.StatusNotFound)
	tenant = "7"
	ordinaryUpdate([]string{"catalog.entry.update"}, http.StatusOK)

	// Exercise actual writes, including the distinction between a valid user
	// without role assignments and a malformed authorization response.
	component := models.Component{ID: uuid.New(), TenantID: 7, CatalogEntryID: curationID, ComponentKey: "amount", DisplayName: "Amount", ComponentStatus: models.SourceStatusActive, ObservedSnapshot: map[string]any{}}
	if err := db.Create(&component).Error; err != nil {
		t.Fatal(err)
	}
	const mappings = "standard-mappings"
	candidate := fmt.Sprintf(`{"catalog_entry_id":%q,"component_id":%q,"element_id":"11","element_revision_id":"12","evidence":{"reason":"manual"}}`, curationID, component.ID)
	permissions = nil
	call(http.MethodPost, mappings, candidate, http.StatusForbidden)
	permissions = []string{"catalog.entry.update"}
	payload := call(http.MethodPost, mappings, candidate, http.StatusCreated)
	var row models.StandardMapping
	if err := json.Unmarshal(payload, &row); err != nil || row.ID == uuid.Nil || row.ReviewStatus != models.StandardMappingProposed || row.ComponentID != component.ID {
		t.Fatalf("candidate=%s err=%v", payload, err)
	}
	mapping := mappings + "/" + row.ID.String()
	permissions = nil
	call(http.MethodGet, mapping, "", http.StatusForbidden)
	permissions = []string{"catalog.entry.read"}
	call(http.MethodGet, mapping, "", http.StatusNotFound)
	permissions = append(permissions, "catalog.inventory.read")
	call(http.MethodGet, mapping, "", http.StatusOK)
	call(http.MethodDelete, mapping, `{"version":1}`, http.StatusForbidden)
	permissions = []string{"catalog.entry.update"}
	call(http.MethodPost, mapping+"/approve", `{"version":1}`, http.StatusForbidden)
	call(http.MethodDelete, mapping, `{"version":1}`, http.StatusNoContent)

	withdraw := `{"version":1,"governance_status":"curated","reason":"Restore use"}`
	transfer := `{"version":1,"reason":"Transfer","responsibilities":[{"role":"accountable_department","subject_type":"department","subject_id":"30"},{"role":"business_owner","subject_type":"user","subject_id":"40"},{"role":"data_steward","subject_type":"user","subject_id":"41"}]}`
	for _, granted := range [][]string{{}, {"catalog.entry.read"}, {"catalog.entry.update"}} {
		permissions = granted
		request("/governance", withdraw, http.StatusForbidden)
		request("/responsibilities", transfer, http.StatusForbidden)
	}
	permissions = []string{"catalog.entry.read", "catalog.entry.update"}
	request("/governance", withdraw, http.StatusForbidden)
	// Transfer passes the same read/update guards without deprecation permission.
	// System responsibility validation is unavailable in this fixture, so it fails closed.
	request("/responsibilities", transfer, http.StatusServiceUnavailable)
	request("/responsibilities", strings.TrimSuffix(transfer, "}")+`,"visibility":"tenant"}`, http.StatusBadRequest)
	request("/responsibilities", strings.ReplaceAll(transfer, `"subject_id":"30"`, `"subject_id":30`), http.StatusBadRequest)
	permissions = append(permissions, "catalog.entry.deprecate")
	if err := db.Model(&models.Entry{}).Where("id = ?", id).Update("visibility", models.VisibilityDepartment).Error; err != nil {
		t.Fatal(err)
	}
	request("/governance", withdraw, http.StatusNotFound)
	request("/responsibilities", transfer, http.StatusNotFound)
	permissions = append(permissions, "catalog.inventory.read")
	tenant = "8"
	request("/governance", withdraw, http.StatusNotFound)
	tenant = "7"
	request("/governance", withdraw, http.StatusOK)
	request("/governance", withdraw, http.StatusConflict)
	var audit models.AuditEvent
	if err := db.Where("catalog_entry_id = ? AND event_type = ?", id, "catalog.entry.deprecation_withdrawn").First(&audit).Error; err != nil {
		t.Fatal(err)
	}
	if audit.ActorID != "100" {
		t.Fatalf("audit actor=%s", audit.ActorID)
	}
}
