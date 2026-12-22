package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/meilisearch/meilisearch-go"
)

// Read the existing index directly. Health and user search both call
// ensureIndex, which may create the index or change its settings.
const auditPageSize = 200

type auditCursor struct {
	offset int
	after  string
}

type auditReader interface {
	auditPage(context.Context, int64, auditCursor) ([]CatalogSearchDocument, int, error)
}

func (i *MeilisearchCatalogIndex) auditPage(ctx context.Context, tenantID int64, cursor auditCursor) ([]CatalogSearchDocument, int, error) {
	// The Catalog key can search but cannot browse documents. An empty query
	// with just the tenant filter includes inventory and merged residues.
	raw, err := i.client.Index(i.indexName).SearchRawWithContext(ctx, "", &meilisearch.SearchRequest{
		Filter: fmt.Sprintf("tenant_id = %d", tenantID), Facets: []string{"tenant_id"},
		Limit: auditPageSize, Offset: int64(cursor.offset),
	})
	if err != nil {
		return nil, 0, err
	}
	var page struct {
		Hits   []CatalogSearchDocument `json:"hits"`
		Facets struct {
			Tenant map[string]int `json:"tenant_id"`
		} `json:"facetDistribution"`
	}
	if err := json.Unmarshal(*raw, &page); err != nil {
		return nil, 0, err
	}
	if page.Hits == nil || page.Facets.Tenant == nil {
		return nil, 0, errors.New("missing Catalog Meilisearch hits or tenant counts")
	}
	// Unlike estimatedTotalHits, the tenant facet also counts matches beyond
	// maxTotalHits. A truncated window must never become a missing-ID report.
	return page.Hits, page.Facets.Tenant[strconv.FormatInt(tenantID, 10)], nil
}

func (i *ElasticsearchCatalogIndex) auditPage(ctx context.Context, tenantID int64, cursor auditCursor) ([]CatalogSearchDocument, int, error) {
	query := map[string]any{
		"query": map[string]any{"term": map[string]int64{"tenant_id": tenantID}},
		"sort":  []string{"id"}, "size": auditPageSize, "track_total_hits": true,
	}
	if cursor.after != "" {
		query["search_after"] = []string{cursor.after}
	}
	var page struct {
		TimedOut bool                 `json:"timed_out"`
		Shards   struct{ Failed int } `json:"_shards"`
		Hits     struct {
			Total struct {
				Value    int
				Relation string
			}
			Hits []struct {
				ID       string                `json:"_id"`
				Document CatalogSearchDocument `json:"_source"`
			}
		}
	}
	if err := i.client.Request(ctx, http.MethodPost, i.path+"/_search?allow_partial_search_results=false", query, &page); err != nil {
		return nil, 0, err
	}
	if page.TimedOut || page.Shards.Failed != 0 || page.Hits.Total.Relation != "eq" || page.Hits.Hits == nil {
		return nil, 0, errors.New("incomplete Catalog Elasticsearch results")
	}
	docs := make([]CatalogSearchDocument, 0, len(page.Hits.Hits))
	for _, hit := range page.Hits.Hits {
		if hit.ID != hit.Document.ID || hit.ID <= cursor.after {
			return nil, 0, errors.New("inconsistent Catalog Elasticsearch document identity or order")
		}
		docs = append(docs, hit.Document)
		cursor.after = hit.ID
	}
	return docs, page.Hits.Total.Value, nil
}
