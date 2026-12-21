package schema

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	driver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// This table belongs to the disposable gate, never to a migration. Only the
// installation identity creates it. Both runtime connections use DML only.
func PrepareSQLLimits(t *testing.T, db *gorm.DB) {
	t.Helper()
	ddl := `CREATE TABLE sql_limits_probe (
 shard INT NOT NULL, seq BIGINT NOT NULL, tenant_id INT NOT NULL, sort_value INT NOT NULL,
 revision INT NOT NULL, note LONGTEXT NOT NULL, doc JSON NOT NULL, body LONGBLOB NOT NULL,
 PRIMARY KEY (seq,shard))`
	if db.Dialector.Name() == "mysql" {
		ddl += " DEFAULT CHARSET=utf8mb4 PARTITION BY HASH(shard) PARTITIONS 4"
	}
	if err := db.Exec(ddl).Error; err != nil {
		t.Fatal(err)
	}
}

type limitsRow struct {
	Shard, Seq, TenantID, SortValue, Revision int
	Note, Doc                                 string
	Body                                      []byte
}

func (limitsRow) TableName() string { return "sql_limits_probe" }

func TestSQLLimitsOffline(t *testing.T) {
	// Separate pools observe visibility across a real commit or rollback.
	path := filepath.Join(t.TempDir(), "limits.db")
	open := func() *gorm.DB {
		db, err := gorm.Open(sqlite.Open(path+"?_journal_mode=WAL"), &gorm.Config{TranslateError: true, Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Close() })
		return db
	}
	writer, reader := open(), open()
	PrepareSQLLimits(t, writer)
	CheckSQLLimits(t, writer, reader)
}

