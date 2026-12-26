package api

import (
	"context"
	"encoding/json"
	commonAPI "github.com/addp/common/api"
	"github.com/addp/manager/internal/testfixture"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	commonModels "github.com/addp/common/models"
	managerauthorization "github.com/addp/manager/internal/authorization"
	"github.com/addp/manager/internal/models"
	managerprotection "github.com/addp/manager/internal/protection"
	"github.com/addp/manager/internal/repository"
	"github.com/addp/manager/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestTaskProviderListTasksRejectsUnsupportedTaskType(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := NewTaskProviderHandler(nil, nil, nil, nil, nil)
	router.GET("/tasks", handler.ListTasks)

	req := httptest.NewRequest(http.MethodGet, "/tasks?task_type=unknown", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}
	assertStandardErrorResponse(t, w.Body.Bytes())
}

func TestTaskProviderListTasksUsesStandardItemsShape(t *testing.T) {
	db := newTaskProviderHandlerTestDB(t)
	tileCacheRepo := repository.NewTileCacheRepository(db)
	if err := tileCacheRepo.CreateTask(context.Background(), &models.TileCacheTask{
		TenantID: 1,
		Name:     "tile cache task",
		Enabled:  true,
		Config: commonModels.JSONMap{
			"target": commonModels.JSONMap{
				"item_id":          "99",
				"source_engine_id": 11,
				"locator":          "postgresql://11/public/roads",
			},
			"tile": commonModels.JSONMap{
				"archive_format": "pmtiles",
				"tile_type":      "mvt",
				"min_zoom":       0,
				"max_zoom":       12,
			},
		},
	}); err != nil {
		t.Fatalf("create tile cache task: %v", err)
	}

	handler := NewTaskProviderHandler(
		nil,
		service.NewTileCacheTaskService(tileCacheRepo, nil),
		nil,
		nil,
		nil,
	)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.GET("/tasks", handler.ListTasks)

	req := httptest.NewRequest(http.MethodGet, "/tasks?task_type="+commonExecution.TaskTypeVectorTileCacheGeneration, nil)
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
		Total int64 `json:"total"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if len(resp.Items) != 1 || resp.Items[0].TaskType != commonExecution.TaskTypeVectorTileCacheGeneration {
		t.Fatalf("items = %#v, want one tile cache task; body=%s", resp.Items, w.Body.String())
	}
	if resp.Data != nil {
		t.Fatalf("data = %#v, want omitted in TaskProvider standard response; body=%s", resp.Data, w.Body.String())
	}
}

func TestTaskProviderTaskDetailUsesDirectObjectShape(t *testing.T) {
	db := newTaskProviderHandlerTestDB(t)
	tileCacheRepo := repository.NewTileCacheRepository(db)
	task := &models.TileCacheTask{
		TenantID: 1,
		Name:     "tile cache detail",
		Enabled:  true,
		Config: commonModels.JSONMap{
			"target": commonModels.JSONMap{
				"item_id":          "99",
				"source_engine_id": 11,
				"locator":          "postgresql://11/public/roads",
			},
			"tile": commonModels.JSONMap{
				"archive_format": "pmtiles",
				"tile_type":      "mvt",
				"min_zoom":       0,
				"max_zoom":       12,
			},
		},
	}
	if err := tileCacheRepo.CreateTask(context.Background(), task); err != nil {
		t.Fatalf("create tile cache task: %v", err)
	}
	if err := db.Exec(`INSERT INTO manager.vector_tile_cache (tenant_id, task_id) VALUES (?, ?)`, 1, task.ID).Error; err != nil {
		t.Fatalf("create tile cache result: %v", err)
	}
	if err := db.Model(&models.TaskDefinition{}).
		Where("id = ?", task.ID).
		Updates(map[string]interface{}{
			"version":        5,
			"binding_status": models.TaskBindingStatusMissing,
			"binding_issue":  models.TaskBindingIssueMissingEngine,
		}).Error; err != nil {
		t.Fatalf("mark tile cache task binding missing: %v", err)
	}

	handler := NewTaskProviderHandler(
		nil,
		service.NewTileCacheTaskService(tileCacheRepo, nil),
		nil,
		nil,
		nil,
	)
	handler.SetTaskDefinitionRepository(repository.NewTaskDefinitionRepository(db))
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.GET("/tasks/:task_type/:id", handler.TaskDetail)

	req := httptest.NewRequest(http.MethodGet, "/tasks/"+commonExecution.TaskTypeVectorTileCacheGeneration+"/1", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusOK, w.Body.String())
	}
	var resp struct {
		ID                  uint   `json:"id"`
		TaskType            string `json:"task_type"`
		Category            string `json:"category"`
		Version             uint   `json:"version"`
		BindingStatus       string `json:"binding_status"`
		BindingIssue        string `json:"binding_issue"`
		Status              string `json:"status"`
		Data                any    `json:"data"`
		HasCurrentResult    bool   `json:"has_current_result"`
		CurrentResultStatus string `json:"current_result_status"`
		ExecutionContract   struct {
			InputSchema map[string]interface{} `json:"input_schema"`
		} `json:"execution_contract"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if resp.ID != task.ID || resp.TaskType != commonExecution.TaskTypeVectorTileCacheGeneration {
		t.Fatalf("response = %#v, want direct tile cache task object; body=%s", resp, w.Body.String())
	}
	if resp.Category != models.TaskCategoryManagedQuickView || resp.Version != 5 ||
		resp.BindingStatus != models.TaskBindingStatusMissing || resp.BindingIssue != models.TaskBindingIssueMissingEngine {
		t.Fatalf("task control fields = %#v, want current version and binding state; body=%s", resp, w.Body.String())
	}
	if resp.Status != "" || resp.Data != nil {
		t.Fatalf("response wraps standard task detail, status=%q data=%#v body=%s", resp.Status, resp.Data, w.Body.String())
	}
	if !resp.HasCurrentResult {
		t.Fatalf("has_current_result = false, want true; body=%s", w.Body.String())
	}
	if resp.CurrentResultStatus != "ready" {
		t.Fatalf("current_result_status = %q, want ready; body=%s", resp.CurrentResultStatus, w.Body.String())
	}
	properties, _ := resp.ExecutionContract.InputSchema["properties"].(map[string]interface{})
	if _, ok := properties["existing_result_action"]; !ok {
		t.Fatalf("execution_contract does not expose existing_result_action: %s", w.Body.String())
	}
}

