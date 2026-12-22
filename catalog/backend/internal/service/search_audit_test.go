package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/addp/catalog/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type auditDocuments []CatalogSearchDocument

func (d auditDocuments) auditPage(_ context.Context, _ int64, c auditCursor) ([]CatalogSearchDocument, int, error) {
	return d[c.offset:min(len(d), c.offset+auditPageSize)], len(d), nil
}

func TestSearchAudit(t *testing.T) {
	exerciseSearchAudit(t, openCatalogServiceTestDB(t))
}

func exerciseSearchAudit(t *testing.T, db *gorm.DB) {
	t.Helper()
	const tenant = 98
	createEditableCatalogEntry(t, db, 99)
	missing, _ := createEditableCatalogEntry(t, db, tenant)
	stale, _ := createEditableCatalogEntry(t, db, tenant)
	merged, _ := createEditableCatalogEntry(t, db, tenant)
	if err := db.Model(&merged).Updates(map[string]any{"entry_status": models.EntryStatusMerged, "merged_into_entry_id": missing.ID}).Error; err != nil {
		t.Fatal(err)
	}
	if err := enqueueProjection(db, tenant, missing.ID); err != nil {
		t.Fatal(err)
	}
	task := projectionClaim{ProjectionTask: models.ProjectionTask{TenantID: tenant, CatalogEntryID: stale.ID}}
	doc, _, _, err := task.buildSearchDocument(db)
	if err != nil {
		t.Fatal(err)
	}
	doc.ResponsibilityNames = []string{"old department"}
	docs := auditDocuments{*doc, {ID: merged.ID.String(), TenantID: tenant}}
	report, err := AuditSearch(t.Context(), db, docs, tenant)
	if err != nil {
		t.Fatal(err)
	}
	if report.Expected != 2 || report.Indexed != 2 || report.OutstandingTasks != 1 ||
		report.Missing.WithOutstandingTask != 1 || report.Stale.WithOutstandingTask != 0 || report.Extra.WithOutstandingTask != 0 ||
		report.Missing.Count != 1 || !slices.Equal(report.Missing.Sample, []string{missing.ID.String()}) ||
		report.Stale.Count != 1 || !slices.Equal(report.Stale.Sample, []string{stale.ID.String()}) ||
		report.Extra.Count != 1 || !slices.Equal(report.Extra.Sample, []string{merged.ID.String()}) {
		t.Fatalf("unexpected report %+v", report)
	}
	var tasks []models.ProjectionTask
	if err := db.Where("tenant_id = ?", tenant).Find(&tasks).Error; err != nil || len(tasks) != 1 || tasks[0].Status != "pending" || tasks[0].CatalogEntryID != missing.ID {
		t.Fatalf("audit changed queue: %+v %v", tasks, err)
	}
	if err := db.Create(&[]models.ProjectionTask{
		{TenantID: tenant, CatalogEntryID: missing.ID, Projection: "search", Status: "processing"},
		{TenantID: tenant, CatalogEntryID: stale.ID, Projection: "search", Status: "processing"},
		{TenantID: tenant, CatalogEntryID: merged.ID, Projection: "search", Status: "pending"},
	}).Error; err != nil {
		t.Fatal(err)
	}
	report, err = AuditSearch(t.Context(), db, docs, tenant)
	if err != nil || report.OutstandingTasks != 4 || report.Missing.WithOutstandingTask != 1 || report.Stale.WithOutstandingTask != 1 || report.Extra.WithOutstandingTask != 1 {
		t.Fatalf("outstanding tasks per difference: %+v %v", report, err)
	}
	encoded, _ := json.Marshal(report)
	if strings.Contains(string(encoded), "old department") {
		t.Fatal("report leaked document content")
	}
}

func TestSearchAuditBatches(t *testing.T) {
	db := openCatalogServiceTestDB(t)
	var docs auditDocuments
	var ids []string
	for j := 0; j < auditPageSize+1; j++ {
		entry, _ := createEditableCatalogEntry(t, db, 19)
		ids = append(ids, entry.ID.String())
		docs = append(docs, CatalogSearchDocument{ID: entry.ID.String(), TenantID: 19})
	}
	slices.Sort(ids)
	report, err := AuditSearch(t.Context(), db, docs, 19)
	if err != nil || report.Expected != len(ids) || report.Indexed != len(ids) || report.Stale.Count != len(ids) || !slices.Equal(report.Stale.Sample, ids[:10]) {
		t.Fatalf("batch report: %+v %v", report, err)
	}
}

func TestSearchAuditRejectsInvalidScan(t *testing.T) {
	doc := CatalogSearchDocument{ID: uuid.NewString(), TenantID: 7}
	for name, docs := range map[string]auditDocuments{
		"duplicate": {doc, doc}, "wrong tenant": {{ID: doc.ID, TenantID: 8}}, "invalid ID": {{ID: "", TenantID: 7}},
	} {
		t.Run(name, func(t *testing.T) {
			if report, err := AuditSearch(t.Context(), nil, docs, 7); err == nil || report != nil {
				t.Fatalf("accepted %s", name)
			}
		})
	}
	if _, err := AuditSearch(t.Context(), nil, nil, 0); err == nil {
		t.Fatal("accepted unscoped audit")
	}
}

