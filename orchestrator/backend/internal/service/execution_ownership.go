package service

import (
	"context"
	"fmt"
	"time"

	commonapi "github.com/addp/common/api"
	execution "github.com/addp/common/execution"
	"github.com/addp/common/execution/observability"
	"github.com/addp/common/httptrace"
	"github.com/addp/common/models"
	orchmodels "github.com/addp/orchestrator/internal/models"
	"github.com/addp/orchestrator/internal/repository"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A single snapshot avoids empty claim and recovery transactions. It grants
// no ownership: every candidate is still checked under the usual queue locks.
func (s *ExecutionService) queueActivity(ctx context.Context) (pending, running bool, err error) {
	db := s.db.WithContext(ctx)
	queue := db.Model(&execution.TaskExecution{}).Select("1").
		Where("module = ? AND task_type = ? AND execution_boundary = ?",
			execution.ModuleOrchestrator, execution.TaskTypeOrchestration, execution.ExecutionBoundaryBounded).
		Session(&gorm.Session{})
	row := db.Raw("SELECT EXISTS (?), EXISTS (?)",
		queue.Where("status = ?", execution.ExecutionStatusPending),
		queue.Where("status = ? AND lease_expires_at IS NOT NULL", execution.ExecutionStatusRunning)).Row()
	err = row.Scan(&pending, &running)
	return
}

func (s *ExecutionService) ClaimNext(ctx context.Context, owner string, duration time.Duration) (*execution.TaskExecution, *execution.Lease, error) {
	var item *execution.TaskExecution
	var lease *execution.Lease
	var stage *httptrace.ExecutionStage
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		item, lease, err = execution.ClaimNext(ctx, tx, execution.ClaimOptions{Module: execution.ModuleOrchestrator, TaskType: execution.TaskTypeOrchestration, WorkerID: owner, LeaseDuration: duration})
		if err != nil || item == nil {
			return err
		}
		stageCtx, started := startExecutionStage(ctx, item, httptrace.PhaseClaim)
		stage = started
		metadata := stageMetadata(item.Metadata, stage.Reference())
		if stage.Reference() != nil {
			if err := execution.UpdateWithLease(stageCtx, tx, *lease, map[string]interface{}{"metadata": metadata}); err != nil {
				return err
			}
			item.Metadata = metadata
		}
		return execution.AppendBoundedEvent(ctx, tx, *lease, execution.EventInput{Kind: "started"})
	})
	if item != nil {
		endExecutionStage(stage, item.ExecutionID, execution.ExecutionStatusSuccess, err)
	}
	return item, lease, err
}

func (s *ExecutionService) OwnedExecution(ctx context.Context, lease execution.Lease) (*execution.TaskExecution, error) {
	var item execution.TaskExecution
	err := s.db.WithContext(ctx).Where("module = ? AND task_type = ? AND execution_id = ? AND tenant_id = ? AND status = ? AND execution_boundary = ? AND attempt = ? AND lease_token = ? AND lease_owner = ? AND lease_expires_at >= ?",
		execution.ModuleOrchestrator, execution.TaskTypeOrchestration, lease.ExecutionID, lease.TenantID, execution.ExecutionStatusRunning, execution.ExecutionBoundaryBounded, lease.Attempt, lease.Token, lease.Owner, time.Now().UTC()).First(&item).Error
	if err == gorm.ErrRecordNotFound {
		return nil, fmt.Errorf("%w: orchestration lease is no longer current", commonapi.ErrConflict)
	}
	return &item, err
}

func (s *ExecutionService) OwnedPage(ctx context.Context, owner string, after int64, limit int) ([]execution.TaskExecution, error) {
	var items []execution.TaskExecution
	err := s.db.WithContext(ctx).Where("module = ? AND task_type = ? AND status = ? AND lease_owner = ? AND lease_token IS NOT NULL AND lease_expires_at >= ? AND id > ?", execution.ModuleOrchestrator, execution.TaskTypeOrchestration, execution.ExecutionStatusRunning, owner, time.Now().UTC(), after).Order("id ASC").Limit(limit).Find(&items).Error
	return items, err
}

func (s *ExecutionService) UpdateStepResults(ctx context.Context, lease execution.Lease, results orchmodels.StepResults, current string) error {
	return s.updateStepResults(ctx, lease, results, current, nil)
}

