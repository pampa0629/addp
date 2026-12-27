package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	platformsearch "github.com/addp/common/infra/search"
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

type catalogAuditDocumentsReader interface {
	GetDocumentsWithContext(context.Context, *meilisearch.DocumentsQuery, *meilisearch.DocumentsResult) error
}

// MeilisearchCatalogAuditIndex is deliberately only an auditReader. Its
// client is constructed with a short-lived documents.get key and is never
// exposed to the projection or user-search paths.
type MeilisearchCatalogAuditIndex struct {
	client catalogAuditDocumentsReader
}

var catalogAuditDocumentFields = []string{
	"id", "tenant_id", "entry_status", "entry_type", "business_name", "business_description",
	"source_name", "source_identity", "source_status", "source_engine_id", "governance_status",
	"visibility", "primary_domain_id", "domain_names", "glossary_names", "responsibility_names",
	"accountable_department_id", "component_names", "updated_at",
}

var meilisearchAPIKeyPattern = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)

// NewMeilisearchCatalogAuditIndex constructs the read-only client used by the
// one-shot audit command. The key itself is not retained in a broader service
// configuration object.
func NewMeilisearchCatalogAuditIndex(url, apiKey, indexName string) (*MeilisearchCatalogAuditIndex, error) {
	url = strings.TrimSpace(url)
	apiKey = strings.TrimSpace(apiKey)
	indexName = strings.TrimSpace(indexName)
	if url == "" || indexName == "" {
		return nil, fmt.Errorf("Catalog Meilisearch URL and index are required")
	}
	if !meilisearchAPIKeyPattern.MatchString(apiKey) {
		return nil, fmt.Errorf("Catalog Meilisearch audit key must be a 64-character hexadecimal key")
	}
	service := meilisearch.New(url, meilisearch.WithAPIKey(apiKey), meilisearch.WithCustomClient(&http.Client{Timeout: 10 * time.Second}), meilisearch.DisableRetries())
	return &MeilisearchCatalogAuditIndex{client: service.Index(indexName)}, nil
}

// OpenCatalogSearchAuditReader opens the provider-specific reader for the
// one-shot audit command. Meilisearch requires a private, temporary key file
// with documents.get scope. The normal Catalog runtime key is intentionally
// not a fallback because it is allowed to write the index.
func OpenCatalogSearchAuditReader(name string) (auditReader, error) {
	conn, err := platformsearch.FromEnvironment("catalog")
	if err != nil {
		return nil, err
	}
	if conn.Provider == platformsearch.Elasticsearch {
		if conn.User == "" || conn.Secret == "" {
			return nil, fmt.Errorf("Catalog Elasticsearch runtime credentials required")
		}
		return NewElasticsearchCatalogIndex(conn.Endpoint, conn.User, conn.Secret, name)
	}
	keyPath := strings.TrimSpace(os.Getenv("ADDP_MEILISEARCH_CATALOG_AUDIT_KEY_FILE"))
	if keyPath == "" {
		return nil, fmt.Errorf("Catalog Meilisearch audit key file required")
	}
	info, err := os.Lstat(keyPath)
	if err != nil {
		return nil, fmt.Errorf("read Catalog Meilisearch audit key file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("Catalog Meilisearch audit key file must be a private regular file")
	}
	file, err := os.Open(filepath.Clean(keyPath))
	if err != nil {
		return nil, fmt.Errorf("read Catalog Meilisearch audit key file: %w", err)
	}
	defer file.Close()
	key, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("read Catalog Meilisearch audit key file: %w", err)
	}
	if direct := strings.TrimSpace(os.Getenv("ADDP_MEILISEARCH_CATALOG_AUDIT_KEY")); direct != "" {
		return nil, fmt.Errorf("Catalog Meilisearch audit key must be supplied through a private key file")
	}
	return NewMeilisearchCatalogAuditIndex(conn.Endpoint, string(key), name)
}

func (i *MeilisearchCatalogAuditIndex) auditPage(ctx context.Context, tenantID int64, cursor auditCursor) ([]CatalogSearchDocument, int, error) {
	if tenantID <= 0 {
		return nil, 0, errors.New("positive Catalog tenant ID required")
	}
	var result meilisearch.DocumentsResult
	query := &meilisearch.DocumentsQuery{
		Offset: int64(cursor.offset),
		Limit:  auditPageSize,
		Fields: catalogAuditDocumentFields,
		Filter: fmt.Sprintf("tenant_id = %d", tenantID),
		Sort:   []string{"id"},
	}
	if err := i.client.GetDocumentsWithContext(ctx, query, &result); err != nil {
		return nil, 0, err
	}
	if result.Offset != int64(cursor.offset) || result.Total < 0 || result.Total > int64(int(^uint(0)>>1)) {
		return nil, 0, errors.New("inconsistent Catalog Meilisearch document page")
	}
	if result.Limit != 0 && result.Limit != int64(auditPageSize) {
		return nil, 0, errors.New("unexpected Catalog Meilisearch document page size")
	}
	if result.Offset > result.Total || int64(len(result.Results)) > result.Total-result.Offset {
		return nil, 0, errors.New("invalid Catalog Meilisearch document page bounds")
	}
	docs := make([]CatalogSearchDocument, 0, len(result.Results))
	previous := cursor.after
	for _, hit := range result.Results {
		var doc CatalogSearchDocument
		if err := hit.DecodeInto(&doc); err != nil {
			return nil, 0, fmt.Errorf("decode Catalog Meilisearch document: %w", err)
		}
		if doc.ID == "" || (previous != "" && doc.ID <= previous) {
			return nil, 0, errors.New("Catalog Meilisearch documents are not strictly ordered")
		}
		if doc.TenantID != tenantID {
			return nil, 0, errors.New("unexpected Catalog Meilisearch document tenant")
		}
		previous = doc.ID
		docs = append(docs, doc)
	}
	return docs, int(result.Total), nil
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
