package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/inference"
	"github.com/google/uuid"
)

func TestHTTPExecuteWorkflowUsesCanonicalRequestShape(t *testing.T) {
	var got map[string]interface{}
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Accept-Language") != "en" {
				t.Errorf("language header = %q", r.Header.Get("Accept-Language"))
			}
			if r.URL.Path != "/api/workflow" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","execution_id":"exec-1","final_result":{"value":42},"execution_time_ms":12.5}`))
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		_ = server.Serve(listener)
	}()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	result, err := HTTPExecuteWorkflow(context.Background(), ConnectionInfo{
		"protocol": "http",
		"host":     "127.0.0.1",
		"port":     port,
	}, WorkflowExecuteRequest{DisplayLanguage: "en",
		WorkflowDef: map[string]interface{}{
			"tasks": []interface{}{},
		},
		InputData: map[string]interface{}{
			"input":     "value",
			"engine_id": float64(99),
		},
		EngineID: 34,
		Runtime: &WorkflowRuntimeContext{
			TenantID: 7,
			ExecutionAuthorization: WorkflowExecutionAuthorization{
				ID:      71,
				Effects: []string{"read"},
			},
		},
	})
	if err != nil {
		t.Fatalf("HTTPExecuteWorkflow returned error: %v", err)
	}
	if result.Status != "success" || result.ExecutionID != "exec-1" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.ExecutionTimeMs == nil || *result.ExecutionTimeMs != 12.5 {
		t.Fatalf("execution_time_ms = %#v, want 12.5", result.ExecutionTimeMs)
	}
	if _, ok := result.Result["execution_time_ms"]; ok {
		t.Fatalf("execution_time_ms should be parsed as top-level standard field: %#v", result.Result)
	}
	if got["engine_id"] != float64(34) {
		t.Fatalf("engine_id was not included at top level: %#v", got)
	}
	runtimeOptions, ok := got["runtime"].(map[string]interface{})
	if !ok {
		t.Fatalf("runtime was not included as an object: %#v", got)
	}
	if runtimeOptions["tenant_id"] != float64(7) {
		t.Fatalf("runtime tenant_id missing: %#v", runtimeOptions)
	}
	authorization, ok := runtimeOptions["execution_authorization"].(map[string]interface{})
	if !ok || authorization["id"] != float64(71) {
		t.Fatalf("runtime execution authorization missing: %#v", got)
	}
	if _, exists := got["execution_authorization"]; exists {
		t.Fatalf("execution_authorization must not be flattened: %#v", got)
	}
	if _, ok := got["workflow_def"].(map[string]interface{}); !ok {
		t.Fatalf("workflow_def missing from request: %#v", got)
	}
	if inputData, ok := got["input_data"].(map[string]interface{}); !ok || inputData["input"] != "value" {
		t.Fatalf("input_data missing from request: %#v", got)
	}
	if inputData := got["input_data"].(map[string]interface{}); inputData["engine_id"] != float64(99) {
		t.Fatalf("input_data engine_id should remain input-only: %#v", got)
	}
}

