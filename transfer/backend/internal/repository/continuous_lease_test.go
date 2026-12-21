package repository

import (
	"errors"
	"io"
	"testing"
	"time"

	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/infra/database/databasetest"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/testpg"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func activeContinuousLease(t *testing.T) (*gorm.DB, RuntimeLeaseClaim) {
	t.Helper()
	db := newTaskRepositoryTestDB(t)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { pool.Close() })
	testpg.EnsureCleanupSQLite(t, db)
	return db, continuousEventFixture(t, db, true)
}

type interruptedHeartbeat struct {
	*sqlite.Dialector
	interruption error
}

func (interruptedHeartbeat) IsOceanBase() bool { return true }
func (d interruptedHeartbeat) RequiresTransactionRollback(err error) bool {
	return errors.Is(err, d.interruption)
}

func TestContinuousRenewalOnlyRepeatsRolledBackHeartbeat(t *testing.T) {
	interrupted := errors.New("transaction requires rollback")
	for _, tc := range []struct {
		name    string
		want    error
		writes  int
		durable bool
	}{
		{"rolled back once", nil, 2, true},
		{"rolled back twice", interrupted, 2, false},
		{"committed reply lost", io.ErrUnexpectedEOF, 1, true},
		{"rollback reply lost", io.ErrUnexpectedEOF, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, claim := activeContinuousLease(t)
			l := claim.Lease
			db.Dialector = interruptedHeartbeat{db.Dialector.(*sqlite.Dialector), interrupted}
			store := db
			lost := tc.want == io.ErrUnexpectedEOF
			if lost {
				store = databasetest.LoseCommitReply(t, db, 1, tc.durable)
			}
			writes, reads := 0, 0
			if err := db.Callback().Query().Before("gorm:query").Register("test:lock", func(q *gorm.DB) {
				if q.Statement.Table == "transfer_tasks" {
					if _, locked := q.Statement.Clauses["FOR"]; locked {
						q.AddError(errors.New("heartbeat would wait for a CDC write"))
					}
					reads++
				}
			}); err != nil {
				t.Fatal(err)
			}
			if err := db.Callback().Update().After("gorm:update").Register("test:renew", func(q *gorm.DB) {
				if q.Statement.Table == "runtime_leases" {
					writes++
					if !lost && (writes == 1 || tc.want == interrupted) {
						q.AddError(interrupted)
					}
				}
			}); err != nil {
				t.Fatal(err)
			}
			repo := NewRuntimeLeaseRepository(store, testContinuousRecoveryPolicy())
			err := repo.Renew(t.Context(), l.TaskID, l.OwnerInstanceID, l.FencingToken, 2*time.Minute)
			if !errors.Is(err, tc.want) || writes != tc.writes || reads != 2*tc.writes {
				t.Fatalf("error=%v task reads=%d writes=%d", err, reads, writes)
			}
			var lease models.RuntimeLease
			var item commonExecution.TaskExecution
			if err := db.First(&lease, l.ID).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.First(&item, claim.Execution.ID).Error; err != nil {
				t.Fatal(err)
			}
			if (item.Metadata["continuous"] != nil) != tc.durable || lease.LeaseUntil.After(l.LeaseUntil) != tc.durable {
				t.Fatal("heartbeat and execution metadata must commit together")
			}
		})
	}
}

