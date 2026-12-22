package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/format"
	commonModels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
	"github.com/google/uuid"
)

func TestPreprocessWorkflowParamsDerivesTableSourceFromLocator(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 12, "postgresql")
	workflow := map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":       "load_roads",
				"operator": "load",
				"params": map[string]interface{}{
					"source_type": "table",
					"locator":     "addp://engine/12/path/public/roads?type=table&item_id=99",
				},
				"depends_on": []interface{}{},
			},
		},
	}

	got, err := svc.preprocessWorkflowParams(context.Background(), 7, "geopython_workflow", workflow)
	if err != nil {
		t.Fatalf("preprocessWorkflowParams() error = %v", err)
	}

	params := firstTaskParams(t, got)
	if _, ok := params["locator"]; ok {
		t.Fatalf("locator should be removed before runtime params: %#v", params)
	}
	if params["schema"] != "public" || params["table"] != "roads" {
		t.Fatalf("schema/table = %v/%v, want public/roads", params["schema"], params["table"])
	}
	assertConnectionInfo(t, params, "postgresql")
	originalParams := firstTaskParams(t, workflow)
	if originalParams["locator"] == nil || originalParams["connection_info"] != nil {
		t.Fatalf("original workflow was mutated: %#v", originalParams)
	}
}

func TestWorkflowSourceFormatFollowsDeclaredRuntimeParameters(t *testing.T) {
	for _, engineType := range []string{"geopython_workflow", "spark_workflow"} {
		for _, resourceType := range []string{"file", "object"} {
			t.Run(engineType+"/"+resourceType, func(t *testing.T) {
				spec, ok := workflowOperatorAdapterSpecFor(engineType, "load")
				if !ok {
					t.Fatal("load adapter missing")
				}
				params := map[string]interface{}{"locator": "addp://engine/3/path/sources/source.geojson?type=" + resourceType}
				if _, err := deriveWorkflowResourceParams(params, spec); err != nil {
					t.Fatal(err)
				}
				if engineType == "spark_workflow" {
					if params["format"] != "geojson" {
						t.Fatalf("Spark source format = %#v", params["format"])
					}
				} else if _, exists := params["format"]; exists {
					t.Fatal("GeoPython load received an undeclared format parameter")
				}
			})
		}
	}
}

func TestPreprocessWorkflowParamsDerivesSuperMapPostgisSourceFromLocator(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 12, "postgresql")
	workflow := map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":       "open_postgis",
				"operator": "datasource.open_postgis",
				"params": map[string]interface{}{
					"locator":   "addp://engine/12/path/public/%E7%A4%BA%E4%BE%8B%E6%95%B0%E6%8D%AE?type=table&item_id=99",
					"read_only": true,
				},
				"depends_on": []interface{}{},
			},
		},
	}

	got, err := svc.preprocessWorkflowParams(context.Background(), 7, "supermap_workflow", workflow)
	if err != nil {
		t.Fatalf("preprocessWorkflowParams() error = %v", err)
	}

	params := firstTaskParams(t, got)
	if _, ok := params["locator"]; ok {
		t.Fatalf("locator should be removed before runtime params: %#v", params)
	}
	if params["schema"] != "public" || params["table"] != "示例数据" {
		t.Fatalf("schema/table = %v/%v, want public/示例数据", params["schema"], params["table"])
	}
	if params["read_only"] != true {
		t.Fatalf("read_only should be preserved: %#v", params)
	}
	assertConnectionInfo(t, params, "postgresql")
}

func TestPreprocessWorkflowParamsDerivesSuperMapPostgisTargetFromParentLocator(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 12, "postgresql")
	workflow := map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":       "open_postgis_output",
				"operator": "datasource.open_postgis",
				"params": map[string]interface{}{
					"target_parent_locator": "addp://engine/12/path/analytics?type=schema&node_id=31",
					"target_name":           "buffer_result",
					"read_only":             false,
				},
				"depends_on": []interface{}{},
			},
		},
	}

	got, targets, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "supermap_workflow", workflow)
	if err != nil {
		t.Fatalf("preprocessWorkflowParamsWithTargets() error = %v", err)
	}

	params := firstTaskParams(t, got)
	if _, ok := params["target_parent_locator"]; ok {
		t.Fatalf("target_parent_locator should be removed before runtime params: %#v", params)
	}
	if params["schema"] != "analytics" || params["table"] != "buffer_result" {
		t.Fatalf("schema/table = %v/%v, want analytics/buffer_result", params["schema"], params["table"])
	}
	if params["read_only"] != false {
		t.Fatalf("read_only should be preserved: %#v", params)
	}
	assertConnectionInfo(t, params, "postgresql")
	if len(targets) != 1 || targets[0].Locator != "addp://engine/12/path/analytics/buffer_result?type=table" {
		t.Fatalf("targets = %#v, want table target locator", targets)
	}
}

func TestPreprocessWorkflowParamsDerivesSuperMapUdbxTargetFromNFSDirectory(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		3: {
			ID:             3,
			Name:           "test-nfs",
			EngineType:     "nfs",
			LifecycleState: "active",
			ConnectionInfo: commonModels.ConnectionInfo{
				"server":      "nfs.local",
				"export_path": "/exports/addp",
			},
		},
	})
	workflow := map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":       "create_udbx",
				"operator": "datasource.create",
				"params": map[string]interface{}{
					"target_parent_locator": "addp://engine/3/path/project/supermap?type=directory&node_id=18",
					"target_name":           "analysis.udbx",
					"alias":                 "analysis",
				},
				"depends_on": []interface{}{},
			},
		},
	}

	got, targets, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "supermap_workflow", workflow)
	if err != nil {
		t.Fatalf("preprocessWorkflowParamsWithTargets() error = %v", err)
	}

	params := firstTaskParams(t, got)
	if params["path"] != "project/supermap/analysis.udbx" {
		t.Fatalf("path = %v, want project/supermap/analysis.udbx", params["path"])
	}
	assertConnectionInfo(t, params, "nfs")
	conn := params["connection_info"].(map[string]interface{})
	if conn["server"] != "nfs.local" || conn["export_path"] != "/exports/addp" {
		t.Fatalf("connection_info = %#v, want dynamic NFS binding facts", conn)
	}
	if len(targets) != 1 || targets[0].Locator != "addp://engine/3/path/project/supermap/analysis.udbx?type=file" {
		t.Fatalf("targets = %#v, want file target locator", targets)
	}
}

func TestPreprocessWorkflowParamsDerivesTableTargetFromParentLocator(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 7, "postgresql")
	workflow := map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":       "save_result",
				"operator": "save",
				"params": map[string]interface{}{
					"target_parent_locator": "addp://engine/7/path/analytics?type=schema&node_id=23",
					"target_name":           "result_table",
				},
				"depends_on": []interface{}{},
			},
		},
	}

	got, err := svc.preprocessWorkflowParams(context.Background(), 7, "geopython_workflow", workflow)
	if err != nil {
		t.Fatalf("preprocessWorkflowParams() error = %v", err)
	}

	params := firstTaskParams(t, got)
	if _, ok := params["target_parent_locator"]; ok {
		t.Fatalf("target_parent_locator should be removed before runtime params: %#v", params)
	}
	if _, ok := params["target_name"]; ok {
		t.Fatalf("target_name should be removed before runtime params: %#v", params)
	}
	if params["schema"] != "analytics" || params["table"] != "result_table" {
		t.Fatalf("schema/table = %v/%v, want analytics/result_table", params["schema"], params["table"])
	}
	assertConnectionInfo(t, params, "postgresql")
}

func TestPreprocessWorkflowParamsDerivesFileSourceFromLocator(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 3, "nfs")
	workflow := map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":       "load_file",
				"operator": "load",
				"params": map[string]interface{}{
					"source_type": "file",
					"locator":     "addp://engine/3/path/data/roads.csv?type=file&item_id=45",
				},
				"depends_on": []interface{}{},
			},
		},
	}

	got, err := svc.preprocessWorkflowParams(context.Background(), 7, "geopython_workflow", workflow)
	if err != nil {
		t.Fatalf("preprocessWorkflowParams() error = %v", err)
	}

	params := firstTaskParams(t, got)
	if _, ok := params["locator"]; ok {
		t.Fatalf("locator should be removed before runtime params: %#v", params)
	}
	if params["path"] != "data/roads.csv" {
		t.Fatalf("path = %v, want data/roads.csv", params["path"])
	}
	assertConnectionInfo(t, params, "nfs")
}

func TestPreprocessWorkflowParamsDerivesObjectSourceAsSparkPath(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 4, "minio")
	workflow := map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":       "load_object",
				"operator": "load",
				"params": map[string]interface{}{
					"source_type": "file",
					"locator":     "addp://engine/4/path/addp/lake/roads.parquet?type=object&item_id=46",
				},
				"depends_on": []interface{}{},
			},
		},
	}

	got, err := svc.preprocessWorkflowParams(context.Background(), 7, "spark_workflow", workflow)
	if err != nil {
		t.Fatalf("preprocessWorkflowParams() error = %v", err)
	}

	params := firstTaskParams(t, got)
	if params["path"] != "s3a://addp/lake/roads.parquet" {
		t.Fatalf("path = %v, want s3a://addp/lake/roads.parquet", params["path"])
	}
	if params["format"] != "parquet" {
		t.Fatalf("object format = %#v, want parquet", params["format"])
	}
	assertConnectionInfo(t, params, "minio")
}

