package plugin

import (
	"fmt"
	"reflect"
	"strings"
)

// ValidatePluginCapabilities verifies that a plugin's declared capabilities
// match the providers it actually implements.
func ValidatePluginCapabilities(p EnginePlugin) error {
	if p == nil {
		return fmt.Errorf("plugin cannot be nil")
	}
	caps := p.Capabilities()
	if err := caps.Serving.validate(); err != nil {
		return err
	}
	if err := validateWorkflowAccessCapabilities(caps.Compute); err != nil {
		return err
	}
	if caps.SchemaVersion != CapabilitiesSchemaVersion {
		return fmt.Errorf("%s has invalid schema_version %q", p.Type(), caps.SchemaVersion)
	}
	if caps.EngineType != p.Type() {
		return fmt.Errorf("%s capabilities engine_type mismatch: %q", p.Type(), caps.EngineType)
	}
	if caps.EngineFamily == "" {
		return fmt.Errorf("%s capabilities engine_family is empty", p.Type())
	}
	if caps.InstanceOverview {
		if _, ok := p.(InstanceOverviewProvider); !ok {
			return fmt.Errorf("%s declares instance_overview without InstanceOverviewProvider", p.Type())
		}
	}
	if err := validateEngineLimits(p, caps.Limits); err != nil {
		return err
	}

	if err := validateStorageCapabilities(p, caps.Storage); err != nil {
		return err
	}
	if err := validateComputeCapabilities(p, caps.Compute); err != nil {
		return err
	}
	if err := validateProviderCapabilities(p, caps); err != nil {
		return err
	}
	return nil
}

func validateEngineLimits(p EnginePlugin, limits *EngineLimits) error {
	if limits == nil || limits.TableWrite == nil || limits.TableWrite.Decimal == nil {
		return nil
	}
	if _, ok := p.(TableWritePreparer); !ok {
		return fmt.Errorf("%s declares limits.table_write.decimal but does not implement TableWritePreparer", p.Type())
	}
	decimal := limits.TableWrite.Decimal
	if !decimal.RequiresExplicitPrecisionScale && decimal.MaxPrecision == nil && decimal.MaxScale == nil {
		return fmt.Errorf("%s limits.table_write.decimal must declare at least one constraint", p.Type())
	}
	if decimal.MaxPrecision != nil && *decimal.MaxPrecision <= 0 {
		return fmt.Errorf("%s limits.table_write.decimal.max_precision must be positive", p.Type())
	}
	if decimal.MaxScale != nil && *decimal.MaxScale < 0 {
		return fmt.Errorf("%s limits.table_write.decimal.max_scale must be non-negative", p.Type())
	}
	if decimal.MaxPrecision != nil && decimal.MaxScale != nil && *decimal.MaxScale > *decimal.MaxPrecision {
		return fmt.Errorf("%s limits.table_write.decimal.max_scale exceeds max_precision", p.Type())
	}
	return nil
}

func validateStorageCapabilities(p EnginePlugin, storage *StorageCapabilities) error {
	if storage == nil {
		return nil
	}
	if storage.CatalogModel != nil {
		provider, ok := p.(EngineCatalogModelProvider)
		if !ok {
			return fmt.Errorf("%s declares storage.catalog_model but does not implement EngineCatalogModelProvider", p.Type())
		}
		if !reflect.DeepEqual(*storage.CatalogModel, provider.EngineCatalogModel()) {
			return fmt.Errorf("%s storage.catalog_model does not match EngineCatalogModelProvider", p.Type())
		}
	}
	if storage.Catalog != nil && storage.Catalog.Supported {
		if _, ok := p.(EngineCatalogProvider); !ok {
			return fmt.Errorf("%s declares catalog support but does not implement EngineCatalogProvider", p.Type())
		}
	}
	if storage.Facts != nil && storage.Facts.Supported {
		if _, ok := p.(EngineCatalogFactsProvider); !ok {
			if _, ok := p.(DynamicSchemaSamplingProvider); !ok {
				return fmt.Errorf("%s declares facts support but does not implement EngineCatalogFactsProvider or DynamicSchemaSamplingProvider", p.Type())
			}
		}
	}
	if storage.Store != nil {
		if err := validateStoreCapabilities(p, storage.Store); err != nil {
			return err
		}
	}
	return nil
}

