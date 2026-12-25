package plugin

import (
	"context"
	"strings"
	"testing"

	"github.com/addp/common/datatype"
)

type dynamicSchemaOnlyPlugin struct {
	MockPlugin
}

type decimalLimitedTableWriterPlugin struct {
	MockPlugin
	caps EngineCapabilities
}

func (p *decimalLimitedTableWriterPlugin) Capabilities() EngineCapabilities { return p.caps }
func (p *decimalLimitedTableWriterPlugin) StoreSemantics() StoreSemantics {
	return StoreSemanticsFromCapabilities(p.caps)
}
func (p *decimalLimitedTableWriterPlugin) PrepareTableWrite(context.Context, ConnectionInfo, EngineCatalogPath, TableWriteOptions) error {
	return nil
}

func TestValidatePluginCapabilitiesValidatesDecimalTableWriteLimits(t *testing.T) {
	valid := &decimalLimitedTableWriterPlugin{
		MockPlugin: MockPlugin{TypeValue: "decimal_writer"},
		caps: EngineCapabilities{
			SchemaVersion: CapabilitiesSchemaVersion,
			EngineType:    "decimal_writer",
			EngineFamily:  "tabular",
			Storage: &StorageCapabilities{Store: &StoreCapability{
				TableWritePrepare: true,
			}},
			Limits: &EngineLimits{TableWrite: &TableWriteLimits{Decimal: &DecimalFieldLimits{
				RequiresExplicitPrecisionScale: true,
				MaxPrecision:                   Int(65),
				MaxScale:                       Int(30),
			}}},
		},
	}
	if err := ValidatePluginCapabilities(valid); err != nil {
		t.Fatalf("ValidatePluginCapabilities() error = %v", err)
	}

	invalid := *valid
	invalid.caps = valid.caps
	invalid.caps.Limits = &EngineLimits{TableWrite: &TableWriteLimits{Decimal: &DecimalFieldLimits{
		MaxPrecision: Int(10),
		MaxScale:     Int(11),
	}}}
	if err := ValidatePluginCapabilities(&invalid); err == nil || !strings.Contains(err.Error(), "max_scale exceeds max_precision") {
		t.Fatalf("ValidatePluginCapabilities() error = %v, want decimal limit ordering error", err)
	}
}

func TestValidatePluginCapabilitiesRejectsDecimalLimitsWithoutTableWritePreparer(t *testing.T) {
	p := &dynamicSchemaOnlyPlugin{MockPlugin: MockPlugin{TypeValue: "dynamic_schema"}}
	caps := p.Capabilities()
	caps.Limits = &EngineLimits{TableWrite: &TableWriteLimits{Decimal: &DecimalFieldLimits{MaxPrecision: Int(65)}}}
	limited := &spatialEncodingPlugin{MockPlugin: p.MockPlugin, caps: caps}
	if err := ValidatePluginCapabilities(limited); err == nil || !strings.Contains(err.Error(), "does not implement TableWritePreparer") {
		t.Fatalf("ValidatePluginCapabilities() error = %v, want missing provider error", err)
	}
}

func TestValidateExplicitDecimalFieldDefinition(t *testing.T) {
	tests := []struct {
		name    string
		field   datatype.FieldInfo
		wantErr bool
	}{
		{name: "valid", field: datatype.FieldInfo{Name: "amount", Type: datatype.FieldTypeDecimal, Precision: 18, Scale: 2}},
		{name: "missing precision", field: datatype.FieldInfo{Name: "amount", Type: datatype.FieldTypeDecimal}, wantErr: true},
		{name: "precision too large", field: datatype.FieldInfo{Name: "amount", Type: datatype.FieldTypeDecimal, Precision: 39, Scale: 2}, wantErr: true},
		{name: "scale too large", field: datatype.FieldInfo{Name: "amount", Type: datatype.FieldTypeDecimal, Precision: 38, Scale: 39}, wantErr: true},
		{name: "scale exceeds precision", field: datatype.FieldInfo{Name: "amount", Type: datatype.FieldTypeDecimal, Precision: 4, Scale: 5}, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateExplicitDecimalFieldDefinition("test", test.field, 38, 38)
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidateExplicitDecimalFieldDefinition() error = %v, wantErr=%v", err, test.wantErr)
			}
		})
	}
}

