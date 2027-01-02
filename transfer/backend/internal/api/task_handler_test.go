package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	commonAPI "github.com/addp/common/api"
	"github.com/addp/common/authorization/authtest"
	engineplugin "github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/common/format"
	i18nmiddleware "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/transfer/internal/capture"
	"github.com/addp/transfer/internal/enginetest"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/planner"
	"github.com/addp/transfer/internal/repository"
	"github.com/addp/transfer/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestCreateTaskSQLSourceRequiresDeclaredReadSession(t *testing.T) {
	for _, engineType := range []string{"mysql", "postgresql"} {
		for _, scenario := range []struct{ computed, readSession bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
			computed, readSession := scenario.computed, scenario.readSession
			t.Run(fmt.Sprintf("%s/computed=%t/read_session=%t", engineType, computed, readSession), func(t *testing.T) {
				db := newTransferTaskHandlerTestDB(t)
				auth := authtest.NewTenantUserAuthContext("7", "91", []string{"transfer.task.create"})
				system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					_ = json.NewEncoder(w).Encode(auth)
				}))
				defer system.Close()
				field, relation := "bank_card_number", "bank_card_accounts"
				locator := "addp://engine/1/path/security_fixture/bank_card_accounts?type=table&item_id=3"
				predicate := "customer_code='CUST-10001'"
				if engineType == "postgresql" {
					field, relation = "value_a", "addp_online_security.spatial_algorithm_source"
					locator = "addp://engine/1/path/addp_online_security/spatial_algorithm_source?type=table&item_id=3"
					predicate = "id='1'"
				}
				statement := "SELECT id," + field + " FROM " + relation + " WHERE " + predicate
				if computed {
					statement = "SELECT id,substring(" + field + ",1,100) AS " + field + " FROM " + relation
				}
				config := map[string]interface{}{
					"runtime": map[string]interface{}{"boundary": "bounded"}, "load": map[string]interface{}{"mode": "snapshot"},
					"source": map[string]interface{}{"locator": locator, "data_type": "table", "representation": "native",
						"query": map[string]interface{}{"language": "sql", "statement": statement}},
					"target": map[string]interface{}{"parent_locator": "addp://engine/2/path/addp_online_security?type=schema&node_id=1",
						"name": "bank_card_transfer", "data_type": "table", "representation": "native", "policy": map[string]interface{}{"apply_mode": "replace"}},
					"transforms": []interface{}{map[string]interface{}{"type": "field_mapping", "version": "v1", "mode": "project", "fields": []interface{}{
						map[string]interface{}{"source": "id", "target": "id", "target_type": "bigint", "nullable": false},
						map[string]interface{}{"source": field, "target": "bank_card_number", "target_type": "string", "nullable": true},
					}}}, "batch_size": 100,
				}
				no := false
				body, err := json.Marshal(models.CreateTaskRequest{Name: "protection refusal source capability", TaskType: "sync", Config: config,
					Enabled: &no, AutoScanMetadata: &no, BatchSize: 100})
				if err != nil {
					t.Fatal(err)
				}
				svc := service.NewTaskService(db, nil, nil)
				registered, err := engineplugin.Get(engineType)
				if err != nil {
					t.Fatal(err)
				}
				caps := registered.Capabilities()
				if caps.Compute == nil || caps.Compute.Query == nil || !caps.Compute.Query.ReadSession {
					t.Fatal("registered SQL engine must declare query read_session")
				}
				caps.Compute.Query.ReadSession = readSession
				svc.SetEngineDescriptorLookup(enginetest.Descriptors(planner.StaticEngineResolver{1: {Type: engineType, EngineID: 1, Capabilities: &caps}}))
				router := SetupRouter(NewCleanupResultHandler(nil), svc, nil, nil, nil, system.URL, "", nil, nil, modulelifecycle.NewStandalone("transfer"))
				request := httptest.NewRequest(http.MethodPost, "/api/v1/transfer/task-definitions", strings.NewReader(string(body)))
				request.Header.Set("Content-Type", "application/json")
				request.Header.Set("Authorization", "Bearer addp_at_fixture")
				response := httptest.NewRecorder()
				router.ServeHTTP(response, request)
				wantStatus, wantTasks := http.StatusCreated, int64(1)
				if !readSession {
					wantStatus, wantTasks = http.StatusBadRequest, 0
					var failure map[string]interface{}
					if err := json.Unmarshal(response.Body.Bytes(), &failure); err != nil {
						t.Fatal(err)
					}
					if failure["error"] != fmt.Sprintf("invalid transfer task config: query source engine %q does not declare query read_session", engineType) {
						t.Fatalf("unexpected rejection: %s", response.Body)
					}
					t.Logf("reproduced configuration response: HTTP %d %s", response.Code, response.Body)
				}
				if response.Code != wantStatus {
					t.Fatalf("HTTP %d want %d: %s", response.Code, wantStatus, response.Body)
				}
				var tasks, executions int64
				if err := db.Model(&models.TransferTask{}).Count(&tasks).Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Model(&models.TaskExecution{}).Count(&executions).Error; err != nil {
					t.Fatal(err)
				}
				if tasks != wantTasks || executions != 0 {
					t.Fatalf("tasks=%d executions=%d", tasks, executions)
				}
			})
		}
	}
}