func TestPreprocessWorkflowParamsDerivesFileTargetFromParentLocator(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 3, "nfs")
	workflow := map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":       "save_file",
				"operator": "save",
				"params": map[string]interface{}{
					"target_parent_locator": "addp://engine/3/path/output/reports?type=directory&node_id=31",
					"target_name":           "result.csv",
				},
				"depends_on": []interface{}{},
			},
		},
	}

	for _, workflowEngineType := range []string{"geopython_workflow"} {
		t.Run(workflowEngineType, func(t *testing.T) {
			got, err := svc.preprocessWorkflowParams(context.Background(), 7, workflowEngineType, workflow)
			if err != nil {
				t.Fatalf("preprocessWorkflowParams() error = %v", err)
			}

			params := firstTaskParams(t, got)
			if params["path"] != "output/reports/result.csv" {
				t.Fatalf("path = %v, want output/reports/result.csv", params["path"])
			}
			assertConnectionInfo(t, params, "nfs")

		})
	}
}
func TestPreprocessWorkflowParamsDerivesObjectTargetFromBucketLocator(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 4, "minio")
	svc.resolver.executionID = uuid.MustParse("aac163d5-d39f-42b4-a894-078cb451ab89")
	workflow := map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":       "save_object",
				"operator": "save",
				"params": map[string]interface{}{
					"target_parent_locator": "addp://engine/4/path/addp?type=bucket&node_id=32",
					"target_name":           "result/订单 汇总__v1.parquet",
				},
				"depends_on": []interface{}{},
			},
		},
	}

	got, targets, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "spark_workflow", workflow)
	if err != nil {
		t.Fatalf("preprocessWorkflowParams() error = %v", err)
	}

	params := firstTaskParams(t, got)
	encodedName := "%E8%AE%A2%E5%8D%95%20%E6%B1%87%E6%80%BB__v1.parquet"
	wantPath := "addp/result/" + encodedName + "/" + encodedName + "__5cd4Ew0VZU4tPm3L7oXf17__n01"
	if params["path"] != "s3a://"+wantPath || params["mode"] != "create" || params["format"] != "parquet" {
		t.Fatalf("unexpected MinIO result params: %#v", params)
	}
	if len(targets) != 1 || targets[0].Locator != "addp://engine/4/path/"+wantPath+"?type=object" ||
		targets[0].TaskID != "save_object" || targets[0].Layout != "whole" || targets[0].WriteMode != "create" {
		t.Fatalf("unexpected MinIO result target: %#v", targets)
	}
	assertConnectionInfo(t, params, "minio")

	firstTaskParams(t, workflow)["target_name"] = strings.Repeat("界", 170)
	if _, targets, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "spark_workflow", workflow); err == nil || len(targets) != 0 {
		t.Fatalf("oversized MinIO result path = %#v, %v", targets, err)
	}
}

func TestPreprocessWorkflowParamsRequiresTargetNameWithParentLocator(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 7, "postgresql")
	workflow := map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":       "save_result",
				"operator": "save",
				"params": map[string]interface{}{
					"target_parent_locator": "addp://engine/7/path/analytics?type=schema&node_id=23",
				},
				"depends_on": []interface{}{},
			},
		},
	}

	if _, err := svc.preprocessWorkflowParams(context.Background(), 7, "geopython_workflow", workflow); err == nil {
		t.Fatal("preprocessWorkflowParams() error = nil, want target_name error")
	}
}

func TestSparkWholeScopeUsesMetaFormatAndIndependentExecutionDirectories(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 4, "minio")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer addp_at_develop" || r.URL.Query().Get("catalog_path") != "addp/results/orders" {
			t.Errorf("unexpected Meta facts request: %s", r.URL)
		}
		_ = json.NewEncoder(w).Encode(commonModels.MetaItem{EngineID: 4, TenantID: 7, FullName: "addp/results/orders",
			Attributes: map[string]interface{}{"item": map[string]interface{}{"data_type": "table", "format": "parquet", "layout": "whole"}}})
	}))
	defer server.Close()
	svc.service.SetMetaClient(commonClient.NewMetaClient(server.URL, staticServiceTokenSource("addp_at_develop")))
	definition := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "load", "operator": "load", "params": map[string]interface{}{"source_type": "file", "locator": "addp://engine/4/path/addp/results/orders?type=object"}}}}
	prepared, err := svc.preprocessWorkflowParams(context.Background(), 7, "spark_workflow", definition)
	if err != nil || firstTaskParams(t, prepared)["format"] != "parquet" {
		t.Fatalf("whole scope preparation = %#v, %v", prepared, err)
	}
	definition = map[string]interface{}{"tasks": []interface{}{
		map[string]interface{}{"id": "first", "operator": "save", "params": map[string]interface{}{"target_parent_locator": "addp://engine/4/path/addp/results?type=prefix", "target_name": "orders"}},
		map[string]interface{}{"id": "second", "operator": "save", "params": map[string]interface{}{"target_parent_locator": "addp://engine/4/path/addp/results?type=prefix", "target_name": "orders"}},
	}}
	svc.resolver.executionID = uuid.UUID{15: 1}
	_, first, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "spark_workflow", definition)
	if err != nil || len(first) != 2 ||
		!strings.HasSuffix(first[0].Locator, "/orders__0000000000000000000001__n01?type=object") ||
		!strings.HasSuffix(first[1].Locator, "/orders__0000000000000000000001__n02?type=object") ||
		first[0].Layout != "whole" || first[0].WriteMode != "create" {
		t.Fatalf("independent node outputs = %#v, %v", first, err)
	}
	_, repeated, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "spark_workflow", definition)
	if err != nil || len(repeated) != 2 || repeated[0].Locator != first[0].Locator || repeated[1].Locator != first[1].Locator {
		t.Fatalf("repeated preparation of the same execution = %#v, %v", repeated, err)
	}
	svc.resolver.executionID = uuid.UUID{15: 2}
	_, second, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "spark_workflow", definition)
	if err != nil || len(second) != 2 ||
		!strings.HasSuffix(second[0].Locator, "/orders__0000000000000000000002__n01?type=object") ||
		!strings.HasSuffix(second[1].Locator, "/orders__0000000000000000000002__n02?type=object") {
		t.Fatalf("successive execution outputs = %#v, %v", second, err)
	}
	for _, mode := range []string{"overwrite", "append"} {
		firstTaskParams(t, definition)["mode"] = mode
		if _, err := svc.preprocessWorkflowParams(context.Background(), 7, "spark_workflow", definition); err == nil {
			t.Fatalf("MinIO mode %s was accepted", mode)
		}
	}
}

func TestPreprocessWorkflowParamsRejectsDirectEngineID(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 7, "postgresql")
	workflow := map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":       "load_legacy",
				"operator": "load",
				"params": map[string]interface{}{
					"source_type": "table",
					"engine_id":   float64(7),
					"schema":      "public",
					"table":       "roads",
				},
				"depends_on": []interface{}{},
			},
		},
	}

	if _, err := svc.preprocessWorkflowParams(context.Background(), 7, "geopython_workflow", workflow); err == nil {
		t.Fatal("preprocessWorkflowParams() error = nil, want direct engine_id error")
	}
}

func TestPreprocessWorkflowParamsRejectsLocatorForUndeclaredOperator(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 12, "postgresql")
	workflow := map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":       "buffer_roads",
				"operator": "buffer",
				"params": map[string]interface{}{
					"locator": "addp://engine/12/path/public/roads?type=table&item_id=99",
				},
				"depends_on": []interface{}{},
			},
		},
	}

	_, err := svc.preprocessWorkflowParams(context.Background(), 7, "geopython_workflow", workflow)
	if err == nil || !strings.Contains(err.Error(), "未声明 Develop Adapter Spec") {
		t.Fatalf("preprocessWorkflowParams() error = %v, want undeclared adapter spec error", err)
	}
}

func TestPreprocessWorkflowParamsRejectsOperatorAdapterFromDifferentRuntime(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 12, "postgresql")
	workflow := map[string]interface{}{
		"tasks": []interface{}{
			map[string]interface{}{
				"id":       "open_postgis",
				"operator": "datasource.open_postgis",
				"params": map[string]interface{}{
					"locator": "addp://engine/12/path/public/roads?type=table&item_id=99",
				},
				"depends_on": []interface{}{},
			},
		},
	}

	_, err := svc.preprocessWorkflowParams(context.Background(), 7, "geopython_workflow", workflow)
	if err == nil || !strings.Contains(err.Error(), "未声明 Develop Adapter Spec") {
		t.Fatalf("preprocessWorkflowParams() error = %v, want runtime-specific adapter spec error", err)
	}
}

func TestPreprocessWorkflowParamsRejectsMissingTasks(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 7, "postgresql")
	workflow := map[string]interface{}{
		"step1": map[string]interface{}{
			"operator": "load",
			"params":   map[string]interface{}{},
		},
	}

	if _, err := svc.preprocessWorkflowParams(context.Background(), 7, "geopython_workflow", workflow); err == nil {
		t.Fatal("preprocessWorkflowParams() error = nil, want missing tasks error")
	}
}

func TestPreprocessWorkflowParamsRejectsEmptyTasks(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 7, "postgresql")
	workflow := map[string]interface{}{
		"tasks": []interface{}{},
	}

	if _, err := svc.preprocessWorkflowParams(context.Background(), 7, "geopython_workflow", workflow); err == nil {
		t.Fatal("preprocessWorkflowParams() error = nil, want empty tasks error")
	}
}

func TestWorkflowRuntimeEngineIDMapsSparkClusterID(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		34: testEngine(34, "spark", true),
	})
	cfg := models.WorkflowExecutionConfig{
		EngineSpecific: map[string]interface{}{
			"spark_cluster_id": float64(34),
		},
	}

	got, err := svc.workflowRuntimeEngineID(7, "spark_workflow", cfg)
	if err != nil {
		t.Fatalf("workflowRuntimeEngineID(7, ) error = %v", err)
	}
	if got != uint(34) {
		t.Fatalf("runtime engine_id = %#v, want 34", got)
	}
}