func (p *dynamicSchemaOnlyPlugin) Capabilities() EngineCapabilities {
	return EngineCapabilities{
		SchemaVersion: CapabilitiesSchemaVersion,
		EngineType:    p.Type(),
		EngineFamily:  "dynamic_schema",
		Storage: &StorageCapabilities{
			Facts: &EngineCatalogFactsCapability{
				Supported:  true,
				FieldInfo:  true,
				Statistics: true,
				Sampling:   true,
			},
		},
	}
}

func (p *dynamicSchemaOnlyPlugin) SampleDynamicSchema(ctx context.Context, connInfo ConnectionInfo, path EngineCatalogPath, opts EngineCatalogFactsOptions) (*EngineCatalogFacts, error) {
	return &EngineCatalogFacts{Path: path}, nil
}

func TestValidatePluginCapabilitiesAcceptsDynamicSchemaSamplingProvider(t *testing.T) {
	t.Parallel()

	plugin := &dynamicSchemaOnlyPlugin{
		MockPlugin: MockPlugin{
			TypeValue:        "dynamic_schema",
			DisplayNameValue: "Dynamic Schema",
		},
	}

	if err := ValidatePluginCapabilities(plugin); err != nil {
		t.Fatalf("ValidatePluginCapabilities() error = %v", err)
	}
}

type spatialEncodingPlugin struct {
	MockPlugin
	caps EngineCapabilities
}

func (p *spatialEncodingPlugin) Capabilities() EngineCapabilities {
	return p.caps
}

func (p *spatialEncodingPlugin) StoreSemantics() StoreSemantics {
	return StoreSemanticsFromCapabilities(p.caps)
}

type spatialEncodingReadablePlugin struct {
	spatialEncodingPlugin
}

func (p *spatialEncodingReadablePlugin) ReadBatch(context.Context, ConnectionInfo, EngineCatalogPath, BatchReadOptions) (*BatchData, error) {
	return &BatchData{}, nil
}

type spatialFeatureReadablePlugin struct {
	spatialEncodingReadablePlugin
}

func (p *spatialFeatureReadablePlugin) ReadSpatialFeature(context.Context, ConnectionInfo, EngineCatalogPath, SpatialFeatureReadOptions) (*SpatialFeatureData, error) {
	return &SpatialFeatureData{}, nil
}

type spatialEncodingWritablePlugin struct {
	spatialEncodingPlugin
}

func (p *spatialEncodingWritablePlugin) WriteBatch(context.Context, ConnectionInfo, EngineCatalogPath, *BatchData, BatchWriteOptions) error {
	return nil
}

type recordReadSessionPlugin struct {
	spatialEncodingPlugin
}

func (p *recordReadSessionPlugin) OpenRecordReadSession(context.Context, ConnectionInfo, EngineCatalogPath, RecordReadSessionOptions) (RecordReadSession, error) {
	return nil, nil
}

type encodedRecordReadSessionPlugin struct {
	spatialEncodingPlugin
}

func (p *encodedRecordReadSessionPlugin) OpenEncodedRecordReadSession(context.Context, ConnectionInfo, EngineCatalogPath, EncodedRecordReadSessionOptions) (EncodedRecordReadSession, error) {
	return nil, nil
}

func TestValidatePluginCapabilitiesAcceptsRecordReadSessionDeclaration(t *testing.T) {
	plugin := &recordReadSessionPlugin{spatialEncodingPlugin: spatialEncodingPlugin{
		MockPlugin: MockPlugin{TypeValue: "record_reader"},
		caps: EngineCapabilities{
			SchemaVersion: CapabilitiesSchemaVersion,
			EngineType:    "record_reader",
			EngineFamily:  "dynamic_schema",
			Storage: &StorageCapabilities{Store: &StoreCapability{
				RecordReadSession: true,
			}},
		},
	}}

	if err := ValidatePluginCapabilities(plugin); err != nil {
		t.Fatalf("ValidatePluginCapabilities() error = %v", err)
	}
}

