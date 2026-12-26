package mongodb

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
)

func savedMongoDefinition(query string) plugin.QueryDefinition {
	path := plugin.EngineCatalogPath{EngineID: 5, Version: "v1", Segments: []plugin.EngineCatalogSegment{
		{Term: "database", Kind: plugin.EngineCatalogRoleBranch, Name: "synthetic"},
		{Term: "collection", Kind: plugin.EngineCatalogRoleLeaf, Name: "source"},
	}}
	return plugin.QueryDefinition{Request: plugin.QueryRequest{EngineID: 5, Language: "mql", Query: query, TargetPath: &path, Options: plugin.QueryOptions{ReadOnly: true}},
		SourcePath: path, SchemaCoverage: plugin.QuerySchemaCoverageSampled,
		Source: &datatype.TableInfo{Fields: []datatype.FieldInfo{
			{Name: "_id", Type: datatype.FieldTypeString},
			{Name: "name", Type: datatype.FieldTypeString, Nullable: true},
			{Name: "payload", Type: datatype.FieldTypeArray, ElementType: datatype.FieldTypeJSON, Nullable: true},
			{Name: "profile", Type: datatype.FieldTypeJSON, Nullable: true},
			{Name: "profile.title", Path: []string{"profile", "title"}, Type: datatype.FieldTypeString, Nullable: true},
		}},
	}
}

func TestMongoSavedProjectionIsPureAndKeepsPartialShape(t *testing.T) {
	for _, tc := range []struct {
		name, project string
		expected      map[string]datatype.FieldType
	}{
		{"include", `{"name":1,"payload":1,"_id":0}`, map[string]datatype.FieldType{"name": datatype.FieldTypeString, "payload": datatype.FieldTypeArray}},
		{"alias", `{"label":"$name","items":"$payload","_id":0}`, map[string]datatype.FieldType{"label": datatype.FieldTypeString, "items": datatype.FieldTypeArray}},
		{"exclude", `{"payload":0,"profile":0}`, map[string]datatype.FieldType{"_id": datatype.FieldTypeString, "name": datatype.FieldTypeString}},
		{"implicit_id", `{"name":1}`, map[string]datatype.FieldType{"_id": datatype.FieldTypeString, "name": datatype.FieldTypeString}},
		{"object", `{"info":"$profile","_id":0}`, map[string]datatype.FieldType{"info": datatype.FieldTypeJSON}},
		{"nested_alias", `{"label":"$profile.title","_id":0}`, map[string]datatype.FieldType{"label": datatype.FieldTypeString}},
		{"nested_output", `{"result.title":"$profile.title","_id":0}`, map[string]datatype.FieldType{"result": datatype.FieldTypeJSON}},
		{"unobserved", `{"new_field":"$unseen","_id":0}`, map[string]datatype.FieldType{"new_field": datatype.FieldTypeUnknown}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := savedMongoDefinition(`{"aggregate":"source","pipeline":[{"$project":` + tc.project + `}]}`)
			before, _ := json.Marshal(input)
			// Nil receiver cannot reach any database client or runtime method.
			var provider *MongoDBPlugin
			result := provider.CheckQueryDefinition(input)
			if result.Output == nil || result.SchemaCoverage != plugin.QuerySchemaCoverageSampled {
				t.Fatalf("result=%+v", result)
			}
			actual := map[string]datatype.FieldType{}
			for _, field := range result.Output.Fields {
				actual[field.Name] = field.Type
				if field.Name == "items" && field.ElementType != datatype.FieldTypeJSON {
					t.Fatal("object array shape lost")
				}
			}
			if !reflect.DeepEqual(actual, tc.expected) {
				t.Fatalf("fields=%+v want=%+v", actual, tc.expected)
			}
			after, _ := json.Marshal(input)
			if string(before) != string(after) {
				t.Fatal("saved facts mutated")
			}
			for _, check := range result.Checks {
				if check.Status == plugin.DefinitionUnsupported {
					t.Fatalf("sample asserted absence: %+v", check)
				}
			}
			if tc.name == "unobserved" && !hasMongoDefinitionCode(result, "query_source_field_not_observed") {
				t.Fatal("missing incomplete coverage diagnosis")
			}
		})
	}
}

func hasMongoDefinitionCode(result plugin.QueryDefinitionReport, code string) bool {
	for _, check := range result.Checks {
		if check.Code == code {
			return true
		}
	}
	return false
}

