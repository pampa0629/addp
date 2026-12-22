package service

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/addp/catalog/internal/models"
	"github.com/google/uuid"
	"github.com/meilisearch/meilisearch-go"
)

func TestPlatformCatalogSearchProviders(t *testing.T) {
	if os.Getenv("ADDP_PLATFORM_SEARCH_TEST") != "1" {
		t.Skip("run make test-common-elasticsearch")
	}
	for _, provider := range []string{"elasticsearch", "meilisearch"} {
		t.Run(provider, func(t *testing.T) {
			t.Setenv("ADDP_INFRA_SEARCH_PROVIDER", provider)
			testCatalogSearchProvider(t, os.Getenv("CATALOG_SEARCH_INDEX"))
		})
	}
}

func testCatalogSearchProvider(t *testing.T, name string) {
	t.Helper()
	index, err := OpenCatalogSearchIndex(name)
	if err != nil {
		t.Fatal(err)
	}
	base := CatalogSearchDocument{
		TenantID: 7, EntryStatus: models.EntryStatusActive, EntryType: models.EntryTypeDataItem, BusinessName: "订单 Order catalog",
		SourceStatus: models.SourceStatusActive, GovernanceStatus: models.GovernanceStatusCertified, Visibility: models.VisibilityTenant,
		SourceEngineID: 9, PrimaryDomainID: "12", UpdatedAt: "2026-01-01T00:00:00Z",
	}
	fixtures := []CatalogSearchDocument{base, base, base, base, base, base}
	fixtures[1].Visibility = models.VisibilityDepartment
	fixtures[1].AccountableDepartmentID = "15"
	fixtures[2].TenantID = 8
	fixtures[3].EntryStatus = models.EntryStatusMerged
	fixtures[4].GovernanceStatus = models.GovernanceStatusDiscovered
	fixtures[5].Visibility = models.VisibilityInventory
	db := openCatalogServiceTestDB(t)
	ids := make([]uuid.UUID, len(fixtures))
	for position, fixture := range fixtures {
		if position < 2 {
			entry, _ := createEditableCatalogEntry(t, db, 7)
			ids[position] = entry.ID
			if err := db.Model(&models.Entry{}).Where("id = ?", entry.ID).Updates(map[string]any{
				"governance_status": models.GovernanceStatusCertified, "visibility": models.VisibilityTenant,
			}).Error; err != nil {
				t.Fatal(err)
			}
		} else {
			ids[position] = uuid.New()
		}
		fixture.ID = ids[position].String()
		if err := index.Upsert(t.Context(), fixture); err != nil {
			t.Fatal(err)
		}
	}
	// A fresh process must be able to reuse the existing index.
	index, err = OpenCatalogSearchIndex(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := index.Health(t.Context()); err != nil {
		t.Fatal(err)
	}
	filter := EntryListFilter{
		View: EntryViewGovernance, Search: "订单", EntryType: models.EntryTypeDataItem, SourceEngineID: 9,
		PrimaryDomainID: 12, Page: 1, PageSize: 20,
	}
	search := func(access EntryAccess, criteria EntryListFilter, want ...uuid.UUID) {
		t.Helper()
		got, err := index.SearchCatalogEntries(t.Context(), 7, access, criteria)
		if err != nil || len(got) != len(want) {
			t.Fatalf("hits %v, error %v, expected %v", got, err, want)
		}
		for _, id := range want {
			if !slices.Contains(got, id) {
				t.Fatalf("missing %s from %v", id, got)
			}
		}
	}
	search(EntryAccess{DepartmentIDs: []int64{0, 21}}, filter, ids[0])
	search(EntryAccess{DepartmentIDs: []int64{15}}, filter, ids[0], ids[1])
	search(EntryAccess{Inventory: true}, filter, ids[0], ids[1], ids[5])

	// Page the ranked hits against current Catalog facts, then restrict one entry without reindexing.
	svc := NewEntryService(db, nil, nil).WithSearch(index)
	page := EntryListFilter{View: EntryViewGovernance, Search: filter.Search, Page: 2, PageSize: 1}
	got, err := svc.List(t.Context(), 7, EntryAccess{}, page)
	if err != nil || got.Total != 1 || len(got.Data) != 0 {
		t.Fatalf("past last page: %+v, err=%v", got, err)
	}
	if err := db.Model(&models.Entry{}).Where("id = ?", ids[0]).Update("visibility", models.VisibilityInventory).Error; err != nil {
		t.Fatal(err)
	}
	page.Page = 1
	got, err = svc.List(t.Context(), 7, EntryAccess{DepartmentIDs: []int64{15}}, page)
	if err != nil || got.Total != 1 || len(got.Data) != 1 || got.Data[0].ID != ids[1] {
		t.Fatalf("stale visibility: %+v, err=%v", got, err)
	}
	updated := base
	updated.ID = ids[0].String()
	updated.BusinessName = "Inventory"
	if err := index.Upsert(t.Context(), updated); err != nil {
		t.Fatal(err)
	}
	search(EntryAccess{DepartmentIDs: []int64{15}}, filter, ids[1])
	if err := index.Delete(t.Context(), ids[1].String()); err != nil {
		t.Fatal(err)
	}
	if err := index.Delete(t.Context(), ids[1].String()); err != nil {
		t.Fatal(err)
	}
	search(EntryAccess{DepartmentIDs: []int64{15}}, filter)

	// Exercise the real worker and index, including removal of the department
	// filter token while the authoritative entry remains department-scoped.
	if err := db.Model(&models.Entry{}).Where("id = ?", ids[1]).Update("visibility", models.VisibilityDepartment).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.Responsibility{
		ID: uuid.New(), TenantID: 7, CatalogEntryID: ids[1],
		Role: models.ResponsibilityRoleAccountableDepartment, SubjectType: models.ResponsibilitySubjectDepartment,
		SubjectID: 15, Status: models.ResponsibilityStatusActive, ObservedSnapshot: map[string]any{"name": "Sales"}, VerifiedAt: time.Now().UTC(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	resolver := &governanceSystemResolver{found: true, referenceable: true, name: "Operations"}
	governance := NewGovernanceTaskService(db, svc, resolver)
	worker := NewProjectionWorker(db, index, time.Second)
	refresh := func() {
		t.Helper()
		if err := governance.ReconcileTenant(t.Context(), 7); err != nil {
			t.Fatal(err)
		}
		if err := worker.drain(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	member := EntryAccess{DepartmentIDs: []int64{15}}
	criteria := EntryListFilter{View: EntryViewGovernance, Search: "Operations"}
	refresh()
	search(member, criteria, ids[1])
	search(EntryAccess{DepartmentIDs: []int64{21}}, criteria)
	resolver.referenceable = false
	refresh()
	search(member, criteria)
	search(EntryAccess{Inventory: true}, criteria, ids[1])
	resolver.referenceable = true
	refresh()
	search(member, criteria, ids[1])
	// The worker's document must match, the overwritten inventory document
	// is stale and three fixtures have no row.
	reader, err := OpenCatalogSearchIndex(name)
	if err != nil {
		t.Fatal(err)
	}
	missing, _ := createEditableCatalogEntry(t, db, 7)
	report, err := AuditSearch(t.Context(), db, reader, 7)
	if err != nil {
		t.Fatal(err)
	}
	if report.Expected != 3 || report.Indexed != 5 || report.Missing.Count != 1 || report.Missing.Sample[0] != missing.ID.String() ||
		report.Stale.Count != 1 || report.Stale.Sample[0] != ids[0].String() || report.Extra.Count != 3 {
		t.Fatalf("tenant audit: %+v", report)
	}
	if hits, total, err := reader.auditPage(t.Context(), 97, auditCursor{}); err != nil || total != 0 || len(hits) != 0 {
		t.Fatalf("empty tenant audit: %d/%d, %v", len(hits), total, err)
	}
	if meili, ok := index.(*MeilisearchCatalogIndex); ok {
		// Exceed the default search window without changing settings or keys.
		docs := make([]CatalogSearchDocument, 1001)
		for j := range docs {
			docs[j] = CatalogSearchDocument{ID: uuid.NewString(), TenantID: 97}
		}
		task, err := meili.client.Index(name).AddDocumentsWithContext(t.Context(), docs, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := meili.waitTask(t.Context(), task.TaskUID); err != nil {
			t.Fatal(err)
		}
		if report, err := AuditSearch(t.Context(), db, reader, 97); report != nil || err == nil || !strings.Contains(err.Error(), "incomplete Catalog index scan") || !strings.Contains(err.Error(), "initial 1001") {
			t.Fatalf("expected truncated tenant scan, got %+v, %v", report, err)
		}

		const size = 10000
		docs = make([]CatalogSearchDocument, size)
		for j := range docs {
			docs[j] = CatalogSearchDocument{ID: uuid.NewString(), TenantID: 98, SourceEngineID: int64(j % 20), EntryType: models.EntryTypeDataItem}
		}
		task, err = meili.client.Index(name).AddDocumentsWithContext(t.Context(), docs, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := meili.waitTask(t.Context(), task.TaskUID); err != nil {
			t.Fatal(err)
		}
		meter := &auditRequestMeter{ServiceManager: meili.client}
		start := time.Now()
		report, err := AuditSearch(t.Context(), db, &MeilisearchCatalogIndex{client: meter, indexName: name}, 98)
		t.Logf("Catalog audit %d docs, %d search requests, %s", size, meter.calls, time.Since(start))
		if err != nil || report.Indexed != size || report.Expected != 0 || report.Extra.Count != size {
			t.Fatalf("partitioned scan: %+v, %v", report, err)
		}
	}
}

type auditRequestMeter struct {
	meilisearch.ServiceManager
	calls int
}
type auditIndexMeter struct {
	meilisearch.IndexManager
	meter *auditRequestMeter
}

func (m *auditRequestMeter) Index(uid string) meilisearch.IndexManager {
	return auditIndexMeter{m.ServiceManager.Index(uid), m}
}
func (i auditIndexMeter) SearchRawWithContext(ctx context.Context, query string, req *meilisearch.SearchRequest) (*json.RawMessage, error) {
	i.meter.calls++
	return i.IndexManager.SearchRawWithContext(ctx, query, req)
}
