package planner

import (
	"bytes"
	"context"
	"encoding/binary"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/addp/common/datatype"
	engineplugin "github.com/addp/common/engine/plugin"
	_ "github.com/addp/common/engine/plugins/mongodb"
	"github.com/addp/common/format"
	_ "github.com/addp/common/format/plugins/csv"
	_ "github.com/addp/common/format/plugins/filegdb"
	_ "github.com/addp/common/format/plugins/geojson"
	_ "github.com/addp/common/format/plugins/json"
	_ "github.com/addp/common/format/plugins/parquet"
	_ "github.com/addp/common/format/plugins/pdf"
	_ "github.com/addp/common/format/plugins/shapefile"
	"github.com/addp/common/resourcetree"
	"github.com/addp/transfer/internal/executor"
)

func TestBuildTableTransferPlanForMongoQuerySource(t *testing.T) {
	nullable := false
	spec := TableExportTaskSpec{
		Runtime: RuntimeSpec{Boundary: runtimeBoundaryBounded},
		Load:    LoadSpec{Mode: loadModeSnapshot},
		Source: EndpointSpec{
			Locator:        "addp://engine/11/path/Outdoor/Outdoors?type=collection",
			DataType:       dataTypeTable,
			Representation: representationNative,
			Query: &QuerySourceSpec{
				Language:  "mql",
				Statement: `{"aggregate":"Outdoors","pipeline":[{"$unwind":"$members"},{"$project":{"person_id":"$members.personid","activity_id":"$_id","_id":0}}]}`,
			},
		},
		Target: EndpointSpec{
			ParentLocator:  schemaLocator(12, "public"),
			Name:           "dwd_outdoor_participation_staging",
			DataType:       dataTypeTable,
			Representation: representationNative,
			Policy:         map[string]interface{}{"apply_mode": "replace"},
		},
		Transforms: []TransformSpec{{
			Type: "field_mapping", Mode: "project",
			Fields: []FieldMappingSpec{
				{Source: "person_id", Target: "person_id", TargetType: "string", Nullable: &nullable},
				{Source: "activity_id", Target: "activity_id", TargetType: "string", Nullable: &nullable},
			},
		}},
		BatchSize: 512,
	}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		11: {Type: "mongodb", EngineID: 11, EngineVersion: 53},
		12: {Type: "postgresql", EngineID: 12, EngineVersion: 64},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan() error = %v", err)
	}
	if result.Plan.Source.EngineVersion != 53 {
		t.Fatalf("source lost actual resolved engine version: %+v", result.Plan.Source)
	}
	if result.Plan.Target.EngineVersion != 64 {
		t.Fatalf("target lost resolved engine version: %+v", result.Plan.Target)
	}
	if result.Plan.Source.Kind != executor.TableEndpointQuery || result.Plan.Source.RuntimeQuery == nil {
		t.Fatalf("query source plan = %#v", result.Plan.Source)
	}
	if result.Plan.Source.RuntimeQuery.Language != "mql" || !result.Plan.Source.RuntimeQuery.Options.ReadOnly {
		t.Fatalf("runtime query = %#v", result.Plan.Source.RuntimeQuery)
	}
	if got := result.Plan.Source.RuntimeQuery.TargetPath.StringPath(); got != "Outdoor/Outdoors" {
		t.Fatalf("query target path = %q", got)
	}
	if result.Plan.Source.ExpectedQueryReadSet == nil || len(result.Plan.Source.ExpectedQueryReadSet.Paths) != 1 ||
		result.Plan.Source.ExpectedQueryReadSet.Paths[0].StringPath() != "Outdoor/Outdoors" {
		t.Fatalf("expected query read set = %#v", result.Plan.Source.ExpectedQueryReadSet)
	}
}

func TestBuildTableTransferPlanRejectsMQLForPostgreSQLSource(t *testing.T) {
	spec := TableExportTaskSpec{
		Runtime: RuntimeSpec{Boundary: runtimeBoundaryBounded},
		Load:    LoadSpec{Mode: loadModeSnapshot},
		Source: EndpointSpec{
			Locator:        "addp://engine/11/path/public/farmland?type=table",
			DataType:       dataTypeTable,
			Representation: representationNative,
			Query: &QuerySourceSpec{
				Language:  "mql",
				Statement: `{"find":"farmland","filter":{}}`,
			},
		},
		Target: EndpointSpec{
			ParentLocator:  schemaLocator(12, "public"),
			Name:           "outdoors",
			DataType:       dataTypeTable,
			Representation: representationNative,
			Policy:         map[string]interface{}{"apply_mode": "replace"},
		},
		Transforms: []TransformSpec{{
			Type: "field_mapping", Mode: "project",
			Fields: []FieldMappingSpec{{Source: "person_id", Target: "person_id", TargetType: "string"}},
		}},
	}

	_, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		11: {Type: "postgresql", EngineID: 11},
		12: {Type: "postgresql", EngineID: 12},
	})
	if err == nil || !strings.Contains(err.Error(), `does not support language "mql"`) {
		t.Fatalf("BuildTableTransferPlan() error = %v, want capability language rejection", err)
	}
}

func TestTargetOverrideIsIndependentOfSourceQueryAndKeepsDefaultTarget(t *testing.T) {
	spec := overridableNativeTableSpec()
	if spec.Source.Query != nil {
		t.Fatal("test precondition failed: direct table source must not contain a query")
	}
	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: nativeTableSourceBinding("postgresql"),
		2: nativeTableTargetBinding("postgresql"),
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan() error = %v", err)
	}
	if !result.Plan.Target.ManagedExisting || result.Plan.Target.DeleteBeforeWrite {
		t.Fatalf("default overridable target plan = %#v", result.Plan.Target)
	}
	locator, err := NativeTableTargetLocator(spec)
	if err != nil || locator != "addp://engine/2/path/public/default_target?type=table" {
		t.Fatalf("default target locator = %q, error = %v", locator, err)
	}
}

func TestResolveTargetOverrideChangesOnlyExecutionTarget(t *testing.T) {
	spec := overridableNativeTableSpec()
	resolved, err := ResolveTargetOverride(spec, "addp://engine/9/path/staging/run_1?type=table")
	if err != nil {
		t.Fatalf("ResolveTargetOverride() error = %v", err)
	}
	if resolved.Target.ParentLocator != "addp://engine/9/path/staging?type=schema" || resolved.Target.Name != "run_1" {
		t.Fatalf("resolved target = %#v", resolved.Target)
	}
	if !resolved.Target.ManagedExisting || resolved.Target.OverridePolicy != targetOverrideExistingTableAppend {
		t.Fatalf("resolved target safety policy = %#v", resolved.Target)
	}
	if spec.Target.ParentLocator != schemaLocator(2, "public") || spec.Target.Name != "default_target" {
		t.Fatalf("saved default target was mutated: %#v", spec.Target)
	}
}

func TestTargetOverrideRejectsDestructiveOrContinuousSemantics(t *testing.T) {
	for name, mutate := range map[string]func(*TableExportTaskSpec){
		"replace":    func(spec *TableExportTaskSpec) { spec.Target.Policy["apply_mode"] = "replace" },
		"continuous": func(spec *TableExportTaskSpec) { spec.Runtime.Boundary = "continuous" },
		"encoded":    func(spec *TableExportTaskSpec) { spec.Target.Representation = "encoded" },
	} {
		t.Run(name, func(t *testing.T) {
			spec := overridableNativeTableSpec()
			mutate(&spec)
			if err := validateTableTransferSpec(spec); err == nil {
				t.Fatal("validateTableTransferSpec() succeeded, want target override safety rejection")
			}
		})
	}
}

func TestParseTableExportTaskSpecRejectsRemovedRuntimeBinding(t *testing.T) {
	config := map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "bounded"},
		"load":    map[string]interface{}{"mode": "snapshot"},
		"source": map[string]interface{}{
			"locator": "addp://engine/1/path/public/source_table?type=table", "data_type": "table", "representation": "native",
		},
		"target": map[string]interface{}{
			"binding": "runtime", "data_type": "table", "representation": "native",
			"policy": map[string]interface{}{"apply_mode": "append"},
		},
	}
	if _, err := ParseTableExportTaskSpec(config, 1000); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("ParseTableExportTaskSpec() error = %v, want removed binding rejection", err)
	}
}

func TestBuildTableTransferPlanValidatesDeclaredQueryParameterTypes(t *testing.T) {
	caps := engineplugin.NewTabularCapabilities("postgresql", engineplugin.EngineCatalogTermSchema, engineplugin.TabularCapabilityOptions{
		QueryReadSession:   true,
		SupportsParameters: true,
	})
	caps.Compute.Query.Parameters.Types = []string{"string"}

	spec := minimalRelationalQuerySourceSpec()
	spec.Source.Query.Statement = `SELECT "id" FROM "public"."roads" WHERE "id" = :p1 AND "area" >= :p2`
	spec.Source.Query.Parameters = map[string]interface{}{
		"p1": "9007199254740993",
		"p2": "12345678901234567890.12345678901234567890",
	}
	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql", EngineID: 1, Capabilities: &caps},
		2: {Type: "nfs", EngineID: 2},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan() error = %v", err)
	}
	if got := result.Plan.Source.RuntimeQuery.Options.Parameters; got["p1"] != "9007199254740993" || got["p2"] != "12345678901234567890.12345678901234567890" {
		t.Fatalf("runtime parameters = %#v, want lossless decimal text", got)
	}

	spec.Source.Query.Statement = `SELECT "id" FROM "public"."roads" WHERE "active" = :p1`
	spec.Source.Query.Parameters = map[string]interface{}{"p1": true}
	_, err = BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql", EngineID: 1, Capabilities: &caps},
		2: {Type: "nfs", EngineID: 2},
	})
	if err == nil || !strings.Contains(err.Error(), `parameter "p1" uses undeclared type "boolean"`) {
		t.Fatalf("BuildTableTransferPlan() error = %v, want undeclared parameter type rejection", err)
	}
}

func TestBuildTableTransferPlanRejectsLossyJSONIntegerQueryParameter(t *testing.T) {
	spec := minimalRelationalQuerySourceSpec()
	spec.Source.Query.Statement = `SELECT "id" FROM "public"."roads" WHERE "id" = :p1`
	spec.Source.Query.Parameters = map[string]interface{}{"p1": float64(9007199254740992)}

	_, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql", EngineID: 1},
		2: {Type: "nfs", EngineID: 2},
	})
	if err == nil || !strings.Contains(err.Error(), "cannot be represented losslessly as JSON number") {
		t.Fatalf("BuildTableTransferPlan() error = %v, want lossy JSON integer rejection", err)
	}

	spec.Source.Query.Parameters = map[string]interface{}{"p1": int64(9007199254740992)}
	_, err = BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql", EngineID: 1},
		2: {Type: "nfs", EngineID: 2},
	})
	if err == nil || !strings.Contains(err.Error(), "cannot be represented losslessly as JSON number") {
		t.Fatalf("BuildTableTransferPlan() error = %v, want unsafe int64 rejection", err)
	}
}

func TestValidateQueryParameterValuesFailsClosed(t *testing.T) {
	query := &engineplugin.QueryCapability{
		Supported:   true,
		Languages:   []string{"sql"},
		ReadSession: true,
		Parameters: &engineplugin.QueryParameterCapability{
			Supported: true,
			Languages: []string{"mql"},
			Types:     []string{"string"},
		},
	}
	if err := validateQueryParameterValues(query, "sql", map[string]interface{}{"p1": "active"}); err == nil || !strings.Contains(err.Error(), `not declared for language "sql"`) {
		t.Fatalf("validateQueryParameterValues() error = %v, want language rejection", err)
	}

	query.Parameters = nil
	if err := validateQueryParameterValues(query, "sql", map[string]interface{}{"p1": "active"}); err == nil || !strings.Contains(err.Error(), "parameters are not declared") {
		t.Fatalf("validateQueryParameterValues() error = %v, want missing capability rejection", err)
	}

	if err := validateQueryParameterValues(query, "sql", nil); err != nil {
		t.Fatalf("empty parameters should not require parameter capability: %v", err)
	}
}

func TestBuildTableTransferPlanRejectsBareMongoPipeline(t *testing.T) {
	spec := TableExportTaskSpec{
		Runtime: RuntimeSpec{Boundary: runtimeBoundaryBounded},
		Load:    LoadSpec{Mode: loadModeSnapshot},
		Source: EndpointSpec{
			Locator:        "addp://engine/11/path/Outdoor/Persons?type=collection",
			DataType:       dataTypeTable,
			Representation: representationNative,
			Query: &QuerySourceSpec{
				Language:  "mql",
				Statement: `[{"$project":{"person_id":"$_id"}}]`,
			},
		},
		Target: EndpointSpec{
			ParentLocator:  schemaLocator(12, "public"),
			Name:           "dim_outdoor_person_staging",
			DataType:       dataTypeTable,
			Representation: representationNative,
			Policy:         map[string]interface{}{"apply_mode": "replace"},
		},
		Transforms: []TransformSpec{{
			Type: "field_mapping", Mode: "project",
			Fields: []FieldMappingSpec{{Source: "person_id", Target: "person_id", TargetType: "string"}},
		}},
	}

	_, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		11: {Type: "mongodb", EngineID: 11},
		12: {Type: "postgresql", EngineID: 12},
	})
	if err == nil || !strings.Contains(err.Error(), "MQL query must be a JSON object") {
		t.Fatalf("BuildTableTransferPlan() error = %v, want MQL command object error", err)
	}
}

