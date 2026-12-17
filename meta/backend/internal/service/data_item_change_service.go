package service

import (
	"fmt"
	"time"

	"github.com/addp/common/catalogfeed"
	metaErrors "github.com/addp/meta/internal/errors"
	"github.com/addp/meta/internal/models"
	"gorm.io/gorm"
)

const (
	defaultDataItemChangeLimit = 200
	maxDataItemChangeLimit     = 500
)

type DataItemChangeService struct {
	db *gorm.DB
}

type dataItemChangeRow struct {
	FeedSeq        int64
	ID             int64
	Operation      string
	SourceIdentity string
	Snapshot       models.JSONMap
	ObservedAt     time.Time
}

func NewDataItemChangeService(db *gorm.DB) *DataItemChangeService {
	return &DataItemChangeService{db: db}
}

func (s *DataItemChangeService) List(tenantID uint, afterCursor string, limit int) (*models.DataItemChangesResponse, error) {
	if tenantID == 0 {
		return nil, metaErrors.ErrInvalidTenantID
	}
	afterSeq, err := DecodeDataItemChangeCursor(afterCursor)
	if err != nil {
		return nil, err
	}
	if limit == 0 {
		limit = defaultDataItemChangeLimit
	}
	if limit < 1 || limit > maxDataItemChangeLimit {
		return nil, fmt.Errorf("%w: limit must be between 1 and %d", metaErrors.ErrInvalidChangeRequest, maxDataItemChangeLimit)
	}

	var rows []dataItemChangeRow
	if err := s.db.Raw(`
		SELECT feed_seq, id, operation, source_identity, snapshot, observed_at
		FROM meta.data_item_changes
		WHERE tenant_id = ? AND feed_seq > ?
		ORDER BY feed_seq ASC
		LIMIT ?
	`, tenantID, afterSeq, limit+1).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("list data item changes: %w", err)
	}

	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	changes := make([]models.DataItemChange, 0, len(rows))
	nextSeq := afterSeq
	for _, row := range rows {
		changeID := EncodeDataItemChangeCursor(row.ID)
		changes = append(changes, models.DataItemChange{
			ChangeID:       changeID,
			Operation:      row.Operation,
			SourceIdentity: row.SourceIdentity,
			SourceVersion:  catalogfeed.Version(row.FeedSeq),
			ObservedAt:     row.ObservedAt,
			Snapshot:       row.Snapshot,
		})
		nextSeq = row.FeedSeq
	}

	return &models.DataItemChangesResponse{
		SchemaVersion: models.DataItemChangesSchemaVersion,
		Changes:       changes,
		NextCursor:    EncodeDataItemChangeCursor(nextSeq),
		HasMore:       hasMore,
	}, nil
}

func EncodeDataItemChangeCursor(id int64) string {
	return catalogfeed.Encode(id)
}

func DecodeDataItemChangeCursor(cursor string) (int64, error) {
	seq, err := catalogfeed.Decode(cursor)
	if err != nil {
		return 0, fmt.Errorf("%w: malformed after_cursor", metaErrors.ErrInvalidChangeCursor)
	}
	return seq, nil
}
