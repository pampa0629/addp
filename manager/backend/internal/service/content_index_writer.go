package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/repository"
	"github.com/meilisearch/meilisearch-go"
	"log/slog"
	"slices"
	"strings"
	"time"
)

type deliveryReceipt struct {
	uid int64
	at  time.Time
}
type contentIndexWriter interface {
	initialize(context.Context) error
	deleteSelector(uint, ContentDocumentDeleteScope) (string, error)
	dispatch(context.Context, *models.ContentIndexDelivery, []map[string]any) (deliveryReceipt, error)
	find(context.Context, *models.ContentIndexDelivery) (deliveryReceipt, error)
	status(context.Context, *models.ContentIndexDelivery) (string, error)
}
type meiliContentWriter struct {
	client meilisearch.ServiceManager
	index  string
}

func meiliDeliveryType(op *models.ContentIndexDelivery) meilisearch.TaskType {
	if op.Kind == repository.IndexDeliveryDelete {
		return meilisearch.TaskTypeDocumentDeletion
	}
	return meilisearch.TaskTypeDocumentAdditionOrUpdate
}
func (m meiliContentWriter) dispatch(ctx context.Context, op *models.ContentIndexDelivery, docs []map[string]any) (deliveryReceipt, error) {
	primary := "id"
	idx := m.client.Index(m.index)
	opts := &meilisearch.DocumentOptions{TaskCustomMetadata: op.TaskCorrelation}
	var task *meilisearch.TaskInfo
	var err error
	switch op.Kind {
	case repository.IndexDeliveryDelete:
		task, err = idx.DeleteDocumentsByFilterWithContext(ctx, op.Filter, opts)
	case repository.IndexDeliveryPurge:
		opts.PrimaryKey = &primary
		task, err = idx.AddDocumentsWithContext(ctx, docs, opts)
	case repository.IndexDeliveryWrite:
		opts.PrimaryKey = &primary
		task, err = idx.UpdateDocumentsWithContext(ctx, docs, opts)
	default:
		return deliveryReceipt{}, repository.ErrContentIndexIsolated
	}
	if err != nil {
		return deliveryReceipt{}, err
	}
	if task == nil || task.IndexUID != m.index || task.Type != meiliDeliveryType(op) || task.TaskUID < 0 || task.EnqueuedAt.IsZero() {
		return deliveryReceipt{}, repository.ErrContentIndexIsolated
	}
	return deliveryReceipt{task.TaskUID, task.EnqueuedAt}, nil
}
func (m meiliContentWriter) status(ctx context.Context, op *models.ContentIndexDelivery) (string, error) {
	task, err := m.client.GetTaskWithContext(ctx, *op.TaskUID)
	if err != nil {
		return "", err
	}
	if task == nil || task.UID != *op.TaskUID || task.IndexUID != m.index || task.Type != meiliDeliveryType(op) || task.EnqueuedAt.UTC().Format(time.RFC3339Nano) != op.TaskEnqueuedAt || (op.TaskCorrelation != "" && task.CustomMetadata != op.TaskCorrelation) {
		return "", repository.ErrContentIndexIsolated
	}
	switch task.Status {
	case meilisearch.TaskStatusSucceeded, meilisearch.TaskStatusFailed, meilisearch.TaskStatusCanceled:
		return string(task.Status), nil
	case meilisearch.TaskStatusEnqueued, meilisearch.TaskStatusProcessing:
		return "", nil
	default:
		return "", repository.ErrContentIndexIsolated
	}
}
func (m meiliContentWriter) find(ctx context.Context, op *models.ContentIndexDelivery) (deliveryReceipt, error) {
	return m.findReceipt(ctx, op, 10000, 100, false)
}

