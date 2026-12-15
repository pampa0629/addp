package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/meilisearch/meilisearch-go"
	"math"
	"net/url"
	"strconv"
	"strings"
)

type keywordIndexQuery struct {
	tenant, engine       uint
	text                 string
	kind                 uint8
	segment, segmentSize int64
}
type keywordIndexHit struct {
	ID      string
	Ordinal int64
	Score   float64
}
type keywordCandidatePage struct {
	hits    []keywordIndexHit
	total   int64
	partial bool
}

func (m meiliKeywordIndex) ranked(ctx context.Context, q keywordIndexQuery) (keywordCandidatePage, error) {
	filter := buildSearchFilter(&q.tenant, &q.engine)
	if q.segment >= 0 {
		filter += fmt.Sprintf(" AND search_ordinal > %d AND search_ordinal <= %d", q.segment*q.segmentSize, (q.segment+1)*q.segmentSize)
	}
	page, limit := int64(1), q.segmentSize+1
	request := &meilisearch.SearchRequest{Filter: filter, Page: page, HitsPerPage: &limit, ShowRankingScore: true, ShowRankingScoreDetails: true, AttributesToRetrieve: []string{"document_id", "search_ordinal"}}
	if q.kind == searchKeywordMetadata {
		request.AttributesToSearchOn = managerMetadataSearchFields
	}
	response, err := m.client.Index(m.index).SearchWithContext(ctx, q.text, request)
	if err != nil {
		return keywordCandidatePage{}, err
	}
	if response == nil || response.Page != 1 || response.HitsPerPage != limit || response.Query != q.text {
		return keywordCandidatePage{}, ErrSearchVisibilityUnavailable
	}
	var hits []struct {
		ID      string          `json:"document_id"`
		Ordinal int64           `json:"search_ordinal"`
		Score   *float64        `json:"_rankingScore"`
		Details json.RawMessage `json:"_rankingScoreDetails"`
	}
	if err := response.Hits.DecodeInto(&hits); err != nil {
		return keywordCandidatePage{}, err
	}
	if len(hits) > int(limit) || response.TotalHits < int64(len(hits)) {
		return keywordCandidatePage{}, ErrSearchVisibilityUnavailable
	}
	skipped := false
	for _, hit := range hits {
		if hit.Score == nil || math.IsNaN(*hit.Score) || math.IsInf(*hit.Score, 0) || *hit.Score < 0 || *hit.Score > 1 || len(hit.Details) == 0 {
			return keywordCandidatePage{}, ErrSearchVisibilityUnavailable
		}
		if bytes.Contains(hit.Details, []byte(`"skipped"`)) {
			skipped = true
		}
		if hit.Ordinal <= 0 {
			return keywordCandidatePage{}, ErrSearchContextChanged
		}
	}
	pageResult := keywordCandidatePage{total: response.TotalHits, partial: skipped}
	for _, hit := range hits {
		pageResult.hits = append(pageResult.hits, keywordIndexHit{ID: hit.ID, Ordinal: hit.Ordinal, Score: *hit.Score})
	}
	return pageResult, nil
}

var managerContentSearchFields = []string{"name", "title", "full_name", "content_preview", "description", "tags", "content", "fields.name", "fields.data_type", "fields.comment", "keywords", "author"}
var managerMetadataSearchFields = []string{"name", "full_name", "fields.name"}

func (q keywordIndexQuery) elasticFilter() []map[string]any {
	filters := []map[string]any{{"term": map[string]uint{"tenant_id": q.tenant}}}
	if q.engine != 0 {
		filters = append(filters, map[string]any{"term": map[string]uint{"engine_id": q.engine}})
	}
	if q.segment >= 0 {
		filters = append(filters, map[string]any{"range": map[string]any{"search_ordinal": map[string]int64{"gt": q.segment * q.segmentSize, "lte": (q.segment + 1) * q.segmentSize}}})
	}
	return filters
}

func (q keywordIndexQuery) elasticQuery(filters []map[string]any) map[string]any {
	fields := managerContentSearchFields
	if q.kind == searchKeywordMetadata {
		fields = managerMetadataSearchFields
	}
	clause := map[string]any{"filter": filters}
	if q.text != "" {
		clause["must"] = map[string]any{"multi_match": map[string]any{"query": q.text, "type": "bool_prefix", "fields": fields}}
	}
	return map[string]any{"bool": clause}
}