func validateStoreCapabilities(p EnginePlugin, store *StoreCapability) error {
	if store.NewFilePublication {
		if _, ok := p.(NewFilePublicationProvider); !ok {
			return fmt.Errorf("%s declares new_file_publication but does not implement NewFilePublicationProvider", p.Type())
		}
	}
	if store.KeyValueRead {
		if _, ok := p.(KeyValueReadableProvider); !ok {
			return fmt.Errorf("%s declares key_value_read but does not implement KeyValueReadableProvider", p.Type())
		}
	}
	if store.StreamRead {
		if _, ok := p.(ContentReadableProvider); !ok {
			return fmt.Errorf("%s declares stream_read but does not implement ContentReadableProvider", p.Type())
		}
	}
	if store.StreamWrite {
		if _, ok := p.(ContentWritableProvider); !ok {
			return fmt.Errorf("%s declares stream_write but does not implement ContentWritableProvider", p.Type())
		}
	}
	if store.RangeRead {
		if _, ok := p.(RangeReadableProvider); !ok {
			return fmt.Errorf("%s declares range_read but does not implement RangeReadableProvider", p.Type())
		}
	}
	if store.RangeWrite {
		if _, ok := p.(RangeWritableProvider); !ok {
			return fmt.Errorf("%s declares range_write but does not implement RangeWritableProvider", p.Type())
		}
	}
	if store.Delete {
		if _, ok := p.(ResourceDeleteProvider); !ok {
			return fmt.Errorf("%s declares delete but does not implement ResourceDeleteProvider", p.Type())
		}
	}
	if store.BatchRead {
		if _, ok := p.(BatchReadableProvider); !ok {
			return fmt.Errorf("%s declares batch_read but does not implement BatchReadableProvider", p.Type())
		}
	}
	if store.TableReadSession {
		if _, ok := p.(TableReadSessionProvider); !ok {
			return fmt.Errorf("%s declares table_read_session but does not implement TableReadSessionProvider", p.Type())
		}
	}
	if store.RecordReadSession {
		if _, ok := p.(RecordReadSessionProvider); !ok {
			return fmt.Errorf("%s declares record_read_session but does not implement RecordReadSessionProvider", p.Type())
		}
	}
	if capability := store.EncodedRecordReadSession; capability != nil {
		if _, ok := p.(EncodedRecordReadSessionProvider); !ok {
			return fmt.Errorf("%s declares encoded_record_read_session but does not implement EncodedRecordReadSessionProvider", p.Type())
		}
		seen := make(map[string]struct{}, len(capability.Formats))
		for _, raw := range capability.Formats {
			formatName := strings.TrimSpace(raw)
			if formatName == "" {
				return fmt.Errorf("%s encoded_record_read_session formats must be non-empty", p.Type())
			}
			if _, exists := seen[formatName]; exists {
				return fmt.Errorf("%s encoded_record_read_session format %q is duplicated", p.Type(), formatName)
			}
			seen[formatName] = struct{}{}
		}
		if len(seen) == 0 {
			return fmt.Errorf("%s encoded_record_read_session formats are required", p.Type())
		}
	}
	if store.TableReadSpatialTransform && !implementsNativeTableReader(p) {
		return fmt.Errorf("%s declares table_read_spatial_transform but does not implement native table read provider", p.Type())
	}
	if store.TableSpatialEncoding != nil {
		if err := validateTableSpatialEncodingCapability(p, store.TableSpatialEncoding); err != nil {
			return err
		}
	}
	if store.BatchWrite {
		if _, ok := p.(BatchWritableProvider); !ok {
			return fmt.Errorf("%s declares batch_write but does not implement BatchWritableProvider", p.Type())
		}
	}
	if store.TableWriteSession {
		if _, ok := p.(TableWriteSessionProvider); !ok {
			return fmt.Errorf("%s declares table_write_session but does not implement TableWriteSessionProvider", p.Type())
		}
	}
	if store.TableWritePrepare {
		if _, ok := p.(TableWritePreparer); !ok {
			return fmt.Errorf("%s declares table_write_prepare but does not implement TableWritePreparer", p.Type())
		}
	}
	if store.BoundedWatermarkRead {
		if _, ok := p.(BoundedWatermarkReadProvider); !ok {
			return fmt.Errorf("%s declares bounded_watermark_read but does not implement BoundedWatermarkReadProvider", p.Type())
		}
	}
	if store.TableUpsert != nil && store.TableUpsert.Supported {
		if !store.TableUpsert.Idempotent {
			return fmt.Errorf("%s declares table_upsert without idempotent semantics", p.Type())
		}
		if _, ok := p.(TableUpsertProvider); !ok {
			return fmt.Errorf("%s declares table_upsert but does not implement TableUpsertProvider", p.Type())
		}
	}
	if store.ChangeStreamRead != nil && store.ChangeStreamRead.Supported {
		if !store.ChangeStreamRead.Partitioned || !store.ChangeStreamRead.Seek || !store.ChangeStreamRead.PauseResume || len(store.ChangeStreamRead.PositionTypes) == 0 {
			return fmt.Errorf("%s declares invalid change_stream_read semantics", p.Type())
		}
		if _, ok := p.(ChangeStreamReaderProvider); !ok {
			return fmt.Errorf("%s declares change_stream_read but does not implement ChangeStreamReaderProvider", p.Type())
		}
	}
	if store.PartitionedTableChangeApply != nil && store.PartitionedTableChangeApply.Supported {
		capability := store.PartitionedTableChangeApply
		if !capability.AtomicPositionCommit || !capability.Monotonic || len(capability.PositionTypes) == 0 || len(capability.Operations) == 0 {
			return fmt.Errorf("%s declares invalid partitioned_table_change_apply semantics", p.Type())
		}
		seenOperations := map[string]bool{}
		for _, operation := range capability.Operations {
			if operation != TableChangeOperationUpsert && operation != TableChangeOperationDelete && operation != TableChangeOperationSkip {
				return fmt.Errorf("%s declares unsupported partitioned_table_change_apply operation %q", p.Type(), operation)
			}
			if seenOperations[operation] {
				return fmt.Errorf("%s declares duplicate partitioned_table_change_apply operation %q", p.Type(), operation)
			}
			seenOperations[operation] = true
		}
		if _, ok := p.(PartitionedTableChangeApplyProvider); !ok {
			return fmt.Errorf("%s declares partitioned_table_change_apply but does not implement PartitionedTableChangeApplyProvider", p.Type())
		}
	}
	return nil
}

