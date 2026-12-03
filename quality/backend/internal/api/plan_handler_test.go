package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	commonClient "github.com/addp/common/client"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/quality/internal/models"
	"github.com/addp/quality/internal/repository"
	"github.com/addp/quality/internal/service"
	qualitytest "github.com/addp/quality/internal/testsupport"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestPlanListUsesTenantAndNormalizesPage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newPlanHandlerTestDB(t)
	createPlanHandlerTask(t, db, models.QualityPlan{TenantID: 7, Name: "tenant-7", Code: "orders", Version: 1, TableBindings: []byte("[]"), Rules: []byte("{}"), CreatedBy: 1})
	createPlanHandlerTask(t, db, models.QualityPlan{TenantID: 8, Name: "tenant-8", Code: "orders", Version: 1, TableBindings: []byte("[]"), Rules: []byte("{}"), CreatedBy: 1})
	handler := NewPlanHandler(service.NewPlanService(repository.NewPlanRepository(db), time.Minute))
	router := gin.New()
	router.GET("/plans", withIssueHandlerAuth(7, 11), handler.List)

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/plans?page=0&page_size=999", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body=%s", response.Code, http.StatusOK, response.Body.String())
	}
	var body qualityPlanListResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Total != 1 || len(body.Data) != 1 || body.Data[0].TenantID != 7 || body.Data[0].Name != "tenant-7" {
		t.Fatalf("tenant-scoped response = %#v", body)
	}
	if body.Page != 1 || body.PageSize != 100 || body.TotalPages != 1 {
		t.Fatalf("normalized pagination = %#v", body)
	}
}

func TestPlanGetAndRunRejectInvalidIDAndCrossTenant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newPlanHandlerTestDB(t)
	task := createPlanHandlerTask(t, db, models.QualityPlan{TenantID: 7, Name: "tenant-7", Code: "orders", Version: 1, TableBindings: []byte("[]"), Rules: []byte("{}"), CreatedBy: 1})
	handler := NewPlanHandler(service.NewPlanService(repository.NewPlanRepository(db), time.Minute))

	getRouter := gin.New()
	getRouter.GET("/plans/:id", withIssueHandlerAuth(8, 22), handler.Get)
	crossTenantResponse := httptest.NewRecorder()
	getRouter.ServeHTTP(crossTenantResponse, httptest.NewRequest(http.MethodGet, "/plans/"+strconv.FormatInt(task.ID, 10), nil))
	if crossTenantResponse.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant status = %d, want %d, body=%s", crossTenantResponse.Code, http.StatusNotFound, crossTenantResponse.Body.String())
	}

	runRouter := gin.New()
	runRouter.POST("/plans/:id/run", withIssueHandlerAuth(7, 11), handler.Run)
	runResponse := httptest.NewRecorder()
	runRouter.ServeHTTP(runResponse, httptest.NewRequest(http.MethodPost, "/plans/not-an-id/run", nil))
	if runResponse.Code != http.StatusBadRequest {
		t.Fatalf("run invalid id status = %d, want %d, body=%s", runResponse.Code, http.StatusBadRequest, runResponse.Body.String())
	}
}

func TestPlanRunReportsSystemAuthorizationDenial(t *testing.T) {
	for _, tc := range []struct {
		name         string
		systemStatus int
		status       int
		code         string
	}{
		{"missing data read permission", http.StatusForbidden, http.StatusForbidden, "permission_denied"},
		{"System unavailable", http.StatusServiceUnavailable, http.StatusInternalServerError, "internal_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			db := newPlanHandlerTestDB(t)
			if err := executiontest.EnsureSQLiteStore(db); err != nil {
				t.Fatal(err)
			}
			task := models.QualityPlan{TenantID: 7, Name: "orders", Code: "orders", Version: 1, CreatedBy: 11,
				TableBindings: []byte(`[{"alias":"orders","locator":"addp://engine/12/path/public/orders?type=table"}]`),
				Rules:         []byte(`{"rules":[{"rule_key":"00000000-0000-4000-8000-000000000001","type":"row_count","severity":"error","params":{"table":"orders","min":1}}]}`)}
			qualitytest.SeedPlanRules(t, db, &task)
			repo := repository.NewPlanRepository(db)
			if err := repo.Create(context.Background(), &task); err != nil {
				t.Fatal(err)
			}
			system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request commonClient.IssueExecutionAuthorizationRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil ||
					r.Method != http.MethodPost || r.URL.Path != "/api/v1/system/auth/execution-authorizations" ||
					r.Header.Get("Authorization") != "Bearer addp_at_quality_user" || request.Audience != commonExecution.AudienceQuality ||
					len(request.Accesses) != 1 || request.Accesses[0].EngineID != "12" ||
					len(request.Accesses[0].Effects) != 1 || request.Accesses[0].Effects[0] != "read" {
					t.Errorf("unexpected System authorization request: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.systemStatus)
				_, _ = w.Write([]byte(`{"error":"private System diagnostic"}`))
			}))
			defer system.Close()
			authorization := commonClient.NewSystemExecutionAuthorizationClient(system.URL, system.Client())
			handler := NewPlanHandler(service.NewPlanService(repo, time.Minute).WithClients(nil, authorization))
			router := gin.New()
			router.POST("/plans/:id/run", withIssueHandlerAuth(7, 11), handler.Run)
			request := httptest.NewRequest(http.MethodPost, "/plans/"+strconv.FormatInt(task.ID, 10)+"/run", nil)
			request.Header.Set("Authorization", "Bearer addp_at_quality_user")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)

			var body qualityErrorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil ||
				response.Code != tc.status || body.ErrorCode != tc.code || body.Error == "" ||
				strings.Contains(response.Body.String(), "private System diagnostic") {
				t.Errorf("response = %d %s, want %d %s", response.Code, response.Body.String(), tc.status, tc.code)
			}
			var execution commonExecution.TaskExecution
			if err := db.Take(&execution).Error; err != nil {
				t.Fatal(err)
			}
			if execution.Status != commonExecution.ExecutionStatusFailed || execution.Attempt != 0 ||
				execution.ExecutionAuthorizationID != nil || execution.LeaseToken != nil ||
				execution.ErrorDetails["code"] != "quality.authorization.issue_failed" {
				t.Errorf("execution did not settle as an unclaimed authorization failure: %#v", execution)
			}
		})
	}
}