// Automatic recovery stays bounded. Explicit maintenance also checks for
// missing UIDs and re-reads the high-water mark after the last page.
func (m meiliContentWriter) findReceipt(ctx context.Context, op *models.ContentIndexDelivery, budget, pageSize int64, complete bool) (deliveryReceipt, error) {
	query := &meilisearch.TasksQuery{Limit: pageSize}
	var match *meilisearch.Task
	var total, seen int64
	last := int64(-1)
	expected := meiliDeliveryType(op)
	check := func(task meilisearch.Task) error {
		if task.UID < 0 || (seen > 0 && task.UID >= last) || (complete && task.UID != total-1-seen) {
			return repository.ErrContentIndexIsolated
		}
		seen++
		last = task.UID
		if task.CustomMetadata != op.TaskCorrelation {
			return nil
		}
		if match != nil || task.IndexUID != m.index || task.Type != expected || task.EnqueuedAt.IsZero() {
			return repository.ErrContentIndexIsolated
		}
		copy := task
		match = &copy
		return nil
	}
	for {
		page, err := m.client.GetTasksWithContext(ctx, query)
		if err != nil || page == nil || page.Total < 0 || page.Total > budget || int64(len(page.Results)) > pageSize {
			return deliveryReceipt{}, repository.ErrContentIndexIsolated
		}
		if seen == 0 {
			total = page.Total
		} else if page.Total != total {
			return deliveryReceipt{}, repository.ErrContentIndexIsolated
		}
		if complete && seen > 0 && query.From != total-1-seen {
			return deliveryReceipt{}, repository.ErrContentIndexIsolated
		}
		for _, task := range page.Results {
			if err := check(task); err != nil {
				return deliveryReceipt{}, err
			}
		}
		if seen == total {
			if page.Next != 0 {
				return deliveryReceipt{}, repository.ErrContentIndexIsolated
			}
			break
		}
		if seen > total || len(page.Results) == 0 || page.Next < 0 || page.Next >= last {
			return deliveryReceipt{}, repository.ErrContentIndexIsolated
		}
		// The SDK omits from=0, and represents JSON null as 0. When the
		// retained total proves one remaining task, read UID 0 explicitly.
		if page.Next == 0 {
			if seen+1 != total {
				return deliveryReceipt{}, repository.ErrContentIndexIsolated
			}
			task, err := m.client.GetTaskWithContext(ctx, 0)
			if err != nil || task == nil || task.UID != 0 {
				return deliveryReceipt{}, repository.ErrContentIndexIsolated
			}
			if err := check(*task); err != nil {
				return deliveryReceipt{}, err
			}
			break
		}
		query.From = page.Next
	}
	if match == nil {
		return deliveryReceipt{}, repository.ErrContentIndexIsolated
	}
	if complete {
		head, err := m.client.GetTasksWithContext(ctx, &meilisearch.TasksQuery{Limit: 1})
		if err != nil || head == nil || head.Total != total || len(head.Results) != 1 || head.Results[0].UID != total-1 {
			return deliveryReceipt{}, repository.ErrContentIndexIsolated
		}
	}
	return deliveryReceipt{match.UID, match.EnqueuedAt}, nil
}

func (m meiliContentWriter) deleteSelector(tenantID uint, scope ContentDocumentDeleteScope) (string, error) {
	filters := []string{fmt.Sprintf("tenant_id = %d", tenantID), fmt.Sprintf("engine_id = %d", scope.EngineID)}
	for _, attr := range []struct{ field, value string }{{"data_item_type", scope.DataItemType}, {"schema", scope.Schema}, {"bucket", scope.Bucket}} {
		if value := strings.TrimSpace(attr.value); value != "" {
			filters = append(filters, fmt.Sprintf("%s = '%s'", attr.field, strings.ReplaceAll(value, "'", "\\'")))
		}
	}
	if value := strings.TrimSpace(scope.PathPrefix); value != "" {
		filters = append(filters, fmt.Sprintf("path ^= '%s'", strings.ReplaceAll(value, "'", "\\'")))
	}
	if len(scope.DocumentIDs) > 0 {
		ids := slices.Clone(scope.DocumentIDs)
		slices.Sort(ids)
		encoded, err := json.Marshal(ids)
		if err != nil {
			return "", err
		}
		filters = append(filters, "document_id IN "+string(encoded))
	}
	return strings.Join(filters, " AND "), nil
}