func TestHTTPExecuteWorkflowEmptyInputData(t *testing.T) {
	for _, input := range []struct {
		name string
		data map[string]interface{}
	}{
		{name: "nil"},
		{name: "empty", data: map[string]interface{}{}},
	} {
		t.Run(input.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload map[string]interface{}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Errorf("decode request: %v", err)
				}
				w.Header().Set("Content-Type", "application/json")
				data, ok := payload["input_data"].(map[string]interface{})
				if !ok || len(data) != 0 {
					t.Errorf("input_data must be an empty JSON object, got %#v", payload["input_data"])
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"status":"failed","error":"input_data must be an object"}`))
					return
				}
				_, _ = w.Write([]byte(`{"status":"success","execution_id":"empty-input"}`))
			}))
			defer server.Close()
			host, port, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
			if err != nil {
				t.Fatal(err)
			}
			result, err := HTTPExecuteWorkflow(context.Background(), ConnectionInfo{
				"protocol": "http", "host": host, "port": port,
			}, WorkflowExecuteRequest{DisplayLanguage: "en", WorkflowDef: map[string]interface{}{"tasks": []interface{}{}}, InputData: input.data})
			if err != nil || result.Status != "success" {
				t.Fatalf("empty-input workflow rejected: result=%+v err=%v", result, err)
			}
		})
	}
}

func TestHTTPListOperatorsPreservesParameterType(t *testing.T) {
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/operators" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"status": "success",
				"operators": [{
					"id": "dataset.select",
					"name": "dataset.select",
					"display_name": "选择矢量数据集",
					"engine_type": "supermap_workflow",
					"category": "数据集",
					"category_path": ["数据集"],
					"description": "从 Datasource 中选择 DatasetVector。",
					"execution_modes": ["workflow"],
					"effects": ["read"],
					"parameters": [
						{"name": "datasource", "type": "object", "param_type": "input", "required": true, "description": "上游 Datasource 引用。"},
						{"name": "dataset_name", "type": "string", "param_type": "param", "required": true, "description": "数据集名称。"}
					],
					"output_ports": [{"name": "dataset", "type": "object", "is_default": true}]
				}]
			}`))
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		_ = server.Serve(listener)
	}()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	operators, err := HTTPListOperators(context.Background(), ConnectionInfo{
		"protocol": "http",
		"host":     "127.0.0.1",
		"port":     port,
	})
	if err != nil {
		t.Fatalf("HTTPListOperators returned error: %v", err)
	}
	if len(operators) != 1 || len(operators[0].Parameters) != 2 {
		t.Fatalf("unexpected operators: %+v", operators)
	}
	if operators[0].Parameters[0].ParamType != "input" {
		t.Fatalf("param_type was not preserved: %+v", operators[0].Parameters[0])
	}
	if operators[0].Parameters[1].ParamType != "param" {
		t.Fatalf("param_type was not preserved: %+v", operators[0].Parameters[1])
	}
}