func validateTableSpatialEncodingCapability(p EnginePlugin, spatial *NativeTableSpatialEncodingCapability) error {
	if spatial == nil {
		return nil
	}
	if (len(spatial.GeometryReadEncodings) > 0 || spatial.ReadTransform || spatial.NativeSpatialFunctions) && !implementsNativeTableReader(p) {
		return fmt.Errorf("%s declares table_spatial_encoding read capability but does not implement native table read provider", p.Type())
	}
	if (len(spatial.GeometryWriteEncodings) > 0 || spatial.WriteTransform) && !implementsNativeTableWriter(p) {
		return fmt.Errorf("%s declares table_spatial_encoding write capability but does not implement native table write provider", p.Type())
	}
	if spatial.NativeSpatialFunctions {
		if _, ok := p.(SpatialFeatureReadProvider); !ok {
			return fmt.Errorf("%s declares native_spatial_functions but does not implement SpatialFeatureReadProvider", p.Type())
		}
	}
	return nil
}

func validateComputeCapabilities(p EnginePlugin, compute *ComputeCapabilities) error {
	if compute == nil {
		return nil
	}
	if err := validateAnalyticalQueryCapability(compute); err != nil {
		return err
	}
	if compute.Query != nil && compute.Query.Analytical != nil && compute.Query.Analytical.Supported {
		provider, ok := p.(AnalyticalCompilerProvider)
		if !ok || provider.AnalyticalCompiler() == nil || !provider.AnalyticalCompiler().Identity().valid() {
			return fmt.Errorf("%s declares analytical support without a valid AnalyticalCompilerProvider", p.Type())
		}
	}
	if compute.Query != nil && compute.Query.TableResult && !compute.Query.Supported {
		return fmt.Errorf("%s table_result requires query support", p.Type())
	}
	if compute.Query != nil && compute.Query.Supported {
		_, nativeQuery := p.(QueryRuntimeProvider)
		_, federatedQuery := p.(FederatedQueryRuntimeProvider)
		_, nativeFederation := p.(NativeFederatedQueryProvider)
		if !nativeQuery && !federatedQuery && !nativeFederation {
			return fmt.Errorf("%s declares query support but does not implement a query runtime provider", p.Type())
		}
		if compute.Query.Federation != nil && compute.Query.Federation.Supported {
			if federatedQuery == nativeFederation {
				return fmt.Errorf("%s declares query federation without exactly one federation provider", p.Type())
			}
			if nativeFederation && (!compute.Query.ReadOnly || compute.Query.Federation.RuntimeEngineType != "") {
				return fmt.Errorf("%s native federation requires a read-only query and its own coordinator", p.Type())
			}
			if compute.Query.Federation.RuntimeAPI == "" {
				return fmt.Errorf("%s declares query federation without runtime_api", p.Type())
			}
		}
		if compute.Query.TableResult {
			if _, ok := p.(TableResultProvider); !ok {
				return fmt.Errorf("%s declares query table_result but does not implement TableResultProvider", p.Type())
			}
		}
		if compute.Query.ReadSession {
			if _, ok := p.(QueryReadSessionProvider); !ok {
				return fmt.Errorf("%s declares query read_session but does not implement QueryReadSessionProvider", p.Type())
			}
		}
		if Contains(compute.Query.ResultKinds, "graph") {
			if _, ok := p.(GraphQueryProvider); !ok {
				return fmt.Errorf("%s declares graph query result kinds but does not implement GraphQueryProvider", p.Type())
			}
		}
		if err := validateQueryIdentifierQuotes(p.Type(), compute.Query); err != nil {
			return err
		}
		if err := validateQueryParameterCapability(p.Type(), compute.Query); err != nil {
			return err
		}
		if err := validateBusinessWindowCapability(p.Type(), compute.Query); err != nil {
			return err
		}
	}
	if compute.Workflow != nil && compute.Workflow.Supported {
		if _, ok := p.(WorkflowRuntimeProvider); !ok {
			return fmt.Errorf("%s declares workflow support but does not implement WorkflowRuntimeProvider", p.Type())
		}
		if compute.Workflow.PrivateFilesAPI != "" {
			if _, ok := p.(WorkflowPrivateFileRuntimeProvider); !ok {
				return fmt.Errorf("%s declares private workflow files without a private-file transport provider", p.Type())
			}
		}
	}
	if compute.Script != nil && compute.Script.Supported {
		if _, ok := p.(ScriptRuntimeProvider); !ok {
			return fmt.Errorf("%s declares script support but does not implement ScriptRuntimeProvider", p.Type())
		}
		if compute.Script.Interactive && !Contains(compute.Script.Modes, "notebook") {
			return fmt.Errorf("%s declares interactive script support without notebook mode", p.Type())
		}
	}
	if compute.Inference != nil && compute.Inference.Supported {
		if _, ok := p.(InferenceRuntimeProvider); !ok {
			return fmt.Errorf("%s declares inference support but does not implement InferenceRuntimeProvider", p.Type())
		}
		if compute.Inference.RuntimeAPI != "addp.inference/v1" || len(compute.Inference.Operations) == 0 {
			return fmt.Errorf("%s declares invalid inference runtime capability", p.Type())
		}
		for _, operation := range compute.Inference.Operations {
			if operation != "chat" && operation != "embedding" && operation != "rerank" && operation != "segmentation" {
				return fmt.Errorf("%s declares unsupported inference operation %q", p.Type(), operation)
			}
		}
	}
	return nil
}

