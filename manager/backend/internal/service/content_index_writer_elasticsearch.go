package service

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/addp/common/infra/search/elasticsearch"
	"slices"
	"strings"
	"time"

	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/repository"
)

// A filter-based delete freezes its matching IDs after the outlet has excluded
// other writes. The original filter and frozen members are bound by the receipt.
type elasticContentWriter struct {
	elasticProofIndex
	epoch string
}

func (e elasticContentWriter) deleteSelector(_ uint, scope ContentDocumentDeleteScope) (string, error) {
	scope.OperationID = ""
	scope.DocumentIDs = slices.Clone(scope.DocumentIDs)
	slices.Sort(scope.DocumentIDs)
	encoded, err := json.Marshal(scope)
	return string(encoded), err
}
func (e elasticContentWriter) delivery(op *models.ContentIndexDelivery) elasticDelivery {
	d := elasticDelivery{ID: op.ID, Kind: op.Kind, Tenant: op.TenantID, Epoch: e.epoch, Index: op.IndexName}
	switch op.Kind {
	case repository.IndexDeliveryWrite:
		d.Members = op.DocumentIDs
	case repository.IndexDeliveryPurge:
		d.Members = []string{op.DocumentID}
	case repository.IndexDeliveryDelete:
		d.Selector = op.Filter
	}
	return d
}
func (e elasticContentWriter) dispatch(ctx context.Context, op *models.ContentIndexDelivery, docs []map[string]any) (deliveryReceipt, error) {
	d := e.delivery(op)
	payload := make(map[string]map[string]any, len(docs))
	for _, doc := range docs {
		id, ok := doc["id"].(string)
		if !ok {
			return deliveryReceipt{}, repository.ErrContentIndexIsolated
		}
		payload[id] = doc
	}
	if d.Kind == repository.IndexDeliveryPurge && len(docs) == 0 {
		payload[op.DocumentID] = nil
	}
	if d.Kind == repository.IndexDeliveryDelete {
		var scope ContentDocumentDeleteScope
		if op.CleanupOperationID != "" {
			if len(op.EngineIDs) != 1 || op.EngineIDs[0] == 0 {
				return deliveryReceipt{}, repository.ErrContentIndexIsolated
			}
			scope.EngineID = op.EngineIDs[0]
		} else if err := json.Unmarshal([]byte(op.Filter), &scope); err != nil || scope.Validate() != nil {
			return deliveryReceipt{}, repository.ErrContentIndexIsolated
		}
		members, err := e.deleteMembers(ctx, d.Tenant, scope)
		if err != nil {
			return deliveryReceipt{}, err
		}
		d.Members = members
		for _, id := range members {
			payload[id] = nil
		}
	}
	if err := e.submit(ctx, d, payload); err != nil {
		return deliveryReceipt{}, err
	}
	return e.find(ctx, op)
}
func (e elasticContentWriter) find(ctx context.Context, op *models.ContentIndexDelivery) (deliveryReceipt, error) {
	uid, at, err := e.recover(ctx, e.delivery(op))
	return deliveryReceipt{uid, at}, err
}
func (e elasticContentWriter) status(ctx context.Context, op *models.ContentIndexDelivery) (string, error) {
	proof, err := e.find(ctx, op)
	if err != nil {
		return "", err
	}
	if proof.uid != *op.TaskUID || proof.at.UTC().Format(time.RFC3339Nano) != op.TaskEnqueuedAt {
		return "", repository.ErrContentIndexIsolated
	}
	return repository.IndexDeliverySucceeded, nil
}

