package supermap_workflow

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
)

func TestSDXPostgreSQLTableProviderReadAndWriteSessions(t *testing.T) {
	var mutex sync.Mutex
	requests := make(map[string][]map[string]interface{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		operator := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/operators/"), "/invoke")
		var request map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mutex.Lock()
		requests[operator] = append(requests[operator], request)
		mutex.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch operator {
		case operatorTableReadOpen:
			_, _ = w.Write([]byte(`{"status":"success","session_id":"read-1"}`))
		case operatorTableReadBatch:
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status": "success",
				"batch": map[string]interface{}{
					"fields": []datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeInt}, {Name: "shape", Type: datatype.FieldTypeGeometry, Nullable: true}},
					"rows":   []map[string]interface{}{{"id": 7, "shape": []byte{1, 2, 3}}},
				},
			})
		case operatorTableWriteOpen:
			_, _ = w.Write([]byte(`{"status":"success","session_id":"write-1"}`))
		default:
			_, _ = w.Write([]byte(`{"status":"success"}`))
		}
	}))
	defer server.Close()

	runtimeConn := runtimeConnectionInfo(t, server.URL)
	provider, err := NewSDXPostgreSQLTableProvider(plugin.NewHTTPWorkflowRuntimeProvider("supermap_workflow", "SuperMap Workflow"), runtimeConn)
	if err != nil {
		t.Fatalf("NewSDXPostgreSQLTableProvider() error = %v", err)
	}
	databaseConn := plugin.ConnectionInfo{"host": "postgres", "port": 5432, "database": "business", "user": "business"}
	path := plugin.EngineCatalogPath{Segments: []plugin.EngineCatalogSegment{{Name: "sdx"}, {Name: "roads"}}}

	readSession, err := provider.OpenTableReadSession(context.Background(), databaseConn, path, plugin.TableReadSessionOptions{})
	if err != nil {
		t.Fatalf("OpenTableReadSession() error = %v", err)
	}
	batch, err := readSession.ReadBatch(context.Background(), 128)
	if err != nil {
		t.Fatalf("ReadBatch() error = %v", err)
	}
	if got, ok := batch.Rows[0]["shape"].([]byte); !ok || string(got) != string([]byte{1, 2, 3}) {
		t.Fatalf("geometry = %#v, want EWKB bytes", batch.Rows[0]["shape"])
	}
	if err := readSession.Close(context.Background()); err != nil {
		t.Fatalf("read Close() error = %v", err)
	}

	spatial := datatype.NewSingleGeometrySpatialInfo("shape", "multipolygon", 4549, 2)
	fields := []datatype.FieldInfo{{Name: "id", Type: datatype.FieldTypeInt}, {Name: "shape", Type: datatype.FieldTypeGeometry, Nullable: true}}
	if err := provider.PrepareTableWrite(context.Background(), databaseConn, path, plugin.TableWriteOptions{Fields: fields, SpatialInfo: spatial}); err != nil {
		t.Fatalf("PrepareTableWrite() error = %v", err)
	}
	writeSession, err := provider.OpenTableWriteSession(context.Background(), databaseConn, path, plugin.TableWriteSessionOptions{Fields: fields, SpatialInfo: spatial, Replace: true})
	if err != nil {
		t.Fatalf("OpenTableWriteSession() error = %v", err)
	}
	if err := writeSession.WriteBatch(context.Background(), batch); err != nil {
		t.Fatalf("WriteBatch() error = %v", err)
	}
	if err := writeSession.Close(context.Background()); err != nil {
		t.Fatalf("write Close() error = %v", err)
	}

	mutex.Lock()
	defer mutex.Unlock()
	openParams := requests[operatorTableWriteOpen][0]["params"].(map[string]interface{})
	if openParams["replace"] != true || openParams["protocol"] != SuperMapTableBatchProtocol {
		t.Fatalf("write_open params = %#v", openParams)
	}
	writeParams := requests[operatorTableWriteBatch][0]["params"].(map[string]interface{})
	if writeParams["session_id"] != "write-1" || writeParams["batch"] == nil {
		t.Fatalf("write_batch params = %#v", writeParams)
	}
}

