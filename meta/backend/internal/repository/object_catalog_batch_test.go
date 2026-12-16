package repository

import (
	"errors"
	"fmt"
	"slices"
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
	const n = 2*commonclient.ManagerContentBatchLimit + 1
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
	must(db.Exec("CREATE TRIGGER meta.record_change AFTER UPDATE ON meta_item BEGIN INSERT INTO effects VALUES(NEW.fingerprint,NEW.index_delete_operation_id); END").Error)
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