func TestUserExecutionStatusUsesDirectObjectShape(t *testing.T) {
	db := newTaskProviderHandlerTestDB(t)
	actor := 1
	exec := commonExecution.TaskExecution{
		TenantID:    1,
		ExecutionID: "manager-exec-1",
		Module:      commonExecution.ModuleManager,
		TaskType:    commonExecution.TaskTypeEmbedding,
		Source:      commonExecution.ModuleManager,
		Status:      commonExecution.ExecutionStatusRunning,
		TriggerType: commonExecution.TriggerTypeManual,
		TriggeredBy: &actor,
	}
	if err := db.Create(&exec).Error; err != nil {
		t.Fatalf("create task execution: %v", err)
	}

	handler := NewTaskProviderHandler(nil, nil, nil, nil, commonExecution.NewTaskExecutionRepository(db))
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setManagerExecutionReadTestUser(c, 1, 1)
		c.Next()
	})
	router.GET("/executions/:execution_id", handler.ExecutionStatus)

	req := httptest.NewRequest(http.MethodGet, "/executions/manager-exec-1", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusOK, w.Body.String())
	}
	var resp struct {
		ExecutionID string `json:"execution_id"`
		Status      string `json:"status"`
		Data        any    `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if resp.ExecutionID != "manager-exec-1" || resp.Status != commonExecution.ExecutionStatusRunning {
		t.Fatalf("response = %#v, want direct execution object; body=%s", resp, w.Body.String())
	}
	if resp.Data != nil {
		t.Fatalf("response wraps standard execution status, data=%#v body=%s", resp.Data, w.Body.String())
	}
}

func TestManagerDerivedTaskListUsesUnifiedCategoryAndTypeFilters(t *testing.T) {
	db := newTaskProviderHandlerTestDB(t)
	tileCacheRepo := repository.NewTileCacheRepository(db)
	embeddingRepo := repository.NewEmbeddingRepository(db)
	qvoRepo := repository.NewVectorMaterializedViewRepository(db)
	cogRepo := repository.NewRasterCOGRepository(db)
	model3DTilesRepo := repository.NewModel3DTilesRepository(db)
	model3DGLBRepo := repository.NewModel3DGLBRepository(db)
	gaussianSplatKSplatRepo := repository.NewGaussianSplatKSplatRepository(db)
	pptxPDFRepo := repository.NewPPTXPDFRepository(db)

	if err := tileCacheRepo.CreateTask(context.Background(), &models.TileCacheTask{
		TenantID: 1,
		Name:     "tile cache task",
		Enabled:  true,
		Config: commonModels.JSONMap{
			"target": commonModels.JSONMap{
				"item_id":          "99",
				"source_engine_id": 11,
				"locator":          "postgresql://11/public/roads",
			},
			"tile": commonModels.JSONMap{
				"archive_format": "pmtiles",
				"tile_type":      "mvt",
				"min_zoom":       0,
				"max_zoom":       12,
			},
		},
	}); err != nil {
		t.Fatalf("create tile cache task: %v", err)
	}
	if err := embeddingRepo.CreateEmbeddingTask(context.Background(), &models.EmbeddingTask{
		TenantID: 1,
		Name:     "embedding task",
		Enabled:  true,
		Config: commonModels.JSONMap{
			"target": commonModels.JSONMap{
				"scope":     "node",
				"engine_id": 12,
				"node_id":   34,
			},
		},
	}); err != nil {
		t.Fatalf("create embedding task: %v", err)
	}
	if err := qvoRepo.CreateTask(context.Background(), &models.VectorMaterializedViewTask{
		TenantID: 1,
		Name:     "vector materialized view task",
		Enabled:  true,
		Config: commonModels.JSONMap{
			"target": commonModels.JSONMap{
				"source_engine_id": 11,
				"schema":           "public",
				"table":            "roads",
			},
			"geometry": commonModels.JSONMap{
				"geometry_column": "shape",
				"source_srid":     4326,
				"target_srid":     3857,
			},
		},
	}); err != nil {
		t.Fatalf("create vector materialized view task: %v", err)
	}
	if err := cogRepo.CreateTask(context.Background(), &models.RasterCOGTask{
		TenantID: 1,
		Name:     "raster COG generation task",
		Enabled:  true,
		Config: commonModels.JSONMap{
			"target": commonModels.JSONMap{
				"source_engine_id": 11,
				"locator":          "addp://engine/11/path/rasters/large.tif?type=file&item_id=44",
			},
		},
	}); err != nil {
		t.Fatalf("create raster COG generation task: %v", err)
	}
	if err := model3DTilesRepo.CreateTask(context.Background(), &models.Model3DTilesTask{
		TenantID: 1,
		Name:     "model 3d tiles generation task",
		Enabled:  true,
		Config: commonModels.JSONMap{
			"source": commonModels.JSONMap{
				"item_locator":     "addp://engine/11/path/models/osgb?type=item&item_id=45",
				"source_engine_id": uint(11),
				"item_fingerprint": "fp-osgb-scene",
				"item_id":          uint(45),
				"format":           "osgb_scene",
			},
			"target_format": "3d_tiles",
			"result":        commonModels.JSONMap{},
		},
	}); err != nil {
		t.Fatalf("create model 3d tiles generation task: %v", err)
	}
	if err := model3DGLBRepo.CreateTask(context.Background(), &models.Model3DGLBTask{
		TenantID: 1,
		Name:     "model 3d GLB generation task",
		Enabled:  true,
		Config: commonModels.JSONMap{
			"source": commonModels.JSONMap{
				"item_locator":      "addp://engine/11/path/models/tile.osgb?type=file&item_id=46",
				"source_engine_id":  uint(11),
				"item_fingerprint":  "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
				"item_id":           uint(46),
				"format":            "osgb",
				"source_size_bytes": int64(1024),
			},
		},
	}); err != nil {
		t.Fatalf("create model 3d GLB generation task: %v", err)
	}
	if err := gaussianSplatKSplatRepo.CreateTask(context.Background(), &models.GaussianSplatKSplatTask{
		TenantID: 1,
		Name:     "gaussian splat KSplat generation task",
		Enabled:  true,
		Config: commonModels.JSONMap{
			"source": commonModels.JSONMap{
				"item_locator":      "addp://engine/11/path/models/model.ksplat?type=file&item_id=47",
				"source_engine_id":  uint(11),
				"item_fingerprint":  "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
				"item_id":           uint(47),
				"format":            "ksplat",
				"source_size_bytes": int64(1024),
			},
		},
	}); err != nil {
		t.Fatalf("create gaussian splat KSplat generation task: %v", err)
	}
	if err := pptxPDFRepo.CreateTask(context.Background(), &models.PPTXPDFTask{
		TenantID: 1, Name: "presentation PDF generation task", Enabled: true,
		Config: commonModels.JSONMap{"source": commonModels.JSONMap{
			"item_locator":     "addp://engine/11/path/docs/slides.pptx?type=file&item_id=48",
			"source_engine_id": uint(11), "item_fingerprint": "pptx-api-task", "item_id": uint(48), "format": "pptx",
		}},
	}); err != nil {
		t.Fatalf("create PPTX PDF generation task: %v", err)
	}
	if err := db.Table("manager.task_definitions").
		Where("tenant_id = ? AND name = ?", 1, "tile cache task").
		Updates(map[string]interface{}{
			"last_execution_status": commonExecution.ExecutionStatusFailed,
			"binding_status":        models.TaskBindingStatusMissing,
			"binding_issue":         models.TaskBindingIssueMissingEngine,
		}).Error; err != nil {
		t.Fatalf("mark tile cache task failed: %v", err)
	}
	var tileCacheTaskID uint
	if err := db.Table("manager.task_definitions").
		Select("id").
		Where("tenant_id = ? AND name = ?", 1, "tile cache task").
		Scan(&tileCacheTaskID).Error; err != nil {
		t.Fatalf("load tile cache task id: %v", err)
	}
	if err := db.Exec(`INSERT INTO manager.vector_tile_cache (tenant_id, task_id, status, updated_at) VALUES (?, ?, ?, CURRENT_TIMESTAMP)`, 1, tileCacheTaskID, "ready").Error; err != nil {
		t.Fatalf("create tile cache current result: %v", err)
	}

	handler := NewTaskProviderHandler(
		service.NewEmbeddingTaskService(embeddingRepo, nil, nil, nil),
		service.NewTileCacheTaskService(tileCacheRepo, nil),
		service.NewVectorMaterializedViewTaskService(qvoRepo, nil),
		service.NewRasterCOGTaskService(cogRepo),
		nil,
	)
	handler.SetModel3DTilesTaskService(service.NewModel3DTilesTaskService(model3DTilesRepo))
	handler.SetModel3DGLBTaskService(newGLBTaskServiceWithNFSFacts(model3DGLBRepo))
	handler.SetGaussianSplatKSplatTaskService(service.NewGaussianSplatKSplatTaskService(gaussianSplatKSplatRepo))
	handler.SetTaskDefinitionRepository(repository.NewTaskDefinitionRepository(db))

	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.GET("/tasks", handler.ListTasks)

	assertUnifiedTaskTypeSet(t, router, "/tasks?category=managed_quick_view&page_size=100", map[string]bool{
		commonExecution.TaskTypeVectorTileCacheGeneration:        true,
		commonExecution.TaskTypeVectorMaterializedViewGeneration: true,
		commonExecution.TaskTypeRasterCOGGeneration:              true,
		commonExecution.TaskTypeModel3DTilesGeneration:           true,
		commonExecution.TaskTypeModel3DGLBGeneration:             true,
		commonExecution.TaskTypeGaussianSplatKSplatGeneration:    true,
		commonExecution.TaskTypePPTXPDFGeneration:                true,
	})
	assertUnifiedTaskTypeSet(t, router, "/tasks?task_type=vector_tile_cache_generation", map[string]bool{
		commonExecution.TaskTypeVectorTileCacheGeneration: true,
	})
	assertUnifiedTaskTypeSet(t, router, "/tasks?category=managed_quick_view&execution_status=failed", map[string]bool{
		commonExecution.TaskTypeVectorTileCacheGeneration: true,
	})
	assertUnifiedTaskTypeSet(t, router, "/tasks?category=managed_quick_view&binding_status=missing", map[string]bool{
		commonExecution.TaskTypeVectorTileCacheGeneration: true,
	})
	bindingReq := httptest.NewRequest(http.MethodGet, "/tasks?category=managed_quick_view&binding_status=missing", nil)
	bindingW := httptest.NewRecorder()
	router.ServeHTTP(bindingW, bindingReq)
	var bindingResp TaskListResponse
	if err := json.Unmarshal(bindingW.Body.Bytes(), &bindingResp); err != nil {
		t.Fatalf("decode binding-status response: %v; body=%s", err, bindingW.Body.String())
	}
	if len(bindingResp.Items) != 1 || bindingResp.Items[0].BindingStatus != models.TaskBindingStatusMissing || bindingResp.Items[0].BindingIssue != models.TaskBindingIssueMissingEngine {
		t.Fatalf("binding-status response = %#v", bindingResp.Items)
	}
	if !bindingResp.Items[0].HasCurrentResult || bindingResp.Items[0].CurrentResultStatus != "ready" {
		t.Fatalf("binding-status current result = %#v", bindingResp.Items[0])
	}

	req := httptest.NewRequest(http.MethodGet, "/tasks?binding_status=unknown", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid binding_status status = %d, want %d, body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}
}

func TestCreateEmbeddingTaskRejectsLegacyTopLevelFields(t *testing.T) {
	db := newTaskProviderHandlerTestDB(t)
	embeddingRepo := repository.NewEmbeddingRepository(db)
	handler := NewTaskProviderHandler(
		service.NewEmbeddingTaskService(embeddingRepo, nil, nil, nil),
		nil,
		nil,
		nil,
		nil,
	)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 9)
		c.Next()
	})
	router.POST("/embedding_tasks", handler.CreateEmbeddingTask)

	body := `{
		"name":"legacy",
		"engine_id":12,
		"config":{
			"target":{"scope":"node","engine_id":12,"node_id":34}
		}
	}`
	req := httptest.NewRequest(http.MethodPost, "/embedding_tasks", strings.NewReader(body))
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

func TestCreateEmbeddingTaskUsesDirectObjectShape(t *testing.T) {
	db := newTaskProviderHandlerTestDB(t)
	embeddingRepo := repository.NewEmbeddingRepository(db)
	handler := NewTaskProviderHandler(
		service.NewEmbeddingTaskService(embeddingRepo, nil, nil, nil),
		nil,
		nil,
		nil,
		nil,
	)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 9)
		c.Next()
	})
	router.POST("/embedding_tasks", handler.CreateEmbeddingTask)

	body := `{
		"name":"embedding",
		"enabled":true,
		"config":{
			"target":{"scope":"node","engine_id":12,"node_id":34}
		}
	}`
	req := httptest.NewRequest(http.MethodPost, "/embedding_tasks", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusCreated, w.Body.String())
	}
	var resp struct {
		ID       uint   `json:"id"`
		Name     string `json:"name"`
		TaskType string `json:"task_type"`
		Status   string `json:"status"`
		Data     any    `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, w.Body.String())
	}
	if resp.ID == 0 || resp.Name != "embedding" || resp.TaskType != commonExecution.TaskTypeEmbedding {
		t.Fatalf("response = %#v, want direct embedding task object; body=%s", resp, w.Body.String())
	}
	if resp.Status != "" || resp.Data != nil {
		t.Fatalf("response wraps embedding task, status=%q data=%#v body=%s", resp.Status, resp.Data, w.Body.String())
	}
}

func TestTaskExecuteRejectsUnknownFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := NewTaskProviderHandler(nil, nil, nil, nil, nil)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.POST("/tasks/:task_type/:id/execute", handler.ProviderTaskExecute)

	body := `{"parameters":{},"legacy":true}`
	req := httptest.NewRequest(http.MethodPost, "/tasks/embedding/1/execute", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "unknown field") {
		t.Fatalf("body = %s, want unknown field error", w.Body.String())
	}
	assertStandardErrorResponse(t, w.Body.Bytes())
}

func TestTaskExecuteResponseUsesStandardExecutionShape(t *testing.T) {
	body, err := json.Marshal(TaskExecuteResponse{
		ExecutionID: "manager-exec-1",
		Status:      commonExecution.ExecutionStatusPending,
	})
	if err != nil {
		t.Fatalf("marshal TaskExecuteResponse: %v", err)
	}

	var resp map[string]any
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, body)
	}
	if resp["execution_id"] != "manager-exec-1" || resp["status"] != commonExecution.ExecutionStatusPending {
		t.Fatalf("response = %#v, want execution_id and status", resp)
	}
	for _, legacyField := range []string{"message", "data", "id"} {
		if _, ok := resp[legacyField]; ok {
			t.Fatalf("response contains non-standard field %q: %s", legacyField, body)
		}
	}
}

