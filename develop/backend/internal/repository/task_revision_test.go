package repository

import (
	"errors"
	"testing"
	"time"

	"github.com/addp/develop/backend/internal/models"
	"gorm.io/gorm"
)

func TestTaskRevisionStorage(t *testing.T) {
	db := newQueryExecutionTestDB(t)
	if err := db.AutoMigrate(&models.DevTaskRevision{}); err != nil {
		t.Fatal(err)
	}
	checkRevisionStorage(t, db)
}

func checkRevisionStorage(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := t.Context()
	r := NewDevTaskRepository(db)
	node := map[string]any{"id": "a", "operator": "load", "params": map[string]any{"layer": "山地"}, "depends_on": []any{}}
	task := &models.DevTask{
		TenantID: 7, Name: "revision-fixture", DevType: "workflow", Status: "active", Timeout: 300,
		Content:         models.DevTaskContent{"workflow_definition": map[string]any{"tasks": []any{node}}},
		EditorLayout:    map[string]any{"nodes": map[string]any{"a": map[string]any{"x": 2}}},
		ExecutionConfig: models.DevTaskContent{"engine_id": 7},
	}
	if err := r.Create(task); err != nil {
		t.Fatal(err)
	}
	stale := *task
	first, err := r.SubmitRevision(ctx, 7, task.ID, 8, models.SubmitTaskRevision{Version: 1, Message: "初版"})
	if err != nil || first.Version != 2 || first.RevisionNumber != 1 {
		t.Fatalf("first submission %v %v", first, err)
	}
	if err := r.Update(&stale); !errors.Is(err, ErrDevTaskConcurrentUpdate) {
		t.Fatalf("stale edit: %v", err)
	}
	if _, err := r.SubmitRevision(ctx, 7, task.ID, 8, models.SubmitTaskRevision{Version: 2, Message: "same"}); !errors.Is(err, ErrUnchangedTask) {
		t.Fatalf("duplicate: %v", err)
	}
	task, err = r.FindByID(task.ID, 7)
	if err != nil || task.Version != 2 {
		t.Fatalf("duplicate must roll back: %v %v", task, err)
	}
	if err := r.UpdateLastExecution(task.ID, 7, "production-id", "success", time.Now()); err != nil {
		t.Fatal(err)
	}
	task.Timeout = 40
	if err := r.Update(task); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SubmitRevision(ctx, 7, task.ID, 8, models.SubmitTaskRevision{Version: 3, Message: "timeout"}); err != nil {
		t.Fatal(err)
	}
	task, err = r.FindByID(task.ID, 7)
	if err != nil || task.LastExecutionID == nil || *task.LastExecutionID != "production-id" || task.Version != 4 {
		t.Fatalf("latest execution overwritten: %v %v", task, err)
	}
	old, err := r.Revision(ctx, 7, task.ID, 1)
	if err != nil || old.ContentHash != first.ContentHash || old.Draft.Content["workflow_definition"] == nil || old.Draft.EditorLayout["nodes"] == nil || old.Draft.Timeout != 300 {
		t.Fatalf("historical revision: %v %v", old, err)
	}
	if _, err := r.Revision(ctx, 8, task.ID, 1); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("other tenant: %v", err)
	}
}
