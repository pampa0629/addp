package engineaccess

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	commonlogger "github.com/addp/common/logger"
	"github.com/addp/common/middleware/requestid"
	"github.com/addp/system/internal/iam"
	"gorm.io/gorm"
)

func TestSourceObservationSharesReadOnlySnapshotWithIAM(t *testing.T) {
	ctx := t.Context()
	db := productionBindingDB(t)
	savepoint := false
	err := db.Callback().Raw().Before("gorm:raw").Register("fixture:observe_savepoint", func(tx *gorm.DB) {
		if strings.HasPrefix(tx.Statement.SQL.String(), "SAVEPOINT ") {
			savepoint = true
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	entered := false
	err = NewRepository(db).readCommitted(ctx, func(tx *Repository) error {
		return tx.identity().ReadOnlyRepeatableReadTransaction(ctx, func(*iam.Repository) error {
			entered = true
			return nil
		})
	})
	if err != nil || !entered {
		t.Fatalf("nested IAM read did not reuse the source observation snapshot: entered=%t, err=%v", entered, err)
	}
	if savepoint {
		t.Fatal("nested IAM read attempted a savepoint inside the read-only observation")
	}
}

func TestSourceSnapshotTimingPreservesTransaction(t *testing.T) {
	db := productionBindingDB(t)
	ctx := context.WithValue(t.Context(), requestid.RequestIDKey, "9694c830-7240-42b1-b0f4-11b47b062ee8")
	var output bytes.Buffer
	commonlogger.Init(commonlogger.Options{Writer: &output})
	t.Cleanup(func() { commonlogger.Init(commonlogger.Options{}) })
	denied := errors.New("private authorization decision")
	for _, tc := range []struct {
		result      string
		callbackErr error
		id          int
	}{
		{"commit", nil, 101}, {"rollback_requested", denied, 102},
	} {
		output.Reset()
		err := NewRepository(db).sourceSnapshot(ctx, false, func(tx *Repository) error {
			if err := tx.db.Exec("INSERT INTO system.engines (id) VALUES (?)", tc.id).Error; err != nil {
				return err
			}
			time.Sleep(101 * time.Millisecond)
			return tc.callbackErr
		})
		if err != tc.callbackErr {
			t.Fatal(err)
		}
		var count int64
		if err := db.Table("system.engines").Where("id IN (101,102)").Count(&count).Error; err != nil || count != 1 {
			t.Fatal(err, count)
		}
		var record map[string]any
		if err := json.Unmarshal(output.Bytes(), &record); err != nil {
			t.Fatal(err, output.String())
		}
		if record["request_id"] != requestid.FromContext(ctx) || record["event"] != "engineaccess.source_snapshot" ||
			record["result"] != tc.result || record["body_ms"].(float64) < 100 || record["pool_wait_count_delta"] != float64(0) ||
			strings.Contains(output.String(), "private") || strings.Contains(output.String(), "INSERT") {
			t.Fatal(output.String())
		}
		sum := record["begin_ms"].(float64) + record["body_ms"].(float64) + record["finish_ms"].(float64)
		if math.Abs(sum-record["elapsed_ms"].(float64)) > 0.001 {
			t.Fatal(record)
		}
	}
	output.Reset()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	err := NewRepository(db).readCommitted(canceled, func(*Repository) error { t.Fatal("entered canceled transaction"); return nil })
	if !errors.Is(err, context.Canceled) || !strings.Contains(output.String(), `"result":"begin_error"`) {
		t.Fatal(err, output.String())
	}
}
