package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/addp/develop/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func TestTaskRevisionLifecycle(t *testing.T) {
	db := newNotebookHandlerTestDB(t)
	if err := db.AutoMigrate(&models.DevTaskRevision{}, &models.TaskRelease{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewDevTaskRepository(db)
	task := models.DevTask{ID: 42, TenantID: 7, Name: "draft", DevType: "query", Content: models.DevTaskContent{"query_type": "sql", "query": "SELECT 1"}, ExecutionConfig: models.DevTaskContent{"engine_id": 8}, EditorLayout: map[string]any{}, Timeout: 30, Status: "active"}
	if err := repo.Create(&task); err != nil {
		t.Fatal(err)
	}
	h := NewDevTaskHandler(service.NewDevTaskService(repo, nil), nil)
	router := gin.New()
	tenant := uint(7)
	router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, tenant, 9); c.Next() })
	router.POST("/:id/revisions", h.SubmitRevision)
	router.GET("/:id/revisions", h.ListRevisions)
	router.GET("/:id/revisions/:number", h.GetRevision)
	router.POST("/:id/revisions/:number/restore", h.RestoreRevision)
	router.PUT("/:id", h.UpdateDevTask)
	request := func(method, path, body string, status int) map[string]any {
		t.Helper()
		out := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/42"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(out, req)
		if out.Code != status {
			t.Fatalf("%s %s got %d want %d: %s", method, path, out.Code, status, out.Body)
		}
		var data map[string]any
		if err := json.Unmarshal(out.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	request("POST", "/revisions", `{"message":"no version"}`, 400)
	request("POST", "/revisions", `{"version":1,"message":"   "}`, 400)
	request("POST", "/revisions", `{"version":1,"message":"forged","submitted_by":11}`, 400)
	v1 := request("POST", "/revisions", `{"version":1,"message":" first "}`, 200)
	if v1["revision_number"] != float64(1) || v1["version"] != float64(2) || v1["submitted_by"] != float64(9) || v1["message"] != "first" {
		t.Fatalf("v1: %#v", v1)
	}
	request("POST", "/revisions", `{"version":1,"message":"stale"}`, 409)
	request("POST", "/revisions", `{"version":2,"message":"unchanged"}`, 409)
	request("PUT", "", `{"version":1,"name":"lost"}`, 409)
	request("PUT", "", `{"version":2,"name":"new name","timeout":60,"content":{"query_type":"sql","query":"SELECT 2"},"execution_config":{"engine_id":11}}`, 200)
	request("POST", "/revisions", `{"version":3,"message":"second"}`, 200)
	list := request("GET", "/revisions?page_size=1", "", 200)
	if list["total"] != float64(2) || list["total_pages"] != float64(2) || len(list["data"].([]any)) != 1 || list["data"].([]any)[0].(map[string]any)["revision_number"] != float64(2) {
		t.Fatal(list)
	}
	tenant = 8
	request("GET", "/revisions", "", 404)
	request("GET", "/revisions/1", "", 404)
	request("POST", "/revisions/1/restore", `{"version":4}`, 404)
	request("POST", "/revisions", `{"version":4,"message":"foreign"}`, 404)
	tenant = 7
	request("POST", "/revisions/1/restore", `{"version":3}`, 409)
	request("POST", "/revisions/3/restore", `{"version":4}`, 404)
	restored := request("POST", "/revisions/1/restore", `{"version":4}`, 200)
	if restored["name"] != "new name" || restored["timeout"] != float64(30) || restored["content"].(map[string]any)["query"] != "SELECT 1" || restored["execution_config"].(map[string]any)["engine_id"] != float64(8) || restored["version"] != float64(5) {
		t.Fatal(restored)
	}
	old := request("GET", "/revisions/2", "", 200)
	if old["draft"].(map[string]any)["content"].(map[string]any)["query"] != "SELECT 2" {
		t.Fatal(old)
	}
	if err := repo.Delete(42, 7); err != nil {
		t.Fatal(err)
	}
	request("GET", "/revisions/1", "", 404)
	request("POST", "/revisions/1/restore", `{"version":5}`, 404)
}
