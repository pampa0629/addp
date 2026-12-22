package service

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/addp/develop/backend/internal/trino"
	"github.com/google/uuid"
)

func TestTrinoStatementTimingCorrelatesOnlyAvailableIDs(t *testing.T) {
	id := uuid.New()
	const nativeID = "20261221_163633_00023_2ag6z"
	for _, tc := range []struct {
		phase     string
		execution uuid.UUID
		query     string
		success   bool
	}{
		{"freeze", uuid.Nil, nativeID, true},
		{"validate", id, "", false},
		{"execute", id, nativeID, true},
	} {
		t.Run(tc.phase, func(t *testing.T) {
			var out bytes.Buffer
			emit := trinoStatementLogger(slog.New(slog.NewJSONHandler(&out, nil)), tc.execution)
			emit(t.Context(), trino.StatementTiming{Validation: tc.phase != "execute", QueryID: tc.query, Elapsed: 132 * time.Millisecond, Success: tc.success})
			var event map[string]any
			if err := json.Unmarshal(out.Bytes(), &event); err != nil {
				t.Fatal(err)
			}
			if event["msg"] != "trino.statement" || event["phase"] != tc.phase || event["duration_ms"] != float64(132) || event["success"] != tc.success {
				t.Fatalf("unexpected timing: %v", event)
			}
			if got, ok := event["execution_id"]; ok != (tc.execution != uuid.Nil) || ok && got != tc.execution.String() {
				t.Fatalf("execution correlation: %v", event)
			}
			if got, ok := event["trino_query_id"]; ok != (tc.query != "") || ok && got != tc.query {
				t.Fatalf("coordinator correlation: %v", event)
			}
		})
	}
}
