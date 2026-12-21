package schema

import (
	"context"
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/common/infra/database/databasetest"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// GORM traces a completed read synchronously. Commit on the other connection
// at that boundary, without making the test depend on sleeps or SQL spelling.
type afterRead struct {
	logger.Interface
	commit func()
}

func (l *afterRead) Trace(_ context.Context, _ time.Time, _ func() (string, int64), err error) {
	if err == nil && l.commit != nil {
		commit := l.commit
		l.commit = nil
		commit()
	}
}

func openExecutionReaders(t *testing.T) (*gorm.DB, *gorm.DB) {
	t.Helper()
	reader, writer := databasetest.SQLiteSnapshotPair(t, "common")
	if err := executiontest.EnsureSQLiteStore(writer); err != nil {
		t.Fatal(err)
	}
	return reader, writer
}

func TestStatisticsDuringCompletion(t *testing.T) {
	reader, writer := openExecutionReaders(t)
	ctx := t.Context()
	row := execution.TaskExecution{
		ExecutionID: "observed", TenantID: 7, Module: execution.ModuleMeta, TaskType: execution.TaskTypeScan,
		Source: execution.ModuleMeta, TriggerType: execution.TriggerTypeManual, Status: execution.ExecutionStatusRunning,
	}
	if err := writer.WithContext(ctx).Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	hook := &afterRead{Interface: logger.Discard, commit: func() {
		if err := execution.NewTaskExecutionRepository(writer).UpdateFields(ctx, row.ExecutionID, 7, map[string]any{"status": execution.ExecutionStatusSuccess, "execution_time_ms": 250}); err != nil {
			t.Fatal(err)
		}
	}}
	repo := execution.NewTaskExecutionRepository(reader.Session(&gorm.Session{Logger: hook}))
	filter := execution.TaskExecutionFilter{TenantID: 7}
	before, err := repo.GetStatistics(ctx, filter)
	if err != nil || hook.commit != nil || *before != (execution.ExecutionStatistics{Total: 1, RunningCount: 1}) {
		t.Fatalf("mixed pre/post completion statistics: %+v, %v", before, err)
	}
	after, err := repo.GetStatistics(ctx, filter)
	if err != nil || *after != (execution.ExecutionStatistics{Total: 1, SuccessCount: 1, SuccessRate: 100, AvgExecutionTimeMs: 250}) {
		t.Fatalf("next read did not observe completion: %+v, %v", after, err)
	}
}

func checkExecutionPageDuringInsert(t *testing.T, ctx context.Context, reader, writer *gorm.DB) {
	t.Helper()
	row := execution.TaskExecution{
		ExecutionID: uuid.NewString(), TenantID: 7, Module: execution.ModuleMeta, TaskType: uuid.NewString(),
		Source: execution.ModuleMeta, TriggerType: execution.TriggerTypeManual, Status: execution.ExecutionStatusSuccess,
	}
	hook := &afterRead{Interface: logger.Discard, commit: func() {
		if err := writer.WithContext(ctx).Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}}
	repo := execution.NewTaskExecutionRepository(reader.Session(&gorm.Session{Logger: hook}))
	filter := execution.TaskExecutionFilter{TenantID: 7, TaskType: row.TaskType, Page: 1, PageSize: 10}
	for want := 0; want <= 1; want++ {
		rows, total, err := repo.List(ctx, filter)
		if err != nil || hook.commit != nil || total != int64(want) || len(rows) != want || want == 1 && rows[0].ExecutionID != row.ExecutionID {
			t.Fatalf("observation %d got total=%d rows=%d error=%v", want, total, len(rows), err)
		}
	}
}

func TestExecutionReadConsistency(t *testing.T) {
	reader, writer := openExecutionReaders(t)
	CheckExecutionReadConsistency(t, reader, writer)
}

// The reader holds a short observation snapshot while the writer commits.
// SQLite exercises GORM propagation and WAL snapshot semantics. Only the
// platform fixtures exercise READ COMMITTED inside a continuing transaction.
func CheckExecutionReadConsistency(t *testing.T, reader, writer *gorm.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	checkExecutionPageDuringInsert(t, ctx, reader, writer)
	task := uuid.NewString()
	actor, member, version := int64(31), int64(6), int64(1)
	scope := execution.ReadScope{TenantID: 7, Module: execution.ModuleDevelop, PrincipalID: actor,
		Grants: []execution.ReadGrant{{TaskType: task, OwnAdHoc: true}}}
	allowed := execution.WithReadScopes(ctx, []execution.ReadScope{scope})
	denied := execution.WithReadScopes(ctx, []execution.ReadScope{})
	filter := execution.TaskExecutionFilter{TenantID: 7, Module: scope.Module, TaskType: task, PageSize: 1}
	now := time.Now().UTC().Truncate(time.Second)
	makeRow := func(principal int64, tenant int, status string, ms *int64) execution.TaskExecution {
		by := int(principal)
		return execution.TaskExecution{ExecutionID: uuid.NewString(), TenantID: tenant, Module: scope.Module, Source: scope.Module, TaskType: task,
			TriggerType: execution.TriggerTypeManual, TriggeredBy: &by, ActorPrincipalID: &principal, ActorTenantMembershipID: &member, IssuedAuthorizationVersion: &version,
			Status: status, ExecutionTimeMs: ms, ExecutionBoundary: execution.ExecutionBoundaryBounded, CreatedAt: now, UpdatedAt: now}
	}
	ms, hidden := int64(100), int64(900)
	old := makeRow(actor, 7, execution.ExecutionStatusSuccess, &ms)
	current := makeRow(actor, 7, execution.ExecutionStatusPending, nil)
	for _, row := range []execution.TaskExecution{old, current, makeRow(32, 7, execution.ExecutionStatusFailed, &hidden), makeRow(actor, 8, execution.ExecutionStatusFailed, &hidden)} {
		if err := writer.WithContext(ctx).Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := execution.NewTaskExecutionRepository(reader)
	check := func(r *execution.TaskExecutionRepository, status string, ids ...string) {
		t.Helper()
		for i := 0; i <= len(ids); i++ {
			page := filter
			page.Page = i + 1
			rows, total, err := r.List(allowed, page)
			if err != nil || total != int64(len(ids)) ||
				i < len(ids) && (len(rows) != 1 || rows[0].ExecutionID != ids[i]) ||
				i == len(ids) && len(rows) != 0 {
				t.Fatalf("%s page %d: total=%d rows=%d err=%v", status, page.Page, total, len(rows), err)
			}
		}
		row, err := r.GetByExecutionID(allowed, current.ExecutionID, 7)
		if err != nil || row.Status != status {
			t.Fatalf("expected %s: %v", status, err)
		}
		events, err := r.ListEvents(allowed, current.ExecutionID, 7, 0, 2)
		want := execution.ExecutionStatistics{Total: int64(len(ids)), SuccessCount: 1, AvgExecutionTimeMs: 100}
		switch status {
		case execution.ExecutionStatusPending:
			want.PendingCount = 1
			if err != nil || len(events.Items) != 0 || row.Attempt != 0 {
				t.Fatalf("partial claim visible: %v", err)
			}
		case execution.ExecutionStatusRunning:
			want.RunningCount = 1
			if err != nil || len(events.Items) != 1 || events.Items[0].Kind != "started" ||
				events.Items[0].ExecutionID != current.ExecutionID || events.Items[0].Attempt != 1 || row.Attempt != 1 {
				t.Fatalf("claim/event mismatch: %v", err)
			}
		}
		if status == execution.ExecutionStatusRunning {
			want.FailedCount = 1
			want.AvgExecutionTimeMs = 200
		}
		want.SuccessRate = float64(want.SuccessCount) / float64(want.Total) * 100
		stats, err := r.GetStatistics(allowed, filter)
		if err != nil || *stats != want {
			t.Fatalf("want %+v, got %+v: %v", want, stats, err)
		}
	}
	initial := func(r *execution.TaskExecutionRepository) { check(r, "pending", current.ExecutionID, old.ExecutionID) }
	extraMs := int64(300)
	extra := makeRow(actor, 7, execution.ExecutionStatusFailed, &extraMs)
	extra.CreatedAt = now.Add(time.Second)
	published := func(r *execution.TaskExecutionRepository) {
		check(r, "running", extra.ExecutionID, current.ExecutionID, old.ExecutionID)
	}
	abort := errors.New("abort caller transaction")
	change := func(observer *execution.TaskExecutionRepository, rollback bool) error {
		return writer.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			opts := execution.ClaimOptions{Module: scope.Module, TaskType: task, Source: scope.Module, WorkerID: "observer-check", LeaseDuration: time.Minute}
			_, lease, err := execution.ClaimNext(ctx, tx, opts)
			if err != nil || lease == nil || lease.ExecutionID != current.ExecutionID {
				t.Fatalf("claim: %v", err)
			}
			if err := execution.AppendBoundedEvent(ctx, tx, *lease, execution.EventInput{Kind: "started"}); err != nil {
				return err
			}
			candidate := extra
			writerRepo := execution.NewTaskExecutionRepository(tx)
			if err := writerRepo.Create(ctx, &candidate); err != nil {
				return err
			}
			published(writerRepo)
			initial(observer)
			if rollback {
				return abort
			}
			return nil
		})
	}
	if err := change(repo, true); !errors.Is(err, abort) {
		t.Fatal(err)
	}
	initial(repo)
	if err := repo.ForCurrentActor(7, actor, member, version).ReadSnapshot(allowed, func(snapshot *execution.TaskExecutionRepository, _ time.Time) error {
		initial(snapshot)
		if err := change(snapshot, false); err != nil {
			return err
		}
		initial(snapshot)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	published(repo.ForCurrentActor(7, actor, member, version))
	for _, view := range []struct {
		ctx  context.Context
		repo *execution.TaskExecutionRepository
	}{
		{denied, repo}, {allowed, repo.ForCurrentActor(7, actor, member, version+1)},
	} {
		if err := view.repo.ReadSnapshot(view.ctx, func(snapshot *execution.TaskExecutionRepository, _ time.Time) error {
			page := filter
			page.Page = 1
			rows, total, err := snapshot.List(view.ctx, page)
			if err != nil || total != 0 || len(rows) != 0 {
				t.Fatalf("denied page: %d/%d %v", len(rows), total, err)
			}
			stats, err := snapshot.GetStatistics(view.ctx, filter)
			if err != nil || *stats != (execution.ExecutionStatistics{}) {
				t.Fatalf("denied stats: %+v %v", stats, err)
			}
			if _, err := snapshot.ListEvents(view.ctx, current.ExecutionID, 7, 0, 2); !errors.Is(err, commonapi.ErrNotFound) {
				t.Fatalf("denied events: %v", err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if reader.Dialector.Name() == "mysql" {
		if err := reader.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var isolation string
			if err := tx.Raw("SELECT @@SESSION.transaction_isolation").Row().Scan(&isolation); err != nil || isolation != "READ-COMMITTED" {
				t.Fatalf("session isolation %q: %v", isolation, err)
			}
			r := execution.NewTaskExecutionRepository(tx)
			published(r)
			row, err := r.GetByExecutionID(allowed, current.ExecutionID, 7)
			if err != nil {
				return err
			}
			lease, err := execution.LeaseFromExecution(*row)
			if err != nil {
				return err
			}
			if err := execution.UpdateWithLease(ctx, writer, lease, map[string]any{"progress": 77}); err != nil {
				return err
			}
			row, err = r.GetByExecutionID(allowed, current.ExecutionID, 7)
			if err != nil || row.Progress != 77 {
				t.Fatalf("read committed missed peer update: %v", err)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}
