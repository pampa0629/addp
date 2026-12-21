package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/meilisearch/meilisearch-go"
)

type MeilisearchCatalogIndex struct {
	client    meilisearch.ServiceManager
	indexName string
	mu        sync.Mutex
	ready     bool
}

func (i *MeilisearchCatalogIndex) SearchCatalogEntries(ctx context.Context, tenantID int64, access EntryAccess, filter EntryListFilter) ([]uuid.UUID, error) {
	if err := i.ensureIndex(ctx); err != nil {
		return nil, err
	}
	filters := []string{fmt.Sprintf("tenant_id = %d", tenantID), `entry_status = "active"`}
	if filter.View == EntryViewGovernance {
		filters = append(filters, `governance_status IN ["`+strings.Join(catalogGovernanceSearchStatuses, `", "`)+`"]`)
	}
	if !access.Inventory {
		visibility := `visibility = "tenant"`
		if len(access.DepartmentIDs) > 0 {
			ids := make([]string, 0, len(access.DepartmentIDs))
			for _, id := range access.DepartmentIDs {
				if id > 0 {
					ids = append(ids, fmt.Sprintf(`"%d"`, id))
				}
			}
			if len(ids) > 0 {
				visibility = fmt.Sprintf(`(%s OR (visibility = "department" AND accountable_department_id IN [%s]))`, visibility, strings.Join(ids, ","))
			}
		}
		filters = append(filters, visibility)
	}
	for _, facet := range catalogSearchFacets(filter) {
		value := fmt.Sprint(facet.value)
		if _, ok := facet.value.(string); ok {
			value = strconv.Quote(value)
		}
		filters = append(filters, facet.field+" = "+value)
	}
	request := &meilisearch.SearchRequest{
		Filter: strings.Join(filters, " AND "), Limit: catalogSearchBatchSize, AttributesToRetrieve: []string{"id"},
	}
	var ids []uuid.UUID
	for {
		response, err := i.client.Index(i.indexName).SearchRawWithContext(ctx, filter.Search, request)
		if err != nil {
			return nil, err
		}
		// Decode the ID projection directly, without a map for every hit.
		var result struct {
			Hits []struct {
				ID string `json:"id"`
			} `json:"hits"`
		}
		if err := json.Unmarshal(*response, &result); err != nil {
			return nil, err
		}
		hits := result.Hits
		for _, hit := range hits {
			if id, err := uuid.Parse(hit.ID); err == nil && id != uuid.Nil {
				ids = append(ids, id)
			}
		}
		// EstimatedTotalHits is neither an exact count nor a cursor. Advance
		// by raw hits, including any unusable identities.
		if len(hits) < catalogSearchBatchSize {
			return ids, nil
		}
		request.Offset += int64(len(hits))
	}
}

func NewMeilisearchCatalogIndex(url, apiKey, indexName string) (*MeilisearchCatalogIndex, error) {
	url = strings.TrimSpace(url)
	indexName = strings.TrimSpace(indexName)
	if url == "" || indexName == "" {
		return nil, fmt.Errorf("Catalog Meilisearch URL and index are required")
	}
	return &MeilisearchCatalogIndex{
		client:    meilisearch.New(url, meilisearch.WithAPIKey(apiKey), meilisearch.WithCustomClient(&http.Client{Timeout: 10 * time.Second}), meilisearch.DisableRetries()),
		indexName: indexName,
	}, nil
}

func (i *MeilisearchCatalogIndex) Health(ctx context.Context) error {
	if err := i.ensureIndex(ctx); err != nil {
		return err
	}
	_, err := i.client.GetIndexWithContext(ctx, i.indexName)
	return err
}

func (i *MeilisearchCatalogIndex) Upsert(ctx context.Context, document CatalogSearchDocument) error {
	if err := i.ensureIndex(ctx); err != nil {
		return err
	}
	primaryKey := "id"
	task, err := i.client.Index(i.indexName).AddDocumentsWithContext(ctx, []CatalogSearchDocument{document}, &meilisearch.DocumentOptions{PrimaryKey: &primaryKey})
	if err != nil {
		return err
	}
	return i.waitTask(ctx, task.TaskUID)
}

func (i *MeilisearchCatalogIndex) Delete(ctx context.Context, id string) error {
	if err := i.ensureIndex(ctx); err != nil {
		return err
	}
	task, err := i.client.Index(i.indexName).DeleteDocumentWithContext(ctx, id, nil)
	if err != nil {
		return err
	}
	return i.waitTask(ctx, task.TaskUID)
}

func (i *MeilisearchCatalogIndex) ensureIndex(ctx context.Context) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.ready {
		return nil
	}
	existing, err := i.client.GetIndexWithContext(ctx, i.indexName)
	if err != nil {
		if !strings.Contains(err.Error(), "index_not_found") {
			return err
		}
		task, createErr := i.client.CreateIndexWithContext(ctx, &meilisearch.IndexConfig{Uid: i.indexName, PrimaryKey: "id"})
		if createErr != nil {
			return createErr
		}
		if err := i.waitTask(ctx, task.TaskUID); err != nil {
			return err
		}
	} else if existing.PrimaryKey != "id" {
		return fmt.Errorf("Catalog Meilisearch index %s primary key is %q, expected id", i.indexName, existing.PrimaryKey)
	}
	index := i.client.Index(i.indexName)
	settings := []func() (*meilisearch.TaskInfo, error){
		func() (*meilisearch.TaskInfo, error) {
			return index.UpdateSearchableAttributesWithContext(ctx, &catalogSearchTextFields)
		},
		func() (*meilisearch.TaskInfo, error) {
			return index.UpdateFilterableAttributesWithContext(ctx, &[]interface{}{
				"tenant_id", "entry_status", "entry_type", "source_status", "source_engine_id", "governance_status",
				"visibility", "primary_domain_id", "accountable_department_id",
			})
		},
		func() (*meilisearch.TaskInfo, error) {
			return index.UpdateSortableAttributesWithContext(ctx, &[]string{"updated_at"})
		},
	}
	for _, update := range settings {
		task, err := update()
		if err != nil {
			return err
		}
		if err := i.waitTask(ctx, task.TaskUID); err != nil {
			return err
		}
	}
	i.ready = true
	return nil
}

func (i *MeilisearchCatalogIndex) waitTask(ctx context.Context, taskID int64) error {
	task, err := i.client.WaitForTaskWithContext(ctx, taskID, 50*time.Millisecond)
	if err != nil {
		return err
	}
	if task == nil || task.Status != meilisearch.TaskStatusSucceeded {
		status := meilisearch.TaskStatusUnknown
		if task != nil {
			status = task.Status
		}
		return fmt.Errorf("Catalog Meilisearch task %d finished with status %s", taskID, status)
	}
	return nil
}