func TestTaskHandlerListTasksRejectsUnsupportedTaskType(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := NewTaskHandler(nil)
	router.GET("/task-provider/tasks", handler.ProviderListTasks)

	req := httptest.NewRequest(http.MethodGet, "/task-provider/tasks?task_type=export", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}
}

func TestReplayTaskRejectsTaskConfigOverrides(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, body := range []string{
		`{"ranges":[{"partition":"0","start_offset":1,"end_offset":2}],"target":{"parent_locator":"addp://engine/8/path/replay?type=schema","name":"orders_replay"},"source":{"locator":"override"}}`,
		`{"ranges":[{"partition":"0","start_offset":1,"end_offset":2}],"target":{"parent_locator":"addp://engine/8/path/replay?type=schema","name":"orders_replay","policy":{"apply_mode":"append"}}}`,
	} {
		router := gin.New()
		router.POST("/task-definitions/:id/replay", NewTaskHandler(nil).ReplayTask)
		req := httptest.NewRequest(http.MethodPost, "/task-definitions/1/replay", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s request=%s", w.Code, w.Body.String(), body)
		}
	}
}

func TestApproveSchemaChangeRejectsUnknownAndEmptyFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, body := range []string{
		`{}`,
		`{"fields":[]}`,
		`{"fields":[{"source":"added","target":"added","target_type":"string","nullable":true,"legacy":true}]}`,
	} {
		router := gin.New()
		router.POST("/task-definitions/:id/schema-change/approve", NewTaskHandler(nil).ApproveSchemaChange)
		request := httptest.NewRequest(http.MethodPost, "/task-definitions/1/schema-change/approve", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("body=%s status=%d response=%s", body, response.Code, response.Body.String())
		}
	}
}

func TestReplayAuthorizationErrors(t *testing.T) {
	for err, want := range map[error]int{
		commonAPI.ErrUnauthorized:               http.StatusUnauthorized,
		commonAPI.ErrForbidden:                  http.StatusForbidden,
		service.ErrTaskAuthorizationUnavailable: http.StatusServiceUnavailable,
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/replay", nil)
		respondReplayTaskError(c, fmt.Errorf("internal detail: %w", err))
		if w.Code != want || strings.Contains(w.Body.String(), "internal detail") {
			t.Fatalf("got status %d, want %d", w.Code, want)
		}
	}
}

func TestRespondReplayTaskErrorDoesNotExposeInternalDetails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/replay-error", func(c *gin.Context) {
		respondReplayTaskError(c, fmt.Errorf("kafka connection failed: password=secret"))
	})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/replay-error", nil))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestCleanupFenceRefusalUsesConflictAndSafeLocalizedCode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, lang := range []string{"zh-cn", "en"} {
		for _, wrapped := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/wrapped=%t", lang, wrapped), func(t *testing.T) {
				err := repository.ErrCleanupOperationUnresolved
				if wrapped {
					err = fmt.Errorf("start continuous execution: %w: broker password=secret", err)
				}
				router := gin.New()
				router.Use(i18nmiddleware.I18nMiddleware())
				router.POST("/start", func(c *gin.Context) { respondTaskServiceError(c, err) })
				request := httptest.NewRequest(http.MethodPost, "/start", nil)
				request.Header.Set("Accept-Language", lang)
				response := httptest.NewRecorder()
				router.ServeHTTP(response, request)
				var body map[string]string
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				message := "任务存在尚未核清的外部清理操作，无法启动或恢复"
				if lang == "en" {
					message = "The task has an unresolved external cleanup operation and cannot start or resume"
				}
				if response.Code != http.StatusConflict || len(body) != 2 || body["error_code"] != "transfer_cleanup_unresolved" || body["error"] != message {
					t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
				}
			})
		}
	}
	// Unrelated failures must not be misclassified as a known fence refusal.
	router := gin.New()
	router.POST("/start", func(c *gin.Context) { respondTaskServiceError(c, fmt.Errorf("database unavailable")) })
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/start", nil))
	if response.Code != http.StatusInternalServerError || strings.Contains(response.Body.String(), "transfer_cleanup_unresolved") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestDeleteTaskErrorsUseStableStatusAndDoNotExposeCleanupDetails(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/delete-running", func(c *gin.Context) {
		respondTaskServiceError(c, service.ErrTaskDeleteRequiresStopped)
	})
	router.GET("/delete-cleanup", func(c *gin.Context) {
		respondTaskServiceError(c, errors.Join(service.ErrTaskDeleteCleanupFailed,
			fmt.Errorf("%w: broker password=secret", repository.ErrCleanupOperationUnresolved)))
	})

	running := httptest.NewRecorder()
	router.ServeHTTP(running, httptest.NewRequest(http.MethodGet, "/delete-running", nil))
	if running.Code != http.StatusConflict {
		t.Fatalf("running delete status=%d body=%s", running.Code, running.Body.String())
	}
	cleanup := httptest.NewRecorder()
	router.ServeHTTP(cleanup, httptest.NewRequest(http.MethodGet, "/delete-cleanup", nil))
	if cleanup.Code != http.StatusServiceUnavailable || strings.Contains(cleanup.Body.String(), "secret") {
		t.Fatalf("cleanup delete status=%d body=%s", cleanup.Code, cleanup.Body.String())
	}
}

