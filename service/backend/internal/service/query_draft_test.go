package service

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
	"github.com/addp/common/client"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"gorm.io/gorm"
)

func TestDraftScopeIdentity(t *testing.T) {
	snapshot := &models.QueryServiceDependencySnapshot{DependencyHash: "table", Source: &models.QueryServiceSourceRef{ItemID: 53, ItemFingerprint: "original"}}
	before := draftDependency(snapshot)
	snapshot.Source.ItemFingerprint = "replacement"
	if draftDependency(snapshot) == before {
		t.Fatal("same columns must not hide a replaced source")
	}
	original := &models.QueryService{NamedParameters: []models.QueryServiceNamedParameter{{Name: "id", Default: json.Number("9007199254740992")}}}
	changed := &models.QueryService{NamedParameters: []models.QueryServiceNamedParameter{{Name: "id", Default: json.Number("9007199254740993")}}}
	if !queryExpansion(original, changed, &models.QueryDraftView{}) {
		t.Fatal("parameter comparison lost integer precision")
	}
}

func TestQueryDraftContractImpactReportsConsumerFieldChanges(t *testing.T) {
	before := consumerDescriptorTestService()
	before.DataConfig["allowed_fields"] = []string{"id", "value"}
	after := *before
	after.DataConfig = map[string]any{}
	for key, value := range before.DataConfig {
		after.DataConfig[key] = value
	}
	after.DataConfig["allowed_fields"] = []string{"id", "value", "location"}
	impact := queryDraftContractImpact(before, &after)
	if !impact.ContractChanged || !impact.WorkbenchReviewRequired {
		t.Fatalf("expected contract impact: %+v", impact)
	}
	if len(impact.AddedOutputFields) != 1 || impact.AddedOutputFields[0] != "location" || len(impact.RemovedOutputFields) != 0 {
		t.Fatalf("unexpected field impact: %+v", impact)
	}

	narrower := after
	narrower.DataConfig = map[string]any{}
	for key, value := range after.DataConfig {
		narrower.DataConfig[key] = value
	}
	narrower.DataConfig["allowed_fields"] = []string{"id", "value"}
	impact = queryDraftContractImpact(&after, &narrower)
	if len(impact.RemovedOutputFields) != 1 || impact.RemovedOutputFields[0] != "location" {
		t.Fatalf("unexpected removed fields: %+v", impact)
	}

	ogcBefore := consumerDescriptorTestService()
	ogcAfter := *ogcBefore
	ogcAfter.Protocols = models.JSONB{
		"rest_api":     map[string]interface{}{"enabled": true, "formats": []interface{}{"json"}},
		"ogc_features": map[string]interface{}{"enabled": true, "version": "1.0"},
	}
	ogcImpact := queryDraftContractImpact(ogcBefore, &ogcAfter)
	if !ogcImpact.OGCFeaturesChanged || !ogcImpact.ContractChanged || !ogcImpact.WorkbenchReviewRequired {
		t.Fatalf("OGC enablement must be reported as a consumer impact: %+v", ogcImpact)
	}
}

