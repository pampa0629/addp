package schema

import (
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/common/infra/database/databasetest"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestWorkerCommitRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "common.db")
	open := func() *gorm.DB {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Close() })
		pool.SetMaxOpenConns(1)
		if err := db.Exec("ATTACH DATABASE ? AS common", path).Error; err != nil {
			t.Fatal(err)
		}
		return db
	}
	writer := open()
	if err := executiontest.EnsureSQLiteStore(writer); err != nil {
		t.Fatal(err)
	}
	CheckWorkerCommitRecovery(t, writer, open())
}

// CheckWorkerCommitRecovery uses an independent observer and a read-only,
// retryable task. A caller never receives ownership from an ambiguous claim.
func CheckWorkerCommitRecovery(t *testing.T, writer, observer *gorm.DB) {
	for _, phase := range []string{"claim", "renew", "complete"} {
		for _, outcome := range []string{"rolled_back", "committed"} {
			t.Run(phase+"_"+outcome, func(t *testing.T) {
				checkWorkerCommit(t, writer, observer, phase, outcome == "committed")
			})
		}
	}
}

// Discard the sole writer connection after the caller sees EOF. Preserve
// the pool and the independent observer. SQLite ATTACH is connection-local.
func discardWorkerSession(t *testing.T, writer *gorm.DB) {
	t.Helper()
	pool, err := writer.DB()
	if err != nil {
		t.Fatal(err)
	}
	var path string
	if writer.Dialector.Name() == "sqlite" {
		if err := writer.Raw("SELECT file FROM pragma_database_list WHERE name='common'").Row().Scan(&path); err != nil || path == "" {
			t.Fatalf("missing attached store: %v", err)
		}
	}
	pool.SetMaxIdleConns(0)
	if stats := pool.Stats(); stats.OpenConnections != 0 {
		t.Fatalf("writer connection retained: %+v", stats)
	}
	pool.SetMaxIdleConns(2)
	if path != "" {
		if err := writer.Exec("ATTACH DATABASE ? AS common", path).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func checkWorkerCommit(t *testing.T, writer, observer *gorm.DB, phase string, durable bool) {
	ctx := t.Context()
	opts := execution.ClaimOptions{Module: execution.ModuleQuality, TaskType: uuid.NewString(), Source: execution.ModuleQuality, WorkerID: "original", LeaseDuration: time.Minute, RequireAuthorization: true}
	item := execution.TaskExecution{ExecutionID: uuid.NewString(), TenantID: 7, Module: opts.Module, TaskType: opts.TaskType, Source: opts.Source,
		TriggerType: execution.TriggerTypeManual, Status: execution.ExecutionStatusPending, ExecutionBoundary: execution.ExecutionBoundaryBounded}
	if err := execution.CreatePending(ctx, writer, &item); err != nil {
		t.Fatal(err)
	}
	identity := execution.PendingIdentity{ExecutionID: item.ExecutionID, TenantID: item.TenantID, Module: item.Module, TaskType: item.TaskType, Source: item.Source}
	now, err := execution.DatabaseNow(writer)
	if err != nil {
		t.Fatal(err)
	}
	ref := execution.PendingAuthorization{ID: now.UnixNano(), ExpiresAt: now.Add(time.Hour).Truncate(time.Microsecond), ActorPrincipalID: 11, ActorTenantMembershipID: 12, IssuedAuthorizationVersion: 3}
	if err := execution.AttachPendingAuthorization(ctx, writer, identity, ref); err != nil {
		t.Fatal(err)
	}
	repo := execution.NewTaskExecutionRepository(observer)
	read := func() *execution.TaskExecution {
		t.Helper()
		got, err := repo.GetByExecutionID(ctx, item.ExecutionID, item.TenantID)
		if err != nil {
			t.Fatal(err)
		}
		if got.ID != item.ID || got.ExecutionAuthorizationID == nil || *got.ExecutionAuthorizationID != ref.ID || got.AuthorizationExpiresAt == nil || !got.AuthorizationExpiresAt.Equal(ref.ExpiresAt) ||
			got.ActorPrincipalID == nil || *got.ActorPrincipalID != ref.ActorPrincipalID || got.ActorTenantMembershipID == nil || *got.ActorTenantMembershipID != ref.ActorTenantMembershipID || got.IssuedAuthorizationVersion == nil || *got.IssuedAuthorizationVersion != ref.IssuedAuthorizationVersion {
			t.Fatal("execution identity or static authorization changed")
		}
		return got
	}
	blocked := func() {
		t.Helper()
		competitor := opts
		competitor.WorkerID = "competitor"
		if row, lease, err := execution.ClaimNext(ctx, observer, competitor); err != nil || row != nil || lease != nil {
			t.Fatalf("duplicate claim: %v", err)
		}
	}
	fault := databasetest.LoseCommitReply(t, writer, 1, durable)
	var abandoned execution.Lease
	attempt := 1
	if phase == "claim" {
		row, lease, err := execution.ClaimNext(ctx, fault, opts)
		if !errors.Is(err, io.ErrUnexpectedEOF) || row != nil || lease != nil {
			t.Fatalf("uncertain claim released ownership: %v", err)
		}
		discardWorkerSession(t, writer)
		got := read()
		opts.WorkerID = "replacement"
		if durable {
			old, err := execution.LeaseFromExecution(*got)
			if err != nil || old.Owner != "original" || old.Attempt != 1 {
				t.Fatalf("missing initial lease: %v", err)
			}
			blocked()
			if err := execution.RetryExpired(ctx, observer, old, "too early"); !errors.Is(err, commonapi.ErrConflict) {
				t.Fatalf("active lease takeover: %v", err)
			}
			// Advance only this fixture's deadline, never the server clock.
			if err := observer.Model(got).Update("lease_expires_at", now.Add(-time.Second)).Error; err != nil {
				t.Fatal(err)
			}
			if err := execution.RetryExpired(ctx, observer, old, "safe retry"); err != nil {
				t.Fatal(err)
			}
			abandoned = old
			attempt = 2
		} else if got.Status != "pending" || got.Attempt != 0 || got.LeaseToken != nil || got.StartedAt != nil {
			t.Fatal("aborted claim persisted")
		}
	}
	claimed, lease, err := execution.ClaimNext(ctx, writer, opts)
	if err != nil || lease == nil || claimed == nil || lease.ExecutionID != item.ExecutionID || lease.Attempt != attempt || claimed.LeaseExpiresAt == nil || lease.Owner != opts.WorkerID {
		t.Fatalf("expected claim attempt %d: %v", attempt, err)
	}
	if attempt == 2 {
		if abandoned.Token == lease.Token {
			t.Fatal("replacement reused original token")
		}
		if err := execution.RenewLease(ctx, observer, abandoned, time.Hour); !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("abandoned renewal: %v", err)
		}
	}
	if err := execution.AppendBoundedEvent(ctx, writer, *lease, execution.EventInput{Kind: "started"}); err != nil {
		t.Fatal(err)
	}
	before := read()
	if phase == "renew" {
		if err := execution.RenewLease(ctx, fault, *lease, 2*time.Minute); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("renew outcome: %v", err)
		}
		discardWorkerSession(t, writer)
		got := read()
		current, err := execution.LeaseFromExecution(*got)
		if err != nil || current != *lease || got.LeaseExpiresAt == nil || before.LeaseExpiresAt == nil || (durable && !got.LeaseExpiresAt.Equal(got.UpdatedAt.Add(2*time.Minute))) || (!durable && !got.LeaseExpiresAt.Equal(*before.LeaseExpiresAt)) {
			t.Fatal("renew changed owner or stored the wrong deadline")
		}
	}
	blocked()
	if err := execution.RenewLease(ctx, writer, *lease, 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	renewed := read()
	if renewed.LeaseExpiresAt == nil || before.LeaseExpiresAt == nil || !renewed.LeaseExpiresAt.After(*before.LeaseExpiresAt) || !renewed.LeaseExpiresAt.Equal(renewed.UpdatedAt.Add(3*time.Minute)) {
		t.Fatal("confirmed renewal did not persist the requested deadline")
	}
	complete := func(db *gorm.DB) error {
		return execution.CompleteWithEvent(ctx, db, *lease, execution.ExecutionStatusSuccess, map[string]any{"progress": 100})
	}
	if phase == "complete" {
		if err := complete(fault); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("complete outcome: %v", err)
		}
		discardWorkerSession(t, writer)
		done, err := execution.AttemptIsTerminal(ctx, observer, *lease)
		if err != nil || done != durable {
			t.Fatalf("terminal=%v: %v", done, err)
		}
		if !done {
			page, err := repo.ListEvents(ctx, item.ExecutionID, item.TenantID, 0, 2)
			if err != nil || len(page.Items) != 1 || page.Items[0].Kind != "started" || read().Progress != 0 {
				t.Fatalf("partial completion: %v", err)
			}
			if err := complete(writer); err != nil {
				t.Fatal(err)
			}
		}
	} else if err := complete(writer); err != nil {
		t.Fatal(err)
	}
	if err := complete(writer); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("completion replay: %v", err)
	}
	if err := execution.RenewLease(ctx, observer, *lease, time.Minute); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("late renewal: %v", err)
	}
	blocked()
	got := read()
	page, err := repo.ListEvents(ctx, item.ExecutionID, item.TenantID, 0, 2)
	if got.Status != "success" || got.Progress != 100 || got.Attempt != attempt || got.LeaseToken != nil || got.LeaseOwner != nil || got.LeaseExpiresAt != nil ||
		err != nil || page.HasMore || len(page.Items) != 2 || page.Items[0].Kind != "started" || page.Items[1].Kind != "completed" || page.Items[0].Attempt != attempt || page.Items[1].Attempt != attempt {
		t.Fatalf("terminal state or attempt events inconsistent: %v", err)
	}
}