func TestTaskHandlerDeadLettersAreTaskScopedAndDoNotExposePayloadReference(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTransferTaskHandlerTestDB(t)
	task := &models.TransferTask{
		TenantID: 7, Name: "dead letter task", TaskType: commonExecution.TaskTypeSync,
		Config: validTransferTaskHandlerContinuousConfig(), BatchSize: 100,
		Status: models.TaskStatusIdle, DesiredState: models.TaskDesiredStateStopped,
	}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	observedAt := time.Date(2026, 7, 23, 8, 0, 0, 0, time.UTC)
	deadLetter := &models.DeadLetter{
		Identity: "a220d5ad-d86e-52ca-ad4f-5ff2d8bfad1c", TenantID: 7, TaskID: task.ID,
		ApplyIdentity: task.ApplyIdentity, FirstExecutionID: "execution-1", LastExecutionID: "execution-2",
		SourceIdentity: "addp://engine/30/path/orders.events?type=topic", SourceTopic: "orders.events",
		SourcePartition: "2", SourceOffset: 41, ErrorCode: "invalid_json_object", ErrorCategory: "record_decode",
		ErrorMessage: "record value must be a JSON object", PayloadTopic: "__addp_dlq.7.1", PayloadPartition: 0,
		PayloadOffset: 19, PayloadAvailable: true, FirstObservedAt: observedAt, LastObservedAt: observedAt, OccurrenceCount: 2,
	}
	if err := db.Create(deadLetter).Error; err != nil {
		t.Fatal(err)
	}

	taskSvc := service.NewTaskService(db, nil, nil)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTransferTestAuthContext(t, c, 7, 9)
		c.Next()
	})
	handler := NewTaskHandler(taskSvc)
	router.GET("/task-definitions/:id/dead-letters", handler.ListDeadLetters)
	router.GET("/task-definitions/:id/dead-letters/:identity", handler.GetDeadLetter)

	list := httptest.NewRecorder()
	router.ServeHTTP(list, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/task-definitions/%d/dead-letters?source_partition=2&page=1&page_size=20", task.ID), nil))
	if list.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", list.Code, list.Body.String())
	}
	var response struct {
		Data  []map[string]interface{} `json:"data"`
		Total int64                    `json:"total"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Total != 1 || len(response.Data) != 1 {
		t.Fatalf("list response=%s", list.Body.String())
	}
	for _, forbidden := range []string{"tenant_id", "task_id", "apply_identity", "payload_topic", "payload_partition", "payload_offset"} {
		if _, exists := response.Data[0][forbidden]; exists {
			t.Fatalf("public dead-letter response exposed %s: %s", forbidden, list.Body.String())
		}
	}

	detail := httptest.NewRecorder()
	router.ServeHTTP(detail, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/task-definitions/%d/dead-letters/%s", task.ID, deadLetter.Identity), nil))
	if detail.Code != http.StatusOK || strings.Contains(detail.Body.String(), "__addp_dlq") {
		t.Fatalf("detail status=%d body=%s", detail.Code, detail.Body.String())
	}

	invalid := httptest.NewRecorder()
	router.ServeHTTP(invalid, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/task-definitions/%d/dead-letters/not-a-uuid", task.ID), nil))
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid identity status=%d body=%s", invalid.Code, invalid.Body.String())
	}
}

func TestTaskHandlerResumeSchemaBlockedCDCReturnsConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTransferTaskHandlerTestDB(t)
	task := &models.TransferTask{
		TenantID: 7, Name: "blocked cdc", TaskType: commonExecution.TaskTypeSync,
		Config: validTransferTaskHandlerCDCConfig(), BatchSize: 100,
		Status: models.TaskStatusBlocked, DesiredState: models.TaskDesiredStateRunning,
	}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	taskSvc := service.NewTaskService(db, nil, nil)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTransferTestAuthContext(t, c, 7, 9)
		c.Next()
	})
	router.POST("/task-definitions/:id/resume", NewTaskHandler(taskSvc).ResumeTask)
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/task-definitions/%d/resume", task.ID), nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "结构变化") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestCDCBufferLossBlocksControlAndRetry(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTransferTaskHandlerTestDB(t)
	task := models.TransferTask{
		TenantID: 7, Name: "lost", TaskType: commonExecution.TaskTypeSync,
		Config: validTransferTaskHandlerCDCConfig(), BatchSize: 100,
		Status: models.TaskStatusBlocked, DesiredState: models.TaskDesiredStateRunning,
		CDCBufferLoss: &models.CDCBufferLoss{Generation: 2, Partition: "0", NextOffset: 9007199254740993, EarliestOffset: 9007199254740994}}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	item := commonExecution.TaskExecution{
		TenantID: 7, ExecutionID: "lost-cdc", Module: commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync, Source: commonExecution.ModuleTransfer,
		SourceTaskID: commonExecution.NewSourceTaskIDFromUint(task.ID), Status: commonExecution.ExecutionStatusFailed,
		TriggerType: commonExecution.TriggerTypeManual, ExecutionBoundary: commonExecution.ExecutionBoundaryContinuous,
	}
	if err := db.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { setTransferTestAuthContext(t, c, 7, 9); c.Next() })
	h := NewTaskHandler(service.NewTaskService(db, nil, nil))
	router.GET("/tasks/:id", h.GetTask)
	router.POST("/tasks/:id/start", h.StartTask)
	router.POST("/tasks/:id/pause", h.PauseTask)
	router.POST("/tasks/:id/resume", h.ResumeTask)
	router.POST("/executions/:execution_id/retry", NewExecutionHandler(service.NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db)), nil).RetryExecution)
	path := fmt.Sprintf("/tasks/%d", task.ID)
	for _, url := range []string{path + "/start", path + "/pause", path + "/resume", "/executions/lost-cdc/retry"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, url, nil))
		if w.Code != 409 || !strings.Contains(w.Body.String(), "transfer_cdc_buffer_position_lost") || !strings.Contains(w.Body.String(), "Kafka") {
			t.Fatalf("%s: %d %s", url, w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"next_offset":"9007199254740993"`) {
		t.Fatalf("task: %d %s", w.Code, w.Body.String())
	}
}

