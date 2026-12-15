package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/infra/search/elasticsearch"
	"github.com/addp/manager/internal/repository"
	"github.com/meilisearch/meilisearch-go"
	"net/url"
	"strings"
)

type technicalIndexDocument struct {
	commonClient.ManagerContentDocument
	SearchOrdinal int64  `json:"search_ordinal"`
	ID            string `json:"id"`
	TenantID      int64  `json:"tenant_id"`
}
type indexDocumentIdentity struct {
	ID         string `json:"id"`
	DocumentID string `json:"document_id"`
	Tenant     uint   `json:"tenant_id"`
	Engine     uint   `json:"engine_id"`
}

var inventoryFields = []string{"id", "document_id", "tenant_id", "engine_id"}

type keywordDocumentPage struct {
	Offset, Limit, Total int64
	Results              []map[string]json.RawMessage
}

func (m meiliKeywordIndex) technical(ctx context.Context, id string, fields []string, dst *technicalIndexDocument) (bool, error) {
	err := m.client.Index(m.index).GetDocumentWithContext(ctx, id, &meilisearch.DocumentQuery{Fields: fields}, dst)
	var api *meilisearch.Error
	if errors.As(err, &api) && api.StatusCode == 404 && (api.MeilisearchApiError.Code == "document_not_found" || api.MeilisearchApiError.Code == "index_not_found") {
		return false, nil
	}
	return err == nil, err
}
func (e elasticKeywordIndex) technical(ctx context.Context, id string, fields []string, dst *technicalIndexDocument) (bool, error) {
	var res struct {
		ID     string `json:"_id"`
		Index  string `json:"_index"`
		Found  bool
		Source struct {
			technicalIndexDocument
			Marker struct {
				Tenant int64
				Digest string
			} `json:"addp_delivery"`
		} `json:"_source"`
	}
	query := url.Values{}
	query.Set("_source_includes", strings.Join(fields, ",")+",addp_delivery")
	err := e.client.Request(ctx, "GET", "/"+url.PathEscape(e.index)+"/_doc/"+url.PathEscape(id)+"?"+query.Encode(), nil, &res)
	var remote *elasticsearch.ResponseError
	if errors.As(err, &remote) && remote.Status == 404 && remote.Type == "" {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !res.Found || res.Index != e.index || res.ID != id {
		return false, repository.ErrContentIndexIsolated
	}
	if res.Source.ID == "" {
		if res.Source.Marker.Tenant <= 0 || len(res.Source.Marker.Digest) != 64 || res.Source.TenantID != 0 || res.Source.DocumentID != "" {
			return false, repository.ErrContentIndexIsolated
		}
		// A completed deletion has no remaining domain projection. Its tenant
		// marker is checked under sequence-number control before any new effect.
		return false, nil
	}
	*dst = res.Source.technicalIndexDocument
	return true, nil
}
func (m meiliKeywordIndex) missingOrdinals(ctx context.Context) ([]indexDocumentIdentity, int64, error) {
	var page meilisearch.DocumentsResult
	err := m.client.Index(m.index).GetDocumentsWithContext(ctx, &meilisearch.DocumentsQuery{Limit: 100, Filter: "search_ordinal NOT EXISTS OR search_ordinal <= 0", Fields: inventoryFields}, &page)
	if err != nil {
		return nil, 0, err
	}
	var docs []indexDocumentIdentity
	err = page.Results.DecodeInto(&docs)
	return docs, page.Total, err
}
func (m meiliKeywordIndex) inventory(ctx context.Context, tenant uint, offset, limit int64, _ string) (keywordDocumentPage, error) {
	var page meilisearch.DocumentsResult
	err := m.client.Index(m.index).GetDocumentsWithContext(ctx, &meilisearch.DocumentsQuery{Offset: offset, Limit: limit, Fields: inventoryFields, Filter: fmt.Sprintf("tenant_id = %d", tenant)}, &page)
	res := keywordDocumentPage{Offset: page.Offset, Limit: page.Limit, Total: page.Total}
	for _, hit := range page.Results {
		res.Results = append(res.Results, hit)
	}
	return res, err
}
func (e elasticKeywordIndex) identityPage(ctx context.Context, query map[string]any, offset, limit int64, after string) (keywordDocumentPage, error) {
	body := map[string]any{"query": query, "_source": inventoryFields, "size": limit, "sort": []string{"document_id"}, "track_total_hits": true}
	if after != "" {
		body["search_after"] = []string{after}
	}
	var response struct {
		TimedOut *bool                 `json:"timed_out"`
		Shards   struct{ Failed *int } `json:"_shards"`
		Hits     struct {
			Total struct {
				Relation string
				Value    int64
			}
			Hits []struct {
				ID     string                     `json:"_id"`
				Source map[string]json.RawMessage `json:"_source"`
				Sort   []string
			}
		}
	}
	err := e.client.Request(ctx, "POST", "/"+url.PathEscape(e.index)+"/_search?allow_partial_search_results=false", body, &response)
	if err != nil {
		return keywordDocumentPage{}, err
	}
	if response.TimedOut == nil || *response.TimedOut || response.Shards.Failed == nil || *response.Shards.Failed != 0 || response.Hits.Total.Relation != "eq" {
		return keywordDocumentPage{}, ErrContentInventoryIncomplete
	}
	res := keywordDocumentPage{Offset: offset, Limit: limit, Total: response.Hits.Total.Value}
	for _, hit := range response.Hits.Hits {
		var id string
		if json.Unmarshal(hit.Source["document_id"], &id) != nil || id != hit.ID || len(hit.Sort) != 1 || hit.Sort[0] != id || id <= after {
			return keywordDocumentPage{}, ErrContentInventoryIncomplete
		}
		after = id
		res.Results = append(res.Results, hit.Source)
	}
	return res, nil
}
func (e elasticKeywordIndex) inventory(ctx context.Context, tenant uint, offset, limit int64, after string) (keywordDocumentPage, error) {
	return e.identityPage(ctx, map[string]any{"term": map[string]uint{"tenant_id": tenant}}, offset, limit, after)
}
func (e elasticKeywordIndex) missingOrdinals(ctx context.Context) ([]indexDocumentIdentity, int64, error) {
	// Receipts and deletion markers never have a domain identity.
	q := map[string]any{"bool": map[string]any{"filter": map[string]any{"exists": map[string]string{"field": "document_id"}}, "must_not": map[string]any{"range": map[string]any{"search_ordinal": map[string]int{"gt": 0}}}}}
	page, err := e.identityPage(ctx, q, 0, 100, "")
	if err != nil {
		return nil, 0, err
	}
	docs := make([]indexDocumentIdentity, 0, len(page.Results))
	for _, hit := range page.Results {
		raw, err := json.Marshal(hit)
		if err != nil {
			return nil, 0, err
		}
		var doc indexDocumentIdentity
		if err := json.Unmarshal(raw, &doc); err != nil {
			return nil, 0, err
		}
		docs = append(docs, doc)
	}
	return docs, page.Total, nil
}
