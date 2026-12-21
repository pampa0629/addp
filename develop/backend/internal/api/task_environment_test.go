package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	client "github.com/addp/common/client"
	common "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/addp/develop/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func TestTaskEnvironmentCheckSaveRestore(t *testing.T) {
	db := newNotebookHandlerTestDB(t)
	if err := db.AutoMigrate(&models.DevTaskRevision{}); err != nil {
		t.Fatal(err)
	}
	repo := repository.NewDevTaskRepository(db)
	task := models.DevTask{ID: 42, TenantID: 7, Name: "report", DevType: "query", Status: "active", Content: models.DevTaskContent{"query_type": "sql", "query": "SELECT 1"}, ExecutionConfig: models.DevTaskContent{"engine_id": 7}, EditorLayout: map[string]any{}}
	if err := repo.Create(&task); err != nil {
		t.Fatal(err)
	}
	caps := common.JSONString(`{"schema_version":"engine.capabilities/v1","engine_type":"postgresql","engine_family":"tabular","compute":{"query":{"supported":true,"languages":["sql"]}},"storage":{"catalog":{"supported":true}}}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/system/runtime/engine-descriptors" {
			t.Error("unexpected side effect", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var engines []common.EngineRuntimeDescriptor
		for _, id := range []uint{7, 8} {
			engines = append(engines, common.EngineRuntimeDescriptor{ID: id, EngineType: "postgresql", Capabilities: &caps, LifecycleState: common.EngineLifecycleActive, ConnectionStatus: common.EngineConnectionOnline})
		}
		json.NewEncoder(w).Encode(gin.H{"data": engines, "total": 2, "page": 1, "page_size": 100})
	}))
	defer server.Close()
	svc := service.NewDevTaskService(repo, client.NewSystemServiceClient(server.URL, staticDevelopServiceTokens("tenant-token"), server.Client()))
	h := NewDevTaskHandler(svc, nil)
	router := gin.New()
	tenant := uint(7)
	router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, tenant, 9); c.Next() })
	router.GET("/:id/environment-bindings", h.GetTaskEnvironment)
	router.PUT("/:id/environment-bindings", h.SaveTaskEnvironment)
	router.POST("/:id/environment-binding-checks", h.CheckTaskEnvironment)
	request := func(method, body string, status int) models.TaskEnvironment {
		t.Helper()
		path := "/42/environment-bindings"
		if method == "POST" {
			path = "/42/environment-binding-checks"
		}
		out := httptest.NewRecorder()
		router.ServeHTTP(out, httptest.NewRequest(method, path, bytes.NewBufferString(body)))
		if out.Code != status {
			t.Fatalf("%s status %d, expected %d %s", method, out.Code, status, out.Body.String())
		}
		var result models.TaskEnvironment
		if err := json.Unmarshal(out.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	const body = `{"version":1,"bindings":[{"role":"engine","field":"engine_id","development":{"engine_id":7},"production":{"engine_id":8}}]}`
	tenant = 8
	request("GET", "", 404)
	request("PUT", body, 404)
	tenant = 7
	request("PUT", `{"version":1}`, 400)
	request("PUT", `{"version":1,"bindings":[],"tenant_id":8}`, 400)
	if v := request("POST", body, 200); v.Version != 1 || len(v.Slots) != 1 || v.Slots[0].Production.EngineID != 8 {
		t.Fatal(v)
	}
	if v := request("GET", "", 200); v.Version != 1 || v.Slots[0].Production.EngineID != 7 {
		t.Fatal("check caused a write", v)
	}
	if v := request("PUT", body, 200); v.Version != 2 {
		t.Fatal(v)
	}
	request("PUT", body, 409)
	if _, err := svc.SubmitRevision(t.Context(), 7, 42, 9, models.SubmitTaskRevision{Version: 2, Message: "production mapping"}); err != nil {
		t.Fatal(err)
	}
	request("PUT", `{"version":3,"bindings":[]}`, 200)
	if v := request("GET", "", 200); v.Version != 4 || v.Slots[0].Production.EngineID != 7 {
		t.Fatal(v)
	}
	if _, err := svc.RestoreRevision(t.Context(), "", 7, 42, 9, 1, 4); err != nil {
		t.Fatal(err)
	}
	if v := request("GET", "", 200); v.Version != 5 || v.Slots[0].Production.EngineID != 8 || v.Slots[0].Development.EngineID != 7 {
		t.Fatal(v)
	}
}