func TestMongoSavedProjectionUnknownAndDefiniteRejectionBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, query, code string
		unsupported       bool
	}{
		{"multiple_stages", `{"aggregate":"source","pipeline":[{"$match":{}},{"$project":{"name":1}}]}`, "query_definition_not_checked", false},
		{"expression", `{"aggregate":"source","pipeline":[{"$project":{"name":{"$ifNull":["$name",null]}}}]}`, "query_definition_not_checked", false},
		{"lookup", `{"aggregate":"source","pipeline":[{"$lookup":{"from":"other"}}]}`, "query_definition_not_checked", false},
		{"find", `{"find":"source","projection":{"name":1}}`, "query_definition_not_checked", false},
		{"write", `{"aggregate":"source","pipeline":[{"$out":"other"}]}`, "query_definition_invalid", true},
		{"mixed", `{"aggregate":"source","pipeline":[{"$project":{"name":1,"payload":0}}]}`, "query_definition_invalid", true},
		{"collision", `{"aggregate":"source","pipeline":[{"$project":{"profile":1,"profile.title":1}}]}`, "query_definition_invalid", true},
		{"different_collection", `{"aggregate":"other","pipeline":[{"$project":{"name":1}}]}`, "query_snapshot_binding_mismatch", true},
		{"syntax", `not json`, "query_definition_invalid", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := (*MongoDBPlugin)(nil).CheckQueryDefinition(savedMongoDefinition(tc.query))
			if result.Output != nil || !hasMongoDefinitionCode(result, tc.code) {
				t.Fatalf("result=%+v", result)
			}
			if (result.Checks[len(result.Checks)-1].Status == plugin.DefinitionUnsupported) != tc.unsupported {
				t.Fatalf("status=%+v", result)
			}
		})
	}
}

func TestMongoSavedUnwindProjectionIsStaticallyChecked(t *testing.T) {
	input := savedMongoDefinition(`{"aggregate":"source","pipeline":[{"$unwind":"$payload"},{"$project":{"label":"$payload.title","record_id":"$_id","_id":0}}]}`)
	input.Source.Fields = append(input.Source.Fields,
		datatype.FieldInfo{Name: "payload.title", Path: []string{"payload", "title"}, Type: datatype.FieldTypeString, Nullable: true},
	)
	result := (*MongoDBPlugin)(nil).CheckQueryDefinition(input)
	if result.Output == nil || result.Output.GetField("label") == nil || result.Output.GetField("record_id") == nil {
		t.Fatalf("unwind output = %#v", result)
	}
	if !hasMongoDefinitionCode(result, "query_projection_definition_checked") || hasMongoDefinitionCode(result, "query_definition_not_checked") {
		t.Fatalf("unwind checks = %#v", result.Checks)
	}
	if result.Output.GetField("label").Type != datatype.FieldTypeString {
		t.Fatalf("label field = %#v", result.Output.GetField("label"))
	}
}

func TestMongoSavedUnwindProjectionMatchesTransferSession73Shape(t *testing.T) {
	input := savedMongoDefinition(`{"aggregate":"source","pipeline":[{"$unwind":"$entriedOutdoors"},{"$project":{"_id":0,"field_0":"$_id","field_1":"$_openid","field_10":"$groups","field_11":"$messageCount","field_12":"$myOutdoors","field_13":"$subscribe","field_14":"$subscribers","field_15":"$userInfo","field_16":"$websites","field_2":"$caredOutdoors","field_3":"$career","field_4":"$disclaimer","field_5":"$emergency","field_6":"$entriedOutdoors.id","field_7":"$entriedOutdoors.title","field_8":"$facecodes","field_9":"$formids"}}]}`)
	input.Source.Fields = []datatype.FieldInfo{
		{Name: "_id", Path: []string{"_id"}, Type: datatype.FieldTypeString},
		{Name: "_openid", Path: []string{"_openid"}, Type: datatype.FieldTypeString},
		{Name: "caredOutdoors", Path: []string{"caredOutdoors"}, Type: datatype.FieldTypeArray},
		{Name: "career", Path: []string{"career"}, Type: datatype.FieldTypeString},
		{Name: "disclaimer", Path: []string{"disclaimer"}, Type: datatype.FieldTypeString},
		{Name: "emergency", Path: []string{"emergency"}, Type: datatype.FieldTypeString},
		{Name: "entriedOutdoors", Path: []string{"entriedOutdoors"}, Type: datatype.FieldTypeArray, ElementType: datatype.FieldTypeJSON},
		{Name: "entriedOutdoors.id", Path: []string{"entriedOutdoors", "id"}, Type: datatype.FieldTypeString},
		{Name: "entriedOutdoors.title", Path: []string{"entriedOutdoors", "title"}, Type: datatype.FieldTypeString},
		{Name: "facecodes", Path: []string{"facecodes"}, Type: datatype.FieldTypeArray},
		{Name: "formids", Path: []string{"formids"}, Type: datatype.FieldTypeArray},
		{Name: "groups", Path: []string{"groups"}, Type: datatype.FieldTypeArray},
		{Name: "messageCount", Path: []string{"messageCount"}, Type: datatype.FieldTypeBigInt},
		{Name: "myOutdoors", Path: []string{"myOutdoors"}, Type: datatype.FieldTypeArray},
		{Name: "subscribe", Path: []string{"subscribe"}, Type: datatype.FieldTypeBool},
		{Name: "subscribers", Path: []string{"subscribers"}, Type: datatype.FieldTypeArray},
		{Name: "userInfo", Path: []string{"userInfo"}, Type: datatype.FieldTypeJSON},
		{Name: "websites", Path: []string{"websites"}, Type: datatype.FieldTypeArray},
	}
	result := (*MongoDBPlugin)(nil).CheckQueryDefinition(input)
	if result.Output == nil || len(result.Output.Fields) != 17 {
		t.Fatalf("session 73 output = %#v", result.Output)
	}
	for _, name := range []string{"field_0", "field_6", "field_16"} {
		if result.Output.GetField(name) == nil {
			t.Fatalf("session 73 missing output %q: %#v", name, result.Output.Fields)
		}
	}
	if hasMongoDefinitionCode(result, "query_definition_not_checked") || hasMongoDefinitionCode(result, "query_source_field_not_observed") {
		t.Fatalf("session 73 checks = %#v", result.Checks)
	}
}

