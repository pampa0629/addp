package repository

import (
	"errors"
	"testing"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/develop/backend/internal/models"
	"gorm.io/gorm"
)

func TestTaskRevisionStorage(t *testing.T) {
	db := newQueryExecutionTestDB(t)
	if err := db.AutoMigrate(&models.DevTaskRevision{}, &models.TaskRelease{}); err != nil {
		t.Fatal(err)
	}
	checkRevisionStorage(t, db)
}

func checkRevisionStorage(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := ensureTestReleaseStore(db); err != nil {
		t.Fatal(err)
	}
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
	task.ProductionBindings = []models.TaskBinding{{Role: "target", Node: "a", Field: "target_resource", Development: models.EnvironmentResource{Locator: "addp://engine/7/path/public?type=schema", Name: "test"}, Production: models.EnvironmentResource{Locator: "addp://engine/8/path/geo?type=schema", Name: "正式"}}}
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
	second, err := r.Revision(ctx, 7, task.ID, 2)
	if err != nil || len(second.Draft.ProductionBindings) != 1 || second.Draft.ProductionBindings[0].Production.Name != "正式" {
		t.Fatalf("stored production bindings: %v %v", second, err)
	}
	old, err := r.Revision(ctx, 7, task.ID, 1)
	if err != nil || len(old.Draft.ProductionBindings) != 0 || old.ContentHash != first.ContentHash || old.Draft.Content["workflow_definition"] == nil || old.Draft.EditorLayout["nodes"] == nil || old.Draft.Timeout != 300 {
		t.Fatalf("historical revision: %v %v", old, err)
	}
	env := *task
	env.Content = models.DevTaskContent{"query": "must not replace the workflow"}
	env.Timeout = 900
	env.ProductionBindings = nil
	if err := r.UpdateEnvironment(ctx, &env); err != nil {
		t.Fatal(err)
	}
	if err := r.UpdateEnvironment(ctx, task); !errors.Is(err, ErrDevTaskConcurrentUpdate) {
		t.Fatalf("stale environment update: %v", err)
	}
	stored, err := r.FindByID(task.ID, 7)
	if err != nil || stored.Timeout != 40 || stored.Content["workflow_definition"] == nil || len(stored.ProductionBindings) != 0 || stored.Version != 5 {
		t.Fatalf("configuration-only write changed draft: %#v %v", stored, err)
	}
	if _, err := r.Revision(ctx, 8, task.ID, 1); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("other tenant: %v", err)
	}

	// Exercise the same publication guard on SQLite, PostgreSQL and MySQL.
	release := models.TaskRelease{TenantID: 7, TaskID: task.ID, RevisionNumber: 1, Action: "publish", PlanHash: first.ContentHash, ContentHash: first.ContentHash, ActorID: 8, Message: "release"}
	if err := r.AppendRelease(ctx, &release, 0); err != nil || release.Number != 1 {
		t.Fatal(release, err)
	}
	if err := r.AppendRelease(ctx, &release, 0); !errors.Is(err, ErrReleaseConflict) {
		t.Fatalf("stale publish %v", err)
	}
	state := func(filter string, want int64) {
		t.Helper()
		rows, total, err := r.List(&models.ListDevTasksRequest{Page: 1, PageSize: 1, Production: filter, Keyword: "revision-fixture"}, 7)
		if err != nil || total != want || int64(len(rows)) != want {
			t.Fatalf("production %s %v %d", filter, err, total)
		}
		if want == 1 && (rows[0].Production == nil || rows[0].Production.State != filter || filter == "online" && (!rows[0].Production.Changed || rows[0].Production.Revision != 1)) {
			t.Fatalf("wrong production summary: %#v", rows[0].Production)
		}
	}
	state("online", 1)
	state("offline", 0)
	state("unpublished", 0)
	if err := r.Delete(task.ID, 7); !errors.Is(err, ErrReleaseConflict) {
		t.Fatalf("deleted online task %v", err)
	}
	if _, err := r.Release(ctx, 8, task.ID, 1); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("other tenant saw release", err)
	}
	calls := 0
	queue := func(*execution.TaskExecutionRepository) error { calls++; return nil }
	if err := r.EnqueueRelease(ctx, &release, queue); err != nil {
		t.Fatal(err)
	}
	offline := models.TaskRelease{TenantID: 7, TaskID: task.ID, Action: "offline", ActorID: 9, Message: "stop"}
	if err := r.AppendRelease(ctx, &offline, 1); err != nil {
		t.Fatal(err)
	}
	if err := r.EnqueueRelease(ctx, &release, queue); !errors.Is(err, ErrReleaseConflict) || calls != 1 {
		t.Fatalf("late admission %d %v", calls, err)
	}
	state("offline", 1)
	state("online", 0)
	list, err := r.Releases(ctx, 7, task.ID, 0)
	if err != nil || list.Head != 2 || len(list.Data) != 2 || list.Data[1].Action != "publish" || list.Data[0].ContentHash != first.ContentHash || list.Data[0].ActorID != 9 {
		t.Fatal(list, err)
	}
	if err := r.Delete(task.ID, 7); err != nil {
		t.Fatal(err)
	}
	if err := r.EnqueueRelease(ctx, &release, queue); !errors.Is(err, gorm.ErrRecordNotFound) || calls != 1 {
		t.Fatal("deleted task queued", err)
	}
}

func ensureTestReleaseStore(db *gorm.DB) error {
	if db.Dialector.Name() == "mysql" {
		return nil
	}
	return execution.EnsureReleaseStore(db)
}