func TestTaskHandlerPostgresCDCResumeOffsetError(t *testing.T) {
	for _, test := range []struct {
		err  error
		code string
		http int
	}{
		{capture.ErrPostgresResumeOffsetInvalid, "transfer_cdc_resume_offset_invalid", http.StatusConflict},
		{capture.ErrPostgresResumeOffsetUnavailable, "transfer_cdc_resume_offset_unavailable", http.StatusServiceUnavailable},
	} {
		t.Run(test.code, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/task-definitions/3/resume", nil)
			respondTaskServiceError(c, fmt.Errorf("private fixture detail: %w", test.err))
			if w.Code != test.http || !strings.Contains(w.Body.String(), test.code) ||
				strings.Contains(w.Body.String(), "private fixture detail") {
				t.Fatalf("unexpected offset verification response: status=%d body=%s", w.Code, w.Body.String())
			}
		})
	}
}

func TestExecutionHandlerRetrySchemaBlockedCDCReturnsConflict(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTransferTaskHandlerTestDB(t)
	task := &models.TransferTask{
		TenantID: 7, Name: "blocked cdc", TaskType: commonExecution.TaskTypeSync,
		Config: validTransferTaskHandlerCDCConfig(), BatchSize: 100,
		Status: models.TaskStatusBlocked, DesiredState: models.TaskDesiredStateRunning,
	}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	execution := commonExecution.TaskExecution{
		TenantID: 7, ExecutionID: "blocked-cdc-execution", Module: commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync, Source: commonExecution.ModuleTransfer,
		SourceTaskID: commonExecution.NewSourceTaskIDFromUint(task.ID), Status: commonExecution.ExecutionStatusFailed,
		TriggerType: commonExecution.TriggerTypeManual,
	}
	if err := db.Create(&execution).Error; err != nil {
		t.Fatal(err)
	}
	executionSvc := service.NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTransferTestAuthContext(t, c, 7, 9)
		c.Next()
	})
	router.POST("/executions/:execution_id/retry", NewExecutionHandler(executionSvc, nil).RetryExecution)
	req := httptest.NewRequest(http.MethodPost, "/executions/blocked-cdc-execution/retry", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "结构变化") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestExecutionHandlerSeparatesTaskProviderOutputsFromUserDTO(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTransferTaskHandlerTestDB(t)
	execution := commonExecution.TaskExecution{
		TenantID: 7, ExecutionID: "transfer-output-execution", Module: commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync, Source: commonExecution.ModuleOrchestrator,
		SourceTaskID: commonExecution.NewSourceTaskIDFromUint(1),
		Status:       commonExecution.ExecutionStatusSuccess, TriggerType: commonExecution.TriggerTypeManual,
		Metadata: map[string]interface{}{
			"outputs": map[string]interface{}{"target_locator": "addp://engine/2/path/public/result?type=table"},
			"result":  map[string]interface{}{"outputs": map[string]interface{}{"legacy": "ignored"}},
		},
	}
	if err := db.Create(&execution).Error; err != nil {
		t.Fatal(err)
	}
	executionSvc := service.NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	handler := NewExecutionHandler(executionSvc, nil)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTransferTestAuthContext(t, c, 7, 9)
		c.Next()
	})
	router.GET("/task-provider/executions/:execution_id", handler.ProviderGetExecution)
	router.GET("/executions/:execution_id", handler.GetExecution)

	provider := httptest.NewRecorder()
	router.ServeHTTP(provider, httptest.NewRequest(http.MethodGet, "/task-provider/executions/transfer-output-execution", nil))
	if provider.Code != http.StatusOK {
		t.Fatalf("provider status=%d body=%s", provider.Code, provider.Body.String())
	}
	var providerBody map[string]interface{}
	if err := json.Unmarshal(provider.Body.Bytes(), &providerBody); err != nil {
		t.Fatal(err)
	}
	outputs, ok := providerBody["outputs"].(map[string]interface{})
	if !ok || outputs["target_locator"] == nil || outputs["legacy"] != nil {
		t.Fatalf("provider outputs=%#v", providerBody["outputs"])
	}

	user := httptest.NewRecorder()
	router.ServeHTTP(user, httptest.NewRequest(http.MethodGet, "/executions/transfer-output-execution", nil))
	if user.Code != http.StatusOK {
		t.Fatalf("user status=%d body=%s", user.Code, user.Body.String())
	}
	var userBody map[string]interface{}
	if err := json.Unmarshal(user.Body.Bytes(), &userBody); err != nil {
		t.Fatal(err)
	}
	if _, exists := userBody["outputs"]; exists || strings.Contains(user.Body.String(), "target_locator") || strings.Contains(user.Body.String(), "legacy") {
		t.Fatalf("user DTO exposed TaskProvider outputs: %s", user.Body.String())
	}
}

