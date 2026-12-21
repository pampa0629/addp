package repository

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	commonclient "github.com/addp/common/client"
	"github.com/addp/meta/internal/models"
	"gorm.io/gorm"
)

func TestObjectInventoryBatchOrderAndRollback(t *testing.T) {
	db := openScanRepositoryTestDB(t)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := models.MetaNode{ID: 1, TenantID: 7, EngineID: 9, NodeType: "bucket", Name: "root"}
	must(db.Create(&root).Error)
	const n = 2*inventoryBatchSize + 1
	key := func(i int) string { return fmt.Sprintf("%064x", n+4-i) }
	for i := 0; i < n+3; i++ {
		item := models.MetaItem{TenantID: 7, EngineID: 9, NodeID: 1, ItemType: "object", Name: key(i), Fingerprint: key(i)}
		if i == n+1 {
			item.TenantID++
		}
		if i == n+2 {
			item.EngineID++
		}
		must(db.Create(&item).Error)
	}
	for _, i := range []int{0, n - 1, n - 2} {
		must(db.Create(&models.ObjectIndexDeletion{TenantID: 7, EngineID: 9, Fingerprint: key(i), OperationID: fmt.Sprint("original-", i), Confirmed: i == n-2, Restored: i == n-2}).Error)
	}
	must(db.Exec("CREATE TABLE meta.effects(fp TEXT PRIMARY KEY, op TEXT NOT NULL)").Error)
	must(db.Exec("CREATE TABLE meta.counters(tenant INTEGER PRIMARY KEY, revision INTEGER, position INTEGER)").Error)
	must(db.Exec("INSERT INTO meta.counters VALUES(7,10,20)").Error)
	must(db.Exec(`CREATE TRIGGER meta.record_change AFTER UPDATE ON meta_item BEGIN
        UPDATE counters SET revision=revision+1, position=position+1 WHERE tenant=NEW.tenant_id;
        INSERT INTO effects VALUES(NEW.fingerprint,NEW.index_delete_operation_id);
    END`).Error)
	var order []string
	var keys []string
	must(db.Callback().Query().After("gorm:query").Register("test:locks", func(tx *gorm.DB) {
		if rows, ok := tx.Statement.Dest.(*[]models.ObjectIndexDeletion); ok {
			order = append(order, "lookup")
			for _, row := range *rows {
				keys = append(keys, row.Fingerprint)
			}
		}
	}))
	must(db.Callback().Create().After("gorm:create").Register("test:staging", func(tx *gorm.DB) {
		if tx.Statement.Schema != nil && tx.Statement.Schema.Table == "meta.object_index_deletions" {
			order = append(order, "stage")
		}
	}))
	fail := errors.New("abort after second update")
	updates := 0
	must(db.Callback().Update().After("gorm:update").Register("test:batch", func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "object_index_deletions") {
			t.Error("inventory update reads deletion records while holding tenant locks")
		}
		updates++
		order = append(order, "update")
		if updates == 2 && fail != nil {
			tx.AddError(fail)
		}
	}))
	repo := NewScanRepository(db)
	run := func() error {
		return repo.SoftDeleteMissingObjectItems(t.Context(), &root, map[string]bool{key(n): true})
	}
	count := func(query string, want int) {
		t.Helper()
		var got int
		must(db.Raw("SELECT COUNT(*) FROM meta." + query).Row().Scan(&got))
		if got != want {
			t.Fatalf("%s: got %d want %d", query, got, want)
		}
	}
	if err := run(); !errors.Is(err, fail) {
		t.Fatalf("expected injected failure, got %v", err)
	}
	count("meta_item WHERE deleted_at IS NOT NULL OR index_delete_operation_id<>''", 0)
	count("object_index_deletions", 3)
	count("object_index_deletions WHERE confirmed AND restored AND operation_id LIKE 'original-%'", 1)
	count("effects", 0)
	count("counters WHERE revision=10 AND position=20", 1)
	fail = nil
	order, keys, updates = nil, nil, 0
	must(run())
	if !slices.Equal(order, []string{"lookup", "stage", "lookup", "stage", "lookup", "update", "update", "update"}) || !slices.IsSorted(keys) {
		t.Fatalf("lock/update order=%v, prior keys=%v", order, keys)
	}
	count("meta_item WHERE deleted_at IS NULL", 3)
	count("meta_item WHERE deleted_at IS NOT NULL AND (tenant_id<>7 OR engine_id<>9)", 0)
	count("object_index_deletions", n)
	count("effects e JOIN object_index_deletions d ON d.fingerprint=e.fp AND d.operation_id=e.op WHERE NOT d.confirmed AND NOT d.restored", n)
	count(fmt.Sprintf("counters WHERE revision=%d AND position=%d", 10+n, 20+n), 1)
	count("effects WHERE op LIKE 'original-%'", 2)
	for _, i := range []int{0, n - 1} {
		var op string
		must(db.Raw("SELECT op FROM meta.effects WHERE fp=?", key(i)).Row().Scan(&op))
		if op != fmt.Sprint("original-", i) {
			t.Fatal(op)
		}
	}
	var maxBatch int
	must(db.Raw("SELECT MAX(n) FROM (SELECT COUNT(*) AS n FROM meta.object_index_deletions GROUP BY operation_id) AS batches").Row().Scan(&maxBatch))
	if maxBatch != commonclient.ManagerContentBatchLimit {
		t.Fatalf("largest operation: %d", maxBatch)
	}
	must(run())
	if updates != 3 {
		t.Fatal("repeated inventory mutated deleted rows")
	}
}

