package search

import (
	"context"
	"fmt"
	"log"
	"time"

	platformsearch "github.com/addp/common/infra/search"
)

// AssetIndexDoc 资产索引文档结构
type AssetIndexDoc struct {
	ID           int64    `json:"id"` // 索引主键
	TenantID     int64    `json:"tenant_id"`
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Tags         []string `json:"tags"`
	TypeCode     string   `json:"type_code"`
	TypeName     string   `json:"type_name"`
	CategoryID   *int64   `json:"category_id"`
	CategoryName string   `json:"category_name"`
	Status       string   `json:"status"`       // "published" | "offline"
	PublishedAt  string   `json:"published_at"` // RFC3339，用于排序
}

// Indexer binds the published-asset projection to one backend for its lifetime.
type Indexer struct{ backend assetIndex }

type assetIndex interface {
	upsert(context.Context, []AssetIndexDoc) error
	replace(context.Context, []AssetIndexDoc) error
	updateStatus(context.Context, []int64, string) error
	delete(context.Context, int64) error
	search(context.Context, int64, string, string, []int64, int64, int64) (*SearchResult, error)
}

// OpenAssetSearchIndex binds the optional published-asset projection at startup.
func OpenAssetSearchIndex(name string) (*Indexer, error) {
	conn, err := platformsearch.FromEnvironment("asset")
	if err != nil {
		return nil, err
	}
	if conn.Endpoint == "" {
		return nil, nil
	}
	if conn.Secret == "" {
		return nil, fmt.Errorf("Asset search runtime credential required")
	}
	if conn.Provider == platformsearch.Elasticsearch {
		if conn.User == "" {
			return nil, fmt.Errorf("Asset Elasticsearch runtime user required")
		}
		return NewElasticsearchIndexer(conn.Endpoint, conn.User, conn.Secret, name)
	}
	return NewMeilisearchIndexer(conn.Endpoint, conn.Secret, name)
}

// SearchResult 包含投影命中 ID 及索引估计总数。
type SearchResult struct {
	IDs   []int64
	Total int64
}

func (i *Indexer) Enabled() bool { return i != nil && i.backend != nil }

func (i *Indexer) UpsertAsset(doc *AssetIndexDoc) {
	if doc != nil {
		i.UpsertAssets([]AssetIndexDoc{*doc})
	}
}

func (i *Indexer) UpsertAssets(docs []AssetIndexDoc) {
	if !i.Enabled() || len(docs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := i.backend.upsert(ctx, docs); err != nil {
		log.Printf("写入资产索引失败 (count=%d): %v", len(docs), err)
	}
}

func (i *Indexer) ReplaceAssets(docs []AssetIndexDoc) error {
	if !i.Enabled() {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return i.backend.replace(ctx, docs)
}

func (i *Indexer) UpdateStatus(id int64, status string) { i.UpdateStatusBatch([]int64{id}, status) }

func (i *Indexer) UpdateStatusBatch(ids []int64, status string) {
	if !i.Enabled() || len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := i.backend.updateStatus(ctx, ids, status); err != nil {
		log.Printf("更新资产状态索引失败 (count=%d): %v", len(ids), err)
	}
}

func (i *Indexer) DeleteAsset(id int64) {
	if !i.Enabled() || id <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := i.backend.delete(ctx, id); err != nil {
		log.Printf("删除资产索引失败 (id=%d): %v", id, err)
	}
}

func (i *Indexer) Search(tenantID int64, keyword, typeCode string, categoryIDs []int64, limit, offset int64) (*SearchResult, error) {
	if !i.Enabled() {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return i.backend.search(ctx, tenantID, keyword, typeCode, categoryIDs, limit, offset)
}

// IndexPublishedAt 将 *time.Time 格式化为索引用字符串
func IndexPublishedAt(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
