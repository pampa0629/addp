package plugin

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const (
	CapabilitiesSchemaVersion = "engine.capabilities/v1"
	EngineCatalogPathVersion  = "catalog.path/v1"

	EngineExtensionSpatialWorkspaces      = "spatial_workspaces"
	SpatialWorkspaceSuperMapSDXPostGIS    = "sdx_postgis"
	SpatialWorkspaceSuperMapSDXPostgreSQL = "sdx_postgresql"
	SpatialWorkspaceArcGISSDE             = "sde"

	SpatialWorkspaceStateNotDetected      = "not_detected"
	SpatialWorkspaceStateDetected         = "detected"
	SpatialWorkspaceStateEnabled          = "enabled"
	SpatialWorkspaceStateUnavailable      = "unavailable"
	SpatialWorkspaceStatePermissionDenied = "permission_denied"

	SpatialWorkspaceRiskLow    = "low"
	SpatialWorkspaceRiskMedium = "medium"
	SpatialWorkspaceRiskHigh   = "high"
)

type EngineCapabilities struct {
	SchemaVersion    string                 `json:"schema_version"`
	EngineType       string                 `json:"engine_type"`
	EngineFamily     string                 `json:"engine_family"`
	InstanceOverview bool                   `json:"instance_overview,omitempty"`
	Storage          *StorageCapabilities   `json:"storage,omitempty"`
	Serving          *ServingCapabilities   `json:"serving,omitempty"`
	Compute          *ComputeCapabilities   `json:"compute,omitempty"`
	Limits           *EngineLimits          `json:"limits,omitempty"`
	Extensions       map[string]interface{} `json:"extensions,omitempty"`
}

type EngineLimits struct {
	TableWrite *TableWriteLimits `json:"table_write,omitempty"`
}

type TableWriteLimits struct {
	Decimal *DecimalFieldLimits `json:"decimal,omitempty"`
}

type DecimalFieldLimits struct {
	RequiresExplicitPrecisionScale bool `json:"requires_explicit_precision_scale,omitempty"`
	MaxPrecision                   *int `json:"max_precision,omitempty"`
	MaxScale                       *int `json:"max_scale,omitempty"`
}

// SpatialWorkspaceFact describes a vendor/ecosystem-specific spatial workspace
// detected inside a general storage engine instance, such as one concrete
// SuperMap spatial workspace implementation or ArcGIS SDE on PostgreSQL.
type SpatialWorkspaceFact struct {
	Ecosystem            string                 `json:"ecosystem"`
	Kind                 string                 `json:"kind"`
	State                string                 `json:"state"`
	BackendEngineType    string                 `json:"backend_engine_type,omitempty"`
	BoundRuntimeEngineID *uint                  `json:"bound_runtime_engine_id,omitempty"`
	CanEnable            bool                   `json:"can_enable,omitempty"`
	RiskLevel            string                 `json:"risk_level,omitempty"`
	Evidence             map[string]interface{} `json:"evidence,omitempty"`
}

func SetSpatialWorkspacesExtension(capabilities *EngineCapabilities, workspaces []SpatialWorkspaceFact) {
	if capabilities == nil || len(workspaces) == 0 {
		return
	}
	if capabilities.Extensions == nil {
		capabilities.Extensions = map[string]interface{}{}
	}
	capabilities.Extensions[EngineExtensionSpatialWorkspaces] = workspaces
}