// Simulate a committed change between discovering candidates and locking
// them. A lock wait must not turn a moved or renamed item into a deletion.
func TestObjectInventoryRechecksLockedRows(t *testing.T) {
	db := openScanRepositoryTestDB(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	pool, err := db.DB()
	must(err)
	defer pool.Close()
	root := models.MetaNode{ID: 1, TenantID: 7, EngineID: 9, NodeType: "bucket", Name: "root"}
	must(db.Create(&root).Error)
	for id, fp := range []string{"moved", "renamed", "concurrent", "missing", "observed"} {
		must(db.Create(&models.MetaItem{ID: uint(id + 1), TenantID: 7, EngineID: 9, NodeID: 1, Name: fp, Fingerprint: fp}).Error)
	}
	var locks int
	must(db.Callback().Query().Before("gorm:query").Register("test:between", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Clauses["FOR"]; !ok {
			return
		}
		if _, ok := tx.Statement.Model.(*models.MetaItem); !ok {
			return
		}
		locks++
		if locks == 1 {
			tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Exec("UPDATE meta.meta_item SET node_id=2 WHERE id=1").Error)
			tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Exec("UPDATE meta.meta_item SET fingerprint='changed' WHERE id=2").Error)
			tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Exec("UPDATE meta.meta_item SET deleted_at=CURRENT_TIMESTAMP WHERE id=3").Error)
		}
	}))
	must(db.Callback().Query().After("gorm:query").Register("test:exact", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Clauses["FOR"]; !ok {
			return
		}
		if _, ok := tx.Statement.Model.(*models.MetaItem); !ok {
			return
		}
		sql := tx.Statement.SQL.String()
		if strings.Contains(sql, "WITH RECURSIVE") || !strings.Contains(sql, "`id` IN (?,?,?,?)") {
			t.Errorf("unexpected inventory lock: %s", sql)
		}
	}))
	must(NewScanRepository(db).SoftDeleteMissingObjectItems(t.Context(), &root, map[string]bool{"observed": true}))
	var changes []string
	must(db.Model(&models.ObjectIndexDeletion{}).Pluck("fingerprint", &changes).Error)
	if locks != 1 || !slices.Equal(changes, []string{"missing"}) {
		t.Fatalf("locks=%d changes=%v", locks, changes)
	}
}

// A fingerprint is global. A mismatched deletion must not be reused or
// overwritten, even when already confirmed.
func TestObjectInventoryRejectsForeignOperation(t *testing.T) {
	db := openScanRepositoryTestDB(t)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	root := models.MetaNode{ID: 1, TenantID: 7, EngineID: 9, NodeType: "bucket", Name: "root"}
	item := models.MetaItem{ID: 1, TenantID: 7, EngineID: 9, NodeID: 1, Name: "file", Fingerprint: "missing"}
	for _, row := range []any{&root, &item} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []models.ObjectIndexDeletion{
		{Fingerprint: item.Fingerprint, TenantID: 8, EngineID: 9, OperationID: "pending"},
		{Fingerprint: item.Fingerprint, TenantID: 7, EngineID: 10, OperationID: "confirmed", Confirmed: true},
	} {
		if err := db.Create(&d).Error; err != nil {
			t.Fatal(err)
		}
		if err := NewScanRepository(db).SoftDeleteMissingObjectItems(t.Context(), &root, nil); err == nil {
			t.Fatal("accepted a deletion from another scope")
		}
		var got models.ObjectIndexDeletion
		if err := db.Take(&got).Error; err != nil || got != d {
			t.Fatalf("operation changed: %+v %v", got, err)
		}
		if err := db.First(&models.MetaItem{}, item.ID).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Delete(&d).Error; err != nil {
			t.Fatal(err)
		}
	}
}
