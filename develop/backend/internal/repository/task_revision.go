package repository

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/addp/develop/backend/internal/models"
	"gorm.io/gorm"
)

var ErrUnchangedTask = errors.New("draft matches most recent revision")

func (r *DevTaskRepository) SubmitRevision(ctx context.Context, tenant, id, user uint, req models.SubmitTaskRevision) (*models.TaskRevisionResult, error) {
	var result models.TaskRevisionResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Claim this exact saved draft before assigning the next task-local number.
		update := tx.Model(&models.DevTask{}).Where("tenant_id = ? AND id = ? AND version = ? AND dev_type IN ?", tenant, id, req.Version, []string{"query", "workflow"}).UpdateColumn("version", gorm.Expr("version + 1"))
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected != 1 {
			var existing models.DevTask
			if err := tx.Select("id").Where("tenant_id = ? AND id = ? AND dev_type IN ?", tenant, id, []string{"query", "workflow"}).First(&existing).Error; err != nil {
				return err
			}
			return ErrDevTaskConcurrentUpdate
		}
		task, err := NewDevTaskRepository(tx).FindByID(id, tenant)
		if err != nil {
			return err
		}
		data, digest, err := draftSnapshot(task)
		if err != nil {
			return err
		}
		var previous models.DevTaskRevision
		last := tx.Select("revision_number", "content_hash").Where("tenant_id = ? AND task_id = ?", tenant, id).Order("revision_number DESC").Limit(1).Find(&previous)
		if last.Error != nil {
			return last.Error
		}
		if previous.ContentHash == digest {
			return ErrUnchangedTask
		}
		result.Version = task.Version
		result.TaskRevisionInfo = models.TaskRevisionInfo{RevisionNumber: previous.RevisionNumber + 1, ContentHash: digest, SubmittedBy: user, SubmittedAt: time.Now().UTC(), Message: req.Message}
		return tx.Create(&models.DevTaskRevision{TenantID: tenant, TaskID: id, TaskRevisionInfo: result.TaskRevisionInfo, Snapshot: string(data)}).Error
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (r *DevTaskRepository) ListRevisions(ctx context.Context, tenant, id uint, page, size int) (*models.TaskRevisionList, error) {
	db := r.db.WithContext(ctx)
	var task models.DevTask
	if err := db.Select("id").Where("tenant_id = ? AND id = ? AND dev_type IN ?", tenant, id, []string{"query", "workflow"}).First(&task).Error; err != nil {
		return nil, err
	}
	list := models.TaskRevisionList{Page: page, PageSize: size}
	q := db.Model(&models.DevTaskRevision{}).Where("tenant_id = ? AND task_id = ?", tenant, id)
	if err := q.Count(&list.Total).Error; err != nil {
		return nil, err
	}
	list.TotalPages = int((list.Total + int64(size) - 1) / int64(size))
	if err := q.Select("revision_number", "content_hash", "message", "submitted_at", "submitted_by").Order("revision_number DESC").Offset((page - 1) * size).Limit(size).Find(&list.Data).Error; err != nil {
		return nil, err
	}
	return &list, nil
}

func (r *DevTaskRepository) Revision(ctx context.Context, tenant, id uint, number int64) (*models.TaskRevisionDetail, error) {
	db := r.db.WithContext(ctx)
	var rev models.DevTaskRevision
	parent := db.Model(&models.DevTask{}).Select("id").Where("tenant_id = ? AND id = ? AND dev_type IN ?", tenant, id, []string{"query", "workflow"})
	if err := db.Where("tenant_id = ? AND task_id IN (?) AND revision_number = ?", tenant, parent, number).Take(&rev).Error; err != nil {
		return nil, err
	}
	data := []byte(rev.Snapshot)
	if fmt.Sprintf("%x", sha256.Sum256(data)) != rev.ContentHash {
		return nil, errors.New("task revision digest mismatch")
	}
	detail := &models.TaskRevisionDetail{TaskRevisionInfo: rev.TaskRevisionInfo}
	if err := json.Unmarshal(data, &detail.Draft); err != nil {
		return nil, err
	}
	return detail, nil
}

func draftSnapshot(task *models.DevTask) ([]byte, string, error) {
	draft := models.TaskDraft{ProductionBindings: task.ProductionBindings, DevType: task.DevType, Content: task.Content, ExecutionConfig: task.ExecutionConfig, EditorLayout: task.EditorLayout, Timeout: task.Timeout}
	data, err := json.Marshal(draft)
	return data, fmt.Sprintf("%x", sha256.Sum256(data)), err
}