func validateQueryIdentifierQuotes(engineType string, query *QueryCapability) error {
	for language, quote := range query.IdentifierQuotes {
		if language == "" || !Contains(query.Languages, language) {
			return fmt.Errorf("%s declares identifier quote for unsupported language %q", engineType, language)
		}
		if len([]rune(quote)) != 1 {
			return fmt.Errorf("%s declares invalid identifier quote for language %q", engineType, language)
		}
	}
	return nil
}

func validateQueryParameterCapability(engineType string, query *QueryCapability) error {
	if query == nil || query.Parameters == nil {
		return nil
	}
	parameters := query.Parameters
	if !parameters.Supported {
		return fmt.Errorf("%s declares query parameters without supported=true", engineType)
	}
	if len(parameters.Languages) == 0 || len(parameters.Types) == 0 {
		return fmt.Errorf("%s declares query parameters without languages or types", engineType)
	}
	seenLanguages := map[string]bool{}
	for _, language := range parameters.Languages {
		if language == "" || !Contains(query.Languages, language) {
			return fmt.Errorf("%s declares query parameters for unsupported language %q", engineType, language)
		}
		if seenLanguages[language] {
			return fmt.Errorf("%s declares duplicate query parameter language %q", engineType, language)
		}
		seenLanguages[language] = true
	}
	seenTypes := map[string]bool{}
	for _, parameterType := range parameters.Types {
		switch parameterType {
		case "string", "integer", "number", "boolean", "timestamp", "relation":
		default:
			return fmt.Errorf("%s declares unsupported query parameter type %q", engineType, parameterType)
		}
		if seenTypes[parameterType] {
			return fmt.Errorf("%s declares duplicate query parameter type %q", engineType, parameterType)
		}
		seenTypes[parameterType] = true
	}
	if seenTypes["relation"] && !seenLanguages["sql"] {
		return fmt.Errorf("%s declares relation query parameters without sql language", engineType)
	}
	return nil
}