func (e elasticKeywordIndex) ranked(ctx context.Context, q keywordIndexQuery) (keywordCandidatePage, error) {
	limit := q.segmentSize + 1
	request := map[string]any{"query": q.elasticQuery(q.elasticFilter()), "size": limit, "track_total_hits": true, "_source": []string{"document_id", "search_ordinal"}, "sort": []any{map[string]string{"_score": "desc"}, map[string]any{"search_ordinal": map[string]string{"order": "asc", "unmapped_type": "long"}}}}
	var response struct {
		TimedOut *bool                 `json:"timed_out"`
		Shards   struct{ Failed *int } `json:"_shards"`
		Hits     struct {
			Total struct {
				Value    int64
				Relation string
			}
			Hits []struct {
				ID     string   `json:"_id"`
				Score  *float64 `json:"_score"`
				Source struct {
					ID      string `json:"document_id"`
					Ordinal int64  `json:"search_ordinal"`
				} `json:"_source"`
			}
		}
	}
	if err := e.client.Request(ctx, "POST", "/"+url.PathEscape(e.index)+"/_search?allow_partial_search_results=false", request, &response); err != nil {
		return keywordCandidatePage{}, err
	}
	expectedHits := response.Hits.Total.Value
	if expectedHits > limit {
		expectedHits = limit
	}
	if response.TimedOut == nil || *response.TimedOut || response.Shards.Failed == nil || *response.Shards.Failed != 0 || response.Hits.Total.Relation != "eq" || int64(len(response.Hits.Hits)) != expectedHits {
		return keywordCandidatePage{}, ErrSearchVisibilityUnavailable
	}
	page := keywordCandidatePage{total: response.Hits.Total.Value}
	for _, hit := range response.Hits.Hits {
		if hit.Source.ID != hit.ID || hit.Score == nil || *hit.Score < 0 {
			return keywordCandidatePage{}, ErrSearchVisibilityUnavailable
		}
		if hit.Source.Ordinal <= 0 {
			return keywordCandidatePage{}, ErrSearchContextChanged
		}
		page.hits = append(page.hits, keywordIndexHit{ID: hit.ID, Ordinal: hit.Source.Ordinal, Score: *hit.Score / (1 + *hit.Score)})
	}
	return page, nil
}

func (q keywordIndexQuery) projectionFields() (retrieve, highlight []string) {
	if q.kind == searchKeywordMetadata {
		return []string{"document_id", "locator", "engine_id", "engine_name", "engine_type", "data_item_type", "name", "full_name", "schema", "bucket", "path", "fields.name"}, managerMetadataSearchFields
	}
	return []string{"document_id", "locator", "engine_id", "engine_name", "engine_type", "data_item_type", "name", "full_name", "schema", "bucket", "path", "fields", "title", "author", "keywords", "content_preview", "content_type", "document_type", "size_bytes", "word_count", "page_count", "created_date", "modified_date", "data_updated_at", "metadata"}, []string{"name", "title", "full_name", "content_preview", "description", "tags", "keywords", "author", "fields.name", "fields.data_type", "fields.comment"}
}

func (m meiliKeywordIndex) project(ctx context.Context, q keywordIndexQuery, ids []string) ([]SearchDocument, error) {
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = strconv.Quote(id)
	}
	retrieve, highlight := q.projectionFields()
	request := &meilisearch.SearchRequest{Filter: buildSearchFilter(&q.tenant, &q.engine) + " AND document_id IN [" + strings.Join(quoted, ",") + "]", Limit: int64(len(ids)), ShowRankingScoreDetails: true, HighlightPreTag: "<mark>", HighlightPostTag: "</mark>", AttributesToHighlight: highlight, AttributesToRetrieve: retrieve}
	if q.kind == searchKeywordMetadata {
		request.AttributesToSearchOn = managerMetadataSearchFields
	}
	response, err := m.client.Index(m.index).SearchWithContext(ctx, q.text, request)
	if err != nil {
		return nil, err
	}
	var hits []map[string]any
	if response == nil || response.Hits.DecodeInto(&hits) != nil {
		return nil, ErrSearchContextChanged
	}
	docs := make([]SearchDocument, 0, len(hits))
	for _, hit := range hits {
		raw, err := json.Marshal(hit["_rankingScoreDetails"])
		if err != nil || bytes.Contains(raw, []byte(`"skipped"`)) {
			return nil, ErrSearchVisibilityUnavailable
		}
		docs = append(docs, mapMeilisearchHit(hit))
	}
	return docs, nil
}

