package service

import (
	"context"
	"sync/atomic"

	commonClient "github.com/addp/common/client"
	"github.com/addp/meta/internal/scantask"
)

// The indexer is shared across executions. Only the current attempt and its
// parallel item workers may contribute to this summary.
type indexDeliveryKey struct{}
type scanIndexDelivery struct {
	executionID string
	metadata    atomic.Int64
	content     atomic.Int64
}

func (s *IndexerService) submitIndexDocuments(ctx context.Context, tenantID uint, documents []commonClient.ManagerContentDocument) bool {
	err := s.contentIndex.WithTenantID(tenantID).UpsertDocuments(ctx, documents)
	if err == nil {
		return true
	}
	kind := documents[0].PayloadKind
	var executionID string
	if delivery, ok := ctx.Value(indexDeliveryKey{}).(*scanIndexDelivery); ok {
		executionID = delivery.executionID
		counter := &delivery.metadata
		if kind == commonClient.ManagerContentPayloadExtractedContent {
			counter = &delivery.content
		}
		// Count documents in unconfirmed requests, not distinct items. Keep the first
		// cause per payload kind without emitting a warning for every file.
		if counter.Add(int64(len(documents))) != int64(len(documents)) {
			return false
		}
	}
	s.log.Warn("Manager index write unconfirmed", "execution_id", executionID, "payload_kind", kind, "documents", len(documents), "error", err)
	return false
}

func (d *scanIndexDelivery) result(scanErr error) error {
	metadata, content := d.metadata.Load(), d.content.Load()
	if scanErr != nil || metadata+content == 0 {
		return scanErr
	}
	return &scantask.IndexDeliveryError{MetadataDocuments: metadata, ContentDocuments: content}
}