func TestQueryDraftIsolation(t *testing.T) {
	db := openQueryServiceCreateTestDB(t)
	if err := db.AutoMigrate(&models.ServiceManager{}); err != nil {
		t.Fatal(err)
	}
	exerciseDraft(t, db)
}
func exerciseDraft(t *testing.T, db *gorm.DB) {
	t.Helper()
	live := consumerDescriptorTestService()
	live.ID = 0
	live.CreatedBy = 12
	live.ServiceName = "draft-test"
	live.Version = 1
	live.DataConfig["allowed_fields"] = []string{"id", "value"}
	live.DataConfig["filterable_fields"] = []string{"value"}
	if err := db.Create(live).Error; err != nil {
		t.Fatal(err)
	}
	id := live.ID
	var app uint = 15
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Error("draft changed external grant")
		}
		_ = json.NewEncoder(w).Encode([]client.ApplicationOption{{ID: app, Granted: true}, {ID: 77}})
	}))
	defer server.Close()
	repo := repository.NewQueryServiceRepository(db)
	svc := NewQueryServiceService(repo, nil, nil, "https://test.invalid")
	svc.SetRoleProtection(&QueryExecutorService{systemService: client.NewSystemServiceClient(server.URL, querySampleTokenSource{}, server.Client())})
	ctx := repository.WithActor(t.Context(), models.ServiceActor{Tenant: 7, Membership: 3, Principal: 12})
	public := true
	changes := &models.UpdateQueryServiceRequest{Version: 1, PublicAccess: &public, DataConfig: map[string]any{"allowed_fields": []string{"id", "value", "location"}}}
	d := models.QueryDraftView{Version: 1, Changes: changes}
	if _, e := svc.SaveDraft(ctx, id, 8, d); !errors.Is(e, commonapi.ErrNotFound) {
		t.Fatalf("other tenant: %v", e)
	}
	other := repository.WithActor(ctx, models.ServiceActor{Tenant: 7, Membership: 4, Principal: 13})
	if _, e := svc.SaveDraft(other, id, 7, d); !errors.Is(e, commonapi.ErrForbidden) {
		t.Fatalf("other user: %v", e)
	}
	draft, e := svc.SaveDraft(ctx, id, 7, d)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = svc.SaveDraft(ctx, id, 7, d); !errors.Is(e, commonapi.ErrConflict) {
		t.Fatalf("blind overwrite: %v", e)
	}
	ref := models.QueryDraftRequest{Version: 1, Revision: draft.Revision}
	unchanged := func() {
		t.Helper()
		row, e := repo.GetByIDAndTenant(id, 7)
		if e != nil || row.PublicAccess || row.Version != 1 || len(row.GetAllowedFields()) != 2 || row.ServiceName != live.ServiceName {
			t.Fatalf("live changed: %v", e)
		}
		if saved, e := svc.Draft(ctx, 7, id); e != nil || saved == nil || saved.Revision != ref.Revision {
			t.Fatalf("draft lost: %v", e)
		}
	}
	unchanged()
	authority := DraftAuthority{true, true}
	review := func() string {
		t.Helper()
		result, e := svc.ReviewDraft(ctx, id, 7, ref, nil, authority)
		if e != nil || !result.Expanded || !result.Public || result.Applications != 1 {
			t.Fatalf("review %+v %v", result, e)
		}
		if !result.Impact.ContractChanged || !result.Impact.WorkbenchReviewRequired || len(result.Impact.AddedOutputFields) != 1 || result.Impact.AddedOutputFields[0] != "location" {
			t.Fatalf("missing consumer impact in review: %+v", result.Impact)
		}
		return result.Token
	}
	req := models.PublishQueryDraftRequest{QueryDraftRequest: ref, Token: review(), ConfirmScope: true, ConfirmPublic: true, ConfirmMembers: true, ConfirmApplications: true}
	publish := func(want error) {
		t.Helper()
		_, e := svc.ReviewDraft(ctx, id, 7, ref, &req, authority)
		if !errors.Is(e, want) {
			t.Fatalf("publish got %v want %v", e, want)
		}
		if want != nil {
			unchanged()
		}
	}
	if e = db.Create(&models.QueryAccessRule{TenantID: 7, QueryServiceID: id, MembershipID: 43, OwnerID: 12, Permission: invokeQuery, Effect: "allow", GrantedAt: time.Now()}).Error; e != nil {
		t.Fatal(e)
	}
	publish(commonapi.ErrConflict)
	req.Token = review()
	app = 16
	publish(commonapi.ErrConflict)
	req.Token = review()
	for _, flag := range []*bool{&req.ConfirmScope, &req.ConfirmMembers, &req.ConfirmApplications, &req.ConfirmPublic, &authority.Applications, &authority.Members} {
		*flag = false
		publish(commonapi.ErrForbidden)
		*flag = true
	}
	if db.Dialector.Name() == "sqlite" {
		if e := db.Exec("CREATE TRIGGER service.block_publish BEFORE UPDATE ON query_services BEGIN SELECT RAISE(ABORT, 'forced write failure'); END").Error; e != nil {
			t.Fatal(e)
		}
		if _, e := svc.ReviewDraft(ctx, id, 7, ref, &req, authority); e == nil {
			t.Fatal("write failure hidden")
		}
		unchanged()
		if e := db.Exec("DROP TRIGGER service.block_publish").Error; e != nil {
			t.Fatal(e)
		}
	}
	publish(nil)
	row, e := repo.GetByIDAndTenant(id, 7)
	if e != nil || !row.PublicAccess || row.Version != 2 || len(row.GetAllowedFields()) != 3 || row.ServiceName != live.ServiceName || row.CreatedBy != 12 {
		t.Fatalf("bad publication: %v", e)
	}
	if saved, e := svc.Draft(ctx, 7, id); e != nil || saved != nil {
		t.Fatalf("published draft retained: %v", e)
	}
	if _, e = svc.ReviewDraft(ctx, id, 7, ref, &req, authority); !errors.Is(e, commonapi.ErrConflict) {
		t.Fatalf("replay: %v", e)
	}
	d.Version = 2
	changes.Version = 2
	changes.DataConfig["allowed_fields"] = []string{"id", "value"}
	draft, e = svc.SaveDraft(ctx, id, 7, d)
	if e != nil {
		t.Fatal(e)
	}
	ref = models.QueryDraftRequest{Version: 2, Revision: draft.Revision}
	result, e := svc.ReviewDraft(ctx, id, 7, ref, nil, DraftAuthority{})
	if e != nil || result.Expanded {
		t.Fatalf("subset: %v %+v", e, result)
	}
	d.Revision = ref.Revision
	draft, e = svc.SaveDraft(ctx, id, 7, d)
	if e != nil {
		t.Fatal(e)
	}
	if e = svc.DiscardDraft(ctx, id, 7, ref); !errors.Is(e, commonapi.ErrConflict) {
		t.Fatalf("discard stale: %v", e)
	}
	ref.Revision = draft.Revision
	if e = svc.DiscardDraft(ctx, id, 7, ref); e != nil {
		t.Fatal(e)
	}
	if e = repo.Delete(ctx, id, 7, 2); e != nil {
		t.Fatal(e)
	}
}