func TestManagedArtifactExecutionPermissionSeparatesCreateAndOverwrite(t *testing.T) {
	tests := []struct {
		name      string
		overwrite bool
		want      string
	}{
		{name: "new result uses create", want: managerauthorization.PermissionManagerDerivedArtifactCreate},
		{name: "explicit refresh uses update", overwrite: true, want: managerauthorization.PermissionManagerDerivedArtifactUpdate},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := managedArtifactExecutionPermission(test.overwrite); got != test.want {
				t.Fatalf("permission = %q, want %q", got, test.want)
			}
		})
	}
}

func TestTaskExecuteModel3DTilesRequiresConfirmationForExistingResult(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTaskProviderHandlerTestDB(t)
	repo := repository.NewModel3DTilesRepository(db)
	taskExecRepo := commonExecution.NewTaskExecutionRepository(db)
	task := &models.Model3DTilesTask{
		TenantID: 1, Name: "model3d tiles confirmation contract", Enabled: true,
		Config: commonModels.JSONMap{
			"source": commonModels.JSONMap{
				"item_locator": "addp://engine/11/path/models/site?type=item&item_id=46", "source_engine_id": uint(11),
				"item_fingerprint": "model3d-tiles-api-confirmation", "item_id": uint(46), "format": "osgb_scene",
			},
			"target_format": models.Model3DTilesTargetFormat3DTiles,
		},
	}
	if err := repo.CreateTask(context.Background(), task); err != nil {
		t.Fatalf("create model3d tiles task: %v", err)
	}

	handler := NewTaskProviderHandler(nil, nil, nil, nil, taskExecRepo)
	handler.SetModel3DTilesTaskService(service.NewModel3DTilesTaskService(repo))
	notifyCount := 0
	handler.SetExecutionEnqueueNotifier(func() { notifyCount++ })
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.POST("/tasks/:task_type/:id/execute", handler.ProviderTaskExecute)
	path := "/tasks/" + commonExecution.TaskTypeModel3DTilesGeneration + "/" + strconv.FormatUint(uint64(task.ID), 10) + "/execute"
	parentExecutionID := createTaskProviderParentExecution(t, taskExecRepo, 1, commonExecution.TriggerTypeScheduled)
	baseBody := `{"source":"orchestrator","parent_execution_id":"` + parentExecutionID + `"}`

	first := executeTaskProviderRequest(t, router, path, baseBody)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first execute status = %d, want 202; body=%s", first.Code, first.Body.String())
	}
	if notifyCount != 1 {
		t.Fatalf("enqueue notifications = %d, want 1", notifyCount)
	}
	var accepted TaskExecuteResponse
	if err := json.Unmarshal(first.Body.Bytes(), &accepted); err != nil {
		t.Fatalf("decode first response: %v", err)
	}
	queue := repository.NewBoundedExecutionQueueRepository(db)
	claimed, lease, err := queue.ClaimNext(
		context.Background(), []string{commonExecution.TaskTypeModel3DTilesGeneration},
		"manager-api-test", time.Now().UTC(), time.Minute,
	)
	if err != nil || claimed == nil || lease == nil {
		t.Fatalf("claim first model3d tiles execution = %#v lease = %#v error = %v", claimed, lease, err)
	}
	dispatcher := service.NewBoundedExecutionDispatcher(
		nil, nil, nil, nil, nil, nil, handler.model3DTilesTaskSvc,
		nil, nil, nil, nil, nil, nil, managerprotection.NewReadBoundary(&readBoundaryTestStore{}, testfixture.ReadDatabase(t), "reader"),
	)
	if err := dispatcher.RunClaimedExecution(context.Background(), claimed, *lease); err != nil {
		t.Fatalf("dispatch first model3d tiles execution: %v", err)
	}

	var countBefore int64
	if err := db.Model(&commonExecution.TaskExecution{}).Count(&countBefore).Error; err != nil {
		t.Fatalf("count executions before rejected refresh: %v", err)
	}
	withoutAction := executeTaskProviderRequest(t, router, path, baseBody)
	if withoutAction.Code != http.StatusConflict {
		t.Fatalf("execute without action status = %d, want 409; body=%s", withoutAction.Code, withoutAction.Body.String())
	}
	var actionError struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal(withoutAction.Body.Bytes(), &actionError); err != nil {
		t.Fatalf("decode action error: %v", err)
	}
	if actionError.Code != existingResultActionRequiredCode || actionError.Error == "" {
		t.Fatalf("action error = %#v", actionError)
	}
	var countAfter int64
	if err := db.Model(&commonExecution.TaskExecution{}).Count(&countAfter).Error; err != nil {
		t.Fatalf("count executions after rejected refresh: %v", err)
	}
	if countAfter != countBefore {
		t.Fatalf("rejected refresh created execution: before=%d after=%d", countBefore, countAfter)
	}

	for _, body := range []string{
		`{"source":"orchestrator","parent_execution_id":"` + parentExecutionID + `","parameters":{"confirm_existing_result":true}}`,
		`{"source":"orchestrator","parent_execution_id":"` + parentExecutionID + `","parameters":{"existing_result_action":true}}`,
		`{"source":"orchestrator","parent_execution_id":"` + parentExecutionID + `","parameters":{"existing_result_action":"overwrite","unknown":true}}`,
		`{"source":"orchestrator","parent_execution_id":"` + parentExecutionID + `","parameters":{"existing_result_action":"keep"}}`,
	} {
		invalid := executeTaskProviderRequest(t, router, path, body)
		if invalid.Code != http.StatusBadRequest {
			t.Fatalf("invalid parameters status = %d, want 400; body=%s", invalid.Code, invalid.Body.String())
		}
	}

	overwrite := executeTaskProviderRequest(t, router, path, `{"trigger_type":"scheduled","source":"orchestrator","parent_execution_id":"`+parentExecutionID+`","parameters":{"existing_result_action":"overwrite"}}`)
	if overwrite.Code != http.StatusAccepted {
		t.Fatalf("overwrite execute status = %d, want 202; body=%s", overwrite.Code, overwrite.Body.String())
	}
	if notifyCount != 2 {
		t.Fatalf("enqueue notifications = %d, want 2 after overwrite", notifyCount)
	}
	var overwriteResponse TaskExecuteResponse
	if err := json.Unmarshal(overwrite.Body.Bytes(), &overwriteResponse); err != nil {
		t.Fatalf("decode overwrite response: %v", err)
	}
	if overwriteResponse.ExecutionID == "" || overwriteResponse.Status != commonExecution.ExecutionStatusPending || overwriteResponse.ExecutionID == accepted.ExecutionID {
		t.Fatalf("overwrite response = %#v", overwriteResponse)
	}
	overwriteExecution, err := taskExecRepo.GetByExecutionID(context.Background(), overwriteResponse.ExecutionID, 1)
	if err != nil {
		t.Fatalf("load scheduled overwrite execution: %v", err)
	}
	if overwriteExecution.TriggerType != commonExecution.TriggerTypeScheduled || overwriteExecution.Source != commonExecution.ModuleOrchestrator {
		t.Fatalf("scheduled overwrite execution = %#v", overwriteExecution)
	}
	if overwriteExecution.ParentExecutionID == nil || *overwriteExecution.ParentExecutionID != parentExecutionID {
		t.Fatalf("scheduled overwrite parent_execution_id = %#v", overwriteExecution.ParentExecutionID)
	}
	if overwriteExecution.ActorPrincipalID == nil || *overwriteExecution.ActorPrincipalID != 41 ||
		overwriteExecution.ActorTenantMembershipID == nil || *overwriteExecution.ActorTenantMembershipID != 51 ||
		overwriteExecution.IssuedAuthorizationVersion == nil || *overwriteExecution.IssuedAuthorizationVersion != 6 {
		t.Fatalf("scheduled overwrite actor facts were not inherited: %#v", overwriteExecution)
	}
}