func TestValidatePluginCapabilitiesRejectsRecordReadSessionMismatch(t *testing.T) {
	t.Run("declared_without_provider", func(t *testing.T) {
		plugin := &spatialEncodingPlugin{
			MockPlugin: MockPlugin{TypeValue: "declared_record_reader"},
			caps: EngineCapabilities{
				SchemaVersion: CapabilitiesSchemaVersion,
				EngineType:    "declared_record_reader",
				EngineFamily:  "dynamic_schema",
				Storage: &StorageCapabilities{Store: &StoreCapability{
					RecordReadSession: true,
				}},
			},
		}
		err := ValidatePluginCapabilities(plugin)
		if err == nil || !strings.Contains(err.Error(), "does not implement RecordReadSessionProvider") {
			t.Fatalf("ValidatePluginCapabilities() error = %v, want missing provider error", err)
		}
	})

	t.Run("provider_without_declaration", func(t *testing.T) {
		plugin := &recordReadSessionPlugin{spatialEncodingPlugin: spatialEncodingPlugin{
			MockPlugin: MockPlugin{TypeValue: "undeclared_record_reader"},
			caps: EngineCapabilities{
				SchemaVersion: CapabilitiesSchemaVersion,
				EngineType:    "undeclared_record_reader",
				EngineFamily:  "dynamic_schema",
				Storage:       &StorageCapabilities{Store: &StoreCapability{}},
			},
		}}
		err := ValidatePluginCapabilities(plugin)
		if err == nil || !strings.Contains(err.Error(), "does not declare record_read_session") {
			t.Fatalf("ValidatePluginCapabilities() error = %v, want missing declaration error", err)
		}
	})
}

func TestValidatePluginCapabilitiesValidatesEncodedRecordReadSession(t *testing.T) {
	plugin := &encodedRecordReadSessionPlugin{spatialEncodingPlugin: spatialEncodingPlugin{
		MockPlugin: MockPlugin{TypeValue: "encoded_record_reader"},
		caps: EngineCapabilities{
			SchemaVersion: CapabilitiesSchemaVersion,
			EngineType:    "encoded_record_reader",
			EngineFamily:  "dynamic_schema",
			Storage: &StorageCapabilities{Store: &StoreCapability{
				EncodedRecordReadSession: &EncodedRecordReadSessionCapability{Formats: []string{"mongodb_extended_jsonl"}},
			}},
		},
	}}
	if err := ValidatePluginCapabilities(plugin); err != nil {
		t.Fatalf("ValidatePluginCapabilities() error = %v", err)
	}

	plugin.caps.Storage.Store.EncodedRecordReadSession.Formats = nil
	if err := ValidatePluginCapabilities(plugin); err == nil || !strings.Contains(err.Error(), "formats are required") {
		t.Fatalf("ValidatePluginCapabilities() error = %v, want formats error", err)
	}
}

func TestValidatePluginCapabilitiesRejectsSpatialEncodingWithoutReader(t *testing.T) {
	plugin := &spatialEncodingPlugin{
		MockPlugin: MockPlugin{TypeValue: "spatial_read_only"},
		caps:       spatialEncodingCapabilities("spatial_read_only", &NativeTableSpatialEncodingCapability{GeometryReadEncodings: []string{"ewkb"}}),
	}

	err := ValidatePluginCapabilities(plugin)
	if err == nil || !strings.Contains(err.Error(), "table_spatial_encoding read capability") {
		t.Fatalf("ValidatePluginCapabilities() error = %v, want spatial read provider error", err)
	}
}

func TestValidatePluginCapabilitiesRejectsSpatialEncodingWithoutWriter(t *testing.T) {
	plugin := &spatialEncodingPlugin{
		MockPlugin: MockPlugin{TypeValue: "spatial_write_only"},
		caps:       spatialEncodingCapabilities("spatial_write_only", &NativeTableSpatialEncodingCapability{GeometryWriteEncodings: []string{"ewkb"}}),
	}

	err := ValidatePluginCapabilities(plugin)
	if err == nil || !strings.Contains(err.Error(), "table_spatial_encoding write capability") {
		t.Fatalf("ValidatePluginCapabilities() error = %v, want spatial write provider error", err)
	}
}

