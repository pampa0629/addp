package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/postgresql"
	"github.com/addp/common/execution"
	common "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/service"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Each environment has a different input, output and pair of storage engines.
// The calculation engine is intentionally shared. V2 changes both the production
// bindings and the distance; development keeps the same source and destination.
type pairLocation struct {
	read, write    uint
	source, target string
	x              int
}

var pairLocations = []pairLocation{
	{7, 8, "dev_points", "dev_buffers", 11},
	{9, 10, "live_points", "live_buffers", 29},
	{11, 12, "next_points", "next_buffers", 43},
}

func (p pairLocation) input() string {
	return fmt.Sprintf("addp://engine/%d/path/pg_temp/%s?type=table", p.read, p.source)
}
func (p pairLocation) parent() string {
	return fmt.Sprintf("addp://engine/%d/path/pg_temp?type=schema", p.write)
}
func (p pairLocation) output() string {
	return fmt.Sprintf("addp://engine/%d/path/pg_temp/%s?type=table", p.write, p.target)
}

type workflowPair struct {
	write              bool
	result             map[string]any
	scans, collections int
	sync.Mutex
	t                         *testing.T
	conn                      *sql.Conn
	descriptors               []common.EngineRuntimeDescriptor
	issued                    map[string]client.IssuedExecutionAuthorization
	lease                     execution.Lease
	parentID, denial, receipt string
	location                  pairLocation
	version                   int
	calls, refused            int
	counts                    map[string]int
}

func newWorkflowPair(t *testing.T) *workflowPair {
	db, err := sql.Open("postgres", os.Getenv("DEVELOP_POSTGRES_TEST_DSN"))
	if err != nil {
		t.Fatal("open test database")
	}
	t.Cleanup(func() { db.Close() })
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal("connect test database")
	}
	t.Cleanup(func() { conn.Close() })
	f := &workflowPair{t: t, conn: conn, issued: map[string]client.IssuedExecutionAuthorization{}, counts: map[string]int{}}
	runtime := httptest.NewServer(http.HandlerFunc(f.runtime))
	t.Cleanup(runtime.Close)
	u, _ := url.Parse(runtime.URL)
	port, _ := strconv.Atoi(u.Port())
	caps := plugin.NewWorkflowCapabilities("geopython_workflow", plugin.WorkflowRuntimeAPIAddpV1)
	caps.Compute.Workflow.StorageAccess = &plugin.WorkflowStorageAccessCapability{ReadEngineTypes: []string{"postgresql"}, WriteEngineTypes: []string{"postgresql"}}
	raw, err := plugin.MarshalEngineCapabilities(caps)
	if err != nil {
		t.Fatal(err)
	}
	compute := common.JSONString(raw)
	f.descriptors = append(f.descriptors, common.EngineRuntimeDescriptor{ID: 77, Name: "shared", EngineType: "geopython_workflow", LifecycleState: common.EngineLifecycleActive, ConnectionStatus: common.EngineConnectionOnline, Capabilities: &compute, RuntimeEndpoint: &common.EngineRuntimeEndpoint{Protocol: u.Scheme, Host: u.Hostname(), Port: port}})
	raw, err = plugin.MarshalEngineCapabilities((&postgresql.PostgreSQLPlugin{}).Capabilities())
	if err != nil {
		t.Fatal(err)
	}
	storage := common.JSONString(raw)
	for _, p := range pairLocations {
		for _, id := range []uint{p.read, p.write} {
			f.descriptors = append(f.descriptors, common.EngineRuntimeDescriptor{ID: id, Name: fmt.Sprint("store", id), EngineType: "postgresql", LifecycleState: common.EngineLifecycleActive, ConnectionStatus: common.EngineConnectionOnline, Capabilities: &storage})
		}
		_, err = conn.ExecContext(t.Context(), fmt.Sprintf("CREATE TEMP TABLE %s AS SELECT point(%d, 5) AS geom; CREATE TEMP TABLE %s (geom circle, receipt uuid)", pq.QuoteIdentifier(p.source), p.x, pq.QuoteIdentifier(p.target)))
		if err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *workflowPair) task() models.DevTask {
	return models.DevTask{ID: 42, TenantID: 7, Name: "buffer", Status: "active", Timeout: 60, DevType: "workflow", Content: f.definition(1), ExecutionConfig: models.DevTaskContent{"engine_id": 77}, EditorLayout: common.JSONMap{}}
}
func (f *workflowPair) definition(v int) models.DevTaskContent {
	p := pairLocations[0]
	nodes := []any{
		map[string]any{"id": "points", "operator": "load", "depends_on": []string{}, "params": map[string]any{"locator": p.input(), "geom_column": "geom"}},
		map[string]any{"id": "area", "operator": "buffer", "depends_on": []string{"points"}, "params": map[string]any{"input_gdf": map[string]any{"$ref": "points"}, "distance": v * 10}},
		map[string]any{"id": "result", "operator": "save", "depends_on": []string{"area"}, "params": map[string]any{"input_gdf": map[string]any{"$ref": "area"}, "target_parent_locator": p.parent(), "target_name": p.target, "mode": "append"}},
	}
	if !f.write {
		nodes = nodes[:2]
	}
	return models.DevTaskContent{"workflow_definition": map[string]any{"tasks": nodes}}
}