func executeTaskProviderRequest(t *testing.T, router *gin.Engine, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(http.MethodPost, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func createTaskProviderParentExecution(t *testing.T, repo *commonExecution.TaskExecutionRepository, tenantID int, triggerType string) string {
	t.Helper()
	parentExecutionID := uuid.NewString()
	principalID, membershipID, authorizationVersion := int64(41), int64(51), int64(6)
	if err := repo.Create(context.Background(), &commonExecution.TaskExecution{
		TenantID: tenantID, ExecutionID: parentExecutionID,
		Module: commonExecution.ModuleOrchestrator, TaskType: commonExecution.TaskTypeOrchestration,
		Source: commonExecution.ModuleOrchestrator, Status: commonExecution.ExecutionStatusRunning,
		TriggerType: triggerType, TriggeredBy: func() *int { v := int(principalID); return &v }(), ActorPrincipalID: &principalID, ActorTenantMembershipID: &membershipID,
		IssuedAuthorizationVersion: &authorizationVersion,
	}); err != nil {
		t.Fatalf("create parent execution: %v", err)
	}
	return parentExecutionID
}

func TestTaskExecuteTileCacheReturnsPendingAndRejectsActiveExecution(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTaskProviderHandlerTestDB(t)
	tileCacheRepo := repository.NewTileCacheRepository(db)
	taskExecRepo := commonExecution.NewTaskExecutionRepository(db)
	taskSvc := service.NewTileCacheTaskService(tileCacheRepo, taskExecRepo)
	task := &models.TileCacheTask{
		TenantID: 1,
		Name:     "tile cache execution contract",
		Enabled:  true,
		Config: commonModels.JSONMap{
			"target": commonModels.JSONMap{"item_fingerprint": "api-contract-fingerprint"},
			"tile":   commonModels.JSONMap{"archive_format": "pmtiles", "tile_type": "mvt"},
		},
	}
	if err := tileCacheRepo.CreateTask(context.Background(), task); err != nil {
		t.Fatalf("create tile cache task: %v", err)
	}

	handler := NewTaskProviderHandler(nil, taskSvc, nil, nil, taskExecRepo)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.POST("/tasks/:task_type/:id/execute", handler.ProviderTaskExecute)

	path := "/tasks/" + commonExecution.TaskTypeVectorTileCacheGeneration + "/" + strconv.FormatUint(uint64(task.ID), 10) + "/execute"
	parentExecutionID := createTaskProviderParentExecution(t, taskExecRepo, 1, commonExecution.TriggerTypeManual)
	body := `{"source":"orchestrator","parent_execution_id":"` + parentExecutionID + `"}`
	first := executeTaskProviderRequest(t, router, path, body)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first execute status = %d, want 202; body=%s", first.Code, first.Body.String())
	}
	var accepted TaskExecuteResponse
	if err := json.Unmarshal(first.Body.Bytes(), &accepted); err != nil {
		t.Fatalf("decode first execute response: %v", err)
	}
	if accepted.ExecutionID == "" || accepted.Status != commonExecution.ExecutionStatusPending {
		t.Fatalf("first execute response = %#v, want pending execution", accepted)
	}

	second := executeTaskProviderRequest(t, router, path, body)
	if second.Code != http.StatusConflict {
		t.Fatalf("second execute status = %d, want 409; body=%s", second.Code, second.Body.String())
	}
	assertStandardErrorResponse(t, second.Body.Bytes())
}

func TestTaskExecuteRasterCOGReturnsPendingAndRejectsActiveExecution(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTaskProviderHandlerTestDB(t)
	cogRepo := repository.NewRasterCOGRepository(db)
	taskExecRepo := commonExecution.NewTaskExecutionRepository(db)
	taskSvc := service.NewRasterCOGTaskService(cogRepo)
	taskSvc.SetSourceAuthorizationClients(rasterCOGAbsentMeta{}, nil, nil, nil)
	task := &models.RasterCOGTask{
		TenantID: 1,
		Name:     "raster COG execution contract",
		Enabled:  true,
		Config: commonModels.JSONMap{
			"target": commonModels.JSONMap{"source_engine_id": 26, "locator": "addp://engine/26/path/rasters/contract.img?type=file&item_id=100"},
			"raster": commonModels.JSONMap{"source_format": "img"},
		},
	}
	if err := cogRepo.CreateTask(context.Background(), task); err != nil {
		t.Fatalf("create raster COG task: %v", err)
	}

	handler := NewTaskProviderHandler(nil, nil, nil, taskSvc, taskExecRepo)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.POST("/tasks/:task_type/:id/execute", handler.ProviderTaskExecute)

	path := "/tasks/" + commonExecution.TaskTypeRasterCOGGeneration + "/" + strconv.FormatUint(uint64(task.ID), 10) + "/execute"
	parentExecutionID := createTaskProviderParentExecution(t, taskExecRepo, 1, commonExecution.TriggerTypeManual)
	body := `{"source":"orchestrator","parent_execution_id":"` + parentExecutionID + `"}`
	first := executeTaskProviderRequest(t, router, path, body)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first execute status = %d, want 202; body=%s", first.Code, first.Body.String())
	}
	var accepted TaskExecuteResponse
	if err := json.Unmarshal(first.Body.Bytes(), &accepted); err != nil {
		t.Fatalf("decode first execute response: %v", err)
	}
	if accepted.ExecutionID == "" || accepted.Status != commonExecution.ExecutionStatusPending {
		t.Fatalf("first execute response = %#v, want pending execution", accepted)
	}

	second := executeTaskProviderRequest(t, router, path, body)
	if second.Code != http.StatusConflict {
		t.Fatalf("second execute status = %d, want 409; body=%s", second.Code, second.Body.String())
	}
	assertStandardErrorResponse(t, second.Body.Bytes())
}

