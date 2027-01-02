package execution_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	execution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/common/infra/database/databasetest"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func TestLockNextPendingRechecksEligibilityAtLockTime(t *testing.T) {
	db := newLeaseTestDB(t)
	databasetest.SimulateOceanBaseLocks(t, db)
	const module, kind = execution.ModuleMeta, execution.TaskTypeScan
	if _, err := execution.LockNextPending(t.Context(), db, module, kind); !errors.Is(err, gorm.ErrInvalidTransaction) {
		t.Fatalf("outside transaction: %v", err)
	}
	for _, id := range []string{"claimed", "excluded", "eligible"} {
		row := execution.TaskExecution{
			ExecutionID: id, TenantID: 7, Module: module, TaskType: kind, Source: "manual",
			ExecutionBoundary: execution.ExecutionBoundaryBounded, Status: execution.ExecutionStatusPending,
			TriggerType: execution.TriggerTypeManual,
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	// Change both queue membership and the owner's predicate after the key
	// scan. Neither stale key may be returned by the locking read.
	changed := false
	if err := db.Callback().Query().Before("gorm:query").Register("test:change_candidates", func(q *gorm.DB) {
		lock, _ := q.Statement.Clauses["FOR"].Expression.(clause.Locking)
		if changed || lock.Options != "SKIP LOCKED" {
			return
		}
		changed = true
		tx := q.Session(&gorm.Session{NewDB: true})
		if err := tx.Exec("UPDATE common.task_executions SET status='running' WHERE execution_id='claimed'").Error; err != nil {
			t.Fatal(err)
		}
		if err := tx.Exec("UPDATE common.task_executions SET source='other' WHERE execution_id='excluded'").Error; err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	defer tx.Rollback()
	got, err := execution.LockNextPending(t.Context(), tx.Where("source = ?", "manual"), module, kind)
	want := execution.PendingIdentity{ExecutionID: "eligible", TenantID: 7, Module: module, TaskType: kind, Source: "manual"}
	if err != nil || got == nil || *got != want || !changed {
		t.Fatalf("got %+v, err=%v, changed=%t", got, err, changed)
	}
}

func TestClaimNextUsesAttemptScopedLeaseToken(t *testing.T) {
	db := newLeaseTestDB(t)
	now := time.Now().UTC()
	item := execution.TaskExecution{TenantID: 7, ExecutionID: "claim-token", Module: execution.ModuleMeta, TaskType: execution.TaskTypeScan, Source: execution.ModuleMeta, Status: execution.ExecutionStatusPending, ExecutionBoundary: execution.ExecutionBoundaryBounded, TriggerType: execution.TriggerTypeManual, CreatedAt: now, UpdatedAt: now}
	if err := db.Create(&item).Error; err != nil {
		t.Fatalf("create execution: %v", err)
	}

	claimed, lease, err := execution.ClaimNext(context.Background(), db, execution.ClaimOptions{Module: execution.ModuleMeta, TaskType: execution.TaskTypeScan, WorkerID: "meta-worker-1", LeaseDuration: time.Minute})
	if err != nil || claimed == nil || lease == nil {
		t.Fatalf("ClaimNext = %#v %#v, %v", claimed, lease, err)
	}
	if lease.Token == "" || lease.Attempt != 1 || claimed.LeaseToken == nil || *claimed.LeaseToken != lease.Token {
		t.Fatalf("claim lease = %#v, execution = %#v", lease, claimed)
	}

	wrong := *lease
	wrong.Token = "00000000-0000-0000-0000-000000000000"
	if err := execution.RenewLease(context.Background(), db, wrong, 2*time.Minute); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("wrong-token renew error = %v, want conflict", err)
	}
	if err := execution.UpdateWithLease(context.Background(), db, *lease, map[string]interface{}{"progress": 50}); err != nil {
		t.Fatalf("UpdateWithLease: %v", err)
	}
	if err := execution.UpdateWithLease(context.Background(), db, *lease, map[string]interface{}{"status": execution.ExecutionStatusSuccess}); err == nil {
		t.Fatal("UpdateWithLease status error = nil, want protected-field rejection")
	}
	terminal, err := execution.AttemptIsTerminal(context.Background(), db, *lease)
	if err != nil || terminal {
		t.Fatalf("AttemptIsTerminal before completion = %v, %v", terminal, err)
	}
	if err := execution.CompleteWithLease(context.Background(), db, *lease, execution.ExecutionStatusSuccess, nil); err != nil {
		t.Fatalf("CompleteWithLease: %v", err)
	}
	terminal, err = execution.AttemptIsTerminal(context.Background(), db, *lease)
	if err != nil || !terminal {
		t.Fatalf("AttemptIsTerminal after completion = %v, %v", terminal, err)
	}
}

func TestClaimNextDoesNotClaimContinuousExecution(t *testing.T) {
	db := newLeaseTestDB(t)
	now := time.Now().UTC()
	item := execution.TaskExecution{TenantID: 7, ExecutionID: "continuous", Module: execution.ModuleTransfer, TaskType: execution.TaskTypeSync, Source: execution.ModuleTransfer, Status: execution.ExecutionStatusPending, ExecutionBoundary: execution.ExecutionBoundaryContinuous, TriggerType: execution.TriggerTypeManual, CreatedAt: now, UpdatedAt: now}
	if err := db.Create(&item).Error; err != nil {
		t.Fatalf("create execution: %v", err)
	}
	claimed, lease, err := execution.ClaimNext(context.Background(), db, execution.ClaimOptions{Module: execution.ModuleTransfer, TaskType: execution.TaskTypeSync, WorkerID: "bounded-worker", LeaseDuration: time.Minute})
	if err != nil || claimed != nil || lease != nil {
		t.Fatalf("ClaimNext continuous = %#v %#v, %v", claimed, lease, err)
	}
}

func TestClaimNextFiltersTriggerSource(t *testing.T) {
	db := newLeaseTestDB(t)
	now := time.Now().UTC()
	for index, source := range []string{execution.ModuleDevelop, execution.ModuleOrchestrator} {
		item := execution.TaskExecution{
			TenantID: 1, ExecutionID: fmt.Sprintf("source-filter-%d", index), Module: execution.ModuleDevelop,
			TaskType: execution.TaskTypeQuery, Source: source, ExecutionBoundary: execution.ExecutionBoundaryBounded,
			Status: execution.ExecutionStatusPending, TriggerType: execution.TriggerTypeManual,
			CreatedAt: now.Add(time.Duration(index) * time.Second), UpdatedAt: now,
		}
		if err := db.Create(&item).Error; err != nil {
			t.Fatalf("create execution: %v", err)
		}
	}
	claimed, _, err := execution.ClaimNext(context.Background(), db, execution.ClaimOptions{
		Module: execution.ModuleDevelop, TaskType: execution.TaskTypeQuery, Source: execution.ModuleOrchestrator,
		WorkerID: "develop-query-supervisor", LeaseDuration: time.Minute,
	})
	if err != nil {
		t.Fatalf("ClaimNext: %v", err)
	}
	if claimed == nil || claimed.Source != execution.ModuleOrchestrator {
		t.Fatalf("claimed = %#v, want orchestrator source", claimed)
	}
}

func TestClaimNextSelectsOldestExecutionAcrossTaskTypes(t *testing.T) {
	db := newLeaseTestDB(t)
	now := time.Now().UTC()
	items := []execution.TaskExecution{
		{TenantID: 7, ExecutionID: "not-managed", Module: execution.ModuleManager, TaskType: execution.TaskTypeDataProfiling, Source: execution.ModuleManager, Status: execution.ExecutionStatusPending, ExecutionBoundary: execution.ExecutionBoundaryBounded, TriggerType: execution.TriggerTypeManual, CreatedAt: now.Add(-time.Minute), UpdatedAt: now},
		{TenantID: 7, ExecutionID: "older-managed", Module: execution.ModuleManager, TaskType: execution.TaskTypePPTXPDFGeneration, Source: execution.ModuleManager, Status: execution.ExecutionStatusPending, ExecutionBoundary: execution.ExecutionBoundaryBounded, TriggerType: execution.TriggerTypeManual, CreatedAt: now.Add(-time.Second), UpdatedAt: now},
		{TenantID: 7, ExecutionID: "newer-managed", Module: execution.ModuleManager, TaskType: execution.TaskTypePointCloudCOPCGeneration, Source: execution.ModuleManager, Status: execution.ExecutionStatusPending, ExecutionBoundary: execution.ExecutionBoundaryBounded, TriggerType: execution.TriggerTypeManual, CreatedAt: now, UpdatedAt: now},
	}
	if err := db.Create(&items).Error; err != nil {
		t.Fatalf("create executions: %v", err)
	}

	claimed, _, err := execution.ClaimNext(context.Background(), db, execution.ClaimOptions{
		Module: execution.ModuleManager,
		TaskTypes: []string{
			execution.TaskTypePointCloudCOPCGeneration,
			execution.TaskTypePPTXPDFGeneration,
		},
		WorkerID: "manager-coordinator", LeaseDuration: time.Minute,
	})
	if err != nil {
		t.Fatalf("ClaimNext: %v", err)
	}
	if claimed == nil || claimed.ExecutionID != "older-managed" {
		t.Fatalf("claimed = %#v, want oldest execution in allowed task types", claimed)
	}
}

func TestExpiredAttemptResetsStartTimeAndFencesOldLease(t *testing.T) {
	db := newLeaseTestDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	item := execution.TaskExecution{TenantID: 7, ExecutionID: "expired", Module: execution.ModuleMeta, TaskType: execution.TaskTypeScan, Source: execution.ModuleMeta, Status: execution.ExecutionStatusPending, ExecutionBoundary: execution.ExecutionBoundaryBounded, TriggerType: execution.TriggerTypeManual, CreatedAt: now, UpdatedAt: now}
	if err := db.Create(&item).Error; err != nil {
		t.Fatalf("create execution: %v", err)
	}
	ctx := context.Background()
	options := execution.ClaimOptions{Module: execution.ModuleMeta, TaskType: execution.TaskTypeScan, WorkerID: "meta-worker-1", LeaseDuration: time.Second}
	first, lease, err := execution.ClaimNext(ctx, db, options)
	if err != nil || first == nil || lease == nil || first.StartedAt == nil || first.StartedAt.Before(now) || first.Attempt != 1 {
		t.Fatalf("first claim = %#v %#v, %v", first, lease, err)
	}
	if err := execution.RetryExpired(ctx, db, *lease, "recovering"); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("unexpired retry=%v", err)
	}
	if err := db.Model(&item).Update("lease_expires_at", now.Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		items, err := execution.FindExpiredForUpdate(ctx, tx, execution.ExpiredOptions{Module: execution.ModuleMeta, TaskType: execution.TaskTypeScan})
		if err != nil || len(items) != 1 {
			t.Fatalf("expired=%v err=%v", items, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wrong := *lease
	wrong.Token = "00000000-0000-0000-0000-000000000000"
	if err := execution.RetryExpired(ctx, db, wrong, "recovering"); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("wrong token retry=%v", err)
	}
	if err := execution.RetryExpired(ctx, db, *lease, "recovering"); err != nil {
		t.Fatalf("RetryExpired: %v", err)
	}
	var pending execution.TaskExecution
	if err := db.Where("execution_id = ?", item.ExecutionID).First(&pending).Error; err != nil {
		t.Fatal(err)
	}
	if pending.Status != execution.ExecutionStatusPending || pending.StartedAt != nil || pending.CompletedAt != nil || pending.ExecutionTimeMs != nil || pending.Attempt != 1 || pending.LeaseToken != nil || pending.LeaseOwner != nil || pending.LeaseExpiresAt != nil || !pending.CreatedAt.Equal(item.CreatedAt) {
		t.Fatalf("recovered pending = %#v", pending)
	}
	assertStale := func() {
		t.Helper()
		if err := execution.UpdateWithLease(ctx, db, *lease, map[string]interface{}{"progress": 99}); !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("late progress = %v, want conflict", err)
		}
		if err := execution.RenewLease(ctx, db, *lease, time.Hour); !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("late renewal = %v, want conflict", err)
		}
		if err := execution.CompleteWithLease(ctx, db, *lease, execution.ExecutionStatusSuccess, nil); !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("late completion = %v, want conflict", err)
		}
	}
	assertStale()
	options.LeaseDuration = time.Hour
	second, secondLease, err := execution.ClaimNext(ctx, db, options)
	if err != nil || second == nil || secondLease == nil {
		t.Fatalf("second claim = %#v %#v, %v", second, secondLease, err)
	}
	if second.ExecutionID != item.ExecutionID || !second.CreatedAt.Equal(item.CreatedAt) || second.StartedAt == nil || !second.StartedAt.After(*first.StartedAt) || second.Attempt != 2 || secondLease.Token == "" || secondLease.Token == lease.Token {
		t.Fatalf("second claim identity/time = %#v %#v", second, secondLease)
	}
	assertStale()
	if err := execution.UpdateWithLease(ctx, db, *secondLease, map[string]interface{}{"progress": 50}); err != nil {
		t.Fatal(err)
	}
	if err := execution.RenewLease(ctx, db, *secondLease, 2*time.Hour); err != nil {
		t.Fatal(err)
	}
	var running execution.TaskExecution
	if err := db.Where("execution_id = ?", item.ExecutionID).First(&running).Error; err != nil {
		t.Fatal(err)
	}
	if running.StartedAt == nil || !running.StartedAt.Equal(*second.StartedAt) || running.Progress != 50 {
		t.Fatalf("heartbeat/progress changed attempt start: %#v", running)
	}
}

