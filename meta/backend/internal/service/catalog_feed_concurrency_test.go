package service

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	commonclient "github.com/addp/common/client"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/infra/database/databasetest"
	"github.com/addp/meta/internal/config"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/repository"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Isolate the actual log trigger from the separate authorization-basis lock.
// Distinct item IDs must serialize only on the tenant's position, even on
// concurrent first use. Run with the existing disposable runtime account.
func TestCatalogFeedConcurrentAppend(t *testing.T) {
	if os.Getenv("ADDP_TEST_CATALOG_FEED") != "1" {
		t.Skip("requires an isolated Meta installation")
	}
	db, err := repository.OpenRuntimeDatabase(config.LoadConfig())
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	peer, reader := db, db
	if database.IsOceanBase(db) {
		hosts := []string{os.Getenv("ADDP_TEST_META_PEER"), os.Getenv("ADDP_TEST_META_READER")}
		if hosts[0] == "" || hosts[1] == "" || hosts[0] == hosts[1] || hosts[0] == os.Getenv("ADDP_MYSQL_HOST") || hosts[1] == os.Getenv("ADDP_MYSQL_HOST") {
			t.Fatal("need three distinct OceanBase endpoints")
		}
		open := func(host string) *gorm.DB {
			t.Setenv("ADDP_MYSQL_HOST", host)
			conn, err := repository.OpenRuntimeDatabase(config.LoadConfig())
			if err != nil {
				t.Fatal(err)
			}
			pool, err := conn.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { pool.Close() })
			return conn
		}
		peer, reader = open(hosts[0]), open(hosts[1])
	} else if os.Getenv("ADDP_TEST_META_PEER") != "" {
		t.Fatal("expected OceanBase")
	}
	if !t.Run("inventory", func(t *testing.T) { checkInventoryWriters(t, db, peer, reader) }) {
		return
	}
	insert := func(tx *gorm.DB, tenant, item int) error {
		return tx.Exec("INSERT INTO meta.data_item_changes (tenant_id,item_id,source_identity,operation,snapshot) VALUES (?,?,?,'upsert','{}')", tenant, item, "gate").Error
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const tenant = 71818
	for _, commit := range []bool{false, true} {
		held := db.Begin()
		must(held.Error)
		defer held.Rollback()
		must(insert(held, tenant, 1))
		must(peer.Connection(func(conn *gorm.DB) error {
			tx := conn.Session(&gorm.Session{NewDB: true})
			if err := databasetest.SetLockWait(tx, false); err != nil {
				return err
			}
			err := insert(tx, tenant, 2)
			if !databasetest.LockTimeout(err) {
				t.Fatalf("expected tenant position lock, got %v", err)
			}
			foreign := tx.Begin()
			if foreign.Error != nil {
				return foreign.Error
			}
			defer foreign.Rollback()
			if err := insert(foreign, tenant+1, 3); err != nil {
				return err
			}
			var count int
			if err := foreign.Raw("SELECT COUNT(*) FROM meta.data_item_changes WHERE tenant_id=?", tenant).Row().Scan(&count); err != nil {
				return err
			}
			if count != 0 {
				t.Fatalf("uncommitted rows visible: %d", count)
			}
			return nil
		}))
		if commit {
			must(held.Commit().Error)
		} else {
			must(held.Rollback().Error)
		}
	}
	must(insert(db, tenant, 2))
	var positions []int64
	must(reader.Raw("SELECT feed_seq FROM meta.data_item_changes WHERE tenant_id=? ORDER BY item_id", tenant).Scan(&positions).Error)
	if len(positions) != 2 || positions[0] != 1 || positions[1] != 2 {
		t.Fatalf("after rollback and commit: %v", positions)
	}
}

