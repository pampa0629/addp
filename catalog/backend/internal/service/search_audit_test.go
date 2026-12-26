package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/addp/catalog/internal/models"
	"github.com/google/uuid"
	"github.com/meilisearch/meilisearch-go"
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
			reader, err = NewElasticsearchCatalogIndex(server.URL, "", "", "catalog_entries")
			if err != nil {
				t.Fatal(err)
			}
			if report, err := AuditSearch(t.Context(), nil, reader, 7); err == nil || report != nil || !strings.Contains(err.Error(), "incomplete") {
				t.Fatalf("partial response: %+v %v", report, err)
			}
		})
	}
}

func TestMeilisearchCatalogAuditReaderFetchesAllPagesWithTenantFilter(t *testing.T) {
	const total = auditPageSize + 1
	ids := make([]string, total)
	for n := range ids {
		ids[n] = fmt.Sprintf("00000000-0000-0000-0000-%012d", n+1)
	}
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Method != http.MethodPost || r.URL.Path != "/indexes/catalog_entries/documents/fetch" {
			t.Errorf("unexpected read-only request %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		var query struct {
			Offset int64    `json:"offset"`
			Limit  int64    `json:"limit"`
			Fields []string `json:"fields"`
			Filter string   `json:"filter"`
			Sort   []string `json:"sort"`
		}
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
			t.Errorf("decode documents/fetch request: %v", err)
		}
		if query.Limit != auditPageSize || query.Filter != "tenant_id = 7" || !slices.Equal(query.Sort, []string{"id"}) || !slices.Contains(query.Fields, "responsibility_names") {
			t.Errorf("unsafe or incomplete documents/fetch query: %+v", query)
		}
		start := int(query.Offset)
		end := min(total, start+auditPageSize)
		results := make([]CatalogSearchDocument, 0, max(0, end-start))
		for _, id := range ids[start:end] {
			results = append(results, CatalogSearchDocument{ID: id, TenantID: 7})
		}
		_ = json.NewEncoder(w).Encode(meilisearch.DocumentsResult{Results: encodeAuditHits(results), Offset: query.Offset, Limit: query.Limit, Total: total})
	}))
	defer server.Close()

	keyPath := filepath.Join(t.TempDir(), "catalog-audit-key")
	if err := os.WriteFile(keyPath, []byte(strings.Repeat("a", 64)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADDP_INFRA_SEARCH_PROVIDER", "meilisearch")
	t.Setenv("MEILISEARCH_URL", server.URL)
	t.Setenv("ADDP_MEILISEARCH_CATALOG_AUDIT_KEY_FILE", keyPath)
	t.Setenv("ADDP_MEILISEARCH_CATALOG_AUDIT_KEY", "")
	reader, err := OpenCatalogSearchAuditReader("catalog_entries")
	if err != nil {
		t.Fatal(err)
	}
	seen, err := readIndexDigests(t.Context(), reader, 7)
	if err != nil || len(seen) != total || requests != 3 {
		t.Fatalf("read-only audit fetched %d documents in %d requests: %v", len(seen), requests, err)
	}
}

func TestOpenCatalogSearchAuditReaderRequiresPrivateKeyFile(t *testing.T) {
	t.Setenv("ADDP_INFRA_SEARCH_PROVIDER", "meilisearch")
	t.Setenv("MEILISEARCH_URL", "http://meilisearch.invalid")
	t.Setenv("ADDP_MEILISEARCH_CATALOG_AUDIT_KEY_FILE", "")
	t.Setenv("ADDP_MEILISEARCH_CATALOG_AUDIT_KEY", strings.Repeat("a", 64))
	if _, err := OpenCatalogSearchAuditReader("catalog_entries"); err == nil || !strings.Contains(err.Error(), "key file required") {
		t.Fatalf("accepted direct audit key or returned wrong error: %v", err)
	}
	keyPath := filepath.Join(t.TempDir(), "catalog-audit-key")
	if err := os.WriteFile(keyPath, []byte(strings.Repeat("a", 64)), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ADDP_MEILISEARCH_CATALOG_AUDIT_KEY_FILE", keyPath)
	t.Setenv("ADDP_MEILISEARCH_CATALOG_AUDIT_KEY", "")
	if _, err := OpenCatalogSearchAuditReader("catalog_entries"); err == nil || !strings.Contains(err.Error(), "private regular file") {
		t.Fatalf("accepted non-private key file: %v", err)
	}
}

func encodeAuditHits(docs []CatalogSearchDocument) meilisearch.Hits {
	hits := make(meilisearch.Hits, 0, len(docs))
	for _, doc := range docs {
		raw, err := json.Marshal(doc)
		if err != nil {
			panic(err)
		}
		var hit meilisearch.Hit
		if err := json.Unmarshal(raw, &hit); err != nil {
			panic(err)
		}
		hits = append(hits, hit)
	}
	return hits
}

func TestSearchAuditElasticsearchCursor(t *testing.T) {
	// One more document than a page. The second request must use the
	// last document's keyword ID, not an offset into the result window.
	const total = auditPageSize + 1
	id := func(n int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012d", n) }
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var query struct {
			After []string `json:"search_after"`
			Query struct{ Term map[string]int }
		}
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil || query.Query.Term["tenant_id"] != 7 {
			t.Errorf("unexpected tenant query %+v, %v", query, err)
		}
		start := 1
		if len(query.After) > 0 {
			if requests == 2 {
				if !slices.Equal(query.After, []string{id(auditPageSize)}) {
					t.Errorf("unexpected search_after %v", query.After)
				}
				start = total
			} else {
				if !slices.Equal(query.After, []string{id(total)}) {
					t.Errorf("unexpected final search_after %v", query.After)
				}
				start = total + 1
			}
		}
		hits := make([]map[string]any, 0)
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
