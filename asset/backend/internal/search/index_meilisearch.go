package search

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/meilisearch/meilisearch-go"
)

type meilisearchAssetIndex struct {
	client meilisearch.ServiceManager
	index  string
}

// NewMeilisearchIndexer 创建索引器。若未配置 Meilisearch URL，返回禁用状态的索引器。
func NewMeilisearchIndexer(msURL, msAPIKey, indexName string) (*Indexer, error) {
	if strings.TrimSpace(msURL) == "" {
		return &Indexer{}, nil
	}
	idx := &meilisearchAssetIndex{index: strings.TrimSpace(indexName)}
	if idx.index == "" {
		idx.index = "asset_published"
	}
	idx.client = meilisearch.New(msURL, meilisearch.WithAPIKey(msAPIKey), meilisearch.WithCustomClient(&http.Client{Timeout: 10 * time.Second}), meilisearch.DisableRetries())

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := idx.ensureIndex(ctx); err != nil {
		return nil, fmt.Errorf("初始化 Meilisearch 索引失败: %w", err)
	}

	log.Printf("✅ Meilisearch 资产索引器已启用，index: %s", idx.index)
	return &Indexer{backend: idx}, nil
}

// ensureIndex 确保索引存在并配置正确
func (i *meilisearchAssetIndex) ensureIndex(ctx context.Context) error {
	existing, err := i.client.GetIndexWithContext(ctx, i.index)
	if err != nil {
		var apiErr *meilisearch.Error
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound || apiErr.MeilisearchApiError.Code != "index_not_found" {
			return fmt.Errorf("读取索引失败: %w", err)
		}
		task, err := i.client.CreateIndexWithContext(ctx, &meilisearch.IndexConfig{Uid: i.index, PrimaryKey: "id"})
		if err != nil {
			return fmt.Errorf("创建索引失败: %w", err)
		}
		if err := i.waitTask(ctx, task); err != nil {
			return fmt.Errorf("创建索引失败: %w", err)
		}
	} else if existing == nil || existing.PrimaryKey != "id" {
		return fmt.Errorf("资产索引 %s 主键必须为 id", i.index)
	}

	assetIdx := i.client.Index(i.index)
	settings := []func() (*meilisearch.TaskInfo, error){
		func() (*meilisearch.TaskInfo, error) {
			return assetIdx.UpdateSearchableAttributesWithContext(ctx, &[]string{"name", "description", "tags", "type_name", "category_name"})
		},
		func() (*meilisearch.TaskInfo, error) {
			return assetIdx.UpdateFilterableAttributesWithContext(ctx, &[]interface{}{"tenant_id", "status", "type_code", "category_id"})
		},
		func() (*meilisearch.TaskInfo, error) {
			return assetIdx.UpdateSortableAttributesWithContext(ctx, &[]string{"published_at"})
		},
	}
	for _, update := range settings {
		task, err := update()
		if err != nil {
			return fmt.Errorf("配置索引属性失败: %w", err)
		}
		if err := i.waitTask(ctx, task); err != nil {
			return fmt.Errorf("配置索引属性失败: %w", err)
		}
	}
	return nil
}

func (i *meilisearchAssetIndex) waitTask(ctx context.Context, receipt *meilisearch.TaskInfo) error {
	if receipt == nil || receipt.TaskUID < 0 {
		return fmt.Errorf("资产索引任务缺少有效回执")
	}
	task, err := i.client.WaitForTaskWithContext(ctx, receipt.TaskUID, 50*time.Millisecond)
	if err != nil {
		return err
	}
	if task == nil || task.UID != receipt.TaskUID || task.Status != meilisearch.TaskStatusSucceeded {
		return fmt.Errorf("资产索引任务 %d 未成功完成", receipt.TaskUID)
	}
	return nil
}

func normalizeAssetTags(docs []AssetIndexDoc) {
	for j := range docs {
		if docs[j].Tags == nil {
			docs[j].Tags = []string{}
		}
	}
}

func (i *meilisearchAssetIndex) upsert(ctx context.Context, docs []AssetIndexDoc) error {
	normalizeAssetTags(docs)
	_, err := i.client.Index(i.index).AddDocumentsWithContext(ctx, docs, nil)
	return err
}

func (i *meilisearchAssetIndex) replace(ctx context.Context, docs []AssetIndexDoc) error {
	index := i.client.Index(i.index)
	task, err := index.DeleteAllDocumentsWithContext(ctx, nil)
	if err != nil {
		return fmt.Errorf("清空资产索引失败: %w", err)
	}
	if err := i.waitTask(ctx, task); err != nil {
		return fmt.Errorf("清空资产索引失败: %w", err)
	}
	if len(docs) == 0 {
		return nil
	}
	normalizeAssetTags(docs)
	task, err = index.AddDocumentsWithContext(ctx, docs, nil)
	if err != nil {
		return fmt.Errorf("重建资产索引失败: %w", err)
	}
	return i.waitTask(ctx, task)
}

func (i *meilisearchAssetIndex) updateStatus(ctx context.Context, ids []int64, status string) error {
	docs := make([]map[string]interface{}, len(ids))
	for j, id := range ids {
		docs[j] = map[string]interface{}{
			"id":     id,
			"status": status,
		}
	}
	_, err := i.client.Index(i.index).UpdateDocumentsWithContext(ctx, docs, nil)
	return err
}

func (i *meilisearchAssetIndex) delete(ctx context.Context, id int64) error {
	_, err := i.client.Index(i.index).DeleteDocumentWithContext(ctx, strconv.FormatInt(id, 10), nil)
	return err
}

func (i *meilisearchAssetIndex) search(ctx context.Context, tenantID int64, keyword, typeCode string, categoryIDs []int64, limit, offset int64) (*SearchResult, error) {
	// 固定过滤：仅返回 published 状态 + 当前租户
	filters := buildAssetSearchFilters(tenantID, typeCode, categoryIDs)
	filterStr := strings.Join(filters, " AND ")

	req := &meilisearch.SearchRequest{
		Filter: filterStr,
		Limit:  limit,
		Offset: offset,
	}

	idx := i.client.Index(i.index)
	resp, err := idx.SearchWithContext(ctx, keyword, req)
	if err != nil {
		return nil, fmt.Errorf("Meilisearch 搜索失败: %w", err)
	}

	result := &SearchResult{
		IDs:   make([]int64, 0, len(resp.Hits)),
		Total: resp.EstimatedTotalHits,
	}
	var hits []struct {
		ID int64 `json:"id"`
	}
	if err := resp.Hits.DecodeInto(&hits); err != nil {
		return nil, err
	}
	for _, hit := range hits {
		result.IDs = append(result.IDs, hit.ID)
	}

	return result, nil
}

func buildAssetSearchFilters(tenantID int64, typeCode string, categoryIDs []int64) []string {
	filters := []string{
		fmt.Sprintf("tenant_id = %d", tenantID),
		"status = \"published\"",
	}
	if typeCode != "" {
		filters = append(filters, fmt.Sprintf("type_code = \"%s\"", typeCode))
	}
	if categoryIDs == nil {
		return filters
	}
	if len(categoryIDs) == 1 && categoryIDs[0] == -1 {
		return append(filters, "category_id IS NULL")
	}
	categoryFilters := make([]string, 0, len(categoryIDs))
	for _, categoryID := range categoryIDs {
		categoryFilters = append(categoryFilters, fmt.Sprintf("category_id = %d", categoryID))
	}
	return append(filters, "("+strings.Join(categoryFilters, " OR ")+")")
}