func (e elasticContentWriter) deleteMembers(ctx context.Context, tenant int64, scope ContentDocumentDeleteScope) ([]string, error) {
	filters := []map[string]any{{"term": map[string]int64{"tenant_id": tenant}}, {"term": map[string]uint{"engine_id": scope.EngineID}}}
	for field, value := range map[string]string{"data_item_type": scope.DataItemType, "schema": scope.Schema, "bucket": scope.Bucket} {
		if value = strings.TrimSpace(value); value != "" {
			filters = append(filters, map[string]any{"term": map[string]string{field: value}})
		}
	}
	if prefix := strings.TrimSpace(scope.PathPrefix); prefix != "" {
		filters = append(filters, map[string]any{"prefix": map[string]string{"path": prefix}})
	}
	if len(scope.DocumentIDs) > 0 {
		filters = append(filters, map[string]any{"ids": map[string]any{"values": scope.DocumentIDs}})
	}
	const limit = 256
	index := elasticKeywordIndex{e.client, e.index}
	query := map[string]any{"bool": map[string]any{"filter": filters}}
	var members []string
	var after string
	total := int64(-1)
	for {
		page, err := index.identityPage(ctx, query, int64(len(members)), limit, after)
		if err != nil {
			return nil, err
		}
		if page.Total < 0 || page.Total > 100000 || (total >= 0 && total != page.Total) || int64(len(page.Results)) > limit {
			return nil, repository.ErrContentIndexIsolated
		}
		total = page.Total
		for _, row := range page.Results {
			var id string
			var owner int64
			var engine uint
			if json.Unmarshal(row["document_id"], &id) != nil || json.Unmarshal(row["tenant_id"], &owner) != nil || json.Unmarshal(row["engine_id"], &engine) != nil || owner != tenant || engine != scope.EngineID {
				return nil, repository.ErrContentIndexIsolated
			}
			members = append(members, id)
			after = id
		}
		if int64(len(members)) == total {
			return members, nil
		}
		if int64(len(members)) > total || len(page.Results) == 0 {
			return nil, repository.ErrContentIndexIsolated
		}
	}
}

func (e elasticContentWriter) initialize(ctx context.Context) error {
	props := map[string]any{}
	for _, key := range []string{"id", "document_id", "locator", "schema", "bucket", "path", "engine_type", "table_kind", "data_item_type", "document_type", "after_delete_operation_id"} {
		props[key] = map[string]string{"type": "keyword"}
	}
	for _, key := range []string{"search_ordinal", "engine_id", "tenant_id", "word_count", "page_count", "row_count", "size_bytes"} {
		props[key] = map[string]string{"type": "long"}
	}
	for _, key := range managerContentSearchFields {
		if !strings.HasPrefix(key, "fields.") {
			props[key] = map[string]string{"type": "text"}
		}
	}
	props["fields"] = map[string]any{"type": "object", "properties": map[string]any{"name": map[string]string{"type": "text"}, "data_type": map[string]string{"type": "text"}, "comment": map[string]string{"type": "text"}}}
	for _, key := range []string{"metadata", "addp_receipt", "addp_delivery"} {
		props[key] = map[string]any{"type": "object", "enabled": false}
	}
	mapping := map[string]any{"dynamic": false, "properties": props, "_meta": map[string]string{"owner": "manager", "schema": "content-v1"}}
	var existing map[string]struct {
		Mappings struct {
			Meta struct{ Owner, Schema string } `json:"_meta"`
		}
	}
	err := e.client.Request(ctx, "GET", e.path()+"/_mapping", nil, &existing)
	var remote *elasticsearch.ResponseError
	if errors.As(err, &remote) && remote.Status == 404 && remote.Type == "index_not_found_exception" {
		var created struct {
			Acknowledged bool
			Index        string
		}
		if err := e.client.Request(ctx, "PUT", e.path(), map[string]any{"mappings": mapping}, &created); err != nil {
			return err
		}
		if !created.Acknowledged || created.Index != e.index {
			return repository.ErrContentIndexIsolated
		}
		return nil
	}
	if err != nil {
		return err
	}
	r := existing[e.index].Mappings.Meta
	if len(existing) != 1 || r.Owner != "manager" || r.Schema != "content-v1" {
		return repository.ErrContentIndexIsolated
	}
	return nil
}