func TestHTTPExecuteWorkflowReturnsErrorForFailedStatusWithOKHTTPStatus(t *testing.T) {
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/workflow" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"failed","execution_id":"exec-1","error":"工作流失败","error_code":"EXECUTION_FAILED","details":"runtime details"}`))
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		_ = server.Serve(listener)
	}()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	result, err := HTTPExecuteWorkflow(context.Background(), ConnectionInfo{
		"protocol": "http",
		"host":     "127.0.0.1",
		"port":     port,
	}, WorkflowExecuteRequest{DisplayLanguage: "en"})
	if err == nil {
		t.Fatal("HTTPExecuteWorkflow returned nil error for failed runtime status")
	}
	if result == nil || result.Status != "failed" || result.ExecutionID != "exec-1" || result.ErrorCode != "EXECUTION_FAILED" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestHTTPInvokeOperatorUsesCanonicalRequestShape(t *testing.T) {
	var got map[string]interface{}
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/operators/raster_to_cog/invoke" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","execution_id":"invoke-1","result":{"artifact_id":7},"execution_time_ms":8}`))
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		_ = server.Serve(listener)
	}()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	result, err := HTTPInvokeOperator(context.Background(), ConnectionInfo{
		"protocol": "http",
		"host":     "127.0.0.1",
		"port":     port,
	}, "raster_to_cog", OperatorInvokeRequest{
		Params: map[string]interface{}{
			"source_uri": "s3://bucket/source.tif",
		},
		EngineID: 34,
		TenantID: 7,
	})
	if err != nil {
		t.Fatalf("HTTPInvokeOperator returned error: %v", err)
	}
	if result.Status != "success" || result.ExecutionID != "invoke-1" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if result.ExecutionTimeMs == nil || *result.ExecutionTimeMs != 8 {
		t.Fatalf("execution_time_ms = %#v, want 8", result.ExecutionTimeMs)
	}
	if _, ok := result.Result["execution_time_ms"]; ok {
		t.Fatalf("execution_time_ms should be parsed as top-level standard field: %#v", result.Result)
	}
	if result.Result["result"].(map[string]any)["artifact_id"] != float64(7) {
		t.Fatalf("unexpected default result number: %#v", result.Result)
	}
	if got["tenant_id"] != float64(7) {
		t.Fatalf("tenant_id was not included at top level: %#v", got)
	}
	if got["engine_id"] != float64(34) {
		t.Fatalf("engine_id was not included at top level: %#v", got)
	}
	params, ok := got["params"].(map[string]interface{})
	if !ok || params["source_uri"] != "s3://bucket/source.tif" {
		t.Fatalf("params missing from request: %#v", got)
	}
}

func TestHTTPInvokeOperatorIncludesBinaryPayload(t *testing.T) {
	var got map[string]interface{}
	responsePayload := []byte("binary-result")
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/operators/vector_reproject/invoke" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","execution_id":"invoke-2","binary_payload":{"content_type":"application/vnd.apache.arrow.stream","encoding":"arrow","name":"geometry_batch","data":"` + base64.StdEncoding.EncodeToString(responsePayload) + `","metadata":{"geometry_column":"geom"}}}`))
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		_ = server.Serve(listener)
	}()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	result, err := HTTPInvokeOperator(context.Background(), ConnectionInfo{
		"protocol": "http",
		"host":     "127.0.0.1",
		"port":     port,
	}, "vector_reproject", OperatorInvokeRequest{
		Params: map[string]interface{}{
			"source_crs": "EPSG:3857",
			"target_crs": "EPSG:4326",
		},
		BinaryPayload: &BinaryPayload{
			ContentType: "application/vnd.apache.arrow.stream",
			Encoding:    "arrow",
			Name:        "geometry_batch",
			Data:        []byte("request-bytes"),
			Metadata: map[string]interface{}{
				"geometry_column": "geom",
			},
		},
	})
	if err != nil {
		t.Fatalf("HTTPInvokeOperator returned error: %v", err)
	}
	if result.BinaryPayload == nil || string(result.BinaryPayload.Data) != string(responsePayload) {
		t.Fatalf("binary payload not parsed: %+v", result.BinaryPayload)
	}
	if gotPayload, ok := got["binary_payload"].(map[string]interface{}); !ok || gotPayload["name"] != "geometry_batch" {
		t.Fatalf("binary payload missing from request: %#v", got)
	}
	if _, exists := got["engine_id"]; exists {
		t.Fatalf("engine_id must be omitted when the caller does not bind a Spark engine: %#v", got)
	}
}

func TestHTTPInvokeOperatorUsesRequestTimeout(t *testing.T) {
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(50 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success"}`))
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		_ = server.Serve(listener)
	}()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	_, err = HTTPInvokeOperator(context.Background(), ConnectionInfo{
		"protocol": "http",
		"host":     "127.0.0.1",
		"port":     port,
	}, "build_raster_mosaic", OperatorInvokeRequest{Timeout: time.Millisecond})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "timeout") {
		t.Fatalf("HTTPInvokeOperator error = %v, want timeout", err)
	}
}

