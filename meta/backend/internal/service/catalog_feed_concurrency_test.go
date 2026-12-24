package service

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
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
	// Never lend a probe's SET SESSION settings to an ordinary writer.
	// Both pools are private to this integration test.
	for _, writer := range []*gorm.DB{db, peer} {
		pool, err := writer.DB()
		if err != nil {
			t.Fatal(err)
		}
		pool.SetMaxIdleConns(0)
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
	size := catalogFeedSize(t)
	const inventoryScanBatchSize = 800
	wantBatches := (size + inventoryScanBatchSize - 1) / inventoryScanBatchSize
	roots := [2]models.MetaNode{}
	var seq, rev int
	seed := func() {
		t.Helper()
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

		must(observer.Raw("SELECT p.last_seq,r.version FROM meta.catalog_feed_position p JOIN meta.authorization_basis_revisions r USING(tenant_id) WHERE p.tenant_id=?", tenant).Row().Scan(&seq, &rev))
	}
	seed()
	verify := func(done [2]bool) {
		t.Helper()
		total := 0
		for side, root := range roots {
			want := 0
			if done[side] {
				want = size
			}
			total += want
			var rows, deleted, staged, matched, changes, distinctItems, distinctSeq, span int
			must(observer.Raw(`SELECT COUNT(*),COUNT(i.deleted_at),COUNT(d.operation_id),
 COUNT(CASE WHEN i.deleted_at IS NOT NULL AND NOT d.confirmed AND NOT d.restored AND i.index_delete_operation_id=d.operation_id THEN 1 END)
 FROM meta.meta_item i LEFT JOIN meta.object_index_deletions d ON d.fingerprint=i.fingerprint
 WHERE i.tenant_id=? AND i.node_id=?`, tenant, root.ID).Row().Scan(&rows, &deleted, &staged, &matched))
			must(observer.Raw(`SELECT COUNT(*),COUNT(DISTINCT c.item_id),COUNT(DISTINCT c.feed_seq),
 COALESCE(MAX(c.feed_seq)-MIN(c.feed_seq)+1,0) FROM meta.data_item_changes c JOIN meta.meta_item i ON i.id=c.item_id AND i.fingerprint=c.source_identity
 WHERE c.tenant_id=? AND c.feed_seq>? AND c.operation='missing' AND i.node_id=?`, tenant, seq, root.ID).Row().Scan(&changes, &distinctItems, &distinctSeq, &span))
			if distinctSeq != want || span != want {
				t.Fatalf("scope %d expected %d consecutive positions, distinct=%d span=%d", side, want, distinctSeq, span)
			}
			if rows != size || deleted != want || staged != want || matched != want || changes != want || distinctItems != want {
				t.Fatalf("scope %d want %d rows=%d deleted=%d staged=%d matched=%d changes=%d distinct=%d", side, want, rows, deleted, staged, matched, changes, distinctItems)
			}
		}
		var position, revision, events, distinctPositions int
		must(observer.Raw(`SELECT p.last_seq,r.version,COUNT(c.feed_seq),COUNT(DISTINCT c.feed_seq)
 FROM meta.catalog_feed_position p JOIN meta.authorization_basis_revisions r USING(tenant_id)
 LEFT JOIN meta.data_item_changes c ON c.tenant_id=p.tenant_id AND c.feed_seq>? AND c.feed_seq<=p.last_seq
 WHERE p.tenant_id=? GROUP BY p.last_seq,r.version`, seq, tenant).Row().Scan(&position, &revision, &events, &distinctPositions))
		if position != seq+total || revision != rev+total || events != total || distinctPositions != total {
			t.Fatalf("expected %d increments, position=%d revision=%d events=%d distinct=%d", total, position-seq, revision-rev, events, distinctPositions)
		}
	}
	scan := func(ctx context.Context, db *gorm.DB, side int) error {
		return repository.NewScanRepository(db).SoftDeleteMissingObjectItems(ctx, &roots[side], nil)
	}
	// Synchronize before the first tenant lock. OceanBase waits explicitly,
	// other engines enter the same critical section through the update.
	// These are client timings, not internal lock durations.
	explicit := database.IsOceanBase(first)
	type traceKey struct{}
	type trace struct {
		synchronize            func()
		wait, first, returned  time.Time
		locks                  []string
		batches                int
		itemStart, updateStart time.Time
		locking                time.Duration
		updateTimes            []time.Duration
		err                    error
	}
	for _, pool := range []*gorm.DB{first, second} {
		if explicit {
			queries := pool.Callback().Query()
			const begin, end = "test:counter_begin", "test:counter_end"
			counter := func(tx *gorm.DB) *trace {
				if tx.Statement.Table != "authorization_basis_revisions" && tx.Statement.Table != "catalog_feed_position" {
					return nil
				}
				tr, _ := tx.Statement.Context.Value(traceKey{}).(*trace)
				return tr
			}
			must(queries.Before("gorm:query").Register(begin, func(tx *gorm.DB) {
				_, item := tx.Statement.Model.(*models.MetaItem)
				_, locked := tx.Statement.Clauses["FOR"]
				if tr, ok := tx.Statement.Context.Value(traceKey{}).(*trace); ok && item && locked {
					tr.itemStart = time.Now()
				}
				if tr := counter(tx); tr != nil {
					if len(tr.locks) == 0 {
						if tr.synchronize != nil {
							tr.synchronize()
						}
						tr.wait = time.Now()
					}
					tr.locks = append(tr.locks, tx.Statement.Table)
				}
			}))
			defer queries.Remove(begin)
			must(queries.After("gorm:query").Register(end, func(tx *gorm.DB) {
				if tr, ok := tx.Statement.Context.Value(traceKey{}).(*trace); ok && !tr.itemStart.IsZero() {
					tr.locking += time.Since(tr.itemStart)
					tr.itemStart = time.Time{}
				}
				if tr := counter(tx); tr != nil && tx.Error != nil {
					tr.err = tx.Error
					tr.returned = time.Now()
				}
			}))
			defer queries.Remove(end)
		}
		updates := pool.Callback().Update()
		const before, after = "test:inventory_begin", "test:inventory_end"
		must(updates.Before("gorm:update").Register(before, func(tx *gorm.DB) {
			if _, ok := tx.Statement.Model.(*models.MetaItem); !ok {
				return
			}
			if tr, ok := tx.Statement.Context.Value(traceKey{}).(*trace); ok {
				if tr.batches == 0 {
					if !explicit && tr.synchronize != nil {
						tr.synchronize()
					}
					tr.first = time.Now()
					if !explicit {
						tr.wait = tr.first
					}
				}
				tr.updateStart = time.Now()
				tr.batches++
			}
		}))
		defer updates.Remove(before)
		must(updates.After("gorm:update").Register(after, func(tx *gorm.DB) {
			if _, ok := tx.Statement.Model.(*models.MetaItem); !ok {
				return
			}
			if tr, ok := tx.Statement.Context.Value(traceKey{}).(*trace); ok {
				tr.updateTimes = append(tr.updateTimes, time.Since(tr.updateStart))
				if tr.batches == 1 {
					tr.returned = time.Now()
					tr.err = tx.Error
				}
			}
		}))
		defer updates.Remove(after)
		if first == second {
			break
		}
	}
	measured := func(ctx context.Context, db *gorm.DB, side int, tr *trace) error {
		return scan(context.WithValue(ctx, traceKey{}, tr), db, side)
	}
	// Hold just one counter, then both via a fully staged inventory. The
	// competing scope must get past all item and deletion locks each time.
	for _, tc := range []struct{ name, lock string }{
		{"authorization", "SELECT version FROM meta.authorization_basis_revisions WHERE tenant_id=? FOR UPDATE"},
		{"catalog", "SELECT last_seq FROM meta.catalog_feed_position WHERE tenant_id=? FOR UPDATE"},
		{"inventory", ""},
	} {
		// A single contended trigger can consume a full statement timeout.
		// Do not charge that time against the next independent transaction.
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
		defer cancel()
		held := first.WithContext(ctx).Session(&gorm.Session{DisableNestedTransaction: true}).Begin()
		must(held.Error)
		defer held.Rollback()
		if tc.lock != "" {
			var value int
			must(held.Raw(tc.lock, tenant).Row().Scan(&value))
		} else {
			must(scan(ctx, held, 0))
		}
		must(second.WithContext(ctx).Connection(func(conn *gorm.DB) error {
			if err := databasetest.SetLockWait(conn, false); err != nil {
				return err
			}
			var tr trace
			err := measured(ctx, conn.Session(&gorm.Session{NewDB: true}), 1, &tr)
			elapsed := tr.returned.Sub(tr.wait)
			wantBatches, wantLocks := 1, ""
			if explicit {
				wantBatches, wantLocks = 0, "authorization_basis_revisions"
				if tc.name == "catalog" {
					wantLocks += ",catalog_feed_position"
				}
			}
			if tr.batches != wantBatches || strings.Join(tr.locks, ",") != wantLocks ||
				!databasetest.LockTimeout(err) || !databasetest.LockTimeout(tr.err) || elapsed < 500*time.Millisecond {
				return fmt.Errorf("%s expected tenant contention, locks=%v batches=%d elapsed=%v: scan=%v statement=%v", tc.name, tr.locks, tr.batches, elapsed, err, tr.err)
			}
			t.Logf("%s locks=%v updates=%d timed out after %v: %v", tc.name, tr.locks, tr.batches, elapsed, tr.err)
			return nil
		}))
		verify([2]bool{})
		must(held.Rollback().Error)
		cancel()
		verify([2]bool{})
	}

	// Let either node be the deadlock victim. Each side owns its item lock
	// before it requests the other resource, without sleeps or retries.
	// Include both writers' multi-batch work and deadlock detection.
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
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
						if err := scan(ctx, tx, 0); err != nil {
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
						cross = scan(ctx, tx, 1)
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
	start := time.Now()
	close(startCycle)
	a, b := <-results, <-results
	if a.finish == nil {
		a, b = b, a
	}
	deadlockVictim := databasetest.Deadlock(a.cross) || databasetest.Deadlock(a.finish)
	lockWaitVictim := databasetest.LockTimeout(a.cross) || databasetest.LockTimeout(a.finish)
	if !deadlockVictim || (!lockWaitVictim && (b.cross != nil || b.finish != nil)) {
		t.Fatalf("expected the reverse-order control to abort at least one transaction, side %d: %v / %v, side %d: %v / %v", a.side, a.cross, a.finish, b.side, b.cross, b.finish)
	}
	cancel()
	var done [2]bool
	if b.cross == nil && b.finish == nil {
		done[b.side] = true
		t.Logf("deadlock victim rolled back and surviving commit completed in %v victim=%d", time.Since(start), a.side)
	} else {
		t.Logf("reverse-order control aborted both transactions without partial writes in %v", time.Since(start))
	}
	verify(done)
	// Normal competing scans retry the failed inventory together. Both
	// calls must succeed, with exactly one missing change per item.
	retryCtx, finishRetry := context.WithTimeout(t.Context(), 40*time.Second)
	defer finishRetry()
	release := make(chan struct{})
	type sample struct {
		trace
		side          int
		start, finish time.Time
		result        error
	}
	samples := make(chan sample, 2)
	run := func(ctx context.Context, db *gorm.DB, writer, scope int, sync func()) {
		r := sample{side: writer}
		r.synchronize = sync
		r.result = db.WithContext(ctx).Connection(func(conn *gorm.DB) error {
			if err := databasetest.LogLockWait(t, conn); err != nil {
				return err
			}
			r.start = time.Now()
			err := measured(ctx, conn.Session(&gorm.Session{NewDB: true}), scope, &r.trace)
			r.finish = time.Now()
			return err
		})
		samples <- r
	}
	for writer, db := range []*gorm.DB{first, second} {
		go func() {
			<-release
			run(retryCtx, db, writer, a.side, nil)
		}()
	}
	start = time.Now()
	close(release)
	one, two := <-samples, <-samples
	if explicit {
		for _, r := range []sample{one, two} {
			t.Logf("same scope=%d writer=%d item_lock_sql=%v updates=%v total=%v result=%v", a.side, r.side, r.locking, r.updateTimes, r.finish.Sub(r.start), r.result)
		}
	}
	if one.result != nil || two.result != nil {
		// Never infer a rollback from a client timeout. Check the visible
		// inventory and both counters on the observer after both calls return.
		var deleted int
		must(observer.Raw("SELECT COUNT(*) FROM meta.meta_item WHERE tenant_id=? AND node_id=? AND deleted_at IS NOT NULL", tenant, roots[a.side].ID).Row().Scan(&deleted))
		done[a.side] = deleted == size
		t.Logf("same scope=%d deleted=%d after both calls", a.side, deleted)
		verify(done)
		t.Fatalf("concurrent reconciliation failed: %v / %v", one.result, two.result)
	}
	t.Logf("two concurrent reconciliations of %d items completed in %v", size, time.Since(start))
	verify([2]bool{true, true})
	must(scan(retryCtx, second, b.side))
	verify([2]bool{true, true})

	// Race two disjoint inventories without a manufactured lock cycle. The
	// initial positions are fixed before either writer starts. Observe both
	// commits only after both connections have returned.
	finishRetry()
	seed()
	batchCtx, stop := context.WithTimeout(t.Context(), 70*time.Second)
	defer stop()
	atUpdate := make(chan struct{}, 2)
	gate := make(chan struct{})
	for side, db := range []*gorm.DB{first, second} {
		go run(batchCtx, db, side, side, func() { atUpdate <- struct{}{}; <-gate })
	}
	for range 2 {
		select {
		case <-atUpdate:
		case failed := <-samples:
			close(gate)
			<-samples
			t.Fatalf("scope %d did not reach tenant lock: %v", failed.side, failed.result)
		case <-batchCtx.Done():
			close(gate)
			<-samples
			<-samples
			t.Fatal(batchCtx.Err())
		}
	}
	close(gate)
	for _, r := range []sample{<-samples, <-samples} {
		if explicit {
			t.Logf("disjoint scope=%d item_lock_sql=%v updates=%v result=%v", r.side, r.locking, r.updateTimes, r.result)
		}
		must(r.result)
		if explicit && strings.Join(r.locks, ",") != "authorization_basis_revisions,catalog_feed_position" {
			t.Fatalf("unexpected lock order: %v", r.locks)
		}
		if r.batches != wantBatches || r.returned.IsZero() {
			t.Fatalf("scope %d: missing batch timings (%d updates, want %d)", r.side, r.batches, wantBatches)
		}
		t.Logf("scope=%d rows=%d batches=%d barrier_included_before_wait=%v tenant_wait=%v first_update=%v first_return_to_commit_response=%v total=%v", r.side, size, r.batches, r.wait.Sub(r.start), r.first.Sub(r.wait), r.returned.Sub(r.first), r.finish.Sub(r.returned), r.finish.Sub(r.start))
	}
	verify([2]bool{true, true})
}

func catalogFeedSize(t *testing.T) int {
	t.Helper()
	value := os.Getenv("ADDP_TEST_CATALOG_FEED_SIZE")
	if value == "" {
		return 1601
	}
	size, err := strconv.Atoi(value)
	if err != nil {
		t.Fatalf("invalid ADDP_TEST_CATALOG_FEED_SIZE %q: %v", value, err)
	}
	switch size {
	case 401, 1601, 3201:
		return size
	default:
		t.Fatalf("unsupported ADDP_TEST_CATALOG_FEED_SIZE %d, expected 401, 1601, or 3201", size)
		return 0
	}
}