// Two independent inventories share only the tenant revisions. Force a
// reverse-order row acquisition in the control case, never in the scanner.
func checkInventoryWriters(t *testing.T, first, second, observer *gorm.DB) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var tenant, engine uint
	// PG has already soft-deleted the scanned item to verify lineage. Its engine remains valid.
	must(first.Raw("SELECT tenant_id, engine_id FROM meta.meta_item ORDER BY id LIMIT 1").Row().Scan(&tenant, &engine))
	const size = 2*commonclient.ManagerContentBatchLimit + 1
	roots := [2]models.MetaNode{}
	prefix := uuid.NewString()
	for i := range roots {
		name := fmt.Sprintf("%s-%d", prefix, i)
		roots[i] = models.MetaNode{TenantID: tenant, EngineID: engine, NodeType: "bucket", Name: name, FullName: name}
		must(first.Create(&roots[i]).Error)
		// Re-read keys, independent of the platform's AUTO_INCREMENT stride.
		roots[i].ID = 0
		must(first.Where("tenant_id=? AND engine_id=? AND name=?", tenant, engine, name).Take(&roots[i]).Error)
		items := make([]models.MetaItem, size)
		for j := range items {
			k := fmt.Sprintf("%s-%04d", name, j)
			items[j] = models.MetaItem{TenantID: tenant, EngineID: engine, NodeID: roots[i].ID, ItemType: "object", Name: k, FullName: k, Fingerprint: k}
		}
		must(first.CreateInBatches(&items, commonclient.ManagerContentBatchLimit).Error)
	}
	var seq, rev int
	must(observer.Raw("SELECT p.last_seq,r.version FROM meta.catalog_feed_position p JOIN meta.authorization_basis_revisions r USING(tenant_id) WHERE p.tenant_id=?", tenant).Row().Scan(&seq, &rev))
	verify := func(done [2]bool) {
		t.Helper()
		total := 0
		for side, root := range roots {
			want := 0
			if done[side] {
				want = size
			}
			total += want
			var rows, deleted, staged, matched, changes, distinctItems int
			must(observer.Raw(`SELECT COUNT(*),COUNT(i.deleted_at),COUNT(d.operation_id),
 COUNT(CASE WHEN i.deleted_at IS NOT NULL AND NOT d.confirmed AND NOT d.restored AND i.index_delete_operation_id=d.operation_id THEN 1 END)
 FROM meta.meta_item i LEFT JOIN meta.object_index_deletions d ON d.fingerprint=i.fingerprint
 WHERE i.tenant_id=? AND i.node_id=?`, tenant, root.ID).Row().Scan(&rows, &deleted, &staged, &matched))
			must(observer.Raw(`SELECT COUNT(*),COUNT(DISTINCT c.item_id) FROM meta.data_item_changes c JOIN meta.meta_item i ON i.id=c.item_id AND i.fingerprint=c.source_identity
 WHERE c.tenant_id=? AND c.feed_seq>? AND c.operation='missing' AND i.node_id=?`, tenant, seq, root.ID).Row().Scan(&changes, &distinctItems))
			if rows != size || deleted != want || staged != want || matched != want || changes != want || distinctItems != want {
				t.Fatalf("scope %d want %d rows=%d deleted=%d staged=%d matched=%d changes=%d distinct=%d", side, want, rows, deleted, staged, matched, changes, distinctItems)
			}
		}
		var position, revision, events int
		must(observer.Raw(`SELECT p.last_seq,r.version,(SELECT COUNT(*) FROM meta.data_item_changes WHERE tenant_id=? AND feed_seq>? AND feed_seq<=p.last_seq)
 FROM meta.catalog_feed_position p JOIN meta.authorization_basis_revisions r USING(tenant_id) WHERE p.tenant_id=?`, tenant, seq, tenant).Row().Scan(&position, &revision, &events))
		if position != seq+total || revision != rev+total || events != total {
			t.Fatalf("expected %d increments, position=%d revision=%d events=%d", total, position-seq, revision-rev, events)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	scan := func(db *gorm.DB, side int) error {
		return repository.NewScanRepository(db).SoftDeleteMissingObjectItems(ctx, &roots[side], nil)
	}
	// Even after the first transaction has staged every batch, its effects
	// must be invisible. The other inventory must roll back on lock timeout.
	held := first.WithContext(ctx).Session(&gorm.Session{DisableNestedTransaction: true}).Begin()
	must(held.Error)
	defer held.Rollback()
	start := time.Now()
	must(scan(held, 0))
	t.Logf("staged %d items in %v", size, time.Since(start))
	must(second.WithContext(ctx).Connection(func(conn *gorm.DB) error {
		if err := databasetest.SetLockWait(conn, false); err != nil {
			return err
		}
		// Waiting on an unrelated row during discovery or staging must
		// not be mistaken for contention on the tenant trigger counters.
		const name = "test:inventory_update_wait"
		var updateErr error
		updates := conn.Callback().Update()
		if err := updates.After("gorm:update").Register(name, func(db *gorm.DB) {
			if _, ok := db.Statement.Model.(*models.MetaItem); ok {
				updateErr = db.Error
			}
		}); err != nil {
			return err
		}
		defer updates.Remove(name)
		start := time.Now()
		err := scan(conn.Session(&gorm.Session{NewDB: true}), 1)
		elapsed := time.Since(start)
		if !databasetest.LockTimeout(err) || !databasetest.LockTimeout(updateErr) || elapsed < 500*time.Millisecond {
			return fmt.Errorf("expected blocked item update, elapsed=%v: scan=%v update=%v", elapsed, err, updateErr)
		}
		t.Logf("same tenant item update wait=%v, rejected by lock timeout", elapsed)
		return nil
	}))
	verify([2]bool{})
	must(held.Rollback().Error)
	verify([2]bool{})

	// Let either node be the deadlock victim. Each side owns its item lock
	// before it requests the other resource, without sleeps or retries.
	type result struct {
		side          int
		cross, finish error
	}
	results := make(chan result, 2)
	ready := make(chan struct{}, 2)
	startCycle := make(chan struct{})
	lockOther := func(tx *gorm.DB) error {
		var id uint
		return tx.Raw("SELECT id FROM meta.meta_item WHERE fingerprint=? FOR UPDATE", roots[1].Name+"-0000").Row().Scan(&id)
	}
	for side, db := range []*gorm.DB{first, second} {
		go func() {
			var cross error
			finish := db.WithContext(ctx).Connection(func(conn *gorm.DB) error {
				if err := databasetest.SetLockWait(conn, true); err != nil {
					return err
				}
				return conn.Session(&gorm.Session{NewDB: true, DisableNestedTransaction: true}).Transaction(func(tx *gorm.DB) error {
					if side == 0 {
						if err := scan(tx, 0); err != nil {
							return err
						}
					} else if err := lockOther(tx); err != nil {
						return err
					}
					ready <- struct{}{}
					select {
					case <-startCycle:
					case <-ctx.Done():
						return ctx.Err()
					}
					if side == 0 {
						cross = lockOther(tx)
					} else {
						cross = scan(tx, 1)
					}
					return cross
				})
			})
			results <- result{side, cross, finish}
		}()
	}
	for range 2 {
		select {
		case <-ready:
		case r := <-results:
			cancel()
			<-results
			t.Fatalf("cycle setup: %v", r.finish)
		}
	}
	start = time.Now()
	close(startCycle)
	a, b := <-results, <-results
	if a.finish == nil {
		a, b = b, a
	}
	if !databasetest.Deadlock(a.cross) || !databasetest.Deadlock(a.finish) || b.cross != nil || b.finish != nil {
		t.Fatalf("expected one deadlock and one commit, side %d: %v / %v, side %d: %v / %v", a.side, a.cross, a.finish, b.side, b.cross, b.finish)
	}
	t.Logf("deadlock resolved in %v victim=%d", time.Since(start), a.side)
	var done [2]bool
	done[b.side] = true
	verify(done)
	// Normal competing scans retry the failed inventory together. Both
	// calls must succeed, with exactly one missing change per item.
	release := make(chan struct{})
	completed := make(chan error, 2)
	for _, db := range []*gorm.DB{first, second} {
		go func() {
			<-release
			completed <- scan(db, a.side)
		}()
	}
	start = time.Now()
	close(release)
	one, two := <-completed, <-completed
	must(one)
	must(two)
	t.Logf("two concurrent reconciliations of %d items completed in %v", size, time.Since(start))
	verify([2]bool{true, true})
	must(scan(second, b.side))
	verify([2]bool{true, true})
}
