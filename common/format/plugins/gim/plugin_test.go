package gim

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/addp/common/datatype"
	engine "github.com/addp/common/engine/plugin"
	"github.com/addp/common/format"
	"github.com/addp/common/models"
)

func managed(t *testing.T, handler http.HandlerFunc) *models.Engine {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	addr := server.Listener.Addr().(*net.TCPAddr)
	return &models.Engine{ID: 7, EngineType: "model3d_workflow", IsBuiltin: true, RuntimeRegistrar: "addp-model3d",
		ConnectionStatus: "online", LifecycleState: "active", ConnectionInfo: models.ConnectionInfo{"host": addr.IP.String(), "port": addr.Port}}
}

func TestManagedWorkflow(t *testing.T) {
	if format.DetectFormat("project.GIM", nil) != format.FormatGIM || format.AllowsExternalTableRuntimeOverride(format.FormatGIM) {
		t.Fatal("invalid GIM candidate or table override")
	}
	if _, err := format.GetRuntimeFormatDetectorFactory(format.FormatGIM); err == nil {
		t.Fatal("unrestricted runtime detector")
	}
	p, err := format.GetRuntimeModel3DProvider(format.FormatGIM)
	if err != nil {
		t.Fatal(err)
	}
	host := managed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/api/operators" {
			fmt.Fprint(w, `{"operators":[{"name":"gim_probe","engine_type":"model3d_workflow","execution_modes":["direct"],"effects":["read"]},{"name":"gim_inspect","engine_type":"model3d_workflow","execution_modes":["direct"],"effects":["read"]}]}`)
			return
		}
		var req engine.OperatorInvokeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || r.Method != "POST" || req.EngineID != 7 || req.Params == nil || len(req.Params) != 0 ||
			req.BinaryPayload == nil || req.BinaryPayload.Encoding != "base64" || req.BinaryPayload.ContentType != "application/octet-stream" ||
			string(req.BinaryPayload.Data) != "fixture" || req.BinaryPayload.Name != "" || len(req.BinaryPayload.Metadata) > 0 {
			t.Error("unexpected direct request")
			return
		}
		switch r.URL.Path {
		case "/api/operators/gim_probe/invoke":
			fmt.Fprint(w, `{"status":"success","result":{"outcome":"matched"}}`)
		case "/api/operators/gim_inspect/invoke":
			fmt.Fprint(w, `{"status":"success","result":{"outcome":"matched","summary":{"envelope":"GIMPKGT","project_kind":"line","expanded_bytes":128,"file_count":5,"cbm_count":4,"node_count":4,"edge_count":3,"missing_child_count":0,"tower_count":1,"wire_count":0}}}`)
		default:
			t.Error("unexpected invocation")
		}
	})
	if ok, err := p.ProbeModel3D(t.Context(), host, strings.NewReader("fixture")); !ok || err != nil {
		t.Fatalf("probe: %v", err)
	}
	got, err := p.InspectModel3D(t.Context(), host, strings.NewReader("fixture"))
	if err != nil || got.Model3D.ModelKind != datatype.Model3DKindBIMModel || *got.Model3D.SizeBytes != 7 || got.Model3D.NodeCount != nil || got.Spatial != nil || got.FormatInfo["tower_count"] != json.Number("1") {
		t.Fatalf("inspect: %+v %v", got, err)
	}
	for key, value := range map[string]any{"private": "x", "file_count": json.Number("-1"), "wire_count": json.Number("1.5"), "edge_count": json.Number("0"), "node_count": json.Number("6"), "cbm_count": "4"} {
		old := got.FormatInfo[key]
		got.FormatInfo[key] = value
		if validSummary(got.FormatInfo) {
			t.Errorf("accepted %s", key)
		}
		if old == nil {
			delete(got.FormatInfo, key)
		} else {
			got.FormatInfo[key] = old
		}
	}
}

func TestRejectUntrustedOrUnavailableBeforeReading(t *testing.T) {
	h := managed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/operators" {
			t.Error("unexpected invoke")
		}
		fmt.Fprint(w, `{"operators":[{"name":"gim_probe","engine_type":"model3d_workflow","execution_modes":["workflow"],"effects":["read"]}]}`)
	})
	for _, mutate := range []func(*models.Engine){
		func(e *models.Engine) { e.TenantID = new(uint) }, func(e *models.Engine) { e.IsBuiltin = false },
		func(e *models.Engine) { e.RuntimeRegistrar = "" }, func(e *models.Engine) { e.EngineType = "geopython_workflow" },
		func(e *models.Engine) { e.ConnectionStatus = "offline" }, func(e *models.Engine) { e.LifecycleState = "disabled" },
		func(e *models.Engine) {},
	} {
		e := *h
		mutate(&e)
		input := strings.NewReader("private")
		if ok, err := (Plugin{}).ProbeModel3D(t.Context(), &e, input); err == nil || ok || input.Len() != 7 {
			t.Fatal("invalid binding or consumed input")
		}
	}
}

func TestDoNotReplayBinaryPayload(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("redirect replayed") }))
	defer target.Close()
	h := managed(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			fmt.Fprint(w, `{"operators":[{"name":"gim_probe","engine_type":"model3d_workflow","execution_modes":["direct"],"effects":["read"]}]}`)
			return
		}
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	})
	if _, err := (Plugin{}).ProbeModel3D(t.Context(), h, strings.NewReader("private")); err == nil {
		t.Fatal("accepted redirect")
	}
}

