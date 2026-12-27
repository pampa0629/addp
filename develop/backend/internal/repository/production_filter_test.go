package repository

import (
	"strings"
	"testing"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/develop/backend/internal/models"
)

func TestChangedProductionFilterCountsBeforePaging(t *testing.T) {
	db := newQueryExecutionTestDB(t)
	if err := db.AutoMigrate(&models.TaskRelease{}); err != nil {
		t.Fatal(err)
	}
	if err := execution.EnsureReleaseStore(db); err != nil {
		t.Fatal(err)
	}

	repo := NewDevTaskRepository(db)
	create := func(name, action string, changed bool) *models.DevTask {
		t.Helper()
		task := &models.DevTask{
			TenantID: 7, Name: name, DevType: "workflow", Status: "active", Timeout: 60,
			Content:         models.DevTaskContent{"workflow_definition": map[string]any{"tasks": []any{map[string]any{"id": name}}}},
			ExecutionConfig: models.DevTaskContent{"engine_id": 7}, EditorLayout: map[string]any{},
		}
		if err := repo.Create(task); err != nil {
			t.Fatal(err)
		}
		if action == "unpublished" {
			return task
		}
		_, digest, err := draftSnapshot(task)
		if err != nil {
			t.Fatal(err)
		}
		if changed {
			digest = strings.Repeat("f", 64)
		}
		releaseAction := "publish"
		if action == "offline" {
			releaseAction = "offline"
		}
		if err := db.Create(&models.TaskRelease{
			TenantID: task.TenantID, TaskID: task.ID, Number: 1, Action: releaseAction,
			RevisionNumber: 1, ContentHash: digest, PlanHash: digest, Message: "fixture", ActorID: 8,
			CreatedAt: time.Now().UTC(),
		}).Error; err != nil {
			t.Fatal(err)
		}
		return task
	}

	changedA := create("changed-a", "online", true)
	changedB := create("changed-b", "online", true)
	create("aligned", "online", false)
	create("offline", "offline", true)
	create("unpublished", "unpublished", true)

	list := func(page, pageSize int, production string) ([]models.DevTask, int64) {
		t.Helper()
		rows, total, err := repo.List(&models.ListDevTasksRequest{
			Page: page, PageSize: pageSize, Production: production,
		}, 7)
		if err != nil {
			t.Fatal(err)
		}
		return rows, total
	}

	page1, total := list(1, 1, "changed")
	if total != 2 || len(page1) != 1 {
		t.Fatalf("changed page 1 = %d/%d, want 1 row of 2", len(page1), total)
	}
	page2, total := list(2, 1, "changed")
	if total != 2 || len(page2) != 1 || page1[0].ID == page2[0].ID {
		t.Fatalf("changed page 2 = %#v/%d, want the second changed task", page2, total)
	}
	page3, total := list(3, 1, "changed")
	if total != 2 || len(page3) != 0 {
		t.Fatalf("changed page 3 = %d/%d, want empty page with total 2", len(page3), total)
	}
	if page1[0].ID != changedB.ID && page2[0].ID != changedA.ID {
		t.Fatalf("changed rows = %d, %d, want both changed tasks", page1[0].ID, page2[0].ID)
	}

	if rows, total := list(1, 10, "online"); total != 3 || len(rows) != 3 {
		t.Fatalf("online = %d/%d, want changed and aligned tasks", len(rows), total)
	}
	if rows, total := list(1, 10, "offline"); total != 1 || len(rows) != 1 || rows[0].Production.State != "offline" {
		t.Fatalf("offline = %#v/%d", rows, total)
	}
	if rows, total := list(1, 10, "unpublished"); total != 1 || len(rows) != 1 || rows[0].Production.State != "unpublished" {
		t.Fatalf("unpublished = %#v/%d", rows, total)
	}
}
