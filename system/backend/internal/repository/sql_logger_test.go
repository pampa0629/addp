package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	commonlogger "github.com/addp/common/logger"
	"github.com/addp/common/runtimelog"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestPlatformSQLTrace(t *testing.T) {
	var out bytes.Buffer
	commonlogger.Init(commonlogger.Options{Writer: &out})
	t.Cleanup(func() { commonlogger.Init(commonlogger.Options{}) })
	l := platformSQLLogger()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: l})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	const marker = "private-canary"
	check := func(level, op string, rows int64) {
		t.Helper()
		defer out.Reset()
		if strings.Contains(out.String(), marker) || bytes.Count(out.Bytes(), []byte("\n")) != 1 {
			t.Fatal("unsafe or split SQL diagnostic")
		}
		entry := runtimelog.Normalize(runtimelog.Options{}, "stdout", out.Bytes(), 1, false)
		var rec struct {
			Level   string
			SQL     string
			Rows    int64
			Elapsed int64 `json:"elapsed_ms"`
			Error   string
		}
		if err := json.Unmarshal([]byte(entry.Message), &rec); err != nil {
			t.Fatal(err)
		}
		if rec.Level != level || !strings.HasPrefix(rec.SQL, op+" sql_logger_test.go:") || rec.Rows != rows || (level == "WARN" && rec.Elapsed < 200) || (level == "ERROR" && rec.Error == "") {
			t.Errorf("missing %s %s metadata, rows=%d, got %q %q %d", level, op, rows, rec.Level, rec.SQL, rec.Rows)
		}
	}
	var got string
	if err := db.Debug().Raw("select\n ? as v", marker).Scan(&got).Error; err != nil || got != marker {
		t.Fatal("Scan returned different data")
	}
	check("INFO", "SELECT", 1)
	if err := db.Session(&gorm.Session{Logger: l.LogMode(logger.Silent)}).Exec("create table private_rows (v text)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Debug().Exec("insert into private_rows values (?)", marker).Error; err != nil {
		t.Fatal(err)
	}
	check("INFO", "INSERT", 1)
	if err := db.Raw("SELECT v FROM private_rows").Scan(&got).Error; err != nil || got != marker {
		t.Fatal("stored value changed")
	}
	out.Reset()
	failed := db.Raw("select * from \"private-canary\"").Scan(&got)
	if failed.Error == nil || !strings.Contains(failed.Error.Error(), marker) || failed.RowsAffected != -1 {
		t.Fatal("original error not returned")
	}
	check("ERROR", "SELECT", failed.RowsAffected)
	query := func() (string, int64) { return "WITH\tsecret AS (SELECT 'private-canary')\nSELECT 1", 3 }
	l.Trace(t.Context(), time.Now().Add(-time.Second), query, nil)
	check("WARN", "WITH", 3)
	l.Trace(t.Context(), time.Now(), func() (string, int64) { return marker, 0 }, errors.New(marker))
	check("ERROR", "OTHER", 0)
	for _, level := range []logger.LogLevel{logger.Warn, logger.Info} {
		l.LogMode(level).Error(context.Background(), "driver failed %v", errors.New(marker))
		if out.Len() == 0 || strings.Contains(out.String(), marker) {
			t.Fatal("driver error leaked or dropped")
		}
		out.Reset()
	}
	// The first lookup during registration or OAuth issuance may legitimately
	// have no row. A missing table above must still produce a real error.
	type privateRow struct{ V string }
	var row privateRow
	lookup := func(db *gorm.DB) *gorm.DB {
		return db.Table("private_rows").Where("v = ?", "private-canary-absent").Take(&row)
	}
	if result := lookup(db); !errors.Is(result.Error, gorm.ErrRecordNotFound) || result.RowsAffected != 0 || out.Len() != 0 {
		t.Fatal("expected an unlogged empty result with the original not-found error")
	}
	if result := lookup(db.Debug()); !errors.Is(result.Error, gorm.ErrRecordNotFound) {
		t.Fatal("debug changed not-found result")
	}
	check("INFO", "SELECT", 0)
	l.Trace(t.Context(), time.Now().Add(-time.Second), func() (string, int64) {
		return "SELECT 'private-canary'", 0
	}, gorm.ErrRecordNotFound)
	check("WARN", "SELECT", 0)
	l.Trace(t.Context(), time.Now(), func() (string, int64) { t.Fatal("fast query evaluated"); return "", 0 }, nil)
	l.LogMode(logger.Silent).Trace(t.Context(), time.Now().Add(-time.Second), query, errors.New(marker))
	if out.Len() != 0 {
		t.Fatal("silent session emitted a trace")
	}
}