func TestTaskHandlerListTasksUsesStandardItemsShape(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTransferTaskHandlerTestDB(t)
	taskSvc := service.NewTaskService(db, nil, nil)
	_, err := taskSvc.CreateTask(context.Background(), &models.CreateTaskRequest{
		Name:     "sync task",
		TaskType: commonExecution.TaskTypeSync,
		Config:   validTransferTaskHandlerConfig(),
	}, 7, 9)
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	_, err = taskSvc.CreateTask(context.Background(), &models.CreateTaskRequest{
		Name: "continuous sync task", TaskType: commonExecution.TaskTypeSync, Config: validTransferTaskHandlerContinuousConfig(),
	}, 7, 9)
	if err != nil {
		t.Fatalf("CreateTask(continuous) error = %v", err)
	}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTransferTestAuthContext(t, c, 7, 9)
		c.Next()
	})
	handler := NewTaskHandler(taskSvc)
	router.GET("/task-provider/tasks", handler.ProviderListTasks)
	router.GET("/task-definitions", handler.ListTasks)

	req := httptest.NewRequest(http.MethodGet, "/task-provider/tasks?task_type=sync", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusOK, w.Body.String())
	}
	var resp struct {
		Items []struct {
			TaskType string `json:"task_type"`
		} `json:"items"`
		Data []struct {
			TaskType string `json:"task_type"`
		} `json:"data"`
		Total      int64 `json:"total"`
		TotalPages *int  `json:"total_pages"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if len(resp.Items) != 1 || resp.Items[0].TaskType != commonExecution.TaskTypeSync {
		t.Fatalf("items = %#v, want one sync task; body=%s", resp.Items, w.Body.String())
	}
	if resp.Data != nil {
		t.Fatalf("data = %#v, want omitted in TaskProvider standard response; body=%s", resp.Data, w.Body.String())
	}
	if resp.TotalPages != nil {
		t.Fatalf("total_pages = %d, want omitted in TaskProvider standard response; body=%s", *resp.TotalPages, w.Body.String())
	}

	allReq := httptest.NewRequest(http.MethodGet, "/task-definitions", nil)
	all := httptest.NewRecorder()
	router.ServeHTTP(all, allReq)
	var allResp struct {
		Items []models.TransferTask `json:"items"`
	}
	if all.Code != http.StatusOK || json.Unmarshal(all.Body.Bytes(), &allResp) != nil || len(allResp.Items) != 2 {
		t.Fatalf("Console task list should keep bounded and continuous tasks: status=%d body=%s", all.Code, all.Body.String())
	}
}

func TestProviderGetFixedTargetTaskDeclaresStableOutputs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTransferTaskHandlerTestDB(t)
	taskSvc := service.NewTaskService(db, nil, nil)
	task, err := taskSvc.CreateTask(context.Background(), &models.CreateTaskRequest{
		Name:     "fixed target sync",
		TaskType: commonExecution.TaskTypeSync,
		Config:   validTransferTaskHandlerConfig(),
	}, 7, 9)
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTransferTestAuthContext(t, c, 7, 9)
		c.Next()
	})
	router.GET("/task-provider/tasks/:task_type/:id", NewTaskHandler(taskSvc).GetTask)
	request := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/task-provider/tasks/sync/%d", task.ID), nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", response.Code, response.Body.String())
	}

	var body struct {
		ExecutionContract struct {
			InputSchema  map[string]interface{} `json:"input_schema"`
			OutputSchema map[string]interface{} `json:"output_schema"`
		} `json:"execution_contract"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	inputProperties, _ := body.ExecutionContract.InputSchema["properties"].(map[string]interface{})
	if len(inputProperties) != 0 {
		t.Fatalf("fixed-target input properties = %#v, want empty", inputProperties)
	}
	outputProperties, _ := body.ExecutionContract.OutputSchema["properties"].(map[string]interface{})
	for _, name := range []string{"execution_id", "target_locator", "row_count"} {
		if outputProperties[name] == nil {
			t.Fatalf("output properties missing %s: %#v", name, outputProperties)
		}
	}
}

func TestProviderExecuteTaskRejectsUnknownFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/tasks/:task_type/:id/execute", NewTaskHandler(nil).ProviderExecuteTask)

	req := httptest.NewRequest(http.MethodPost, "/tasks/sync/1/execute", strings.NewReader(`{"legacy":true}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "unknown field") {
		t.Fatalf("body = %s, want unknown field error", w.Body.String())
	}
}

func TestProviderExecuteTaskUsesStandardExecutionShape(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTransferTaskHandlerTestDB(t)
	taskSvc := service.NewTaskService(db, nil, nil)
	executionSvc := service.NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	taskSvc.SetExecutionService(executionSvc)
	task, err := taskSvc.CreateTask(context.Background(), &models.CreateTaskRequest{
		Name:     "sync task",
		TaskType: commonExecution.TaskTypeSync,
		Config:   validTransferTaskHandlerConfig(),
	}, 7, 9)
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}

	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTransferTestAuthContext(t, c, 7, 9)
		c.Next()
	})
	router.POST("/tasks/:task_type/:id/execute", NewTaskHandler(taskSvc).ProviderExecuteTask)

	parentExecutionID := "00000000-0000-4000-8000-000000000001"
	dispatch, err := commonExecution.NewTransferDispatch(commonExecution.Lease{TenantID: 7, ExecutionID: parentExecutionID, Attempt: 1}, "manual", "load", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	owner, token, deadline := "orchestrator-worker", "00000000-0000-4000-8000-000000000002", time.Now().Add(time.Minute)
	principalID, membershipID, authorizationVersion := int64(41), int64(51), int64(6)
	if err := commonExecution.NewTaskExecutionRepository(db).Create(context.Background(), &commonExecution.TaskExecution{
		CurrentStep: &dispatch.StepID, Metadata: executiontest.TransferStep(dispatch, "dispatching", ""), TenantID: 7, ExecutionID: parentExecutionID,
		Module: commonExecution.ModuleOrchestrator, TaskType: commonExecution.TaskTypeOrchestration,
		Source: commonExecution.ModuleOrchestrator, Status: commonExecution.ExecutionStatusRunning,
		TriggerType: commonExecution.TriggerTypeManual,
		Attempt:     1, LeaseOwner: &owner, LeaseToken: &token, LeaseExpiresAt: &deadline,
		TriggeredBy: func() *int { v := int(principalID); return &v }(), ActorPrincipalID: &principalID, ActorTenantMembershipID: &membershipID,
		IssuedAuthorizationVersion: &authorizationVersion,
	}); err != nil {
		t.Fatalf("create parent execution: %v", err)
	}
	dispatchID := dispatch.ID
	post := func(trigger string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"trigger_type":%q,"source":"orchestrator","parent_execution_id":%q,"dispatch_id":%q}`, trigger, parentExecutionID, dispatchID)
		req := httptest.NewRequest(http.MethodPost, "/tasks/sync/1/execute", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	for _, tc := range []struct {
		name, trigger string
		until         time.Time
	}{
		{"manual parent cannot dispatch scheduled child", "scheduled", deadline},
		{"expired running parent", "manual", time.Now().Add(-time.Second)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id=?", parentExecutionID).Update("lease_expires_at", tc.until).Error; err != nil {
				t.Fatal(err)
			}
			if w := post(tc.trigger); w.Code != http.StatusForbidden {
				t.Fatalf("invalid dispatch status=%d, want 403", w.Code)
			}
			var n int64
			if err := db.Model(&commonExecution.TaskExecution{}).Where("parent_execution_id=?", parentExecutionID).Count(&n).Error; err != nil || n != 0 {
				t.Fatalf("unexpected child count=%d err=%v", n, err)
			}
		})
	}
	if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id=?", parentExecutionID).Update("lease_expires_at", deadline).Error; err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "invalid", "00000000-0000-0000-0000-000000000000"} {
		dispatchID = bad
		if w := post("manual"); w.Code != 400 {
			t.Fatal("invalid dispatch status", w.Code)
		}
	}
	dispatchID = dispatch.ChildID
	if w := post("manual"); w.Code != 403 {
		t.Fatal("wrong dispatch status", w.Code)
	}
	dispatchID = dispatch.ID
	// A failure after inserting the child must roll back consumption.
	if err := db.Exec("CREATE TRIGGER transfer.abort_claim BEFORE UPDATE ON transfer_tasks BEGIN SELECT RAISE(ABORT,'rollback'); END").Error; err != nil {
		t.Fatal(err)
	}
	if w := post("manual"); w.Code == 202 {
		t.Fatal("failed claim returned accepted")
	}
	if err := db.Exec("DROP TRIGGER transfer.abort_claim").Error; err != nil {
		t.Fatal(err)
	}
	w := post("manual")
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusAccepted, w.Body.String())
	}
	var resp struct {
		ExecutionID string `json:"execution_id"`
		Status      string `json:"status"`
		ID          uint   `json:"id"`
		Data        any    `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if resp.ExecutionID == "" || resp.Status != string(models.ExecutionStatusPending) {
		t.Fatalf("response = %#v, want execution_id and pending status; body=%s", resp, w.Body.String())
	}
	if resp.ID != 0 || resp.Data != nil {
		t.Fatalf("response leaks non-standard fields id=%d data=%#v body=%s", resp.ID, resp.Data, w.Body.String())
	}

	var stored models.TransferTask
	if err := db.First(&stored, task.ID).Error; err != nil {
		t.Fatalf("load transfer task: %v", err)
	}
	if stored.Status != models.TaskStatusRunning {
		t.Fatalf("task status = %s, want running", stored.Status)
	}
	if resp.ExecutionID != dispatch.ChildID {
		t.Fatal("wrong child receipt")
	}
	if err := db.Model(&stored).Update("status", models.TaskStatusIdle).Error; err != nil {
		t.Fatal(err)
	}
	if w := post("manual"); w.Code != 403 {
		t.Fatal("late replay status", w.Code)
	}
	second, err := commonExecution.NewTransferDispatch(commonExecution.Lease{TenantID: 7, ExecutionID: parentExecutionID, Attempt: 1}, "manual", "second", task.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id=?", parentExecutionID).Updates(map[string]any{"current_step": second.StepID, "metadata": executiontest.TransferStep(second, "dispatching", "")}).Error; err != nil {
		t.Fatal(err)
	}
	if w := post("manual"); w.Code != 403 {
		t.Fatal("cross-step replay status", w.Code)
	}
	dispatchID = second.ID
	if w := post("manual"); w.Code != 202 || !strings.Contains(w.Body.String(), second.ChildID) {
		t.Fatal("second identical step failed", w.Code)
	}
	var count int64
	if err := db.Model(&commonExecution.TaskExecution{}).Where("parent_execution_id=?", parentExecutionID).Count(&count).Error; err != nil || count != 2 {
		t.Fatal("unexpected child count", count, err)
	}
}

func newTransferTaskHandlerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS transfer").Error; err != nil {
		t.Fatalf("attach transfer schema: %v", err)
	}
	if err := db.Exec(`
		CREATE TABLE transfer.transfer_tasks (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			apply_identity TEXT NOT NULL UNIQUE,
			tenant_id INTEGER NOT NULL,
			name TEXT NOT NULL,
			description TEXT,
			task_type TEXT NOT NULL,
			config JSON,
			schedule TEXT,
			batch_size INTEGER,
			enabled BOOLEAN,
			auto_scan_metadata BOOLEAN,
			initial_metadata_scan_status TEXT NOT NULL DEFAULT '',
			initial_metadata_scan_claim_token TEXT NOT NULL DEFAULT '',
			initial_metadata_scan_lease_until DATETIME,
			initial_metadata_scan_attempt INTEGER NOT NULL DEFAULT 0,
			initial_metadata_scan_execution_id TEXT NOT NULL DEFAULT '',
			initial_metadata_scan_error TEXT NOT NULL DEFAULT '',
			cdc_buffer_loss JSON,
			status TEXT,
			desired_state TEXT NOT NULL DEFAULT 'stopped',
			progress REAL,
			authorization_subject_id INTEGER,
 authorization_definition_hash TEXT,
 authorization_principal_id INTEGER,
 authorization_membership_id INTEGER,
 authorization_version INTEGER,
 authorized_at DATETIME,
 created_by INTEGER,
			last_execution_id TEXT,
			last_execution_status TEXT,
			last_run_at DATETIME,
			next_run_at DATETIME,
			created_at DATETIME,
			updated_at DATETIME,
			deleted_at DATETIME
		)
	`).Error; err != nil {
		t.Fatalf("create transfer_tasks table: %v", err)
	}
	if err := db.Exec(`
		CREATE TABLE transfer.dead_letters (
			identity TEXT PRIMARY KEY,
			tenant_id INTEGER NOT NULL,
			task_id INTEGER NOT NULL,
			apply_identity TEXT NOT NULL,
			first_execution_id TEXT NOT NULL,
			last_execution_id TEXT NOT NULL,
			source_identity TEXT NOT NULL,
			source_topic TEXT NOT NULL,
			source_partition TEXT NOT NULL,
			source_offset INTEGER NOT NULL,
			source_timestamp DATETIME,
			error_code TEXT NOT NULL,
			error_category TEXT NOT NULL,
			error_message TEXT NOT NULL,
			payload_topic TEXT NOT NULL,
			payload_partition INTEGER NOT NULL,
			payload_offset INTEGER NOT NULL,
			payload_available BOOLEAN NOT NULL,
			first_observed_at DATETIME NOT NULL,
			last_observed_at DATETIME NOT NULL,
			occurrence_count INTEGER NOT NULL,
			created_at DATETIME,
			updated_at DATETIME,
			UNIQUE(apply_identity, source_identity, source_partition, source_offset)
		)
	`).Error; err != nil {
		t.Fatalf("create dead_letters table: %v", err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatalf("ensure SQLite execution store: %v", err)
	}
	return db
}

func validTransferTaskHandlerConfig() map[string]interface{} {
	return map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "bounded"},
		"load":    map[string]interface{}{"mode": "snapshot"},
		"source": map[string]interface{}{
			"locator":        "addp://engine/1/path/public/roads?type=table",
			"data_type":      "table",
			"representation": "native",
		},
		"target": map[string]interface{}{
			"parent_locator": "addp://engine/2/path/exports?type=directory",
			"name":           "roads.csv",
			"data_type":      "table",
			"representation": "encoded",
			"format":         string(format.FormatCSV),
			"policy":         map[string]interface{}{"apply_mode": "replace"},
		},
	}
}

func validTransferTaskHandlerContinuousConfig() map[string]interface{} {
	return map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "continuous", "record_failure": map[string]interface{}{"mode": "block"}},
		"load":    map[string]interface{}{"mode": "incremental", "change_detection": map[string]interface{}{"type": "kafka"}},
		"source": map[string]interface{}{
			"locator": "addp://engine/30/path/orders.events?type=topic", "representation": "native",
			"change_stream": map[string]interface{}{
				"envelope": "record", "encoding": "json", "key": map[string]interface{}{"source": "value", "fields": []interface{}{"id"}},
				"start": map[string]interface{}{"mode": "committed", "initial": "earliest"}, "poll_batch_size": 100,
			},
		},
		"target": map[string]interface{}{
			"parent_locator": "addp://engine/8/path/public?type=schema", "name": "orders", "data_type": "table", "representation": "native",
			"policy": map[string]interface{}{"apply_mode": "upsert", "keys": []interface{}{"id"}},
		},
		"transforms": []interface{}{map[string]interface{}{
			"type": "field_mapping", "version": "v1", "mode": "project",
			"fields": []interface{}{map[string]interface{}{"source": "id", "target": "id", "target_type": "bigint", "nullable": false}},
		}},
	}
}

func validTransferTaskHandlerCDCConfig() map[string]interface{} {
	return map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "continuous", "record_failure": map[string]interface{}{"mode": "block"}},
		"load": map[string]interface{}{
			"mode": "incremental", "change_detection": map[string]interface{}{"type": "cdc", "bootstrap": "initial_snapshot"},
		},
		"source": map[string]interface{}{
			"locator": "addp://engine/12/path/public/orders?type=table", "data_type": "table", "representation": "native",
		},
		"target": map[string]interface{}{
			"parent_locator": "addp://engine/20/path/public?type=schema", "name": "orders_cdc", "data_type": "table", "representation": "native",
			"policy": map[string]interface{}{"apply_mode": "upsert_delete", "keys": []interface{}{"id"}},
		},
		"transforms": []interface{}{map[string]interface{}{
			"type": "field_mapping", "version": "v1", "mode": "project",
			"fields": []interface{}{map[string]interface{}{"source": "id", "target": "id", "target_type": "bigint", "nullable": false}},
		}},
	}
}

func TestTaskAuthorizationPreservesExpiredCredentialResponse(t *testing.T) {
	router := gin.New()
	router.GET("/expired-subject", func(c *gin.Context) { respondTaskServiceError(c, commonAPI.ErrUnauthorized) })
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest("GET", "/expired-subject", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d body=%s", response.Code, response.Body)
	}
}
