package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	commonExecution "github.com/addp/common/execution"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/addp/develop/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func TestTaskLatestExecutionReadFailureIsNotTaskAbsence(t *testing.T) {
	db := newNotebookHandlerTestDB(t)
	if err := db.Exec(`INSERT INTO develop.dev_tasks (id, tenant_id, name, dev_type, content, execution_config, editor_layout, timeout, tags, created_by, status) VALUES (14, 7, 'latest', 'script', CAST('{"notebook_locator":"addp-infra://object/develop/tenant_7/notebooks/latest.ipynb?type=object"}' AS BLOB), CAST('{}' AS BLOB), CAST('{}' AS BLOB), 600, '{}', 1, 'active')`).Error; err != nil {
		t.Fatal(err)
	}
	taskService := service.NewDevTaskService(repository.NewDevTaskRepository(db), nil)
	tasks := NewDevTaskHandler(taskService, nil)
	notebooks := NewNotebookHandler(nil, nil, taskService, nil, "", "")
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextWithPermissionsForTest(c, 7, 3, []string{"develop.data_read.execute", "develop.notebook.read", "develop.task.read"})
		c.Next()
	}, executionAuthContextMiddleware)
	router.GET("/task-definitions/:id", tasks.GetDevTask)
	router.GET("/task-definitions", tasks.ListDevTasks)
	router.GET("/task-provider/tasks/:task_type/:id", tasks.ProviderGetDevTask)
	router.GET("/notebooks", notebooks.ListNotebooks)
	read := func(path string) *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		router.ServeHTTP(out, httptest.NewRequest(http.MethodGet, path, nil))
		return out
	}
	paths := []string{"/task-definitions/14", "/task-provider/tasks/script/14", "/task-definitions?page=1&page_size=20", "/notebooks?page=1&page_size=20"}
	for _, path := range paths {
		if out := read(path); out.Code != 200 {
			t.Fatalf("baseline %s = %d %s", path, out.Code, out.Body.String())
		}
	}
	if err := db.Exec("DROP TABLE common.task_executions").Error; err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			out := read(path)
			if out.Code != 500 || !strings.Contains(out.Body.String(), `"error_code":"execution_read_failed"`) || strings.Contains(out.Body.String(), "task_executions") {
				t.Fatalf("read failure = %d %s", out.Code, out.Body.String())
			}
		})
	}
	for _, path := range []string{"/task-definitions/99", "/task-provider/tasks/script/99"} {
		if out := read(path); out.Code != 404 {
			t.Fatalf("absent task %s = %d %s", path, out.Code, out.Body.String())
		}
	}
}