func validateBusinessWindowCapability(engineType string, query *QueryCapability) error {
	if query == nil || query.BusinessWindow == nil {
		return nil
	}
	capability := query.BusinessWindow
	if !capability.Supported {
		return fmt.Errorf("%s declares business window without supported=true", engineType)
	}
	if query.Parameters == nil || !Contains(query.Parameters.Types, "relation") || !Contains(query.Parameters.Types, "timestamp") {
		return fmt.Errorf("%s business window requires relation and timestamp query parameter types", engineType)
	}
	if capability.Boundary != "[start,end)" {
		return fmt.Errorf("%s declares unsupported business window boundary %q", engineType, capability.Boundary)
	}
	if capability.Timezone != "UTC" {
		return fmt.Errorf("%s business window timezone must be UTC", engineType)
	}
	if capability.MinimumPrecision <= 0 {
		return fmt.Errorf("%s business window minimum precision must be positive", engineType)
	}
	if capability.RelationBinding == "" {
		return fmt.Errorf("%s business window relation binding is missing", engineType)
	}
	if len(capability.SourceTypes) == 0 {
		return fmt.Errorf("%s business window source types are missing", engineType)
	}
	seen := make(map[string]struct{}, len(capability.SourceTypes))
	for _, sourceType := range capability.SourceTypes {
		switch sourceType {
		case "timestamp_without_timezone", "timestamp_with_timezone":
		default:
			return fmt.Errorf("%s declares unsupported business window source type %q", engineType, sourceType)
		}
		if _, ok := seen[sourceType]; ok {
			return fmt.Errorf("%s declares duplicate business window source type %q", engineType, sourceType)
		}
		seen[sourceType] = struct{}{}
	}
	return nil
}