func TestTaskExecuteRasterMosaicReturnsPendingAndRejectsActiveExecution(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTaskProviderHandlerTestDB(t)
	mosaicRepo := repository.NewRasterMosaicRepository(db)
	taskExecRepo := commonExecution.NewTaskExecutionRepository(db)
	taskSvc := service.NewRasterMosaicTaskService(mosaicRepo, taskExecRepo)
	task := &models.RasterMosaicTask{
		TenantID: 1,
		Name:     "raster mosaic execution contract",
		Enabled:  true,
		Config:   commonModels.JSONMap{"invalid": true},
	}
	if err := mosaicRepo.CreateTask(context.Background(), task); err != nil {
		t.Fatalf("create raster mosaic task: %v", err)
	}

	handler := NewTaskProviderHandler(nil, nil, nil, nil, taskExecRepo, taskSvc)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.POST("/tasks/:task_type/:id/execute", handler.ProviderTaskExecute)

	path := "/tasks/" + commonExecution.TaskTypeRasterMosaicGeneration + "/" + strconv.FormatUint(uint64(task.ID), 10) + "/execute"
	parentExecutionID := createTaskProviderParentExecution(t, taskExecRepo, 1, commonExecution.TriggerTypeManual)
	body := `{"source":"orchestrator","parent_execution_id":"` + parentExecutionID + `"}`
	first := executeTaskProviderRequest(t, router, path, body)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first execute status = %d, want 202; body=%s", first.Code, first.Body.String())
	}
	var accepted TaskExecuteResponse
	if err := json.Unmarshal(first.Body.Bytes(), &accepted); err != nil {
		t.Fatalf("decode first execute response: %v", err)
	}
	if accepted.ExecutionID == "" || accepted.Status != commonExecution.ExecutionStatusPending {
		t.Fatalf("first execute response = %#v, want pending execution", accepted)
	}

	second := executeTaskProviderRequest(t, router, path, body)
	if second.Code != http.StatusConflict {
		t.Fatalf("second execute status = %d, want 409; body=%s", second.Code, second.Body.String())
	}
	assertStandardErrorResponse(t, second.Body.Bytes())
}

func TestTaskProviderModel3DGLBRejectsEvenVerifiedParent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTaskProviderHandlerTestDB(t)
	glbRepo := repository.NewModel3DGLBRepository(db)
	taskExecRepo := commonExecution.NewTaskExecutionRepository(db)
	taskSvc := newGLBTaskServiceWithNFSFacts(glbRepo)
	task := &models.Model3DGLBTask{
		TenantID: 1,
		Name:     "model 3d GLB execution contract",
		Enabled:  true,
		Config:   commonModels.JSONMap{"invalid": true},
	}
	if err := glbRepo.CreateTask(context.Background(), task); err != nil {
		t.Fatalf("create model 3d GLB task: %v", err)
	}

	handler := NewTaskProviderHandler(nil, nil, nil, nil, taskExecRepo)
	handler.SetModel3DGLBTaskService(taskSvc)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.POST("/tasks/:task_type/:id/execute", handler.ProviderTaskExecute)

	path := "/tasks/" + commonExecution.TaskTypeModel3DGLBGeneration + "/" + strconv.FormatUint(uint64(task.ID), 10) + "/execute"
	parentExecutionID := createTaskProviderParentExecution(t, taskExecRepo, 1, commonExecution.TriggerTypeManual)
	body := `{"source":"orchestrator","parent_execution_id":"` + parentExecutionID + `"}`
	first := executeTaskProviderRequest(t, router, path, body)
	if first.Code != http.StatusForbidden {
		t.Fatalf("provider status=%d body=%s", first.Code, first.Body.String())
	}
	var count int64
	if err := db.Model(&commonExecution.TaskExecution{}).Where("module = ?", commonExecution.ModuleManager).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("children=%d err=%v", count, err)
	}
	stored, err := glbRepo.GetTask(context.Background(), task.ID, 1)
	if err != nil || stored.LastExecutionID != nil || stored.LastExecutionStatus != nil {
		t.Fatalf("task changed: %#v %v", stored, err)
	}
	assertStandardErrorResponse(t, first.Body.Bytes())
}

func TestUserTaskExecuteModel3DGLBFreezesCurrentActor(t *testing.T) {
	for _, authenticated := range []bool{false, true} {
		t.Run(strconv.FormatBool(authenticated), func(t *testing.T) {
			db := newTaskProviderHandlerTestDB(t)
			repo := repository.NewModel3DGLBRepository(db)
			creator := uint(99)
			task := &models.Model3DGLBTask{TenantID: 7, Name: "current actor", Enabled: true, CreatedBy: &creator, Config: commonModels.JSONMap{"source": commonModels.JSONMap{"item_fingerprint": "actor-http", "source_engine_id": uint(26), "item_locator": "addp://engine/26/path/models/building.ifc?type=file&item_id=77"}}}
			if err := repo.CreateTask(context.Background(), task); err != nil {
				t.Fatal(err)
			}
			handler := NewTaskProviderHandler(nil, nil, nil, nil, nil)
			handler.SetModel3DGLBTaskService(newGLBTaskServiceWithNFSFacts(repo))
			router := gin.New()
			if authenticated {
				router.Use(func(c *gin.Context) {
					setTenantAuthContextWithPermissionsForTest(c, 7, 31, managerauthorization.PermissionManagerDerivedArtifactCreate)
					c.Next()
				})
			}
			router.POST("/tasks/:task_type/:id/execute", handler.TaskExecute)
			response := executeTaskProviderRequest(t, router, "/tasks/"+commonExecution.TaskTypeModel3DGLBGeneration+"/"+strconv.FormatUint(uint64(task.ID), 10)+"/execute", "{}")
			var rows []commonExecution.TaskExecution
			if err := db.Find(&rows).Error; err != nil {
				t.Fatal(err)
			}
			if !authenticated {
				if response.Code != http.StatusForbidden || len(rows) != 0 {
					t.Fatalf("status=%d rows=%d body=%s", response.Code, len(rows), response.Body.String())
				}
				return
			}
			if response.Code != http.StatusAccepted || len(rows) != 1 {
				t.Fatalf("status=%d rows=%d body=%s", response.Code, len(rows), response.Body.String())
			}
			row := rows[0]
			if row.TriggeredBy == nil || *row.TriggeredBy != 31 || row.ActorPrincipalID == nil || *row.ActorPrincipalID != 31 || row.ActorTenantMembershipID == nil || *row.ActorTenantMembershipID != 1 || row.IssuedAuthorizationVersion == nil || *row.IssuedAuthorizationVersion != 1 || row.ExecutionAuthorizationID != nil {
				t.Fatalf("wrong origin: %#v", row)
			}
		})
	}
}

