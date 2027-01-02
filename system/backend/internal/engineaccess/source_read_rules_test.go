package engineaccess

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataitem/authorizationfacts"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/infra/database/databasetest"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func TestSourceReadRuleSQLPreservesGORMParameterPositions(t *testing.T) {
	tests := []struct {
		name  string
		query string
		args  []any
	}{
		{"direct_read", currentSourceReadRulesSQL, []any{int64(1), int64(2), int64(3), int64(4), "[]", false}},
	}
	for _, filtered := range []bool{false, true} {
		filter := SourceGrantFilter{}
		if filtered {
			filter.TableSearch = "table ? 'literal'_%"
		}
		predicate, args := filter.targetPredicate("postgres")
		parameters := append([]any{int64(1), int64(2), int64(3)}, args...)
		parameters = append(parameters, 17, 34)
		tests = append(tests, struct {
			name  string
			query string
			args  []any
		}{fmt.Sprintf("account_list_filtered_%t", filtered),
			fmt.Sprintf(accountGrantRelationsSQL, predicate),
			parameters})
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// Exercise GORM's actual expression binder without opening a database.
			// A JSONB '?' operator consumes a later filter/page argument just like
			// a placeholder; standalone reads hid this while no arguments remained.
			statement := &gorm.Statement{DB: &gorm.DB{Config: &gorm.Config{Dialector: postgres.New(postgres.Config{})}}}
			clause.Expr{SQL: test.query, Vars: test.args}.Build(statement)
			query := statement.SQL.String()
			if strings.Contains(query, "?") || !reflect.DeepEqual(statement.Vars, test.args) {
				t.Fatalf("source rule SQL changed parameter positions: query=%s vars=%#v", query, statement.Vars)
			}
			if strings.Contains(test.name, "account_list") {
				paging := fmt.Sprintf("LIMIT $%d OFFSET $%d", len(test.args)-1, len(test.args))
				if !strings.Contains(query, paging) || strings.Contains(query, "table ? 'literal'_%") {
					t.Fatalf("source rule filters/pages were not kept parameterized: query=%s", query)
				}
			}
		})
	}
}

func TestSourceReadSetPreservesPreciseTargets(t *testing.T) {
	base := testFulfillmentRequest()
	other := engineplugin.TabularItemPath(base.Path.EngineID, "schema", "业务.域", " 表/名")
	request := sourceReadRequest{Action: "read", TenantID: base.TenantID, Source: base.Operator, Targets: []engineplugin.EngineCatalogPath{base.Path, other, base.Path}, Bindings: testReadBindings(base.Path, other)}
	paths, decoded, err := request.encode()
	if err != nil || len(paths) != 2 || paths[0].Segments[2].Name != " 表/名 " || paths[1].Segments[2].Name != " 表/名" {
		t.Fatalf("precise dedup=%+v %v %v", paths, decoded, err)
	}
	for i, entry := range decoded {
		if entry.Action != request.Action || !reflect.DeepEqual(entry.Binding, request.Bindings[i]) {
			t.Fatalf("rule target lost action or boundary: %+v", decoded)
		}
	}
	request.Targets[0].Segments[2].Name = "changed"
	if paths[0].Segments[2].Name != " 表/名 " {
		t.Fatal("observation aliases caller targets")
	}
}

func TestMySQLNodeGrantMustCoverEveryFile(t *testing.T) {
	primary := engineplugin.FileItemPath(9, "models/current/model.gltf")
	sidecar := engineplugin.FileItemPath(9, "models/shared/mesh.bin")
	binding := authorizationfacts.Binding{FileComposition: &authorizationfacts.FileCompositionBoundary{Refs: []authorizationfacts.FileCompositionRef{
		{Target: primary, Primary: true}, {Target: sidecar},
	}}}
	data, err := mysqlSourceReadTargets([]engineplugin.EngineCatalogPath{primary}, []sourceRuleTarget{{Binding: binding, Action: "read"}})
	if err != nil {
		t.Fatal(err)
	}
	var targets []struct {
		Nodes []struct {
			Path   engineplugin.EngineCatalogPath
			Direct bool
		}
	}
	if err := json.Unmarshal(data, &targets); err != nil {
		t.Fatal(err)
	}
	// Only the common root and models directory can cover both files, recursively.
	if len(targets) != 1 || len(targets[0].Nodes) != 2 {
		t.Fatalf("unexpected ancestors: %s", data)
	}
	for i, node := range targets[0].Nodes {
		if node.Direct || !reflect.DeepEqual(node.Path.Segments, primary.Segments[:i+1]) {
			t.Fatalf("unexpected ancestor: %+v", node)
		}
	}
}