func TestHTTPInvokeOperatorReturnsErrorForFailedStatusWithOKHTTPStatus(t *testing.T) {
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/operators/raster_to_cog/invoke" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"failed","execution_id":"invoke-1","error":"算子失败","error_code":"EXECUTION_FAILED","details":"runtime details"}`))
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		_ = server.Serve(listener)
	}()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	result, err := HTTPInvokeOperator(context.Background(), ConnectionInfo{
		"protocol": "http",
		"host":     "127.0.0.1",
		"port":     port,
	}, "raster_to_cog", OperatorInvokeRequest{})
	if err == nil {
		t.Fatal("HTTPInvokeOperator returned nil error for failed runtime status")
	}
	if result == nil || result.Status != "failed" || result.ExecutionID != "invoke-1" || result.ErrorCode != "EXECUTION_FAILED" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestHTTPInvokeOperatorParsesErrorDetails(t *testing.T) {
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/operators/raster_to_cog/invoke" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"status":"failed","error":"算子执行失败","error_code":"EXECUTION_FAILED","details":"gdal_translate stderr"}`))
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		_ = server.Serve(listener)
	}()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	result, err := HTTPInvokeOperator(context.Background(), ConnectionInfo{
		"protocol": "http",
		"host":     "127.0.0.1",
		"port":     port,
	}, "raster_to_cog", OperatorInvokeRequest{})
	if err == nil {
		t.Fatal("HTTPInvokeOperator returned nil error for failed status")
	}
	if !strings.Contains(err.Error(), "算子执行失败") || strings.Contains(err.Error(), "gdal_translate stderr") {
		t.Fatalf("operator error must preserve the concise runtime reason without traceback: %v", err)
	}
	if result == nil || result.Status != "failed" || result.Error != "算子执行失败" || result.ErrorCode != "EXECUTION_FAILED" || result.Details != "gdal_translate stderr" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestHTTPGetExecutionStatusParsesStandardFields(t *testing.T) {
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/executions/runtime-exec-1" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","execution_id":"runtime-exec-1","result":{"value":42},"all_results":{"task1":{"value":42}},"message":"done","task_order":["task1"],"progress":100,"started_at":"2026-06-24T12:00:00Z","execution_time_ms":12.5}`))
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		_ = server.Serve(listener)
	}()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	status, err := HTTPGetExecutionStatus(context.Background(), ConnectionInfo{
		"protocol": "http",
		"host":     "127.0.0.1",
		"port":     port,
	}, "runtime-exec-1")
	if err != nil {
		t.Fatalf("HTTPGetExecutionStatus returned error: %v", err)
	}
	if status.Status != "success" || status.ExecutionID != "runtime-exec-1" || status.Progress != 100 {
		t.Fatalf("unexpected status: %+v", status)
	}
	if status.ExecutionTimeMs == nil || *status.ExecutionTimeMs != 12.5 {
		t.Fatalf("execution_time_ms = %#v, want 12.5", status.ExecutionTimeMs)
	}
	if len(status.TaskOrder) != 1 || status.TaskOrder[0] != "task1" {
		t.Fatalf("task_order = %#v, want task1", status.TaskOrder)
	}
	if status.AllResults["task1"] == nil {
		t.Fatalf("all_results not parsed: %+v", status)
	}
}

func TestHTTPGetExecutionStatusParsesError(t *testing.T) {
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/executions/missing" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status":"failed","error":"Execution not found","error_code":"EXECUTION_NOT_FOUND"}`))
		}),
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go func() {
		_ = server.Serve(listener)
	}()

	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	status, err := HTTPGetExecutionStatus(context.Background(), ConnectionInfo{
		"protocol": "http",
		"host":     "127.0.0.1",
		"port":     port,
	}, "missing")
	if err == nil {
		t.Fatal("HTTPGetExecutionStatus returned nil error for failed status")
	}
	if status == nil || status.Status != "failed" || status.ErrorCode != "EXECUTION_NOT_FOUND" {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestHTTPWorkflowRejectsUnfrozenLanguageBeforeDispatch(t *testing.T) {
	calls := 0
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++ }))
	defer runtime.Close()
	host := strings.TrimPrefix(runtime.URL, "http://")
	hostname, port, err := net.SplitHostPort(host)
	if err != nil {
		t.Fatal(err)
	}
	for _, language := range []string{"", "EN", "en-US", "en\r\nInjected: yes"} {
		if _, err := HTTPExecuteWorkflow(context.Background(), ConnectionInfo{"host": hostname, "port": port}, WorkflowExecuteRequest{DisplayLanguage: language}); err == nil {
			t.Fatalf("accepted %q", language)
		}
	}
	if calls != 0 {
		t.Fatal("invalid language dispatched")
	}
}