func TestWorkflowRuntimeEngineIDMapsSparkClusterIDString(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		34: testEngine(34, "spark", true),
	})
	cfg := models.WorkflowExecutionConfig{
		EngineSpecific: map[string]interface{}{
			"spark_cluster_id": "34",
		},
	}

	got, err := svc.workflowRuntimeEngineID(7, "spark_workflow", cfg)
	if err != nil {
		t.Fatalf("workflowRuntimeEngineID(7, ) error = %v", err)
	}
	if got != uint(34) {
		t.Fatalf("runtime engine_id = %#v, want 34", got)
	}
}

func TestWorkflowRuntimeEngineIDRejectsOfflineSparkCluster(t *testing.T) {
	offline := testEngine(34, "spark", true)
	offline.ConnectionStatus = commonModels.EngineConnectionOffline
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{34: offline})
	cfg := models.WorkflowExecutionConfig{
		EngineSpecific: map[string]interface{}{"spark_cluster_id": float64(34)},
	}

	if _, err := svc.workflowRuntimeEngineID(7, "spark_workflow", cfg); err == nil || !strings.Contains(err.Error(), "当前不可用") {
		t.Fatalf("workflowRuntimeEngineID() error = %v, want offline rejection", err)
	}
}

func TestWorkflowRuntimeEngineIDRequiresSparkClusterIDForSparkWorkflow(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, nil)
	cfg := models.WorkflowExecutionConfig{}

	if _, err := svc.workflowRuntimeEngineID(7, "spark_workflow", cfg); err == nil {
		t.Fatal("workflowRuntimeEngineID(7, ) error = nil, want missing spark_cluster_id error")
	}
}

func TestWorkflowRuntimeEngineIDRejectsSparkClusterIDForNonSparkWorkflow(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, nil)
	cfg := models.WorkflowExecutionConfig{
		EngineSpecific: map[string]interface{}{
			"spark_cluster_id": float64(34),
		},
	}

	if _, err := svc.workflowRuntimeEngineID(7, "geopython_workflow", cfg); err == nil {
		t.Fatal("workflowRuntimeEngineID(7, ) error = nil, want non-spark workflow error")
	}
}

func TestWorkflowRuntimeEngineIDRejectsInvalidSparkClusterID(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, nil)
	cfg := models.WorkflowExecutionConfig{
		EngineSpecific: map[string]interface{}{
			"spark_cluster_id": float64(0),
		},
	}

	if _, err := svc.workflowRuntimeEngineID(7, "spark_workflow", cfg); err == nil {
		t.Fatal("workflowRuntimeEngineID(7, ) error = nil, want invalid spark_cluster_id error")
	}
}

func TestWorkflowRuntimeEngineIDRejectsNonSparkRuntimeEngine(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		34: testEngine(34, "postgresql", true),
	})
	cfg := models.WorkflowExecutionConfig{
		EngineSpecific: map[string]interface{}{
			"spark_cluster_id": float64(34),
		},
	}

	if _, err := svc.workflowRuntimeEngineID(7, "spark_workflow", cfg); err == nil {
		t.Fatal("workflowRuntimeEngineID(7, ) error = nil, want non-spark runtime engine error")
	}
}

func TestWorkflowRuntimeEngineIDRejectsInactiveSparkRuntimeEngine(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		34: testEngine(34, "spark", false),
	})
	cfg := models.WorkflowExecutionConfig{
		EngineSpecific: map[string]interface{}{
			"spark_cluster_id": float64(34),
		},
	}

	if _, err := svc.workflowRuntimeEngineID(7, "spark_workflow", cfg); err == nil {
		t.Fatal("workflowRuntimeEngineID(7, ) error = nil, want inactive spark runtime engine error")
	}
}

func TestToWorkflowResponseIncludesRuntimeExecutionTime(t *testing.T) {
	executionTime := 12.5
	resp := toWorkflowResponse(&plugin.WorkflowExecuteResult{
		Status:          "success",
		ExecutionID:     "runtime-exec-1",
		ExecutionTimeMs: &executionTime,
		Result: map[string]interface{}{
			"final_result": map[string]interface{}{"value": 42},
			"all_results": map[string]interface{}{
				"task1": map[string]interface{}{"value": 42},
			},
		},
	})

	if resp.ExecutionTimeMs == nil || *resp.ExecutionTimeMs != executionTime {
		t.Fatalf("execution_time_ms = %#v, want %v", resp.ExecutionTimeMs, executionTime)
	}
	if resp.FinalResult != `{"value":42}` {
		t.Fatalf("final_result = %q, want encoded JSON", resp.FinalResult)
	}
	if resp.AllResults["task1"] != `{"value":42}` {
		t.Fatalf("all_results.task1 = %q, want encoded JSON", resp.AllResults["task1"])
	}
}

func TestWorkflowRuntimeStatusSummaryKeepsDiagnosticFieldsOnly(t *testing.T) {
	executionTime := 32.25
	summary := workflowRuntimeStatusSummary(&plugin.WorkflowExecutionStatus{
		Status:          "success",
		ExecutionID:     "runtime-exec-1",
		Result:          map[string]interface{}{"large": "payload"},
		AllResults:      map[string]interface{}{"task1": "payload"},
		Message:         "finished",
		TaskOrder:       []string{"load", "save"},
		Error:           "warning",
		ErrorCode:       "RUNTIME_WARNING",
		Details:         "diagnostic details",
		Progress:        100,
		StartedAt:       "2026-06-24T10:00:00Z",
		ExecutionTimeMs: &executionTime,
		Raw:             map[string]interface{}{"task_status": "legacy"},
	})

	if summary["status"] != "success" {
		t.Fatalf("status = %v, want success", summary["status"])
	}
	if summary["runtime_execution_id"] != "runtime-exec-1" {
		t.Fatalf("runtime_execution_id = %v, want runtime execution id", summary["runtime_execution_id"])
	}
	if _, ok := summary["execution_id"]; ok {
		t.Fatalf("summary should not include ambiguous execution_id: %#v", summary)
	}
	if summary["progress"] != 100 {
		t.Fatalf("progress = %v, want 100", summary["progress"])
	}
	if summary["execution_time_ms"] != executionTime {
		t.Fatalf("execution_time_ms = %v, want %v", summary["execution_time_ms"], executionTime)
	}
	if _, ok := summary["result"]; ok {
		t.Fatalf("summary should not include full result: %#v", summary)
	}
	if _, ok := summary["all_results"]; ok {
		t.Fatalf("summary should not include all_results: %#v", summary)
	}
	if _, ok := summary["raw"]; ok {
		t.Fatalf("summary should not include raw runtime payload: %#v", summary)
	}
}

func TestExecuteWorkflowSendsCanonicalSparkHTTPRuntimeRequest(t *testing.T) {
	runtime := newWorkflowRuntimeContractServer(t, "spark_workflow")
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		91: {
			ID: 91, Name: "test-spark-workflow", EngineType: "spark_workflow", IsBuiltin: true, RuntimeRegistrar: "addp-spark", LifecycleState: "active",
			ConnectionInfo: runtime.connectionInfo,
			Capabilities:   workflowRuntimeCapabilitiesForTest(t, "spark_workflow"),
		},
		34: testEngine(34, "spark", true),
	})

	resp, err := svc.ExecuteWorkflow(
		context.Background(),
		7,
		map[string]interface{}{"tasks": []interface{}{map[string]interface{}{
			"id": "contract", "operator": "contract_op", "params": map[string]interface{}{}, "depends_on": []interface{}{},
		}}},
		nil,
		`{"engine_id":91,"engine_specific":{"spark_cluster_id":34}}`,
	)
	if err != nil {
		t.Fatalf("ExecuteWorkflow() error = %v", err)
	}
	if resp.Status != "success" || resp.ExecutionID != "runtime-contract-exec" {
		t.Fatalf("response = %#v, want successful runtime execution", resp)
	}
	if runtime.captured["engine_id"] != float64(34) {
		t.Fatalf("top-level engine_id = %#v, want 34: %#v", runtime.captured["engine_id"], runtime.captured)
	}
	fields := runtime.captured["runtime"].(map[string]interface{})["spark_cluster"].(map[string]interface{})
	if len(fields) != 4 || fields["host"] != "localhost" || fields["port"] != float64(10000) || fields["execution_id"] == nil || fields["expires_at"] == nil {
		t.Fatalf("Spark dispatch = %v", fields)
	}
	assertCanonicalWorkflowRuntimeAuthorization(t, runtime.captured)
}

func TestSparkDispatchRequiresVerifiedBuiltinBeforeSendingToken(t *testing.T) {
	runtime := newWorkflowRuntimeContractServer(t, "spark_workflow")
	for _, target := range []commonModels.Engine{
		{IsBuiltin: true}, {IsBuiltin: false, RuntimeRegistrar: "addp-spark"}, {IsBuiltin: true, RuntimeRegistrar: "addp-meta"},
	} {
		target.ID, target.EngineType, target.LifecycleState = 91, "spark_workflow", "active"
		target.Capabilities, target.ConnectionInfo = workflowRuntimeCapabilitiesForTest(t, "spark_workflow"), runtime.connectionInfo
		svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{91: target, 34: testEngine(34, "spark", true)})
		_, err := svc.ExecuteWorkflow(context.Background(), 7, map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "contract", "operator": "contract_op", "params": map[string]interface{}{}}}}, nil, `{"engine_id":91,"engine_specific":{"spark_cluster_id":34}}`)
		if err == nil || !strings.Contains(err.Error(), "未经平台服务登记确认") || runtime.captured != nil {
			t.Fatalf("untrusted Spark endpoint: err=%v contacted=%v", err, runtime.captured != nil)
		}
	}
}