func (f *workflowPair) bind(t *testing.T, svc *service.DevTaskService, v int) {
	t.Helper()
	view, err := svc.TaskEnvironment(t.Context(), 7, 42, 9, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Slots) != f.resourceCount() || view.RuntimeID != 77 {
		t.Fatal("missing workflow environment slots")
	}
	req := &models.TaskEnvironmentRequest{Version: view.Version}
	p := pairLocations[v]
	for _, slot := range view.Slots {
		b := slot.TaskBinding
		switch b.Role {
		case "input":
			b.Production = models.EnvironmentResource{Locator: p.input()}
		case "target":
			b.Production = models.EnvironmentResource{Locator: p.parent(), Name: p.target}
		default:
			t.Fatal(b.Role)
		}
		req.Bindings = append(req.Bindings, b)
	}
	checked, err := svc.TaskEnvironment(t.Context(), 7, 42, 9, req, true)
	if err != nil || checked.Incomplete {
		t.Fatalf("save workflow bindings: %v", err)
	}
}

// System contract double. No database connection details are sent to the HTTP runtime.
func (f *workflowPair) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	w.Header().Set("Content-Type", "application/json")
	path := r.URL.Path
	reply := func(v any) {
		if err := json.NewEncoder(w).Encode(v); err != nil {
			f.t.Error(err)
		}
	}
	reject := func() { f.t.Errorf("unexpected workflow control request %s", path); w.WriteHeader(400) }
	switch {
	case path == "/api/v1/meta/items/by-catalog-path" || path == "/api/v1/meta/nodes/by-catalog-path":
		id := r.URL.Query().Get("engine_id")
		name := r.URL.Query().Get("catalog_path")
		for _, p := range pairLocations {
			if fmt.Sprint(p.read) == id && name == "pg_temp."+p.source && strings.Contains(path, "/items/") {
				reply(map[string]any{"id": p.read + 100, "engine_id": p.read, "tenant_id": 7, "full_name": name, "item_type": "table"})
				return
			}
			if fmt.Sprint(p.write) == id && name == "pg_temp" && strings.Contains(path, "/nodes/") {
				reply(map[string]any{"id": p.write + 100, "engine_id": p.write, "tenant_id": 7, "full_name": name})
				return
			}
		}
		f.t.Errorf("unexpected catalog identity %s %s", id, name)
		reject()
	case path == "/api/v1/meta/scan/run/manual":
		var scan struct {
			Engine  uint     `json:"engine_id"`
			Parent  string   `json:"parent_execution_id"`
			Targets []string `json:"targets"`
		}
		if json.NewDecoder(r.Body).Decode(&scan) != nil || scan.Engine != f.location.write || scan.Parent != f.lease.ExecutionID || !slices.Equal(scan.Targets, []string{f.location.output()}) {
			reject()
			return
		}
		f.scans++
		w.WriteHeader(201)
		reply(map[string]any{"tenant_id": 7, "execution_id": uuid.NewString(), "module": "meta", "task_type": "scan", "status": "pending"})
	case path == "/api/v1/meta/lineage/executions/"+f.lease.ExecutionID+"/collect":
		f.collections++
		reply(map[string]any{"observed": 1})
	case path == "/api/v1/system/runtime/engine-descriptors":
		reply(map[string]any{"data": f.descriptors, "total": len(f.descriptors), "page": 1, "page_size": 100})
	case strings.HasPrefix(path, "/api/v1/system/runtime/engine-descriptors/"):
		for _, d := range f.descriptors {
			if strings.HasSuffix(path, fmt.Sprint("/", d.ID)) {
				reply(d)
				return
			}
		}
		reject()
	case path == "/api/v1/system/auth/execution-authorizations" || path == "/api/v1/system/runtime/execution-authorizations":
		var req client.IssueExecutionAuthorizationFromExecutionRequest
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Audience != "develop" || len(req.Accesses) != 1+f.resourceCount() {
			reject()
			return
		}
		if strings.Contains(path, "/runtime/") {
			if r.Header.Get("Authorization") != "Bearer "+releaseServiceToken || req.ParentExecutionID == "" || req.ParentExecutionID != f.parentID || req.ExecutionID != f.lease.ExecutionID || req.Attempt != 1 || req.LeaseToken != f.lease.Token {
				reject()
				return
			}
		} else if r.Header.Get("Authorization") != "Bearer addp_at_test" || req.ParentExecutionID != "" {
			reject()
			return
		}
		id := fmt.Sprint(len(f.issued) + 100)
		grant := client.IssuedExecutionAuthorization{ID: id, TenantID: "7", ExecutionID: req.ExecutionID, Audience: "develop", Accesses: req.Accesses, ExpiresAt: time.Now().Add(10 * time.Minute), ActorPrincipalID: "9", TenantMembershipID: "1", IssuedAuthorizationVersion: "1", SourceType: "user"}
		f.issued[id] = grant
		reply(grant)
	case strings.HasPrefix(path, "/api/v1/system/execution-authorizations/") && strings.HasSuffix(path, "/engine-accesses"):
		var req client.ExecutionEngineAccessRequest
		grant, ok := f.issued[strings.Split(path, "/")[5]]
		if !ok || r.Header.Get("Authorization") != "Bearer "+releaseServiceToken || json.NewDecoder(r.Body).Decode(&req) != nil || req.ExecutionID != grant.ExecutionID || req.ExecutionID != f.lease.ExecutionID {
			reject()
			return
		}
		effect := strings.Join(req.RequiredEffects, ",")
		allowed := slices.ContainsFunc(grant.Accesses, func(s client.ExecutionEngineAccessScope) bool {
			return s.EngineID == req.EngineID && slices.Equal(s.Effects, req.RequiredEffects)
		})
		if !allowed || f.expected()[req.EngineID] != effect {
			reject()
			return
		}
		if effect == f.denial && req.EngineID != "77" {
			f.refused++
			w.WriteHeader(403)
			return
		}
		for _, d := range f.descriptors {
			if fmt.Sprint(d.ID) != req.EngineID {
				continue
			}
			e := d.AsEngine()
			if e.ID != 77 {
				tenant := uint(7)
				e.TenantID = &tenant
				e.ConnectionInfo = common.ConnectionInfo{"database": d.Name}
			}
			reply(client.ExecutionEngineAccess{AuthorizationID: grant.ID, ExecutionID: req.ExecutionID, EngineID: req.EngineID, Effects: req.RequiredEffects, Audience: "develop", ExpiresAt: grant.ExpiresAt, Engine: e})
			return
		}
		reject()
	default:
		reject()
	}
}
func (f *workflowPair) resourceCount() int {
	if f.write {
		return 2
	}
	return 1
}