func TestQuerySourceRequiresExplicitTypedProjectMapping(t *testing.T) {
	spec := minimalEncodedToNativeSpec()
	spec.Source = EndpointSpec{
		Locator:        "addp://engine/11/path/Outdoor?type=database",
		DataType:       dataTypeTable,
		Representation: representationNative,
		Query:          &QuerySourceSpec{Language: "mql", Statement: `{"aggregate":"Outdoors","pipeline":[]}`},
	}
	_, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		11: {Type: "mongodb", EngineID: 11},
		2:  {Type: "postgresql", EngineID: 2},
	})
	if err == nil || !strings.Contains(err.Error(), "project field_mapping") {
		t.Fatalf("BuildTableTransferPlan() error = %v, want typed project mapping error", err)
	}
}

func TestValidateQueryInputsAcceptsSameEngineResourceLocators(t *testing.T) {
	source := EndpointSpec{
		Locator: "addp://engine/11/path/public/activities?type=table",
		Query: &QuerySourceSpec{Inputs: []QueryInputSpec{
			{Name: "activities", Locator: "addp://engine/11/path/public/activities?type=table&item_id=22"},
			{Name: "persons", Locator: "addp://engine/11/path/public/persons?type=table&item_id=23"},
		}},
	}

	if err := validateQueryInputs(source); err != nil {
		t.Fatalf("validateQueryInputs() error = %v", err)
	}
}

func TestValidateQueryInputsRejectsDifferentEngine(t *testing.T) {
	source := EndpointSpec{
		Locator: "addp://engine/11/path/public/activities?type=table",
		Query: &QuerySourceSpec{Inputs: []QueryInputSpec{
			{Name: "persons", Locator: "addp://engine/12/path/public/persons?type=table&item_id=23"},
		}},
	}

	err := validateQueryInputs(source)
	if err == nil || !strings.Contains(err.Error(), "must use source engine 11") {
		t.Fatalf("validateQueryInputs() error = %v", err)
	}
}

func TestValidateQueryInputsRejectsDuplicateNames(t *testing.T) {
	source := EndpointSpec{
		Locator: "addp://engine/11/path/public/activities?type=table",
		Query: &QuerySourceSpec{Inputs: []QueryInputSpec{
			{Name: "activities", Locator: "addp://engine/11/path/public/activities?type=table"},
			{Name: "activities", Locator: "addp://engine/11/path/public/archive_activities?type=table"},
		}},
	}

	err := validateQueryInputs(source)
	if err == nil || !strings.Contains(err.Error(), "is duplicated") {
		t.Fatalf("validateQueryInputs() error = %v", err)
	}
}

func TestValidateQueryInputsRejectsUnstableOrder(t *testing.T) {
	source := EndpointSpec{
		Locator: "addp://engine/11/path/public/activities?type=table",
		Query: &QuerySourceSpec{Inputs: []QueryInputSpec{
			{Name: "persons", Locator: "addp://engine/11/path/public/persons?type=table"},
			{Name: "activities", Locator: "addp://engine/11/path/public/activities?type=table"},
		}},
	}

	err := validateQueryInputs(source)
	if err == nil || !strings.Contains(err.Error(), "must be sorted by name") {
		t.Fatalf("validateQueryInputs() error = %v", err)
	}
}

func TestBuildExpectedQueryReadSetUsesDeclaredInputLeavesInsteadOfAnchor(t *testing.T) {
	model := engineplugin.DynamicSchemaCatalogModel()
	anchor := engineplugin.EngineCatalogBranchPath(model, 11, engineplugin.EngineCatalogTermDatabase, "Outdoor")
	endpoint := EndpointSpec{
		Query: &QuerySourceSpec{Inputs: []QueryInputSpec{
			{Name: "activities", Locator: "addp://engine/11/path/Outdoor/Outdoors?type=collection"},
			{Name: "persons", Locator: "addp://engine/11/path/Outdoor/Persons?type=collection"},
		}},
	}

	readSet, inputs, err := buildExpectedQueryReadSet(endpoint, model, anchor)
	if err != nil {
		t.Fatalf("buildExpectedQueryReadSet() error = %v", err)
	}
	if len(inputs) != 2 || inputs[0].Port != "activities" || inputs[0].Path.StringPath() != "Outdoor/Outdoors" || inputs[1].Port != "persons" || len(readSet.Paths) != 2 || readSet.Paths[0].StringPath() != "Outdoor/Outdoors" || readSet.Paths[1].StringPath() != "Outdoor/Persons" {
		t.Fatalf("expected read set = %#v", readSet.Paths)
	}
}

func TestBuildExpectedQueryReadSetRejectsBranchAnchorWithoutInputs(t *testing.T) {
	model := engineplugin.DynamicSchemaCatalogModel()
	anchor := engineplugin.EngineCatalogBranchPath(model, 11, engineplugin.EngineCatalogTermDatabase, "Outdoor")

	_, _, err := buildExpectedQueryReadSet(EndpointSpec{Query: &QuerySourceSpec{}}, model, anchor)
	if err == nil || !strings.Contains(err.Error(), "must use a catalog leaf locator") {
		t.Fatalf("buildExpectedQueryReadSet() error = %v", err)
	}
}

func TestParseInfraLocatorURIForMinioObject(t *testing.T) {
	loc, err := ParseInfraLocatorURI("addp-infra://object/manager/tenant_7/import/20260619/upload/roads.shp?type=object")
	if err != nil {
		t.Fatalf("ParseInfraLocatorURI failed: %v", err)
	}
	if loc.Kind != "object" || loc.Namespace != "manager" || loc.Type != resourcetree.TypeObject {
		t.Fatalf("locator = %#v, want minio manager object locator", loc)
	}
	if got := strings.Join(loc.Path, "/"); got != "tenant_7/import/20260619/upload/roads.shp" {
		t.Fatalf("locator path = %q, want tenant_7/import/20260619/upload/roads.shp", got)
	}

	catalogPath, err := loc.EngineCatalogPath()
	if err != nil {
		t.Fatalf("EngineCatalogPath failed: %v", err)
	}
	if catalogPath.EngineID != 0 {
		t.Fatalf("catalog engine id = %d, want 0 for infra resolver path", catalogPath.EngineID)
	}
	if got := catalogPath.StringPath(); got != "manager/tenant_7/import/20260619/upload/roads.shp" {
		t.Fatalf("catalog path = %q, want manager/tenant_7/import/20260619/upload/roads.shp", got)
	}
}

func TestInfraLocatorChildPreservesInfraScheme(t *testing.T) {
	parent, err := ParseInfraLocatorURI("addp-infra://object/manager/tenant_1/export/20260902/session-id?type=prefix")
	if err != nil {
		t.Fatal(err)
	}
	child, err := parent.Child("Persons.ejsonl", resourcetree.TypeObject)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := child.ToURI(), "addp-infra://object/manager/tenant_1/export/20260902/session-id/Persons.ejsonl?type=object"; got != want {
		t.Fatalf("child locator = %q, want %q", got, want)
	}
	if got := parent.ToURI(); got != "addp-infra://object/manager/tenant_1/export/20260902/session-id?type=prefix" {
		t.Fatalf("parent locator mutated: %q", got)
	}
}

func TestInfraLocatorChildRejectsNestedName(t *testing.T) {
	parent, err := ParseInfraLocatorURI("addp-infra://object/manager/export?type=prefix")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parent.Child("nested/Persons.ejsonl", resourcetree.TypeObject); err == nil {
		t.Fatal("Child() accepted a nested name")
	}
}