func (s *ExecutionService) updateStepResults(ctx context.Context, lease execution.Lease, results orchmodels.StepResults, current string, ref *observability.TraceReference) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		bound := *s
		bound.db = tx
		next := results[current]
		if next.TransferDispatch != nil {
			bound.db = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Session(&gorm.Session{})
		}
		item, err := bound.OwnedExecution(ctx, lease)
		if err != nil {
			return err
		}
		plan, err := readExecutionPlan(item.ExecutionConfig)
		if err != nil {
			return err
		}
		// A concurrent Advance with a stale snapshot must never replace
		// the registered dispatch, even if both callers hold the same lease.
		if next.TransferDispatch != nil {
			saved, err := readStepResults(item.Metadata)
			if err != nil {
				return err
			}
			previous, exists := saved[current]
			if next.Phase == "dispatching" {
				if exists || len(saved)+1 != len(results) {
					return commonapi.ErrConflict
				}
			} else {
				if previous.Status != "running" || previous.TransferDispatch == nil || *previous.TransferDispatch != *next.TransferDispatch ||
					item.CurrentStep == nil || *item.CurrentStep != current {
					return commonapi.ErrConflict
				}
				if next.Phase == "waiting" && (previous.Phase != "dispatching" || extractProviderExecutionID(next.Result) != next.TransferDispatch.ChildID) {
					return commonapi.ErrConflict
				}
			}
		}
		data, err := freezeStepResults(results)
		if err != nil {
			return err
		}
		metadata := item.Metadata
		if metadata == nil {
			metadata = models.JSONMap{}
		}
		metadata["step_results"] = data
		metadata = stageMetadata(metadata, ref)
		progress := planProgress(plan.Steps, results)
		fields := map[string]interface{}{"metadata": metadata, "current_step": current, "progress": progress}
		if err := execution.UpdateWithLease(ctx, tx, lease, fields); err != nil {
			return err
		}
		return execution.AppendBoundedEvent(ctx, tx, lease, execution.EventInput{Kind: "progress", StepID: execution.SafeEventStepID(current), Counters: map[string]int64{"progress": int64(progress)}})
	})
}

func (s *ExecutionService) FinishExecution(ctx context.Context, lease execution.Lease, status, code string) error {
	var stage *httptrace.ExecutionStage
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		bound := *s
		bound.db = tx
		item, err := bound.OwnedExecution(ctx, lease)
		if err != nil {
			return err
		}
		stageCtx, started := startExecutionStage(ctx, item, httptrace.PhaseTerminal)
		stage = started
		return bound.finishExecution(stageCtx, item, lease, status, code, stage.Reference())
	})
	endExecutionStage(stage, lease.ExecutionID, status, err)
	return err
}

// finishExecution is transaction-local; only the caller that owns the outermost
// transaction may end its phase after the state and events have committed.
func (s *ExecutionService) finishExecution(ctx context.Context, item *execution.TaskExecution, lease execution.Lease, status, code string, ref *observability.TraceReference) error {
	fields := map[string]interface{}{"current_step": nil}
	if ref != nil {
		fields["metadata"] = stageMetadata(item.Metadata, ref)
	}
	if status == execution.ExecutionStatusSuccess {
		fields["progress"] = 100
		fields["error_details"] = nil
	} else {
		fields["error_details"] = executionFailureDetails(code)
	}
	return execution.CompleteWithEvent(ctx, s.db, lease, status, fields)
}

// RecoverExpired never requeues a dispatched orchestration. Child execution facts remain intact.
func (s *ExecutionService) RecoverExpired(ctx context.Context, limit int) (int, error) {
	count := 0
	var stages []struct {
		stage       *httptrace.ExecutionStage
		executionID string
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		items, err := execution.FindExpiredForUpdate(ctx, tx, execution.ExpiredOptions{Module: execution.ModuleOrchestrator, TaskType: execution.TaskTypeOrchestration, Limit: limit})
		if err != nil {
			return err
		}
		for _, item := range items {
			lease, err := execution.LeaseFromExecution(item)
			if err != nil {
				return err
			}
			code := "orchestrator.execution.lease_expired"
			results, _ := readStepResults(item.Metadata)
			for _, result := range results {
				if result.Phase == "dispatching" {
					code = "orchestrator.execution.dispatch_uncertain"
				}
			}
			fields := map[string]interface{}{"error_details": executionFailureDetails(code), "current_step": nil}
			stageCtx, stage := startExecutionStage(ctx, &item, httptrace.PhaseTerminal)
			stages = append(stages, struct {
				stage       *httptrace.ExecutionStage
				executionID string
			}{stage, item.ExecutionID})
			if ref := stage.Reference(); ref != nil {
				fields["metadata"] = stageMetadata(item.Metadata, ref)
			}
			if err := execution.FailExpiredWithEvent(stageCtx, tx, lease, fields); err != nil {
				return err
			}
			count++
		}
		return nil
	})
	for _, checkpoint := range stages {
		endExecutionStage(checkpoint.stage, checkpoint.executionID, execution.ExecutionStatusFailed, err)
	}
	return count, err
}

