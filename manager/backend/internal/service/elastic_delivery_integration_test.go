package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/infra/search/elasticsearch"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/repository"
	"github.com/google/uuid"
)

// Exercise response loss after Elasticsearch has acknowledged the actual bulk
// mutation. Only the client-facing response is replaced.
func TestElasticsearchManagerDeliveryProof(t *testing.T) {
	if os.Getenv("ADDP_PLATFORM_MANAGER_SEARCH_TEST") != "1" {
		t.Skip("requires the disposable platform Manager Elasticsearch")
	}
	upstream, err := url.Parse(os.Getenv("ELASTICSEARCH_ENDPOINT"))
	if err != nil || upstream.Host == "" {
		t.Fatal("missing Elasticsearch endpoint")
	}
	var drop, dropped atomic.Bool
	var writes atomic.Int32
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	proxy.ModifyResponse = func(r *http.Response) error {
		if strings.HasSuffix(r.Request.URL.Path, "/_bulk") {
			writes.Add(1)
			if r.StatusCode == 200 && drop.Swap(false) {
				dropped.Store(true)
				return errors.New("discard acknowledged response")
			}
		}
		return nil
	}
	server := httptest.NewServer(proxy)
	t.Cleanup(server.Close)
	client, err := elasticsearch.New(server.URL, "elastic", os.Getenv("ELASTICSEARCH_PASSWORD"))
	if err != nil {
		t.Fatal(err)
	}
	idx := elasticProofIndex{client: client, index: "manager_proof_" + uuid.NewString()}
	ctx := t.Context()
	writer := elasticContentWriter{idx, "generation-1"}
	if err := writer.initialize(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Request(context.Background(), "DELETE", idx.path(), nil, nil); err != nil {
			t.Error(err)
		}
	})
	op := func(kind string, members ...string) elasticDelivery {
		return elasticDelivery{ID: uuid.NewString(), Tenant: 7, Epoch: "generation-1", Index: idx.index, Kind: kind, Members: members}
	}
	doc := func(id string) map[string]any {
		return map[string]any{"id": id, "document_id": id, "tenant_id": 7, "content": "original", "engine_id": 3}
	}
	submitLost := func(d elasticDelivery, payload map[string]map[string]any) {
		t.Helper()
		drop.Store(true)
		dropped.Store(false)
		if err := idx.submit(ctx, d, payload); err == nil || !dropped.Load() {
			t.Fatalf("expected lost acknowledged bulk: %v", err)
		}
		before := writes.Load()
		uid, when, err := idx.recover(ctx, d)
		if err != nil || uid < 0 || when.IsZero() {
			t.Fatalf("recover acknowledged operation: %d %v %v", uid, when, err)
		}
		uid2, when2, err := idx.recover(ctx, d)
		if err != nil || uid2 != uid || !when2.Equal(when) || writes.Load() != before {
			t.Fatalf("recovery changed receipt or submitted another bulk: %v", err)
		}
	}
	read := func(id string) map[string]any {
		t.Helper()
		var result struct {
			Source map[string]any `json:"_source"`
		}
		if err := client.Request(ctx, "GET", idx.path()+"/_doc/"+id, nil, &result); err != nil {
			t.Fatal(err)
		}
		return result.Source
	}
	t.Run("lost_response_write_purge_delete", func(t *testing.T) {
		write := op(repository.IndexDeliveryWrite, "a", "b")
		payload := map[string]map[string]any{"a": doc("a"), "b": doc("b")}
		submitLost(write, payload)
		for _, id := range write.Members {
			if read(id)["content"] != "original" {
				t.Fatal("missing original content", id)
			}
		}
		wrong := write
		wrong.Epoch = "generation-2"
		if _, _, err := idx.recover(ctx, wrong); !errors.Is(err, repository.ErrContentIndexIsolated) {
			t.Fatal("epoch mismatch accepted", err)
		}
		wrong = write
		wrong.Members = []string{"a"}
		if _, _, err := idx.recover(ctx, wrong); !errors.Is(err, repository.ErrContentIndexIsolated) {
			t.Fatal("member mismatch accepted", err)
		}
		purge := op(repository.IndexDeliveryPurge, "a")
		technical := doc("a")
		delete(technical, "content")
		submitLost(purge, map[string]map[string]any{"a": technical})
		if r := read("a"); r["content"] != nil || r["engine_id"] != float64(3) {
			t.Fatal("purge retained content or lost technical identity")
		}
		n := writes.Load()
		if err := idx.submit(ctx, write, payload); err == nil || writes.Load() != n {
			t.Fatal("duplicate operation issued a second bulk")
		}
		if r := read("a"); r["content"] != nil {
			t.Fatal("duplicate restored content")
		}
		if _, _, err := idx.recover(ctx, write); !errors.Is(err, repository.ErrContentIndexIsolated) {
			t.Fatal("stale write still certified", err)
		}
		remove := op(repository.IndexDeliveryDelete, "a", "b")
		submitLost(remove, map[string]map[string]any{"a": nil, "b": nil})
		for _, id := range remove.Members {
			r := read(id)
			if len(r) != 1 || r["addp_delivery"] == nil {
				t.Fatal("delete retained projection", id)
			}
		}
	})
	t.Run("filtered_delete_recovers_original_members", func(t *testing.T) {
		put := op(repository.IndexDeliveryWrite, "keep", "remove")
		keep, remove := doc("keep"), doc("remove")
		keep["schema"], remove["schema"] = "other", "requested"
		keep["search_ordinal"], remove["search_ordinal"] = 1, 2
		if err := idx.submit(ctx, put, map[string]map[string]any{"keep": keep, "remove": remove}); err != nil {
			t.Fatal(err)
		}
		scope := ContentDocumentDeleteScope{EngineID: 3, Schema: "requested"}
		selector, err := writer.deleteSelector(7, scope)
		if err != nil {
			t.Fatal(err)
		}
		id := uuid.NewString()
		d := &models.ContentIndexDelivery{ID: id, TaskCorrelation: id, IndexName: idx.index, Kind: repository.IndexDeliveryDelete, TenantID: 7, Filter: selector}
		drop.Store(true)
		dropped.Store(false)
		if _, err := writer.dispatch(ctx, d, nil); err == nil || !dropped.Load() {
			t.Fatal("acknowledged delete response should have been lost", err)
		}
		n := writes.Load()
		receipt, err := writer.find(ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		d.TaskUID = &receipt.uid
		d.TaskEnqueuedAt = receipt.at.UTC().Format(time.RFC3339Nano)
		status, err := writer.status(ctx, d)
		if err != nil || status != repository.IndexDeliverySucceeded || writes.Load() != n {
			t.Fatalf("read-only recovery %q %v", status, err)
		}
		if read("keep")["content"] != "original" || len(read("remove")) != 1 {
			t.Fatal("filter deleted the wrong members")
		}
		d.Filter, err = writer.deleteSelector(7, ContentDocumentDeleteScope{EngineID: 3, Schema: "other"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.find(ctx, d); !errors.Is(err, repository.ErrContentIndexIsolated) {
			t.Fatal("changed deletion scope accepted", err)
		}
	})
	t.Run("partial_bulk_isolated", func(t *testing.T) {
		d := op(repository.IndexDeliveryWrite, "c", "d")
		bad := doc("d")
		bad["search_ordinal"] = "not-a-number"
		if err := idx.submit(ctx, d, map[string]map[string]any{"c": doc("c"), "d": bad}); err == nil {
			t.Fatal("partial bulk succeeded")
		}
		if read("c")["content"] != "original" {
			t.Fatal("expected a committed first item")
		}
		n := writes.Load()
		if _, _, err := idx.recover(ctx, d); !errors.Is(err, repository.ErrContentIndexIsolated) || writes.Load() != n {
			t.Fatal("partial operation improperly recovered", err)
		}
	})
	t.Run("whole_index_maintenance", func(t *testing.T) {
		ctx := t.Context()
		index := elasticProofIndex{client, "manager_maintenance_" + uuid.NewString()}
		w := elasticContentWriter{index, "epoch"}
		if err := w.initialize(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := client.Request(context.Background(), "DELETE", index.path(), nil, nil); err != nil {
				t.Error(err)
			}
		})
		e := elasticSearchMaintenance{index}
		physical, err := e.physicalIndex(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		payload := make(map[string]map[string]any)
		for i := 1; i <= maintenancePageSize+1; i++ {
			id := fmt.Sprintf("order-%03d", i)
			ids = append(ids, id)
			payload[id] = doc(id)
			payload[id]["search_ordinal"] = i
		}
		receipt := elasticDelivery{ID: uuid.NewString(), Tenant: 7, Epoch: "epoch", Index: index.index, Kind: repository.IndexDeliveryWrite, Members: ids}
		if err := index.submit(ctx, receipt, payload); err != nil {
			t.Fatal(err)
		}
		for _, action := range []string{"rebuild", "clear"} {
			op := &repository.SearchMaintenance{ID: uuid.NewString(), Action: action}
			page := maintenancePage{IndexUUID: physical}
			for done := 0; done < len(ids); {
				members, total, err := e.nextMembers(ctx, page.After)
				want := len(ids)
				if action == "clear" {
					want -= done
				}
				if err != nil || total != int64(want) || len(members) == 0 {
					t.Fatalf("%s batch: count=%d err=%v", action, total, err)
				}
				for i, m := range members {
					if m.ID != ids[done+i] || m.Ordinal != int64(done+i+1) {
						t.Fatalf("wrong member %+v", m)
					}
				}
				page.Members = members
				drop.Store(true)
				dropped.Store(false)
				if err := e.apply(ctx, op, page); err == nil || !dropped.Load() {
					t.Fatal("acknowledged response was not lost", err)
				}
				n := writes.Load()
				if err := e.confirm(ctx, op, page); err != nil || writes.Load() != n {
					t.Fatal("could not recover original operation read-only", err)
				}
				wrong := *op
				wrong.ID = uuid.NewString()
				if err := e.confirm(ctx, &wrong, page); !errors.Is(err, repository.ErrContentIndexIsolated) {
					t.Fatal("unrelated proof accepted", err)
				}
				done += len(members)
				page.After = members[len(members)-1].ID
			}
			var doc struct {
				Source map[string]any `json:"_source"`
			}
			if err := client.Request(ctx, "GET", index.path()+"/_doc/"+ids[0], nil, &doc); err != nil {
				t.Fatal(err)
			}
			if action == "rebuild" {
				if doc.Source["content"] != "original" || doc.Source["search_ordinal"] != float64(1) {
					t.Fatal("rebuild changed original projection")
				}
			} else {
				rows, total, err := e.nextMembers(ctx, "")
				if err != nil || len(rows) != 0 || total != 0 || len(doc.Source) != 2 {
					t.Fatal("clear retained domain data", total, err)
				}
			}
		}

	})

}

func TestManagerDeliveryRejectsInvalidScopeBeforeES(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	defer srv.Close()
	c, err := elasticsearch.New(srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	idx := elasticProofIndex{client: c, index: "manager"}
	for _, tc := range []struct {
		id      string
		members []string
		doc     map[string]any
	}{
		{"a", []string{"a"}, map[string]any{"id": "a", "document_id": "a", "tenant_id": 9}},
		{"a", []string{"a"}, map[string]any{"id": "a", "document_id": "other", "tenant_id": 7}},
		{"a", []string{"a", "a"}, nil},
		{elasticReceiptPrefix + "reserved", []string{elasticReceiptPrefix + "reserved"}, nil},
	} {
		d := elasticDelivery{ID: uuid.NewString(), Index: "manager", Epoch: "epoch", Kind: repository.IndexDeliveryWrite, Tenant: 7, Members: tc.members}
		err := idx.submit(t.Context(), d, map[string]map[string]any{tc.id: tc.doc})
		if !errors.Is(err, repository.ErrContentIndexIsolated) || called {
			t.Fatalf("invalid scope reached provider: %v", err)
		}
	}
}