func TestSparkWorkflowMissingViewRequiresMatchingFailedRuntimeReceipt(t *testing.T) {
	for _, matches := range []bool{true, false} {
		t.Run(strconv.FormatBool(matches), func(t *testing.T) {
			id := uuid.NewString()
			status := map[string]interface{}{"status": "failed", "execution_id": id,
				"error_code": sparkSQLRelationNotFound, "error": "private raw diagnostic", "details": "private candidate view"}
			if !matches {
				status["error_code"] = "EXECUTION_FAILED"
			}
			runtime := newWorkflowRuntimeContractServer(t, "spark_workflow", status)
			svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
				91: {ID: 91, Name: "test-spark-workflow", EngineType: "spark_workflow", IsBuiltin: true, RuntimeRegistrar: "addp-spark", LifecycleState: "active",
					ConnectionInfo: runtime.connectionInfo, Capabilities: workflowRuntimeCapabilitiesForTest(t, "spark_workflow")},
				34: testEngine(34, "spark", true),
			})
			definition := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{
				"id": "contract", "operator": "contract_op", "params": map[string]interface{}{}, "depends_on": []interface{}{},
			}}}
			resp, err := svc.ExecuteWorkflow(t.Context(), 7, definition, nil, `{"engine_id":91,"engine_specific":{"spark_cluster_id":34}}`)
			if err == nil || !matches && resp != nil {
				t.Fatalf("response=%+v error=%v", resp, err)
			}
			if !matches {
				return
			}
			if resp == nil || resp.Status != "failed" || resp.ExecutionID != id {
				t.Fatalf("failed receipt not retained: %+v", resp)
			}
			encoded, marshalErr := json.Marshal(resp.RuntimeStatus)
			if marshalErr != nil || strings.Contains(string(encoded)+err.Error(), "private") {
				t.Fatalf("runtime error contents reached Develop: %s, %v", encoded, err)
			}
			details := executionFailureDetails("workflow", "execution_failed", err.Error(),
				map[string]interface{}{"runtime_status": resp.RuntimeStatus}, definition)
			diagnostic, _ := details["diagnostic"].(*commonExecution.FailureDiagnostic)
			if diagnostic == nil || diagnostic.Stage != "execution" || diagnostic.Reason != "table_not_found" || diagnostic.SQL != nil {
				t.Fatalf("unexpected missing view diagnostic: %+v", details)
			}
		})
	}
}

func workflowRuntimeCapabilitiesForTest(t *testing.T, engineType string) *commonModels.JSONString {
	t.Helper()
	payload, err := plugin.MarshalEngineCapabilities(plugin.NewWorkflowCapabilities(engineType, plugin.WorkflowRuntimeAPIAddpV1))
	if err != nil {
		t.Fatalf("marshal workflow capabilities: %v", err)
	}
	value := commonModels.JSONString(payload)
	return &value
}

func TestExecuteWorkflowOmitsTopLevelEngineIDForNonSparkHTTPRuntime(t *testing.T) {
	engineType := "test_http_workflow_contract"
	plugin.Register(plugin.NewHTTPWorkflowRuntimeProvider(engineType, "Test HTTP Workflow Runtime"))
	runtime := newWorkflowRuntimeContractServer(t, engineType)
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		92: {
			ID: 92, Name: "test-http-workflow", EngineType: engineType, LifecycleState: "active",
			ConnectionInfo: runtime.connectionInfo,
		},
	})

	resp, err := svc.ExecuteWorkflow(
		context.Background(),
		7,
		map[string]interface{}{"tasks": []interface{}{map[string]interface{}{
			"id": "contract", "operator": "contract_op", "params": map[string]interface{}{}, "depends_on": []interface{}{},
		}}},
		nil,
		`{"engine_id":92}`,
	)
	if err != nil {
		t.Fatalf("ExecuteWorkflow() error = %v", err)
	}
	if resp.Status != "success" || resp.ExecutionID != "runtime-contract-exec" {
		t.Fatalf("response = %#v, want successful runtime execution", resp)
	}
	if _, exists := runtime.captured["engine_id"]; exists {
		t.Fatalf("non-Spark runtime must not receive top-level engine_id: %#v", runtime.captured)
	}
	assertCanonicalWorkflowRuntimeAuthorization(t, runtime.captured)
}

func assertCanonicalWorkflowRuntimeAuthorization(t *testing.T, captured map[string]interface{}) {
	t.Helper()
	runtimeContext, ok := captured["runtime"].(map[string]interface{})
	if !ok {
		t.Fatalf("runtime context missing: %#v", captured)
	}
	if runtimeContext["tenant_id"] != float64(7) {
		t.Fatalf("runtime tenant_id = %#v, want 7", runtimeContext["tenant_id"])
	}
	authorization, ok := runtimeContext["execution_authorization"].(map[string]interface{})
	if !ok || authorization["id"] != float64(1) {
		t.Fatalf("runtime execution authorization missing: %#v", captured)
	}
	effects, ok := authorization["effects"].([]interface{})
	if !ok || len(effects) != 1 || effects[0] != "read" {
		t.Fatalf("authorization effects = %#v, want [read]", authorization["effects"])
	}
	if _, exists := captured["execution_authorization"]; exists {
		t.Fatalf("execution_authorization must not be flattened: %#v", captured)
	}
}

type workflowRuntimeContractServer struct {
	captured       map[string]interface{}
	connectionInfo commonModels.ConnectionInfo
}

func newWorkflowRuntimeContractServer(t *testing.T, engineType string, failure ...map[string]interface{}) *workflowRuntimeContractServer {
	t.Helper()
	fixture := &workflowRuntimeContractServer{}
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/operators":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status": "success",
				"operators": []map[string]interface{}{
					{
						"id": "contract_op", "name": "contract_op", "display_name": "Contract Operator",
						"engine_type": engineType, "category": "测试", "category_path": []string{"测试"},
						"description": "Canonical HTTP request contract", "execution_modes": []string{"workflow"},
						"effects": []string{"read"}, "parameters": []interface{}{},
						"output_ports": []map[string]interface{}{{"name": "default", "type": "object", "is_default": true}},
					},
				},
			})
		case "/api/workflow":
			if engineType == "spark_workflow" && r.Header.Get("Authorization") != "Bearer dispatch-test-token" {
				t.Error("missing Develop service bearer")
			}
			if err := json.NewDecoder(r.Body).Decode(&fixture.captured); err != nil {
				t.Errorf("decode workflow request: %v", err)
				http.Error(w, "invalid request", http.StatusBadRequest)
				return
			}
			if len(failure) == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "failed", "execution_id": failure[0]["execution_id"],
					"error_code": sparkSQLRelationNotFound, "error": "Spark workflow execution failed."})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status": "success", "execution_id": "runtime-contract-exec",
			})
		case "/api/executions/runtime-contract-exec":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status": "success", "execution_id": "runtime-contract-exec", "progress": 100,
			})
		default:
			if len(failure) == 1 && r.URL.Path == "/api/executions/"+failure[0]["execution_id"].(string) {
				_ = json.NewEncoder(w).Encode(failure[0])
				return
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(runtime.Close)

	host, port, err := net.SplitHostPort(strings.TrimPrefix(runtime.URL, "http://"))
	if err != nil {
		t.Fatalf("parse runtime URL: %v", err)
	}
	fixture.connectionInfo = commonModels.ConnectionInfo{"protocol": "http", "host": host, "port": port}
	return fixture
}

func TestExecuteWorkflowWaitsForAsyncRuntimeTerminalStatus(t *testing.T) {
	engineType := "test_async_workflow"
	runtime := &testWorkflowRuntimePlugin{
		engineType: engineType,
		statuses: []plugin.WorkflowExecutionStatus{
			{Status: "running", ExecutionID: "runtime-exec-1", Progress: 50},
			{
				Status:      "success",
				ExecutionID: "runtime-exec-1",
				Progress:    100,
				Result:      map[string]interface{}{"value": 42},
				AllResults: map[string]interface{}{
					"task1": map[string]interface{}{"value": 42},
				},
			},
		},
	}
	plugin.Register(runtime)

	previousPollInterval := workflowRuntimeStatusPollInterval
	workflowRuntimeStatusPollInterval = time.Millisecond
	t.Cleanup(func() {
		workflowRuntimeStatusPollInterval = previousPollInterval
	})

	svc := newWorkflowEngineServiceForTest(t, 91, engineType)
	resp, err := svc.ExecuteWorkflow(
		context.Background(),
		7,
		map[string]interface{}{
			"tasks": []interface{}{
				map[string]interface{}{
					"id":         "task1",
					"operator":   "async_op",
					"params":     map[string]interface{}{},
					"depends_on": []interface{}{},
				},
			},
		},
		nil,
		`{"engine_id":91}`,
	)
	if err != nil {
		t.Fatalf("ExecuteWorkflow() error = %v", err)
	}
	if resp.Status != "success" {
		t.Fatalf("status = %q, want success", resp.Status)
	}
	if resp.FinalResult != `{"value":42}` {
		t.Fatalf("final_result = %q, want status result JSON", resp.FinalResult)
	}
	if resp.AllResults["task1"] != `{"value":42}` {
		t.Fatalf("all_results.task1 = %q, want status all_results JSON", resp.AllResults["task1"])
	}
	if resp.RuntimeStatus["progress"] != 100 {
		t.Fatalf("runtime_status.progress = %v, want 100", resp.RuntimeStatus["progress"])
	}
	if runtime.statusCallCount() < 2 {
		t.Fatalf("status call count = %d, want async polling", runtime.statusCallCount())
	}
}

func TestExecuteWorkflowReturnsErrorForTerminalRuntimeFailure(t *testing.T) {
	engineType := "test_failed_workflow"
	runtime := &testWorkflowRuntimePlugin{
		engineType: engineType,
		statuses: []plugin.WorkflowExecutionStatus{
			{
				Status:      "failed",
				ExecutionID: "runtime-exec-1",
				Error:       "boom",
				ErrorCode:   "EXECUTION_FAILED",
				Details:     "runtime details",
			},
		},
	}
	plugin.Register(runtime)

	svc := newWorkflowEngineServiceForTest(t, 92, engineType)
	_, err := svc.ExecuteWorkflow(
		context.Background(),
		7,
		map[string]interface{}{
			"tasks": []interface{}{
				map[string]interface{}{
					"id":         "task1",
					"operator":   "async_op",
					"params":     map[string]interface{}{},
					"depends_on": []interface{}{},
				},
			},
		},
		nil,
		`{"engine_id":92}`,
	)
	if err == nil {
		t.Fatal("ExecuteWorkflow() error = nil, want terminal runtime failure")
	}
	if !strings.Contains(err.Error(), "EXECUTION_FAILED") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("error = %v, want runtime failure details", err)
	}
}

