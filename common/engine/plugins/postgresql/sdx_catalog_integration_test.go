package postgresql_test

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/postgresql"
	supermap "github.com/addp/common/engine/plugins/supermap_workflow"
)

func TestIntegrationPostgresCatalogPreciseReadOnlySDXDatasets(t *testing.T) {
	db, pg, info := postgresql.OpenPostgresPrepareIntegration(t, false)
	defer db.Close()
	ctx := t.Context()
	role := fmt.Sprintf("sdx_reader_%d", time.Now().UnixNano())
	password := rand.Text()
	// The SDK requires the fixed schema. Create all objects atomically and never
	// adopt (or clean up) a workspace already present in the test database.
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`CREATE SCHEMA sdx;
CREATE ROLE "%[1]s" LOGIN PASSWORD '%[2]s';
CREATE TABLE sdx.smregister(smdatasetid integer PRIMARY KEY, smparentid integer, smdatasettype integer, smtablename text);
CREATE TABLE sdx.smfieldinfo(id integer);
CREATE TABLE sdx.smdatasourceinfo(id integer);
CREATE TABLE sdx.roadgraph(id integer);
CREATE TABLE sdx.vertices(id integer);
CREATE TABLE sdx."Vertices"(id integer);
CREATE TABLE sdx.roadgraph_node(id integer);
CREATE TABLE sdx.hidden(id integer);
CREATE SCHEMA "%[1]s";
CREATE TABLE "%[1]s".vertices(id integer);
INSERT INTO sdx.smregister VALUES (1,0,4,'RoadGraph'),(2,1,1,'Vertices'),(3,0,1,'RoadGraph_Node'),(4,5,1,'Hidden'),(5,0,4,'OtherGraph');
GRANT USAGE ON SCHEMA sdx,"%[1]s" TO "%[1]s";
GRANT SELECT ON sdx.smregister,sdx.smfieldinfo,sdx.smdatasourceinfo,sdx.roadgraph,sdx.vertices,sdx."Vertices",sdx.roadgraph_node,"%[1]s".vertices TO "%[1]s"`, role, password)); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.Exec(`DROP SCHEMA sdx CASCADE; DROP SCHEMA "` + role + `" CASCADE; DROP ROLE "` + role + `"`); err != nil {
			t.Error(err)
		}
		var remains bool
		if err := db.QueryRow(`SELECT EXISTS(SELECT FROM pg_roles WHERE rolname=$1) OR to_regnamespace('sdx') IS NOT NULL OR to_regnamespace($1) IS NOT NULL`, role).Scan(&remains); err != nil || remains {
			t.Errorf("SDX cleanup: remains=%t err=%v", remains, err)
		}
	}()
	info["user"], info["password"] = role, password
	provider, err := supermap.NewSDXPostgreSQLTableProvider(plugin.NewHTTPWorkflowRuntimeProvider("supermap_workflow", "SuperMap Workflow"), plugin.ConnectionInfo{"host": "127.0.0.1", "port": 8103, "protocol": "http"})
	if err != nil {
		t.Fatal(err)
	}
	const id = 970004
	defer plugin.ClosePool(id)
	root := plugin.EngineCatalogRootPath(pg.EngineCatalogModel(), id)
	schemas, err := provider.ListChildren(ctx, info, root, plugin.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(schemas, func(e plugin.EngineCatalogEntry) bool { return e.Name == "sdx" })
	if i < 0 || schemas[i].LeafCount == nil {
		t.Fatal("missing SDX count")
	}
	if got := *schemas[i].LeafCount; got != 3 {
		t.Errorf("SDX leaf count %d, want 3", got)
	}
	entries, err := provider.ListChildren(ctx, info, schemas[i].Path, plugin.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name)
		if (entry.Table.Native["scope_format"] == datatype.NativeDatasetScope) != (entry.Name == "roadgraph") {
			t.Errorf("unexpected network scope for %q", entry.Name)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"Vertices", "roadgraph", "roadgraph_node"}) {
		t.Errorf("SDX catalog %q", names)
	}
	child := plugin.TabularItemPath(id, "schema", "sdx", "vertices")
	if _, err = provider.ResolvePath(ctx, info, child); !plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorNotFound) {
		t.Errorf("independent network child: %v", err)
	}
	if _, err = pg.ResolvePath(ctx, info, child); err != nil {
		t.Errorf("native PG resolution changed: %v", err)
	}
	for _, target := range [][2]string{{"sdx", "roadgraph"}, {"sdx", "roadgraph_node"}, {"sdx", "Vertices"}, {role, "vertices"}} {
		entry, err := provider.ResolvePath(ctx, info, plugin.TabularItemPath(id, "schema", target[0], target[1]))
		if err != nil || entry.Name != target[1] {
			t.Errorf("resolve %v: entry=%v err=%v", target, entry, err)
		}
	}

	main := plugin.TabularItemPath(id, "schema", "sdx", "roadgraph")
	other := plugin.TabularItemPath(id, "schema", "sdx", "roadgraph_node")
	check := func(target plugin.EngineCatalogPath, present, dataset bool) {
		t.Helper()
		entry, err := provider.ResolvePath(ctx, info, target)
		if !present {
			if !plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorNotFound) {
				t.Fatalf("unproven member or main: %+v %v", entry, err)
			}
			return
		}
		if err != nil || entry.Table == nil || (entry.Table.Native["scope_format"] == datatype.NativeDatasetScope) != dataset {
			t.Fatalf("resolve %v: %+v %v", target, entry, err)
		}
	}
	change := func(sql string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	check(main, true, true)
	change(`ALTER TABLE sdx.smregister ADD COLUMN smdatasetname text;
 UPDATE sdx.smregister SET smdatasetname='NetworkItem' WHERE smdatasetid=1;
 CREATE SEQUENCE sdx.sm_seq_fieldinfo;
 GRANT SELECT ON SEQUENCE sdx.sm_seq_fieldinfo TO "` + role + `"`)
	type vectorRegistration struct {
		name, registration string
		id, datasetType    int
	}
	vectors := []vectorRegistration{
		{"farmland", "Farmland", 7, 5},
		{"survey_points", "Survey_Points", 9, 1},
		{"roads", "Roads", 10, 3},
	}
	var opens atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/operators/table.read_close/invoke" {
			fmt.Fprint(w, `{"status":"success"}`)
			return
		}
		if r.URL.Path != "/api/operators/table.preview_open_read_only/invoke" {
			t.Errorf("SDK preview used unexpected operation %s", r.URL.Path)
		}
		var req struct {
			Params struct {
				Table   string
				Network map[string]any
				Vector  map[string]any
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		switch req.Params.Table {
		case "NetworkItem":
			if req.Params.Network["child_table"] != "Vertices" || req.Params.Network["part"] != "nodes" || req.Params.Network["offset"] != float64(20) || req.Params.Vector != nil {
				t.Error("missing live network registration")
			}
		default:
			i := slices.IndexFunc(vectors, func(v vectorRegistration) bool { return v.registration == req.Params.Table })
			if i < 0 {
				t.Error("unexpected SDK dataset")
				break
			}
			v := vectors[i]
			if req.Params.Vector["dataset_id"] != float64(v.id) || req.Params.Vector["dataset_type"] != float64(v.datasetType) ||
				req.Params.Vector["table"] != v.registration || req.Params.Vector["offset"] != float64(10) || req.Params.Network != nil {
				t.Errorf("missing live vector registration for %s", v.name)
			}
		}
		opens.Add(1)
		fmt.Fprint(w, `{"status":"success","session_id":"network-test","fields":[{"name":"shape","type":"geometry"}],"spatial":{"primary_geometry_column":"shape"}}`)
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(u.Port())
	reader, err := supermap.NewSDXPostgreSQLTableProvider(plugin.NewHTTPWorkflowRuntimeProvider("supermap_workflow", "SuperMap Workflow"), plugin.ConnectionInfo{"host": u.Hostname(), "port": port, "protocol": "http"})
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := reader.OpenPreview(ctx, info, main, "nodes", 20)
	if err != nil {
		t.Fatal(err)
	}
	if err = session.Close(ctx); err != nil {
		t.Fatal(err)
	}
	refuse := func(target plugin.EngineCatalogPath, part string) {
		t.Helper()
		before := opens.Load()
		if _, _, err := reader.OpenPreview(ctx, info, target, part, 0); err == nil || opens.Load() != before {
			t.Fatalf("unexpected SDK open for %s %s", target.StringPath(), part)
		}
	}
	refuse(child, "nodes")
	refuse(main, "vertices")
	refuse(main, "")
	refuse(child, "")
	refuse(plugin.TabularItemPath(id, "schema", "sdx", "Vertices"), "")
	change(`GRANT CREATE ON SCHEMA sdx TO "` + role + `"; GRANT UPDATE ON sdx.vertices TO "` + role + `"`)
	session, _, err = reader.OpenPreview(ctx, info, main, "nodes", 20)
	if err != nil || opens.Load() != 2 {
		t.Fatalf("write-capable source must use the isolated preview operator: %v", err)
	}
	if err := session.Close(ctx); err != nil {
		t.Fatal(err)
	}
	change(`REVOKE CREATE ON SCHEMA sdx FROM "` + role + `"; REVOKE UPDATE ON sdx.vertices FROM "` + role + `"`)
	change(`ALTER TABLE sdx.vertices RENAME TO vertices_detached;
        CREATE VIEW sdx.vertices AS SELECT 1 AS id;
        GRANT SELECT ON sdx.vertices TO "` + role + `"`)
	check(main, false, false)
	entries, err = provider.ListChildren(ctx, info, schemas[i].Path, plugin.ListOptions{})
	if err != nil || slices.ContainsFunc(entries, func(e plugin.EngineCatalogEntry) bool { return e.Name == "vertices" || e.Name == "roadgraph" }) {
		t.Fatalf("registered name replaced by view: %v %v", entries, err)
	}
	change(`DROP VIEW sdx.vertices; ALTER TABLE sdx.vertices_detached RENAME TO vertices`)
	change(`UPDATE sdx.smregister SET smparentid=CASE smdatasetid WHEN 2 THEN 0 ELSE 1 END WHERE smdatasetid IN (2,3)`)
	check(main, true, true)
	check(child, true, false)
	check(other, false, false)
	change(`REVOKE SELECT ON sdx.roadgraph_node FROM "` + role + `"`)
	check(main, false, false)
	check(child, true, false)
	change(`GRANT SELECT ON sdx.roadgraph_node TO "` + role + `"; UPDATE sdx.smregister SET smparentid=1 WHERE smdatasetid=2`)
	check(main, false, false)
	check(other, false, false)
	change(`UPDATE sdx.smregister SET smparentid=0 WHERE smdatasetid IN (2,3)`)
	check(main, false, false)
	change(`UPDATE sdx.smregister SET smparentid=1 WHERE smdatasetid=2;
		INSERT INTO sdx.smregister VALUES(6,0,1,'VERTICES')`)
	check(main, false, false)
	change(`DELETE FROM sdx.smregister WHERE smdatasetid=6`)
	check(main, true, true)
	change(`CREATE TABLE sdx.farmland(id integer);
		INSERT INTO sdx.smregister VALUES(7,0,5,'Farmland','Farmland');
		GRANT SELECT ON sdx.farmland TO "` + role + `"`)
	vector := plugin.TabularItemPath(id, "schema", "sdx", "farmland")
	refuse(vector, "edges")
	change(`INSERT INTO sdx.smregister VALUES(8,0,1,'FARMLAND','Ambiguous')`)
	refuse(vector, "")
	change(`DELETE FROM sdx.smregister WHERE smdatasetid=8`)
	change(`CREATE TABLE sdx.farmland_child() INHERITS (sdx.farmland)`)
	refuse(vector, "")
	change(`DROP TABLE sdx.farmland_child`)
	change(`CREATE TABLE sdx.survey_points(id integer);
		CREATE TABLE sdx.roads(id integer);
		INSERT INTO sdx.smregister VALUES(9,0,1,'Survey_Points','Survey_Points'),(10,0,3,'Roads','Roads');
		GRANT SELECT ON sdx.survey_points,sdx.roads TO "` + role + `"`)
	for i, v := range vectors {
		path := plugin.TabularItemPath(id, "schema", "sdx", v.name)
		session, facts, err := reader.OpenPreview(ctx, info, path, "", 10)
		if err != nil || len(facts.Fields) != 1 || opens.Load() != int32(i+3) {
			t.Fatalf("open registered independent SDX vector %s: %v", v.name, err)
		}
		if err := session.Close(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, `REVOKE SELECT ON sdx.smregister FROM "`+role+`"`); err != nil {
		t.Fatal(err)
	}
	schemas, err = provider.ListChildren(ctx, info, root, plugin.ListOptions{})
	if err != nil {
		t.Fatalf("unreadable registry blocked other schemas: %v", err)
	}
	i = slices.IndexFunc(schemas, func(e plugin.EngineCatalogEntry) bool { return e.Name == "sdx" })
	if i < 0 || schemas[i].LeafCount != nil {
		t.Fatal("must not expose physical count without registry access")
	}
	if _, err = provider.ListChildren(ctx, info, schemas[i].Path, plugin.ListOptions{}); !plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorUnavailable) {
		t.Errorf("enumerate without registry: %v", err)
	}
	if _, err = provider.ResolvePath(ctx, info, child); !plugin.IsEngineCatalogErrorKind(err, plugin.EngineCatalogErrorUnavailable) {
		t.Errorf("resolve without registry: %v", err)
	}
	if _, err = provider.ResolvePath(ctx, info, plugin.TabularItemPath(id, "schema", role, "vertices")); err != nil {
		t.Errorf("independent table outside workspace: %v", err)
	}
}
