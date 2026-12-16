package execution_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/models"
	"github.com/google/uuid"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestExecutionIDBackfill(t *testing.T) {
	// The attached SQLite store serializes writers on one connection. Only
	// the cluster gate below exercises overlapping transactions on three hosts.
	db := newLeaseTestDB(t)
	runIDBackfill(t, []*gorm.DB{db, db, db})
}

func TestOceanBaseExecutionIDBackfill(t *testing.T) {
	if os.Getenv("ADDP_TEST_OCEANBASE_COMMON") != "1" {
		t.Skip("requires disposable OceanBase Common installation")
	}
	hosts := strings.Split(os.Getenv("ADDP_TEST_OB_ID_HOSTS"), ",")
	if len(hosts) != 3 || os.Getenv("ADDP_INFRA_DATABASE_PROVIDER") != "oceanbase" || os.Getenv("ADDP_DATABASE_DEPLOY_USER") != "" || os.Getenv("ADDP_DATABASE_DEPLOY_PASSWORD") != "" {
		t.Fatal("expected three OBServers and only the Common runtime identity")
	}
	seen := map[netip.Addr]bool{}
	var nodes []*gorm.DB
	for _, host := range hosts {
		addr, err := netip.ParseAddr(host)
		if err != nil || seen[addr.Unmap()] {
			t.Fatal("expected distinct OBServer IPs")
		}
		seen[addr.Unmap()] = true
		t.Setenv("ADDP_MYSQL_HOST", host)
		db, err := bootstrap.OpenPlatformRuntime(database.Config{}, "common", &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Close() })
		if !database.IsOceanBase(db) {
			t.Fatal("expected OceanBase")
		}
		nodes = append(nodes, db)
	}
	runIDBackfill(t, nodes)
}

type idFamily struct {
	parent   execution.TaskExecution
	children []execution.TaskExecution
	events   []execution.Event
}

func newIDFamily() idFamily {
	f := idFamily{parent: execution.TaskExecution{
		ExecutionID: uuid.NewString(), TenantID: 7, Module: execution.ModuleOrchestrator,
		TaskType: execution.TaskTypeOrchestration, Source: execution.ModuleOrchestrator,
		TriggerType: execution.TriggerTypeManual, Status: execution.ExecutionStatusRunning, Attempt: 1,
	}}
	parentID := f.parent.ExecutionID
	for range 5 {
		id := uuid.NewString()
		f.children = append(f.children, execution.TaskExecution{
			ExecutionID: id, ParentExecutionID: &parentID, TenantID: 7, Module: execution.ModuleMeta,
			TaskType: execution.TaskTypeScan, Source: execution.ModuleOrchestrator,
			TriggerType: execution.TriggerTypeManual, Status: execution.ExecutionStatusRunning, Attempt: 1,
		})
		f.events = append(f.events, execution.Event{ExecutionID: id, TenantID: 7, Module: execution.ModuleMeta,
			TaskType: execution.TaskTypeScan, Attempt: 1, OccurredAt: time.Now().UTC(), Kind: "started", Counters: models.JSONMap{}})
	}
	return f
}

func (f *idFamily) write(tx *gorm.DB) error {
	if err := execution.NewTaskExecutionRepository(tx).Create(tx.Statement.Context, &f.parent); err != nil {
		return err
	}
	if err := tx.Create(&f.children).Error; err != nil {
		return err
	}
	return tx.CreateInBatches(&f.events, 2).Error
}

// Compare by immutable UUID, independently of row order, gaps or allocation stride.
func verifyBackfill(want map[string]int64, stored map[string]int64) error {
	if len(want) != len(stored) {
		return fmt.Errorf("expected %d identities, read %d", len(want), len(stored))
	}
	seen := map[int64]bool{}
	for key, id := range want {
		if id <= 0 || seen[id] || stored[key] != id {
			return fmt.Errorf("execution %s: returned ID %d, stored ID %d, duplicate=%t", key, id, stored[key], seen[id])
		}
		seen[id] = true
	}
	return nil
}

