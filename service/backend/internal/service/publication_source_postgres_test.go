package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
)

// Meta and System HTTP are controlled. Exercise the actual PostgreSQL query
// provider after the publication round-trip and through both protocol adapters.
func exerciseQuerySource(t *testing.T, schema string, conn plugin.ConnectionInfo) {
	db := openQueryServiceCreateTestDB(t)
	if err := db.AutoMigrate(&models.ServiceManager{}); err != nil {
		t.Fatal(err)
	}
	var personal, allowed, revokeDuringRead atomic.Bool
	var issued client.ServiceSource
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/api/v1/system/service-applications/query/") {
			_, _ = w.Write([]byte("[]"))
			return
		}
		switch r.URL.Path {
		case "/api/v1/meta/items/53":
			_ = json.NewEncoder(w).Encode(commonmodels.MetaItem{ID: 53, EngineID: 91, TenantID: 7, ItemType: "table", Name: "source53", FullName: schema + ".source53", Fingerprint: commonmodels.GenerateItemFingerprint(91, schema+".source53"), Attributes: map[string]any{
				"type_info": map[string]any{"table": map[string]any{
					"fields":      []map[string]any{{"name": "id", "type": "bigint", "native_type": "int8", "nullable": false, "primary_key": true}, {"name": "geom", "type": "geometry", "native_type": "geometry"}, {"name": "private_note", "type": "string", "native_type": "text"}},
					"primary_key": []string{"id"},
				}},
				"capabilities": map[string]any{"spatial": map[string]any{
					"primary_geometry_column": "geom", "geometry_columns": []map[string]any{{"name": "geom", "geometry_type": "Point", "srid": 4326, "crs_ref": "EPSG:4326"}},
				}},
			}})
		case "/api/v1/meta/lineage/services":
			w.WriteHeader(204)
		case "/api/v1/system/engines/91":
			tenant := uint(7)
			_ = json.NewEncoder(w).Encode(commonmodels.Engine{ID: 91, TenantID: &tenant, EngineType: "postgresql", ConnectionInfo: commonmodels.ConnectionInfo(conn)})
		case "/api/v1/system/engine-access/read-checks/service-source-publication":
			attempts.Add(1)
			var req client.ServiceSourcePublication
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.UserCredential != "addp_at_fixture_publisher" || req.Source.ServiceType != "query" || req.Source.ItemID != 53 || req.Source.Target.StringPath() != schema+"/source53" || req.Source.ServiceID == 0 || req.Source.Revision == "" {
				t.Error("incorrect issue request")
			}
			if !personal.Load() {
				w.WriteHeader(403)
				return
			}
			issued = req.Source
			allowed.Store(true)
			_ = json.NewEncoder(w).Encode(map[string]time.Time{"observed_at": time.Now()})
		case "/api/v1/system/engine-access/read-checks/service-source":
			var src client.ServiceSource
			if json.NewDecoder(r.Body).Decode(&src) != nil || !reflect.DeepEqual(src, issued) || !allowed.Load() {
				w.WriteHeader(403)
				return
			}
			if revokeDuringRead.Swap(false) {
				allowed.Store(false)
			}
			_ = json.NewEncoder(w).Encode(map[string]time.Time{"observed_at": time.Now()})
		default:
			t.Errorf("unexpected source route %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	tokens := querySampleTokenSource{}
	lookup := client.NewSystemClient(server.URL, tokens)
	exec := NewQueryExecutorService(lookup, client.NewSystemServiceClient(server.URL, tokens, server.Client()), []byte(strings.Repeat("k", 32)))
	exec.SetProtectionGate(&analyticalExecutionGate{})
	repo := repository.NewQueryServiceRepository(db)
	svc := NewQueryServiceService(repo, lookup, client.NewMetaClient(server.URL, tokens), "")
	svc.SetRoleProtection(exec)
	publisher := WithQueryProtectionUser(t.Context(), authtest.NewTenantUserAuthContext("7", "11", []string{"service.definition.publish"}), "addp_at_fixture_publisher")
	publish := func() (*models.QueryServiceDTO, error) {
		return svc.CreateService(publisher, &models.CreateQueryServiceRequest{ServiceName: "fixture-53", Title: "Service", ConfigType: "table", DataConfig: map[string]any{"locator": "addp://engine/91/path/" + schema + "/source53?type=table&item_id=53", "allowed_fields": []string{"id", "geom"}, "default_fields": []string{"id"}}}, 7, 11)
	}
	if _, err := publish(); !errors.Is(err, ErrSourceDenied) {
		t.Fatalf("publish without read: %v", err)
	}
	personal.Store(true)
	dto, err := publish()
	if err != nil {
		t.Fatal(err)
	}
	personal.Store(false)
	if err := db.Create(&models.ServiceManager{TenantID: 7, ServiceType: "query", ServiceID: dto.ID, MembershipID: 23}).Error; err != nil {
		t.Fatal(err)
	}
	manager := repository.WithActor(t.Context(), models.ServiceActor{Tenant: 7, Principal: 99, Membership: 23})
	change := func(status string, want error) {
		t.Helper()
		next, err := svc.UpdateService(manager, dto.ID, 7, &models.UpdateQueryServiceRequest{Version: dto.Version, Status: &status})
		if !errors.Is(err, want) {
			t.Fatalf("status %s: %v want %v", status, err, want)
		}
		if err == nil {
			if next.SourceRevision != issued.Revision || next.Status != status {
				t.Fatal("revision changed on management operation")
			}
			dto = next
		}
	}
	check := func(want error) {
		t.Helper()
		row, err := repo.GetByIDAndTenant(dto.ID, 7)
		if err != nil {
			t.Fatal(err)
		}
		if !row.IsRESTAPIEnabled() || !row.IsOGCFeaturesEnabled() || row.PublicAccess {
			t.Fatal("expected private REST and OGC")
		}
		for protocol, run := range []func(context.Context, *models.QueryService, *models.QueryExecutionRequest) (*models.QueryExecutionResult, error){exec.ExecuteQuery, exec.ExecuteOGCQuery} {
			if want == nil {
				if denied, err := run(t.Context(), row, &models.QueryExecutionRequest{Select: []string{"private_note"}}); !errors.Is(err, ErrInvalidStructuredQuery) || denied != nil {
					t.Fatalf("forbidden field protocol %d: %v", protocol, err)
				}
			}
			out, err := run(t.Context(), row, &models.QueryExecutionRequest{Select: row.GetAllowedFields(), Page: models.QueryPageRequest{Limit: 1}})
			if !errors.Is(err, want) || want == nil && (out == nil || len(out.Data) != 1 || len(out.Data[0]) != 2 || out.Data[0]["id"] == nil || out.Data[0]["geom"] == nil) || want != nil && out != nil {
				t.Fatalf("query: %v, want %v", err, want)
			}
			if want == nil && protocol == 1 {
				raw, err := exec.FormatAsGeoJSON(out, row)
				if err != nil || !strings.Contains(string(raw), `"coordinates":[120,35]`) {
					t.Fatalf("missing expected point in OGC output: %v", err)
				}
			}
		}
	}
	check(nil)
	title, description := "New title", "New description"
	updated, err := svc.UpdateService(manager, dto.ID, 7, &models.UpdateQueryServiceRequest{
		Version: dto.Version, Title: &title, Description: &description, Keywords: []string{"metadata"},
	})
	if err != nil || updated.Title != title || updated.Description != description || len(updated.Keywords) != 1 || updated.Keywords[0] != "metadata" ||
		updated.Version != dto.Version+1 || updated.ServiceName != dto.ServiceName || updated.SourceRevision != issued.Revision ||
		dto.ServiceVersion == "" || updated.ServiceVersion != dto.ServiceVersion {
		t.Fatalf("metadata change altered publication: %v", err)
	}
	dto = updated
	check(nil)
	if _, err := svc.UpdateService(publisher, dto.ID, 7, &models.UpdateQueryServiceRequest{Version: dto.Version, DataConfig: map[string]any{"allowed_fields": []string{"id", "geom", "private_note"}}}); !errors.Is(err, commonapi.ErrBadRequest) {
		t.Fatalf("expanded live service: %v", err)
	}
	// The manager has no bearer for issuing a replacement. Refreshing the
	// same contract and changing the output are distinct operations.
	refreshed, err := publishTestDraft(t, svc, manager, dto.ID, 7, models.QueryDraftView{Version: dto.Version, Refresh: true})
	if err != nil || refreshed.SourceRevision != issued.Revision {
		t.Fatalf("unchanged refresh: %v", err)
	}
	dto = refreshed
	more := dto.MaxFeatures + 1
	if _, err := publishTestEdit(t, svc, manager, dto.ID, 7, &models.UpdateQueryServiceRequest{Version: dto.Version, MaxFeatures: &more}); !errors.Is(err, ErrSourceDenied) {
		t.Fatalf("manager broadened publication: %v", err)
	}
	// The failed replacement must leave both adapters and the former grant usable.
	check(nil)
	pending, err := svc.Draft(publisher, 7, dto.ID)
	if err != nil || pending == nil {
		t.Fatal("lost draft after source refusal", err)
	}
	ref := models.QueryDraftRequest{Version: dto.Version, Revision: pending.Revision}
	review, err := svc.ReviewDraft(publisher, dto.ID, 7, ref, nil, DraftAuthority{})
	if err != nil || !review.Expanded {
		t.Fatal("increase not checked", err)
	}
	req := &models.PublishQueryDraftRequest{QueryDraftRequest: ref, Token: review.Token}
	if _, err = svc.ReviewDraft(publisher, dto.ID, 7, ref, req, DraftAuthority{}); !errors.Is(err, commonapi.ErrForbidden) || attempts.Load() != 2 {
		t.Fatalf("unconfirmed expansion touched source: %v", err)
	}
	req.ConfirmScope = true
	if _, err = svc.ReviewDraft(publisher, dto.ID, 7, ref, req, DraftAuthority{}); !errors.Is(err, ErrSourceDenied) {
		t.Fatalf("missing publisher read access: %v", err)
	}
	check(nil)
	old := dto
	personal.Store(true)
	if _, err = svc.ReviewDraft(publisher, dto.ID, 7, ref, req, DraftAuthority{}); err != nil {
		t.Fatal(err)
	}
	personal.Store(false)
	dto, err = svc.GetService(dto.ID, 7)
	if err != nil || dto.Version != old.Version+1 || dto.MaxFeatures != more || dto.SourceRevision == old.SourceRevision || !reflect.DeepEqual(dto.Endpoints, old.Endpoints) {
		t.Fatalf("replacement at original endpoints: %v", err)
	}
	check(nil)
	change("inactive", nil)
	change("active", nil)
	check(nil)
	revokeDuringRead.Store(true)
	check(ErrSourceDenied)
	if allowed.Load() {
		t.Fatal("source was not withdrawn during execution")
	}
	personal.Store(true)
	check(ErrSourceDenied)
	change("inactive", nil)
	change("active", ErrSourceDenied)
	if attempts.Load() != 4 {
		t.Fatal("resume attempted to issue a grant")
	}
}
