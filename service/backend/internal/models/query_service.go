package models

import (
	"slices"
	"time"

	"github.com/addp/common/dataitem"
	"github.com/addp/common/datatype"
	"github.com/addp/common/infra/database/dbtypes"
)

// QueryService 查询服务模型
type QueryService struct {
	SourceRevision string `gorm:"size:36;not null;default:''" json:"source_revision,omitempty"`
	AccessOnly     bool   `gorm:"->;-:migration" json:"-"`
	ID             uint   `gorm:"primarykey" json:"id"`
	Version        int64  `gorm:"type:bigint;not null;default:1;check:chk_query_service_version,version > 0" json:"version"`

	// 基本信息
	TenantID    uint                `gorm:"not null;index:idx_query_services_tenant" json:"tenant_id"`
	ServiceName string              `gorm:"not null;size:255;uniqueIndex:unique_query_service_name" json:"service_name"`
	Title       string              `gorm:"not null;size:255" json:"title"`
	Description string              `gorm:"type:text" json:"description"`
	Keywords    dbtypes.StringArray `gorm:"type:text[]" json:"keywords"`

	// 配置方式（互斥）
	ConfigType string `gorm:"size:50;not null;check:config_type IN ('table', 'sql', 'analytical');index:idx_query_services_config_type" json:"config_type"`

	// 源存储引擎；联邦 SQL 的来源由 SQL 和发布快照表达。
	EngineID *uint `gorm:"index:idx_query_services_engine" json:"engine_id"`

	// 显式联邦查询 Runtime；不得通过 engine_id 空值推断。
	RuntimeEngineID *uint `gorm:"index:idx_query_services_runtime_engine" json:"runtime_engine_id"`

	// 表配置字段（config_type='table'时使用）
	SchemaName  string `gorm:"size:255;column:schema_name" json:"schema_name"`
	TargetTable string `gorm:"size:255;column:table_name" json:"table_name"`

	// SQL配置字段（config_type='sql'时使用）
	SqlQuery string `gorm:"type:text" json:"sql_query"`
	// SQL 模式的强类型标量命名参数；表模式必须为空。
	NamedParameters []QueryServiceNamedParameter `gorm:"column:named_parameters;type:jsonb;serializer:json;not null;default:'[]'" json:"named_parameters"`

	// 数据配置（JSONB）
	DataConfig JSONB `gorm:"type:jsonb;not null;default:'{}';index:idx_query_services_data_config_gin,type:gin" json:"data_config"`
	/* data_config 结构示例：
	{
	  "source_snapshot": {
	    "source": {"item_id": 33, "item_fingerprint": "..."},
	    "captured_at": "2026-07-14T08:05:00Z",
	    "dependency_hash": "...",
	    "table": {"fields": [], "primary_key": []},
	    "spatial": {"geometry_columns": [], "primary_geometry_column": "geom"}
	  },
	  "stable_key": ["id"],
	  "default_fields": ["id", "name", "geom"],
	  "filterable_fields": ["name", "category"]
	}
	*/

	// 协议配置（JSONB）
	Protocols JSONB `gorm:"type:jsonb;not null;default:'{\"rest_api\":{\"enabled\":true,\"formats\":[\"json\",\"csv\",\"geojson\"]},\"ogc_features\":{\"enabled\":false,\"version\":\"1.0\"}}';index:idx_query_services_protocols_gin,type:gin" json:"protocols"`

	// 访问控制
	PublicAccess bool `gorm:"default:false" json:"public_access"`
	MaxFeatures  int  `gorm:"default:1000" json:"max_features"`

	// 状态
	Status       string `gorm:"size:50;default:'active';check:status IN ('active', 'inactive', 'error');index:idx_query_services_status" json:"status"`
	ErrorMessage string `gorm:"type:text" json:"error_message"`

	// 审计字段
	OwnerMembershipID uint      `gorm:"not null;default:0" json:"-"`
	CreatedBy         uint      `gorm:"not null" json:"created_by"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// TableName 指定表名
func (QueryService) TableName() string {
	return "service.query_services"
}

func (q *QueryService) UsesFederatedQueryRuntime() bool {
	return q.RuntimeEngineID != nil && *q.RuntimeEngineID > 0
}

// GetEngineID 安全获取 EngineID（0 表示未设置）
func (q *QueryService) GetEngineID() uint {
	if q.ConfigType == "analytical" {
		if source := q.MetricPlan(); source != nil {
			return source.ExecutionPlan.EngineID
		}
		return 0
	}
	if q.EngineID == nil {
		return 0
	}
	return *q.EngineID
}

// IsTableMode 是否为表配置模式
func (q *QueryService) IsTableMode() bool {
	return q.ConfigType == "table"
}

// IsObjectTable 是否为对象存储中的文件/目录型表格资源。
func (q *QueryService) IsObjectTable() bool {
	snapshot := q.SourceSnapshot()
	return snapshot != nil && snapshot.ObjectTable != nil
}

// GetObjectTableDescriptor 获取对象表执行描述符。
func (q *QueryService) GetObjectTableDescriptor() *dataitem.ItemDescriptor {
	snapshot := q.SourceSnapshot()
	if snapshot == nil || snapshot.ObjectTable == nil {
		return nil
	}
	descriptor := *snapshot.ObjectTable
	descriptor.Refs = append([]dataitem.ItemRef(nil), snapshot.ObjectTable.Refs...)
	return &descriptor
}

// GetObjectTablePhysicalPath 获取对象表的物理路径。
func (q *QueryService) GetObjectTablePhysicalPath() string {
	descriptor := q.GetObjectTableDescriptor()
	if descriptor == nil {
		return ""
	}
	return descriptor.PhysicalPath
}

// IsSQLMode 是否为SQL配置模式
func (q *QueryService) IsSQLMode() bool {
	return q.ConfigType == "sql"
}

// HasGeometry 是否包含空间字段
func (q *QueryService) HasGeometry() bool {
	spatial := q.GetSpatialInfo()
	return spatial != nil && spatial.PrimaryGeometryName() != ""
}

// GetSpatialInfo 获取已发布空间事实。
func (q *QueryService) GetSpatialInfo() *datatype.SpatialInfo {
	snapshot := q.SourceSnapshot()
	if snapshot == nil || snapshot.Spatial == nil {
		return nil
	}
	spatial := snapshot.Spatial.Clone()
	if _, restricted := q.DataConfig["allowed_fields"]; restricted {
		allowed := q.GetAllowedFields()
		if !slices.Contains(allowed, spatial.PrimaryGeometryName()) {
			return nil
		}
		spatial.GeometryColumns = slices.DeleteFunc(spatial.GeometryColumns, func(g datatype.GeometryColumnInfo) bool {
			return !slices.Contains(allowed, g.Name)
		})
	}
	return spatial
}

// GetTableInfo 获取已发布表输出契约。
func (q *QueryService) GetTableInfo() *datatype.TableInfo {
	if q.ConfigType == "analytical" {
		if source := q.MetricPlan(); source != nil {
			return (&datatype.TableInfo{Fields: source.ExecutionPlan.Plan.Output.Fields}).Clone()
		}
		return nil
	}
	snapshot := q.SourceSnapshot()
	if snapshot == nil || snapshot.Table == nil {
		return nil
	}
	return snapshot.Table.Clone()
}

// GetGeometryColumn 获取几何列名
func (q *QueryService) GetGeometryColumn() string {
	spatial := q.GetSpatialInfo()
	if spatial == nil {
		return ""
	}
	return spatial.PrimaryGeometryName()
}

// GetSRID 获取坐标系
func (q *QueryService) GetSRID() int {
	spatial := q.GetSpatialInfo()
	if spatial == nil {
		return 0
	}
	if primary := spatial.PrimaryGeometry(); primary != nil && primary.SRID != nil {
		return *primary.SRID
	}
	if spatial.SRID != nil {
		return *spatial.SRID
	}
	return 0
}

// GetStableKey 获取发布契约中的非空唯一稳定排序键。
func (q *QueryService) GetStableKey() []string {
	if q.ConfigType == "analytical" {
		if source := q.MetricPlan(); source != nil {
			return append([]string(nil), source.ExecutionPlan.Plan.Output.StableKey...)
		}
		return nil
	}
	if q == nil || q.DataConfig == nil {
		return nil
	}
	values, ok := q.DataConfig["stable_key"].([]interface{})
	if !ok {
		if typed, typedOK := q.DataConfig["stable_key"].([]string); typedOK {
			return append([]string(nil), typed...)
		}
		return nil
	}
	result := make([]string, 0, len(values))
	for _, value := range values {
		field, ok := value.(string)
		if !ok || field == "" {
			return nil
		}
		result = append(result, field)
	}
	return result
}

// GetAllowedFields 仅存量未指定范围的定义使用已冻结的快照字段。
func (q *QueryService) GetAllowedFields() []string {
	if _, present := q.DataConfig["allowed_fields"]; present {
		return q.fieldList("allowed_fields")
	}
	if table := q.GetTableInfo(); table != nil {
		return table.FieldNames()
	}
	return nil
}

func (q *QueryService) fieldList(key string) []string {
	if fields, ok := q.DataConfig[key].([]string); ok {
		return slices.Clone(fields)
	}
	fields, _ := q.DataConfig[key].([]any)
	names := make([]string, 0, len(fields))
	for _, v := range fields {
		name, ok := v.(string)
		if !ok || name == "" {
			return nil
		}
		names = append(names, name)
	}
	return names
}

// GetDefaultFields 获取默认返回字段
func (q *QueryService) GetDefaultFields() []string {
	return q.fieldList("default_fields")
}

// GetFilterableFields 获取可过滤字段
func (q *QueryService) GetFilterableFields() []string {
	if q.ConfigType == "analytical" {
		if source := q.MetricPlan(); source != nil {
			fields := make([]string, 0, len(source.ExecutionPlan.Plan.Output.Fields))
			for _, field := range source.ExecutionPlan.Plan.Output.Fields {
				fields = append(fields, field.Name)
			}
			return fields
		}
		return nil
	}
	return q.fieldList("filterable_fields")
}

// GetProtocolConfig 获取指定协议的配置
func (q *QueryService) GetProtocolConfig(protocol string) map[string]interface{} {
	if q.Protocols == nil {
		return nil
	}
	config, ok := q.Protocols[protocol].(map[string]interface{})
	if !ok {
		return nil
	}
	return config
}

// IsProtocolEnabled 检查指定协议是否启用
func (q *QueryService) IsProtocolEnabled(protocol string) bool {
	config := q.GetProtocolConfig(protocol)
	if config == nil {
		return false
	}
	enabled, ok := config["enabled"].(bool)
	if !ok {
		return false
	}
	return enabled
}

// IsRESTAPIEnabled 检查 REST API 是否启用
func (q *QueryService) IsRESTAPIEnabled() bool {
	return q.IsProtocolEnabled("rest_api")
}

// IsOGCFeaturesEnabled 检查 OGC Features 是否启用
func (q *QueryService) IsOGCFeaturesEnabled() bool {
	return q.IsProtocolEnabled("ogc_features")
}

// CreateQueryServiceRequest 创建查询服务请求
type CreateQueryServiceRequest struct {
	MetricSource *MetricSourceRequest `json:"metric_source,omitempty"`
	ServiceName  string               `json:"service_name" binding:"required"`
	Title        string               `json:"title" binding:"required"`
	Description  string               `json:"description"`
	Keywords     []string             `json:"keywords"`

	// 配置方式（table 或 sql）
	ConfigType string `json:"config_type" binding:"required,oneof=table sql analytical"`

	// Source Engine 与 Federated Query Runtime 显式互斥或组合，具体约束由 config_type 决定。
	EngineID        *uint `json:"engine_id"`
	RuntimeEngineID *uint `json:"runtime_engine_id"`

	// 表配置字段由 data_config.locator 服务端派生，仅作为执行快照返回。
	SchemaName string `json:"schema_name"`
	TableName  string `json:"table_name"`

	// SQL配置字段（config_type='sql'时需要）
	SqlQuery string `json:"sql_query"`
	// SQL 中使用 :name 引用的强类型标量参数。
	NamedParameters []QueryServiceNamedParameter `json:"named_parameters"`

	// 数据配置。table 模式必须提供带 item_id 的 locator；原生单表可保存 protection_choices 字段身份引用。
	DataConfig map[string]interface{} `json:"data_config"`

	// SQL 模式检测得到的输出契约；快照时间和 hash 由 Service 生成。
	OutputContract *QueryServiceOutputContract `json:"output_contract,omitempty"`

	// 协议配置（可选，使用默认值）
	Protocols map[string]interface{} `json:"protocols"`

	// 访问控制
	PublicAccess bool `json:"public_access"`
	MaxFeatures  int  `json:"max_features" binding:"omitempty,gte=1,lte=10000"`
}

// UpdateQueryServiceRequest 更新查询服务请求
type UpdateQueryServiceRequest struct {
	Version     int64    `json:"version" binding:"required,gt=0"`
	Title       *string  `json:"title,omitempty"`
	Description *string  `json:"description,omitempty"`
	Keywords    []string `json:"keywords"`
	// 仅修改已发布 SQL 可选参数的默认值，不更改参数声明 | Defaults of published optional SQL parameters only.
	NamedParameterDefaults map[string]interface{} `json:"named_parameter_defaults,omitempty"`

	// 数据配置更新
	DataConfig map[string]interface{} `json:"data_config,omitempty"`

	// 协议配置更新
	Protocols map[string]interface{} `json:"protocols,omitempty"`

	// 访问控制更新
	PublicAccess *bool `json:"public_access,omitempty"`
	MaxFeatures  *int  `json:"max_features,omitempty" binding:"omitempty,gte=1,lte=10000"`

	// 状态更新
	Status *string `json:"status,omitempty" binding:"omitempty,oneof=active inactive error"`
}

// QueryServiceDTO 查询服务 DTO
type QueryServiceDTO struct {
	Draft          *QueryDraftView `json:"draft,omitempty"`
	SourceRevision string          `json:"source_revision,omitempty"`
	CanManage      bool            `json:"can_manage"`
	Version        int64           `json:"version"`
	ServiceVersion string          `json:"service_version"`
	ID             uint            `json:"id"`

	TenantID    uint     `json:"tenant_id"`
	ServiceName string   `json:"service_name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Keywords    []string `json:"keywords"`

	ConfigType      string `json:"config_type"`
	EngineID        *uint  `json:"engine_id"`
	RuntimeEngineID *uint  `json:"runtime_engine_id"`

	// 表配置
	SchemaName string `json:"schema_name,omitempty"`
	TableName  string `json:"table_name,omitempty"`

	// SQL配置
	SqlQuery        string                       `json:"sql_query,omitempty"`
	NamedParameters []QueryServiceNamedParameter `json:"named_parameters"`
	OutputContract  *QueryServiceOutputContract  `json:"output_contract,omitempty"`
	StableKey       []string                     `json:"stable_key"`

	// 配置
	DataConfig map[string]interface{} `json:"data_config"`
	Protocols  map[string]interface{} `json:"protocols"`

	// 访问控制
	PublicAccess bool `json:"public_access"`
	MaxFeatures  int  `json:"max_features"`

	// 状态
	Status       string `json:"status"`
	ErrorMessage string `json:"error_message,omitempty"`

	// 服务端点
	Endpoints      map[string]string    `json:"endpoints"`
	ConsumerImpact *QueryConsumerImpact `json:"consumer_impact,omitempty"`

	// 审计
	OwnerMembershipID uint      `json:"-"`
	ServiceOwner      bool      `json:"service_owner"`
	CreatedBy         uint      `json:"created_by"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// QueryConsumerImpact summarizes the public contracts of each enabled query protocol.
type QueryConsumerImpact struct {
	ContractFingerprint             string                                `json:"contract_fingerprint"`
	ProtocolFingerprints            map[string]string                     `json:"protocol_fingerprints"`
	ProtocolCapabilities            map[string]ConsumerProtocolCapability `json:"protocol_capabilities"`
	RestEnabled                     bool                                  `json:"rest_enabled"`
	OGCFeaturesEnabled              bool                                  `json:"ogc_features_enabled"`
	AddressStable                   bool                                  `json:"address_stable"`
	TitleChangeAffectsConsumers     bool                                  `json:"title_change_affects_consumers"`
	OfflineTemporarilyUnavailable   bool                                  `json:"offline_temporarily_unavailable"`
	SourceGrantRevocationStopsQuery bool                                  `json:"source_grant_revocation_stops_query"`
}

func (q *QueryService) MetricPlan() *MetricSourceSnapshot {
	if q == nil || q.ConfigType != "analytical" {
		return nil
	}
	snapshot := q.SourceSnapshot()
	if snapshot == nil {
		return nil
	}
	return snapshot.MetricSource
}
func (q *QueryService) GetNamedParameters() []QueryServiceNamedParameter {
	if q.ConfigType != "analytical" {
		return append([]QueryServiceNamedParameter(nil), q.NamedParameters...)
	}
	source := q.MetricPlan()
	if source == nil {
		return nil
	}
	var result []QueryServiceNamedParameter
	for _, p := range source.Parameters() {
		result = append(result, QueryServiceNamedParameter{Name: p.Name, Type: p.Type, Required: p.Required, Options: p.Options, Presentation: p.Presentation})
	}
	return result
}

// QueryServiceVersionRequest is used by delete and snapshot refresh commands.
type QueryServiceVersionRequest struct {
	Version int64 `json:"version" binding:"required,gt=0"`
}
