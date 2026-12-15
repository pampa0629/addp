package repository

import (
	"context"
	"errors"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/develop/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrReleaseConflict = errors.New("production release changed or unavailable")

func releaseRows(db *gorm.DB, tenant, id uint) *gorm.DB {
	return db.Model(&models.TaskRelease{}).Where("tenant_id = ? AND task_id = ?", tenant, id)
}

// Release operations must not deserialize a potentially large or unparseable draft.
func (r *DevTaskRepository) ReleaseIdentity(ctx context.Context, tenant, id uint) (*models.DevTask, error) {
	var task models.DevTask
	err := r.db.WithContext(ctx).Select("id", "tenant_id", "name", "dev_type", "status").
		Where("tenant_id = ? AND id = ? AND dev_type IN ?", tenant, id, []string{"query", "workflow"}).Take(&task).Error
	return &task, err
}

func (r *DevTaskRepository) CurrentRelease(ctx context.Context, tenant, id uint) (models.TaskRelease, error) {
	var head models.TaskRelease
	if _, err := r.ReleaseIdentity(ctx, tenant, id); err != nil {
		return head, err
	}
	err := releaseRows(r.db.WithContext(ctx), tenant, id).Order("number DESC").Limit(1).Find(&head).Error
	return head, err
}

func (r *DevTaskRepository) Releases(ctx context.Context, tenant, id uint, before int64) (*models.TaskReleaseList, error) {
	if _, err := r.ReleaseIdentity(ctx, tenant, id); err != nil {
		return nil, err
	}
	out := &models.TaskReleaseList{Data: []models.TaskRelease{}}
	q := releaseRows(r.db.WithContext(ctx), tenant, id)
	if before > 0 {
		q = q.Where("number < ?", before)
	}
	if err := q.Order("number DESC").Limit(20).Find(&out.Data).Error; err != nil {
		return nil, err
	}
	if before == 0 && len(out.Data) > 0 {
		out.Head = out.Data[0].Number
	}
	return out, nil
}

func (r *DevTaskRepository) Release(ctx context.Context, tenant, id uint, number int64) (*models.TaskRelease, error) {
	var row models.TaskRelease
	err := releaseRows(r.db.WithContext(ctx), tenant, id).Where("number = ?", number).Take(&row).Error
	return &row, err
}

// The task row also serializes the first release, when no release row exists.
// Use current locking reads on MySQL even under REPEATABLE READ.
func lockRelease(tx *gorm.DB, tenant, id uint, requireActive bool) (models.TaskRelease, error) {
	var head models.TaskRelease
	var task models.DevTask
	lock := clause.Locking{Strength: "UPDATE"}
	if err := tx.Clauses(lock).Select("id", "dev_type", "status").Where("tenant_id = ? AND id = ?", tenant, id).Take(&task).Error; err != nil {
		return head, err
	}
	if requireActive && task.Status != "active" {
		return head, ErrReleaseConflict
	}
	if task.DevType != "query" && task.DevType != "workflow" {
		return head, nil
	}
	err := releaseRows(tx, tenant, id).Clauses(lock).Order("number DESC").Limit(1).Find(&head).Error
	return head, err
}

func (r *DevTaskRepository) AppendRelease(ctx context.Context, row *models.TaskRelease, expected int64) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		head, err := lockRelease(tx, row.TenantID, row.TaskID, row.Action != "offline")
		if err != nil {
			return err
		}
		if head.Number != expected {
			return ErrReleaseConflict
		}
		if row.Action == "offline" {
			if head.Number == 0 || head.Action == "offline" {
				return ErrReleaseConflict
			}
			row.RevisionNumber, row.ContentHash, row.PlanHash, row.TestExecutionID = head.RevisionNumber, head.ContentHash, head.PlanHash, head.TestExecutionID
		}
		row.Number = expected + 1
		row.CreatedAt = time.Now().UTC()
		var task models.DevTask
		if err := tx.Select("dev_type").Where("tenant_id=? AND id=?", row.TenantID, row.TaskID).Take(&task).Error; err != nil {
			return err
		}
		ref := execution.ReleaseRef{ManualOnly: row.ManualOnly, Module: "develop", TaskType: task.DevType, TaskID: row.TaskID, Number: row.Number, Revision: row.RevisionNumber, Digest: row.PlanHash}
		if err := execution.ChangeProduction(tx, row.TenantID, ref, row.Action == "offline", nil, nil); err != nil {
			if errors.Is(err, execution.ErrReleaseUnavailable) {
				return ErrReleaseConflict
			}
			return err
		}
		return tx.Create(row).Error
	})
}

func requireOnline(tx *gorm.DB, release *models.TaskRelease) error {
	if release == nil {
		return nil
	}
	head, err := lockRelease(tx, release.TenantID, release.TaskID, true)
	if err != nil {
		return err
	}
	if head.Number == 0 || head.Action == "offline" || head.Number != release.Number || head.PlanHash != release.PlanHash {
		return ErrReleaseConflict
	}
	return nil
}

func (r *DevTaskRepository) EnqueueRelease(ctx context.Context, release *models.TaskRelease, enqueue func(*execution.TaskExecutionRepository) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := requireOnline(tx, release); err != nil {
			return err
		}
		return enqueue(execution.NewTaskExecutionRepository(tx))
	})
}
