package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	_ "github.com/addp/common/engine/plugins/minio"
	"github.com/addp/common/execution"
	"github.com/addp/common/taskprovider"
	"github.com/addp/manager/internal/models"
	"github.com/addp/manager/internal/repository"
	"github.com/addp/manager/internal/service"
	"github.com/gin-gonic/gin"
)

func TestSegmentationProviderBindsOnlyExecutionSource(t *testing.T) {
	const saved = "addp://engine/12/path/images/original.tif?type=object&item_id=13"
	const upstream = "addp://engine/9/path/images/new.tif?type=object"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/system/engines/9", "/api/v1/system/engines/8", "/api/v1/system/engines/7":
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/system/engines/")
			tenant := 1
			if id == "8" {
				tenant = 2
			}
			fmt.Fprintf(w, `{"id":%s,"tenant_id":%d,"engine_type":"minio","version":5,"is_builtin":%t,"lifecycle_state":"active","connection_status":"online"}`, id, tenant, id == "7")
		case "/api/v1/meta/items/23":
			http.Error(w, "internal dependency error", 500)
		case "/api/v1/meta/items/by-catalog-path", "/api/v1/meta/items/21", "/api/v1/meta/items/22":
			if r.URL.Path == "/api/v1/meta/items/by-catalog-path" && (r.URL.Query().Get("catalog_path") != "images/new.tif" || r.URL.Query().Get("engine_id") != "9") {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, `{"id":21,"tenant_id":1,"engine_id":9,"item_type":"object","full_name":"images/new.tif","attributes":{"item":{"layout":"single","format":"tiff","data_type":"media"},"storage":{"physical_path":"images/new.tif"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	tokens := client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) { return "test-token", nil })
	meta := client.NewMetaClient(server.URL, tokens)
	metadata := service.NewMetadataService(nil, client.NewSystemClient(server.URL, tokens), meta, nil, nil)
	db := newTaskProviderHandlerTestDB(t)
	runs := execution.NewTaskExecutionRepository(db)
	repo := repository.NewImageSegmentationTaskRepository(db)
	image := service.NewImageSegmentationService(metadata, nil, nil, nil, nil)
	handler := NewTaskProviderHandler(nil, nil, nil, nil, runs)
	handler.SetImageSegmentationTaskService(service.NewImageSegmentationTaskService(repo, runs, image, meta))
	composition, err := authorizationfacts.NewScannedFileCompositionBoundary("tiff", "single", []authorizationfacts.FileCompositionRef{
		{Target: plugin.ObjectItemPath(12, "images", "original.tif"), Role: "image", Primary: true, Required: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	config := execution.ImageSegmentationConfig{
		Text: "building", ModelProfileID: "fixed",
		Source: execution.ImageSegmentationSource{Locator: saved, EngineID: 12, EngineVersion: 2, ItemID: 13, ItemFingerprint: "original", Composition: *composition},
		Target: execution.ImageSegmentationTarget{Locator: "addp://engine/12/path/results/out.geojson?type=object", EngineID: 12, EngineVersion: 2, Path: plugin.ObjectItemPath(12, "results", "out.geojson")},
	}
	task := models.TaskDefinition{TenantID: 1, TaskType: execution.TaskTypeImageSegmentation, Name: "Buildings"}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &task.Config); err != nil {
		t.Fatal(err)
	}
	if err = db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, 1, 1); c.Next() })
	router.GET("/provider/:task_type/:id", handler.ProviderTaskDetail)
	router.GET("/user/:task_type/:id", handler.TaskDetail)
	router.POST("/provider/:task_type/:id", handler.ProviderTaskExecute)
	router.POST("/user/:task_type/:id", handler.TaskExecute)
	path := fmt.Sprintf("/image_segmentation/%d", task.ID)
	for _, base := range []string{"/provider", "/user"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", base+path, nil))
		var detail map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &detail) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		contract, err := taskprovider.ParseExecutionContract(detail["execution_contract"])
		if err != nil {
			t.Fatal(err)
		}
		bind := map[string]any{"source_locator": "{{prepare.outputs.save.resource.locator}}"}
		bindErr := taskprovider.ValidateExecutionParameters(contract.InputSchema, bind, taskprovider.ParameterValidationOptions{AllowTemplateStrings: true})
		if base == "/provider" {
			if bindErr != nil || contract.InputDefaults["source_locator"] != saved || contract.InputUISchema["source_locator"] == nil {
				t.Fatal(contract, bindErr)
			}
		} else if bindErr == nil || len(contract.InputDefaults) > 0 {
			t.Fatal("interactive API accepted an override")
		}
	}
	parent := createTaskProviderParentExecution(t, runs, 1, execution.TriggerTypeManual)
	submit := func(params string) *httptest.ResponseRecorder {
		return executeTaskProviderRequest(t, router, "/provider"+path, fmt.Sprintf(`{"source":"orchestrator","parent_execution_id":%q,"parameters":%s}`, parent, params))
	}
	if w := executeTaskProviderRequest(t, router, "/user"+path, fmt.Sprintf(`{"parameters":{"source_locator":%q}}`, upstream)); w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, bad := range []string{
		`{"source_locator":null}`,
		`{"source_locator":""}`,
		`{"source_locator":" "}`,
		`{"text":"other"}`,
		`{"model_profile_id":"other"}`,
		`{"target_name":"other.geojson"}`,
		`{"source_locator":"addp://engine/9/path/images/missing.tif?type=object"}`,
		`{"source_locator":"addp://engine/9/path/images/new.tif?type=object&item_id=21&item_id=22"}`,
		`{"source_locator":"addp://engine/7/path/images/new.tif?type=object"}`,
	} {
		if w := submit(bad); w.Code != 400 {
			t.Fatalf("parameters %s, status %d body %s", bad, w.Code, w.Body.String())
		}
	}
	if w := submit(`{"source_locator":"addp://engine/8/path/images/new.tif?type=object"}`); w.Code != 403 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := submit(fmt.Sprintf(`{"source_locator":"%s&item_id=22"}`, upstream)); w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := submit(fmt.Sprintf(`{"source_locator":"%s&item_id=23"}`, upstream)); w.Code != 503 || strings.Contains(w.Body.String(), "internal dependency error") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := executeTaskProviderRequest(t, router, "/provider"+path, fmt.Sprintf(`{"source":"orchestrator","parent_execution_id":%q,"trigger_type":"scheduled","parameters":{"source_locator":%q}}`, parent, upstream)); w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, locator := range []string{upstream, upstream + "&item_id=21", ""} {
		params := "{}"
		if locator != "" {
			params = fmt.Sprintf(`{"source_locator":%q}`, locator)
		}
		w := submit(params)
		var reply TaskExecuteResponse
		if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &reply) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		run, err := runs.GetByExecutionID(t.Context(), reply.ExecutionID, 1)
		if err != nil || run == nil || run.ActorPrincipalID == nil || *run.ActorPrincipalID != 41 || run.ParentExecutionID == nil || *run.ParentExecutionID != parent {
			t.Fatal(run, err)
		}
		payload, _ := json.Marshal(run.ExecutionConfig)
		var frozen execution.ImageSegmentationConfig
		if err = json.Unmarshal(payload, &frozen); err != nil {
			t.Fatal(err)
		}
		if frozen.Text != config.Text || frozen.ModelProfileID != config.ModelProfileID || frozen.Target.Locator != "addp://engine/12/path/results/out-"+reply.ExecutionID+".geojson?type=object" {
			t.Fatal(frozen)
		}
		if locator == "" {
			if !reflect.DeepEqual(frozen.Source, config.Source) {
				t.Fatal("default source changed", frozen.Source)
			}
		} else if frozen.Source.Locator != upstream+"&item_id=21" || frozen.Source.EngineID != 9 || frozen.Source.EngineVersion != 5 || frozen.Source.ItemID != 21 || frozen.Source.ItemFingerprint == config.Source.ItemFingerprint {
			t.Fatal(frozen.Source)
		}
		if err = db.Model(run).Update("status", execution.ExecutionStatusSuccess).Error; err != nil {
			t.Fatal(err)
		}
	}
}
