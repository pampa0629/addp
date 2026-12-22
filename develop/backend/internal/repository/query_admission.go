package repository

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/execution"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type QueryAdmission func(context.Context, *execution.TaskExecution) (*time.Time, error)

// SetQueryAdmission is called once during worker construction.
func (r *ExecutionRepository) SetQueryAdmission(check QueryAdmission) { r.queryAdmission = check }

func (r *ExecutionRepository) admit(ctx context.Context, item *execution.TaskExecution) (*time.Time, error) {
	if item.TaskType != execution.TaskTypeQuery || item.Source != execution.ModuleDevelop || item.ParentExecutionID != nil || item.ExecutionConfig["federated_query_binding"] != nil {
		return nil, nil
	}
	if r.queryAdmission == nil {
		if item.ExecutionAuthorizationID != nil || item.ExecutionConfig["content"] != nil {
			return nil, fmt.Errorf("Develop query admission unavailable")
		}
		return nil, nil
	}
	return r.queryAdmission(ctx, item)
}

// Release the candidate lock before contacting System. Advance past temporary
// errors for one queue pass so a single unavailable engine cannot starve others.
func (r *ExecutionRepository) nextQuery(ctx context.Context, excluded []uint) (*execution.TaskExecution, *time.Time, bool, error) {
	r.cursorMu.Lock()
	id, created := r.afterID, r.afterTime
	r.cursorMu.Unlock()
	var item execution.TaskExecution
	var found bool
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		q, err := excludeQueryEngines(tx, excluded)
		if err != nil {
			return err
		}
		q = q.Where("module=? AND task_type=? AND execution_boundary=? AND status=?", execution.ModuleDevelop, execution.TaskTypeQuery, execution.ExecutionBoundaryBounded, execution.ExecutionStatusPending)
		if id != 0 {
			q = q.Where("(created_at>? OR (created_at=? AND id>?))", created, created, id)
		}
		found, err = database.LockFirstQueued(q, database.QueueOrder[int64, time.Time]{Key: "id", Position: "created_at"}, &item)
		return err
	})
	if err != nil {
		return nil, nil, false, err
	}
	if !found {
		r.cursorMu.Lock()
		r.afterID = 0
		r.cursorMu.Unlock()
		return nil, nil, false, nil
	}
	deadline, err := r.admit(ctx, &item)
	if errors.Is(err, client.ErrDevelopQueryDenied) {
		return &item, nil, true, nil
	}
	if err != nil {
		r.cursorMu.Lock()
		r.afterID, r.afterTime = item.ID, item.CreatedAt
		r.cursorMu.Unlock()
		return nil, nil, false, err
	}
	return &item, deadline, false, nil
}

func claimAdmittedQuery(ctx context.Context, tx *gorm.DB, options execution.ClaimOptions, candidate *execution.TaskExecution, deadline *time.Time, rejected bool) (*execution.TaskExecution, *execution.Lease, error) {
	var current execution.TaskExecution
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND status=?", candidate.ID, execution.ExecutionStatusPending).Take(&current).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && !reflect.DeepEqual(candidate, &current) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	id := execution.PendingIdentity{ExecutionID: current.ExecutionID, TenantID: current.TenantID, Module: current.Module, TaskType: current.TaskType, Source: current.Source}
	if rejected {
		err := execution.FailPending(ctx, tx, id, map[string]any{"error_details": models.JSONMap{"code": "develop.query.authorization_denied", "message": "Develop query authorization denied"}})
		return nil, nil, err
	}
	return execution.ClaimPending(ctx, tx, id, options, deadline)
}