func validateProviderCapabilities(p EnginePlugin, caps EngineCapabilities) error {
	if _, ok := p.(EngineCatalogModelProvider); ok {
		if caps.Storage == nil || caps.Storage.CatalogModel == nil {
			return fmt.Errorf("%s implements EngineCatalogModelProvider but does not declare storage.catalog_model", p.Type())
		}
	}
	if _, ok := p.(EngineCatalogProvider); ok {
		if caps.Storage == nil || caps.Storage.Catalog == nil || !caps.Storage.Catalog.Supported {
			return fmt.Errorf("%s implements EngineCatalogProvider but does not declare catalog support", p.Type())
		}
	}
	if _, ok := p.(EngineCatalogFactsProvider); ok {
		if caps.Storage == nil || caps.Storage.Facts == nil || !caps.Storage.Facts.Supported {
			return fmt.Errorf("%s implements EngineCatalogFactsProvider but does not declare facts support", p.Type())
		}
	}
	if _, ok := p.(DynamicSchemaSamplingProvider); ok {
		if caps.Storage == nil || caps.Storage.Facts == nil || !caps.Storage.Facts.Supported || !caps.Storage.Facts.Sampling {
			return fmt.Errorf("%s implements DynamicSchemaSamplingProvider but does not declare facts sampling support", p.Type())
		}
	}
	if err := validateStoreProviderCapabilities(p, caps.Storage); err != nil {
		return err
	}
	if _, ok := p.(QueryRuntimeProvider); ok {
		if caps.Compute == nil || caps.Compute.Query == nil || !caps.Compute.Query.Supported {
			return fmt.Errorf("%s implements QueryRuntimeProvider but does not declare query support", p.Type())
		}
	}
	if _, ok := p.(TableResultProvider); ok {
		if caps.Compute == nil || caps.Compute.Query == nil || !caps.Compute.Query.Supported || !caps.Compute.Query.TableResult {
			return fmt.Errorf("%s implements TableResultProvider but does not declare query table_result", p.Type())
		}
	}
	if _, ok := p.(QueryReadSessionProvider); ok {
		if caps.Compute == nil || caps.Compute.Query == nil || !caps.Compute.Query.Supported || !caps.Compute.Query.ReadSession {
			return fmt.Errorf("%s implements QueryReadSessionProvider but does not declare query read_session", p.Type())
		}
	}
	if _, ok := p.(FederatedQueryRuntimeProvider); ok {
		if caps.Compute == nil || caps.Compute.Query == nil || !caps.Compute.Query.Supported ||
			caps.Compute.Query.Federation == nil || !caps.Compute.Query.Federation.Supported {
			return fmt.Errorf("%s implements FederatedQueryRuntimeProvider but does not declare query federation", p.Type())
		}
	}
	if _, ok := p.(NativeFederatedQueryProvider); ok {
		if caps.Compute == nil || caps.Compute.Query == nil || !caps.Compute.Query.Supported ||
			caps.Compute.Query.Federation == nil || !caps.Compute.Query.Federation.Supported {
			return fmt.Errorf("%s implements NativeFederatedQueryProvider but does not declare query federation", p.Type())
		}
	}
	if _, ok := p.(GraphQueryProvider); ok {
		if caps.Compute == nil || caps.Compute.Query == nil || !caps.Compute.Query.Supported || !Contains(caps.Compute.Query.ResultKinds, "graph") {
			return fmt.Errorf("%s implements GraphQueryProvider but does not declare graph query result kind", p.Type())
		}
	}
	if _, ok := p.(WorkflowRuntimeProvider); ok {
		if caps.Compute == nil || caps.Compute.Workflow == nil || !caps.Compute.Workflow.Supported {
			return fmt.Errorf("%s implements WorkflowRuntimeProvider but does not declare workflow support", p.Type())
		}
	}
	if _, ok := p.(ScriptRuntimeProvider); ok {
		if caps.Compute == nil || caps.Compute.Script == nil || !caps.Compute.Script.Supported {
			return fmt.Errorf("%s implements ScriptRuntimeProvider but does not declare script support", p.Type())
		}
	}
	if _, ok := p.(InferenceRuntimeProvider); ok {
		if caps.Compute == nil || caps.Compute.Inference == nil || !caps.Compute.Inference.Supported {
			return fmt.Errorf("%s implements InferenceRuntimeProvider but does not declare inference support", p.Type())
		}
	}
	return nil
}