func TestMySQLFileRequiresExactRead(t *testing.T) {
	formats := []struct{ format, suffix, term string }{
		{"kml", ".kml", "file"}, {"kmz", ".kmz", "file"}, {"netcdf", ".nc", "file"},
		{"html", ".html", "file"}, {"gim", ".gim", "file"}, {"gim", ".GIM", "object"},
	}
	for _, fixture := range formats {
		format := fixture.format
		t.Run(format+"/"+fixture.term, func(t *testing.T) {
			role := "container"
			if format == "gim" {
				role = "model"
			}
			if format == "html" {
				role = "main"
			}
			primary := engineplugin.FileItemPath(9, "maps/sites"+fixture.suffix)
			if fixture.term == "object" {
				primary = engineplugin.ObjectItemPath(9, "maps", "sites"+fixture.suffix)
			}
			composition, err := authorizationfacts.NewFileCompositionBoundary(format, []authorizationfacts.FileCompositionRef{
				{Target: primary, Role: role, Primary: true, Required: true},
			})
			if err != nil {
				t.Fatal(err)
			}
			rules := []sourceRuleTarget{
				{Binding: authorizationfacts.Binding{FileComposition: composition}, Action: "read"},
				{Binding: authorizationfacts.Binding{FileComposition: composition}, Action: "metadata_read"},
			}
			encoded, err := mysqlSourceReadTargets([]engineplugin.EngineCatalogPath{primary, primary}, rules)
			if err != nil {
				t.Fatal(err)
			}
			var targets []struct {
				ExactFileRead bool `json:"exact_file_read"`
				Nodes         []json.RawMessage
			}
			if err := json.Unmarshal(encoded, &targets); err != nil {
				t.Fatal(err)
			}
			if len(targets) != 2 || !targets[0].ExactFileRead || len(targets[0].Nodes) != 0 || len(targets[1].Nodes) != 2 {
				t.Fatalf("Content read must require a leaf while navigation can use ancestors: %s", encoded)
			}
		})
	}
}

func TestSourceReadCredentialRejectsIncompleteInputBeforeDatabase(t *testing.T) {
	path := testFulfillmentRequest().Path
	for _, targets := range [][]engineplugin.EngineCatalogPath{nil, {engineplugin.TabularNamespacePath(path.EngineID, "schema", "public")}} {
		result, err := NewRepository(nil).testReadCurrentUserSourceRules(context.Background(), "addp_at_not_loaded", targets)
		if result != nil || !errors.Is(err, errSourceReadRules) {
			t.Fatalf("incomplete credential target set=%+v %v", result, err)
		}
	}
	if result, err := NewRepository(nil).testReadCurrentUserSourceRules(context.Background(), "", []engineplugin.EngineCatalogPath{path}); result != nil || !errors.Is(err, commonapi.ErrUnauthorized) {
		t.Fatalf("empty credential=%+v %v", result, err)
	}
	if result, err := (*Repository)(nil).testReadCurrentUserSourceRules(context.Background(), "addp_at_not_loaded", []engineplugin.EngineCatalogPath{path}); result != nil || !errors.Is(err, errSourceReadRules) {
		t.Fatalf("missing repository=%+v %v", result, err)
	}
}

func TestSourceReadSetRejectsIncompleteInputsBeforeDatabase(t *testing.T) {
	for _, mutate := range []func(*sourceReadRequest){
		func(r *sourceReadRequest) { r.TenantID = 0 },
		func(r *sourceReadRequest) { r.Source = userProvenance{} },
		func(r *sourceReadRequest) { r.Source.MembershipID = -1 },
		func(r *sourceReadRequest) { r.Source.AuthorizationVersion = 0 },
		func(r *sourceReadRequest) { r.Targets = nil },
		func(r *sourceReadRequest) { r.Targets[0].EngineID = 0 },
		func(r *sourceReadRequest) { r.Targets[0].Version = "unknown" },
		func(r *sourceReadRequest) {
			r.Targets = append(r.Targets, engineplugin.TabularNamespacePath(r.Targets[0].EngineID, "schema", "public"))
		},
	} {
		base := testFulfillmentRequest()
		request := sourceReadRequest{Action: "read", TenantID: base.TenantID, Source: base.Operator, Targets: []engineplugin.EngineCatalogPath{base.Path}}
		mutate(&request)
		result, err := NewRepository(nil).readCurrentSourceRules(context.Background(), request)
		if result != nil || !errors.Is(err, errSourceReadRules) {
			t.Fatalf("invalid input=%+v result=%+v %v", request, result, err)
		}
	}
}