// CreateScheduled atomically consumes a due time and creates its frozen execution.
// System authorization resolution happens before entering this transaction.
func (s *ExecutionService) CreateScheduled(ctx context.Context, expected *orchmodels.Orchestration, now time.Time, actor ExecutionActor) (*execution.TaskExecution, error) {
	var item *execution.TaskExecution
	ctx, stage := httptrace.StartExecutionStage(ctx, httptrace.PhaseEnqueue, 0, nil, nil)
	defer stage.End(httptrace.OutcomeRejected)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var orch orchmodels.Orchestration
		query := tx.Omit("steps", "editor_layout").Where("id = ? AND tenant_id = ? AND enabled = ? AND schedule = ? AND next_run_at = ? AND next_run_at <= ?", expected.ID, expected.TenantID, true, expected.Schedule, expected.NextRunAt, now)
		if err := query.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).First(&orch).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				return nil
			}
			return err
		}
		if expected.AuthorizationSubjectID == nil || orch.AuthorizationSubjectID == nil || expected.AuthorizationDefinitionHash == nil || orch.AuthorizationDefinitionHash == nil || *expected.AuthorizationSubjectID != *orch.AuthorizationSubjectID || *expected.AuthorizationDefinitionHash != *orch.AuthorizationDefinitionHash {
			return fmt.Errorf("scheduled orchestration authorization changed")
		}
		var err error
		if orch.AuthorizationPrincipalID == nil || orch.AuthorizationMembershipID == nil || orch.AuthorizationVersion == nil ||
			*orch.AuthorizationPrincipalID != actor.PrincipalID || *orch.AuthorizationMembershipID != actor.TenantMembershipID || *orch.AuthorizationVersion != actor.AuthorizationVersion {
			return fmt.Errorf("scheduled actor changed")
		}
		if err = repository.LoadProduction(tx, &orch, expected.ReleaseNumber, nil); err != nil {
			return err
		}
		if *orch.AuthorizationDefinitionHash != orch.Production.Release.Digest {
			return execution.ErrReleaseUnavailable
		}
		planned := orch
		if err = ApplyOrchestrationSchedule(&planned, now); err != nil {
			return err
		}
		if planned.NextRunAt == nil || !planned.NextRunAt.After(now) {
			return execution.ErrReleaseUnavailable
		}
		advance := func() error { return tx.Model(&orch).Update("next_run_at", planned.NextRunAt).Error }
		var record orchmodels.BusinessBatch
		if orch.BusinessPeriod != "" {
			due := *orch.NextRunAt
			check := orch
			if err = ApplyOrchestrationSchedule(&check, due.Add(-time.Second)); err != nil || check.NextRunAt == nil || !check.NextRunAt.Equal(due) {
				return execution.ErrReleaseUnavailable
			}
			batch, err := execution.BusinessInterval(orch.BusinessPeriod, orch.BusinessTimezone, due)
			if err != nil {
				return err
			}
			// The root schedule is already locked. A later release can legitimately
			// schedule the same interval at a different minute.
			record = orchmodels.BusinessBatch{TenantID: orch.TenantID, TaskID: orch.ID, Period: batch.Period, StartUnix: batch.Start.Unix(), EndUnix: batch.End.Unix()}
			var count int64
			if err := tx.Model(&record).Where("tenant_id=? AND task_id=? AND period=? AND start_unix=? AND end_unix=?", record.TenantID, record.TaskID, record.Period, record.StartUnix, record.EndUnix).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return advance()
			}
			batch.ID = uuid.NewString()
			orch.Production.Batch = &batch
			record.BatchID, record.ReleaseNumber, record.PlannedAt = batch.ID, orch.ReleaseNumber, batch.PlannedAt
		}
		item, err = createOrchestrationExecution(ctx, tx, &orch, execution.TriggerTypeScheduled, execution.ModuleOrchestrator, nil, actor, stage)
		if err != nil {
			return err
		}
		if record.BatchID != "" {
			record.ExecutionID = item.ExecutionID
			if err := tx.Create(&record).Error; err != nil {
				return err
			}
		}
		return advance()
	})
	if item != nil {
		endExecutionStage(stage, item.ExecutionID, execution.ExecutionStatusSuccess, err)
	}
	if err != nil {
		return nil, err
	}
	return item, nil
}