func TestTaskLatestExecutionProjectionUsesCurrentActor(t *testing.T) {
	db := newNotebookHandlerTestDB(t)
	task := &models.DevTask{
		ID: 14, TenantID: 7, Name: "owned-latest", DevType: commonExecution.TaskTypeQuery,
		Content:         models.DevTaskContent{"query_type": "sql", "query": "SELECT 1"},
		ExecutionConfig: models.DevTaskContent{"engine_id": 7}, EditorLayout: map[string]any{}, Timeout: 60, Status: "active",
	}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	sourceID := commonExecution.NewSourceTaskIDFromUint(task.ID)
	triggeredA, triggeredB := 9, 10
	principalA, principalB := int64(9), int64(10)
	membership := int64(1)
	version := int64(1)
	created := time.Now().UTC()
	runs := []commonExecution.TaskExecution{
		{TenantID: 7, ExecutionID: "actor-a-latest", Module: commonExecution.ModuleDevelop, TaskType: commonExecution.TaskTypeQuery, Source: commonExecution.ModuleDevelop, SourceTaskID: sourceID, Status: commonExecution.ExecutionStatusSuccess, TriggerType: commonExecution.TriggerTypeManual, TriggeredBy: &triggeredA, ActorPrincipalID: &principalA, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version, CreatedAt: created.Add(time.Second), UpdatedAt: created},
		{TenantID: 7, ExecutionID: "actor-b-older", Module: commonExecution.ModuleDevelop, TaskType: commonExecution.TaskTypeQuery, Source: commonExecution.ModuleDevelop, SourceTaskID: sourceID, Status: commonExecution.ExecutionStatusSuccess, TriggerType: commonExecution.TriggerTypeManual, TriggeredBy: &triggeredB, ActorPrincipalID: &principalB, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version, CreatedAt: created, UpdatedAt: created},
	}
	for i := range runs {
		if err := db.Create(&runs[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	tasks := NewDevTaskHandler(service.NewDevTaskService(repository.NewDevTaskRepository(db), nil), nil)
	router := gin.New()
	permissions := []string{"develop.task.read"}
	router.Use(func(c *gin.Context) {
		setTenantAuthContextWithPermissionsForTest(c, 7, 10, permissions)
		c.Next()
	}, executionAuthContextMiddleware)
	router.GET("/task-definitions", tasks.ListDevTasks)
	router.GET("/task-definitions/:id", tasks.GetDevTask)
	read := func(path string) string {
		record := httptest.NewRecorder()
		router.ServeHTTP(record, httptest.NewRequest(http.MethodGet, path, nil))
		if record.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", path, record.Code, record.Body.String())
		}
		return record.Body.String()
	}
	for _, path := range []string{"/task-definitions?page=1&page_size=20", "/task-definitions/14"} {
		body := read(path)
		if strings.Contains(body, "actor-a-latest") || strings.Contains(body, "actor-b-older") {
			t.Fatalf("%s exposed execution without data-read permission: %s", path, body)
		}
	}
	permissions = []string{"develop.data_read.execute", "develop.task.read"}
	for _, path := range []string{"/task-definitions?page=1&page_size=20", "/task-definitions/14"} {
		body := read(path)
		if strings.Contains(body, "actor-a-latest") {
			t.Fatalf("%s exposed another actor's execution: %s", path, body)
		}
		if !strings.Contains(body, "actor-b-older") {
			t.Fatalf("%s omitted current actor's execution: %s", path, body)
		}
	}
}

func TestTaskEditableReadSurvivesContractFailureWithoutWeakeningProvider(t *testing.T) {
	db := newNotebookHandlerTestDB(t)
	if err := db.Exec(`INSERT INTO develop.dev_tasks (id, tenant_id, name, dev_type, content, execution_config, editor_layout, timeout, tags, status) VALUES (38, 7, 'preserved', 'workflow', CAST('{"workflow_definition":{"tasks":[{"id":"project","operator":"raster_reproject","params":{"resolution":90},"depends_on":[]}]}}' AS BLOB), CAST('{"engine_id":6}' AS BLOB), CAST('{}' AS BLOB), 300, '{}', 'active')`).Error; err != nil {
		t.Fatal(err)
	}
	tasks := NewDevTaskHandler(service.NewDevTaskService(repository.NewDevTaskRepository(db), nil), nil)
	router := gin.New()
	router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, 7, 3); c.Next() })
	router.GET("/task-definitions/:id", tasks.GetDevTask)
	router.GET("/task-provider/tasks/:task_type/:id", tasks.ProviderGetDevTask)
	out := httptest.NewRecorder()
	router.ServeHTTP(out, httptest.NewRequest("GET", "/task-definitions/38", nil))
	if out.Code != 200 || !strings.Contains(out.Body.String(), `"resolution":90`) || !strings.Contains(out.Body.String(), `"execution_contract_error":`) || strings.Contains(out.Body.String(), `"execution_contract":`) || strings.Contains(out.Body.String(), "operator discovery") {
		t.Fatalf("editable read=%d %s", out.Code, out.Body.String())
	}
	out = httptest.NewRecorder()
	router.ServeHTTP(out, httptest.NewRequest("GET", "/task-provider/tasks/workflow/38", nil))
	if out.Code != 500 || !strings.Contains(out.Body.String(), `"error_code":"execution_contract_unavailable"`) {
		t.Fatalf("provider=%d %s", out.Code, out.Body.String())
	}
	var count int64
	db.Table("common.task_executions").Count(&count)
	if count != 0 {
		t.Fatalf("read created %d executions", count)
	}
}

func TestWorkflowParameterTypeIssuesAreLocalized(t *testing.T) {
	for _, tc := range []struct{ lang, want string }{{"zh-cn", "参数类型与算子声明不符"}, {"en", "Parameter type differs from the operator declaration"}} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/workflow-validations", nil)
		c.Request.Header.Set("Accept-Language", tc.lang)
		commoni18n.I18nMiddleware()(c)
		issues := []service.WorkflowValidationIssue{{Code: "parameter_type_invalid", Path: "workflow_definition.tasks[2].params.resolution", Message: "internal"}}
		localizeWorkflowTypeIssues(c, issues)
		if !strings.Contains(issues[0].Message, tc.want) || !strings.Contains(issues[0].Message, "params.resolution") {
			t.Fatalf("%s issue=%#v", tc.lang, issues)
		}
	}
}