func SpatialWorkspacesFromExtensions(extensions map[string]interface{}) ([]SpatialWorkspaceFact, error) {
	if len(extensions) == 0 {
		return nil, nil
	}
	raw, ok := extensions[EngineExtensionSpatialWorkspaces]
	if !ok || raw == nil {
		return nil, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var workspaces []SpatialWorkspaceFact
	if err := json.Unmarshal(data, &workspaces); err != nil {
		return nil, err
	}
	return workspaces, nil
}

type StorageCapabilities struct {
	CatalogModel *EngineCatalogModelSpec       `json:"catalog_model,omitempty"`
	Catalog      *EngineCatalogCapability      `json:"catalog,omitempty"`
	Facts        *EngineCatalogFactsCapability `json:"facts,omitempty"`
	Store        *StoreCapability              `json:"store,omitempty"`
	Semantics    []string                      `json:"semantics,omitempty"`
	NotSupported []string                      `json:"not_supported,omitempty"`
}

type EngineCatalogModelSpec struct {
	PathVersion string                   `json:"path_version"`
	RootTerm    string                   `json:"root_term"`
	Levels      []EngineCatalogLevelSpec `json:"levels"`
}

type EngineCatalogLevelSpec struct {
	Term     string   `json:"term"`
	Kinds    []string `json:"kinds"`
	Role     string   `json:"role"`
	Optional bool     `json:"optional,omitempty"`
	Repeated bool     `json:"repeated,omitempty"`
	I18nKey  string   `json:"i18n_key,omitempty"`
}

const (
	EngineCatalogTermServer = "server"
)

// RepeatedNamespaces identifies native multipart namespaces in a server catalog.
func (model EngineCatalogModelSpec) RepeatedNamespaces() bool {
	return model.RootTerm == EngineCatalogTermServer && len(model.Levels) > 0 && model.Levels[0].Term == "namespace" && model.Levels[0].Repeated
}

func EngineCatalogTermI18nKey(term string) string {
	if term == "" {
		return ""
	}
	return "engine.term." + term
}

func EngineCatalogLevelI18nKey(model EngineCatalogModelSpec, term string) string {
	for _, level := range model.Levels {
		if level.Term == term {
			if level.I18nKey != "" {
				return level.I18nKey
			}
			return EngineCatalogTermI18nKey(term)
		}
		for _, kind := range level.Kinds {
			if kind == term {
				return EngineCatalogTermI18nKey(term)
			}
		}
	}
	return EngineCatalogTermI18nKey(term)
}

// EngineCatalogFirstBusinessBranch 返回 root 下第一层可展开的业务 branch。
func EngineCatalogFirstBusinessBranch(model EngineCatalogModelSpec) (EngineCatalogLevelSpec, bool) {
	for _, level := range model.Levels {
		if level.Role == EngineCatalogRoleBranch {
			return level, true
		}
	}
	return EngineCatalogLevelSpec{}, false
}

// EngineCatalogBusinessLevels 返回 root 下的业务层级定义。
func EngineCatalogBusinessLevels(model EngineCatalogModelSpec) []EngineCatalogLevelSpec {
	return append([]EngineCatalogLevelSpec(nil), model.Levels...)
}

// EngineCatalogLeafTerm 返回 catalog model 中声明的 leaf 层术语。
func EngineCatalogLeafTerm(model EngineCatalogModelSpec) string {
	for _, level := range model.Levels {
		if level.Role == EngineCatalogRoleLeaf && level.Term != "" {
			return level.Term
		}
	}
	return ""
}

type EngineCatalogCapability struct {
	Supported       bool     `json:"supported"`
	RealTime        bool     `json:"real_time"`
	SupportsSearch  bool     `json:"supports_search,omitempty"`
	SupportsFilter  bool     `json:"supports_filter,omitempty"`
	SystemFiltering bool     `json:"system_filtering,omitempty"`
	NodeKinds       []string `json:"node_kinds,omitempty"`
}

type EngineCatalogFactsCapability struct {
	Supported    bool `json:"supported"`
	FieldInfo    bool `json:"field_info,omitempty"`
	Statistics   bool `json:"statistics,omitempty"`
	Indexes      bool `json:"indexes,omitempty"`
	Constraints  bool `json:"constraints,omitempty"`
	Partitioning bool `json:"partitioning,omitempty"`
	SpatialFacts bool `json:"spatial_facts,omitempty"`
	Sampling     bool `json:"sampling,omitempty"`
	NativeFacts  bool `json:"native_facts,omitempty"`
}

type StoreCapability struct {
	KeyValueRead                bool                                   `json:"key_value_read,omitempty"`
	StreamRead                  bool                                   `json:"stream_read,omitempty"`
	StreamWrite                 bool                                   `json:"stream_write,omitempty"`
	NewFilePublication          bool                                   `json:"new_file_publication,omitempty"`
	RangeRead                   bool                                   `json:"range_read,omitempty"`
	RangeWrite                  bool                                   `json:"range_write,omitempty"`
	Delete                      bool                                   `json:"delete,omitempty"`
	BatchRead                   bool                                   `json:"batch_read,omitempty"`
	TableReadSession            bool                                   `json:"table_read_session,omitempty"`
	RecordReadSession           bool                                   `json:"record_read_session,omitempty"`
	EncodedRecordReadSession    *EncodedRecordReadSessionCapability    `json:"encoded_record_read_session,omitempty"`
	TableReadSpatialTransform   bool                                   `json:"table_read_spatial_transform,omitempty"`
	BatchWrite                  bool                                   `json:"batch_write,omitempty"`
	TableWriteSession           bool                                   `json:"table_write_session,omitempty"`
	TableWritePrepare           bool                                   `json:"table_write_prepare,omitempty"`
	BoundedWatermarkRead        bool                                   `json:"bounded_watermark_read,omitempty"`
	ChangeStreamRead            *ChangeStreamReadCapability            `json:"change_stream_read,omitempty"`
	TableUpsert                 *TableUpsertCapability                 `json:"table_upsert,omitempty"`
	PartitionedTableChangeApply *PartitionedTableChangeApplyCapability `json:"partitioned_table_change_apply,omitempty"`
	TableSpatialEncoding        *NativeTableSpatialEncodingCapability  `json:"table_spatial_encoding,omitempty"`
}

type EncodedRecordReadSessionCapability struct {
	Formats []string `json:"formats"`
}

type ChangeStreamReadCapability struct {
	Supported     bool     `json:"supported"`
	Partitioned   bool     `json:"partitioned"`
	Seek          bool     `json:"seek"`
	PauseResume   bool     `json:"pause_resume"`
	PositionTypes []string `json:"position_types"`
}

type TableUpsertCapability struct {
	Supported  bool `json:"supported"`
	Idempotent bool `json:"idempotent"`
}

type PartitionedTableChangeApplyCapability struct {
	Supported            bool     `json:"supported"`
	AtomicPositionCommit bool     `json:"atomic_position_commit"`
	Monotonic            bool     `json:"monotonic"`
	PositionTypes        []string `json:"position_types"`
	Operations           []string `json:"operations"`
}

// NativeTableSpatialEncodingCapability describes geometry row encodings that a
// native table provider can exchange across the ADDP table pipeline.
type NativeTableSpatialEncodingCapability struct {
	GeometryReadEncodings  []string `json:"geometry_read_encodings,omitempty"`
	GeometryWriteEncodings []string `json:"geometry_write_encodings,omitempty"`
	ReadTransform          bool     `json:"read_transform,omitempty"`
	WriteTransform         bool     `json:"write_transform,omitempty"`
	NativeSpatialFunctions bool     `json:"native_spatial_functions,omitempty"`
}

type ComputeCapabilities struct {
	Query     *QueryCapability     `json:"query,omitempty"`
	Workflow  *WorkflowCapability  `json:"workflow,omitempty"`
	Script    *ScriptCapability    `json:"script,omitempty"`
	Inference *InferenceCapability `json:"inference,omitempty"`
}

type QueryCapability struct {
	Supported        bool                       `json:"supported"`
	Languages        []string                   `json:"languages"`
	DefaultLanguage  string                     `json:"default_language,omitempty"`
	IdentifierQuotes map[string]string          `json:"identifier_quotes,omitempty"`
	ResultKinds      []string                   `json:"result_kinds,omitempty"`
	ReadOnly         bool                       `json:"read_only,omitempty"`
	SupportsExplain  bool                       `json:"supports_explain,omitempty"`
	SupportsCancel   bool                       `json:"supports_cancel,omitempty"`
	TableResult      bool                       `json:"table_result,omitempty"`
	ReadSession      bool                       `json:"read_session,omitempty"`
	Parameters       *QueryParameterCapability  `json:"parameters,omitempty"`
	BusinessWindow   *BusinessWindowCapability  `json:"business_window,omitempty"`
	Federation       *QueryFederationCapability `json:"federation,omitempty"`
	Analytical       *AnalyticalCapability      `json:"analytical,omitempty"`
}

type QueryParameterCapability struct {
	Supported bool     `json:"supported"`
	Languages []string `json:"languages"`
	Types     []string `json:"types"`
}

// BusinessWindowCapability describes the provider guarantees required by a
// Develop SQL business-window read.
type BusinessWindowCapability struct {
	Supported        bool     `json:"supported"`
	Boundary         string   `json:"boundary"`
	Timezone         string   `json:"timezone"`
	MinimumPrecision int      `json:"minimum_precision"`
	RelationBinding  string   `json:"relation_binding"`
	SourceTypes      []string `json:"source_types"`
}

type QueryFederationCapability struct {
	ExecutionAudience string   `json:"execution_audience"`
	RuntimeEngineType string   `json:"runtime_engine_type,omitempty"`
	TargetEngineTypes []string `json:"target_engine_types,omitempty"`
	Supported         bool     `json:"supported"`
	RuntimeAPI        string   `json:"runtime_api"`
	SourceEngineTypes []string `json:"source_engine_types,omitempty"`
	ObjectFormats     []string `json:"object_formats,omitempty"`
}

// WorkflowStorageAccessCapability is owned by the compute runtime, not its operators.
type WorkflowStorageAccessCapability struct {
	ReadEngineTypes  []string `json:"read_engine_types"`
	WriteEngineTypes []string `json:"write_engine_types"`
}

// EngineTypes returns a copy; an undeclared direction never means unrestricted access.
func (a *WorkflowStorageAccessCapability) EngineTypes(operation string) []string {
	result := []string{}
	if a == nil {
		return result
	}
	switch operation {
	case "read":
		return append(result, a.ReadEngineTypes...)
	case "write":
		return append(result, a.WriteEngineTypes...)
	default:
		return result
	}
}

func (a *WorkflowStorageAccessCapability) Supports(engineType, operation string) bool {
	return slices.Contains(a.EngineTypes(operation), engineType)
}

func validateWorkflowAccessCapabilities(compute *ComputeCapabilities) error {
	if compute == nil || compute.Workflow == nil {
		return nil
	}
	workflow := compute.Workflow
	if workflow.PrivateFilesAPI != "" && (workflow.PrivateFilesAPI != WorkflowPrivateFilesAPIV2 || !workflow.Supported || workflow.RuntimeAPI != WorkflowRuntimeAPIAddpV1) {
		return fmt.Errorf("private_files_api requires supported addp.workflow/v1 and addp.workflow.private-files/v2")
	}
	if workflow.StorageAccess == nil {
		return nil
	}
	if !workflow.Supported {
		return fmt.Errorf("storage_access requires a supported workflow runtime")
	}
	for name, types := range map[string][]string{"read_engine_types": workflow.StorageAccess.ReadEngineTypes, "write_engine_types": workflow.StorageAccess.WriteEngineTypes} {
		if types == nil {
			return fmt.Errorf("storage_access.%s must be an array", name)
		}
		seen := map[string]bool{}
		for _, engineType := range types {
			if engineType == "" || strings.TrimSpace(engineType) != engineType || strings.ToLower(engineType) != engineType || strings.ContainsAny(engineType, "*? \t\r\n") || seen[engineType] {
				return fmt.Errorf("storage_access.%s has invalid or duplicate engine type %q", name, engineType)
			}
			seen[engineType] = true
		}
	}
	return nil
}

// SupportsStorageOperation checks instance Store facts independently of runtime connectors.
func (c *EngineCapabilities) SupportsStorageOperation(operation string) bool {
	if c == nil || c.Storage == nil || c.Storage.Store == nil {
		return false
	}
	store := c.Storage.Store
	switch operation {
	case "read":
		return store.StreamRead || store.BatchRead || store.TableReadSession || store.RecordReadSession
	case "write":
		return store.StreamWrite || store.NewFilePublication || store.BatchWrite || store.TableWriteSession
	default:
		return false
	}
}

type WorkflowCapability struct {
	StorageAccess         *WorkflowStorageAccessCapability `json:"storage_access,omitempty"`
	PrivateFilesAPI       string                           `json:"private_files_api,omitempty"`
	Supported             bool                             `json:"supported"`
	RuntimeAPI            string                           `json:"runtime_api"`
	DynamicOperators      bool                             `json:"dynamic_operators"`
	SupportedOperatorMode []string                         `json:"supported_operator_mode,omitempty"`
}

type ScriptCapability struct {
	Supported   bool     `json:"supported"`
	Modes       []string `json:"modes"`
	Languages   []string `json:"languages,omitempty"`
	Interactive bool     `json:"interactive,omitempty"`
}

type InferenceCapability struct {
	Supported  bool     `json:"supported"`
	RuntimeAPI string   `json:"runtime_api"`
	Operations []string `json:"operations"`
	Modalities []string `json:"modalities,omitempty"`
	Streaming  bool     `json:"streaming,omitempty"`
}

func MarshalEngineCapabilities(capabilities EngineCapabilities) (string, error) {
	if err := capabilities.Serving.validate(); err != nil {
		return "", err
	}
	if err := validateWorkflowAccessCapabilities(capabilities.Compute); err != nil {
		return "", err
	}
	if err := validateAnalyticalQueryCapability(capabilities.Compute); err != nil {
		return "", err
	}
	if capabilities.SchemaVersion == "" {
		capabilities.SchemaVersion = CapabilitiesSchemaVersion
	}
	data, err := json.Marshal(capabilities)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func ParseEngineCapabilities(capabilitiesJSON string) (*EngineCapabilities, error) {
	if capabilitiesJSON == "" {
		return nil, nil
	}

	var capabilities EngineCapabilities
	if err := json.Unmarshal([]byte(capabilitiesJSON), &capabilities); err != nil {
		return nil, err
	}
	if err := capabilities.Serving.validate(); err != nil {
		return nil, err
	}
	if err := validateWorkflowAccessCapabilities(capabilities.Compute); err != nil {
		return nil, err
	}
	if err := validateAnalyticalQueryCapability(capabilities.Compute); err != nil {
		return nil, err
	}

	return &capabilities, nil
}