func TestValidatePluginCapabilitiesAcceptsSpatialEncodingWithMatchingProvider(t *testing.T) {
	readPlugin := &spatialEncodingReadablePlugin{
		spatialEncodingPlugin: spatialEncodingPlugin{
			MockPlugin: MockPlugin{TypeValue: "spatial_reader"},
			caps: spatialEncodingCapabilities("spatial_reader", &NativeTableSpatialEncodingCapability{
				GeometryReadEncodings: []string{"ewkb"},
				ReadTransform:         true,
			}),
		},
	}
	readPlugin.caps.Storage.Store.BatchRead = true
	if err := ValidatePluginCapabilities(readPlugin); err != nil {
		t.Fatalf("ValidatePluginCapabilities(readPlugin) error = %v", err)
	}

	writePlugin := &spatialEncodingWritablePlugin{
		spatialEncodingPlugin: spatialEncodingPlugin{
			MockPlugin: MockPlugin{TypeValue: "spatial_writer"},
			caps: spatialEncodingCapabilities("spatial_writer", &NativeTableSpatialEncodingCapability{
				GeometryWriteEncodings: []string{"ewkb"},
			}),
		},
	}
	writePlugin.caps.Storage.Store.BatchWrite = true
	if err := ValidatePluginCapabilities(writePlugin); err != nil {
		t.Fatalf("ValidatePluginCapabilities(writePlugin) error = %v", err)
	}
}

func TestValidatePluginCapabilitiesRejectsNativeSpatialFunctionsWithoutFeatureReader(t *testing.T) {
	plugin := &spatialEncodingReadablePlugin{
		spatialEncodingPlugin: spatialEncodingPlugin{
			MockPlugin: MockPlugin{TypeValue: "native_spatial_without_feature_reader"},
			caps: spatialEncodingCapabilities("native_spatial_without_feature_reader", &NativeTableSpatialEncodingCapability{
				GeometryReadEncodings:  []string{"ewkb"},
				NativeSpatialFunctions: true,
			}),
		},
	}
	plugin.caps.Storage.Store.BatchRead = true

	err := ValidatePluginCapabilities(plugin)
	if err == nil || !strings.Contains(err.Error(), "SpatialFeatureReadProvider") {
		t.Fatalf("ValidatePluginCapabilities() error = %v, want spatial feature reader error", err)
	}
}

func TestValidatePluginCapabilitiesRejectsSpatialFeatureReaderWithoutDeclaration(t *testing.T) {
	plugin := &spatialFeatureReadablePlugin{
		spatialEncodingReadablePlugin: spatialEncodingReadablePlugin{
			spatialEncodingPlugin: spatialEncodingPlugin{
				MockPlugin: MockPlugin{TypeValue: "undeclared_spatial_feature_reader"},
				caps: spatialEncodingCapabilities("undeclared_spatial_feature_reader", &NativeTableSpatialEncodingCapability{
					GeometryReadEncodings: []string{"ewkb"},
				}),
			},
		},
	}
	plugin.caps.Storage.Store.BatchRead = true

	err := ValidatePluginCapabilities(plugin)
	if err == nil || !strings.Contains(err.Error(), "does not declare native_spatial_functions") {
		t.Fatalf("ValidatePluginCapabilities() error = %v, want undeclared native spatial functions error", err)
	}
}

func TestValidatePluginCapabilitiesAcceptsNativeSpatialFunctionsWithFeatureReader(t *testing.T) {
	plugin := &spatialFeatureReadablePlugin{
		spatialEncodingReadablePlugin: spatialEncodingReadablePlugin{
			spatialEncodingPlugin: spatialEncodingPlugin{
				MockPlugin: MockPlugin{TypeValue: "native_spatial_feature_reader"},
				caps: spatialEncodingCapabilities("native_spatial_feature_reader", &NativeTableSpatialEncodingCapability{
					GeometryReadEncodings:  []string{"ewkb"},
					NativeSpatialFunctions: true,
				}),
			},
		},
	}
	plugin.caps.Storage.Store.BatchRead = true

	if err := ValidatePluginCapabilities(plugin); err != nil {
		t.Fatalf("ValidatePluginCapabilities() error = %v", err)
	}
}