// Existing lifecycle fixtures have no app consumers. Exercise the real draft,
// review and publish operations, including the System lookup on expanded access.
func publishTestDraft(t *testing.T, s *QueryServiceService, ctx context.Context, id, tenant uint, d models.QueryDraftView) (*models.QueryServiceDTO, error) {
	t.Helper()
	draft, err := s.SaveDraft(ctx, id, tenant, d)
	if err != nil {
		return nil, err
	}
	ref := models.QueryDraftRequest{Version: draft.Version, Revision: draft.Revision}
	authority := DraftAuthority{}
	review, err := s.ReviewDraft(ctx, id, tenant, ref, nil, authority)
	if err != nil {
		return nil, err
	}
	confirm := &models.PublishQueryDraftRequest{QueryDraftRequest: ref, Token: review.Token, ConfirmScope: review.Expanded, ConfirmPublic: review.Public}
	if _, err = s.ReviewDraft(ctx, id, tenant, ref, confirm, authority); err != nil {
		return nil, err
	}
	return s.GetService(id, tenant)
}

func publishTestEdit(t *testing.T, s *QueryServiceService, ctx context.Context, id, tenant uint, req *models.UpdateQueryServiceRequest) (*models.QueryServiceDTO, error) {
	return publishTestDraft(t, s, ctx, id, tenant, models.QueryDraftView{Version: req.Version, Changes: req})
}

func emptyApplicationServer(t *testing.T) *client.SystemServiceClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.HasPrefix(r.URL.Path, "/api/v1/system/service-applications/query/") {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	}))
	t.Cleanup(server.Close)
	return client.NewSystemServiceClient(server.URL, querySampleTokenSource{}, server.Client())
}
