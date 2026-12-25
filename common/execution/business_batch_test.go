package execution

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestBusinessBatchUsesPlannedCalendar(t *testing.T) {
	for _, tc := range []struct{ period, zone, due, start, end, date string }{
		{"day", "America/New_York", "2026-03-09T06:30Z", "2026-03-08T05:00Z", "2026-03-09T04:00Z", "2026-03-08"},
		{"day", "America/New_York", "2026-11-02T06:30Z", "2026-11-01T04:00Z", "2026-11-02T05:00Z", "2026-11-01"},
		{"hour", "America/New_York", "2026-11-01T06:15Z", "2026-11-01T05:00Z", "2026-11-01T06:00Z", "2026-11-01"},
		{"month", "Asia/Shanghai", "2024-02-29T18:00Z", "2024-01-31T16:00Z", "2024-02-29T16:00Z", "2024-02-01"},
		{"month", "UTC", "2026-01-01T09:00Z", "2025-12-01T00:00Z", "2026-01-01T00:00Z", "2025-12-01"},
	} {
		const format = "2006-01-02T15:04Z"
		due, err := time.Parse(format, tc.due)
		if err != nil {
			t.Fatal(err)
		}
		b, err := BusinessInterval(tc.period, tc.zone, due)
		b.ID = uuid.NewString()
		if err != nil || !b.Valid() || b.Start.Format(format) != tc.start || b.End.Format(format) != tc.end || b.Date != tc.date {
			t.Fatalf("interval %+v err=%v", b, err)
		}
		b.Start = b.Start.Add(time.Second)
		if b.Valid() {
			t.Fatal("accepted modified interval")
		}
	}
}

func TestBusinessWindowFromBatchUsesFrozenUTCInterval(t *testing.T) {
	planned := time.Date(2026, 1, 2, 1, 0, 0, 0, time.UTC)
	batch, err := BusinessInterval("hour", "Asia/Shanghai", planned)
	if err != nil {
		t.Fatal(err)
	}
	batch.ID = uuid.NewString()
	window, err := BusinessWindowFromBatch(&batch)
	if err != nil {
		t.Fatal(err)
	}
	if !window.Start.Equal(batch.Start.UTC()) || !window.End.Equal(batch.End.UTC()) || !window.Start.Before(window.End) {
		t.Fatalf("unexpected window: %#v", window)
	}
}

func TestDecodeBusinessBatchRejectsTamperedSnapshot(t *testing.T) {
	planned := time.Date(2026, 1, 2, 1, 0, 0, 0, time.UTC)
	batch, err := BusinessInterval("hour", "Asia/Shanghai", planned)
	if err != nil {
		t.Fatal(err)
	}
	value := map[string]interface{}{}
	encoded, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &value); err != nil {
		t.Fatal(err)
	}
	value["end"] = batch.Start.Format(time.RFC3339Nano)
	if _, err := DecodeBusinessBatch(value); err == nil {
		t.Fatal("expected tampered business batch to be rejected")
	}
}