func (e elasticKeywordIndex) project(ctx context.Context, q keywordIndexQuery, ids []string) ([]SearchDocument, error) {
	retrieve, highlights := q.projectionFields()
	fields := make(map[string]map[string]any, len(highlights))
	for _, key := range highlights {
		fields[key] = map[string]any{}
	}
	filters := append(q.elasticFilter(), map[string]any{"ids": map[string]any{"values": ids}})
	request := map[string]any{"query": q.elasticQuery(filters), "size": len(ids), "_source": retrieve, "highlight": map[string]any{"pre_tags": []string{"<mark>"}, "post_tags": []string{"</mark>"}, "number_of_fragments": 0, "fields": fields}}
	var result struct {
		TimedOut *bool                 `json:"timed_out"`
		Shards   struct{ Failed *int } `json:"_shards"`
		Hits     struct {
			Hits []struct {
				ID        string         `json:"_id"`
				Source    map[string]any `json:"_source"`
				Highlight map[string][]string
			}
		}
	}
	if err := e.client.Request(ctx, "POST", "/"+url.PathEscape(e.index)+"/_search?allow_partial_search_results=false", request, &result); err != nil {
		return nil, err
	}
	if result.TimedOut == nil || *result.TimedOut || result.Shards.Failed == nil || *result.Shards.Failed != 0 {
		return nil, ErrSearchVisibilityUnavailable
	}
	docs := make([]SearchDocument, 0, len(result.Hits.Hits))
	for _, h := range result.Hits.Hits {
		if h.ID == "" || h.Source["document_id"] != h.ID {
			return nil, ErrSearchContextChanged
		}
		doc := indexedDocumentFacts(h.Source)
		doc.Highlights = map[string][]string{}
		for key, values := range h.Highlight {
			if _, allowed := fields[key]; allowed && !strings.HasPrefix(key, "fields.") {
				doc.Highlights[key] = values
			}
		}
		// Elasticsearch returns complete highlighted values, without array offsets.
		// Bind each highlight only to an identical indexed field value.
		rawFields, _ := h.Source["fields"].([]any)
		formatted := make([]any, len(rawFields))
		for i, raw := range rawFields {
			field, _ := raw.(map[string]any)
			rendered := map[string]any{}
			for _, k := range []string{"name", "data_type", "comment"} {
				for _, val := range h.Highlight["fields."+k] {
					plain := strings.ReplaceAll(strings.ReplaceAll(val, "<mark>", ""), "</mark>", "")
					if plain != val && plain == field[k] {
						rendered[k] = val
						break
					}
				}
			}
			formatted[i] = rendered
		}
		doc.FieldMatches = matchedSearchFields(rawFields, formatted)
		docs = append(docs, doc)
	}
	return docs, nil
}

func (m meiliKeywordIndex) window(ctx context.Context) (int64, error) {
	v, err := m.client.Index(m.index).GetPaginationWithContext(ctx)
	if err != nil {
		return 0, err
	}
	if v == nil {
		return 0, ErrSearchVisibilityUnavailable
	}
	return v.MaxTotalHits, nil
}
func (m meiliKeywordIndex) revision(ctx context.Context, index string) ([]byte, error) {
	// FetchInfo mutates the SDK index handle. GetIndex creates a private
	// handle per request while reusing the shared HTTP client.
	r, err := m.client.GetIndexWithContext(ctx, m.index)
	if err != nil {
		return nil, err
	}
	if r == nil || r.UID != index || r.PrimaryKey != "id" || r.CreatedAt.IsZero() || r.UpdatedAt.IsZero() {
		return nil, ErrSearchIsolated
	}
	return json.Marshal([]any{r.UID, r.CreatedAt, r.UpdatedAt})
}
func (e elasticKeywordIndex) window(ctx context.Context) (int64, error) {
	var result map[string]struct {
		Settings map[string]string
		Defaults map[string]string
	}
	if err := e.client.Request(ctx, "GET", "/"+url.PathEscape(e.index)+"/_settings/index.max_result_window?flat_settings=true&include_defaults=true", nil, &result); err != nil {
		return 0, err
	}
	opts := result[e.index]
	value := opts.Settings["index.max_result_window"]
	if value == "" {
		value = opts.Defaults["index.max_result_window"]
	}
	return strconv.ParseInt(value, 10, 64)
}
func (e elasticKeywordIndex) revision(ctx context.Context, index string) ([]byte, error) {
	var response struct {
		Shards  struct{ Failed *int } `json:"_shards"`
		Indices map[string]struct {
			UUID   string
			Shards map[string][]struct {
				Routing struct {
					Primary bool
					State   string
				}
				Seq struct {
					Max *int64 `json:"max_seq_no"`
				} `json:"seq_no"`
			}
		}
	}
	path := "/" + url.PathEscape(e.index) + "/_stats/docs?level=shards&filter_path=_shards.failed,indices.*.uuid,indices.*.shards.*.routing,indices.*.shards.*.seq_no.max_seq_no"
	if err := e.client.Request(ctx, "GET", path, nil, &response); err != nil {
		return nil, err
	}
	info := response.Indices[index]
	if index != e.index || info.UUID == "" || len(info.Shards) == 0 || response.Shards.Failed == nil || *response.Shards.Failed != 0 {
		return nil, ErrSearchIsolated
	}
	seq := map[string]int64{}
	for id, copies := range info.Shards {
		for _, copy := range copies {
			if !copy.Routing.Primary {
				continue
			}
			if _, duplicate := seq[id]; duplicate || copy.Routing.State != "STARTED" || copy.Seq.Max == nil {
				return nil, ErrSearchIsolated
			}
			seq[id] = *copy.Seq.Max
		}
		if _, ok := seq[id]; !ok {
			return nil, ErrSearchIsolated
		}
	}
	return json.Marshal([]any{info.UUID, seq})
}