func TestContinuousPartitionRechecksExpiryAndNeverLowersFence(t *testing.T) {
	db, claim := activeContinuousLease(t)
	l := claim.Lease
	now := l.HeartbeatAt
	registerLeaseClock(t, db, func() time.Time { return now })
	if err := db.Model(&l).UpdateColumn("lease_until", l.LeaseUntil.UTC()).Error; err != nil {
		t.Fatal(err)
	}
	states := NewSyncStateRepository(db)
	take := func() (*models.SyncState, error) {
		return states.ClaimContinuousPartition(t.Context(), l.TaskID, "source", "0", "kafka_offset", "v1", l.OwnerInstanceID, l.FencingToken)
	}
	state, err := take()
	if err != nil {
		t.Fatal(err)
	}
	if err := states.CommitContinuousPosition(t.Context(), state.ID, l.TaskID, state.StateVersion, l.FencingToken, l.OwnerInstanceID, models.JSONMap{"next_offset": "6"}, "another-execution"); !errors.Is(err, ErrSyncStateFenced) {
		t.Fatalf("wrong execution committed: %v", err)
	}
	if err := db.Model(state).UpdateColumn("fencing_token", l.FencingToken+1).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := take(); !errors.Is(err, ErrSyncStateFenced) {
		t.Fatalf("stale worker reclaimed partition: %v", err)
	}
	got, err := states.GetByID(t.Context(), state.ID)
	if err != nil || got.FencingToken != l.FencingToken+1 || got.StateVersion != state.StateVersion {
		t.Fatalf("partition changed: %+v %v", got, err)
	}
	l.FencingToken += 2
	if err := db.Model(&l).UpdateColumn("fencing_token", l.FencingToken).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Query().After("gorm:query").Register("test:partition_wait", func(q *gorm.DB) {
		if q.Statement.Table == "sync_states" {
			now = l.LeaseUntil.Add(time.Second)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := take(); !errors.Is(err, ErrSyncStateFenced) {
		t.Fatalf("expired while waiting: %v", err)
	}
	got, err = states.GetByID(t.Context(), state.ID)
	if err != nil || got.FencingToken != l.FencingToken-1 {
		t.Fatalf("expired worker acquired partition: %+v %v", got, err)
	}
}

func TestUndeliveredClaimRequiresExactProof(t *testing.T) {
	db, claim := activeContinuousLease(t)
	registerLeaseClock(t, db, time.Now)
	old, current := RuntimeClaimProofHash("old"), RuntimeClaimProofHash("current")
	if err := db.Model(&claim.Lease).UpdateColumn("claim_proof_hash", current).Error; err != nil {
		t.Fatal(err)
	}
	repo := NewRuntimeLeaseRepository(db, testContinuousRecoveryPolicy())
	claim.Lease.ClaimProofHash = &old
	if err := repo.closeUndeliveredClaim(t.Context(), claim); !errors.Is(err, ErrRuntimeLeaseLost) {
		t.Fatalf("different invocation: %v", err)
	}
	if err := RequireRuntimeStopped(t.Context(), db, claim.Task.TenantID, claim.Task.ID); !errors.Is(err, ErrTaskDeletionRuntimeActive) {
		t.Fatalf("live invocation must block cleanup: %v", err)
	}
	claim.Lease.ClaimProofHash = &current
	if err := repo.closeUndeliveredClaim(t.Context(), claim); err != nil {
		t.Fatal(err)
	}
	if err := RequireRuntimeStopped(t.Context(), db, claim.Task.TenantID, claim.Task.ID); err != nil {
		t.Fatal(err)
	}
}

func registerLeaseClock(t *testing.T, db *gorm.DB, now func() time.Time) {
	t.Helper()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	err = conn.Raw(func(driver any) error {
		return driver.(interface{ RegisterFunc(string, any, bool) error }).RegisterFunc("clock_timestamp", func() string {
			return now().UTC().Format("2006-01-02 15:04:05.999999999")
		}, false)
	})
	conn.Close()
	if err != nil {
		t.Fatal(err)
	}
}

func TestOceanBaseRenewRechecksTaskAfterExecutionWait(t *testing.T) {
	for _, field := range []string{"desired_state", "last_execution_id"} {
		t.Run(field, func(t *testing.T) {
			db, claim := activeContinuousLease(t)
			db.Dialector = interruptedHeartbeat{db.Dialector.(*sqlite.Dialector), errors.New("rollback")}
			l := claim.Lease
			changed := false
			if err := db.Callback().Query().After("gorm:query").Register("test:after_read", func(q *gorm.DB) {
				if !changed && q.Statement.Table == "transfer_tasks" {
					changed = true
					if err := q.Session(&gorm.Session{NewDB: true}).Model(&models.TransferTask{}).Where("id=?", l.TaskID).UpdateColumn(field, "stopped").Error; err != nil {
						q.AddError(err)
					}
				}
			}); err != nil {
				t.Fatal(err)
			}
			err := NewRuntimeLeaseRepository(db, testContinuousRecoveryPolicy()).Renew(t.Context(), l.TaskID, l.OwnerInstanceID, l.FencingToken, time.Minute)
			if !changed || !errors.Is(err, ErrRuntimeLeaseLost) {
				t.Fatalf("stale task accepted: %v", err)
			}
			var got models.RuntimeLease
			if err := db.First(&got, l.ID).Error; err != nil || !got.HeartbeatAt.Equal(l.HeartbeatAt) {
				t.Fatalf("lease changed: %v", err)
			}
		})
	}
}