func TestBuildTableTransferPlanForInfraObjectToNativeTable(t *testing.T) {
	spec := minimalEncodedToNativeSpec()
	spec.Source.Locator = infraObjectLocator("manager", "tenant_7/import/20260619/upload/roads.shp")
	spec.Source.Format = format.FormatShapefile
	spec.Source.Options = map[string]interface{}{"encoding": "GBK"}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		0: {Type: "minio"},
		2: {Type: "postgresql"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.SourceEngineType != "minio" || result.TargetEngineType != "postgresql" {
		t.Fatalf("engine types = %q -> %q, want minio -> postgresql", result.SourceEngineType, result.TargetEngineType)
	}
	if result.Plan.Source.Kind != executor.TableEndpointEncoded || result.Plan.Target.Kind != executor.TableEndpointNative {
		t.Fatalf("endpoint kinds = %q -> %q, want encoded -> native", result.Plan.Source.Kind, result.Plan.Target.Kind)
	}
	if got := result.Plan.Source.Path.StringPath(); got != "manager/tenant_7/import/20260619/upload/roads.shp" {
		t.Fatalf("source path = %q, want infra manager object path", got)
	}
	if got := result.Plan.Target.Path.StringPath(); got != "public/roads" {
		t.Fatalf("target path = %q, want public/roads", got)
	}
	if result.Plan.Source.ParseOptions == nil || result.Plan.Source.ParseOptions.Encoding != "GBK" {
		t.Fatalf("source parse options = %#v, want GBK encoding", result.Plan.Source.ParseOptions)
	}
}

func TestBuildTableTransferPlanForNativeTableToInfraPrefix(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.ParentLocator = infraPrefixLocator("manager", "tenant_7/export/20260619/export-uuid")
	spec.Target.Name = "roads"
	spec.Target.Format = format.FormatCSV

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		0: {Type: "minio"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.SourceEngineType != "postgresql" || result.TargetEngineType != "minio" {
		t.Fatalf("engine types = %q -> %q, want postgresql -> minio", result.SourceEngineType, result.TargetEngineType)
	}
	if result.Plan.Source.Kind != executor.TableEndpointNative || result.Plan.Target.Kind != executor.TableEndpointEncoded {
		t.Fatalf("endpoint kinds = %q -> %q, want native -> encoded", result.Plan.Source.Kind, result.Plan.Target.Kind)
	}
	if got := result.Plan.Target.Path.StringPath(); got != "manager/tenant_7/export/20260619/export-uuid/roads.csv" {
		t.Fatalf("target path = %q, want infra manager export object path", got)
	}
}

func TestBuildTableTransferPlanForNativeTableToEncodedFile(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.BatchSize = 500
	spec.Target.Policy = map[string]interface{}{"apply_mode": "replace"}
	resolver := StaticEngineResolver{
		1: {Type: "postgresql", ConnInfo: engineplugin.ConnectionInfo{"database": "gis"}},
		2: {Type: "nfs", ConnInfo: engineplugin.ConnectionInfo{"server": "127.0.0.1", "export_path": "/data"}},
	}

	result, err := BuildTableTransferPlan(spec, resolver)
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}

	if result.SourceEngineType != "postgresql" || result.TargetEngineType != "nfs" {
		t.Fatalf("engine types = %q -> %q, want postgresql -> nfs", result.SourceEngineType, result.TargetEngineType)
	}
	if result.Plan.Source.Kind != executor.TableEndpointNative || result.Plan.Target.Kind != executor.TableEndpointEncoded {
		t.Fatalf("endpoint kinds = %q -> %q, want native -> encoded", result.Plan.Source.Kind, result.Plan.Target.Kind)
	}
	if result.Plan.BatchSize != 500 {
		t.Fatalf("batch size = %d, want 500", result.Plan.BatchSize)
	}
	if got := result.Plan.Source.Path.StringPath(); got != "public/roads" {
		t.Fatalf("source path = %q, want public/roads", got)
	}
	if got := result.Plan.Target.Path.StringPath(); got != "exports/roads.csv" {
		t.Fatalf("target path = %q, want exports/roads.csv", got)
	}
	if result.Plan.Target.Format != format.FormatCSV {
		t.Fatalf("target format = %q, want csv", result.Plan.Target.Format)
	}
	if !result.Plan.Target.DeleteBeforeWrite {
		t.Fatal("target delete before write = false, want true")
	}
	if result.Plan.Target.ContentWrite.Overwrite {
		t.Fatal("content write overwrite = true, want false; overwrite is planned as delete-before-write")
	}
	if result.Plan.Target.FormatOptions == nil {
		t.Fatal("write options is nil")
	}
}

func TestBuildTableTransferPlanIncludesFieldMappingTransform(t *testing.T) {
	nullable := false
	spec := minimalNativeToEncodedSpec()
	spec.Transforms = []TransformSpec{{
		Type: "field_mapping",
		Mode: "project",
		Fields: []FieldMappingSpec{
			{Source: "id", Target: "road_id", TargetType: "bigint", Nullable: &nullable},
			{Source: "geom", Target: "geometry", TargetType: "geometry", Nullable: &nullable},
			{Target: "created_by", TargetType: "string", Default: "transfer"},
		},
	}}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if len(result.Plan.Transforms) != 1 {
		t.Fatalf("transforms = %#v, want one transform", result.Plan.Transforms)
	}
	fieldMapping := result.Plan.Transforms[0].FieldMapping
	if fieldMapping == nil {
		t.Fatal("field mapping transform is nil")
	}
	if fieldMapping.Mode != executor.FieldMappingModeProject {
		t.Fatalf("field mapping mode = %q, want project", fieldMapping.Mode)
	}
	if len(fieldMapping.Fields) != 3 {
		t.Fatalf("field mappings = %#v, want 3 fields", fieldMapping.Fields)
	}
	if fieldMapping.Fields[0].Target != "road_id" || fieldMapping.Fields[0].Nullable {
		t.Fatalf("first field mapping = %#v, want road_id nullable=false", fieldMapping.Fields[0])
	}
	if fieldMapping.Fields[2].Default != "transfer" || !fieldMapping.Fields[2].Nullable {
		t.Fatalf("third field mapping = %#v, want default transfer nullable=true", fieldMapping.Fields[2])
	}
}

func TestBuildTableTransferPlanPushesFieldSelectionForNativeSourceProjectMapping(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Transforms = []TransformSpec{{
		Type: "field_mapping",
		Mode: "project",
		Fields: []FieldMappingSpec{
			{Source: "id", Target: "road_id"},
			{Source: "name", Target: "road_name"},
			{Target: "created_by", Default: "transfer"},
		},
	}}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	selection, ok := result.Plan.Source.ReadOptions[format.FieldSelectionOptionKey].(*format.FieldSelectionOptions)
	if !ok || selection == nil {
		t.Fatalf("source read options = %#v, want field selection", result.Plan.Source.ReadOptions)
	}
	want := []string{"id", "name"}
	if len(selection.Include) != len(want) {
		t.Fatalf("field selection include = %#v, want %#v", selection.Include, want)
	}
	for i, field := range want {
		if selection.Include[i] != field {
			t.Fatalf("field selection include = %#v, want %#v", selection.Include, want)
		}
	}
}

func TestBuildTableTransferPlanPushesFieldSelectionForEncodedSourceProjectMapping(t *testing.T) {
	spec := minimalEncodedToEncodedSpec()
	spec.Transforms = []TransformSpec{{
		Type: "field_mapping",
		Mode: "project",
		Fields: []FieldMappingSpec{
			{Source: "id", Target: "road_id"},
			{Source: "name", Target: "road_name"},
			{Source: "id", Target: "id_copy"},
			{Target: "created_by", Default: "transfer"},
		},
	}}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	selection := result.Plan.Source.ParseOptions.FieldSelection
	if selection == nil {
		t.Fatal("source field selection is nil")
	}
	if selection.EffectiveMissingFieldPolicy() != format.MissingFieldError {
		t.Fatalf("missing field policy = %q, want error", selection.EffectiveMissingFieldPolicy())
	}
	want := []string{"id", "name"}
	if len(selection.Include) != len(want) {
		t.Fatalf("field selection include = %#v, want %#v", selection.Include, want)
	}
	for i, field := range want {
		if selection.Include[i] != field {
			t.Fatalf("field selection include = %#v, want %#v", selection.Include, want)
		}
	}
}

func TestBuildTableTransferPlanDoesNotPushFieldSelectionForPassthroughMapping(t *testing.T) {
	spec := minimalEncodedToEncodedSpec()
	spec.Transforms = []TransformSpec{{
		Type: "field_mapping",
		Mode: "passthrough",
		Fields: []FieldMappingSpec{
			{Source: "id", Target: "road_id"},
			{Target: "created_by", Default: "transfer"},
		},
	}}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.ParseOptions.FieldSelection != nil {
		t.Fatalf("source field selection = %#v, want nil for passthrough", result.Plan.Source.ParseOptions.FieldSelection)
	}
}

func TestBuildTableTransferPlanDoesNotPushNativeFieldSelectionForPassthroughMapping(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Transforms = []TransformSpec{{
		Type: "field_mapping",
		Mode: "passthrough",
		Fields: []FieldMappingSpec{
			{Source: "id", Target: "road_id"},
			{Target: "created_by", Default: "transfer"},
		},
	}}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.ReadOptions != nil {
		t.Fatalf("source read options = %#v, want nil for passthrough", result.Plan.Source.ReadOptions)
	}
}

func TestBuildTableTransferPlanForObjectTarget(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	setObjectTarget(&spec, 2, "exports", "roads.csv")

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "s3"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if got := result.Plan.Target.Path.StringPath(); got != "exports/roads.csv" {
		t.Fatalf("target path = %q, want exports/roads.csv", got)
	}
}

func TestBuildTableTransferPlanAppendsTargetExtensionForObjectTarget(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.Format = format.FormatParquet
	setObjectTarget(&spec, 2, "exports", "lake3")

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "minio"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if got := result.Plan.Target.Path.StringPath(); got != "exports/lake3.parquet" {
		t.Fatalf("target path = %q, want exports/lake3.parquet", got)
	}
}

func TestBuildTableTransferPlanAppendsTargetExtensionForFileTarget(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.Format = format.FormatCSV
	setFileTarget(&spec, 2, "exports/roads")

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if got := result.Plan.Target.Path.StringPath(); got != "exports/roads.csv" {
		t.Fatalf("target path = %q, want exports/roads.csv", got)
	}
}

func TestBuildTableTransferPlanRejectsConflictingTargetExtension(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.Format = format.FormatParquet
	setFileTarget(&spec, 2, "exports/roads.csv")

	_, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "nfs"},
	})
	if err == nil {
		t.Fatal("BuildTableTransferPlan succeeded, want extension conflict error")
	}
	if !strings.Contains(err.Error(), "target path extension") || !strings.Contains(err.Error(), ".parquet") {
		t.Fatalf("error = %q, want target extension conflict", err)
	}
}

func TestBuildTableTransferPlanAppendsLogicalJSONTargetExtensions(t *testing.T) {
	tests := []struct {
		name    string
		options map[string]interface{}
		want    string
	}{
		{name: "json array", options: map[string]interface{}{"json_mode": "array"}, want: "exports/roads.json"},
		{name: "json lines", options: map[string]interface{}{"json_mode": "jsonl"}, want: "exports/roads.jsonl"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec := minimalNativeToEncodedSpec()
			spec.Target.Format = format.FormatJSON
			spec.Target.Options = tt.options
			setFileTarget(&spec, 2, "exports/roads")

			result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
				1: {Type: "postgresql"},
				2: {Type: "nfs"},
			})
			if err != nil {
				t.Fatalf("BuildTableTransferPlan failed: %v", err)
			}
			if got := result.Plan.Target.Path.StringPath(); got != tt.want {
				t.Fatalf("target path = %q, want %s", got, tt.want)
			}
		})
	}
}

func TestBuildTableTransferPlanAppendsGeoJSONTargetExtension(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.Format = format.FormatGeoJSON
	setFileTarget(&spec, 2, "exports/roads")

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if got := result.Plan.Target.Path.StringPath(); got != "exports/roads.geojson" {
		t.Fatalf("target path = %q, want exports/roads.geojson", got)
	}
}

func TestBuildTableTransferPlanAllowsJSONTableWriter(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.Format = format.FormatJSON
	setFileTarget(&spec, 2, "exports/roads.jsonl")
	spec.Target.Options = map[string]interface{}{"json_mode": "jsonl"}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Target.Format != format.FormatJSON {
		t.Fatalf("target format = %q, want json", result.Plan.Target.Format)
	}
	if result.Plan.Target.FormatOptions == nil || result.Plan.Target.FormatOptions.ExtraParams["json_mode"] != "jsonl" {
		t.Fatalf("write options = %#v, want json_mode passthrough", result.Plan.Target.FormatOptions)
	}
}

func TestBuildTableTransferPlanPassesGeoJSONWriteOptions(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.Format = format.FormatGeoJSON
	setFileTarget(&spec, 2, "exports/roads.geojson")
	spec.Target.Options = map[string]interface{}{
		"geometry_field": "geom",
	}
	sourceSpatial := datatype.NewSingleGeometrySpatialInfo("geom", "Point", 3857, 2)
	sourceSpatial.Extent = &datatype.BoundingBox{1000000, 2000000, 1100000, 2100000}
	spec.Source.Attributes = tableSourceAttributes("single", "table", "public/roads", nil, []map[string]interface{}{
		{"name": "geom", "type": "geometry"},
	}, datatype.SpatialInfoPayload(sourceSpatial))

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {
			Type: "postgresql",
			Capabilities: &engineplugin.EngineCapabilities{
				SchemaVersion: engineplugin.CapabilitiesSchemaVersion,
				EngineType:    "postgresql",
				Storage: &engineplugin.StorageCapabilities{
					Store: &engineplugin.StoreCapability{
						TableReadSpatialTransform: true,
					},
				},
			},
		},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Target.Format != format.FormatGeoJSON {
		t.Fatalf("target format = %q, want geojson", result.Plan.Target.Format)
	}
	if result.Plan.Target.FormatOptions == nil || result.Plan.Target.FormatOptions.ExtraParams["geometry_field"] != "geom" {
		t.Fatalf("write options = %#v, want geojson geometry write options", result.Plan.Target.FormatOptions)
	}
	if result.Plan.Source.ReadOptions["geometry_encoding"] != "geojson" || result.Plan.Source.ReadOptions["geometry_field"] != "geom" {
		t.Fatalf("read options = %#v, want geojson geometry read options", result.Plan.Source.ReadOptions)
	}
	if result.Plan.Source.ReadOptions["geometry_target_srid"] != 4326 || result.Plan.Source.ReadOptions["geometry_transform_policy"] != "required" {
		t.Fatalf("read options = %#v, want required spatial transform hints", result.Plan.Source.ReadOptions)
	}
	if result.Plan.Source.SpatialInfo == nil || result.Plan.Source.SpatialInfo.PrimarySRIDValue() != 4326 ||
		result.Plan.Source.SpatialInfo.PrimaryCRSRef() != "EPSG:4326" {
		t.Fatalf("source spatial info = %#v, want target CRS after source-side transform", result.Plan.Source.SpatialInfo)
	}
	if result.Plan.Source.SpatialInfo.Extent != nil {
		t.Fatalf("source spatial extent = %#v, want cleared extent after source-side transform", result.Plan.Source.SpatialInfo.Extent)
	}
	if len(result.Plan.Transforms) != 0 {
		t.Fatalf("transforms = %#v, want no synthetic spatial transform on native source", result.Plan.Transforms)
	}
}

func TestBuildTableTransferPlanRequestsEWKBForNativeSpatialSourceToShapefile(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.Format = format.FormatShapefile
	setFileTarget(&spec, 2, "exports/roads.shp")
	spec.Target.Options = map[string]interface{}{
		"geometry_field": "geom",
	}
	spec.Source.Attributes = tableSourceAttributes("single", "table", "public/roads", nil, []map[string]interface{}{
		{"name": "geom", "type": "geometry"},
	}, datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("geom", "Point", 4326, 2)))

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.ReadOptions[engineplugin.TableReadHintGeometryEncoding] != "ewkb" {
		t.Fatalf("source read options = %#v, want ewkb geometry encoding", result.Plan.Source.ReadOptions)
	}
	if len(result.Plan.Transforms) != 0 {
		t.Fatalf("transforms = %#v, want no reproject for shapefile target", result.Plan.Transforms)
	}
}

func TestBuildTableTransferPlanAllowsNativeGeoJSONExportWhenSourceAlready4326WithoutReadTransform(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.Format = format.FormatGeoJSON
	setFileTarget(&spec, 2, "exports/roads.geojson")
	spec.Target.Options = map[string]interface{}{
		"geometry_field": "geom",
	}
	spec.Source.Attributes = tableSourceAttributes("single", "table", "public/roads", nil, []map[string]interface{}{
		{"name": "geom", "type": "geometry"},
	}, datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("geom", "Point", 4326, 2)))

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: nativeTableSourceBinding("native_table_source"),
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.ReadOptions[engineplugin.TableReadHintGeometryEncoding] != "ewkb" {
		t.Fatalf("source read options = %#v, want ewkb geometry encoding", result.Plan.Source.ReadOptions)
	}
	if len(result.Plan.Transforms) != 0 {
		t.Fatalf("transforms = %#v, want no transform for 4326 native source", result.Plan.Transforms)
	}
}

func TestBuildTableTransferPlanRejectsNativeGeoJSONExportWithoutReadTransformWhenCRSDiffers(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.Format = format.FormatGeoJSON
	setFileTarget(&spec, 2, "exports/roads.geojson")
	spec.Source.Attributes = tableSourceAttributes("single", "table", "public/roads", nil, []map[string]interface{}{
		{"name": "geom", "type": "geometry"},
	}, datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("geom", "Point", 3857, 2)))

	_, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: nativeTableSourceBinding("native_table_source"),
		2: {Type: "nfs"},
	})
	if err == nil {
		t.Fatal("BuildTableTransferPlan succeeded, want missing read_transform error")
	}
	if !strings.Contains(err.Error(), "does not support spatial transform") {
		t.Fatalf("error = %q, want missing spatial transform capability error", err)
	}
}