func TestConversionAdaptersDeriveAccessPlanV1(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		1: {
			ID: 1, Name: "business-nfs", EngineType: "nfs", LifecycleState: "active",
			ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/data"},
		},
		2: {
			ID: 2, Name: "business-minio", EngineType: "minio", LifecycleState: "active",
			ConnectionInfo: commonModels.ConnectionInfo{"endpoint": "minio:9000", "access_key": "key", "secret_key": "secret"},
		},
	})
	tests := []struct {
		engineType, operator, sourceName, targetName, sourceKind, targetKind, entrypoint, sourceFormat string
	}{
		{"model3d_workflow", "osgb_to_glb", "models/tile.osgb", "tile.glb", "file", "file", "", "osgb"},
		{"model3d_workflow", "gltf_to_glb", "models/scene.gltf", "scene.glb", "directory", "file", "scene.gltf", "gltf"},
		{"model3d_workflow", "fbx_to_glb", "models/scene.fbx", "scene.glb", "directory", "file", "scene.fbx", "fbx"},
		{"model3d_workflow", "obj_to_glb", "models/scene.obj", "scene.glb", "directory", "file", "scene.obj", "obj"},
		{"model3d_workflow", "stl_to_glb", "models/scene.stl", "scene.glb", "file", "file", "", "stl"},
		{"model3d_workflow", "dae_to_glb", "models/scene.dae", "scene.glb", "directory", "file", "scene.dae", "dae"},
		{"model3d_workflow", "3ds_to_glb", "models/scene.3ds", "scene.glb", "directory", "file", "scene.3ds", "3ds"},
		{"model3d_workflow", "max_to_glb", "models/scene.max", "scene.glb", "directory", "file", "scene.max", "max"},
		{"supermap_workflow", "sgm_to_osgb", "models/scene.sgm", "scene.osgb", "file", "file", "", "sgm"},
		{"document_workflow", "document_to_pdf", "documents/slides.pptx", "slides.pdf", "file", "file", "", "pptx"},
		{"model3d_workflow", "skp_to_glb", "models/scene.SKP", "scene.glb", "file", "file", "", "skp"},
		{"model3d_workflow", "ifc_to_glb", "models/building.ifc", "building.glb", "file", "file", "", "ifc"},
		{"model3d_workflow", "osgb_scene_to_3dtiles", "scenes/site_a", "site_a", "directory", "directory", "", "osgb_scene"},
		{"model3d_workflow", "gaussian_splat_to_ksplat", "models/cloud.splat", "cloud.ksplat", "file", "file", "", "splat"},
		{"pointcloud_workflow", "las_to_copc", "points/cloud.las", "cloud.copc.laz", "file", "file", "", "las"},
		{"pointcloud_workflow", "laz_to_copc", "points/cloud.laz", "cloud.copc.laz", "file", "file", "", "laz"},
		{"pointcloud_workflow", "e57_to_copc", "points/cloud.e57", "cloud.copc.laz", "file", "file", "", "e57"},
		{"pointcloud_workflow", "pcd_to_copc", "points/cloud.pcd", "cloud.copc.laz", "file", "file", "", "pcd"},
		{"pointcloud_workflow", "xyz_to_copc", "points/cloud.xyz", "cloud.copc.laz", "file", "file", "", "xyz"},
	}
	for _, tt := range tests {
		t.Run(tt.operator, func(t *testing.T) {
			workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{
				"id": "convert", "operator": tt.operator, "depends_on": []interface{}{},
				"params": map[string]interface{}{
					"locator":               "addp://engine/1/path/" + tt.sourceName + "?type=file&item_id=8",
					"target_parent_locator": "addp://engine/2/path/business/results?type=prefix",
					"target_name":           tt.targetName, "write_mode": "create",
				},
			}}}
			got, targets, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, tt.engineType, workflow)
			if err != nil {
				t.Fatalf("preprocess access plan: %v", err)
			}
			params := firstTaskParams(t, got)
			plan := params["access_plan"].(commonModels.JSONMap)
			if plan["schema_version"] != "addp.workflow.access-plan/v1" {
				t.Fatalf("schema_version = %#v", plan["schema_version"])
			}
			source := plan["source"].(commonModels.JSONMap)
			target := plan["target"].(commonModels.JSONMap)
			if source["kind"] != tt.sourceKind || source["format"] != tt.sourceFormat || stringParam(source, "entrypoint") != tt.entrypoint {
				t.Fatalf("source = %#v", source)
			}
			if tt.entrypoint == "" {
				if _, exists := source["entrypoint"]; exists {
					t.Fatalf("source should not include entrypoint: %#v", source)
				}
			}
			if target["kind"] != tt.targetKind || target["name"] != tt.targetName || target["write_mode"] != "create" {
				t.Fatalf("target = %#v", target)
			}
			if len(targets) != 1 || targets[0].EngineID != 2 {
				t.Fatalf("produced targets = %#v", targets)
			}
			encodedTarget, err := json.Marshal(targets[0])
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encodedTarget), "access_plan") || strings.Contains(string(encodedTarget), "secret_key") {
				t.Fatalf("produced target leaked execution access plan: %s", encodedTarget)
			}
			for _, publicName := range []string{"locator", "target_parent_locator", "target_name", "write_mode"} {
				if _, exists := params[publicName]; exists {
					t.Fatalf("public param %s leaked to runtime: %#v", publicName, params)
				}
			}
		})
	}
}

func TestConversionAdapterRejectsInfraTargetEngine(t *testing.T) {
	tenantID := uint(7)
	svc := newWorkflowEngineServiceWithRawEnginesForTest(t, map[uint]commonModels.Engine{
		1: {ID: 1, TenantID: &tenantID, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/data"}},
		2: {ID: 2, TenantID: nil, EngineType: "minio", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"endpoint": "minio:9000", "access_key": "key", "secret_key": "secret"}},
	})
	workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{
		"id": "convert", "operator": "las_to_copc", "depends_on": []interface{}{},
		"params": map[string]interface{}{
			"locator":               "addp://engine/1/path/points/cloud.las?type=file&item_id=8",
			"target_parent_locator": "addp://engine/2/path/infra/results?type=prefix",
			"target_name":           "cloud.copc.laz", "write_mode": "create",
		},
	}}}
	_, _, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), tenantID, "pointcloud_workflow", workflow)
	if err == nil || !strings.Contains(err.Error(), "target engine must be a tenant business engine") {
		t.Fatalf("error = %v, want infra target rejection", err)
	}
}

func TestConversionAdapterDerivesObjectStoreParentSource(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		3: {
			ID: 3, EngineType: "minio", LifecycleState: "active",
			ConnectionInfo: commonModels.ConnectionInfo{"endpoint": "minio:9000", "access_key": "key", "secret_key": "secret"},
		},
		4: {
			ID: 4, EngineType: "nfs", LifecycleState: "active",
			ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/business"},
		},
	})
	workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{
		"id": "convert", "operator": "gltf_to_glb", "depends_on": []interface{}{},
		"params": map[string]interface{}{
			"locator":               "addp://engine/3/path/bucket/prefix/model.gltf?type=object&item_id=8",
			"target_parent_locator": "addp://engine/4/path/models/output?type=directory",
			"target_name":           "model.glb", "write_mode": "create",
		},
	}}}
	got, _, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "model3d_workflow", workflow)
	if err != nil {
		t.Fatalf("preprocess object store parent source: %v", err)
	}
	plan := firstTaskParams(t, got)["access_plan"].(commonModels.JSONMap)
	source := plan["source"].(commonModels.JSONMap)
	access := source["access"].(commonModels.JSONMap)
	if source["kind"] != "directory" || source["entrypoint"] != "model.gltf" ||
		access["method"] != "object_store" || access["bucket"] != "bucket" || access["prefix"] != "prefix" {
		t.Fatalf("source = %#v", source)
	}
}

type workflowEngineServiceTestHarness struct {
	service  *WorkflowEngineService
	resolver *workflowEngineAccessResolver
}

func (h *workflowEngineServiceTestHarness) preprocessWorkflowParams(
	ctx context.Context,
	tenantID uint,
	workflowEngineType string,
	workflowDef map[string]interface{},
) (map[string]interface{}, error) {
	return h.service.preprocessWorkflowParams(ctx, tenantID, testWorkflowRuntimeEngine(workflowEngineType), workflowDef, h.resolver)
}

func (h *workflowEngineServiceTestHarness) preprocessWorkflowParamsWithTargets(
	ctx context.Context,
	tenantID uint,
	workflowEngineType string,
	workflowDef map[string]interface{},
) (map[string]interface{}, []WorkflowProducedTarget, error) {
	return h.service.preprocessWorkflowParamsWithTargets(ctx, tenantID, testWorkflowRuntimeEngine(workflowEngineType), workflowDef, h.resolver)
}

func (h *workflowEngineServiceTestHarness) workflowRuntimeEngineID(
	tenantID uint,
	engineType string,
	config models.WorkflowExecutionConfig,
) (uint, error) {
	return h.service.workflowRuntimeEngineID(context.Background(), tenantID, engineType, config, h.resolver)
}

func (h *workflowEngineServiceTestHarness) ExecuteWorkflow(
	ctx context.Context,
	tenantID uint,
	workflowDef map[string]interface{},
	inputData map[string]interface{},
	executionConfig string,
) (*WorkflowResponse, error) {
	authorization := &IssuedWorkflowExecutionAuthorization{
		AuthorizationID: 1,
		Effects:         []string{"read"},
		ExpiresAt:       time.Now().Add(time.Hour),
	}
	return h.service.executeWorkflowWithResolver(
		ctx, tenantID, uuid.New(), workflowDef, inputData, executionConfig, authorization, h.resolver,
	)
}

