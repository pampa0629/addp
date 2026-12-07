package capture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/addp/transfer/internal/models"
)

var (
	ErrPostgresResumeOffsetInvalid     = errors.New("PostgreSQL CDC resume requires a usable original connector offset")
	ErrPostgresResumeOffsetUnavailable = errors.New("PostgreSQL CDC resume offset verification is unavailable")
)

func (s *Supervisor) checkPostgresResumeOffset(ctx context.Context, resource *models.CaptureResource) error {
	committed, snapshotCompleted, err := s.store.BufferCommittedPosition(ctx, resource)
	if err != nil {
		return fmt.Errorf("%w: read target apply position: %w", ErrPostgresResumeOffsetUnavailable, err)
	}
	if !snapshotCompleted && (committed == nil || *committed == 0) {
		return nil
	}
	offsets, err := s.connect.Offsets(ctx, resource.ConnectorName)
	if err != nil {
		return fmt.Errorf("%w: read Connect offsets: %w", ErrPostgresResumeOffsetUnavailable, err)
	}
	if offsets == nil || len(offsets.Offsets) != 1 {
		return ErrPostgresResumeOffsetInvalid
	}
	offset := offsets.Offsets[0]
	var server string
	if len(offset.Partition) != 1 || json.Unmarshal(offset.Partition["server"], &server) != nil || server != resource.ConnectorName {
		return ErrPostgresResumeOffsetInvalid
	}
	// Debezium serializes PostgreSQL's LSN as a Java long and treats zero as invalid.
	var lsn int64
	if json.Unmarshal(offset.Offset["lsn"], &lsn) != nil || lsn == 0 {
		return ErrPostgresResumeOffsetInvalid
	}
	// A saved LSN can still belong to an unfinished snapshot. The PostgreSQL
	// offset loader clears snapshot state only after the last record or completion.
	if _, snapshot := offset.Offset["snapshot"]; snapshot &&
		string(offset.Offset["last_snapshot_record"]) != "true" &&
		string(offset.Offset["snapshot_completed"]) != "true" {
		return ErrPostgresResumeOffsetInvalid
	}
	return nil
}