func TestBuildTableTransferPlanAddsSpatialReprojectTransformForEncodedGeoJSONSource(t *testing.T) {
	spec := minimalEncodedToEncodedSpec()
	spec.Source.Locator = fileLocator(1, "imports/roads.shp")
	spec.Source.Format = format.FormatShapefile
	spec.Source.Attributes = tableSourceAttributes("multi", "shapefile", "imports/roads.shp", []map[string]interface{}{
		{"path": "imports/roads.shp", "role": "main", "extension": ".shp", "required": true, "primary": true},
		{"path": "imports/roads.shx", "role": "index", "extension": ".shx", "required": true},
		{"path": "imports/roads.dbf", "role": "attributes", "extension": ".dbf", "required": true},
	}, []map[string]interface{}{
		{"name": "geom", "type": "geometry"},
	}, datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("geom", "MultiPolygon", 3857, 2)))
	setFileTarget(&spec, 2, "exports/roads.geojson")
	spec.Target.Format = format.FormatGeoJSON
	spec.Target.Options = map[string]interface{}{
		"geometry_field": "geom",
	}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.ParseOptions == nil || result.Plan.Source.ParseOptions.GeometryEncoding != format.GeometryEncodingEWKB {
		t.Fatalf("source parse options = %#v, want ewkb for spatial batch transform", result.Plan.Source.ParseOptions)
	}
	if len(result.Plan.Transforms) != 1 {
		t.Fatalf("transforms = %#v, want one synthetic spatial transform", result.Plan.Transforms)
	}
	transform := result.Plan.Transforms[0]
	if transform.Type != "spatial_reproject" || transform.SpatialReproject == nil {
		t.Fatalf("transform = %#v, want spatial reproject plan", transform)
	}
	if !transform.SpatialReproject.Reproject || transform.SpatialReproject.GeometryColumn != "geom" {
		t.Fatalf("spatial reproject plan = %#v, want reprojected geom batch", transform.SpatialReproject)
	}
	if transform.SpatialReproject.SourceCRS != "EPSG:3857" || transform.SpatialReproject.TargetCRS != "EPSG:4326" {
		t.Fatalf("spatial reproject plan = %#v, want CRS conversion", transform.SpatialReproject)
	}
}

func TestBuildTableTransferPlanSkipsSpatialReprojectForEncodedGeoJSONSourceAlready4326(t *testing.T) {
	spec := minimalEncodedToEncodedSpec()
	spec.Source.Locator = fileLocator(1, "imports/roads.shp")
	spec.Source.Format = format.FormatShapefile
	spec.Source.Attributes = tableSourceAttributes("multi", "shapefile", "imports/roads.shp", []map[string]interface{}{
		{"path": "imports/roads.shp", "role": "main", "extension": ".shp", "required": true, "primary": true},
		{"path": "imports/roads.shx", "role": "index", "extension": ".shx", "required": true},
		{"path": "imports/roads.dbf", "role": "attributes", "extension": ".dbf", "required": true},
	}, []map[string]interface{}{
		{"name": "geom", "type": "geometry"},
	}, datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("geom", "MultiPolygon", 4326, 2)))
	setFileTarget(&spec, 2, "exports/roads.geojson")
	spec.Target.Format = format.FormatGeoJSON
	spec.Target.Options = map[string]interface{}{
		"geometry_field": "geom",
	}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.ParseOptions == nil || result.Plan.Source.ParseOptions.GeometryEncoding != format.GeometryEncodingEWKB {
		t.Fatalf("source parse options = %#v, want ewkb for GeoJSON writer", result.Plan.Source.ParseOptions)
	}
	if len(result.Plan.Transforms) != 0 {
		t.Fatalf("transforms = %#v, want no spatial reproject when source CRS already matches GeoJSON CRS", result.Plan.Transforms)
	}
}

func TestBuildTableTransferPlanRequestsEWKBForGeoJSONToShapefile(t *testing.T) {
	spec := minimalEncodedToEncodedSpec()
	spec.Source.Locator = fileLocator(1, "imports/roads.geojson")
	spec.Source.Format = format.FormatGeoJSON
	spec.Source.Attributes = tableSourceAttributes("single", "geojson", "imports/roads.geojson", nil, []map[string]interface{}{
		{"name": "geometry", "type": "geometry"},
	}, datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("geometry", "Point", 4326, 2)))
	setFileTarget(&spec, 2, "exports/roads.shp")
	spec.Target.Format = format.FormatShapefile
	spec.Target.Options = map[string]interface{}{
		"geometry_field": "geometry",
	}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.ParseOptions == nil || result.Plan.Source.ParseOptions.GeometryEncoding != format.GeometryEncodingEWKB {
		t.Fatalf("source parse options = %#v, want ewkb for spatial encoded transfer", result.Plan.Source.ParseOptions)
	}
	if len(result.Plan.Transforms) != 0 {
		t.Fatalf("transforms = %#v, want no reproject for shapefile target", result.Plan.Transforms)
	}
}

func TestBuildTableTransferPlanKeepsNativeEncodingForGeoJSONToGeoJSON(t *testing.T) {
	spec := minimalEncodedToEncodedSpec()
	spec.Source.Locator = fileLocator(1, "imports/roads.geojson")
	spec.Source.Format = format.FormatGeoJSON
	spec.Source.Attributes = tableSourceAttributes("single", "geojson", "imports/roads.geojson", nil, []map[string]interface{}{
		{"name": "geometry", "type": "geometry"},
	}, datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("geometry", "Point", 4326, 2)))
	setFileTarget(&spec, 2, "exports/roads.geojson")
	spec.Target.Format = format.FormatGeoJSON
	spec.Target.Options = map[string]interface{}{
		"geometry_field": "geometry",
	}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.ParseOptions == nil || result.Plan.Source.ParseOptions.GeometryEncoding != format.GeometryEncodingGeoJSON {
		t.Fatalf("source parse options = %#v, want native geojson geometry encoding", result.Plan.Source.ParseOptions)
	}
	if len(result.Plan.Transforms) != 0 {
		t.Fatalf("transforms = %#v, want no transform for native GeoJSON passthrough", result.Plan.Transforms)
	}
}

func TestBuildTableTransferPlanRejectsGeoJSONToGeoJSONWhenSourceCRSUnknown(t *testing.T) {
	spatial := datatype.NewSingleGeometrySpatialInfo("geometry", "Point", 0, 2)
	spatial.Extent = &datatype.BoundingBox{12958175.1, 4855942.3, 12958200.2, 4855960.4}

	spec := minimalEncodedToEncodedSpec()
	spec.Source.Locator = fileLocator(1, "imports/projected.geojson")
	spec.Source.Format = format.FormatGeoJSON
	spec.Source.Attributes = tableSourceAttributes("single", "geojson", "imports/projected.geojson", nil, []map[string]interface{}{
		{"name": "geometry", "type": "geometry"},
	}, datatype.SpatialInfoPayload(spatial))
	setFileTarget(&spec, 2, "exports/projected.geojson")
	spec.Target.Format = format.FormatGeoJSON

	_, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "nfs"},
	})
	if err == nil {
		t.Fatal("BuildTableTransferPlan succeeded, want source CRS error")
	}
	if !strings.Contains(err.Error(), "source CRS is required") {
		t.Fatalf("error = %q, want source CRS requirement", err)
	}
}

func TestBuildTableTransferPlanKeepsNativeEncodingForShapefileToShapefile(t *testing.T) {
	spec := minimalEncodedToEncodedSpec()
	spec.Source.Locator = fileLocator(1, "imports/roads.shp")
	spec.Source.Format = format.FormatShapefile
	spec.Source.Attributes = tableSourceAttributes("multi", "shapefile", "imports/roads.shp", []map[string]interface{}{
		{"path": "imports/roads.shp", "role": "main", "extension": ".shp", "required": true, "primary": true},
		{"path": "imports/roads.shx", "role": "index", "extension": ".shx", "required": true},
		{"path": "imports/roads.dbf", "role": "attributes", "extension": ".dbf", "required": true},
	}, []map[string]interface{}{
		{"name": "geom", "type": "geometry"},
	}, datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("geom", "Point", 4326, 2)))
	setFileTarget(&spec, 2, "exports/roads.shp")
	spec.Target.Format = format.FormatShapefile
	spec.Target.Options = map[string]interface{}{
		"geometry_field": "geom",
	}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.ParseOptions == nil || result.Plan.Source.ParseOptions.GeometryEncoding != format.GeometryEncodingShapefileShape {
		t.Fatalf("source parse options = %#v, want native shapefile shape geometry encoding", result.Plan.Source.ParseOptions)
	}
	if len(result.Plan.Transforms) != 0 {
		t.Fatalf("transforms = %#v, want no transform for native Shapefile passthrough", result.Plan.Transforms)
	}
}

func TestBuildTableTransferPlanAllowsParquetTableWriter(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.Format = format.FormatParquet
	spec.Target.Options = map[string]interface{}{
		"compression": "snappy",
	}
	setFileTarget(&spec, 2, "exports/roads.parquet")

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Target.Format != format.FormatParquet {
		t.Fatalf("target format = %q, want parquet", result.Plan.Target.Format)
	}
	if result.Plan.Target.FormatOptions == nil {
		t.Fatal("write options is nil")
	}
	if result.Plan.Target.FormatOptions.ExtraParams["compression"] != "snappy" {
		t.Fatalf("write options = %#v, want compression passthrough", result.Plan.Target.FormatOptions)
	}
}

func TestSourceHasSpatialRowsUsesItemFactsForConditionalParquet(t *testing.T) {
	ordinary := &executor.TableSourcePlan{Format: format.FormatParquet}
	if sourceHasSpatialRows(ordinary) {
		t.Fatal("ordinary parquet without spatial facts must not be treated as spatial")
	}
	geoParquet := &executor.TableSourcePlan{
		Format:      format.FormatParquet,
		SpatialInfo: datatype.NewSingleGeometrySpatialInfo("shape", "Point", 4326, 2),
	}
	if !sourceHasSpatialRows(geoParquet) {
		t.Fatal("parquet with spatial facts must be treated as spatial")
	}
}

func TestBuildTableTransferPlanRequestsEWKBFromGeoParquetSource(t *testing.T) {
	spec := minimalEncodedToNativeSpec()
	spec.Source.Format = format.FormatParquet
	spec.Source.Locator = fileLocator(1, "imports/roads.parquet")
	spec.Source.Attributes = tableSourceAttributes("single", "parquet", "imports/roads.parquet", nil, []map[string]interface{}{
		{"name": "id", "type": "bigint"},
		{"name": "shape", "type": "geometry"},
	}, datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("shape", "Point", 4326, 2)))

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "postgresql"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.ParseOptions == nil || result.Plan.Source.ParseOptions.GeometryEncoding != format.GeometryEncodingEWKB {
		t.Fatalf("source parse options = %#v, want GeoParquet EWKB output", result.Plan.Source.ParseOptions)
	}
}

func TestBuildTableTransferPlanConfiguresGeoParquetWriteFromNativeSpatialSource(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.Format = format.FormatParquet
	setFileTarget(&spec, 2, "exports/roads.parquet")
	spec.Source.Attributes = tableSourceAttributes("single", "table", "public/roads", nil, []map[string]interface{}{
		{"name": "shape", "type": "geometry"},
	}, datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("shape", "Point", 4326, 2)))

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.ReadOptions[engineplugin.TableReadHintGeometryEncoding] != string(format.GeometryEncodingEWKB) {
		t.Fatalf("source read options = %#v, want EWKB for GeoParquet writer", result.Plan.Source.ReadOptions)
	}
	if result.Plan.Target.FormatOptions == nil {
		t.Fatal("target write options is nil")
	}
}

func TestBuildTableTransferPlanAllowsShapefileMultiTableWriter(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.Format = format.FormatShapefile
	setFileTarget(&spec, 2, "exports/roads.shp")
	spec.Target.Options = map[string]interface{}{
		"geometry_field": "geom",
		"geometry_type":  "Point",
	}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Target.Format != format.FormatShapefile {
		t.Fatalf("target format = %q, want shapefile", result.Plan.Target.Format)
	}
	if result.Plan.Target.FormatOptions == nil || result.Plan.Target.FormatOptions.ExtraParams["geometry_field"] != "geom" {
		t.Fatalf("write options = %#v, want geometry_field passthrough", result.Plan.Target.FormatOptions)
	}
}