func (f *workflowPair) nodeCount() int {
	if f.write {
		return 3
	}
	return 2
}
func (f *workflowPair) expected() map[string]string {
	if !f.write {
		return map[string]string{"77": "read", fmt.Sprint(f.location.read): "read"}
	}
	return map[string]string{"77": "read,write", fmt.Sprint(f.location.read): "read", fmt.Sprint(f.location.write): "write"}
}

func pairOperators() []plugin.OperatorDescriptor {
	param := func(name, kind string) plugin.ParameterDescriptor {
		return plugin.ParameterDescriptor{Name: name, DisplayName: name, Type: kind}
	}
	input := param("input_gdf", "object")
	input.ParamType = "input"
	op := func(name, effect string, params ...plugin.ParameterDescriptor) plugin.OperatorDescriptor {
		if name != "buffer" {
			params = append(params, param("connection_info", "object"), param("schema", "string"), param("table", "string"), param("path", "string"))
		}
		return plugin.OperatorDescriptor{ID: name, Name: name, EngineType: "geopython_workflow", DisplayName: name, Category: "pair", CategoryPath: []string{"pair"}, Description: name, ExecutionModes: []string{"workflow"}, Effects: []string{effect}, Parameters: params, OutputPorts: []plugin.OutputPortDescriptor{{Name: "default", Type: "object"}}}
	}
	return []plugin.OperatorDescriptor{op("load", "read", param("geom_column", "string")), op("buffer", "read", input, param("distance", "number")), op("save", "write", input, param("mode", "string"))}
}

