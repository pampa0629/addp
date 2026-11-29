package service

import (
	"context"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/addp/common/infra/search/elasticsearch"
	"github.com/google/uuid"
	"github.com/meilisearch/meilisearch-go"
)

func TestPlatformManagerCandidateIdentityIndexes(t *testing.T) {
	if os.Getenv("ADDP_PLATFORM_MANAGER_SEARCH_TEST") != "1" {
		t.Skip("requires the disposable platform Manager search providers")
	}
	index := "manager_identity_" + uuid.NewString()
	var docs []map[string]any
	var ids []searchIdentity
	for n, scope := range [][2]uint{{7, 3}, {7, 4}, {9, 3}, {7, 3}} {
		var id searchIdentity
		id[0] = byte(n + 1)
		ids = append(ids, id)
		name := searchIdentityString(id)
		docs = append(docs, map[string]any{"id": name, "document_id": name, "tenant_id": scope[0], "engine_id": scope[1]})
	}
	check := func(t *testing.T, reader candidateIdentityIndex) {
		t.Helper()
		for _, engine := range []uint{0, 3} {
			session := searchSession{tenant: 7, engine: engine, service: &HybridSearchService{candidateIndex: reader}}
			rows, err := session.identities(t.Context(), ids[:3])
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, row := range rows {
				got = append(got, row.ID)
			}
			slices.Sort(got)
			want := []string{searchIdentityString(ids[0])}
			if engine == 0 {
				want = append(want, searchIdentityString(ids[1]))
			}
			if !slices.Equal(got, want) {
				t.Fatalf("engine %d: got %v, want %v", engine, got, want)
			}
		}
	}
	t.Run("elasticsearch", func(t *testing.T) {
		client, err := elasticsearch.New(os.Getenv("ELASTICSEARCH_ENDPOINT"), "elastic", os.Getenv("ELASTICSEARCH_PASSWORD"))
		if err != nil {
			t.Fatal(err)
		}
		// Use explicit field mappings, for the Manager identity filters.
		mapping := map[string]any{"mappings": map[string]any{"properties": map[string]any{
			"id": map[string]string{"type": "keyword"}, "document_id": map[string]string{"type": "keyword"},
			"tenant_id": map[string]string{"type": "long"}, "engine_id": map[string]string{"type": "long"},
		}}}
		path := "/" + index
		if err := client.Request(t.Context(), http.MethodPut, path, mapping, nil); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := client.Request(context.Background(), http.MethodDelete, path, nil, nil); err != nil {
				t.Error(err)
			}
		})
		for _, doc := range docs {
			if err := client.Request(t.Context(), http.MethodPut, path+"/_doc/"+doc["id"].(string)+"?refresh=true", doc, nil); err != nil {
				t.Fatal(err)
			}
		}
		check(t, elasticCandidateIndex{client, index})
	})
	t.Run("meilisearch", func(t *testing.T) {
		client := meilisearch.New(os.Getenv("MEILISEARCH_ENDPOINT"), meilisearch.WithAPIKey(os.Getenv("MEILISEARCH_TEST_KEY")), meilisearch.DisableRetries())
		wait := func(task *meilisearch.TaskInfo, err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			final, err := client.WaitForTaskWithContext(ctx, task.TaskUID, 20*time.Millisecond)
			if err != nil || final == nil || final.Status != meilisearch.TaskStatusSucceeded {
				t.Fatalf("index fixture task: %v %v", final, err)
			}
		}
		wait(client.CreateIndexWithContext(t.Context(), &meilisearch.IndexConfig{Uid: index, PrimaryKey: "id"}))
		t.Cleanup(func() { wait(client.DeleteIndexWithContext(context.Background(), index)) })
		idx := client.Index(index)
		fields := []any{"tenant_id", "engine_id", "document_id"}
		wait(idx.UpdateFilterableAttributes(&fields))
		wait(idx.AddDocuments(docs, nil))
		check(t, meiliCandidateIndex{idx})
	})
}
