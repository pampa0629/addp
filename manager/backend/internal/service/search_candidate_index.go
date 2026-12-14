package service

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/addp/common/infra/search/elasticsearch"
	"github.com/meilisearch/meilisearch-go"
)

// These are index facts used to construct the authorization request.
type candidateIdentityRow struct {
	indexedSearchIdentity
	PrimaryID string `json:"id"`
}

type keywordIndex interface {
	technical(context.Context, string, []string, *technicalIndexDocument) (bool, error)
	missingOrdinals(context.Context) ([]indexDocumentIdentity, int64, error)
	inventory(context.Context, uint, int64, int64, string) (keywordDocumentPage, error)
	window(context.Context) (int64, error)
	revision(context.Context, string) ([]byte, error)
	project(context.Context, keywordIndexQuery, []string) ([]SearchDocument, error)
	ranked(context.Context, keywordIndexQuery) (keywordCandidatePage, error)
	lookup(ctx context.Context, tenant, engine uint, ids []string) ([]candidateIdentityRow, error)
}

var candidateIdentityFields = []string{"id", "document_id", "locator", "engine_type", "tenant_id", "engine_id", "after_delete_operation_id"}

type meiliKeywordIndex struct {
	client meilisearch.ServiceManager
	index  string
}

func (m meiliKeywordIndex) lookup(ctx context.Context, tenant, engine uint, ids []string) ([]candidateIdentityRow, error) {
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = strconv.Quote(id)
	}
	filter := buildSearchFilter(&tenant, &engine) + " AND document_id IN [" + strings.Join(quoted, ",") + "]"
	var page meilisearch.DocumentsResult
	err := m.client.Index(m.index).GetDocumentsWithContext(ctx, &meilisearch.DocumentsQuery{
		Filter: filter, Limit: int64(len(ids)), Fields: candidateIdentityFields,
	}, &page)
	if err != nil {
		return nil, err
	}
	var rows []candidateIdentityRow
	err = page.Results.DecodeInto(&rows)
	return rows, err
}

type elasticKeywordIndex struct {
	client *elasticsearch.Client
	index  string
}

func (e elasticKeywordIndex) lookup(ctx context.Context, tenant, engine uint, ids []string) ([]candidateIdentityRow, error) {
	filters := []map[string]any{
		{"ids": map[string]any{"values": ids}},
		{"term": map[string]uint{"tenant_id": tenant}},
	}
	if engine != 0 {
		filters = append(filters, map[string]any{"term": map[string]uint{"engine_id": engine}})
	}
	request := map[string]any{
		"size": len(ids), "_source": candidateIdentityFields, "track_total_hits": true,
		"query": map[string]any{"bool": map[string]any{"filter": filters}},
	}
	var result struct {
		TimedOut *bool `json:"timed_out"`
		Shards   struct {
			Failed *int `json:"failed"`
		} `json:"_shards"`
		Hits struct {
			Total struct {
				Value    int
				Relation string
			}
			Hits []struct {
				ID     string               `json:"_id"`
				Source candidateIdentityRow `json:"_source"`
			}
		}
	}
	path := "/" + url.PathEscape(e.index) + "/_search?allow_partial_search_results=false"
	if err := e.client.Request(ctx, http.MethodPost, path, request, &result); err != nil {
		return nil, err
	}
	if result.TimedOut == nil || *result.TimedOut || result.Shards.Failed == nil || *result.Shards.Failed != 0 || result.Hits.Total.Relation != "eq" || result.Hits.Total.Value != len(result.Hits.Hits) {
		return nil, fmt.Errorf("%w: incomplete Elasticsearch identity response", ErrSearchVisibilityUnavailable)
	}
	rows := make([]candidateIdentityRow, 0, len(result.Hits.Hits))
	for _, hit := range result.Hits.Hits {
		if hit.ID == "" || hit.ID != hit.Source.PrimaryID {
			return nil, ErrSearchVisibilityUnavailable
		}
		rows = append(rows, hit.Source)
	}
	return rows, nil
}