func TestSparkDispatchNeverForwardsBearerOnRedirect(t *testing.T) {
	received := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { received = true }))
	defer other.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer dispatch-test-token" {
			t.Error("trusted endpoint missing bearer")
		}
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	address := redirect.Listener.Addr().(*net.TCPAddr)
	_, err := HTTPExecuteWorkflow(context.Background(), ConnectionInfo{"host": address.IP.String(), "port": address.Port},
		WorkflowExecuteRequest{DisplayLanguage: "en", Runtime: &WorkflowRuntimeContext{SparkCluster: &SparkClusterDispatch{}},
			ServiceCredential: func(context.Context) (string, error) { return "dispatch-test-token", nil }})
	if err == nil || received {
		t.Fatal("Spark dispatch followed a redirect or accepted it as a successful submission")
	}
}

func TestSemanticDispatchAndPoll(t *testing.T) {
	id := uuid.NewString()
	const origin = "http://inference:8191"
	def := map[string]any{"source": "街区 & A.tif", "target": "mask.tif", "threshold": 1e-6, "scale": 2}
	digest, err := inference.SemanticDispatchDigest(origin, def)
	if err != nil {
		t.Fatal(err)
	}
	b := inference.SemanticExecution{DispatchSHA256: digest, TenantID: 7, ExecutionID: id, AuthorizationID: 17, Attempt: 1, EngineID: 5, ConnectionVersion: 2,
		Profile: inference.ResolveProfileResponse{SchemaVersion: inference.SchemaVersion, ModelProfileID: "roof", ProfileVersion: 1, DeploymentID: "cpu"}}
	runtimeID := uuid.NewString()
	credential := func(context.Context) (string, error) { return "tenant-workflow", nil }
	req := WorkflowExecuteRequest{WorkflowDef: def, DisplayLanguage: "en", ServiceCredential: credential, Runtime: &WorkflowRuntimeContext{TenantID: 7, ExecutionAuthorization: WorkflowExecutionAuthorization{ID: 17, Effects: []string{"read", "write"}}, SemanticExecution: &b}}
	redirect := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tenant-workflow" {
			t.Error("missing tenant credential")
		}
		if r.URL.Path == "/unexpected" {
			t.Error("followed redirect")
			return
		}
		if redirect {
			http.Redirect(w, r, "/unexpected", 307)
			return
		}
		switch r.URL.Path {
		case "/api/workflow":
			var body struct {
				Definition json.RawMessage        `json:"workflow_def"`
				Runtime    WorkflowRuntimeContext `json:"runtime"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Runtime.SemanticExecution == nil || *body.Runtime.SemanticExecution != b {
				t.Error("binding lost")
			}
			sum := sha256.Sum256(append([]byte(origin+"\n"), body.Definition...))
			if hex.EncodeToString(sum[:]) != b.DispatchSHA256 {
				t.Error("dispatch digest differs from the workflow bytes sent to the runtime")
			}
			w.WriteHeader(http.StatusAccepted)
		case "/api/executions/" + runtimeID:
		default:
			t.Error(r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"execution_id": runtimeID, "status": "running"})
	}))
	defer server.Close()
	conn := ConnectionInfo{"protocol": "http", "host": "127.0.0.1", "port": server.Listener.Addr().(*net.TCPAddr).Port}
	ctx := t.Context()
	result, err := HTTPExecuteWorkflow(ctx, conn, req)
	if err != nil || result.ExecutionID != runtimeID {
		t.Fatal(err)
	}
	statusCtx := WithWorkflowStatusCredential(ctx, credential)
	status, err := HTTPGetExecutionStatus(statusCtx, conn, runtimeID)
	if err != nil || status.ExecutionID != runtimeID {
		t.Fatal(err)
	}
	redirect = true
	if _, err := HTTPExecuteWorkflow(ctx, conn, req); err == nil {
		t.Error("dispatch redirect")
	}
	if _, err := HTTPGetExecutionStatus(statusCtx, conn, runtimeID); err == nil {
		t.Error("status redirect")
	}
	redirect = false
	req.Runtime.TenantID = 8
	if _, err := HTTPExecuteWorkflow(ctx, conn, req); err == nil {
		t.Error("forged tenant")
	}
}