func TestBuildTableTransferPlanForEncodedFileToNativeTable(t *testing.T) {
	spec := TableExportTaskSpec{
		Runtime: RuntimeSpec{Boundary: runtimeBoundaryBounded},
		Load:    LoadSpec{Mode: loadModeSnapshot},
		Source: EndpointSpec{
			Locator:        "addp://engine/1/path/imports/roads.csv?type=file",
			DataType:       dataTypeTable,
			Representation: representationEncoded,
			Format:         format.FormatCSV,
			Options:        map[string]interface{}{"header": true, "delimiter": ","},
		},
		Target: EndpointSpec{
			ParentLocator:  schemaLocator(2, "public"),
			Name:           "roads",
			DataType:       dataTypeTable,
			Representation: representationNative,
			Policy:         map[string]interface{}{"apply_mode": "append"},
		},
		BatchSize: 500,
	}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "postgresql"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.SourceEngineType != "nfs" || result.TargetEngineType != "postgresql" {
		t.Fatalf("engine types = %q -> %q, want nfs -> postgresql", result.SourceEngineType, result.TargetEngineType)
	}
	if result.Plan.Source.Kind != executor.TableEndpointEncoded || result.Plan.Target.Kind != executor.TableEndpointNative {
		t.Fatalf("endpoint kinds = %q -> %q, want encoded -> native", result.Plan.Source.Kind, result.Plan.Target.Kind)
	}
	if result.Plan.Source.Format != format.FormatCSV {
		t.Fatalf("source format = %q, want csv", result.Plan.Source.Format)
	}
	if got := result.Plan.Source.Path.StringPath(); got != "imports/roads.csv" {
		t.Fatalf("source path = %q, want imports/roads.csv", got)
	}
	if got := result.Plan.Target.Path.StringPath(); got != "public/roads" {
		t.Fatalf("target path = %q, want public/roads", got)
	}
	if result.Plan.Target.TableWrite.Method != "" {
		t.Fatalf("write method = %q, want planner to leave native writer default", result.Plan.Target.TableWrite.Method)
	}
}

func TestBuildTableTransferPlanAllowsUnknownExternalTableFormat(t *testing.T) {
	spec := TableExportTaskSpec{
		Runtime: RuntimeSpec{Boundary: runtimeBoundaryBounded},
		Load:    LoadSpec{Mode: loadModeSnapshot},
		Source: EndpointSpec{
			Locator:        "addp://engine/1/path/imports/log.las?type=file",
			DataType:       dataTypeTable,
			Representation: representationEncoded,
			Attributes: map[string]interface{}{
				"item": map[string]interface{}{
					"layout":    "single",
					"data_type": "table",
					"format":    "well_log_las",
					"format_plugin": map[string]interface{}{
						"id": "geology.well-log-las", "version": "1.0.0",
					},
				},
				"storage":     map[string]interface{}{"physical_path": "imports/log.las", "name": "log.las"},
				"format_info": map[string]interface{}{"well_log_las": map[string]interface{}{"source_version": "v1"}},
			},
		},
		Target: EndpointSpec{
			ParentLocator: schemaLocator(2, "public"), Name: "logs",
			DataType: dataTypeTable, Representation: representationNative,
			Policy: map[string]interface{}{"apply_mode": "append"},
		},
	}
	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{1: {Type: "nfs"}, 2: {Type: "postgresql"}})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed for external format: %v", err)
	}
	if result.Plan.Source.Format != format.FormatType("well_log_las") || result.Plan.Source.Layout != format.LayoutSingle {
		t.Fatalf("external source plan = %#v", result.Plan.Source)
	}
}

func TestBuildTableTransferPlanRejectsNonSingleExternalTableFormat(t *testing.T) {
	spec := TableExportTaskSpec{
		Runtime: RuntimeSpec{Boundary: runtimeBoundaryBounded}, Load: LoadSpec{Mode: loadModeSnapshot},
		Source: EndpointSpec{
			Locator: "addp://engine/1/path/imports/log.las?type=file", DataType: dataTypeTable, Representation: representationEncoded,
			Attributes: map[string]interface{}{
				"item":    map[string]interface{}{"layout": "multi", "data_type": "table", "format": "well_log_las", "format_plugin": map[string]interface{}{"id": "geology.well-log-las", "version": "1.0.0"}},
				"storage": map[string]interface{}{"physical_path": "imports/log.las", "name": "log.las"},
			},
		},
		Target: EndpointSpec{ParentLocator: schemaLocator(2, "public"), Name: "logs", DataType: dataTypeTable, Representation: representationNative, Policy: map[string]interface{}{"apply_mode": "append"}},
	}
	if _, err := BuildTableTransferPlan(spec, StaticEngineResolver{1: {Type: "nfs"}, 2: {Type: "postgresql"}}); err == nil || !strings.Contains(err.Error(), "requires single layout") {
		t.Fatalf("BuildTableTransferPlan error = %v, want external single-layout rejection", err)
	}
}

func TestBuildTableTransferPlanDelimitedHeaderPrecedence(t *testing.T) {
	for _, formatType := range []format.FormatType{format.FormatCSV, format.FormatTSV} {
		for _, tc := range []struct {
			name    string
			meta    map[string]interface{}
			options map[string]interface{}
			want    bool
			invalid bool
		}{
			{name: "default", want: true},
			{name: "meta-false", meta: map[string]interface{}{"has_header": false}},
			{name: "meta-true", meta: map[string]interface{}{"has_header": true}, want: true},
			{name: "explicit-false", meta: map[string]interface{}{"has_header": true}, options: map[string]interface{}{"header": false}},
			{name: "explicit-true", meta: map[string]interface{}{"has_header": false}, options: map[string]interface{}{"header": true}, want: true},
			{name: "explicit-false-over-invalid-meta", meta: map[string]interface{}{"has_header": "true"}, options: map[string]interface{}{"header": false}},
			{name: "explicit-true-over-null-meta", meta: map[string]interface{}{"has_header": nil}, options: map[string]interface{}{"header": true}, want: true},
			{name: "invalid-task-value-inherits-meta", meta: map[string]interface{}{"has_header": false}, options: map[string]interface{}{"header": "true"}},
			{name: "native-string-rejected", meta: map[string]interface{}{"has_header": "false"}, invalid: true},
			{name: "native-null-rejected", meta: map[string]interface{}{"has_header": nil}, invalid: true},
		} {
			t.Run(string(formatType)+"/"+tc.name, func(t *testing.T) {
				spec := minimalEncodedToNativeSpec()
				spec.Source.Format = formatType
				spec.Source.Options = tc.options
				spec.Source.Attributes = tableSourceAttributes("single", string(formatType), "imports/source."+string(formatType), nil, nil, nil)
				spec.Source.Attributes["type_info"].(map[string]interface{})["table"].(map[string]interface{})["native"] = tc.meta
				result, err := BuildTableTransferPlan(spec, StaticEngineResolver{1: {Type: "nfs"}, 2: {Type: "postgresql"}})
				if tc.invalid {
					if err == nil {
						t.Fatal("invalid Meta header declaration accepted")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if result.Plan.Source.ParseOptions.HasHeader != tc.want {
					t.Fatalf("header = %v, want %v", result.Plan.Source.ParseOptions.HasHeader, tc.want)
				}
				if _, changed := tc.options["has_header"]; changed {
					t.Fatal("planner changed task option vocabulary")
				}
			})
		}
	}
}

func TestBuildTableTransferPlanConsumesDelimitedEncodingFact(t *testing.T) {
	for _, formatType := range []format.FormatType{format.FormatCSV, format.FormatTSV} {
		for _, encoding := range []string{"gbk", "gb18030", "utf-16le", "utf-16be"} {
			t.Run(string(formatType)+"/"+encoding, func(t *testing.T) {
				delimiter := ","
				if formatType == format.FormatTSV {
					delimiter = "\t"
				}
				path := "imports/source." + string(formatType)
				spec := minimalEncodedToNativeSpec()
				spec.Source.Format = ""
				spec.Source.Locator = fileLocator(1, path)
				spec.Source.Options = map[string]interface{}{"header": true}
				spec.Source.Attributes = tableSourceAttributes("single", string(formatType), path, nil, []map[string]interface{}{
					{"name": "id", "type": "bigint"}, {"name": "名称", "type": "string"},
				}, nil)
				spec.Source.Attributes["format_info"] = map[string]interface{}{string(formatType): map[string]interface{}{"encoding": encoding}}
				result, err := BuildTableTransferPlan(spec, StaticEngineResolver{1: {Type: "nfs"}, 2: {Type: "postgresql"}})
				if err != nil {
					t.Fatal(err)
				}
				opts := result.Plan.Source.ParseOptions
				if opts == nil || opts.Encoding != encoding || !opts.HasHeader || opts.Delimiter != []rune(delimiter)[0] {
					t.Fatalf("source parse options = %+v", opts)
				}
				if _, exists := spec.Source.Options["encoding"]; exists {
					t.Fatal("planner changed the task options")
				}
				// Fixed GBK bytes and independent UTF-16 encoding; no BOM can hide a missing plan encoding.
				data := []byte("id" + delimiter + "\xc3\xfb\xb3\xc6\r\n1" + delimiter + "\xb3\xc7\xca\xd0\r\n")
				wantCity := "城市"
				if encoding == "gb18030" {
					wantCity = "城市𠀀😀"
					data = []byte("id" + delimiter + "\xc3\xfb\xb3\xc6\r\n1" + delimiter + "\xb3\xc7\xca\xd0\x95\x32\x82\x36\x94\x39\xfc\x36\r\n")
				} else if encoding != "gbk" {
					var encoded bytes.Buffer
					var order binary.ByteOrder = binary.BigEndian
					if encoding == "utf-16le" {
						order = binary.LittleEndian
					}
					for _, unit := range utf16.Encode([]rune("id" + delimiter + "名称\r\n1" + delimiter + "城市\r\n")) {
						_ = binary.Write(&encoded, order, unit)
					}
					data = encoded.Bytes()
				}
				provider, err := format.GetTableReaderProvider(formatType)
				if err != nil {
					t.Fatal(err)
				}
				reader, err := provider.OpenTableReader(context.Background(), bytes.NewReader(data), opts)
				if err != nil {
					t.Fatal(err)
				}
				defer reader.Close(context.Background())
				rows, err := reader.ReadRows(context.Background(), 10)
				if err != nil || len(rows) != 1 || rows[0]["id"] != int64(1) || rows[0]["名称"] != wantCity {
					t.Fatalf("planned source rows = %v, %v", rows, err)
				}
			})
		}
	}
}

func TestBuildTableTransferPlanEncodingDefaultsAndExplicitOptions(t *testing.T) {
	for _, tc := range []struct {
		name, metaEncoding, explicitEncoding, want string
	}{
		{"no-fact", "", "", "utf-8"},
		{"explicit", "gbk", "utf-8", "utf-8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := minimalEncodedToNativeSpec()
			spec.Source.Attributes = tableSourceAttributes("single", "csv", "imports/roads.csv", nil, []map[string]interface{}{{"name": "id", "type": "bigint"}}, nil)
			spec.Source.Attributes["format_info"] = map[string]interface{}{"csv": map[string]interface{}{"encoding": tc.metaEncoding}}
			if tc.explicitEncoding != "" {
				spec.Source.Options = map[string]interface{}{"encoding": tc.explicitEncoding}
			}
			result, err := BuildTableTransferPlan(spec, StaticEngineResolver{1: {Type: "nfs"}, 2: {Type: "postgresql"}})
			if err != nil {
				t.Fatal(err)
			}
			if opts := result.Plan.Source.ParseOptions; opts == nil || opts.Encoding != tc.want {
				t.Fatalf("source options = %+v, want %s", opts, tc.want)
			}
		})
	}
}

func TestBuildTableTransferPlanConsumesMetaSingleSourceAttributes(t *testing.T) {
	spec := minimalEncodedToNativeSpec()
	spec.Source.Format = ""
	spec.Source.Locator = fileLocator(1, "imports/stale.csv")
	spec.Source.Attributes = tableSourceAttributes("single", "csv", "imports/meta_roads.csv", nil, []map[string]interface{}{
		{"name": "id", "type": "bigint", "nullable": false, "primary_key": true},
		{"name": "road_name", "type": "string", "nullable": true},
	}, nil)
	spec.Source.Attributes["type_info"].(map[string]interface{})["table"].(map[string]interface{})["native"] = map[string]interface{}{
		"delimiter": ",",
	}
	spec.Source.Attributes["type_info"].(map[string]interface{})["table"].(map[string]interface{})["name"] = "meta_roads"
	spec.Source.Attributes["type_info"].(map[string]interface{})["table"].(map[string]interface{})["kind"] = "view"
	spec.Source.Attributes["type_info"].(map[string]interface{})["table"].(map[string]interface{})["comment"] = "roads from meta"
	spec.Source.Attributes["type_info"].(map[string]interface{})["table"].(map[string]interface{})["size_bytes"] = int64(2048)
	spec.Source.Attributes["type_info"].(map[string]interface{})["table"].(map[string]interface{})["primary_key"] = []interface{}{"id"}
	spec.Source.Attributes["type_info"].(map[string]interface{})["table"].(map[string]interface{})["fields"].([]map[string]interface{})[0]["native_type"] = "int8"

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "postgresql"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.Format != format.FormatCSV {
		t.Fatalf("source format = %q, want csv from Meta attributes", result.Plan.Source.Format)
	}
	if got := result.Plan.Source.Path.StringPath(); got != "imports/meta_roads.csv" {
		t.Fatalf("source path = %q, want Meta storage physical path", got)
	}
	if result.Plan.Source.TableInfo == nil || len(result.Plan.Source.TableInfo.Fields) != 2 {
		t.Fatalf("source table info = %#v, want fields from Meta attributes", result.Plan.Source.TableInfo)
	}
	if result.Plan.Source.TableInfo.Fields[0].Type != datatype.FieldTypeBigInt || !result.Plan.Source.TableInfo.Fields[0].PrimaryKey {
		t.Fatalf("first source field = %#v, want standard bigint primary key field", result.Plan.Source.TableInfo.Fields[0])
	}
	if result.Plan.Source.TableInfo.Name != "meta_roads" || result.Plan.Source.TableInfo.Kind != "view" || result.Plan.Source.TableInfo.Comment != "roads from meta" {
		t.Fatalf("source table info facts = %#v, want standard table facts", result.Plan.Source.TableInfo)
	}
	if result.Plan.Source.TableInfo.SizeBytes == nil || *result.Plan.Source.TableInfo.SizeBytes != 2048 {
		t.Fatalf("source table info size = %#v, want 2048", result.Plan.Source.TableInfo.SizeBytes)
	}
	if result.Plan.Source.TableInfo.Fields[0].NativeType != "int8" || len(result.Plan.Source.TableInfo.PrimaryKey) != 1 || result.Plan.Source.TableInfo.PrimaryKey[0] != "id" {
		t.Fatalf("source table info field/key facts = %#v / %#v", result.Plan.Source.TableInfo.Fields[0], result.Plan.Source.TableInfo.PrimaryKey)
	}
	if result.Plan.Source.TableInfo.Native["delimiter"] != "," {
		t.Fatalf("source table info native = %#v, want delimiter", result.Plan.Source.TableInfo.Native)
	}
}

func TestBuildTableTransferPlanConsumesMetaMultiSourceRefsAndSpatialAttributes(t *testing.T) {
	spec := minimalEncodedToNativeSpec()
	spec.Source.Format = ""
	spec.Source.Locator = fileLocator(1, "imports/stale.shp")
	spec.Source.Attributes = tableSourceAttributes("multi", "shapefile", "imports/roads.shp", []map[string]interface{}{
		{"path": "imports/roads.shp", "role": "main", "extension": ".shp", "required": true, "primary": true},
		{"path": "imports/roads.shx", "role": "index", "extension": ".shx", "required": true},
		{"path": "imports/roads.dbf", "role": "attributes", "extension": ".dbf", "required": true},
		{"path": "imports/roads.prj", "role": "projection", "extension": ".prj", "required": false},
	}, []map[string]interface{}{
		{"name": "id", "type": "bigint", "nullable": false},
		{"name": "shape", "type": "geometry", "nullable": false},
	}, map[string]interface{}{
		"geometry_columns":        []map[string]interface{}{{"name": "shape", "geometry_type": "MultiPolygon", "srid": 4326, "dimension": 2}},
		"primary_geometry_column": "shape",
		"has_spatial_index":       true,
	})

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "postgresql"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.Format != format.FormatShapefile {
		t.Fatalf("source format = %q, want shapefile from Meta attributes", result.Plan.Source.Format)
	}
	if got := result.Plan.Source.Path.StringPath(); got != "imports/roads.shp" {
		t.Fatalf("source path = %q, want primary ref path", got)
	}
	if len(result.Plan.Source.RelatedRefs) != 4 {
		t.Fatalf("source related refs = %#v, want refs restored from Meta attributes", result.Plan.Source.RelatedRefs)
	}
	if result.Plan.Source.RelatedRefs[2].Ref.Path != "imports/roads.dbf" || !result.Plan.Source.RelatedRefs[2].Required {
		t.Fatalf("dbf ref = %#v, want required attributes ref from Meta attributes", result.Plan.Source.RelatedRefs[2])
	}
	if result.Plan.Source.TableInfo == nil || result.Plan.Source.SpatialInfo == nil {
		t.Fatalf("source table info = %#v, spatial = %#v, want spatial info from Meta attributes", result.Plan.Source.TableInfo, result.Plan.Source.SpatialInfo)
	}
	if result.Plan.Source.SpatialInfo.PrimaryGeometryName() != "shape" || result.Plan.Source.SpatialInfo.PrimaryGeometryType() != "MultiPolygon" {
		t.Fatalf("source spatial info = %#v, want primary geometry column from capabilities.spatial", result.Plan.Source.SpatialInfo)
	}
	if result.Plan.Source.ParseOptions == nil || result.Plan.Source.ParseOptions.ExtraParams["geometry_field"] != "shape" {
		t.Fatalf("source parse options = %#v, want geometry_field from capabilities.spatial", result.Plan.Source.ParseOptions)
	}
	if result.Plan.Source.ParseOptions.GeometryEncoding != format.GeometryEncodingEWKB {
		t.Fatalf("geometry encoding = %q, want ewkb for spatial encoded import", result.Plan.Source.ParseOptions.GeometryEncoding)
	}
}

func TestBuildTableTransferPlanRejectsIncompleteMetaMultiSourceRefs(t *testing.T) {
	spec := minimalEncodedToNativeSpec()
	spec.Source.Format = ""
	spec.Source.Locator = fileLocator(1, "imports/roads.shp")
	spec.Source.Attributes = tableSourceAttributes("multi", "shapefile", "imports/roads.shp", []map[string]interface{}{
		{"path": "imports/roads.shp", "role": "main", "extension": ".shp", "required": true, "primary": true},
		{"path": "imports/roads.shx", "role": "index", "extension": ".shx", "required": true},
	}, []map[string]interface{}{{"name": "id", "type": "bigint"}}, nil)

	_, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "postgresql"},
	})
	if err == nil {
		t.Fatal("BuildTableTransferPlan succeeded, want incomplete Meta refs error")
	}
	if !strings.Contains(err.Error(), "missing required refs") || !strings.Contains(err.Error(), ".dbf") {
		t.Fatalf("error = %q, want missing required dbf ref error", err)
	}
}

