package service

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/addp/common/infra/search/elasticsearch"
)

func TestElasticCandidateLookupForAuthorization(t *testing.T) {
	id := strings.Repeat("12", len(searchIdentity{}))
	identity, ok := decodeSearchIdentity(id)
	if !ok {
		t.Fatal("invalid test identity")
	}
	var want []map[string]any
	if err := json.Unmarshal([]byte(`[{"ids":{"values":["`+id+`"]}},{"term":{"tenant_id":7}},{"term":{"engine_id":3}}]`), &want); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, property string
		value          any
		reject         bool
	}{
		{name: "requested identity"},
		{name: "different tenant", property: "tenant_id", value: 9, reject: true},
		{name: "different engine", property: "engine_id", value: 6, reject: true},
		{name: "wrong document", property: "document_id", value: strings.Repeat("34", len(identity)), reject: true},
		{name: "different physical ID", property: "id", value: "other", reject: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/manager-test/_search" || r.URL.Query().Get("allow_partial_search_results") != "false" {
					t.Errorf("unexpected request %s", r.URL)
				}
				var req struct {
					Size   int
					Fields []string `json:"_source"`
					Query  struct {
						Bool struct{ Filter []map[string]any }
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				if req.Size != 1 || !reflect.DeepEqual(req.Fields, candidateIdentityFields) || !reflect.DeepEqual(req.Query.Bool.Filter, want) {
					t.Errorf("unexpected identity projection or filters: %+v", req)
				}
				row := map[string]any{"id": id, "document_id": id, "tenant_id": 7, "engine_id": 3}
				if test.property != "" {
					row[test.property] = test.value
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{
					"timed_out": false, "_shards": map[string]any{"failed": 0},
					"hits": map[string]any{"total": map[string]any{"value": 1, "relation": "eq"}, "hits": []map[string]any{{"_id": id, "_source": row}}},
				})
			}))
			defer server.Close()
			client, err := elasticsearch.New(server.URL, "", "")
			if err != nil {
				t.Fatal(err)
			}
			s := searchSession{tenant: 7, engine: 3, service: &HybridSearchService{candidateIndex: elasticCandidateIndex{client, "manager-test"}}}
			rows, err := s.identities(t.Context(), []searchIdentity{identity})
			if test.reject {
				if !errors.Is(err, ErrSearchVisibilityUnavailable) || len(rows) != 0 {
					t.Fatalf("expected rejection, got %v, %v", rows, err)
				}
			} else if err != nil || len(rows) != 1 || rows[0].ID != id {
				t.Fatalf("expected requested identity, got %v, %v", rows, err)
			}
		})
	}
}
