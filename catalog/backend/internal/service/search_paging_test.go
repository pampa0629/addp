package service

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

func TestSearchPagesAcrossFilteredCandidates(t *testing.T) {
	for _, provider := range []string{"meilisearch", "elasticsearch"} {
		t.Run(provider, func(t *testing.T) {
			db := openCatalogServiceTestDB(t)
			first, _ := createEditableCatalogEntry(t, db, 7)
			last, _ := createEditableCatalogEntry(t, db, 7)
			hits := make([]map[string]any, catalogSearchBatchSize)
			for i := range hits {
				id := uuid.New()
				if i == 0 {
					id = first.ID
				}
				hits[i] = map[string]any{"id": id, "_id": id, "sort": []any{1.25, 1740000000000, id}}
			}
			if provider == "meilisearch" {
				// Invalid IDs count toward the provider offset, never toward the visible total.
				hits[1]["id"] = "invalid-uuid"
				hits[2]["id"] = uuid.Nil
			}
			var failSecondBatch, malformed atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Limit  int      `json:"limit"`
					Offset int      `json:"offset"`
					Fields []string `json:"attributesToRetrieve"`
					Size   int      `json:"size"`
					After  []any    `json:"search_after"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				next := []map[string]any{{"id": first.ID, "_id": first.ID}, {"id": last.ID, "_id": last.ID}}
				page := hits
				if provider == "meilisearch" {
					if req.Limit != len(hits) || !slices.Equal(req.Fields, []string{"id"}) {
						t.Errorf("unexpected Meilisearch request %+v", req)
					}
					if malformed.Load() {
						_ = json.NewEncoder(w).Encode(map[string]any{"hits": []any{hits[0], map[string]any{"id": 42}}})
						return
					}
					if req.Offset != 0 {
						if req.Offset != len(hits) {
							t.Errorf("offset = %d", req.Offset)
						}
						if failSecondBatch.Load() {
							w.WriteHeader(http.StatusServiceUnavailable)
							return
						}
						page = next
					}
					// A low estimate must not truncate the candidate stream.
					_ = json.NewEncoder(w).Encode(map[string]any{"hits": page, "estimatedTotalHits": 1})
					return
				}
				if req.Size != len(hits) {
					t.Errorf("size = %d", req.Size)
				}
				if malformed.Load() {
					page = slices.Clone(hits)
					page[len(page)-1] = map[string]any{"_id": last.ID, "sort": []any{1.25, 1740000000000}}
				}
				if req.After != nil {
					if len(req.After) != 3 || req.After[0] != 1.25 || req.After[1] != float64(1740000000000) || req.After[2] != hits[len(hits)-1]["id"].(uuid.UUID).String() {
						t.Errorf("search_after = %v", req.After)
					}
					page = next
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"timed_out": req.After != nil && failSecondBatch.Load(),
					"hits":      map[string]any{"hits": page},
				})
			}))
			defer server.Close()
			var index CatalogSearchResolver
			if provider == "meilisearch" {
				engine, err := NewMeilisearchCatalogIndex(server.URL, "", "catalog_entries")
				if err != nil {
					t.Fatal(err)
				}
				engine.ready = true
				index = engine
			} else {
				engine, err := NewElasticsearchCatalogIndex(server.URL, "test", "test", "catalog_entries")
				if err != nil {
					t.Fatal(err)
				}
				engine.ready = true
				index = engine
			}
			svc := NewEntryService(db, nil, nil).WithSearch(index)
			filter := EntryListFilter{View: EntryViewInventory, Search: "orders", Page: 1, PageSize: 2}
			got, err := svc.List(t.Context(), 7, EntryAccess{Inventory: true}, filter)
			if err != nil || got.Total != 2 || len(got.Data) != 2 || got.Data[0].ID != first.ID || got.Data[1].ID != last.ID {
				t.Fatalf("page=%+v err=%v", got, err)
			}
			failSecondBatch.Store(true)
			got, err = svc.List(t.Context(), 7, EntryAccess{Inventory: true}, filter)
			if got != nil || !errors.Is(err, ErrSearchUnavailable) {
				t.Fatalf("partial page=%+v err=%v", got, err)
			}
			failSecondBatch.Store(false)
			malformed.Store(true)
			got, err = svc.List(t.Context(), 7, EntryAccess{Inventory: true}, filter)
			if got != nil || !errors.Is(err, ErrSearchUnavailable) {
				t.Fatalf("malformed search response returned page=%+v err=%v", got, err)
			}
		})
	}
}