func validateStoreProviderCapabilities(p EnginePlugin, storage *StorageCapabilities) error {
	if _, ok := p.(KeyValueReadableProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.KeyValueRead }) {
		return fmt.Errorf("%s implements KeyValueReadableProvider but does not declare key_value_read", p.Type())
	}
	if _, ok := p.(ContentReadableProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.StreamRead }) {
		return fmt.Errorf("%s implements ContentReadableProvider but does not declare stream_read", p.Type())
	}
	if _, ok := p.(ContentWritableProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.StreamWrite }) {
		return fmt.Errorf("%s implements ContentWritableProvider but does not declare stream_write", p.Type())
	}
	if _, ok := p.(NewFilePublicationProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.NewFilePublication }) {
		return fmt.Errorf("%s implements NewFilePublicationProvider but does not declare new_file_publication", p.Type())
	}
	if _, ok := p.(RangeReadableProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.RangeRead }) {
		return fmt.Errorf("%s implements RangeReadableProvider but does not declare range_read", p.Type())
	}
	if _, ok := p.(RangeWritableProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.RangeWrite }) {
		return fmt.Errorf("%s implements RangeWritableProvider but does not declare range_write", p.Type())
	}
	if _, ok := p.(ResourceDeleteProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.Delete }) {
		return fmt.Errorf("%s implements ResourceDeleteProvider but does not declare delete", p.Type())
	}
	if _, ok := p.(BatchReadableProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.BatchRead }) {
		return fmt.Errorf("%s implements BatchReadableProvider but does not declare batch_read", p.Type())
	}
	if _, ok := p.(TableReadSessionProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.TableReadSession }) {
		return fmt.Errorf("%s implements TableReadSessionProvider but does not declare table_read_session", p.Type())
	}
	if _, ok := p.(RecordReadSessionProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.RecordReadSession }) {
		return fmt.Errorf("%s implements RecordReadSessionProvider but does not declare record_read_session", p.Type())
	}
	if _, ok := p.(EncodedRecordReadSessionProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.EncodedRecordReadSession != nil }) {
		return fmt.Errorf("%s implements EncodedRecordReadSessionProvider but does not declare encoded_record_read_session", p.Type())
	}
	if _, ok := p.(SpatialFeatureReadProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool {
		return store.TableSpatialEncoding != nil && store.TableSpatialEncoding.NativeSpatialFunctions
	}) {
		return fmt.Errorf("%s implements SpatialFeatureReadProvider but does not declare native_spatial_functions", p.Type())
	}
	if _, ok := p.(BatchWritableProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.BatchWrite }) {
		return fmt.Errorf("%s implements BatchWritableProvider but does not declare batch_write", p.Type())
	}
	if _, ok := p.(TableWriteSessionProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.TableWriteSession }) {
		return fmt.Errorf("%s implements TableWriteSessionProvider but does not declare table_write_session", p.Type())
	}
	if _, ok := p.(TableWritePreparer); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.TableWritePrepare }) {
		return fmt.Errorf("%s implements TableWritePreparer but does not declare table_write_prepare", p.Type())
	}
	if _, ok := p.(BoundedWatermarkReadProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool { return store.BoundedWatermarkRead }) {
		return fmt.Errorf("%s implements BoundedWatermarkReadProvider but does not declare bounded_watermark_read", p.Type())
	}
	if _, ok := p.(TableUpsertProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool {
		return store.TableUpsert != nil && store.TableUpsert.Supported && store.TableUpsert.Idempotent
	}) {
		return fmt.Errorf("%s implements TableUpsertProvider but does not declare idempotent table_upsert", p.Type())
	}
	if _, ok := p.(ChangeStreamReaderProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool {
		return store.ChangeStreamRead != nil && store.ChangeStreamRead.Supported
	}) {
		return fmt.Errorf("%s implements ChangeStreamReaderProvider but does not declare change_stream_read", p.Type())
	}
	if _, ok := p.(PartitionedTableChangeApplyProvider); ok && !declaresStoreCapability(storage, func(store *StoreCapability) bool {
		return store.PartitionedTableChangeApply != nil && store.PartitionedTableChangeApply.Supported
	}) {
		return fmt.Errorf("%s implements PartitionedTableChangeApplyProvider but does not declare partitioned_table_change_apply", p.Type())
	}
	return nil
}

func implementsNativeTableReader(p EnginePlugin) bool {
	if _, ok := p.(BatchReadableProvider); ok {
		return true
	}
	if _, ok := p.(TableReadSessionProvider); ok {
		return true
	}
	return false
}

func implementsNativeTableWriter(p EnginePlugin) bool {
	if _, ok := p.(BatchWritableProvider); ok {
		return true
	}
	if _, ok := p.(TableWriteSessionProvider); ok {
		return true
	}
	if _, ok := p.(PartitionedTableChangeApplyProvider); ok {
		return true
	}
	return false
}

func declaresStoreCapability(storage *StorageCapabilities, hasCapability func(*StoreCapability) bool) bool {
	return storage != nil && storage.Store != nil && hasCapability(storage.Store)
}