func TestTaskExecuteGaussianSplatKSplatReturnsPendingAndRejectsActiveExecution(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTaskProviderHandlerTestDB(t)
	ksplatRepo := repository.NewGaussianSplatKSplatRepository(db)
	taskExecRepo := commonExecution.NewTaskExecutionRepository(db)
	taskSvc := service.NewGaussianSplatKSplatTaskService(ksplatRepo)
	task := &models.GaussianSplatKSplatTask{
		TenantID: 1,
		Name:     "gaussian splat KSplat execution contract",
		Enabled:  true,
		Config:   commonModels.JSONMap{"invalid": true},
	}
	if err := ksplatRepo.CreateTask(context.Background(), task); err != nil {
		t.Fatalf("create gaussian splat KSplat task: %v", err)
	}

	handler := NewTaskProviderHandler(nil, nil, nil, nil, taskExecRepo)
	handler.SetGaussianSplatKSplatTaskService(taskSvc)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		setTenantAuthContextForTest(c, 1, 1)
		c.Next()
	})
	router.POST("/tasks/:task_type/:id/execute", handler.ProviderTaskExecute)

	path := "/tasks/" + commonExecution.TaskTypeGaussianSplatKSplatGeneration + "/" + strconv.FormatUint(uint64(task.ID), 10) + "/execute"
	parentExecutionID := createTaskProviderParentExecution(t, taskExecRepo, 1, commonExecution.TriggerTypeManual)
	body := `{"source":"orchestrator","parent_execution_id":"` + parentExecutionID + `"}`
	first := executeTaskProviderRequest(t, router, path, body)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first execute status = %d, want 202; body=%s", first.Code, first.Body.String())
	}
	var accepted TaskExecuteResponse
	if err := json.Unmarshal(first.Body.Bytes(), &accepted); err != nil {
		t.Fatalf("decode first execute response: %v", err)
	}
	if accepted.ExecutionID == "" || accepted.Status != commonExecution.ExecutionStatusPending {
		t.Fatalf("first execute response = %#v, want pending execution", accepted)
	}

	second := executeTaskProviderRequest(t, router, path, body)
	if second.Code != http.StatusConflict {
		t.Fatalf("second execute status = %d, want 409; body=%s", second.Code, second.Body.String())
	}
	assertStandardErrorResponse(t, second.Body.Bytes())
}

func TestTaskExecutePointCloudCOPCReturnsPendingAndRejectsActiveExecution(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := newTaskProviderHandlerTestDB(t)
	copcRepo := repository.NewPointCloudCOPCRepository(db)
	taskExecRepo := commonExecution.NewTaskExecutionRepository(db)
	taskSvc := service.NewPointCloudCOPCTaskService(copcRepo)
	task := &models.PointCloudCOPCTask{
		TenantID: 1, Name: "point cloud COPC execution contract", Enabled: true,
		Config: commonModels.JSONMap{"invalid": true},
	}
	if err := copcRepo.CreateTask(context.Background(), task); err != nil {
		t.Fatalf("create point cloud COPC task: %v", err)
	}
	handler := NewTaskProviderHandler(nil, nil, nil, nil, taskExecRepo)
	handler.SetPointCloudCOPCTaskService(taskSvc)
	router := gin.New()
	router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, 1, 1); c.Next() })
	router.POST("/tasks/:task_type/:id/execute", handler.ProviderTaskExecute)
	path := "/tasks/" + commonExecution.TaskTypePointCloudCOPCGeneration + "/" + strconv.FormatUint(uint64(task.ID), 10) + "/execute"

	parentExecutionID := createTaskProviderParentExecution(t, taskExecRepo, 1, commonExecution.TriggerTypeManual)
	body := `{"source":"orchestrator","parent_execution_id":"` + parentExecutionID + `"}`
	first := executeTaskProviderRequest(t, router, path, body)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first execute status = %d, want 202; body=%s", first.Code, first.Body.String())
	}
	var accepted TaskExecuteResponse
	if err := json.Unmarshal(first.Body.Bytes(), &accepted); err != nil {
		t.Fatalf("decode first execute response: %v", err)
	}
	if accepted.ExecutionID == "" || accepted.Status != commonExecution.ExecutionStatusPending {
		t.Fatalf("first execute response = %#v, want pending execution", accepted)
	}
	second := executeTaskProviderRequest(t, router, path, body)
	if second.Code != http.StatusConflict {
		t.Fatalf("second execute status = %d, want 409; body=%s", second.Code, second.Body.String())
	}
	assertStandardErrorResponse(t, second.Body.Bytes())
}

func TestDecodeEmbeddingExecutionRequestRejectsUnknownFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/embedding_executions", strings.NewReader(`{
		"scope":"item",
		"target":{"item_id":7},
		"bucket":"legacy"
	}`))

	_, err := decodeEmbeddingExecutionRequest(c)
	if err == nil {
		t.Fatal("decodeEmbeddingExecutionRequest error is nil, want unknown field error")
	}
	if !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("error = %v, want unknown field error", err)
	}
}

func TestDecodeTileCacheTaskRequestRejectsScheduleFields(t *testing.T) {
	for _, body := range []string{
		`{"name":"tile cache","schedule":"0 * * * *","config":{}}`,
		`{"name":"tile cache","next_run_at":"2026-07-17T12:00:00Z","config":{}}`,
	} {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/vector_tile_cache_tasks", strings.NewReader(body))

		_, err := decodeTileCacheTaskRequest(c)
		if err == nil || !strings.Contains(err.Error(), "unknown field") {
			t.Fatalf("decode tile cache task body %s error = %v, want unknown field", body, err)
		}
	}
}

func assertListedTaskTypeValues(t *testing.T, router *gin.Engine, path string, want []string) {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("%s status = %d, want %d, body=%s", path, w.Code, http.StatusOK, w.Body.String())
	}

	var resp struct {
		Data []struct {
			TaskType string `json:"task_type"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("%s decode response: %v; body=%s", path, err, w.Body.String())
	}
	if len(resp.Data) != len(want) {
		t.Fatalf("%s data len = %d, want %d; body=%s", path, len(resp.Data), len(want), w.Body.String())
	}
	for i, item := range resp.Data {
		if item.TaskType != want[i] {
			t.Fatalf("%s data[%d].task_type = %s, want %s; body=%s", path, i, item.TaskType, want[i], w.Body.String())
		}
	}
}

func assertUnifiedTaskTypeSet(t *testing.T, router *gin.Engine, path string, want map[string]bool) {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("%s status = %d, want %d, body=%s", path, w.Code, http.StatusOK, w.Body.String())
	}
	var resp TaskListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("%s decode response: %v; body=%s", path, err, w.Body.String())
	}
	if len(resp.Items) != len(want) {
		t.Fatalf("%s items len = %d, want %d; body=%s", path, len(resp.Items), len(want), w.Body.String())
	}
	for _, item := range resp.Items {
		if !want[item.TaskType] {
			t.Fatalf("%s unexpected task_type %q; body=%s", path, item.TaskType, w.Body.String())
		}
	}
}