func TestSuperMapTablePathRejectsNonSDXSchema(t *testing.T) {
	_, _, err := superMapTablePath(plugin.EngineCatalogPath{Segments: []plugin.EngineCatalogSegment{{Name: "public"}, {Name: "roads"}}})
	if err == nil || !strings.Contains(err.Error(), "must be sdx") {
		t.Fatalf("superMapTablePath() error = %v, want fixed sdx schema error", err)
	}
}

func TestSDXPostgreSQLTableProviderDescribesSDKCatalogFacts(t *testing.T) {
	var mutex sync.Mutex
	var operators []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		operator := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/operators/"), "/invoke")
		mutex.Lock()
		operators = append(operators, operator)
		mutex.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch operator {
		case operatorTableDescribe:
			var request struct {
				Params struct {
					Table             string `json:"table"`
					IncludeStatistics bool   `json:"include_statistics"`
				} `json:"params"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Params.Table != "railway_network_demo" {
				t.Errorf("unexpected describe request, table = %q, error = %v", request.Params.Table, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var rowCount any
			if request.Params.IncludeStatistics {
				rowCount = 7
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"status":  "success",
				"network": true,
				"fields": []datatype.FieldInfo{
					{Name: "id", Type: datatype.FieldTypeInt},
					{Name: "SmGeometry", Type: datatype.FieldTypeGeometry, Nullable: true},
				},
				"spatial":   datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("SmGeometry", "line", 4326, 2)),
				"row_count": rowCount,
			})
		default:
			_, _ = w.Write([]byte(`{"status":"success"}`))
		}
	}))
	defer server.Close()

	provider, err := NewSDXPostgreSQLTableProvider(plugin.NewHTTPWorkflowRuntimeProvider("supermap_workflow", "SuperMap Workflow"), runtimeConnectionInfo(t, server.URL))
	if err != nil {
		t.Fatalf("NewSDXPostgreSQLTableProvider() error = %v", err)
	}
	path := plugin.EngineCatalogPath{Segments: []plugin.EngineCatalogSegment{{Name: "sdx"}, {Name: "railway_network_demo"}}}
	facts, err := provider.DescribeEngineCatalogFacts(context.Background(), plugin.ConnectionInfo{
		"host": "postgres", "port": 5432, "database": "business", "user": "business",
	}, path, plugin.EngineCatalogFactsOptions{IncludeSpatialFacts: true, IncludeStatistics: true})
	if err != nil {
		t.Fatalf("DescribeEngineCatalogFacts() error = %v", err)
	}
	if facts.Table == nil || facts.Table.RowCount == nil || *facts.Table.RowCount != 7 {
		t.Fatalf("table facts = %#v, want row_count=7", facts.Table)
	}
	if facts.Table.Native["scope_format"] != datatype.NativeDatasetScope {
		t.Fatalf("network facts = %#v, want native dataset scope", facts.Table.Native)
	}
	if len(facts.Table.Fields) != 2 || facts.Table.Fields[1].Name != "SmGeometry" || facts.Table.Fields[1].Type != datatype.FieldTypeGeometry {
		t.Fatalf("table fields = %#v, want virtual SmGeometry", facts.Table.Fields)
	}
	if facts.Spatial == nil || facts.Spatial.PrimaryGeometryColumn != "SmGeometry" {
		t.Fatalf("spatial facts = %#v, want primary SmGeometry", facts.Spatial)
	}
	facts, err = provider.DescribeEngineCatalogFacts(t.Context(), plugin.ConnectionInfo{
		"host": "postgres", "port": 5432, "database": "business", "user": "business",
	}, path, plugin.EngineCatalogFactsOptions{})
	if err != nil || facts == nil || facts.Table == nil || facts.Table.RowCount != nil {
		t.Fatalf("facts without statistics = %#v, error = %v", facts, err)
	}

	mutex.Lock()
	defer mutex.Unlock()
	want := []string{operatorTableDescribe, operatorTableDescribe}
	if !slices.Equal(operators, want) {
		t.Fatalf("operators = %#v, want %#v", operators, want)
	}
}

func TestSDXPostgreSQLWriteSessionCanAbortAfterCloseFailure(t *testing.T) {
	var mutex sync.Mutex
	var operators []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		operator := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/operators/"), "/invoke")
		mutex.Lock()
		operators = append(operators, operator)
		mutex.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch operator {
		case operatorTableWriteOpen:
			_, _ = w.Write([]byte(`{"status":"success","session_id":"write-close-failure"}`))
		case operatorTableWriteClose:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"status":"failed","error":"spatial index verification failed"}`))
		default:
			_, _ = w.Write([]byte(`{"status":"success"}`))
		}
	}))
	defer server.Close()

	provider, err := NewSDXPostgreSQLTableProvider(plugin.NewHTTPWorkflowRuntimeProvider("supermap_workflow", "SuperMap Workflow"), runtimeConnectionInfo(t, server.URL))
	if err != nil {
		t.Fatalf("NewSDXPostgreSQLTableProvider() error = %v", err)
	}
	path := plugin.EngineCatalogPath{Segments: []plugin.EngineCatalogSegment{{Name: "sdx"}, {Name: "roads"}}}
	session, err := provider.OpenTableWriteSession(context.Background(), plugin.ConnectionInfo{
		"host": "postgres", "port": 5432, "database": "business", "user": "business",
	}, path, plugin.TableWriteSessionOptions{})
	if err != nil {
		t.Fatalf("OpenTableWriteSession() error = %v", err)
	}
	if err := session.Close(context.Background()); err == nil || !strings.Contains(err.Error(), "spatial index verification failed") {
		t.Fatalf("Close() error = %v, want spatial index verification failure", err)
	}
	if err := session.Abort(context.Background()); err != nil {
		t.Fatalf("Abort() after failed Close() error = %v", err)
	}

	mutex.Lock()
	defer mutex.Unlock()
	want := []string{operatorTableWriteOpen, operatorTableWriteClose, operatorTableWriteAbort}
	if len(operators) != len(want) {
		t.Fatalf("operators = %#v, want %#v", operators, want)
	}
	for index := range want {
		if operators[index] != want[index] {
			t.Fatalf("operators = %#v, want %#v", operators, want)
		}
	}
}