func TestSearchAuditOnlySearchesExistingIndex(t *testing.T) {
	for _, tc := range []struct{ provider, path, response string }{
		{"meilisearch", "/indexes/catalog_entries/search", `{"hits":[],"facetDistribution":{"tenant_id":{"7":1}}}`},
		{"elasticsearch", "/catalog_entries/_search", `{"timed_out":true,"hits":{"total":{"relation":"eq","value":0},"hits":[]}}`},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != tc.path {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.Error(w, "unexpected", 400)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, tc.response)
			}))
			defer server.Close()
			var reader auditReader
			var err error
			if tc.provider == "meilisearch" {
				reader, err = NewMeilisearchCatalogIndex(server.URL, "", "catalog_entries")
			} else {
				reader, err = NewElasticsearchCatalogIndex(server.URL, "", "", "catalog_entries")
			}
			if err != nil {
				t.Fatal(err)
			}
			if report, err := AuditSearch(t.Context(), nil, reader, 7); err == nil || report != nil || !strings.Contains(err.Error(), "incomplete") {
				t.Fatalf("partial response: %+v %v", report, err)
			}
		})
	}
}

func TestSearchAuditElasticsearchCursor(t *testing.T) {
	// One more document than a page. The second request must use the
	// last document's keyword ID, not an offset into the result window.
	const total = auditPageSize + 1
	id := func(n int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012d", n) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var query struct {
			After []string `json:"search_after"`
			Query struct{ Term map[string]int }
		}
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil || query.Query.Term["tenant_id"] != 7 {
			t.Errorf("unexpected tenant query %+v, %v", query, err)
		}
		start := 1
		if len(query.After) > 0 {
			if !slices.Equal(query.After, []string{id(auditPageSize)}) {
				t.Errorf("unexpected search_after %v", query.After)
			}
			start = total
		}
		var hits []map[string]any
		for n := start; n <= min(total, start+auditPageSize-1); n++ {
			hits = append(hits, map[string]any{"_id": id(n), "_source": CatalogSearchDocument{ID: id(n), TenantID: 7}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"hits": map[string]any{"total": map[string]any{"value": total, "relation": "eq"}, "hits": hits}})
	}))
	defer server.Close()
	reader, err := NewElasticsearchCatalogIndex(server.URL, "", "", "catalog_entries")
	if err != nil {
		t.Fatal(err)
	}
	seen, err := readIndexDigests(t.Context(), reader, 7)
	if err != nil || len(seen) != total {
		t.Fatalf("scanned %d documents: %v", len(seen), err)
	}
}

func TestMeilisearchAuditPartitionCoverage(t *testing.T) {
	// A window of one forces an immediate split. The tenant has two docs but
	// just one has a source_engine_id, so it has no value in the other facet.
	for _, tc := range []struct{ name, failure string }{
		{"complete", ""}, {"duplicate", "duplicate"}, {"changed partition", "incomplete"}, {"changed tenant", "coverage mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := CatalogSearchDocument{ID: uuid.NewString(), TenantID: 7, SourceEngineID: 3}
			second := CatalogSearchDocument{ID: uuid.NewString(), TenantID: 7}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Filter string
					Facets []string
					Limit  int
				}
				if r.Method != http.MethodPost || r.URL.Path != "/indexes/catalog_entries/search" || json.NewDecoder(r.Body).Decode(&req) != nil {
					t.Error("expected only a search for the existing index")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				doc, count := first, 2
				switch req.Filter {
				case "tenant_id = 7":
					if req.Limit == 1 && len(req.Facets) == 1 && tc.name == "changed tenant" {
						count++
					}
				case `tenant_id = 7 AND (source_engine_id IN ["3"])`:
					count = 1
				case `tenant_id = 7 AND NOT (source_engine_id IN ["3"])`:
					doc, count = second, 1
					if tc.name == "duplicate" {
						doc = first
					}
					if tc.name == "changed partition" {
						count++
					}
				default:
					t.Errorf("unexpected partition %q", req.Filter)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(meiliAuditPage{Hits: []CatalogSearchDocument{doc}, Facets: map[string]map[string]int{"tenant_id": {"7": count}, "source_engine_id": {"3": 1}}})
			}))
			defer server.Close()
			reader, err := NewMeilisearchCatalogIndex(server.URL, "", "catalog_entries")
			if err != nil {
				t.Fatal(err)
			}
			docs, err := readIndexDigests(t.Context(), reader, 7)
			if tc.failure == "" {
				if err != nil || len(docs) != 2 {
					t.Fatalf("incomplete result: %d docs %v", len(docs), err)
				}
			} else if docs != nil || err == nil || !strings.Contains(err.Error(), tc.failure) {
				t.Fatalf("partial scan: %d docs %v", len(docs), err)
			}
		})
	}
}
