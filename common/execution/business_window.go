package execution

import (
	"encoding/json"
	"fmt"
	"time"
)

// BusinessWindow is the immutable half-open interval consumed by an
// incremental Develop query. The values are UTC instants derived from a
// frozen BusinessBatch and are never supplied by the source data or caller.
type BusinessWindow struct {
	Start time.Time
	End   time.Time
}

func (w BusinessWindow) Valid() bool {
	return !w.Start.IsZero() && !w.End.IsZero() && w.Start.Before(w.End) && w.Start.Location() != nil && w.End.Location() != nil
}

func BusinessWindowFromBatch(batch *BusinessBatch) (BusinessWindow, error) {
	if batch == nil || !batch.Valid() {
		return BusinessWindow{}, ErrReleaseUnavailable
	}
	w := BusinessWindow{Start: batch.Start.UTC(), End: batch.End.UTC()}
	if !w.Valid() {
		return BusinessWindow{}, ErrReleaseUnavailable
	}
	return w, nil
}

// DecodeBusinessBatch decodes a persisted execution snapshot and validates
// the scheduler-derived interval before it can become a query input.
func DecodeBusinessBatch(value interface{}) (*BusinessBatch, error) {
	if value == nil {
		return nil, nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("decode business batch: %w", err)
	}
	var batch BusinessBatch
	if err := json.Unmarshal(data, &batch); err != nil {
		return nil, fmt.Errorf("decode business batch: %w", err)
	}
	if !batch.Valid() {
		return nil, ErrReleaseUnavailable
	}
	return &batch, nil
}