func newWorkflowEngineServiceForTest(t *testing.T, engineID uint, engineType string) *workflowEngineServiceTestHarness {
	t.Helper()
	return newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		engineID: {
			ID:             engineID,
			Name:           "test-engine",
			EngineType:     engineType,
			LifecycleState: "active",
			ConnectionInfo: commonModels.ConnectionInfo{
				"host":     "localhost",
				"port":     "5432",
				"user":     "addp",
				"password": "secret",
				"database": "addp",
			},
		},
	})
}

func newWorkflowEngineServiceWithEnginesForTest(t *testing.T, engines map[uint]commonModels.Engine) *workflowEngineServiceTestHarness {
	t.Helper()
	tenantID := uint(7)
	for id, engine := range engines {
		if engine.TenantID == nil && !engine.IsBuiltin {
			engine.TenantID = &tenantID
			engines[id] = engine
		}
	}
	return newWorkflowEngineServiceWithRawEnginesForTest(t, engines)
}

func newWorkflowEngineServiceWithRawEnginesForTest(t *testing.T, engines map[uint]commonModels.Engine) *workflowEngineServiceTestHarness {
	t.Helper()
	cached := make(map[uint]*commonModels.Engine, len(engines))
	for id, engine := range engines {
		if engine.ConnectionStatus == "" {
			engine.ConnectionStatus = commonModels.EngineConnectionOnline
		}
		if engine.Capabilities == nil {
			if registered, err := plugin.Get(engine.EngineType); err == nil {
				value, err := plugin.MarshalEngineCapabilities(registered.Capabilities())
				if err != nil {
					t.Fatal(err)
				}
				jsonValue := commonModels.JSONString(value)
				engine.Capabilities = &jsonValue
			} else if strings.HasSuffix(engine.EngineType, "_workflow") {
				engine.Capabilities = testWorkflowRuntimeEngine(engine.EngineType).Capabilities
			}
		}
		copy := engine
		cached[id] = &copy
	}
	authorization := &IssuedWorkflowExecutionAuthorization{AuthorizationID: 1, ExpiresAt: time.Now().Add(time.Hour)}
	workflowService := NewWorkflowEngineService(commonClient.NewSystemServiceClient("http://system.invalid", staticServiceTokenSource("dispatch-test-token"), nil))
	metaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/meta/items/by-catalog-path" {
			http.NotFound(w, r)
			return
		}
		id, _ := strconv.ParseUint(r.URL.Query().Get("engine_id"), 10, 32)
		name := r.URL.Query().Get("catalog_path")
		_ = json.NewEncoder(w).Encode(commonModels.MetaItem{EngineID: uint(id), TenantID: 7, FullName: name,
			Attributes: map[string]interface{}{"item": map[string]interface{}{"data_type": "table", "format": string(format.DetectFormat(name, nil)), "layout": "single"}}})
	}))
	t.Cleanup(metaServer.Close)
	workflowService.SetMetaClient(commonClient.NewMetaClient(metaServer.URL, staticServiceTokenSource("addp_at_develop")))
	workflowService.SetProtectionGate(allowDevelopProtectionGate{})
	return &workflowEngineServiceTestHarness{
		service: workflowService,
		resolver: &workflowEngineAccessResolver{
			tenantID: 7, executionID: uuid.New(), authorization: authorization, engines: cached,
		},
	}
}

func testEngine(id uint, engineType string, active bool) commonModels.Engine {
	lifecycleState := commonModels.EngineLifecycleDisabled
	if active {
		lifecycleState = commonModels.EngineLifecycleActive
	}
	return commonModels.Engine{
		ID:             id,
		Name:           "test-" + engineType,
		EngineType:     engineType,
		LifecycleState: lifecycleState,
		ConnectionInfo: commonModels.ConnectionInfo{
			"host": "localhost",
			"port": "10000",
		},
	}
}

type testWorkflowRuntimePlugin struct {
	engineType string
	mu         sync.Mutex
	statuses   []plugin.WorkflowExecutionStatus
	calls      int
}

func (p *testWorkflowRuntimePlugin) Type() string { return p.engineType }

func (p *testWorkflowRuntimePlugin) DisplayName() string { return "Test Workflow Runtime" }

func (p *testWorkflowRuntimePlugin) EngineOrigin() string { return "extension" }

func (p *testWorkflowRuntimePlugin) TestConnection(ctx context.Context, connInfo plugin.ConnectionInfo) error {
	return nil
}

func (p *testWorkflowRuntimePlugin) ValidateConnectionInfo(connInfo plugin.ConnectionInfo) error {
	return nil
}

func (p *testWorkflowRuntimePlugin) DefaultPort() int { return 0 }

func (p *testWorkflowRuntimePlugin) RequiredFields() []string { return nil }

func (p *testWorkflowRuntimePlugin) SensitiveFields() []string { return nil }

func (p *testWorkflowRuntimePlugin) Capabilities() plugin.EngineCapabilities {
	return plugin.EngineCapabilities{}
}

func (p *testWorkflowRuntimePlugin) RuntimeEndpoint(ctx context.Context, connInfo plugin.ConnectionInfo) (string, error) {
	return "", nil
}

func (p *testWorkflowRuntimePlugin) ListOperators(ctx context.Context, connInfo plugin.ConnectionInfo) ([]plugin.OperatorDescriptor, error) {
	return []plugin.OperatorDescriptor{
		{
			ID:             "async_op",
			Name:           "async_op",
			DisplayName:    "Async Operator",
			EngineType:     p.engineType,
			Category:       "测试",
			CategoryPath:   []string{"测试"},
			Description:    "Async operator for tests",
			ExecutionModes: []string{"workflow"},
			Effects:        []string{"read"},
			Parameters:     []plugin.ParameterDescriptor{},
			OutputPorts: []plugin.OutputPortDescriptor{
				{Name: "default", Type: "object", IsDefault: true},
			},
		},
	}, nil
}

func (p *testWorkflowRuntimePlugin) ExecuteWorkflow(ctx context.Context, connInfo plugin.ConnectionInfo, req plugin.WorkflowExecuteRequest) (*plugin.WorkflowExecuteResult, error) {
	return &plugin.WorkflowExecuteResult{Status: "running", ExecutionID: "runtime-exec-1"}, nil
}

func (p *testWorkflowRuntimePlugin) InvokeOperator(ctx context.Context, connInfo plugin.ConnectionInfo, operatorName string, req plugin.OperatorInvokeRequest) (*plugin.OperatorInvokeResult, error) {
	return nil, fmt.Errorf("not implemented")
}

func (p *testWorkflowRuntimePlugin) GetExecutionStatus(ctx context.Context, connInfo plugin.ConnectionInfo, executionID string) (*plugin.WorkflowExecutionStatus, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	index := p.calls
	if index >= len(p.statuses) {
		index = len(p.statuses) - 1
	}
	p.calls++
	status := p.statuses[index]
	return &status, nil
}

func (p *testWorkflowRuntimePlugin) statusCallCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func firstTaskParams(t *testing.T, workflow map[string]interface{}) map[string]interface{} {
	t.Helper()
	tasks, ok := workflow["tasks"].([]interface{})
	if !ok || len(tasks) == 0 {
		t.Fatalf("tasks missing in workflow: %#v", workflow)
	}
	task, ok := tasks[0].(map[string]interface{})
	if !ok {
		t.Fatalf("task has unexpected type: %T", tasks[0])
	}
	params, ok := task["params"].(map[string]interface{})
	if !ok {
		t.Fatalf("params has unexpected type: %T", task["params"])
	}
	return params
}

func assertConnectionInfo(t *testing.T, params map[string]interface{}, engineType string) {
	t.Helper()
	if _, ok := params["engine_id"]; ok {
		t.Fatalf("engine_id should be replaced by connection_info: %#v", params)
	}
	conn, ok := params["connection_info"].(map[string]interface{})
	if !ok {
		t.Fatalf("connection_info missing or wrong type: %#v", params["connection_info"])
	}
	if conn["engine_type"] != engineType {
		t.Fatalf("connection_info.engine_type = %v, want %s", conn["engine_type"], engineType)
	}
}

func uintText(value uint) string {
	if value == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for value > 0 {
		i--
		digits[i] = byte('0' + value%10)
		value /= 10
	}
	return string(digits[i:])
}