func TestInventoryRejectsUnexpectedOrInconsistentRecords(t *testing.T) {
	const tower = `{"id":"0000000000000001","kind":"tower","values":["N27","36","42"]}`
	for _, tc := range []struct {
		rows   string
		towers int64
	}{
		{tower, 0}, {tower, 2}, {tower + "," + tower, 2},
		{strings.Replace(tower, "tower", "wire", 1), 1},
		{strings.Replace(tower, "N27", "/private", 1), 1},
		{strings.Replace(tower, "42", "42\",\"other", 1), 1},
		{strings.Replace(tower, "{", `{"path":"private",`, 1), 1},
	} {
		h := managed(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/operators" {
				fmt.Fprint(w, `{"operators":[{"name":"gim_inventory","engine_type":"model3d_workflow","execution_modes":["direct"],"effects":["read"]}]}`)
				return
			}
			fmt.Fprintf(w, `{"status":"success","result":{"outcome":"matched","inventory":[%s]}}`, tc.rows)
		})
		if got, err := Inventory(t.Context(), h, strings.NewReader("fixture"), tc.towers, 0); err != errInventory || got != nil {
			t.Fatalf("unexpected result %v %v", got, err)
		}
	}
}

func TestProjectDetailsBoundToThisInventory(t *testing.T) {
	const a = "0000000000000001"
	const b = "0000000000000002"
	rows := []map[string]any{{"kind": "tower", "id": a}, {"kind": "wire", "id": b}}
	segment := []int{0, 0, 0, 5, 6, 7}
	tower := ObjectDetail{OffsetDM: &LocalOffset{-10, 0, 31}, Paths: [][]int{{0, 0}, {0, 1}}, Parts: &TowerParts{Body: segment, Legs: segment, Feet: segment}}
	wire := ObjectDetail{Paths: [][]int{}, Ends: []string{a, a}, Declared: []string{"T1", "T2"}, Type: "jumper"}
	if err := attachDetails(rows, map[string]ObjectDetail{a: tower, b: wire}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []any{
		map[string]any{a: tower},
		map[string]any{a: tower, b: map[string]any{"paths": [][]int{}, "owner": "private"}},
		map[string]any{a: wire, b: tower},
		map[string]any{a: tower, b: ObjectDetail{Paths: wire.Paths, OffsetDM: &LocalOffset{0, 1, 2}}},
		map[string]any{a: map[string]any{"paths": tower.Paths, "offset_dm": []int{1, 2}}, b: wire},
		map[string]any{a: map[string]any{"paths": tower.Paths, "offset_dm": []any{0, nil, 1}}, b: wire},
		map[string]any{a: map[string]any{"paths": tower.Paths, "offset_dm": []int{0, 1, 2, 3}}, b: wire},
		map[string]any{a: ObjectDetail{Paths: tower.Paths, OffsetDM: &LocalOffset{0, 1000001, 0}}, b: wire},
		map[string]any{a: ObjectDetail{Paths: tower.Paths, OffsetDM: &LocalOffset{0, 0, -400001}}, b: wire},
		map[string]any{a: tower, b: ObjectDetail{Paths: wire.Paths, Ends: []string{a, b}}},
		map[string]any{a: tower, b: ObjectDetail{Paths: [][]int{{0, -1}}}},
		map[string]any{a: ObjectDetail{Paths: tower.Paths, Parts: &TowerParts{Body: segment, Legs: segment, Feet: []int{1, 2, 3}}}, b: wire},
	} {
		if attachDetails(rows, bad) == nil {
			t.Errorf("accepted invalid details: %v", bad)
		}
	}
}

func TestCoincidentTowerOffsetsAreRejected(t *testing.T) {
	const a, b = "0000000000000001", "0000000000000002"
	rows := []map[string]any{{"kind": "tower", "id": a}, {"kind": "tower", "id": b}}
	tower := ObjectDetail{Paths: [][]int{}, OffsetDM: &LocalOffset{0, 0, 0}}
	if attachDetails(rows, map[string]ObjectDetail{a: tower, b: tower}) == nil {
		t.Fatal("coincident towers must not be positioned")
	}
}

func TestWireAttachmentEvidence(t *testing.T) {
	const a, b = "0000000000000001", "0000000000000002"
	rows := []map[string]any{{"kind": "tower", "id": a}, {"kind": "wire", "id": b}}
	check := func(ends any, k string, left, right any) error {
		wire := map[string]any{"paths": [][]int{}, "ends": ends, "k_value": k, "attachments": []any{left, right}}
		return attachDetails(rows, map[string]any{a: ObjectDetail{Paths: [][]int{}}, b: wire})
	}
	point := []int{1, 2, 3}
	pair := []string{a, a}
	end := map[string]any{"name": "导1", "anchor_mm": point, "tips_mm": [][]int{point}}
	if err := check(pair, "0.001", end, end); err != nil {
		t.Fatal(err)
	}
	if check(nil, "", end, end) == nil || check(pair, "NaN", end, end) == nil {
		t.Fatal("missing tower references or invalid K")
	}
	for key, value := range map[string]any{
		"name": "../private", "tips_mm": [][]int{point, {2, 3, 4}}, "template_mm": []int{0, 500001, 0},
		"anchor_mm": []any{1, nil, 2}, "BLHA": point,
	} {
		bad := map[string]any{"name": "导1", "anchor_mm": point, "tips_mm": [][]int{point}}
		bad[key] = value
		if check(pair, "0", bad, end) == nil {
			t.Errorf("accepted invalid %s", key)
		}
	}
}