func (f *workflowPair) runtime(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	switch {
	case r.Method == "GET" && r.URL.Path == "/api/operators":
		enc.Encode(map[string]any{"operators": pairOperators()})
	case r.Method == "GET" && f.receipt != "" && r.URL.Path == "/api/executions/"+f.receipt:
		response := map[string]any{"status": "success", "execution_id": f.receipt, "result": f.result}
		if f.write {
			response["all_results"] = map[string]any{"result": f.result}
		}
		enc.Encode(response)
	case r.Method == "POST" && r.URL.Path == "/api/workflow":
		f.calls++
		var req struct {
			Runtime    plugin.WorkflowRuntimeContext `json:"runtime"`
			Definition struct {
				Tasks []struct {
					ID, Operator string
					Params       struct {
						Schema, Table, Mode string
						Distance            int
						Conn                struct{ Database string } `json:"connection_info"`
						Input               map[string]string         `json:"input_gdf"`
					}
				}
			} `json:"workflow_def"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Definition.Tasks) != f.nodeCount() {
			f.t.Error("invalid runtime DAG")
			w.WriteHeader(400)
			return
		}
		tasks := req.Definition.Tasks
		load, buffer := tasks[0].Params, tasks[1].Params
		p := f.location
		grant := f.issued[fmt.Sprint(req.Runtime.ExecutionAuthorization.ID)]
		if f.denial != "allow" || grant.ExecutionID != f.lease.ExecutionID || req.Runtime.TenantID != 7 ||
			tasks[0].Operator != "load" || tasks[1].Operator != "buffer" || buffer.Input["$ref"] != tasks[0].ID ||
			load.Schema != "pg_temp" || load.Table != p.source || load.Conn.Database != fmt.Sprint("store", p.read) || buffer.Distance != 10*f.version {
			f.t.Error("unexpected workflow source or buffer parameters")
			w.WriteHeader(400)
			return
		}
		f.receipt = uuid.NewString()
		q := "SELECT circle(geom,$1) AS area FROM pg_temp." + pq.QuoteIdentifier(load.Table)
		if f.write {
			save := tasks[2].Params
			if tasks[2].Operator != "save" || save.Input["$ref"] != tasks[1].ID || save.Schema != "pg_temp" || save.Table != p.target || save.Conn.Database != fmt.Sprint("store", p.write) || save.Mode != "append" {
				f.t.Error("unexpected workflow target or write mode")
				w.WriteHeader(400)
				return
			}
			q = "INSERT INTO pg_temp." + pq.QuoteIdentifier(save.Table) + " SELECT area,$2 FROM (" + q + ") AS buffers"
			if _, err := f.conn.ExecContext(r.Context(), q, buffer.Distance, f.receipt); err != nil {
				f.t.Error(err)
				w.WriteHeader(500)
				return
			}
			f.result = map[string]any{"rows": 1}
		} else {
			var x, radius float64
			if err := f.conn.QueryRowContext(r.Context(), "SELECT (center(area))[0],radius(area) FROM ("+q+") AS buffers", buffer.Distance).Scan(&x, &radius); err != nil {
				f.t.Error(err)
				w.WriteHeader(500)
				return
			}
			f.result = map[string]any{"x": x, "radius": radius}
		}
		enc.Encode(map[string]any{"status": "success", "execution_id": f.receipt})
	default:
		f.t.Error("unexpected runtime request", r.URL.Path)
		w.WriteHeader(404)
	}
}

func (f *workflowPair) before(t *testing.T, item *execution.TaskExecution, lease execution.Lease, parent string, v, release int, denial string) {
	f.Lock()
	defer f.Unlock()
	if fmt.Sprint(item.ExecutionConfig["engine_id"]) != "77" {
		t.Fatal("workflow runtime changed")
	}
	f.location = pairLocations[0]
	if release != 0 {
		f.location = pairLocations[v]
	}
	f.version, f.lease, f.parentID, f.denial = v, lease, parent, denial
	f.calls, f.refused, f.receipt = 0, 0, ""
	f.scans, f.collections = 0, 0
}
func (f *workflowPair) after(t *testing.T, row *execution.TaskExecution) {
	t.Helper()
	f.Lock()
	defer f.Unlock()
	p := f.location
	if f.denial == "allow" {
		if row.Status != "success" || f.calls != 1 || f.receipt == "" || row.Metadata["runtime_execution_id"] != f.receipt {
			t.Fatalf("workflow V%d status=%s calls=%d code=%v", f.version, row.Status, f.calls, row.ErrorDetails["code"])
		}
		if f.write {
			f.counts[p.target]++
			if f.scans != 1 || f.collections != 1 {
				t.Fatal("missing scan or collection")
			}
		}
		f.checkResult(t, row, p, f.version)
	} else if row.Status != "failed" || f.refused != 1 || f.calls != 0 || row.Metadata["lineage_facts"] != nil || row.Metadata["runtime_execution_id"] != nil {
		t.Fatalf("%s denial: status=%s refused=%d dispatches=%d", f.denial, row.Status, f.refused, f.calls)
	}
	if (!f.write || f.denial != "allow") && (f.scans != 0 || f.collections != 0) {
		t.Fatal("unexpected output side effect")
	}
	if row.ExecutionAuthorizationID == nil {
		t.Fatal("missing persisted authorization")
	}
	grant := f.issued[fmt.Sprint(*row.ExecutionAuthorizationID)]
	expected := f.expected()
	for _, access := range grant.Accesses {
		if expected[access.EngineID] != strings.Join(access.Effects, ",") {
			t.Fatal("unexpected workflow grant scope")
		}
		delete(expected, access.EngineID)
	}
	if grant.ExecutionID != row.ExecutionID || len(expected) != 0 {
		t.Fatal("missing workflow scope")
	}
	for _, loc := range pairLocations {
		var n int
		if err := f.conn.QueryRowContext(t.Context(), "SELECT count(*) FROM pg_temp."+pq.QuoteIdentifier(loc.target)).Scan(&n); err != nil || n != f.counts[loc.target] {
			t.Fatalf("wrong row count for %s: %d %v", loc.target, n, err)
		}
	}
}

func (f *workflowPair) checkResult(t *testing.T, row *execution.TaskExecution, p pairLocation, v int) {
	t.Helper()
	if !f.write {
		result, _ := row.Metadata["result"].(map[string]any)
		value, _ := result["final_result"].(map[string]any)
		if fmt.Sprint(value["x"]) != fmt.Sprint(p.x) || fmt.Sprint(value["radius"]) != fmt.Sprint(10*v) || row.Metadata["lineage_facts"] != nil {
			t.Fatalf("wrong read-only buffer V%d: %v", v, result)
		}
		return
	}
	var correct bool
	q := "SELECT center(geom) ~= point($1,5) AND radius(geom)=$2 FROM pg_temp." + pq.QuoteIdentifier(p.target) + " WHERE receipt=$3"
	if err := f.conn.QueryRowContext(t.Context(), q, p.x, 10*v, row.Metadata["runtime_execution_id"]).Scan(&correct); err != nil || !correct {
		t.Fatalf("wrong physical buffer V%d: %v", v, err)
	}
	var facts execution.LineageFacts
	b, err := json.Marshal(row.Metadata["lineage_facts"])
	if err != nil || json.Unmarshal(b, &facts) != nil || len(facts.Inputs) != 1 || len(facts.Outputs) != 1 || len(facts.Operations) != 1 || facts.Inputs[0].Locator != p.input() || facts.Outputs[0].Locator != p.output() {
		t.Fatalf("wrong workflow V%d lineage %s", v, b)
	}
	op := facts.Operations[0]
	if op.Kind != "derive" || !slices.Equal(op.InputPorts, []string{facts.Inputs[0].Port}) || !slices.Equal(op.OutputPorts, []string{facts.Outputs[0].Port}) {
		t.Fatal("missing derivation")
	}
}

func (f *workflowPair) history(t *testing.T, row *execution.TaskExecution, v int) {
	t.Helper()
	p := pairLocations[v]
	f.checkResult(t, row, p, v)
	resources := row.ExecutionConfig["inputs"].(map[string]any)["production_resources"]
	var got []models.EnvironmentResource
	raw, _ := json.Marshal(resources)
	if json.Unmarshal(raw, &got) != nil || len(got) != f.resourceCount() || !slices.Contains(got, models.EnvironmentResource{Locator: p.input()}) || f.write && !slices.Contains(got, models.EnvironmentResource{Locator: p.parent(), Name: p.target}) {
		t.Fatal("production resource history drifted")
	}
}