func TestMongoSavedUnwindProjectionKeepsUnsupportedShapesUnknown(t *testing.T) {
	for _, tc := range []struct {
		name, query string
	}{
		{name: "unwind options", query: `{"aggregate":"source","pipeline":[{"$unwind":{"path":"$payload","preserveNullAndEmptyArrays":false}},{"$project":{"title":"$payload.title","_id":0}}]}`},
		{name: "multiple unwind", query: `{"aggregate":"source","pipeline":[{"$unwind":"$payload"},{"$unwind":"$payload.children"},{"$project":{"title":"$payload.title","_id":0}}]}`},
		{name: "scalar source", query: `{"aggregate":"source","pipeline":[{"$unwind":"$name"},{"$project":{"value":"$name","_id":0}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := savedMongoDefinition(tc.query)
			input.Source.Fields = append(input.Source.Fields,
				datatype.FieldInfo{Name: "payload.title", Path: []string{"payload", "title"}, Type: datatype.FieldTypeString, Nullable: true},
			)
			result := (*MongoDBPlugin)(nil).CheckQueryDefinition(input)
			if !hasMongoDefinitionCode(result, "query_definition_not_checked") {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestMongoSavedProjectionBindingCoverageAndParameters(t *testing.T) {
	input := savedMongoDefinition(`{"aggregate":{"$param":"collection"},"pipeline":[{"$project":{"label":"$name","_id":0}}]}`)
	input.Request.Options.Parameters = map[string]interface{}{"collection": "source"}
	result := (*MongoDBPlugin)(nil).CheckQueryDefinition(input)
	if result.Output == nil || result.Output.GetField("label") == nil {
		t.Fatalf("parameter binding=%+v", result)
	}
	input.Request.Options.Parameters["unused"] = "x"
	if !hasMongoDefinitionCode((*MongoDBPlugin)(nil).CheckQueryDefinition(input), "query_definition_invalid") {
		t.Fatal("unused parameter accepted")
	}
	delete(input.Request.Options.Parameters, "unused")
	for _, coverage := range []string{plugin.QuerySchemaCoverageUnknown, plugin.QuerySchemaCoverageComplete, "invalid"} {
		input.SchemaCoverage = coverage
		result := (*MongoDBPlugin)(nil).CheckQueryDefinition(input)
		if result.SchemaCoverage != plugin.QuerySchemaCoverageUnknown {
			t.Fatal("coverage upgraded")
		}
	}
	input.Source = nil
	result = (*MongoDBPlugin)(nil).CheckQueryDefinition(input)
	if result.Output == nil || result.Output.GetField("label").Type != datatype.FieldTypeUnknown {
		t.Fatal("missing snapshot invented type")
	}
	input.SourcePath.EngineID = 6
	if !hasMongoDefinitionCode((*MongoDBPlugin)(nil).CheckQueryDefinition(input), "query_snapshot_binding_mismatch") {
		t.Fatal("wrong engine snapshot accepted")
	}
}