func CheckSQLLimits(t *testing.T, writer, reader *gorm.DB) {
	t.Helper()
	const count = 8193
	const batch = 256
	rows := make([]limitsRow, count)
	for i := range rows {
		rows[i] = limitsRow{Shard: i % 4, Seq: i / 4, TenantID: 7, SortValue: (i / 4) % 11, Revision: 1, Doc: "{}", Body: []byte{0}}
	}
	// Include a different tenant in the same partitions and sort groups.
	for i := 17; i < count; i += 97 {
		rows[i].TenantID = 8
	}
	text := strings.Repeat("数据🌐", 110000)
	doc, err := json.Marshal(map[string]string{"body": text})
	if err != nil {
		t.Fatal(err)
	}
	binary := bytes.Repeat([]byte{0, 255, 10, 13, 39, 92, 128, 1}, 131073)
	rows[0].Note, rows[0].Doc, rows[0].Body = text, string(doc), binary
	ctx := t.Context()
	writer = writer.WithContext(ctx)
	reader = reader.WithContext(ctx)
	if writer.Dialector.Name() == "mysql" {
		var size int64
		if err := writer.Raw("SELECT @@SESSION.max_allowed_packet").Row().Scan(&size); err != nil || size <= 0 {
			t.Fatalf("packet setting %d: %v", size, err)
		}
		t.Logf("server max_allowed_packet=%d", size)
	}
	// A successful prefix must not be visible to the other connection, even
	// when only the final statement fails. Reuse every key after the rollback.
	const totals = "SELECT COUNT(*),COALESCE(SUM(revision),0) FROM sql_limits_probe"
	check := func(db *gorm.DB, wantRows, wantSum int) error {
		var n, sum int
		if err := db.Raw(totals).Row().Scan(&n, &sum); err != nil {
			return err
		}
		if n != wantRows || sum != wantSum {
			return fmt.Errorf("rows/revision sum=%d/%d, want %d/%d", n, sum, wantRows, wantSum)
		}
		return nil
	}
	write := func(tx *gorm.DB) error {
		if err := tx.CreateInBatches(&rows, batch).Error; err != nil {
			return err
		}
		for group := range slices.Chunk(rows, batch) {
			ids := make([]int, len(group))
			for j, row := range group {
				ids[j] = row.Seq
			}
			result := tx.Model(&limitsRow{}).Where("seq IN ?", slices.Compact(ids)).Update("revision", 2)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != int64(len(group)) {
				return fmt.Errorf("updated %d rows, want %d", result.RowsAffected, len(group))
			}
		}
		if err := check(tx, count, 2*count); err != nil {
			return err
		}
		if err := check(reader, 0, 0); err != nil {
			return fmt.Errorf("uncommitted peer read: %w", err)
		}
		return nil
	}
	var conflict error
	err = writer.Transaction(func(tx *gorm.DB) error {
		if err := write(tx); err != nil {
			return err
		}
		conflict = tx.Create(&rows[count-1]).Error
		return conflict
	})
	if conflict == nil {
		t.Fatalf("failed to reach the duplicate key check or duplicate accepted: %v", err)
	}
	var mysqlErr *driver.MySQLError
	if err != conflict || !(errors.Is(err, gorm.ErrDuplicatedKey) || errors.As(err, &mysqlErr) && mysqlErr.Number == 1062) {
		t.Fatalf("expected duplicate at transaction tail: %v", err)
	}
	if err := check(reader, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := writer.Transaction(write); err != nil {
		t.Fatal(err)
	}
	if err := check(reader, count, 2*count); err != nil {
		t.Fatal(err)
	}
	var got limitsRow
	if err := reader.Where("shard=0 AND seq=0").Take(&got).Error; err != nil {
		t.Fatal(err)
	}
	var obj map[string]string
	if err := json.Unmarshal([]byte(got.Doc), &obj); err != nil || len(obj) != 1 || obj["body"] != text || got.Note != text || !bytes.Equal(got.Body, binary) {
		t.Fatal("large text, JSON or binary changed")
	}
	t.Logf("rows=%d batch=%d rollback=empty committed=%d text=%d JSON input=%d binary=%d text_sha256=%x binary_sha256=%x", count, batch, count, len(text), len(doc), len(binary), sha256.Sum256([]byte(text)), sha256.Sum256(binary))
	if reader.Dialector.Name() == "mysql" {
		for p := 0; p < 4; p++ {
			var n int
			if err := reader.Raw(fmt.Sprintf("SELECT COUNT(*) FROM sql_limits_probe PARTITION(p%d)", p)).Row().Scan(&n); err != nil || n == 0 {
				t.Fatalf("p%d rows=%d: %v", p, n, err)
			}
			t.Logf("p%d rows=%d", p, n)
		}
	}
	checkLimitsPages(t, reader, rows)
}

func checkLimitsPages(t *testing.T, db *gorm.DB, rows []limitsRow) {
	t.Helper()
	var want []limitsRow
	for _, row := range rows {
		if row.TenantID == 7 {
			want = append(want, row)
		}
	}
	slices.SortFunc(want, func(a, b limitsRow) int {
		if a.SortValue != b.SortValue {
			return b.SortValue - a.SortValue
		}
		if a.Seq != b.Seq {
			return b.Seq - a.Seq
		}
		return b.Shard - a.Shard
	})
	query := func() *gorm.DB {
		return db.Model(&limitsRow{}).Select("seq,shard,sort_value,tenant_id,revision").Where("tenant_id=?", 7).Order("sort_value DESC,seq DESC,shard DESC")
	}
	const size = 137
	verify := func(start int, page []limitsRow) {
		t.Helper()
		if len(page) != min(size, len(want)-start) {
			t.Fatalf("page at %d: got %d rows", start, len(page))
		}
		for j, row := range page {
			expected := want[start+j]
			if row.Seq != expected.Seq || row.Shard != expected.Shard || row.SortValue != expected.SortValue || row.TenantID != 7 || row.Revision != 2 {
				t.Fatalf("wrong row at %d: seq=%d want %d", start+j, row.Seq, expected.Seq)
			}
		}
	}
	var deep []limitsRow
	if err := query().Offset(8000).Limit(size).Find(&deep).Error; err != nil {
		t.Fatal(err)
	}
	verify(8000, deep)
	var last limitsRow
	for start := 0; ; {
		q := query()
		if start > 0 {
			q = q.Where("sort_value < ? OR (sort_value = ? AND (seq < ? OR (seq = ? AND shard < ?)))", last.SortValue, last.SortValue, last.Seq, last.Seq, last.Shard)
		}
		var page []limitsRow
		if err := q.Limit(size).Find(&page).Error; err != nil {
			t.Fatal(err)
		}
		verify(start, page)
		if len(page) == 0 {
			break
		}
		start += len(page)
		last = page[len(page)-1]
	}
	t.Logf("tenant=7 rows=%d page_size=%d offset=8000", len(want), size)
}