func TestBuildTableTransferPlanConsumesMetaWholeSourceAttributes(t *testing.T) {
	spec := minimalEncodedToEncodedSpec()
	spec.Source.Format = ""
	spec.Source.Locator = fileLocator(1, "datasets/stale")
	spec.Source.Attributes = tableSourceAttributes("whole", "parquet", "datasets/lake_table", nil, []map[string]interface{}{
		{"name": "id", "type": "bigint"},
		{"name": "amount", "type": "decimal", "size": 18, "precision": 2},
	}, nil)

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.Layout != format.LayoutWhole {
		t.Fatalf("source layout = %q, want whole from Meta attributes", result.Plan.Source.Layout)
	}
	if got := result.Plan.Source.Path.StringPath(); got != "datasets/lake_table" {
		t.Fatalf("source path = %q, want whole scope physical path", got)
	}
	if result.Plan.Source.TableInfo == nil || len(result.Plan.Source.TableInfo.Fields) != 2 {
		t.Fatalf("source table info = %#v, want fields from Meta attributes", result.Plan.Source.TableInfo)
	}
}

func TestBuildTableTransferPlanResolvesFileGDBChildFromMeta(t *testing.T) {
	spec := minimalEncodedToNativeSpec()
	spec.Source.Locator = fileLocator(1, "arcgis/Util_solar_county/Util_solar_county.gdb")
	spec.Source.Format = ""
	spec.Source.Options = map[string]interface{}{format.ChildNameParam: "Solar Counties"}
	spec.Source.Attributes = map[string]interface{}{
		"storage": map[string]interface{}{"physical_path": "arcgis/Util_solar_county/Util_solar_county.gdb"},
		"item": map[string]interface{}{
			"layout": format.LayoutWhole, "data_type": string(datatype.Container), "format": string(format.FormatFileGDB),
		},
		"type_info": map[string]interface{}{
			"container": map[string]interface{}{
				"child_count": 1,
				"children": []map[string]interface{}{{
					"name": "Solar Counties", "child_kind": "feature_class", "data_type": string(datatype.Table),
					"native": map[string]interface{}{"table": "Util_solar_county"},
				}},
			},
		},
	}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "postgresql"},
	})
	if err != nil {
		t.Fatal(err)
	}
	options := result.Plan.Source.ParseOptions
	if options == nil || options.SheetName != "Solar Counties" {
		t.Fatalf("parse options = %#v", options)
	}
	if options.ExtraParams[format.ChildNameParam] != "Solar Counties" || options.ExtraParams[format.ChildTableParam] != "Util_solar_county" {
		t.Fatalf("parse options extra = %#v", options.ExtraParams)
	}
}

func TestBuildTableTransferPlanRejectsFileGDBProviderLayerOption(t *testing.T) {
	spec := minimalEncodedToNativeSpec()
	spec.Source.Locator = fileLocator(1, "arcgis/source.gdb")
	spec.Source.Format = ""
	spec.Source.Options = map[string]interface{}{"layer": "roads"}
	spec.Source.Attributes = map[string]interface{}{
		"storage": map[string]interface{}{"physical_path": "arcgis/source.gdb"},
		"item": map[string]interface{}{
			"layout": format.LayoutWhole, "data_type": string(datatype.Container), "format": string(format.FormatFileGDB),
		},
		"type_info": map[string]interface{}{"container": map[string]interface{}{
			"children": []map[string]interface{}{{"name": "roads", "data_type": string(datatype.Table), "native": map[string]interface{}{"table": "roads"}}},
		}},
	}

	_, err := BuildTableTransferPlan(spec, StaticEngineResolver{1: {Type: "nfs"}, 2: {Type: "postgresql"}})
	if err == nil || !strings.Contains(err.Error(), "provider-internal") {
		t.Fatalf("error = %v, want provider-internal layer rejection", err)
	}
}

func TestValidateTransformSpecsAcceptsDecimalPrecisionAndScale(t *testing.T) {
	precision := 20
	scale := 10
	err := validateTransformSpecs([]TransformSpec{{
		Type: "field_mapping",
		Fields: []FieldMappingSpec{{
			Source:     "amount",
			Target:     "amount",
			TargetType: "decimal",
			Precision:  &precision,
			Scale:      &scale,
		}},
	}})
	if err != nil {
		t.Fatalf("validateTransformSpecs failed: %v", err)
	}

	fields := buildFieldMappingFields([]FieldMappingSpec{{
		Source:     "amount",
		Target:     "amount",
		TargetType: "decimal",
		Precision:  &precision,
		Scale:      &scale,
	}})
	if len(fields) != 1 || fields[0].Precision == nil || *fields[0].Precision != 20 || fields[0].Scale == nil || *fields[0].Scale != 10 {
		t.Fatalf("field mapping plan = %#v, want precision/scale 20/10", fields)
	}
}

func TestValidateTransformSpecsRejectsIncompleteDecimalPrecision(t *testing.T) {
	precision := 20
	err := validateTransformSpecs([]TransformSpec{{
		Type: "field_mapping",
		Fields: []FieldMappingSpec{{
			Target:     "amount",
			TargetType: "decimal",
			Precision:  &precision,
		}},
	}})
	if err == nil || !strings.Contains(err.Error(), "precision and scale must be provided together") {
		t.Fatalf("validateTransformSpecs error = %v, want precision/scale pair error", err)
	}
}

func TestBuildTableTransferPlanUsesMetaObjectWholePhysicalPathAsScope(t *testing.T) {
	spec := minimalEncodedToEncodedSpec()
	spec.Source.Format = ""
	spec.Source.Locator = objectLocator(1, "manager", "stale")
	spec.Source.Attributes = tableSourceAttributes("whole", "parquet", "regression/codex-parquet-whole-20260521", nil, []map[string]interface{}{
		{"name": "id", "type": "bigint"},
	}, nil)
	spec.Source.Attributes["storage"].(map[string]interface{})["bucket"] = "manager"
	spec.Source.Attributes["storage"].(map[string]interface{})["path"] = "regression/"
	spec.Source.Attributes["storage"].(map[string]interface{})["name"] = "codex-parquet-whole-20260521"

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "minio"},
		2: {Type: "nfs"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.Layout != format.LayoutWhole {
		t.Fatalf("source layout = %q, want whole", result.Plan.Source.Layout)
	}
	if got := result.Plan.Source.Path.StringPath(); got != "manager/regression/codex-parquet-whole-20260521" {
		t.Fatalf("source path = %q, want manager/regression/codex-parquet-whole-20260521", got)
	}
}

func TestBuildTableTransferPlanRequestsEWKBForSpatialEncodedImportToNativeTarget(t *testing.T) {
	spec := minimalEncodedToNativeSpec()
	spec.Source.Format = format.FormatShapefile
	spec.Source.Locator = fileLocator(1, "imports/roads.shp")
	spec.Source.Options = map[string]interface{}{"encoding": "GBK"}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: nativeTableTargetBinding("native_table_target"),
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.ParseOptions == nil {
		t.Fatal("source parse options is nil")
	}
	if result.Plan.Source.ParseOptions.GeometryEncoding != format.GeometryEncodingEWKB {
		t.Fatalf("geometry encoding = %q, want ewkb", result.Plan.Source.ParseOptions.GeometryEncoding)
	}
	if result.Plan.Source.ParseOptions.Encoding != "GBK" {
		t.Fatalf("encoding = %q, want GBK", result.Plan.Source.ParseOptions.Encoding)
	}
}