func TestSourceReadObservationFailsClosedForPartialOrMixedResults(t *testing.T) {
	paths := []engineplugin.EngineCatalogPath{testFulfillmentRequest().Path, testFulfillmentRequest().Path}
	now := time.Now().UTC()
	base := []sourceReadRuleRow{{Position: 1, ObservedAt: now, Reason: "grant"}, {Position: 2, ObservedAt: now, Reason: "grant"}}
	for _, reason := range []string{"no_grant", "source_unavailable", "target_unavailable"} {
		rows := append([]sourceReadRuleRow(nil), base...)
		rows[1].Reason = reason
		result, err := sourceReadObservation(paths, rows)
		if err != nil || result.Covered || !result.Targets[0].Covered || result.Targets[1].Covered {
			t.Fatalf("mixed set=%+v %v", result, err)
		}
	}
	for _, mutate := range []func([]sourceReadRuleRow) []sourceReadRuleRow{
		func(rows []sourceReadRuleRow) []sourceReadRuleRow { return rows[:1] },
		func(rows []sourceReadRuleRow) []sourceReadRuleRow { rows[1].Position = 1; return rows },
		func(rows []sourceReadRuleRow) []sourceReadRuleRow {
			rows[1].ObservedAt = now.Add(time.Microsecond)
			return rows
		},
		func(rows []sourceReadRuleRow) []sourceReadRuleRow { rows[0].ObservedAt = time.Time{}; return rows },
		func(rows []sourceReadRuleRow) []sourceReadRuleRow { rows[1].Reason = "unknown"; return rows },
		func(rows []sourceReadRuleRow) []sourceReadRuleRow { rows[1].Reason = "explicit_deny"; return rows },
	} {
		result, err := sourceReadObservation(paths, mutate(append([]sourceReadRuleRow(nil), base...)))
		if result != nil || !errors.Is(err, errSourceReadRules) {
			t.Fatalf("malformed result allowed=%+v %v", result, err)
		}
	}
	if result, err := sourceReadObservation(paths, base); err != nil || !result.Covered {
		t.Fatalf("complete set=%+v %v", result, err)
	}
}

func TestSourceReadRulesConsumeOnlyCanonicalGrantFacts(t *testing.T) {
	if strings.Contains(currentSourceReadRulesSQL, "fulfillment_outcomes") || strings.Contains(currentSourceReadRulesSQL, "binding->") {
		t.Fatal("source read rules must not reconstruct authorization from Catalog receipt history")
	}
	for _, fact := range []string{"g.item_fingerprint = target.item_fingerprint", "g.boundary_hash = target.boundary_hash", "g.recipient_type", "g.recipient_id", "g.action = target.requested_action", "g.expires_at", "engine_access_grant_revocations"} {
		if !strings.Contains(currentSourceReadRulesSQL, fact) {
			t.Fatalf("canonical Grant observation lost %s", fact)
		}
	}
}

func TestSourceReadObservationCombinesEffectiveDeadlines(t *testing.T) {
	now := time.Date(2026, 10, 17, 8, 0, 0, 0, time.UTC)
	early, late := now.Add(time.Hour), now.Add(2*time.Hour)
	paths := []engineplugin.EngineCatalogPath{testFulfillmentRequest().Path, testFulfillmentRequest().Path}
	for _, tc := range []struct {
		name         string
		first, next  *time.Time
		nextReason   string
		covered      bool
		wantDeadline *time.Time
	}{
		{"all unlimited", nil, nil, "grant", true, nil},
		{"finite and unlimited", &late, nil, "grant", true, &late},
		{"unlimited and finite", nil, &early, "grant", true, &early},
		{"earliest required source", &late, &early, "grant", true, &early},
		{"same deadline", &early, &early, "grant", true, &early},
		{"missing source", &late, nil, "no_grant", false, nil},
		{"unavailable source", &late, nil, "target_unavailable", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := []sourceReadRuleRow{
				{Position: 1, ObservedAt: now, Reason: "grant", ExpiresAt: tc.first},
				{Position: 2, ObservedAt: now, Reason: tc.nextReason, ExpiresAt: tc.next},
			}
			result, err := sourceReadObservation(paths, rows)
			if err != nil || result == nil || result.Covered != tc.covered {
				t.Fatalf("observation=%+v error=%v", result, err)
			}
			if (result.ExpiresAt == nil) != (tc.wantDeadline == nil) ||
				(result.ExpiresAt != nil && !result.ExpiresAt.Equal(*tc.wantDeadline)) {
				t.Fatalf("deadline=%v want=%v", result.ExpiresAt, tc.wantDeadline)
			}
		})
	}
	result, err := sourceReadObservation(paths[:1], []sourceReadRuleRow{{Position: 1, ObservedAt: now, Reason: "grant", ExpiresAt: &early}})
	if err != nil {
		t.Fatal(err)
	}
	*result.Targets[0].ExpiresAt = late
	if !early.Equal(now.Add(time.Hour)) || !result.ExpiresAt.Equal(early) {
		t.Fatal("source deadline aliases input or the complete-set deadline")
	}
}