func TestExpiredAttemptRejectsOwnerWritesBeforeRecovery(t *testing.T) {
	db := newLeaseTestDB(t)
	now := time.Now().UTC()
	item := execution.TaskExecution{TenantID: 7, ExecutionID: "expired-owner", Module: execution.ModuleMeta, TaskType: execution.TaskTypeScan, Source: execution.ModuleMeta, Status: execution.ExecutionStatusPending, ExecutionBoundary: execution.ExecutionBoundaryBounded, TriggerType: execution.TriggerTypeManual, CreatedAt: now, UpdatedAt: now}
	if err := db.Create(&item).Error; err != nil {
		t.Fatalf("create execution: %v", err)
	}
	_, lease, err := execution.ClaimNext(context.Background(), db, execution.ClaimOptions{Module: execution.ModuleMeta, TaskType: execution.TaskTypeScan, WorkerID: "meta-worker-1", LeaseDuration: time.Second})
	if err != nil || lease == nil {
		t.Fatalf("claim execution: %#v, %v", lease, err)
	}
	if err := db.Model(&item).Update("lease_expires_at", now.Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	if err := execution.UpdateWithLease(context.Background(), db, *lease, map[string]interface{}{"progress": 50}); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("expired progress error = %v, want conflict", err)
	}
	if err := execution.RenewLease(context.Background(), db, *lease, time.Minute); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("expired renew error = %v, want conflict", err)
	}
	if err := execution.CompleteWithLease(context.Background(), db, *lease, execution.ExecutionStatusSuccess, nil); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("expired completion error = %v, want conflict", err)
	}
}

func newLeaseTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open SQLite: %v", err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatalf("ensure execution store: %v", err)
	}
	return db
}

func TestLeaseMicrosecondBoundary(t *testing.T) {
	ctx := t.Context()
	start := time.Date(2026, 12, 31, 23, 59, 59, 999999000, time.FixedZone("UTC+8", 8*3600))
	for _, delta := range []time.Duration{-time.Microsecond, 0, time.Microsecond} {
		t.Run(delta.String(), func(t *testing.T) {
			db := newLeaseTestDB(t)
			now := start
			db.NowFunc = func() time.Time { return now }
			item := execution.TaskExecution{
				TenantID: 7, ExecutionID: "clock", Module: execution.ModuleMeta, TaskType: execution.TaskTypeScan,
				Source: execution.ModuleMeta, Status: execution.ExecutionStatusPending, ExecutionBoundary: execution.ExecutionBoundaryBounded,
				TriggerType: execution.TriggerTypeManual, CreatedAt: start.UTC(), UpdatedAt: start.UTC(),
			}
			if err := db.Create(&item).Error; err != nil {
				t.Fatal(err)
			}
			id := execution.PendingIdentity{TenantID: item.TenantID, ExecutionID: item.ExecutionID, Module: item.Module, TaskType: item.TaskType, Source: item.Source}
			opts := execution.ClaimOptions{Module: item.Module, TaskType: item.TaskType, WorkerID: "clock-worker", LeaseDuration: time.Minute + 999*time.Nanosecond}
			short := opts
			short.LeaseDuration = time.Microsecond - time.Nanosecond
			if _, _, err := execution.ClaimNext(ctx, db, short); err == nil {
				t.Fatal("accepted a zero-length stored lease")
			}
			deadline := start.UTC().Add(-delta + 999*time.Nanosecond)
			claimed, lease, err := execution.ClaimPending(ctx, db, id, opts, &deadline)
			if delta >= 0 {
				if !errors.Is(err, commonapi.ErrConflict) || lease != nil {
					t.Fatalf("admitted after deadline: %v", err)
				}
				claimed, lease, err = execution.ClaimPending(ctx, db, id, opts, nil)
			}
			expiry := start.Add(time.Minute).UTC()
			if err != nil || lease == nil || claimed == nil || claimed.LeaseExpiresAt == nil || !claimed.LeaseExpiresAt.Equal(expiry) {
				t.Fatalf("claim deadline must match microsecond storage: %+v, %v", claimed, err)
			}
			if err := execution.RenewLease(ctx, db, *lease, short.LeaseDuration); err == nil {
				t.Fatal("accepted zero-length renewal")
			}
			now = expiry.Add(delta)
			var count int64
			if err := execution.WithActiveLease(db, *lease).Count(&count).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Transaction(func(tx *gorm.DB) error {
				rows, err := execution.FindExpiredForUpdate(ctx, tx, execution.ExpiredOptions{Module: item.Module, TaskType: item.TaskType})
				if err == nil && (count+int64(len(rows)) != 1 || (count == 1) != (delta < 0)) {
					t.Fatalf("active=%d expired=%d", count, len(rows))
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			err = execution.RenewLease(ctx, db, *lease, opts.LeaseDuration)
			if delta < 0 {
				if err != nil {
					t.Fatal(err)
				}
				var got execution.TaskExecution
				if err := db.First(&got).Error; err != nil || got.LeaseExpiresAt == nil || !got.LeaseExpiresAt.Equal(now.Add(time.Minute)) {
					t.Fatalf("renewed deadline=%v err=%v", got.LeaseExpiresAt, err)
				}
				return
			}
			if !errors.Is(err, commonapi.ErrConflict) {
				t.Fatalf("expired renew: %v", err)
			}
			if err := execution.CompleteWithLease(ctx, db, *lease, execution.ExecutionStatusSuccess, nil); !errors.Is(err, commonapi.ErrConflict) {
				t.Fatalf("expired completion: %v", err)
			}
			if err := execution.RetryExpired(ctx, db, *lease, "reclaim"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Keep the SQLite transactions real and inject failures at their boundaries.
var errRollbackRequired = errors.New("rollback required")

type renewalDialect struct{ *sqlite.Dialector }

func (renewalDialect) IsOceanBase() bool { return true }
func (renewalDialect) RequiresTransactionRollback(err error) bool {
	return errors.Is(err, errRollbackRequired)
}

type renewalPool struct {
	*sql.DB
	begins, commits, rollbacks int
	afterRollback              func() error
	commitError                error
}

func (p *renewalPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	p.begins++
	tx, err := p.DB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &renewalTx{tx, p}, nil
}

type renewalTx struct {
	*sql.Tx
	pool *renewalPool
}

func (tx *renewalTx) Commit() error {
	tx.pool.commits++
	if err := tx.Tx.Commit(); err != nil {
		return err
	}
	return tx.pool.commitError
}

func (tx *renewalTx) Rollback() error {
	if err := tx.Tx.Rollback(); err != nil {
		return err
	}
	tx.pool.rollbacks++
	if tx.pool.afterRollback != nil {
		return tx.pool.afterRollback()
	}
	return nil
}

func TestIndependentLeaseRenewalRollback(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		want                       error
		begins, commits, rollbacks int
	}{
		{"lock", nil, 2, 1, 1},
		{"write", nil, 2, 1, 1},
		{"twice", errRollbackRequired, 2, 0, 2},
		{"expired", commonapi.ErrConflict, 2, 0, 2},
		{"lost_before_update", commonapi.ErrConflict, 2, 0, 2},
		{"reclaimed", commonapi.ErrConflict, 2, 0, 2},
		{"cancelled", context.Canceled, 1, 0, 1},
		{"rollback_lost", io.ErrUnexpectedEOF, 1, 0, 1},
		{"commit_lost", io.ErrUnexpectedEOF, 1, 1, 0},
		{"commit_6002", errRollbackRequired, 1, 1, 0},
		{"lock_eof", io.ErrUnexpectedEOF, 1, 0, 1},
		{"native", errRollbackRequired, 1, 0, 1},
		{"nested", errRollbackRequired, 1, 0, 1},
		{"business", errRollbackRequired, 1, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			db := newLeaseTestDB(t)
			conn, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			row := execution.TaskExecution{
				TenantID: 7, ExecutionID: "renew", Module: execution.ModuleMeta, TaskType: execution.TaskTypeScan,
				Source: execution.ModuleMeta, Status: execution.ExecutionStatusPending,
				ExecutionBoundary: execution.ExecutionBoundaryBounded, TriggerType: execution.TriggerTypeManual,
			}
			if err := db.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
			claimed, lease, err := execution.ClaimNext(ctx, db, execution.ClaimOptions{Module: row.Module, TaskType: row.TaskType, WorkerID: "worker", LeaseDuration: time.Minute})
			if err != nil || lease == nil {
				t.Fatalf("claim: %v", err)
			}
			if tc.name != "native" {
				db.Dialector = renewalDialect{db.Dialector.(*sqlite.Dialector)}
			}
			pool := &renewalPool{DB: conn}
			switch tc.name {
			case "commit_lost", "commit_6002":
				pool.commitError = tc.want
			default:
				pool.afterRollback = func() error {
					if pool.rollbacks != 1 {
						return nil
					}
					switch tc.name {
					case "rollback_lost":
						return io.ErrUnexpectedEOF
					case "cancelled":
						cancel()
					case "expired":
						return db.Model(&row).Update("lease_expires_at", time.Now().Add(-time.Minute)).Error
					case "reclaimed":
						return db.Model(&row).Update("lease_token", "replacement").Error
					}
					return nil
				}
			}
			locks := 0
			if err := db.Callback().Query().Before("gorm:query").Register("test:renew_lock", func(q *gorm.DB) {
				if _, ok := q.Statement.Clauses["FOR"]; !ok {
					return
				}
				locks++
				switch tc.name {
				case "commit_lost", "commit_6002", "write":
					return
				case "lock_eof":
					q.AddError(io.ErrUnexpectedEOF)
				default:
					if locks == 1 || tc.name == "twice" {
						q.AddError(errRollbackRequired)
					}
				}
			}); err != nil {
				t.Fatal(err)
			}
			if tc.name == "write" {
				if err := db.Callback().Update().After("gorm:update").Register("test:renew_write", func(q *gorm.DB) {
					if locks == 1 {
						q.AddError(errRollbackRequired)
					}
				}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "lost_before_update" {
				// Simulate expiry between the second lock check and the fenced UPDATE.
				if err := db.Callback().Update().Before("gorm:update").Register("test:expire_renewal", func(q *gorm.DB) {
					if locks == 2 {
						if err := q.Session(&gorm.Session{NewDB: true}).Exec("UPDATE common.task_executions SET lease_expires_at=? WHERE execution_id=?", time.Now().UTC().Add(-time.Minute), row.ExecutionID).Error; err != nil {
							q.AddError(err)
						}
					}
				}); err != nil {
					t.Fatal(err)
				}
			}
			session := db.WithContext(ctx)
			session.Statement.ConnPool = pool
			switch tc.name {
			case "nested":
				err = session.Transaction(func(tx *gorm.DB) error { return execution.RenewLease(ctx, tx, *lease, time.Hour) })
			case "business":
				err = execution.UpdateWithLease(ctx, session, *lease, map[string]any{"progress": 45})
			default:
				err = execution.RenewLease(ctx, session, *lease, time.Hour)
			}
			if !errors.Is(err, tc.want) || pool.begins != tc.begins || pool.commits != tc.commits || pool.rollbacks != tc.rollbacks || locks != tc.begins {
				t.Fatalf("err=%v begin/commit/rollback=%d/%d/%d locks=%d", err, pool.begins, pool.commits, pool.rollbacks, locks)
			}
			var got execution.TaskExecution
			if err := db.First(&got, row.ID).Error; err != nil {
				t.Fatal(err)
			}
			wantToken := lease.Token
			if tc.name == "reclaimed" {
				wantToken = "replacement"
			}
			if got.LeaseExpiresAt == nil || got.LeaseExpiresAt.After(*claimed.LeaseExpiresAt) != (tc.commits == 1) ||
				got.Attempt != lease.Attempt || got.Status != execution.ExecutionStatusRunning ||
				got.LeaseOwner == nil || *got.LeaseOwner != lease.Owner || got.LeaseToken == nil || *got.LeaseToken != wantToken {
				t.Fatal("unexpected lease state after renewal")
			}
		})
	}
}

func TestTransferRenewalRechecksParentAndRollsBackAtDeadline(t *testing.T) {
	db := newLeaseTestDB(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	db.NowFunc = func() time.Time { return now }
	principal, member, version := int64(11), int64(12), int64(13)
	owner, token := "worker", "00000000-0000-4000-8000-000000000001"
	childUntil := now.Add(time.Minute)
	parentUntil := now.Add(5 * time.Second)
	parent := execution.TaskExecution{ExecutionID: "11111111-1111-4111-8111-111111111111", TenantID: 7, Module: execution.ModuleOrchestrator,
		Source: execution.ModuleOrchestrator, TaskType: execution.TaskTypeOrchestration, ExecutionBoundary: execution.ExecutionBoundaryBounded,
		Status: execution.ExecutionStatusRunning, TriggerType: execution.TriggerTypeManual, Attempt: 1, LeaseOwner: &owner, LeaseToken: &token,
		LeaseExpiresAt: &parentUntil, ActorPrincipalID: &principal, ActorTenantMembershipID: &member, IssuedAuthorizationVersion: &version}
	child := parent
	child.ExecutionID, child.ParentExecutionID, child.LeaseExpiresAt = "22222222-2222-4222-8222-222222222222", &parent.ExecutionID, &childUntil
	child.Module, child.TaskType = execution.ModuleTransfer, execution.TaskTypeSync
	childToken := "00000000-0000-4000-8000-000000000002"
	child.LeaseToken = &childToken
	for _, row := range []*execution.TaskExecution{&parent, &child} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := executiontest.BindTransferFixture(db, parent.ExecutionID, child.ExecutionID, 7); err != nil {
		t.Fatal(err)
	}
	lease, err := execution.LeaseFromExecution(child)
	if err != nil {
		t.Fatal(err)
	}
	cutoff := now.Add(20 * time.Second)
	for column, value := range map[string]any{"tenant_id": 8, "attempt": 2, "actor_principal_id": 42, "actor_tenant_membership_id": 43, "issued_authorization_version": 14, "trigger_type": "scheduled", "lease_token": nil} {
		t.Run(column, func(t *testing.T) {
			tx := db.Begin()
			defer tx.Rollback()
			if err := tx.Model(&parent).UpdateColumn(column, value).Error; err != nil {
				t.Fatal(err)
			}
			if err := execution.RenewLeaseBefore(t.Context(), tx, lease, 2*time.Minute, &cutoff); !errors.Is(err, commonapi.ErrConflict) {
				t.Fatal("mismatched parent renewed", err)
			}
		})
	}
	updated := false
	if err := db.Callback().Update().After("gorm:update").Register("test:expire_parent", func(tx *gorm.DB) {
		if tx.RowsAffected == 1 {
			updated = true
			now = parentUntil
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := execution.RenewLeaseBefore(t.Context(), db, lease, 2*time.Minute, &cutoff); !errors.Is(err, commonapi.ErrConflict) || !updated {
		t.Fatal("expected rollback after update", err, updated)
	}
	var stored execution.TaskExecution
	if err := db.First(&stored, child.ID).Error; err != nil || stored.LeaseExpiresAt == nil || !stored.LeaseExpiresAt.Equal(childUntil) {
		t.Fatal("child lease changed", err)
	}
}