func TestBuildTableTransferPlanKeepsDefaultGeometryEncodingForNonSpatialEncodedImport(t *testing.T) {
	spec := minimalEncodedToNativeSpec()
	spec.Source.Format = format.FormatCSV
	spec.Source.Locator = fileLocator(1, "imports/roads.csv")

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: nativeTableTargetBinding("native_table_target"),
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.ParseOptions != nil && result.Plan.Source.ParseOptions.GeometryEncoding == format.GeometryEncodingEWKB {
		t.Fatalf("geometry encoding = %q, want no spatial EWKB override", result.Plan.Source.ParseOptions.GeometryEncoding)
	}
}

func TestBuildTableTransferPlanAllowsJSONTableReader(t *testing.T) {
	spec := minimalEncodedToNativeSpec()
	spec.Source.Format = format.FormatJSON
	spec.Source.Locator = fileLocator(1, "imports/roads.jsonl")
	spec.Source.Options = map[string]interface{}{"json_mode": "jsonl"}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "postgresql"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.Format != format.FormatJSON {
		t.Fatalf("source format = %q, want json", result.Plan.Source.Format)
	}
	if result.Plan.Source.ParseOptions == nil || result.Plan.Source.ParseOptions.ExtraParams["json_mode"] != "jsonl" {
		t.Fatalf("parse options = %#v, want json_mode passthrough", result.Plan.Source.ParseOptions)
	}
}

func TestBuildTableTransferPlanForEncodedObjectToEncodedObject(t *testing.T) {
	spec := minimalEncodedToEncodedSpec()
	spec.Target.Format = format.FormatJSON
	spec.Target.Options = map[string]interface{}{"json_mode": "jsonl"}
	setObjectTarget(&spec, 2, "exports", "roads.jsonl")

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "minio"},
		2: {Type: "minio"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.SourceEngineType != "minio" || result.TargetEngineType != "minio" {
		t.Fatalf("engine types = %q -> %q, want minio -> minio", result.SourceEngineType, result.TargetEngineType)
	}
	if result.Plan.Source.Format != format.FormatCSV || result.Plan.Target.Format != format.FormatJSON {
		t.Fatalf("formats = %q -> %q, want csv -> json", result.Plan.Source.Format, result.Plan.Target.Format)
	}
	if got := result.Plan.Source.Path.StringPath(); got != "imports/roads.csv" {
		t.Fatalf("source path = %q, want imports/roads.csv", got)
	}
	if got := result.Plan.Target.Path.StringPath(); got != "exports/roads.jsonl" {
		t.Fatalf("target path = %q, want exports/roads.jsonl", got)
	}
	if !result.Plan.Target.DeleteBeforeWrite {
		t.Fatal("target delete before write = false, want true")
	}
	if result.Plan.Target.FormatOptions == nil || result.Plan.Target.FormatOptions.ExtraParams["json_mode"] != "jsonl" {
		t.Fatalf("write options = %#v, want json_mode passthrough", result.Plan.Target.FormatOptions)
	}
}

func TestTabularNamespaceTermUsesCatalogModel(t *testing.T) {
	caps := engineplugin.NewTabularCapabilities("oracle", engineplugin.EngineCatalogTermSchema, engineplugin.TabularCapabilityOptions{})
	binding := EngineBinding{Type: "oracle", Capabilities: &caps}
	if got := tabularNamespaceTerm(binding); got != engineplugin.EngineCatalogTermSchema {
		t.Fatalf("Oracle namespace term = %q, want schema", got)
	}
	path, err := nativeTableTargetPath(EndpointSpec{
		ParentLocator: schemaLocator(22, "BUSINESS"),
		Name:          "UTIL_SOLAR_COUNTY",
	}, binding)
	if err != nil {
		t.Fatal(err)
	}
	if len(path.Segments) < 2 || path.Segments[len(path.Segments)-2].Term != engineplugin.EngineCatalogTermSchema {
		t.Fatalf("Oracle target path = %#v", path)
	}
}

func TestBuildTableTransferPlanForNativeTableToNativeTable(t *testing.T) {
	spec := TableExportTaskSpec{
		Runtime: RuntimeSpec{Boundary: runtimeBoundaryBounded},
		Load:    LoadSpec{Mode: loadModeSnapshot},
		Source: EndpointSpec{
			Locator:        tableLocator(1, "public", "roads"),
			DataType:       dataTypeTable,
			Representation: representationNative,
		},
		Target: EndpointSpec{
			ParentLocator:  schemaLocator(2, "gis"),
			Name:           "roads_copy",
			DataType:       dataTypeTable,
			Representation: representationNative,
			Policy:         map[string]interface{}{"apply_mode": "replace"},
		},
		BatchSize: 500,
	}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "postgresql"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.SourceEngineType != "postgresql" || result.TargetEngineType != "postgresql" {
		t.Fatalf("engine types = %q -> %q, want postgresql -> postgresql", result.SourceEngineType, result.TargetEngineType)
	}
	if result.Plan.Source.Kind != executor.TableEndpointNative || result.Plan.Target.Kind != executor.TableEndpointNative {
		t.Fatalf("endpoint kinds = %q -> %q, want native -> native", result.Plan.Source.Kind, result.Plan.Target.Kind)
	}
	if got := result.Plan.Source.Path.StringPath(); got != "public/roads" {
		t.Fatalf("source path = %q, want public/roads", got)
	}
	if got := result.Plan.Target.Path.StringPath(); got != "gis/roads_copy" {
		t.Fatalf("target path = %q, want gis/roads_copy", got)
	}
	if !result.Plan.Target.DeleteBeforeWrite {
		t.Fatal("target delete before write = false, want true")
	}
	if result.Plan.Target.TableWrite.Method != "" {
		t.Fatalf("write method = %q, want planner to leave native writer default", result.Plan.Target.TableWrite.Method)
	}
}

func TestBuildTableTransferPlanUsesSDKSchemaForSDXPostgreSQLSource(t *testing.T) {
	spec := TableExportTaskSpec{
		Runtime: RuntimeSpec{Boundary: runtimeBoundaryBounded},
		Load:    LoadSpec{Mode: loadModeSnapshot},
		Source: EndpointSpec{
			Locator:        tableLocator(1, "sdx", "roads"),
			DataType:       dataTypeTable,
			Representation: representationNative,
			Attributes: tableSourceAttributes("single", "table", "sdx/roads", nil, []map[string]interface{}{
				{"name": "id", "type": "bigint", "nullable": false},
				{"name": "smgeometry", "type": "bytes", "native_type": "bytea", "nullable": true},
			}, nil),
		},
		Target: EndpointSpec{
			ParentLocator:  schemaLocator(2, "public"),
			Name:           "roads_copy",
			DataType:       dataTypeTable,
			Representation: representationNative,
			Policy:         map[string]interface{}{"apply_mode": "replace"},
		},
	}
	boundRuntimeID := uint(41)
	sourceCapabilities := nativeTableSourceBinding("postgresql").Capabilities
	engineplugin.SetSpatialWorkspacesExtension(sourceCapabilities, []engineplugin.SpatialWorkspaceFact{{
		Ecosystem:            "supermap",
		Kind:                 engineplugin.SpatialWorkspaceSuperMapSDXPostgreSQL,
		State:                engineplugin.SpatialWorkspaceStateDetected,
		BoundRuntimeEngineID: &boundRuntimeID,
	}})

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql", Capabilities: sourceCapabilities},
		2: nativeTableTargetBinding("postgresql"),
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.TableInfo != nil || result.Plan.Source.SpatialInfo != nil {
		t.Fatalf("source schema = %#v / %#v, want SDK session to provide authoritative schema", result.Plan.Source.TableInfo, result.Plan.Source.SpatialInfo)
	}
	if result.SourceEngine.Capabilities != sourceCapabilities {
		t.Fatal("source engine binding was not retained for instance provider selection")
	}
}

func TestBuildTableTransferPlanKeepsMetaFactsForOrdinaryTableInSDXPostgreSQLEngine(t *testing.T) {
	spec := TableExportTaskSpec{
		Runtime: RuntimeSpec{Boundary: runtimeBoundaryBounded},
		Load:    LoadSpec{Mode: loadModeSnapshot},
		Source: EndpointSpec{
			Locator:        tableLocator(1, "public", "roads"),
			DataType:       dataTypeTable,
			Representation: representationNative,
			Attributes: tableSourceAttributes("single", "table", "public/roads", nil, []map[string]interface{}{
				{"name": "id", "type": "bigint", "nullable": false},
			}, nil),
		},
		Target: EndpointSpec{
			ParentLocator:  schemaLocator(2, "public"),
			Name:           "roads_copy",
			DataType:       dataTypeTable,
			Representation: representationNative,
			Policy:         map[string]interface{}{"apply_mode": "replace"},
		},
	}
	boundRuntimeID := uint(41)
	sourceCapabilities := nativeTableSourceBinding("postgresql").Capabilities
	engineplugin.SetSpatialWorkspacesExtension(sourceCapabilities, []engineplugin.SpatialWorkspaceFact{{
		Ecosystem:            "supermap",
		Kind:                 engineplugin.SpatialWorkspaceSuperMapSDXPostgreSQL,
		State:                engineplugin.SpatialWorkspaceStateDetected,
		BoundRuntimeEngineID: &boundRuntimeID,
	}})

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql", Capabilities: sourceCapabilities},
		2: nativeTableTargetBinding("postgresql"),
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Source.TableInfo == nil {
		t.Fatal("ordinary table TableInfo was cleared, want Meta facts preserved")
	}
}

func TestSuperMapSDXPostgreSQLWorkspaceRejectsOtherPostgreSQLWorkspaces(t *testing.T) {
	for _, test := range []struct {
		name       string
		workspaces []engineplugin.SpatialWorkspaceFact
	}{
		{name: "plain postgresql"},
		{name: "sdx for postgis", workspaces: []engineplugin.SpatialWorkspaceFact{{
			Ecosystem: "supermap",
			Kind:      engineplugin.SpatialWorkspaceSuperMapSDXPostGIS,
			State:     engineplugin.SpatialWorkspaceStateDetected,
		}}},
		{name: "not detected sdx for postgresql", workspaces: []engineplugin.SpatialWorkspaceFact{{
			Ecosystem: "supermap",
			Kind:      engineplugin.SpatialWorkspaceSuperMapSDXPostgreSQL,
			State:     engineplugin.SpatialWorkspaceStateNotDetected,
		}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			capabilities := nativeTableSourceBinding("postgresql").Capabilities
			engineplugin.SetSpatialWorkspacesExtension(capabilities, test.workspaces)
			if workspace, ok := SuperMapSDXPostgreSQLWorkspace(EngineBinding{Type: "postgresql", Capabilities: capabilities}); ok {
				t.Fatalf("workspace = %#v, want no SuperMap SDX+ for PostgreSQL provider", workspace)
			}
		})
	}
}

func TestBuildTableTransferPlanRejectsNonTableFormat(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Target.Format = format.FormatPDF

	_, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "nfs"},
	})
	if err == nil {
		t.Fatal("BuildTableTransferPlan succeeded, want table writer provider error")
	}
	if !strings.Contains(err.Error(), "table writer provider") {
		t.Fatalf("error = %q, want table writer provider error", err)
	}
}

func TestBuildTableTransferPlanRejectsInvalidShape(t *testing.T) {
	spec := minimalNativeToEncodedSpec()
	spec.Source.Representation = representationEncoded

	_, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "postgresql"},
		2: {Type: "nfs"},
	})
	if err == nil {
		t.Fatal("BuildTableTransferPlan succeeded, want representation error")
	}
	if !strings.Contains(err.Error(), "source encoded endpoint type") {
		t.Fatalf("error = %q, want encoded source endpoint type error", err)
	}
}

func TestBuildTableTransferPlanSplitsOverwritePolicy(t *testing.T) {
	spec := minimalEncodedToNativeSpec()
	spec.Target.Policy = map[string]interface{}{"apply_mode": "replace"}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "postgresql"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if !result.Plan.Target.DeleteBeforeWrite {
		t.Fatal("target delete before write = false, want true")
	}
}

func TestBuildTableTransferPlanKeepsAppendPolicy(t *testing.T) {
	spec := minimalEncodedToNativeSpec()
	spec.Target.Policy = map[string]interface{}{"apply_mode": "append", "write_method": "insert"}

	result, err := BuildTableTransferPlan(spec, StaticEngineResolver{
		1: {Type: "nfs"},
		2: {Type: "postgresql"},
	})
	if err != nil {
		t.Fatalf("BuildTableTransferPlan failed: %v", err)
	}
	if result.Plan.Target.DeleteBeforeWrite {
		t.Fatal("target delete before write = true, want false")
	}
	if result.Plan.Target.TableWrite.Method != "insert" {
		t.Fatalf("write method = %q, want explicit insert", result.Plan.Target.TableWrite.Method)
	}
}

func TestParseTableExportTaskSpecRejectsLegacyConfig(t *testing.T) {
	_, err := ParseTableExportTaskSpec(map[string]interface{}{
		"connector_type": "postgresql",
		"source_config":  map[string]interface{}{"table": "roads"},
	}, 1000)
	if err == nil {
		t.Fatal("ParseTableExportTaskSpec succeeded, want legacy config error")
	}
	if !strings.Contains(err.Error(), "legacy transfer task config") {
		t.Fatalf("error = %q, want legacy config error", err)
	}
}