func TestSourceReadObservationRejectsInvalidDeadlines(t *testing.T) {
	now := time.Date(2026, 10, 17, 8, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Second), now.Add(time.Hour)
	path := []engineplugin.EngineCatalogPath{testFulfillmentRequest().Path}
	for _, row := range []sourceReadRuleRow{
		{Position: 1, ObservedAt: now, Reason: "grant", ExpiresAt: &past},
		{Position: 1, ObservedAt: now, Reason: "grant", ExpiresAt: &now},
		{Position: 1, ObservedAt: now, Reason: "explicit_deny", ExpiresAt: &future},
		{Position: 1, ObservedAt: now, Reason: "no_grant", ExpiresAt: &future},
	} {
		if result, err := sourceReadObservation(path, []sourceReadRuleRow{row}); result != nil || !errors.Is(err, errSourceReadRules) {
			t.Fatalf("invalid source deadline accepted: %+v %v", result, err)
		}
	}
}

func sourcePlanRequest(size int) sourceReadRequest {
	base := testFulfillmentRequest()
	paths := make([]engineplugin.EngineCatalogPath, size)
	for i := range paths {
		paths[i] = engineplugin.TabularItemPath(base.Path.EngineID, "schema", "业务.域", fmt.Sprintf("table_%03d", i))
	}
	return sourceReadRequest{Action: "read", TenantID: base.TenantID, Source: base.Operator, Targets: paths, Bindings: testReadBindings(paths...)}
}

func TestSourcePlanBatch(t *testing.T) {
	req := sourcePlanRequest(128)
	paths, targets, err := req.encode()
	if err != nil {
		t.Fatal(err)
	}
	data, err := mysqlSourceReadTargets(paths, targets)
	if err != nil {
		t.Fatal(err)
	}
	var got []struct {
		Fingerprint string            `json:"fingerprint"`
		Hash        string            `json:"hash"`
		Nodes       []json.RawMessage `json:"nodes"`
	}
	if err := json.Unmarshal(data, &got); err != nil || len(got) != len(req.Targets) {
		t.Fatalf("targets=%d: %v", len(got), err)
	}
	for i, row := range got {
		if row.Fingerprint != req.Bindings[i].ItemFingerprint || row.Hash != req.Bindings[i].BoundaryHash || len(row.Nodes) == 0 {
			t.Fatalf("lost item or ancestor scope for target %d", i)
		}
	}
}

// Run against the just-installed System schema, before tenant bootstrap.
// An absent source must be denied for every distinct position.
func TestOceanBaseSourcePlans(t *testing.T) {
	if os.Getenv("ADDP_TEST_OCEANBASE_SOURCE_PLANS") != "1" {
		t.Skip("requires isolated System installation")
	}
	db, err := bootstrap.OpenPlatformRuntime(database.Config{}, "system", &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if !database.IsOceanBase(db) {
		t.Fatal("expected OceanBase")
	}
	databasetest.RequireIndex(t, db, "engine_access_grants", "idx_source_grant_item", "tenant_id,engine_id,item_fingerprint,boundary_hash")
	databasetest.RequireIndex(t, db, "engine_access_grant_revocations", "PRIMARY", "request_id")
	var query databasetest.Select
	if err := db.Callback().Row().After("gorm:row").Register("test:source_rules", func(tx *gorm.DB) {
		query.Capture(tx, "JOIN system.engine_access_grants g")
	}); err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{1, 128} {
		query = databasetest.Select{}
		result, err := NewRepository(db).readCurrentSourceRules(t.Context(), sourcePlanRequest(size))
		if err != nil {
			t.Fatal(err)
		}
		if result.Covered || len(result.Targets) != size {
			t.Fatalf("invalid coverage for %d targets", size)
		}
		for i, target := range result.Targets {
			if target.Covered || target.Reason != "source_unavailable" {
				t.Fatalf("target %d: unexpected reason %s", i, target.Reason)
			}
		}
		query.Explain(t, db, fmt.Sprintf("source-rules-%d", size))
	}
}
