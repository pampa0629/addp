package schema

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/addp/common/infra/database"
	"github.com/addp/common/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// This table belongs only to the disposable database fixture. The Common
// runtime account reads and writes it without any schema privileges.
func PrepareStringOrder(t *testing.T, db *gorm.DB) {
	t.Helper()
	ddl := `CREATE TABLE string_order_probe (
		shard INT NOT NULL, seq INT NOT NULL, tenant_id INT NOT NULL,
		label VARCHAR(255) NOT NULL, full_name LONGTEXT NOT NULL,
		fingerprint VARCHAR(64) NOT NULL, PRIMARY KEY (shard,seq),
		UNIQUE (shard,fingerprint))`
	if db.Dialector.Name() == "mysql" {
		ddl += ` DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin
			PARTITION BY RANGE (shard) (
			PARTITION p0 VALUES LESS THAN (1), PARTITION p1 VALUES LESS THAN (2),
			PARTITION p2 VALUES LESS THAN (3), PARTITION p3 VALUES LESS THAN (4))`
	}
	if err := db.Exec(ddl).Error; err != nil {
		t.Fatal(err)
	}
}

type stringOrderRow struct {
	Shard, Seq, TenantID         int
	Label, FullName, Fingerprint string
}

const orderProbe = "string_order_probe"

func TestStringOrderOffline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "order.db")
	open := func() *gorm.DB {
		db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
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
	PrepareStringOrder(t, writer)
	CheckStringOrder(t, writer, reader)
}

// Native MySQL retains the server's SET NAMES default. Exact identity,
// path and order are properties of the binary columns tested below.
func validStringSession(db *gorm.DB, collation string, folded, padded int) bool {
	if database.IsOceanBase(db) {
		return collation == "utf8mb4_0900_bin" && folded == 0 && padded == 0
	}
	return strings.HasPrefix(collation, "utf8mb4_")
}

func CheckStringOrder(t *testing.T, writer, reader *gorm.DB) {
	t.Helper()
	if writer.Dialector.Name() == "mysql" {
		for _, db := range []*gorm.DB{writer, reader} {
			var client, connection, results, collation string
			var folded, padded int
			err := db.Raw(`SELECT @@character_set_client,@@character_set_connection,@@character_set_results,@@collation_connection,
				'A'='a','名'='名 '`).Row().Scan(&client, &connection, &results, &collation, &folded, &padded)
			if err != nil || client != "utf8mb4" || connection != "utf8mb4" || results != "utf8mb4" || !validStringSession(db, collation, folded, padded) {
				t.Fatalf("session %s/%s/%s %s case=%d pad=%d: %v", client, connection, results, collation, folded, padded, err)
			}
		}
	}

	// Identical labels span all partitions and two distinct primary keys per
	// partition. Neither the label nor the (label,shard) pair is a cursor.
	long := strings.Repeat("测", 254)
	labels := []string{"重庆", "阿坝", "北京", "北京 ", "上海", "上海市", "杭州", "𠮷", "🌐", "A", "a", "Ａ", "a ", "é", "e\u0301", "e", "%_", " ", long + "甲", long + "乙"}
	var all, want []stringOrderRow
	for shard := 0; shard < 4; shard++ {
		for i, label := range labels {
			for copyNo := 0; copyNo < 3; copyNo++ {
				tenant := 7
				if copyNo == 2 {
					tenant = 8
				}
				full := models.JoinObjectPath("bucket", fmt.Sprintf("目录🧭/%d/%d/", shard, copyNo), label)
				row := stringOrderRow{Shard: shard, Seq: i*3 + copyNo, TenantID: tenant, Label: label, FullName: full, Fingerprint: models.GenerateItemFingerprint(26, full)}
				all = append(all, row)
				if tenant == 7 {
					want = append(want, row)
				}
			}
		}
	}
	slices.Reverse(all)
	if err := writer.Table(orderProbe).CreateInBatches(&all, 37).Error; err != nil {
		t.Fatal(err)
	}
	if reader.Dialector.Name() == "mysql" {
		for shard := 0; shard < 4; shard++ {
			var count, exact int
			query := fmt.Sprintf(`SELECT COUNT(*),SUM(fingerprint=LOWER(SHA2(CONCAT('26:',full_name),256)))
				FROM string_order_probe PARTITION(p%d) WHERE shard=? AND tenant_id=7`, shard)
			if err := reader.Raw(query, shard).Row().Scan(&count, &exact); err != nil || count != len(labels)*2 || exact != count {
				t.Fatalf("p%d count=%d exact=%d: %v", shard, count, exact, err)
			}
		}
	}
	// Hold the path prefix fixed. Equivalent-looking suffixes must each
	// resolve to exactly one original row, independently of digest lookup.
	for _, row := range want {
		if row.Shard != 0 || row.Seq%3 != 0 {
			continue
		}
		var paths []stringOrderRow
		err := reader.Table(orderProbe).Where("tenant_id=? AND full_name=?", row.TenantID, row.FullName).Find(&paths).Error
		if err != nil || len(paths) != 1 || paths[0] != row {
			t.Fatalf("exact path for %q returned %d rows: %v", row.Label, len(paths), err)
		}
	}
	shardRow := want[0]
	var aliases int64
	err := reader.Table(orderProbe).Where("fingerprint IN ?", []string{strings.ToUpper(shardRow.Fingerprint), shardRow.Fingerprint + " "}).Count(&aliases).Error
	if err != nil || aliases != 0 {
		t.Fatalf("fingerprint aliases=%d: %v", aliases, err)
	}

	slices.SortFunc(want, func(a, b stringOrderRow) int {
		return cmp.Or(strings.Compare(a.Label, b.Label), cmp.Compare(a.Shard, b.Shard), cmp.Compare(a.Seq, b.Seq))
	})
	for _, ascending := range []bool{true, false} {
		order, predicate := "label,shard,seq", "(label,shard,seq) > (?,?,?)"
		if !ascending {
			slices.Reverse(want)
			order, predicate = "label DESC,shard DESC,seq DESC", "(label,shard,seq) < (?,?,?)"
		}
		for _, size := range []int{3, 11} {
			offset := 0
			var last stringOrderRow
			for {
				q := reader.Table(orderProbe).Where("tenant_id=?", 7).Order(order).Limit(size)
				if offset != 0 {
					q = q.Where(predicate, last.Label, last.Shard, last.Seq)
				}
				var rows []stringOrderRow
				if err := q.Find(&rows).Error; err != nil {
					t.Fatal(err)
				}
				end := min(offset+size, len(want))
				if !slices.Equal(rows, want[offset:end]) {
					t.Fatalf("binary order %s size=%d offset=%d got %d rows, expected slice [%d:%d]", order, size, offset, len(rows), offset, end)
				}
				if len(rows) == 0 {
					break
				}
				last = rows[len(rows)-1]
				offset = end
			}
		}
	}
	t.Logf("exact UTF-8 order: %d/%d tenant rows, 4 shard keys, ascending and descending, pages 3/11", len(want), len(all))
}