func TestRasterAdaptersResolveIndependentSourceAndTarget(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		1: {ID: 1, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/data"}},
		2: {ID: 2, EngineType: "minio", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"endpoint": "target:9000", "access_key": "target-key", "secret_key": "target-secret"}},
	})

	metaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(commonModels.MetaItem{EngineID: 1, TenantID: 7, FullName: "image.tif", Attributes: commonModels.JSONMap{"item": map[string]interface{}{"refs": []interface{}{map[string]interface{}{"role": "auxiliary_metadata", "path": "image.tif.aux.xml"}}}}})
	}))
	defer metaServer.Close()
	svc.service.SetMetaClient(commonClient.NewMetaClient(metaServer.URL, staticServiceTokenSource("addp_at_develop")))
	workflow := map[string]interface{}{"tasks": []interface{}{
		map[string]interface{}{"id": "load", "operator": "raster_load", "depends_on": []interface{}{}, "params": map[string]interface{}{"locator": "addp://engine/1/path/image.tif?type=file&item_id=8", "source_crs": "EPSG:4326"}},
		map[string]interface{}{"id": "save", "operator": "raster_save", "depends_on": []interface{}{"load"}, "params": map[string]interface{}{"input_raster": map[string]interface{}{"$ref": "load"}, "target_parent_locator": "addp://engine/2/path/business/results?type=prefix", "target_name": "image.cog.tif", "write_mode": "create", "profile": "cog"}},
	}}
	result, targets, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "geopython_workflow", workflow)
	if err != nil {
		t.Fatal(err)
	}
	tasks, _ := workflowTasksFromInterface(result["tasks"])
	loadParams := tasks[0]["params"].(map[string]interface{})
	saveParams := tasks[1]["params"].(map[string]interface{})
	sourcePlan := loadParams["access_plan"].(commonModels.JSONMap)
	source := sourcePlan["source"].(commonModels.JSONMap)
	companions := source["related_files"].([]interface{})
	companion := companions[0].(commonModels.JSONMap)
	if len(companions) != 1 || companion["role"] != "auxiliary_metadata" || companion["access"].(commonModels.JSONMap)["path"] != "/data/image.tif.aux.xml" {
		t.Fatalf("PAM missing from runtime plan: %#v", source)
	}
	targetPlan := saveParams["access_plan"].(commonModels.JSONMap)
	if sourcePlan["source"] == nil || sourcePlan["target"] != nil || targetPlan["source"] != nil || targetPlan["target"] == nil {
		t.Fatalf("invalid separate plans: %#v %#v", sourcePlan, targetPlan)
	}
	if loadParams["source_crs"] != "EPSG:4326" || saveParams["profile"] != "cog" || saveParams["input_raster"] == nil {
		t.Fatalf("domain parameters lost: %#v %#v", loadParams, saveParams)
	}
	if len(targets) != 1 || targets[0].TaskID != "save" || targets[0].WriteMode != "create" {
		t.Fatalf("unstable output: %#v", targets)
	}
	if targets[0].Locator != "addp://engine/2/path/business/results/image.cog.tif?type=object" {
		t.Fatalf("locator: %s", targets[0].Locator)
	}
}

func TestRasterConversionRejectsRuntimePlanAndUnsupportedFormat(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		1: {ID: 1, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/data"}},
	})
	for _, params := range []map[string]interface{}{
		{"access_plan": commonModels.JSONMap{}},
		{"locator": "addp://engine/1/path/image.csv?type=file&item_id=8"},
	} {
		workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "load", "operator": "raster_load", "depends_on": []interface{}{}, "params": params}}}
		if _, _, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "geopython_workflow", workflow); err == nil {
			t.Fatalf("unsafe raster source accepted: %#v", params)
		}
	}
}

func TestRasterAdapterPreservesNativeRasterIdentityInSourceOnlyPlan(t *testing.T) {
	for _, spec := range []struct{ extension, format string }{{"img", "img"}, {"jp2", "jpeg2000"}, {"j2k", "jpeg2000"}} {
		t.Run(spec.extension, func(t *testing.T) {
			svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
				1: {ID: 1, EngineType: "nfs", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"mount_path": "/data"}},
			})
			workflow := map[string]interface{}{"tasks": []interface{}{
				map[string]interface{}{"id": "load", "operator": "raster_load", "depends_on": []interface{}{}, "params": map[string]interface{}{"locator": "addp://engine/1/path/image." + spec.extension + "?type=file&item_id=8"}},
			}}
			result, targets, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "geopython_workflow", workflow)
			if err != nil {
				t.Fatal(err)
			}
			tasks, _ := workflowTasksFromInterface(result["tasks"])
			params := tasks[0]["params"].(map[string]interface{})
			plan := params["access_plan"].(commonModels.JSONMap)
			source := plan["source"].(commonModels.JSONMap)
			if source["format"] != spec.format || source["kind"] != "file" || plan["target"] != nil || len(targets) != 0 {
				t.Fatalf("invalid IMG source plan: %+v", plan)
			}
		})
	}
}

func TestPreprocessWorkflowHDFSReadOnly(t *testing.T) {
	info := commonModels.ConnectionInfo{"webhdfs_endpoint": "http://namenode:9870", "rpc_uri": "hdfs://namenode:8020", "root_path": "/addp", "authentication": "simple", "user": "reader"}
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{3: {ID: 3, Name: "test-hdfs", Version: 9, EngineType: "hdfs", LifecycleState: "active", ConnectionInfo: info}})
	for _, extension := range []string{"csv", "json", "parquet"} {
		t.Run(extension, func(t *testing.T) {
			workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "load_hdfs", "operator": "load", "params": map[string]interface{}{"source_type": "file", "locator": "addp://engine/3/path/samples/orders." + extension + "?type=file&item_id=99"}, "depends_on": []interface{}{}}}}
			got, err := svc.preprocessWorkflowParams(context.Background(), 7, "spark_workflow", workflow)
			if err != nil {
				t.Fatal(err)
			}
			params := firstTaskParams(t, got)
			if params["path"] != "hdfs://namenode:8020/addp/samples/orders."+extension {
				t.Fatalf("native path=%#v", params)
			}
			if params["format"] != extension {
				t.Fatalf("format = %#v, want %s", params["format"], extension)
			}
			assertConnectionInfo(t, params, "hdfs")
			paths := svc.resolver.sourceReads[3].Paths
			if paths[len(paths)-1].StringPath() != "samples/orders."+extension {
				t.Fatal("read set must use the relative file identity")
			}
			original := firstTaskParams(t, workflow)
			if original["locator"] == nil || original["path"] != nil {
				t.Fatal("saved locator was mutated")
			}
			if original["format"] != nil {
				t.Fatal("derived format was saved into the task")
			}
		})
	}
	r := svc.resolver
	if r.addFileRead(3, "samples/*.csv") == nil || r.addFileRead(3, "samples/orders.csv") != nil || len(r.sourceReads[3].Paths) != 3 {
		t.Fatal("invalid or repeated HDFS reference")
	}
	lease := commonExecution.Lease{ExecutionID: r.executionID.String(), TenantID: 7, Attempt: 2, Token: uuid.NewString()}
	checks := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body commonClient.DevelopQueryReadRequest
		if req.URL.Path != "/api/v1/system/engine-access/read-observations/develop-query" || json.NewDecoder(req.Body).Decode(&body) != nil || body.Validate() != nil || body.ExecutionID != lease.ExecutionID || body.AuthorizationID != "1" || body.LeaseToken != lease.Token || body.Attempt != 2 || body.EngineID != "3" || body.EngineVersion != "9" || len(body.ReadSet.Paths) != 3 {
			t.Error("lost HDFS source or execution identity")
			w.WriteHeader(400)
			return
		}
		checks++
		if checks > 1 {
			w.WriteHeader(403)
			return
		}
		now := time.Now()
		_ = json.NewEncoder(w).Encode(commonClient.DevelopQueryReadObservation{ObservedAt: now, ExpiresAt: now.Add(time.Minute)})
	}))
	defer server.Close()
	r.systemService = commonClient.NewSystemServiceClient(server.URL, staticServiceTokenSource("addp_at_develop"), nil)
	if r.checkSourceReads(t.Context()) == nil {
		t.Fatal("missing workflow lease accepted")
	}
	bad := lease
	bad.Token = ""
	if err := r.checkSourceReads(commonExecution.ContextWithLease(t.Context(), bad)); err != commonClient.ErrDevelopQueryReadDenied || checks != 0 {
		t.Fatalf("invalid lease cannot prove System denial: %v", err)
	}
	ctx := commonExecution.ContextWithLease(t.Context(), lease)
	if err := r.checkSourceReads(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.checkSourceReads(ctx); err != errWorkflowSourceDenied || checks != 2 {
		t.Fatalf("withdrawal did not stop delivery: %v", err)
	}
	workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "save_hdfs", "operator": "save", "params": map[string]interface{}{"target_type": "file", "target_parent_locator": "addp://engine/3/path/samples?type=directory&node_id=18", "target_name": "result.parquet"}, "depends_on": []interface{}{}}}}
	if _, err := svc.preprocessWorkflowParams(context.Background(), 7, "spark_workflow", workflow); err == nil || !strings.Contains(err.Error(), "接入能力") {
		t.Fatalf("read-only target accepted: %v", err)
	}
}

func TestPreprocessWorkflowElasticsearchIndexLocator(t *testing.T) {
	svc := newWorkflowEngineServiceWithEnginesForTest(t, map[uint]commonModels.Engine{
		3: {ID: 3, EngineType: "elasticsearch", LifecycleState: "active", ConnectionInfo: commonModels.ConnectionInfo{"endpoint": "http://es:9200", "user": "reader", "password": "secret"}},
	})
	workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "load_es", "operator": "load", "params": map[string]interface{}{"locator": "addp://engine/3/path/orders.v1?type=index&item_id=99", "array_fields": []interface{}{"tags"}}}}}
	got, err := svc.preprocessWorkflowParams(context.Background(), 7, "spark_workflow", workflow)
	if err != nil {
		t.Fatal(err)
	}
	params := firstTaskParams(t, got)
	if params["index"] != "orders.v1" || params["source_type"] != "index" || params["locator"] != nil {
		t.Fatalf("incorrect derived index: %#v", params)
	}
	assertConnectionInfo(t, params, "elasticsearch")
	if set := svc.resolver.sourceReads[3]; set == nil || len(set.Paths) != 1 || !plugin.IsExactIndexPath(set.Paths[0]) || set.Paths[0].StringPath() != "orders.v1" {
		t.Fatal("workflow lost exact index read")
	}
	if original := firstTaskParams(t, workflow); original["index"] != nil || original["connection_info"] != nil || original["locator"] == nil {
		t.Fatalf("saved task mutated: %#v", original)
	}
	if _, err := svc.preprocessWorkflowParams(context.Background(), 7, "geopython_workflow", workflow); err == nil {
		t.Fatal("GeoPython accepted ES index")
	}
	firstTaskParams(t, workflow)["index"] = "private"
	if _, err := svc.preprocessWorkflowParams(context.Background(), 7, "spark_workflow", workflow); err == nil {
		t.Fatal("direct runtime index accepted")
	}
}