func runtimeConnectionInfo(t *testing.T, rawURL string) plugin.ConnectionInfo {
	t.Helper()
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	_, portText, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	return plugin.ConnectionInfo{"protocol": parsed.Scheme, "host": parsed.Hostname(), "port": port}
}

func TestSDXBatchBigintThroughRuntime(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		want    any
		invalid bool
	}{
		{"7", int64(7), false},
		{"9007199254740993", int64(9007199254740993), false},
		{"-9223372036854775808", int64(-9223372036854775808), false},
		{"9223372036854775807", int64(9223372036854775807), false},
		{"null", nil, false},
		{"9223372036854775808", nil, true},
		{"1.5", nil, true},
		{"7.0", nil, true},
		{`"7"`, nil, true},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"status":"success","batch":{"fields":[{"name":"key","type":"bigint"},{"name":"length","type":"double"}],"rows":[{"key":` + tc.raw + `,"length":2.25}]}}`))
			}))
			defer server.Close()
			provider, err := NewSDXPostgreSQLTableProvider(plugin.NewHTTPWorkflowRuntimeProvider("supermap_workflow", "SuperMap Workflow"), runtimeConnectionInfo(t, server.URL))
			if err != nil {
				t.Fatal(err)
			}
			s := sdxPostgreSQLReadSession{provider: provider, sessionID: "read-1"}
			batch, err := s.ReadBatch(context.Background(), 1)
			if tc.invalid {
				if err == nil || batch != nil {
					t.Fatalf("invalid bigint returned batch %#v, err %v", batch, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := batch.Rows[0]["key"]; got != tc.want || batch.Rows[0]["length"] != 2.25 {
				t.Fatalf("unexpected native row %#v, key type %T", batch.Rows[0], got)
			}
			rows, err := datatype.RowsForJSON(batch.Fields, batch.Rows)
			if err != nil || (tc.want != nil && rows[0]["key"] != tc.raw) || (tc.want == nil && rows[0]["key"] != nil) {
				t.Fatalf("unexpected public rows %#v, err %v", rows, err)
			}
		})
	}
}