func TestParseTableExportTaskSpecRejectsLegacyEngineField(t *testing.T) {
	_, err := ParseTableExportTaskSpec(map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "bounded"},
		"load":    map[string]interface{}{"mode": "snapshot"},
		"source": map[string]interface{}{
			"engine":         map[string]interface{}{"id": 1},
			"locator":        tableLocator(1, "public", "roads"),
			"data_type":      "table",
			"representation": "native",
		},
		"target": map[string]interface{}{
			"parent_locator": directoryLocator(2, "exports"),
			"name":           "roads.csv",
			"data_type":      "table",
			"representation": "encoded",
			"format":         "csv",
		},
	}, 1000)
	if err == nil {
		t.Fatal("ParseTableExportTaskSpec succeeded, want unknown field error")
	}
	if !strings.Contains(err.Error(), "unknown field \"engine\"") {
		t.Fatalf("error = %q, want unknown engine field error", err)
	}
}

func TestParseTableExportTaskSpecRequiresRuntimeBoundary(t *testing.T) {
	config := map[string]interface{}{
		"source": map[string]interface{}{
			"locator":        tableLocator(1, "public", "roads"),
			"data_type":      "table",
			"representation": "native",
		},
		"target": map[string]interface{}{
			"parent_locator": directoryLocator(2, "exports"),
			"name":           "roads.csv",
			"data_type":      "table",
			"representation": "encoded",
			"format":         "csv",
		},
	}

	_, err := ParseTableExportTaskSpec(config, 1000)
	if err == nil {
		t.Fatal("ParseTableExportTaskSpec succeeded, want mode error")
	}
	if !strings.Contains(err.Error(), "runtime.boundary") {
		t.Fatalf("error = %q, want runtime boundary error", err)
	}
}

func TestParseTableExportTaskSpecAppliesFallbackBatchSize(t *testing.T) {
	spec, err := ParseTableExportTaskSpec(map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "bounded"},
		"load":    map[string]interface{}{"mode": "snapshot"},
		"source": map[string]interface{}{
			"locator":        tableLocator(1, "public", "roads"),
			"data_type":      "table",
			"representation": "native",
		},
		"target": map[string]interface{}{
			"parent_locator": directoryLocator(2, "exports"),
			"name":           "roads.csv",
			"data_type":      "table",
			"representation": "encoded",
			"format":         "csv",
			"policy":         map[string]interface{}{"apply_mode": "replace"},
		},
	}, 2048)
	if err != nil {
		t.Fatalf("ParseTableExportTaskSpec failed: %v", err)
	}
	if spec.BatchSize != 2048 {
		t.Fatalf("batch size = %d, want 2048", spec.BatchSize)
	}
}

func TestParseTableExportTaskSpecPreservesSourceLocatorItemID(t *testing.T) {
	spec, err := ParseTableExportTaskSpec(map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "bounded"},
		"load":    map[string]interface{}{"mode": "snapshot"},
		"source": map[string]interface{}{
			"locator":        fileLocator(1, "imports/roads.shp") + "&item_id=12",
			"data_type":      "table",
			"representation": "encoded",
		},
		"target": map[string]interface{}{
			"parent_locator": schemaLocator(2, "public"),
			"name":           "roads",
			"data_type":      "table",
			"representation": "native",
			"policy":         map[string]interface{}{"apply_mode": "replace"},
		},
	}, 1000)
	if err != nil {
		t.Fatalf("ParseTableExportTaskSpec failed: %v", err)
	}
	if spec.Source.LocatorItemID() != 12 {
		t.Fatalf("source locator item id = %d, want 12", spec.Source.LocatorItemID())
	}
	if spec.Source.Attributes != nil {
		t.Fatalf("source attributes = %#v, want nil before MetaClient loading", spec.Source.Attributes)
	}
}

func TestParseTableExportTaskSpecRejectsEndpointAttributes(t *testing.T) {
	_, err := ParseTableExportTaskSpec(map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "bounded"},
		"load":    map[string]interface{}{"mode": "snapshot"},
		"source": map[string]interface{}{
			"locator":        fileLocator(1, "imports/roads.shp"),
			"data_type":      "table",
			"representation": "encoded",
			"attributes":     map[string]interface{}{"item": map[string]interface{}{"format": "shapefile"}},
		},
		"target": map[string]interface{}{
			"parent_locator": schemaLocator(2, "public"),
			"name":           "roads",
			"data_type":      "table",
			"representation": "native",
		},
	}, 1000)
	if err == nil {
		t.Fatal("ParseTableExportTaskSpec succeeded, want endpoint attributes error")
	}
	if !strings.Contains(err.Error(), "source locator item_id") {
		t.Fatalf("error = %q, want source locator item_id guidance", err)
	}
}

func minimalNativeToEncodedSpec() TableExportTaskSpec {
	return TableExportTaskSpec{
		Runtime: RuntimeSpec{Boundary: runtimeBoundaryBounded},
		Load:    LoadSpec{Mode: loadModeSnapshot},
		Source: EndpointSpec{
			Locator:        "addp://engine/1/path/public/roads?type=table",
			DataType:       dataTypeTable,
			Representation: representationNative,
		},
		Target: EndpointSpec{
			ParentLocator:  directoryLocator(2, "exports"),
			Name:           "roads.csv",
			DataType:       dataTypeTable,
			Representation: representationEncoded,
			Format:         format.FormatCSV,
			Policy:         map[string]interface{}{"apply_mode": "replace"},
		},
	}
}

func overridableNativeTableSpec() TableExportTaskSpec {
	nullable := false
	return TableExportTaskSpec{
		Runtime: RuntimeSpec{Boundary: runtimeBoundaryBounded},
		Load:    LoadSpec{Mode: loadModeSnapshot},
		Source: EndpointSpec{
			Locator:        "addp://engine/1/path/public/source_table?type=table",
			DataType:       dataTypeTable,
			Representation: representationNative,
		},
		Target: EndpointSpec{
			ParentLocator:  schemaLocator(2, "public"),
			Name:           "default_target",
			DataType:       dataTypeTable,
			Representation: representationNative,
			Policy:         map[string]interface{}{"apply_mode": "append"},
			OverridePolicy: targetOverrideExistingTableAppend,
		},
		Transforms: []TransformSpec{{
			Type: "field_mapping", Version: "v1", Mode: "project",
			Fields: []FieldMappingSpec{{Source: "id", Target: "id", TargetType: "bigint", Nullable: &nullable}},
		}},
	}
}

func minimalRelationalQuerySourceSpec() TableExportTaskSpec {
	spec := minimalNativeToEncodedSpec()
	spec.Source.Query = &QuerySourceSpec{
		Language:  "sql",
		Statement: `SELECT "id" FROM "public"."roads"`,
	}
	spec.Transforms = []TransformSpec{{
		Type:   "field_mapping",
		Mode:   "project",
		Fields: []FieldMappingSpec{{Source: "id", Target: "id", TargetType: "bigint"}},
	}}
	return spec
}

func nativeTableTargetBinding(engineType string) EngineBinding {
	return EngineBinding{
		Type: engineType,
		Capabilities: &engineplugin.EngineCapabilities{
			SchemaVersion: engineplugin.CapabilitiesSchemaVersion,
			EngineType:    engineType,
			EngineFamily:  "tabular",
			Storage: &engineplugin.StorageCapabilities{
				Store: &engineplugin.StoreCapability{
					TableSpatialEncoding: &engineplugin.NativeTableSpatialEncodingCapability{
						GeometryWriteEncodings: []string{string(format.GeometryEncodingEWKB)},
					},
				},
			},
		},
	}
}

func nativeTableSourceBinding(engineType string) EngineBinding {
	return EngineBinding{
		Type: engineType,
		Capabilities: &engineplugin.EngineCapabilities{
			SchemaVersion: engineplugin.CapabilitiesSchemaVersion,
			EngineType:    engineType,
			EngineFamily:  "tabular",
			Storage: &engineplugin.StorageCapabilities{
				Store: &engineplugin.StoreCapability{
					TableSpatialEncoding: &engineplugin.NativeTableSpatialEncodingCapability{
						GeometryReadEncodings: []string{string(format.GeometryEncodingEWKB)},
					},
				},
			},
		},
	}
}

func tableLocator(engineID uint, schema, table string) string {
	return "addp://engine/" + strconv.Itoa(int(engineID)) + "/path/" + schema + "/" + table + "?type=table"
}

func schemaLocator(engineID uint, schema string) string {
	return "addp://engine/" + strconv.Itoa(int(engineID)) + "/path/" + schema + "?type=schema"
}

func fileLocator(engineID uint, path string) string {
	return "addp://engine/" + strconv.Itoa(int(engineID)) + "/path/" + path + "?type=file"
}

func directoryLocator(engineID uint, path string) string {
	return "addp://engine/" + strconv.Itoa(int(engineID)) + "/path/" + path + "?type=directory"
}

func objectLocator(engineID uint, bucket, path string) string {
	return "addp://engine/" + strconv.Itoa(int(engineID)) + "/path/" + bucket + "/" + path + "?type=object"
}

func bucketLocator(engineID uint, bucket string) string {
	return "addp://engine/" + strconv.Itoa(int(engineID)) + "/path/" + bucket + "?type=bucket"
}

func infraObjectLocator(bucket, path string) string {
	return "addp-infra://object/" + bucket + "/" + strings.Trim(path, "/") + "?type=object"
}

func infraPrefixLocator(bucket, prefix string) string {
	return "addp-infra://object/" + bucket + "/" + strings.Trim(prefix, "/") + "?type=prefix"
}

func setFileTarget(spec *TableExportTaskSpec, engineID uint, fullPath string) {
	dir, name := splitTestPath(fullPath)
	spec.Target.Locator = ""
	spec.Target.ParentLocator = directoryLocator(engineID, dir)
	spec.Target.Name = name
}

func setObjectTarget(spec *TableExportTaskSpec, engineID uint, bucket, fullPath string) {
	prefix, name := splitTestPath(fullPath)
	spec.Target.Locator = ""
	if prefix == "" {
		spec.Target.ParentLocator = bucketLocator(engineID, bucket)
	} else {
		spec.Target.ParentLocator = "addp://engine/" + strconv.Itoa(int(engineID)) + "/path/" + bucket + "/" + prefix + "?type=prefix"
	}
	spec.Target.Name = name
}

func splitTestPath(fullPath string) (string, string) {
	parts := strings.Split(strings.Trim(fullPath, "/"), "/")
	if len(parts) == 0 {
		return "", ""
	}
	name := parts[len(parts)-1]
	if len(parts) == 1 {
		return "", name
	}
	return strings.Join(parts[:len(parts)-1], "/"), name
}

func minimalEncodedToNativeSpec() TableExportTaskSpec {
	return TableExportTaskSpec{
		Runtime: RuntimeSpec{Boundary: runtimeBoundaryBounded},
		Load:    LoadSpec{Mode: loadModeSnapshot},
		Source: EndpointSpec{
			Locator:        "addp://engine/1/path/imports/roads.csv?type=file",
			DataType:       dataTypeTable,
			Representation: representationEncoded,
			Format:         format.FormatCSV,
		},
		Target: EndpointSpec{
			ParentLocator:  schemaLocator(2, "public"),
			Name:           "roads",
			DataType:       dataTypeTable,
			Representation: representationNative,
			Policy:         map[string]interface{}{"apply_mode": "replace"},
		},
	}
}

func minimalEncodedToEncodedSpec() TableExportTaskSpec {
	return TableExportTaskSpec{
		Runtime: RuntimeSpec{Boundary: runtimeBoundaryBounded},
		Load:    LoadSpec{Mode: loadModeSnapshot},
		Source: EndpointSpec{
			Locator:        "addp://engine/1/path/imports/roads.csv?type=object",
			DataType:       dataTypeTable,
			Representation: representationEncoded,
			Format:         format.FormatCSV,
		},
		Target: EndpointSpec{
			ParentLocator:  bucketLocator(2, "exports"),
			Name:           "roads.csv",
			DataType:       dataTypeTable,
			Representation: representationEncoded,
			Format:         format.FormatCSV,
			Policy:         map[string]interface{}{"apply_mode": "replace"},
		},
	}
}

func tableSourceAttributes(layout, formatName, physicalPath string, refs []map[string]interface{}, fields []map[string]interface{}, spatial map[string]interface{}) map[string]interface{} {
	attrs := map[string]interface{}{
		"storage": map[string]interface{}{
			"physical_path": physicalPath,
		},
		"item": map[string]interface{}{
			"layout":    layout,
			"data_type": "table",
			"format":    formatName,
		},
		"type_info": map[string]interface{}{
			"table": map[string]interface{}{
				"fields": fields,
			},
		},
	}
	if refs != nil {
		attrs["item"].(map[string]interface{})["refs"] = refs
	}
	if spatial != nil {
		attrs["capabilities"] = map[string]interface{}{"spatial": spatial}
	}
	return attrs
}