func TestSparkSaveTargetEngineConstraintMatchesRuntimeInstance(t *testing.T) {
	runtime := testWorkflowRuntimeEngine("spark_workflow")
	parameters := publicOperatorParameters(runtime, commonModels.OperatorDescriptor{ID: "save"})
	picker := parameterByName(t, parameters, "target_resource")
	if !slices.Equal(picker.UIConfig["engine_types"].([]string), workflowStorageAccess(runtime).WriteEngineTypes) {
		t.Fatal("picker does not project runtime storage access")
	}
	for _, parameter := range workflowSaveAdapterSpec("save").PublicParameters {
		if _, exists := parameter.UIConfig["engine_types"]; exists {
			t.Fatal("adapter owns a connector whitelist")
		}
	}
}

func TestSparkSaveRejectsUnsupportedTargetBeforeRuntimeDispatch(t *testing.T) {
	for _, engineType := range []string{"oracle", "mongodb", "elasticsearch", "nfs", "hdfs"} {
		t.Run(engineType, func(t *testing.T) {
			svc := newWorkflowEngineServiceForTest(t, 7, engineType)
			workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{
				"id": "save_result", "operator": "save", "params": map[string]interface{}{
					"target_parent_locator": "addp://engine/7/path/output?type=database",
					"target_name":           "result_table",
				},
			}}}
			_, targets, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "spark_workflow", workflow)
			if err == nil || !strings.Contains(err.Error(), "计算引擎未声明该存储引擎的接入能力: "+engineType) {
				t.Fatalf("unsupported target error = %v", err)
			}
			if len(targets) != 0 {
				t.Fatalf("rejected target produced outputs: %#v", targets)
			}
			original := firstTaskParams(t, workflow)
			if original["target_parent_locator"] == nil || original["connection_info"] != nil {
				t.Fatalf("saved definition mutated: %#v", original)
			}
		})
	}
}

func TestSparkSaveAcceptsSupportedTableTargets(t *testing.T) {
	for _, engineType := range []string{"postgresql", "mysql", "doris"} {
		t.Run(engineType, func(t *testing.T) {
			svc := newWorkflowEngineServiceForTest(t, 7, engineType)
			workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{
				"id": "save_result", "operator": "save", "params": map[string]interface{}{
					"target_parent_locator": "addp://engine/7/path/output?type=database",
					"target_name":           "result_table",
				},
			}}}
			got, targets, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "spark_workflow", workflow)
			if err != nil {
				t.Fatal(err)
			}
			assertConnectionInfo(t, firstTaskParams(t, got), engineType)
			if len(targets) != 1 {
				t.Fatalf("targets = %#v", targets)
			}
		})
	}
}

func TestSparkSaveRejectsTargetOutsideNativeCatalogModel(t *testing.T) {
	for _, tc := range []struct{ engineType, parent, targetType string }{
		{"postgresql", "addp://engine/7/path/output?type=directory", "file"},
		{"minio", "addp://engine/7/path/bucket?type=database", "table"},
	} {
		t.Run(tc.engineType, func(t *testing.T) {
			svc := newWorkflowEngineServiceForTest(t, 7, tc.engineType)
			workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{
				"id": "save_result", "operator": "save", "params": map[string]interface{}{
					"target_parent_locator": tc.parent, "target_name": "result", "target_type": tc.targetType,
				},
			}}}
			_, targets, err := svc.preprocessWorkflowParamsWithTargets(context.Background(), 7, "spark_workflow", workflow)
			if err == nil || !strings.Contains(err.Error(), "目标定位与引擎目录结构不一致") {
				t.Fatalf("invalid catalog target accepted: %v", err)
			}
			if len(targets) != 0 {
				t.Fatalf("invalid target produced outputs: %#v", targets)
			}
		})
	}
}

func testWorkflowRuntimeEngine(engineType string) *commonModels.Engine {
	caps := plugin.NewWorkflowCapabilities(engineType, "addp.workflow/v1")
	access := &plugin.WorkflowStorageAccessCapability{ReadEngineTypes: []string{}, WriteEngineTypes: []string{}}
	switch engineType {
	case "spark_workflow":
		access.ReadEngineTypes = []string{"postgresql", "mysql", "doris", "elasticsearch", "hdfs", "minio"}
		access.WriteEngineTypes = []string{"postgresql", "mysql", "doris", "minio"}
	case "geopython_workflow":
		access.ReadEngineTypes = []string{"postgresql", "mysql", "doris", "mongodb", "nfs"}
		access.WriteEngineTypes = []string{"postgresql", "mysql", "doris", "nfs"}
	case "supermap_workflow":
		access.ReadEngineTypes = []string{"postgresql", "nfs"}
		access.WriteEngineTypes = []string{"postgresql", "nfs"}
	}
	caps.Compute.Workflow.StorageAccess = access
	encoded, err := plugin.MarshalEngineCapabilities(caps)
	if err != nil {
		panic(err)
	}
	jsonCaps := commonModels.JSONString(encoded)
	return &commonModels.Engine{EngineType: engineType, Capabilities: &jsonCaps}
}

func TestWorkflowExecutionChecksCurrentRuntimeAndStorageInstance(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 7, "postgresql")
	runtime := testWorkflowRuntimeEngine("spark_workflow")
	workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "save", "operator": "save", "params": map[string]interface{}{"target_parent_locator": "addp://engine/7/path/public?type=schema", "target_name": "result", "target_type": "table"}}}}
	// A saved target does not authorize using a connector removed from the runtime declaration.
	emptyCaps := plugin.NewWorkflowCapabilities("spark_workflow", "addp.workflow/v1")
	value, _ := plugin.MarshalEngineCapabilities(emptyCaps)
	raw := commonModels.JSONString(value)
	runtime.Capabilities = &raw
	if _, _, err := svc.service.preprocessWorkflowParamsWithTargets(context.Background(), 7, runtime, workflow, svc.resolver); err == nil || !strings.Contains(err.Error(), "接入能力") {
		t.Fatalf("undeclared connector dispatched: %v", err)
	}
	runtime = testWorkflowRuntimeEngine("spark_workflow")
	storage := svc.resolver.engines[7]
	caps, err := plugin.ParseEngineCapabilities(string(*storage.Capabilities))
	if err != nil {
		t.Fatal(err)
	}
	caps.Storage.Store.BatchWrite, caps.Storage.Store.TableWriteSession, caps.Storage.Store.StreamWrite = false, false, false
	value, _ = plugin.MarshalEngineCapabilities(*caps)
	raw = commonModels.JSONString(value)
	storage.Capabilities = &raw
	if _, _, err := svc.service.preprocessWorkflowParamsWithTargets(context.Background(), 7, runtime, workflow, svc.resolver); err == nil || !strings.Contains(err.Error(), "不支持该读写操作") {
		t.Fatalf("read-only instance dispatched: %v", err)
	}
}

func TestReadonlyDatasourceRequiresOnlyActualReadAccess(t *testing.T) {
	svc := newWorkflowEngineServiceForTest(t, 7, "postgresql")
	runtime := testWorkflowRuntimeEngine("supermap_workflow")
	caps, _ := plugin.ParseEngineCapabilities(string(*runtime.Capabilities))
	caps.Compute.Workflow.StorageAccess.WriteEngineTypes = []string{}
	encoded, _ := plugin.MarshalEngineCapabilities(*caps)
	raw := commonModels.JSONString(encoded)
	runtime.Capabilities = &raw
	storage := svc.resolver.engines[7]
	storeCaps, _ := plugin.ParseEngineCapabilities(string(*storage.Capabilities))
	storeCaps.Storage.Store.BatchWrite, storeCaps.Storage.Store.TableWriteSession = false, false
	encoded, _ = plugin.MarshalEngineCapabilities(*storeCaps)
	storageRaw := commonModels.JSONString(encoded)
	storage.Capabilities = &storageRaw
	workflow := map[string]interface{}{"tasks": []interface{}{map[string]interface{}{"id": "open", "operator": "datasource.open_postgis", "params": map[string]interface{}{"locator": "addp://engine/7/path/public/roads?type=table&item_id=99", "read_only": true}}}}
	if _, _, err := svc.service.preprocessWorkflowParamsWithTargets(context.Background(), 7, runtime, workflow, svc.resolver); err != nil {
		t.Fatalf("readonly source required a write connector: %v", err)
	}
}

func TestDirectResourceBindingRejectsAmbiguousSourceAndTarget(t *testing.T) {
	spec := workflowSuperMapOpenPostgisAdapterSpec()
	params := map[string]interface{}{"locator": "addp://engine/7/path/public/roads?type=table", "target_parent_locator": "addp://engine/8/path/results?type=schema", "target_name": "result"}
	if _, err := deriveWorkflowResourceParams(params, spec); err == nil || !strings.Contains(err.Error(), "不能同时提交源和目标") {
		t.Fatalf("shared connection silently overwrote source: %v", err)
	}
	if params["engine_id"] != nil || params["connection_info"] != nil {
		t.Fatal("ambiguous bindings mutated runtime parameters")
	}
}

func TestWorkflowTerminalReceiptCarriesRecordedLogs(t *testing.T) {
	progress := 0
	logs := []plugin.WorkflowExecutionLog{{Timestamp: "2026-11-17T08:00:00Z", Level: "INFO", Event: "task_progress", TaskID: "node", Progress: &progress}}
	response := &WorkflowResponse{}
	applyWorkflowRuntimeStatus(response, &plugin.WorkflowExecutionStatus{Status: "success", Logs: logs})
	if len(response.Logs) != 1 || response.Logs[0].TaskID != "node" {
		t.Fatal("terminal logs lost")
	}
	applyWorkflowRuntimeStatus(response, &plugin.WorkflowExecutionStatus{Status: "success"})
	if len(response.Logs) != 0 {
		t.Fatal("missing logs must not reuse previous receipt")
	}
}