func TestPlanMutationsRejectUnknownFieldsAndInvalidIDs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	createRouter := gin.New()
	createRouter.POST("/plans", NewPlanHandler(nil).Create)
	createResponse := httptest.NewRecorder()
	createRequest := httptest.NewRequest(http.MethodPost, "/plans", strings.NewReader(`{"name":"quality","engine_id":2,"schema_name":"public","table_name":"orders","enabled":true}`))
	createRequest.Header.Set("Content-Type", "application/json")
	createRouter.ServeHTTP(createResponse, createRequest)
	if createResponse.Code != http.StatusBadRequest || !strings.Contains(createResponse.Body.String(), "unknown field") {
		t.Fatalf("create unknown field status=%d body=%s", createResponse.Code, createResponse.Body.String())
	}

	db := newPlanHandlerTestDB(t)
	handler := NewPlanHandler(service.NewPlanService(repository.NewPlanRepository(db), time.Minute))
	updateRouter := gin.New()
	updateRouter.PUT("/plans/:id", withIssueHandlerAuth(7, 11), handler.Update)
	updateResponse := httptest.NewRecorder()
	updateRequest := httptest.NewRequest(http.MethodPut, "/plans/not-an-id", strings.NewReader(`{"name":"quality","engine_id":2,"schema_name":"public","table_name":"orders"}`))
	updateRequest.Header.Set("Content-Type", "application/json")
	updateRouter.ServeHTTP(updateResponse, updateRequest)
	if updateResponse.Code != http.StatusBadRequest {
		t.Fatalf("update invalid id status = %d, want %d, body=%s", updateResponse.Code, http.StatusBadRequest, updateResponse.Body.String())
	}

	deleteRouter := gin.New()
	deleteRouter.DELETE("/plans/:id", withIssueHandlerAuth(7, 11), handler.Delete)
	deleteResponse := httptest.NewRecorder()
	deleteRouter.ServeHTTP(deleteResponse, httptest.NewRequest(http.MethodDelete, "/plans/not-an-id", nil))
	if deleteResponse.Code != http.StatusBadRequest {
		t.Fatalf("delete invalid id status = %d, want %d, body=%s", deleteResponse.Code, http.StatusBadRequest, deleteResponse.Body.String())
	}
}

func TestPlanCreateRejectsMissingRequiredFieldsBeforePersistence(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newPlanHandlerTestDB(t)
	handler := NewPlanHandler(service.NewPlanService(repository.NewPlanRepository(db), time.Minute))
	router := gin.New()
	router.POST("/plans", withIssueHandlerAuth(7, 11), handler.Create)
	request := httptest.NewRequest(http.MethodPost, "/plans", strings.NewReader(`{"name":"  ","engine_id":0,"schema_name":"","table_name":""}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body=%s", response.Code, http.StatusBadRequest, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), "invalid_request") {
		t.Fatalf("body = %s, want invalid_request", response.Body.String())
	}
}

func newPlanHandlerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS quality").Error; err != nil {
		t.Fatalf("attach quality schema: %v", err)
	}
	if err := db.Exec(`CREATE TABLE quality.plans (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		owner_domain_id INTEGER,
		name TEXT NOT NULL,
		description TEXT,
		code TEXT NOT NULL, version INTEGER NOT NULL, table_bindings JSON NOT NULL,
		created_by INTEGER NOT NULL,
		updated_by INTEGER,
		created_at DATETIME,
		updated_at DATETIME,
		last_run_at DATETIME,
		last_execution_id TEXT,
		last_execution_status TEXT
	)`).Error; err != nil {
		t.Fatalf("create check tasks table: %v", err)
	}
	qualitytest.EnsureRuleTables(t, db)
	return db
}

func createPlanHandlerTask(t *testing.T, db *gorm.DB, task models.QualityPlan) models.QualityPlan {
	t.Helper()
	if err := db.Create(&task).Error; err != nil {
		t.Fatalf("create check task: %v", err)
	}
	return task
}