func spatialEncodingCapabilities(engineType string, spatial *NativeTableSpatialEncodingCapability) EngineCapabilities {
	return EngineCapabilities{
		SchemaVersion: CapabilitiesSchemaVersion,
		EngineType:    engineType,
		EngineFamily:  "test",
		Storage: &StorageCapabilities{
			Store: &StoreCapability{
				TableSpatialEncoding: spatial,
			},
		},
	}
}

type queryParameterCapabilityPlugin struct {
	MockPlugin
	caps EngineCapabilities
}

func (p *queryParameterCapabilityPlugin) Capabilities() EngineCapabilities { return p.caps }
func (p *queryParameterCapabilityPlugin) QueryLanguages() []string         { return []string{"sql"} }
func (p *queryParameterCapabilityPlugin) GenerateSampleQuery(context.Context, ConnectionInfo, SampleQueryOptions) (string, string) {
	return "", "sql"
}
func (p *queryParameterCapabilityPlugin) PrepareQuery(context.Context, ConnectionInfo, QueryRequest) (PreparedQuery, error) {
	analysis, err := NewQueryAnalysis("sql", QuerySchemaCoverageUnknown)
	if err != nil {
		return nil, err
	}
	return NewPreparedQuery(analysis, nil, nil, nil, func(context.Context) (*QueryResult, error) { return &QueryResult{}, nil })
}

func TestValidatePluginCapabilitiesAcceptsQueryParameters(t *testing.T) {
	plugin := &queryParameterCapabilityPlugin{
		MockPlugin: MockPlugin{TypeValue: "parameterized_query"},
		caps: EngineCapabilities{
			SchemaVersion: CapabilitiesSchemaVersion,
			EngineType:    "parameterized_query",
			EngineFamily:  "test",
			Compute: &ComputeCapabilities{Query: &QueryCapability{
				Supported: true,
				Languages: []string{"sql"},
				Parameters: &QueryParameterCapability{
					Supported: true,
					Languages: []string{"sql"},
					Types:     []string{"string", "integer", "number", "boolean", "relation"},
				},
			}},
		},
	}

	if err := ValidatePluginCapabilities(plugin); err != nil {
		t.Fatalf("ValidatePluginCapabilities() error = %v", err)
	}
}