func (s meiliContentWriter) initialize(ctx context.Context) error {
	version, err := s.client.VersionWithContext(ctx)
	if err != nil {
		return err
	}
	// No fallback submission without correlation to older servers.
	if version == nil || !supportsContentTaskCorrelation(version.PkgVersion) {
		return errors.New("Meilisearch task correlation requires version 1.26 or later")
	}
	// Manager 创建并独占技术内容索引。
	existing, err := s.client.GetIndexWithContext(ctx, s.index)
	if err != nil {
		if !strings.Contains(err.Error(), "index_not_found") {
			return fmt.Errorf("failed to inspect Manager content index: %w", err)
		}
		task, createErr := s.client.CreateIndexWithContext(ctx, &meilisearch.IndexConfig{Uid: s.index, PrimaryKey: "id"})
		if createErr != nil {
			return fmt.Errorf("failed to create Manager content index: %w", createErr)
		}
		if err := s.waitMeilisearchTask(ctx, task.TaskUID); err != nil {
			return fmt.Errorf("failed to create Manager content index: %w", err)
		}
	} else if existing.PrimaryKey != "id" {
		return fmt.Errorf("Manager content index primary key is %q, expected id", existing.PrimaryKey)
	}

	// Searchable field order affects ranking. Filterable and sortable fields
	// are sets; Meilisearch may return them in a different order.
	idx := s.client.Index(s.index)
	searchable, err := idx.GetSearchableAttributesWithContext(ctx)
	if err != nil {
		return fmt.Errorf("read searchable attributes: %w", err)
	}
	filterable, err := idx.GetFilterableAttributesWithContext(ctx)
	if err != nil {
		return fmt.Errorf("read filterable attributes: %w", err)
	}
	sortable, err := idx.GetSortableAttributesWithContext(ctx)
	if err != nil {
		return fmt.Errorf("read sortable attributes: %w", err)
	}
	wantSearch := managerContentSearchFields
	wantFilter := []string{"bucket", "data_item_type", "document_id", "document_type", "engine_id", "engine_type", "locator", "schema", "search_ordinal", "table_kind", "tenant_id"}
	wantSort := []string{"data_updated_at", "page_count", "row_count", "size_bytes", "word_count"}
	patch := &meilisearch.Settings{}
	if !slices.Equal(*searchable, wantSearch) {
		patch.SearchableAttributes = wantSearch
	}
	// The SDK can also return structured filter rules. Manager owns this
	// index and requires the plain attribute form for all of its filters.
	currentFilters := make([]string, 0, len(*filterable))
	for _, value := range *filterable {
		if name, ok := value.(string); ok {
			currentFilters = append(currentFilters, name)
		}
	}
	slices.Sort(currentFilters)
	if len(currentFilters) != len(*filterable) || !slices.Equal(currentFilters, wantFilter) {
		patch.FilterableAttributes = wantFilter
	}
	slices.Sort(*sortable)
	if !slices.Equal(*sortable, wantSort) {
		patch.SortableAttributes = wantSort
	}
	if patch.SearchableAttributes == nil && patch.FilterableAttributes == nil && patch.SortableAttributes == nil {
		return nil
	}
	task, err := idx.UpdateSettingsWithContext(ctx, patch)
	if err != nil {
		return fmt.Errorf("update Manager content index settings: %w", err)
	}
	if err := s.waitMeilisearchTask(ctx, task.TaskUID); err != nil {
		return fmt.Errorf("update Manager content index settings: %w", err)
	}
	slog.Info("索引配置已更新", "index", s.index)
	return nil
}

func (s meiliContentWriter) waitMeilisearchTask(ctx context.Context, taskID int64) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	completed, err := s.client.WaitForTaskWithContext(ctx, taskID, 50*time.Millisecond)
	if err != nil {
		return err
	}
	if completed == nil || completed.Status != meilisearch.TaskStatusSucceeded {
		status := meilisearch.TaskStatusUnknown
		if completed != nil {
			status = completed.Status
		}
		return fmt.Errorf("Meilisearch task %d finished with status %s", taskID, status)
	}
	return nil
}