func assertStandardErrorResponse(t *testing.T, body []byte) {
	t.Helper()

	var resp map[string]any
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode error response: %v; body=%s", err, string(body))
	}
	if _, ok := resp["error"]; !ok {
		t.Fatalf("error response missing error field: %s", string(body))
	}
	if _, ok := resp["status"]; ok {
		t.Fatalf("error response contains legacy status field: %s", string(body))
	}
	if _, ok := resp["message"]; ok {
		t.Fatalf("error response contains legacy message field: %s", string(body))
	}
}

func newTaskProviderHandlerTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)

	if err := db.Exec("ATTACH DATABASE ':memory:' AS manager").Error; err != nil {
		t.Fatalf("attach manager schema: %v", err)
	}
	ensureDerivedTaskDefinitionTestTables(t, db)
	if err := db.Exec(`CREATE TABLE manager.vector_tile_cache (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		task_id INTEGER,
		status TEXT NOT NULL DEFAULT 'ready',
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create vector_tile_cache table: %v", err)
	}
	if err := db.Exec(`CREATE TABLE manager.vector_materialized_view (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		task_id INTEGER,
		status TEXT NOT NULL DEFAULT 'ready',
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create vector_materialized_view table: %v", err)
	}
	if err := db.Exec(`CREATE TABLE manager.embedding_tasks (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		name TEXT NOT NULL,
		description TEXT,
		enabled BOOLEAN,
		last_execution_id TEXT,
		last_execution_status TEXT,
		last_run_at DATETIME,
		next_run_at DATETIME,
		schedule TEXT,
		created_by INTEGER,
		config JSON,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create embedding_tasks table: %v", err)
	}
	if err := db.Exec(`CREATE TABLE manager.raster_cog (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		task_id INTEGER,
		status TEXT NOT NULL DEFAULT 'ready',
		metadata JSON,
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create raster_cog table: %v", err)
	}
	if err := db.Exec(`CREATE TABLE manager.model_3d_glb (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		item_fingerprint TEXT NOT NULL,
		item_id INTEGER,
		locator TEXT,
		task_id INTEGER,
		last_execution_id TEXT,
		source_engine_id INTEGER NOT NULL,
		source_format TEXT NOT NULL,
		source_size_bytes INTEGER,
		storage_ref TEXT NOT NULL,
		file_name TEXT,
		size_bytes INTEGER,
		content_url TEXT,
		status TEXT NOT NULL,
		metadata JSON,
		error_message TEXT,
		created_by INTEGER,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create model_3d_glb table: %v", err)
	}
	if err := db.Exec(`CREATE TABLE manager.model3d_tiles (
		id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, item_fingerprint TEXT NOT NULL,
		item_id INTEGER, locator TEXT, task_id INTEGER, last_execution_id TEXT, source_engine_id INTEGER,
		source_format TEXT, source_size_bytes INTEGER, target_format TEXT, storage_ref TEXT,
		manifest_ref TEXT, file_count INTEGER, size_bytes INTEGER, status TEXT, metadata JSON,
		error_message TEXT, created_by INTEGER, created_at DATETIME, updated_at DATETIME, deleted_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create model3d_tiles table: %v", err)
	}
	if err := db.Exec(`CREATE TABLE manager.gaussian_splat_ksplat (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		item_fingerprint TEXT NOT NULL,
		item_id INTEGER,
		locator TEXT,
		task_id INTEGER,
		last_execution_id TEXT,
		source_engine_id INTEGER NOT NULL,
		source_format TEXT NOT NULL,
		source_size_bytes INTEGER,
		storage_ref TEXT NOT NULL,
		file_name TEXT,
		size_bytes INTEGER,
		content_url TEXT,
		status TEXT NOT NULL,
		metadata JSON,
		error_message TEXT,
		created_by INTEGER,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create gaussian_splat_ksplat table: %v", err)
	}
	if err := db.Exec(`CREATE TABLE manager.point_cloud_copc (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		item_fingerprint TEXT NOT NULL,
		item_id INTEGER,
		locator TEXT,
		task_id INTEGER,
		last_execution_id TEXT,
		source_engine_id INTEGER NOT NULL,
		source_format TEXT NOT NULL,
		source_size_bytes INTEGER,
		storage_ref TEXT NOT NULL,
		file_name TEXT,
		size_bytes INTEGER,
		content_url TEXT,
		status TEXT NOT NULL,
		metadata JSON,
		error_message TEXT,
		created_by INTEGER,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create point_cloud_copc table: %v", err)
	}
	if err := db.Exec(`CREATE TABLE manager.pptx_pdf (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tenant_id INTEGER NOT NULL,
		item_fingerprint TEXT NOT NULL,
		artifact_variant TEXT NOT NULL,
		source_version TEXT NOT NULL,
		source_engine_id INTEGER NOT NULL,
		item_id INTEGER NOT NULL,
		locator TEXT NOT NULL,
		task_id INTEGER,
		last_execution_id TEXT,
		storage_ref TEXT NOT NULL,
		file_name TEXT NOT NULL,
		size_bytes INTEGER NOT NULL,
		page_count INTEGER NOT NULL,
		content_url TEXT,
		status TEXT NOT NULL,
		metadata JSON,
		error_message TEXT,
		created_by INTEGER,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error; err != nil {
		t.Fatalf("create pptx_pdf table: %v", err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatalf("ensure SQLite execution store: %v", err)
	}
	return db
}

type rasterCOGAbsentMeta struct{}

func (rasterCOGAbsentMeta) GetItemSnapshot(context.Context, uint, uint, uint, string) (*commonModels.MetaItem, error) {
	return nil, commonAPI.ErrNotFound
}

func TestEmbeddingRequestsWithoutVectorStorage(t *testing.T) {
	h := NewTaskProviderHandler(nil, nil, nil, nil, nil)
	e := NewEmbeddingHandler(nil)
	for _, probe := range []struct {
		name    string
		handler gin.HandlerFunc
		method  string
		url     string
	}{
		{"embedding result", e.ListEmbeddings, http.MethodGet, "/probe/embedding/17"},
		{"explicit task list", h.ListTasks, http.MethodGet, "/probe/embedding/17?task_type=embedding"},
		{"task detail", h.TaskDetail, http.MethodGet, "/probe/embedding/17"},
		{"task creation", h.CreateEmbeddingTask, http.MethodPost, "/probe/embedding/17"},
	} {
		t.Run(probe.name, func(t *testing.T) {
			router := gin.New()
			router.Handle(probe.method, "/probe/:task_type/:id", probe.handler)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(probe.method, probe.url, nil))
			var body struct {
				Code string `json:"error_code"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusServiceUnavailable || body.Code != "vector_storage_unavailable" {
				t.Fatalf("response %d %q", w.Code, w.Body.String())
			}
		})
	}
}
