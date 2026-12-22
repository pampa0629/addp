package service

import (
	"context"
	"errors"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/addp/meta/internal/metatest"
	"github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scantask"
	"gorm.io/gorm"
)

func TestBasicScanAdmissionRecovery(t *testing.T) {
	db := metatest.OpenMetadataDB(t)
	createTaskExecutionTable(t, db)
	createScanTaskTable(t, db)
	exerciseBasicScanAdmissionRecovery(t, db)
}

func exerciseBasicScanAdmissionRecovery(t *testing.T, db *gorm.DB) {
	for _, scenario := range []string{"reclaim", "cancel_requeued", "dispatched", "no_proof", "limit", "cancel_in_flight"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			task := models.ScanTask{TenantID: 7, EngineID: 9, Name: scenario, Scope: models.JSONMap{"type": "engine"}, Parameters: models.JSONMap{"scan_depth": "basic", "force": false}, Enabled: true}
			must(db.Create(&task).Error)
			item := scantask.NewTaskManualExecution(&task, 33, "postgresql", time.Now())
			item.ExecutionConfig["engine_version"] = "3"
			item.ExecutionConfig["engine_type"] = "postgresql"
			must(freezeScanTaskDefinition(db, item))
			if scenario == "limit" {
				item.MaxAttempts = 1
			}
			must(db.Create(item).Error)
			must(db.Model(&task).Updates(map[string]any{"last_execution_id": item.ExecutionID, "last_execution_status": "pending"}).Error)
			svc := NewScanExecutionService(db, nil, nil, nil)
			claim := func(owner string) (*execution.TaskExecution, execution.Lease) {
				t.Helper()
				run, lease, err := svc.ClaimNextBoundedExecution(ctx, owner, time.Now(), time.Minute)
				must(err)
				if run == nil || run.ExecutionID != item.ExecutionID || lease == nil {
					t.Fatal("missing claim")
				}
				return run, *lease
			}
			cancel := func() {
				member := int64(7)
				_, err := svc.CancelPGCollection(ctx, 7, item.ExecutionID, ScanCancellationActor{PrincipalID: 3, MembershipID: &member}, func(context.Context, uint) error { return nil })
				must(err)
			}
			first, a := claim("a")
			if !beforeDispatch(first, 1) {
				t.Fatal("missing admission proof")
			}
			switch scenario {
			case "dispatched":
				must(svc.beginScan(ctx, first, a))
			case "no_proof":
				must(db.Model(item).Update("metadata", nil).Error)
			case "cancel_in_flight":
				cancel()
			}
			must(db.Model(item).Update("lease_expires_at", time.Now().UTC().Add(-time.Minute)).Error)
			for _, want := range []int{1, 0} {
				count, err := svc.FailExpiredBoundedExecutions(ctx, time.Now(), 1)
				must(err)
				if count != want {
					t.Fatalf("recovered %d, want %d", count, want)
				}
			}
			stored, err := svc.GetExecution(ctx, item.ExecutionID, 7)
			must(err)
			must(db.First(&task, task.ID).Error)
			if task.LastExecutionStatus == nil || *task.LastExecutionStatus != stored.Status || stored.LeaseToken != nil {
				t.Fatal("summary or ownership mismatch")
			}
			if scenario != "reclaim" && scenario != "cancel_requeued" {
				if stored.Status != "failed" {
					t.Fatal("unsafe replay", stored.Status)
				}
				return
			}
			if stored.Status != "pending" {
				t.Fatal("expected retry")
			}
			if scenario == "cancel_requeued" {
				cancel()
			}
			second, b := claim("b")
			if b.Attempt != 2 || b.Token == a.Token {
				t.Fatal("reused first lease")
			}
			svc.BindBoundedLease(item.ExecutionID, b)
			defer svc.UnbindBoundedLease(b)
			svc.UnbindBoundedLease(a)
			if got, ok := svc.boundedLease(ctx, item.ExecutionID); !ok || got != b {
				t.Fatal("late cleanup removed successor")
			}
			if err := svc.beginScan(ctx, first, a); !errors.Is(err, commonapi.ErrConflict) {
				t.Fatal("stale worker admitted", err)
			}
			if scenario == "cancel_requeued" {
				svc.SetCollectionAuthorizationClient(collectionClientFunc(func(context.Context, uint, execution.MetaCollectionAccessRequest) (*execution.MetaCollectionAccessObservation, error) {
					t.Fatal("cancelled scan reached authorization")
					return nil, nil
				}))
				if err := svc.ExecuteScanRun(execution.ContextWithLease(ctx, b), item.ExecutionID); !errors.Is(err, errScanCancellationRequested) {
					t.Fatal(err)
				}
				row, err := svc.GetExecution(ctx, item.ExecutionID, 7)
				must(err)
				if row.Status != "cancelled" {
					t.Fatal(row.Status)
				}
				return
			}
			must(svc.beginScan(ctx, second, b))
			if svc.beginScan(ctx, second, b) == nil {
				t.Fatal("admitted twice")
			}
			must(svc.completeBoundedExecution(execution.ContextWithLease(ctx, b), second, "success", time.Now(), map[string]any{}))
		})
	}
}