func TestValidatePluginCapabilitiesValidatesBusinessWindow(t *testing.T) {
	valid := &queryParameterCapabilityPlugin{
		MockPlugin: MockPlugin{TypeValue: "business_window"},
		caps: EngineCapabilities{
			SchemaVersion: CapabilitiesSchemaVersion,
			EngineType:    "business_window",
			EngineFamily:  "test",
			Compute: &ComputeCapabilities{Query: &QueryCapability{
				Supported: true,
				Languages: []string{"sql"},
				Parameters: &QueryParameterCapability{
					Supported: true,
					Languages: []string{"sql"},
					Types:     []string{"relation", "timestamp"},
				},
				BusinessWindow: UTCBusinessWindowCapability("postgresql_ast"),
			}},
		},
	}
	if err := ValidatePluginCapabilities(valid); err != nil {
		t.Fatalf("ValidatePluginCapabilities(valid) error = %v", err)
	}

	baseWindow := *valid.caps.Compute.Query.BusinessWindow
	cases := []struct {
		name       string
		parameters []string
		edit       func(*BusinessWindowCapability)
		want       string
	}{
		{name: "missing relation parameter", parameters: []string{"timestamp"}, want: "relation"},
		{name: "wrong boundary", edit: func(capability *BusinessWindowCapability) {
			capability.Boundary = "[start,end]"
		}, want: "boundary"},
		{name: "wrong timezone", edit: func(capability *BusinessWindowCapability) {
			capability.Timezone = "Asia/Shanghai"
		}, want: "timezone"},
		{name: "duplicate source type", edit: func(capability *BusinessWindowCapability) {
			capability.SourceTypes = []string{"timestamp_without_timezone", "timestamp_without_timezone"}
		}, want: "duplicate"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			candidate := baseWindow
			valid.caps.Compute.Query.Parameters.Types = []string{"relation", "timestamp"}
			if test.parameters != nil {
				valid.caps.Compute.Query.Parameters.Types = test.parameters
			}
			if test.edit != nil {
				test.edit(&candidate)
			}
			valid.caps.Compute.Query.BusinessWindow = &candidate
			err := ValidatePluginCapabilities(valid)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ValidatePluginCapabilities() error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestValidatePluginCapabilitiesAcceptsQueryIdentifierQuote(t *testing.T) {
	plugin := &queryParameterCapabilityPlugin{
		MockPlugin: MockPlugin{TypeValue: "quoted_query"},
		caps: EngineCapabilities{
			SchemaVersion: CapabilitiesSchemaVersion,
			EngineType:    "quoted_query",
			EngineFamily:  "test",
			Compute: &ComputeCapabilities{Query: &QueryCapability{
				Supported:        true,
				Languages:        []string{"sql"},
				IdentifierQuotes: map[string]string{"sql": "`"},
			}},
		},
	}

	if err := ValidatePluginCapabilities(plugin); err != nil {
		t.Fatalf("ValidatePluginCapabilities() error = %v", err)
	}
}

func TestValidatePluginCapabilitiesRejectsInvalidQueryIdentifierQuote(t *testing.T) {
	plugin := &queryParameterCapabilityPlugin{
		MockPlugin: MockPlugin{TypeValue: "invalid_quoted_query"},
		caps: EngineCapabilities{
			SchemaVersion: CapabilitiesSchemaVersion,
			EngineType:    "invalid_quoted_query",
			EngineFamily:  "test",
			Compute: &ComputeCapabilities{Query: &QueryCapability{
				Supported:        true,
				Languages:        []string{"sql"},
				IdentifierQuotes: map[string]string{"cypher": "``"},
			}},
		},
	}

	err := ValidatePluginCapabilities(plugin)
	if err == nil || !strings.Contains(err.Error(), "unsupported language") {
		t.Fatalf("ValidatePluginCapabilities() error = %v, want unsupported language error", err)
	}
}

func TestValidatePluginCapabilitiesRejectsInvalidQueryParameters(t *testing.T) {
	plugin := &queryParameterCapabilityPlugin{
		MockPlugin: MockPlugin{TypeValue: "invalid_parameterized_query"},
		caps: EngineCapabilities{
			SchemaVersion: CapabilitiesSchemaVersion,
			EngineType:    "invalid_parameterized_query",
			EngineFamily:  "test",
			Compute: &ComputeCapabilities{Query: &QueryCapability{
				Supported: true,
				Languages: []string{"sql"},
				Parameters: &QueryParameterCapability{
					Supported: true,
					Languages: []string{"cypher"},
					Types:     []string{"object"},
				},
			}},
		},
	}

	err := ValidatePluginCapabilities(plugin)
	if err == nil || !strings.Contains(err.Error(), "unsupported language") {
		t.Fatalf("ValidatePluginCapabilities() error = %v, want unsupported language error", err)
	}
}

func TestValidatePluginCapabilitiesRejectsRelationParametersOutsideSQL(t *testing.T) {
	plugin := &queryParameterCapabilityPlugin{
		MockPlugin: MockPlugin{TypeValue: "invalid_relation_parameters"},
		caps: EngineCapabilities{
			SchemaVersion: CapabilitiesSchemaVersion,
			EngineType:    "invalid_relation_parameters",
			EngineFamily:  "test",
			Compute: &ComputeCapabilities{Query: &QueryCapability{
				Supported: true,
				Languages: []string{"cypher"},
				Parameters: &QueryParameterCapability{
					Supported: true,
					Languages: []string{"cypher"},
					Types:     []string{"relation"},
				},
			}},
		},
	}

	err := ValidatePluginCapabilities(plugin)
	if err == nil || !strings.Contains(err.Error(), "without sql language") {
		t.Fatalf("ValidatePluginCapabilities() error = %v, want relation language error", err)
	}
}

type tableResultCapabilityPlugin struct{ queryParameterCapabilityPlugin }

func (*tableResultCapabilityPlugin) PrepareTableResult(context.Context, ConnectionInfo, TableResultRequest) (PreparedTableResult, error) {
	return nil, nil
}
func TestTableResultCapabilityRequiresMatchingProviderDeclaration(t *testing.T) {
	query := &queryParameterCapabilityPlugin{MockPlugin: MockPlugin{TypeValue: "result_contract"}, caps: EngineCapabilities{SchemaVersion: CapabilitiesSchemaVersion, EngineType: "result_contract", EngineFamily: "test", Compute: &ComputeCapabilities{Query: &QueryCapability{Supported: true, Languages: []string{"sql"}, TableResult: true}}}}
	if err := ValidatePluginCapabilities(query); err == nil || !strings.Contains(err.Error(), "TableResultProvider") {
		t.Fatalf("declaration without provider=%v", err)
	}
	provider := &tableResultCapabilityPlugin{*query}
	if err := ValidatePluginCapabilities(provider); err != nil {
		t.Fatal(err)
	}
	provider.caps.Compute.Query.TableResult = false
	if err := ValidatePluginCapabilities(provider); err == nil || !strings.Contains(err.Error(), "table_result") {
		t.Fatalf("provider without declaration=%v", err)
	}
	provider.caps.Compute.Query.TableResult = true
	provider.caps.Compute.Query.Supported = false
	if err := ValidatePluginCapabilities(provider); err == nil {
		t.Fatal("table_result without query support accepted")
	}
}

func TestWorkflowStorageAccessSerializationAndValidation(t *testing.T) {
	caps := NewWorkflowCapabilities("custom_runtime", "addp.workflow/v1")
	caps.Compute.Workflow.StorageAccess = &WorkflowStorageAccessCapability{ReadEngineTypes: []string{"custom_store"}, WriteEngineTypes: []string{}}
	encoded, err := MarshalEngineCapabilities(caps)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseEngineCapabilities(encoded)
	if err != nil {
		t.Fatal(err)
	}
	access := parsed.Compute.Workflow.StorageAccess
	if !access.Supports("custom_store", "read") || access.Supports("custom_store", "write") || access.Supports("postgresql", "read") {
		t.Fatalf("invalid access: %+v", access)
	}
	projected := access.EngineTypes("read")
	projected[0] = "mutated"
	if !access.Supports("custom_store", "read") {
		t.Fatal("caller mutated capability")
	}
	var missing *WorkflowStorageAccessCapability
	if len(missing.EngineTypes("read")) != 0 || missing.Supports("custom_store", "write") {
		t.Fatal("undeclared access was unrestricted")
	}
	for _, invalid := range []*WorkflowStorageAccessCapability{
		{ReadEngineTypes: nil, WriteEngineTypes: []string{}},
		{ReadEngineTypes: []string{}, WriteEngineTypes: nil},
		{ReadEngineTypes: []string{"*"}, WriteEngineTypes: []string{}},
		{ReadEngineTypes: []string{"postgresql", "postgresql"}, WriteEngineTypes: []string{}},
		{ReadEngineTypes: []string{"PostgreSQL"}, WriteEngineTypes: []string{}},
	} {
		caps.Compute.Workflow.StorageAccess = invalid
		if _, err := MarshalEngineCapabilities(caps); err == nil {
			t.Fatalf("invalid storage access accepted: %+v", invalid)
		}
	}
	if _, err := ParseEngineCapabilities(`{"compute":{"workflow":{"supported":true,"storage_access":{"read_engine_types":[]}}}}`); err == nil {
		t.Fatal("missing write array accepted")
	}
}

func TestStorageOperationRequiresInstanceStoreFacts(t *testing.T) {
	var missing *EngineCapabilities
	if missing.SupportsStorageOperation("read") {
		t.Fatal("nil capabilities accepted")
	}
	caps := &EngineCapabilities{Storage: &StorageCapabilities{Store: &StoreCapability{StreamRead: true}}}
	if !caps.SupportsStorageOperation("read") || caps.SupportsStorageOperation("write") {
		t.Fatal("read-only store offered as writable")
	}
	caps.Storage.Store.TableWriteSession = true
	if !caps.SupportsStorageOperation("write") {
		t.Fatal("table session writer rejected")
	}
}