func runIDBackfill(t *testing.T, nodes []*gorm.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	families := []idFamily{newIDFamily(), newIDFamily(), newIDFamily()}
	aborted := newIDFamily()
	var keys []string
	for _, f := range append(families, aborted) {
		keys = append(keys, f.parent.ExecutionID)
		for _, child := range f.children {
			keys = append(keys, child.ExecutionID)
		}
	}
	t.Cleanup(func() {
		for _, table := range []any{&execution.Event{}, &execution.TaskExecution{}} {
			if err := nodes[0].Where("execution_id IN ?", keys).Delete(table).Error; err != nil {
				t.Error(err)
			}
			var remaining int64
			if err := nodes[0].Model(table).Where("execution_id IN ?", keys).Count(&remaining).Error; err != nil || remaining != 0 {
				t.Errorf("cleanup %T: remaining=%d err=%v", table, remaining, err)
			}
		}
	})
	// Keep all three real transactions open until every writer has finished
	// its inserts. The SQLite fixture has a single attached connection.
	var wg sync.WaitGroup
	written := make(chan struct{}, len(nodes))
	commit := make(chan struct{})
	errs := make(chan error, len(nodes))
	for i, db := range nodes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				if err := families[i].write(tx); err != nil {
					return err
				}
				written <- struct{}{}
				select {
				case <-commit:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
			if err != nil {
				cancel()
			}
			errs <- err
		}()
	}
	if database.IsOceanBase(nodes[0]) {
		for range nodes {
			select {
			case <-written:
			case <-ctx.Done():
			}
		}
	}
	close(commit)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
	if t.Failed() {
		return
	}
	// A populated struct alone does not prove that the transaction committed.
	stop := errors.New("abort after event batch")
	err := nodes[0].WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := aborted.write(tx); err != nil {
			return err
		}
		if aborted.parent.ID <= 0 || aborted.children[len(aborted.children)-1].ID <= 0 || aborted.events[len(aborted.events)-1].ID <= 0 {
			return errors.New("missing provisional IDs")
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("rollback: %v", err)
	}

	tasks, events := map[string]int64{}, map[string]int64{}
	parents := map[string]string{}
	for _, f := range families {
		tasks[f.parent.ExecutionID] = f.parent.ID
		for i, child := range f.children {
			tasks[child.ExecutionID] = child.ID
			parents[child.ExecutionID] = f.parent.ExecutionID
			events[child.ExecutionID] = f.events[i].ID
		}
	}
	for i, db := range nodes {
		var rows []execution.TaskExecution
		var logs []execution.Event
		if err := db.WithContext(ctx).Where("execution_id IN ?", keys).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.WithContext(ctx).Where("execution_id IN ?", keys).Find(&logs).Error; err != nil {
			t.Fatal(err)
		}
		if len(rows) != len(tasks) || len(logs) != len(events) {
			t.Fatalf("reader %d: unexpected counts after rollback: tasks=%d events=%d", i, len(rows), len(logs))
		}
		actualTasks, actualEvents := map[string]int64{}, map[string]int64{}
		for _, row := range rows {
			parent, isChild := parents[row.ExecutionID]
			if row.TenantID != 7 || isChild != (row.ParentExecutionID != nil) || (isChild && *row.ParentExecutionID != parent) {
				t.Fatalf("wrong parent or tenant for %s", row.ExecutionID)
			}
			actualTasks[row.ExecutionID] = row.ID
		}
		for _, event := range logs {
			if event.TenantID != 7 || event.Attempt != 1 || event.Kind != "started" {
				t.Fatalf("wrong event for %s", event.ExecutionID)
			}
			actualEvents[event.ExecutionID] = event.ID
		}
		if err := verifyBackfill(tasks, actualTasks); err != nil {
			t.Fatalf("reader %d tasks: %v", i, err)
		}
		if err := verifyBackfill(events, actualEvents); err != nil {
			t.Fatalf("reader %d events: %v", i, err)
		}
		t.Logf("reader %d verified %d task IDs, %d event IDs and all UUID links; rolled-back family absent", i, len(rows), len(logs))
	}
}

// Use GORM's real MySQL callback with a synthetic driver result. A first
// insert ID alone cannot establish the rest of a sparse batch.
type batchResult struct{ gorm.ConnPool }

func (batchResult) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return firstID(101), nil
}

type firstID int64

func (id firstID) LastInsertId() (int64, error) { return int64(id), nil }
func (firstID) RowsAffected() (int64, error)    { return 2, nil }

func TestMySQLBatchBackfillDetectsSparseIDs(t *testing.T) {
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: batchResult{}, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	rows := newIDFamily().children[:2]
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	a, b := rows[0].ExecutionID, rows[1].ExecutionID
	reported := map[string]int64{a: rows[0].ID, b: rows[1].ID}
	if err := verifyBackfill(reported, map[string]int64{a: 101, b: 102}); err != nil {
		t.Fatal(err)
	}
	sparse := map[string]int64{a: 101, b: 807}
	if verifyBackfill(reported, sparse) == nil {
		t.Fatal("accepted misassigned batch ID")
	}
	if err := verifyBackfill(sparse, map[string]int64{b: 807, a: 101}); err != nil {
		t.Fatal(err)
	}
}

func TestEventCursorUsesStoredSparseIDs(t *testing.T) {
	db := newLeaseTestDB(t)
	f := newIDFamily()
	if err := db.Create(&f.parent).Error; err != nil {
		t.Fatal(err)
	}
	event := f.events[0]
	event.ExecutionID = f.parent.ExecutionID
	event.Module, event.TaskType = f.parent.Module, f.parent.TaskType
	repo := execution.NewTaskExecutionRepository(db)
	var cursor int64
	ids := []int64{9, 1<<53 + 1, 1<<53 + 9}
	for _, id := range ids {
		event.ID = id
		if err := db.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, id := range ids {
		page, err := repo.ListEvents(t.Context(), event.ExecutionID, 7, cursor, 1)
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != id || page.NextCursor != id || page.HasMore != (i < len(ids)-1) {
			t.Fatalf("page %d: %+v err=%v", i, page, err)
		}
		cursor = page.NextCursor
	}
}
