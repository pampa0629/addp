package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/addp/develop/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func TestListDevTasksAcceptsChangedProductionFilter(t *testing.T) {
	db := newNotebookHandlerTestDB(t)
	if err := db.AutoMigrate(&models.TaskRelease{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewDevTaskRepository(db)
	task := &models.DevTask{
		TenantID: 7, Name: "changed", DevType: "query", Status: "active", Timeout: 60,
		Content: models.DevTaskContent{"query": "SELECT 1"}, ExecutionConfig: models.DevTaskContent{"engine_id": 7}, EditorLayout: map[string]any{},
	}
	if err := repo.Create(task); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&models.TaskRelease{
		TenantID: task.TenantID, TaskID: task.ID, Number: 1, Action: "publish", RevisionNumber: 1,
		ContentHash: "old-draft-hash", PlanHash: "old-draft-hash", Message: "fixture", ActorID: 8,
		CreatedAt: time.Now().UTC(),
	}).Error; err != nil {
		t.Fatal(err)
	}

	handler := NewDevTaskHandler(service.NewDevTaskService(repo, nil), nil)
	router := gin.New()
	router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, 7, 3); c.Next() })
	router.GET("/task-definitions", handler.ListDevTasks)

	request := httptest.NewRequest(http.MethodGet, "/task-definitions?production=changed&page=1&page_size=1", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("changed status = %d, body = %s", response.Code, response.Body.String())
	}
	var body models.ListDevTasksResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 1 || len(body.Items) != 1 || body.Items[0].Production == nil || body.Items[0].Production.State != "online" || !body.Items[0].Production.Changed {
		t.Fatalf("changed response = %#v", body)
	}

	request = httptest.NewRequest(http.MethodGet, "/task-definitions?production=not-a-state", nil)
	response = httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("invalid production status = %d, body = %s", response.Code, response.Body.String())
	}
}
