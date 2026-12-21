package execution

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/infra/database/databasetest"
	platformmysql "github.com/addp/common/infra/database/mysql"
)

func OpenOceanBaseTestPair(t *testing.T) (*gorm.DB, *gorm.DB) {
	t.Helper()
	open := func(host string) *gorm.DB {
		t.Helper()
		db, err := platformmysql.Open("oceanbase", database.Config{
			Host: host, Port: "2881", DBName: "common",
			User: os.Getenv("ADDP_DATABASE_RUNTIME_USER"), Password: os.Getenv("ADDP_DATABASE_RUNTIME_PASSWORD"),
		}, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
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
	firstHost, secondHost := os.Getenv("ADDP_TEST_OB_FIRST"), os.Getenv("ADDP_TEST_OB_SECOND")
	if firstHost == "" || secondHost == "" || firstHost == secondHost {
		t.Fatal("two different OBServer addresses are required")
	}
	return open(firstHost), open(secondHost)
}

func TestOceanBaseClaimSkipsLockedHead(t *testing.T) {
	if os.Getenv("ADDP_TEST_OCEANBASE_CLAIM") != "1" {
		t.Skip("requires disposable OceanBase cluster")
	}
	first, second := OpenOceanBaseTestPair(t)
	t.Run("query_results", func(t *testing.T) { checkQueryResults(t, first, second) })
	kind := uuid.NewString()
	options := ClaimOptions{Module: "quality", TaskType: kind, WorkerID: "second", LeaseDuration: time.Minute}
	databasetest.RequireIndex(t, second, "task_executions", "idx_task_executions_pending", "module,execution_boundary,status,created_at,id")
	databasetest.RequireIndex(t, second, "task_executions", "idx_task_executions_running_lease", "module,execution_boundary,status,lease_expires_at,id")
	var pending, continuation, expired databasetest.Select
	if err := second.Callback().Query().After("gorm:query").Register("test:queue_plans", func(tx *gorm.DB) {
		pending.Capture(tx, "created_at AS ")
		continuation.Capture(tx, "(created_at, id) >")
		expired.Capture(tx, "lease_expires_at AS ")
	}); err != nil {
		t.Fatal(err)
	}
	// A full page of locked rows must not hide a later pending execution.
	rows := make([]TaskExecution, 35)
	created := time.Now().UTC().Truncate(time.Microsecond)
	for i := range rows {
		rows[i] = TaskExecution{
			TenantID: 1, ExecutionID: uuid.NewString(), Module: options.Module, TaskType: kind,
			Status: ExecutionStatusPending, TriggerType: TriggerTypeManual, Source: "manual",
			CreatedAt: created, // The cursor must cross a full locked page of timestamp ties.
		}
	}
	if err := first.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := first.Where("task_type=?", kind).Delete(&TaskExecution{}).Error; err != nil {
			t.Error(err)
		}
	})
	hold := first.Begin()
	if hold.Error != nil {
		t.Fatal(hold.Error)
	}
	defer hold.Rollback()
	var locked []TaskExecution
	if err := hold.Where("task_type=?", kind).Order("created_at,id").Limit(32).Clauses(clause.Locking{Strength: "UPDATE"}).Find(&locked).Error; err != nil || len(locked) != 32 {
		t.Fatalf("locked %d: %v", len(locked), err)
	}
	if err := second.Transaction(func(tx *gorm.DB) error {
		next, err := LockNextPending(t.Context(), tx.Where("source = ?", "manual"), options.Module, kind)
		if err != nil {
			return err
		}
		if next == nil || next.ExecutionID != rows[32].ExecutionID {
			return errors.New("pending identity scan missed the execution behind the locked page")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// While node two holds its batch, node one must see only the spare row
	// unlocked among the three candidates following the busy first page.
	if err := second.Transaction(func(tx *gorm.DB) error {
		batch, err := FindUnstartedForUpdate(tx.Where("source = ?", "manual"), options.Module, kind, created.Add(time.Second), 2)
		if err != nil {
			return err
		}
		if len(batch) != 2 || batch[0].ExecutionID != rows[32].ExecutionID || batch[1].ExecutionID != rows[33].ExecutionID {
			return errors.New("recovery did not fill the batch in order")
		}
		var available []TaskExecution
		tail := []string{rows[32].ExecutionID, rows[33].ExecutionID, rows[34].ExecutionID}
		if err := hold.Where("execution_id IN ?", tail).Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).Find(&available).Error; err != nil {
			return err
		}
		if len(available) != 1 || available[0].ExecutionID != rows[34].ExecutionID {
			return errors.New("recovery did not lock exactly the selected rows")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	item, lease, err := ClaimNext(t.Context(), second, options)
	if err != nil || item == nil || lease == nil || item.ExecutionID != rows[32].ExecutionID || lease.Attempt != 1 {
		t.Fatalf("expected first available execution on attempt 1 after locked page, error=%v", err)
	}
	stale := *lease
	stale.Token = uuid.NewString()
	if err := RenewLease(t.Context(), second, stale, time.Minute); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("wrong token: expected conflict, got %v", err)
	}
	if err := RenewLease(t.Context(), second, *lease, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := hold.Rollback().Error; err != nil {
		t.Fatal(err)
	}
	options.WorkerID = "first"
	item, _, err = ClaimNext(t.Context(), first, options)
	if err != nil || item == nil || item.ExecutionID != rows[0].ExecutionID {
		t.Fatalf("expected oldest execution after releasing locks, error=%v", err)
	}

	// Give both actual attempts the same expired database deadline. The oldest
	// execution stays locked while the recovery worker scans through node two.
	if err := first.Model(&TaskExecution{}).Where("task_type=? AND status=?", kind, ExecutionStatusRunning).
		Update("lease_expires_at", gorm.Expr("CURRENT_TIMESTAMP(6) - INTERVAL 1 SECOND")).Error; err != nil {
		t.Fatal(err)
	}
	hold = first.Begin()
	if hold.Error != nil {
		t.Fatal(hold.Error)
	}
	defer hold.Rollback()
	if err := hold.Where("execution_id = ?", rows[0].ExecutionID).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&TaskExecution{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := second.Transaction(func(tx *gorm.DB) error {
		expired, err := FindExpiredForUpdate(t.Context(), tx, ExpiredOptions{Module: options.Module, TaskType: kind, Limit: 1})
		if err != nil {
			return err
		}
		if len(expired) != 1 || expired[0].ExecutionID != lease.ExecutionID {
			return errors.New("recovery scan missed expired attempt behind locked head")
		}
		return RetryExpired(t.Context(), tx, *lease, "retry")
	}); err != nil {
		t.Fatal(err)
	}
	identity := PendingIdentity{ExecutionID: lease.ExecutionID, TenantID: lease.TenantID, Module: options.Module, TaskType: kind, Source: "manual"}
	_, next, err := ClaimPending(t.Context(), second, identity, options, nil)
	if err != nil || next == nil || next.Attempt != 2 || next.Token == lease.Token {
		t.Fatalf("expected a new attempt and lease on the recovered execution, error=%v", err)
	}
	if err := RenewLease(t.Context(), second, *lease, time.Minute); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("previous attempt renewed after takeover: %v", err)
	}
	pending.Explain(t, second, "claim")
	continuation.Explain(t, second, "claim-next")
	expired.Explain(t, second, "recovery")
	CheckExecutionPages(t, first, second)
}

// CheckExecutionPages runs the same owner decisions on SQLite and across two
// OBServers. The page key is the physical ID, never the random execution UUID.
func CheckExecutionPages(t *testing.T, writer, reader *gorm.DB) {
	t.Helper()
	kind := uuid.NewString()
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	actor, other, task := 7, 8, "definition"
	rows := make([]TaskExecution, 256)
	var visible []string
	for i := range rows {
		row := TaskExecution{TenantID: 7, ExecutionID: uuid.NewString(), Module: "quality", TaskType: kind, Source: "manual", TriggerType: TriggerTypeManual, ExecutionBoundary: ExecutionBoundaryBounded, Status: ExecutionStatusPending, CreatedAt: created, SourceTaskID: &task}
		switch i % 5 {
		case 0:
			visible = append(visible, row.ExecutionID)
		case 1:
			row.SourceTaskID = nil
			row.TriggeredBy = &actor
			visible = append(visible, row.ExecutionID)
		case 2:
			row.TenantID = 8
		case 3:
			row.SourceTaskID = nil
			row.TriggeredBy = &other
		case 4:
			row.Module = "transfer"
		}
		rows[i] = row
	}
	if err := writer.CreateInBatches(rows, 64).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := writer.Where("task_type=?", kind).Delete(&TaskExecution{}).Error; err != nil {
			t.Error(err)
		}
	})
	repo := NewTaskExecutionRepository(reader)
	scope := ReadScope{TenantID: 7, PrincipalID: 7, Module: "quality", Grants: []ReadGrant{{TaskType: kind, TaskHistory: true, OwnAdHoc: true}}}
	ctx := WithReadScopes(t.Context(), []ReadScope{scope})
	var count, page databasetest.Select
	if err := reader.Callback().Query().After("gorm:query").Register("test:execution_pages", func(tx *gorm.DB) {
		count.Capture(tx, "count(*)")
		page.Capture(tx, " OFFSET ")
	}); err != nil {
		t.Fatal(err)
	}
	filter := TaskExecutionFilter{TenantID: 7, TaskTypes: []string{kind, "not-granted"}, Status: ExecutionStatusPending, PageSize: 17, StartDate: &created, EndDate: &created}
	for offset := 0; ; offset += filter.PageSize {
		filter.Page = 1 + offset/filter.PageSize
		got, total, err := repo.List(ctx, filter)
		if err != nil || int(total) != len(visible) || len(got) != max(0, min(filter.PageSize, len(visible)-offset)) {
			t.Fatalf("page %d count=%d total=%d error=%v", filter.Page, len(got), total, err)
		}
		if len(got) == 0 {
			break
		}
		for i, item := range got {
			if item.ExecutionID != visible[len(visible)-1-offset-i] || item.TenantID != 7 {
				t.Fatalf("inconsistent scope or page order: page %d item %d", filter.Page, i)
			}
		}
	}
	if count.SQL == "" || !strings.Contains(page.SQL, "created_at DESC, id DESC") || !strings.Contains(page.SQL, "triggered_by") || !strings.Contains(page.SQL, " IN ") || len(page.Args) == 0 {
		t.Fatalf("missing scoped statement: %s / %s", count.SQL, page.SQL)
	}
	if database.IsOceanBase(reader) {
		databasetest.RequireIndex(t, reader, "task_executions", "idx_task_executions_tenant_status", "tenant_id,status")
		count.Explain(t, reader, "authorized-count")
		page.Explain(t, reader, "authorized-page")
	}
	filter.Page = 1
	got, total, err := repo.List(WithReadScopes(t.Context(), nil), filter)
	if err != nil || total != 0 || len(got) != 0 {
		t.Fatalf("empty scope returned %d/%d: %v", len(got), total, err)
	}
	t.Logf("scoped-pages rows=%d visible=%d empty-scope=0", len(rows), len(visible))
}
