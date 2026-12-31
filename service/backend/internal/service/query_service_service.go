package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	engineselection "github.com/addp/common/engine/selection"
	"github.com/addp/common/infra/database/dbtypes"

	commonquery "github.com/addp/common/query"
	"github.com/addp/common/resourcetree"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"github.com/google/uuid"
)

type QueryServiceService struct {
	roleProtection *QueryExecutorService
	modelClient    *client.ModelClient
	repo           *repository.QueryServiceRepository
	systemClient   *client.SystemClient
	metaClient     *client.MetaClient
	baseURL        string // 服务的基础URL（用于构建端点）
}

type tableResourceRef struct {
	Locator    string
	EngineID   uint
	SchemaName string
	TableName  string
	ItemID     uint
}

func NewQueryServiceService(repo *repository.QueryServiceRepository, systemClient *client.SystemClient, metaClient *client.MetaClient, baseURL string) *QueryServiceService {
	return &QueryServiceService{
		repo:         repo,
		systemClient: systemClient,
		metaClient:   metaClient,
		baseURL:      baseURL,
	}
}

func (s *QueryServiceService) SetRoleProtection(executor *QueryExecutorService) {
	s.roleProtection = executor
}

func (s *QueryServiceService) SetModelClient(c *client.ModelClient) { s.modelClient = c }

func (s *QueryServiceService) ReissueSource(ctx context.Context, id, tenantID uint, version int64) (*models.QueryServiceDTO, error) {
	if tenantID == 0 || version <= 0 || s.roleProtection == nil || s.roleProtection.systemService == nil {
		return nil, ErrSourceUnavailable
	}
	user, ok := ctx.Value(queryProtectionUserKey{}).(queryProtectionUser)
	if !ok || user.bearer == "" {
		return nil, ErrSourceDenied
	}
	item, err := s.repo.UpdateVersioned(ctx, id, tenantID, version, func(item *models.QueryService) error {
		if item.SourceRevision == "" || !item.IsTableMode() {
			return ErrSourceDenied
		}
		source, err := querySource(item)
		if err != nil {
			return err
		}
		source.Revision = uuid.NewString()
		if err := s.roleProtection.systemService.WithTenantID(tenantID).IssueServiceSource(ctx, source, user.bearer); err != nil {
			return sourceError(err)
		}
		item.SourceRevision = source.Revision
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.convertToDTO(item), nil
}

// CreateService 创建新的查询服务
func (s *QueryServiceService) CreateService(ctx context.Context, req *models.CreateQueryServiceRequest, tenantID uint, createdBy uint) (*models.QueryServiceDTO, error) {
	metricSnapshot, metricErr := s.resolveMetricSource(ctx, req, tenantID)
	if metricErr != nil {
		return nil, metricErr
	}
	// 1. 验证配置类型
	if req.ConfigType != "table" && req.ConfigType != "sql" && req.ConfigType != "analytical" {
		return nil, errors.New("invalid config_type: must be 'table', 'sql' or 'analytical'")
	}

	var tableRef *tableResourceRef
	var err error

	// 2. Table模式的特殊验证
	if req.ConfigType == "table" {
		if req.SqlQuery != "" {
			return nil, errors.New("sql_query should not be provided in table mode")
		}
		if len(req.NamedParameters) > 0 {
			return nil, errors.New("named_parameters should not be provided in table mode")
		}
		tableRef, err = tableResourceRefFromRequest(req)
		if err != nil {
			return nil, err
		}
	}

	// 3. SQL模式的特殊验证
	if req.ConfigType == "sql" {
		if req.SqlQuery == "" {
			return nil, errors.New("sql_query is required for sql mode")
		}
		if err := commonquery.RequireReadOnly(req.SqlQuery); err != nil {
			return nil, fmt.Errorf("sql_query must be read-only: %w", err)
		}
		req.NamedParameters, err = validateQueryServiceNamedParameters(req.ConfigType, req.SqlQuery, req.NamedParameters)
		if err != nil {
			return nil, err
		}
		if req.OutputContract == nil || req.OutputContract.Table == nil || len(req.OutputContract.Table.Fields) == 0 {
			return nil, errors.New("sql mode requires a detected output_contract")
		}
		if req.SchemaName != "" || req.TableName != "" {
			return nil, errors.New("schema_name and table_name should not be provided in sql mode")
		}
		if req.RuntimeEngineID != nil && *req.RuntimeEngineID > 0 {
			if req.EngineID != nil {
				return nil, errors.New("federated sql mode must not provide engine_id")
			}
		} else if req.EngineID == nil || *req.EngineID == 0 {
			return nil, errors.New("sql mode requires engine_id or runtime_engine_id")
		} else if err := s.validateDirectSQLQueryEngine(ctx, tenantID, *req.EngineID); err != nil {
			return nil, err
		}
	}

	// 4. 检查服务名称是否唯一
	unique, err := s.repo.CheckServiceNameUnique(req.ServiceName, tenantID, nil)
	if err != nil {
		return nil, fmt.Errorf("check service name failed: %w", err)
	}
	if !unique {
		return nil, errors.New("service name already exists")
	}

	// 5. 构建仅包含用户配置的 data_config；依赖事实由 Service 生成。
	dataConfig, err := queryServiceUserDataConfig(req.DataConfig, req.ConfigType)
	if err != nil {
		return nil, err
	}

	// 6. 构建并冻结依赖快照。
	sourceGrant := false
	var snapshot *models.QueryServiceDependencySnapshot
	if req.ConfigType == "table" {
		engineID := tableRef.EngineID
		req.EngineID = &engineID
		req.SchemaName = tableRef.SchemaName
		req.TableName = tableRef.TableName
		dataConfig["locator"] = tableRef.Locator
		if s.metaClient == nil {
			return nil, errors.New("meta client is required for table mode")
		}
		item, err := s.metaClient.WithTenantID(tenantID).GetItemByID(ctx, tableRef.ItemID)
		if err != nil {
			return nil, fmt.Errorf("get meta item %d failed: %w", tableRef.ItemID, err)
		}
		if item == nil || item.ID != tableRef.ItemID || item.EngineID != tableRef.EngineID {
			return nil, errors.New("meta item identity does not match data_config.locator")
		}
		if s.systemClient == nil {
			return nil, ErrSourceUnavailable
		}
		engine, err := s.systemClient.GetEngineForTenant(ctx, tenantID, tableRef.EngineID)
		if err != nil || engine == nil || engine.ID != tableRef.EngineID || engine.EngineType == "" {
			return nil, ErrSourceUnavailable
		}
		if plugin.SupportsServiceTableSourceGrant(engine.EngineType) {
			if item.TenantID != tenantID || item.ItemType != "table" || item.Name != req.TableName || item.FullName != req.SchemaName+"."+req.TableName {
				return nil, ErrSourceDenied
			}
			sourceGrant = true
		}
		snapshot, err = buildTableDependencySnapshot(item, time.Now())
		if err != nil {
			return nil, fmt.Errorf("build table dependency snapshot failed: %w", err)
		}
		snapshot.SourceEngineType = engine.EngineType
	} else if req.ConfigType == "analytical" {
		snapshot = &models.QueryServiceDependencySnapshot{CapturedAt: time.Now(), MetricSource: metricSnapshot}
	} else {
		snapshot = buildSQLDependencySnapshot(req.SqlQuery, req.OutputContract, time.Now())
		if req.RuntimeEngineID != nil && *req.RuntimeEngineID > 0 {
			if err := s.validateFederatedRuntime(ctx, tenantID, *req.RuntimeEngineID, ""); err != nil {
				return nil, err
			}
			sourceEngineIDs, objectTables, err := s.captureFederatedDependencies(ctx, tenantID, *req.RuntimeEngineID, req.SqlQuery)
			if err != nil {
				return nil, err
			}
			snapshot.FederatedSourceEngineIDs = sourceEngineIDs
			snapshot.FederatedObjectTables = objectTables
			snapshot.DependencyHash = queryServiceDependencyHash(snapshot)
		}
	}
	if req.ConfigType != "analytical" {
		stableKey, err := publishedStableKey(req.ConfigType, dataConfig, snapshot)
		if err != nil {
			return nil, err
		}
		if err := validateQueryFieldPolicy(dataConfig, snapshot.Table); err != nil {
			return nil, err
		}
		if _, explicit := dataConfig["allowed_fields"]; !explicit {
			dataConfig["allowed_fields"] = snapshot.Table.FieldNames()
		}
		dataConfig["stable_key"] = stableKey
	}
	snapshot.DependencyHash = queryServiceDependencyHash(snapshot)
	if req.ConfigType == "table" {
		if snapshot != nil && snapshot.ObjectTable != nil {
			if req.RuntimeEngineID == nil || *req.RuntimeEngineID == 0 {
				return nil, errors.New("object table service requires runtime_engine_id")
			}
			if err := s.validateFederatedRuntime(ctx, tenantID, *req.RuntimeEngineID, snapshot.ObjectTable.Format); err != nil {
				return nil, err
			}
			snapshot.FederatedSourceEngineIDs = []uint{tableRef.EngineID}
			snapshot.DependencyHash = queryServiceDependencyHash(snapshot)
		} else if req.RuntimeEngineID != nil {
			return nil, errors.New("relational table service must not provide runtime_engine_id")
		}
	}
	dataConfig[models.QueryServiceSourceSnapshotKey] = queryServiceSnapshotPayload(snapshot)

	// 7. 构建协议配置
	hasGeometry := snapshot != nil && snapshot.Spatial != nil && snapshot.Spatial.PrimaryGeometryName() != ""
	protocols := s.buildProtocolsConfig(req.Protocols, hasGeometry)

	// 8. 设置默认值
	maxFeatures := req.MaxFeatures
	if maxFeatures == 0 {
		maxFeatures = 1000
	}

	// 9. 创建服务模型
	service := &models.QueryService{
		TenantID:    tenantID,
		ServiceName: req.ServiceName,
		Title:       req.Title,
		Description: req.Description,
		Keywords:    dbtypes.StringArray(req.Keywords),

		ConfigType:      req.ConfigType,
		EngineID:        req.EngineID,
		RuntimeEngineID: req.RuntimeEngineID,

		SchemaName:      req.SchemaName,
		TargetTable:     req.TableName,
		SqlQuery:        req.SqlQuery,
		NamedParameters: append([]models.QueryServiceNamedParameter{}, req.NamedParameters...),

		DataConfig: dataConfig,
		Protocols:  protocols,

		PublicAccess: req.PublicAccess,
		MaxFeatures:  maxFeatures,

		Status:    "active",
		CreatedBy: createdBy,
	}
	if err := ValidateQueryPublicationContract(service); err != nil {
		return nil, err
	}
	if service.IsRESTAPIEnabled() {
		if err := ValidateQueryConsumerContract(service); err != nil {
			return nil, err
		}
	}
	if service.IsOGCFeaturesEnabled() {
		if err := ValidateOGCConsumerContract(service); err != nil {
			return nil, err
		}
	}

	if err := s.validateProtectionChoices(ctx, service); err != nil {
		return nil, err
	}

	// 10. 保存到数据库
	if sourceGrant {
		err = s.repo.CreatePublication(ctx, service, func() error { return s.bindQuerySource(ctx, service, "") })
	} else {
		err = s.repo.Create(service)
	}
	if err != nil {
		return nil, fmt.Errorf("create service failed: %w", err)
	}
	if err := s.recordLineagePublication(context.Background(), service); err != nil {
		if cleanupErr := s.repo.Delete(ctx, service.ID, service.TenantID, service.Version); cleanupErr != nil {
			return nil, fmt.Errorf("record service lineage publication failed: %v; remove failed service %d: %w", err, service.ID, cleanupErr)
		}
		return nil, fmt.Errorf("record service lineage publication failed: %w", err)
	}

	// 11. 重新加载服务（获取完整数据）
	service, err = s.repo.GetByIDAndTenant(service.ID, tenantID)
	if err != nil {
		return nil, fmt.Errorf("get created service failed: %w", err)
	}

	return s.convertToDTO(service), nil
}

func (s *QueryServiceService) validateDirectSQLQueryEngine(ctx context.Context, tenantID, engineID uint) error {
	if s.systemClient == nil || engineID == 0 {
		return errors.New("System client and engine_id are required")
	}
	engine, err := s.systemClient.GetEngineForTenant(ctx, tenantID, engineID)
	if err != nil {
		return fmt.Errorf("get SQL query engine %d failed: %w", engineID, err)
	}
	if !engineselection.IsAvailableForComputeEntrypoint(engine, "query") {
		return fmt.Errorf("SQL query engine %d is not currently available", engineID)
	}
	enginePlugin, err := plugin.Get(engine.EngineType)
	if err != nil {
		return err
	}
	provider, ok := enginePlugin.(plugin.SQLQueryRuntimeProvider)
	if !ok || !containsQueryLanguage(provider.QueryLanguages(), "sql") {
		return fmt.Errorf("engine %d does not support SQL query runtime", engineID)
	}
	return nil
}

func (s *QueryServiceService) validateFederatedRuntime(ctx context.Context, tenantID, engineID uint, objectFormat string) error {
	if s.systemClient == nil || engineID == 0 {
		return errors.New("System client and runtime_engine_id are required")
	}
	engine, err := s.systemClient.GetEngineForTenant(ctx, tenantID, engineID)
	if err != nil {
		return fmt.Errorf("get federated query runtime %d failed: %w", engineID, err)
	}
	enginePlugin, err := plugin.Get(engine.EngineType)
	if err != nil {
		return err
	}
	if _, ok := enginePlugin.(plugin.FederatedQueryRuntimeProvider); !ok {
		return fmt.Errorf("engine %d does not support federated query runtime", engineID)
	}
	if !engineselection.IsAvailableForComputeEntrypoint(engine, "query") {
		return fmt.Errorf("federated query runtime %d is not currently available", engineID)
	}
	if objectFormat != "" && !supportsFederatedObjectFormat(enginePlugin.Capabilities(), objectFormat) {
		return fmt.Errorf("federated query runtime %d does not support object format %s", engineID, objectFormat)
	}
	return nil
}

func supportsFederatedObjectFormat(capabilities plugin.EngineCapabilities, objectFormat string) bool {
	if capabilities.Compute == nil || capabilities.Compute.Query == nil || capabilities.Compute.Query.Federation == nil {
		return false
	}
	for _, supported := range capabilities.Compute.Query.Federation.ObjectFormats {
		if supported == objectFormat {
			return true
		}
	}
	return false
}

func (s *QueryServiceService) captureFederatedDependencies(
	ctx context.Context,
	tenantID, runtimeEngineID uint,
	sql string,
) ([]uint, map[string]map[string]string, error) {
	if s.systemClient == nil {
		return nil, nil, errors.New("system client is required for federated SQL publication")
	}
	runtimeEngine, err := s.systemClient.GetEngineForTenant(ctx, tenantID, runtimeEngineID)
	if err != nil {
		return nil, nil, fmt.Errorf("get federated query runtime failed: %w", err)
	}
	enginePlugin, err := plugin.Get(runtimeEngine.EngineType)
	if err != nil {
		return nil, nil, err
	}
	provider, ok := enginePlugin.(plugin.FederatedQueryRuntimeProvider)
	if !ok {
		return nil, nil, fmt.Errorf("engine %d is not a federated query runtime", runtimeEngineID)
	}
	engines, err := s.systemClient.ListEngines("", tenantID)
	if err != nil {
		return nil, nil, fmt.Errorf("list federated engines failed: %w", err)
	}
	candidates := make([]plugin.FederatedQuerySource, 0, len(engines))
	for _, engine := range engines {
		candidates = append(candidates, plugin.FederatedQuerySource{
			ID: engine.ID, Name: engine.Name, EngineType: engine.EngineType, LifecycleState: engine.LifecycleState,
		})
	}
	referencedIDs := provider.ResolveSourceEngineIDs(sql, candidates)
	if len(referencedIDs) == 0 {
		return nil, nil, errors.New("federated SQL must reference at least one active supported source engine")
	}
	referenced := make(map[uint]struct{}, len(referencedIDs))
	for _, id := range referencedIDs {
		referenced[id] = struct{}{}
	}
	result := make(map[string]map[string]string)
	objectReferences := provider.ResolveObjectTableReferences(sql, candidates)
	for _, engine := range engines {
		if _, ok := referenced[engine.ID]; !ok || (engine.EngineType != "minio" && engine.EngineType != "s3") {
			continue
		}
		if s.metaClient == nil {
			return nil, nil, errors.New("meta client is required for object table publication")
		}
		items, itemErr := s.metaClient.WithTenantID(tenantID).ListEngineItems(ctx, engine.ID, "")
		if itemErr != nil {
			return nil, nil, fmt.Errorf("list object tables for engine %d failed: %w", engine.ID, itemErr)
		}
		engineAlias := sanitizeFederatedIdentifier(engine.Name)
		matchedReferences := 0
		for _, reference := range objectReferences {
			if reference.SourceName != engine.Name && reference.SourceName != engineAlias {
				continue
			}
			physicalPath := ""
			for _, item := range items {
				descriptor, descriptorOK := objectTableDescriptorFromMetaItem(item)
				if !descriptorOK || !supportsFederatedObjectFormat(enginePlugin.Capabilities(), descriptor.Format) ||
					!matchesFederatedObjectTable(reference.TableName, item.Name, item.FullName) {
					continue
				}
				physicalPath = descriptor.PhysicalPath
				break
			}
			if physicalPath == "" {
				return nil, nil, fmt.Errorf("object table %s.%s could not be resolved from the published Meta catalog", reference.SourceName, reference.TableName)
			}
			if result[reference.SourceName] == nil {
				result[reference.SourceName] = make(map[string]string)
			}
			result[reference.SourceName][reference.TableName] = physicalPath
			matchedReferences++
		}
		if matchedReferences == 0 {
			return nil, nil, fmt.Errorf("object source engine %s has no referenced table", engine.Name)
		}
	}
	return sortedEngineIDs(referencedIDs), result, nil
}

func matchesFederatedObjectTable(reference, itemName, itemFullName string) bool {
	for _, candidate := range []string{itemName, sanitizeFederatedIdentifier(itemName), itemFullName} {
		if candidate != "" && reference == candidate {
			return true
		}
	}
	if itemFullName != "" {
		for _, separator := range []string{".", "/"} {
			if strings.HasSuffix(itemFullName, separator+reference) {
				return true
			}
		}
	}
	return false
}

func sanitizeFederatedIdentifier(value string) string {
	var result strings.Builder
	for _, char := range value {
		if char == '_' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' {
			result.WriteRune(char)
		} else {
			result.WriteByte('_')
		}
	}
	value = result.String()
	if value == "" {
		return "engine"
	}
	if value[0] >= '0' && value[0] <= '9' {
		return "_" + value
	}
	return value
}

func tableResourceRefFromRequest(req *models.CreateQueryServiceRequest) (*tableResourceRef, error) {
	if req.DataConfig == nil {
		return nil, errors.New("data_config.locator is required for table mode")
	}
	locator, ok := req.DataConfig["locator"].(string)
	if !ok || locator == "" {
		return nil, errors.New("data_config.locator is required for table mode")
	}
	loc, err := resourcetree.ParseURI(locator)
	if err != nil {
		return nil, fmt.Errorf("invalid data_config.locator: %w", err)
	}
	if loc.Type != resourcetree.TypeTable {
		return nil, fmt.Errorf("data_config.locator must reference a table resource, got %s", loc.Type)
	}
	if loc.ItemID == nil || *loc.ItemID == 0 {
		return nil, errors.New("data_config.locator must include item_id for table mode")
	}
	if req.EngineID != nil && *req.EngineID != 0 && *req.EngineID != loc.EngineID {
		return nil, fmt.Errorf("engine_id %d does not match locator engine_id %d", *req.EngineID, loc.EngineID)
	}
	if len(loc.Path) < 2 {
		return nil, errors.New("data_config.locator path must include schema and table")
	}
	return &tableResourceRef{
		Locator:    locator,
		EngineID:   loc.EngineID,
		SchemaName: loc.Path[len(loc.Path)-2],
		TableName:  loc.Path[len(loc.Path)-1],
		ItemID:     *loc.ItemID,
	}, nil
}

func (s *QueryServiceService) buildProtocolsConfig(userProtocols map[string]interface{}, hasGeometry bool) models.JSONB {
	restFormats := []string{"json", "csv"}
	if hasGeometry {
		restFormats = append(restFormats, "geojson")
	}
	// 默认协议配置
	protocols := map[string]interface{}{
		"rest_api": map[string]interface{}{
			"enabled": true,
			"formats": restFormats,
		},
		"ogc_features": map[string]interface{}{
			"enabled": false,
			"version": "1.0",
		},
	}

	// 如果输出契约包含空间字段，自动启用 OGC Features。
	if hasGeometry {
		protocols["ogc_features"] = map[string]interface{}{
			"enabled": true,
			"version": "1.0",
		}
	}

	// 用户自定义的协议配置覆盖默认值
	if userProtocols != nil {
		for k, v := range userProtocols {
			protocols[k] = v
		}
	}
	if !hasGeometry {
		protocols["ogc_features"] = map[string]interface{}{
			"enabled": false,
			"version": "1.0",
		}
	}

	return protocols
}

func queryServiceUserDataConfig(input map[string]interface{}, configType string) (models.JSONB, error) {
	result := models.JSONB{}
	for key, value := range input {
		switch key {
		case models.QueryProtectionChoicesKey:
			choices, err := dataprotection.DecodeFieldRoleChoices(value)
			if err != nil {
				return nil, err
			}
			result[key] = choices
		case "allowed_fields", "default_fields", "filterable_fields":
			if key == "allowed_fields" && configType == "analytical" {
				return nil, errors.New("analytical fields are defined by the metric plan")
			}
			result[key] = value
		case "locator":
			if configType != "table" {
				return nil, errors.New("data_config.locator is only valid in table mode")
			}
			result[key] = value
		case "stable_key":
			if configType != "sql" {
				return nil, errors.New("data_config.stable_key is managed by Service in table mode")
			}
			stableKey, err := normalizeStableKey(value)
			if err != nil {
				return nil, err
			}
			result[key] = stableKey
		case models.QueryServiceSourceSnapshotKey, "geometry", "object_table":
			return nil, fmt.Errorf("data_config.%s is managed by Service and cannot be provided", key)
		default:
			return nil, fmt.Errorf("unsupported data_config field %s", key)
		}
	}
	return result, nil
}

func queryServiceMutableDataConfig(input map[string]interface{}, configType string) (models.JSONB, error) {
	result := models.JSONB{}
	for key, value := range input {
		switch key {
		case models.QueryProtectionChoicesKey:
			choices, err := dataprotection.DecodeFieldRoleChoices(value)
			if err != nil {
				return nil, err
			}
			result[key] = choices
		case "allowed_fields", "default_fields", "filterable_fields":
			if key == "allowed_fields" && configType == "analytical" {
				return nil, errors.New("analytical fields are defined by the metric plan")
			}
			result[key] = value
		case "locator", "stable_key", models.QueryServiceSourceSnapshotKey, "geometry", "object_table":
			return nil, fmt.Errorf("data_config.%s cannot be changed after publication", key)
		default:
			return nil, fmt.Errorf("unsupported data_config field %s", key)
		}
	}
	return result, nil
}

func publishedStableKey(configType string, dataConfig models.JSONB, snapshot *models.QueryServiceDependencySnapshot) ([]string, error) {
	if snapshot == nil {
		return nil, errors.New("query service output contract is missing")
	}
	if configType == "table" {
		if snapshot.Table == nil || len(snapshot.Table.PrimaryKey) == 0 {
			return nil, errors.New("table query service requires a non-empty primary key as stable_key")
		}
		return validateStableKey(snapshot.Table.PrimaryKey, snapshot.Table)
	}
	stableKey, err := normalizeStableKey(dataConfig["stable_key"])
	if err != nil {
		return nil, err
	}
	if snapshot.Table != nil && len(snapshot.Table.Fields) > 0 {
		validated, err := validateStableKeyFields(stableKey, snapshot.Table, false)
		if err != nil {
			return nil, err
		}
		stableFields := make(map[string]struct{}, len(validated))
		for _, name := range validated {
			stableFields[name] = struct{}{}
		}
		for index := range snapshot.Table.Fields {
			if _, stable := stableFields[snapshot.Table.Fields[index].Name]; stable {
				// SQL 模式的 stable_key 是发布者对非空唯一性的显式契约。
				snapshot.Table.Fields[index].Nullable = false
			}
		}
		return validated, nil
	}
	return stableKey, nil
}

func normalizeStableKey(value interface{}) ([]string, error) {
	var values []interface{}
	switch typed := value.(type) {
	case []interface{}:
		values = typed
	case []string:
		values = make([]interface{}, len(typed))
		for index := range typed {
			values[index] = typed[index]
		}
	default:
		return nil, errors.New("data_config.stable_key is required and must be an array")
	}
	if len(values) == 0 {
		return nil, errors.New("data_config.stable_key must not be empty")
	}
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		field, ok := value.(string)
		field = strings.TrimSpace(field)
		if !ok || field == "" {
			return nil, errors.New("data_config.stable_key contains an invalid field")
		}
		key := strings.ToLower(field)
		if _, exists := seen[key]; exists {
			return nil, errors.New("data_config.stable_key contains duplicate fields")
		}
		seen[key] = struct{}{}
		result = append(result, field)
	}
	return result, nil
}

func validateStableKey(stableKey []string, table *datatype.TableInfo) ([]string, error) {
	return validateStableKeyFields(stableKey, table, true)
}

func validateStableKeyFields(stableKey []string, table *datatype.TableInfo, requireNonNull bool) ([]string, error) {
	if len(stableKey) == 0 || table == nil {
		return nil, errors.New("query service stable_key is missing from output contract")
	}
	fields := make(map[string]datatype.FieldInfo, len(table.Fields))
	for _, field := range table.Fields {
		fields[field.Name] = field
	}
	for _, name := range stableKey {
		field, exists := fields[name]
		if !exists {
			return nil, fmt.Errorf("stable_key field %s is not present in output contract", name)
		}
		if !isStableOrderFieldType(field.Type) {
			return nil, fmt.Errorf("stable_key field %s must use a supported scalar type", name)
		}
		if requireNonNull && field.Nullable {
			return nil, fmt.Errorf("stable_key field %s must not be nullable", name)
		}
	}
	return append([]string(nil), stableKey...), nil
}

func validateQueryFieldPolicy(dataConfig models.JSONB, table *datatype.TableInfo) error {
	if table == nil {
		return errors.New("query service output contract is missing")
	}
	available := make(map[string]struct{}, len(table.Fields))
	for _, field := range table.Fields {
		available[field.Name] = struct{}{}
	}
	for _, key := range []string{"allowed_fields", "default_fields", "filterable_fields"} {
		value, exists := dataConfig[key]
		if !exists {
			continue
		}
		fields, err := normalizeQueryFieldList(value, key)
		if err != nil {
			return err
		}
		for _, field := range fields {
			if _, exists := available[field]; !exists {
				return fmt.Errorf("data_config.%s field %s is not present in output contract", key, field)
			}
		}
		if key == "allowed_fields" {
			if len(fields) == 0 {
				return errors.New("data_config.allowed_fields cannot be empty")
			}
			available = stringSet(fields)
		}
		dataConfig[key] = fields
	}
	return nil
}

func normalizeQueryFieldList(value interface{}, key string) ([]string, error) {
	var raw []interface{}
	switch typed := value.(type) {
	case []interface{}:
		raw = typed
	case []string:
		raw = make([]interface{}, len(typed))
		for index := range typed {
			raw[index] = typed[index]
		}
	default:
		return nil, fmt.Errorf("data_config.%s must be an array", key)
	}
	result := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		field, ok := item.(string)
		field = strings.TrimSpace(field)
		if !ok || field == "" {
			return nil, fmt.Errorf("data_config.%s contains an invalid field", key)
		}
		if _, duplicate := seen[field]; duplicate {
			return nil, fmt.Errorf("data_config.%s contains duplicate field %s", key, field)
		}
		seen[field] = struct{}{}
		result = append(result, field)
	}
	return result, nil
}

// GetService 获取服务详情
func (s *QueryServiceService) GetService(id, tenantID uint) (*models.QueryServiceDTO, error) {
	service, err := s.repo.GetByIDAndTenant(id, tenantID)
	if err != nil {
		return nil, fmt.Errorf("get service failed: %w", err)
	}

	return s.convertToDTO(service), nil
}

// GetServiceByName 根据名称获取服务
func (s *QueryServiceService) GetServiceByName(serviceName string, tenantID uint) (*models.QueryServiceDTO, error) {
	service, err := s.repo.GetByNameAndTenant(serviceName, tenantID)
	if err != nil {
		return nil, fmt.Errorf("get service failed: %w", err)
	}

	return s.convertToDTO(service), nil
}

// GetServiceModelByName 根据名称获取服务模型（用于查询执行）
func (s *QueryServiceService) GetServiceModelByName(serviceName string, tenantID uint) (*models.QueryService, error) {
	service, err := s.repo.GetByNameAndTenant(serviceName, tenantID)
	if err != nil {
		return nil, fmt.Errorf("get service failed: %w", err)
	}

	return service, nil
}

// GetServiceModelByNameOnly 仅根据名称获取服务模型（不过滤租户，用于公开服务查询）
func (s *QueryServiceService) GetServiceModelByNameOnly(serviceName string) (*models.QueryService, error) {
	service, err := s.repo.GetByName(serviceName)
	if err != nil {
		return nil, fmt.Errorf("get service failed: %w", err)
	}

	return service, nil
}

// ListServices 列出租户下的所有查询服务
func (s *QueryServiceService) ListServices(tenantID uint, offset int, limit int, filter models.QueryServiceListFilter) ([]models.QueryServiceDTO, int64, error) {
	services, total, err := s.repo.List(tenantID, offset, limit, filter)
	if err != nil {
		return nil, 0, fmt.Errorf("list services failed: %w", err)
	}

	dtos := make([]models.QueryServiceDTO, len(services))
	for i, svc := range services {
		if svc.AccessOnly {
			dtos[i] = models.QueryServiceDTO{ID: svc.ID, ServiceName: svc.ServiceName, Title: svc.Title, Status: svc.Status}
			continue
		}
		dtos[i] = *s.convertToDTO(&svc)
	}

	return dtos, total, nil
}

// onlyDeactivatesQueryService permits stopping a service without consuming its saved choices.
// Any accompanying business change must still qualify under the current protection policy.
func onlyDeactivatesQueryService(req *models.UpdateQueryServiceRequest) bool {
	return req != nil && req.Status != nil && *req.Status == "inactive" &&
		req.Title == nil && req.Description == nil && req.Keywords == nil &&
		req.NamedParameterDefaults == nil &&
		req.DataConfig == nil && req.Protocols == nil &&
		req.PublicAccess == nil && req.MaxFeatures == nil
}

// UpdateService 更新服务
func (s *QueryServiceService) UpdateService(ctx context.Context, id, tenantID uint, req *models.UpdateQueryServiceRequest) (*models.QueryServiceDTO, error) {
	if req == nil || req.Version <= 0 || tenantID == 0 {
		return nil, ErrInvalidStructuredQuery
	}
	if req.DataConfig != nil || req.Protocols != nil || req.MaxFeatures != nil || req.PublicAccess != nil || req.NamedParameterDefaults != nil {
		return nil, commonapi.ErrBadRequest
	}
	item, err := s.repo.UpdateVersioned(ctx, id, tenantID, req.Version, func(item *models.QueryService) error {
		var before client.ServiceSource
		if item.SourceRevision != "" && !onlyDeactivatesQueryService(req) {
			var err error
			before, err = querySource(item)
			if err != nil {
				return err
			}
		}
		if err := applyQueryChanges(item, req); err != nil {
			return err
		}
		if !onlyDeactivatesQueryService(req) {
			if err := s.validateProtectionChoices(ctx, item); err != nil {
				return err
			}
		}
		if item.Status == "active" {
			if err := ValidateQueryPublicationContract(item); err != nil {
				return fmt.Errorf("cannot activate query service: %w", err)
			}
			if item.IsRESTAPIEnabled() {
				if err := ValidateQueryConsumerContract(item); err != nil {
					return fmt.Errorf("cannot activate query service: %w", err)
				}
			}
			if item.IsOGCFeaturesEnabled() {
				if err := ValidateOGCConsumerContract(item); err != nil {
					return fmt.Errorf("cannot activate query service: %w", err)
				}
			}
		}
		if before.Revision != "" {
			return s.bindQuerySource(ctx, item, before.DefinitionHash)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.convertToDTO(item), nil
}

// DeleteService deletes only the exact tenant-owned version observed by the caller.
func (s *QueryServiceService) DeleteService(ctx context.Context, id, tenantID uint, version int64) error {
	return s.repo.Delete(ctx, id, tenantID, version)
}

// CheckSourceSnapshot 显式读取 Meta 当前事实并比较已发布快照。
func (s *QueryServiceService) CheckSourceSnapshot(ctx context.Context, id, tenantID uint) (*models.QueryServiceSnapshotDiff, error) {
	service, err := s.repo.GetByIDAndTenant(id, tenantID)
	if err != nil {
		return nil, fmt.Errorf("get service failed: %w", err)
	}
	published := service.SourceSnapshot()
	if service.IsSQLMode() {
		return &models.QueryServiceSnapshotDiff{
			ServiceID:               service.ID,
			Status:                  "not_applicable",
			PublishedDependencyHash: dependencyHashOf(published),
			PublishedSnapshot:       published,
		}, nil
	}
	current, err := s.currentTableDependencySnapshot(ctx, service, tenantID)
	if err != nil {
		return nil, err
	}
	return queryServiceSnapshotDiff(service.ID, published, current), nil
}

func (s *QueryServiceService) currentTableDependencySnapshot(ctx context.Context, service *models.QueryService, tenantID uint) (*models.QueryServiceDependencySnapshot, error) {
	if s.metaClient == nil {
		return nil, errors.New("meta client is required to check source snapshot")
	}
	published := service.SourceSnapshot()
	if published == nil || published.Source == nil || published.Source.ItemID == 0 {
		return nil, errors.New("query service source snapshot is missing Meta item identity")
	}
	item, err := s.metaClient.WithTenantID(tenantID).GetItemByID(ctx, published.Source.ItemID)
	if err != nil {
		return nil, fmt.Errorf("get current Meta item %d failed: %w", published.Source.ItemID, err)
	}
	if service.SourceRevision != "" && (item == nil || item.ID != published.Source.ItemID || item.TenantID != tenantID ||
		item.EngineID != service.GetEngineID() || item.ItemType != "table" || item.Name != service.TargetTable ||
		item.FullName != service.SchemaName+"."+service.TargetTable || item.Fingerprint != published.Source.ItemFingerprint) {
		return nil, ErrSourceDenied
	}
	current, err := buildTableDependencySnapshot(item, time.Now())
	if err != nil {
		return nil, fmt.Errorf("build current dependency snapshot failed: %w", err)
	}
	// Meta facts do not carry the engine catalog namespace. Preserve the
	// published engine type so a ClickHouse refresh keeps database/table paths
	// and never falls back to a PostgreSQL-style schema/table path.
	current.SourceEngineType = published.SourceEngineType
	current.DependencyHash = queryServiceDependencyHash(current)
	return current, nil
}

func dependencyHashOf(snapshot *models.QueryServiceDependencySnapshot) string {
	if snapshot == nil {
		return ""
	}
	return snapshot.DependencyHash
}

func (s *QueryServiceService) recordLineagePublication(ctx context.Context, service *models.QueryService) error {
	if s == nil || s.metaClient == nil || service == nil {
		return nil
	}
	snapshot := service.SourceSnapshot()
	if snapshot == nil || snapshot.Source == nil || snapshot.Source.ItemID == 0 {
		return nil
	}
	revision := snapshot.DependencyHash
	if strings.TrimSpace(revision) == "" {
		return nil
	}
	dependencies := []client.MetaLineageServiceDependency{}
	if service.Status == "active" {
		dependencies = append(dependencies, client.MetaLineageServiceDependency{SourceItemID: snapshot.Source.ItemID, DependencyKind: service.ConfigType, Granularity: "item"})
	}
	return s.metaClient.WithTenantID(service.TenantID).RecordServicePublication(ctx, client.MetaLineageServicePublication{
		ServiceID: service.ID, ServiceName: service.Title, ServiceUpdatedAt: service.UpdatedAt, PublishedRevision: revision, DependencyHash: snapshot.DependencyHash,
		Dependencies: dependencies,
	})
}

// convertToDTO 将服务模型转换为 DTO
func (s *QueryServiceService) convertToDTO(service *models.QueryService) *models.QueryServiceDTO {
	dto := &models.QueryServiceDTO{
		SourceRevision: service.SourceRevision,
		Version:        service.Version,
		ServiceVersion: QueryServiceVersion(service),
		ID:             service.ID,

		TenantID:    service.TenantID,
		ServiceName: service.ServiceName,
		Title:       service.Title,
		Description: service.Description,
		Keywords:    []string(service.Keywords),

		ConfigType:      service.ConfigType,
		EngineID:        service.EngineID,
		RuntimeEngineID: service.RuntimeEngineID,

		DataConfig: service.DataConfig,
		Protocols:  service.Protocols,

		PublicAccess: service.PublicAccess,
		MaxFeatures:  service.MaxFeatures,

		Status:       service.Status,
		ErrorMessage: service.ErrorMessage,

		CreatedBy:         service.CreatedBy,
		OwnerMembershipID: service.OwnerMembershipID,
		CanManage:         true,
		CreatedAt:         service.CreatedAt,
		UpdatedAt:         service.UpdatedAt,
	}
	dto.NamedParameters = append([]models.QueryServiceNamedParameter{}, service.GetNamedParameters()...)
	dto.OutputContract = &models.QueryServiceOutputContract{Table: service.GetTableInfo()}
	if snapshot := service.SourceSnapshot(); snapshot != nil {
		dto.OutputContract.Spatial = snapshot.Spatial.Clone()
	}
	dto.StableKey = service.GetStableKey()
	if service.ConfigType == "analytical" {
		id := service.GetEngineID()
		dto.EngineID = &id
	}

	// 根据配置类型设置相应字段
	if service.IsTableMode() {
		dto.SchemaName = service.SchemaName
		dto.TableName = service.TargetTable
	} else {
		dto.SqlQuery = service.SqlQuery
	}

	// 构建服务端点
	dto.Endpoints = s.buildEndpoints(service)
	if service.Status == "active" && (service.IsRESTAPIEnabled() || service.IsOGCFeaturesEnabled()) {
		if descriptor, err := BuildQueryConsumerDescriptor(service, false); err == nil {
			dto.ConsumerImpact = &models.QueryConsumerImpact{
				ContractFingerprint:             descriptor.ContractFingerprint,
				ProtocolFingerprints:            descriptor.ProtocolFingerprints,
				ProtocolCapabilities:            descriptor.ProtocolCapabilities,
				RestEnabled:                     service.IsRESTAPIEnabled(),
				OGCFeaturesEnabled:              service.IsOGCFeaturesEnabled(),
				AddressStable:                   true,
				TitleChangeAffectsConsumers:     false,
				OfflineTemporarilyUnavailable:   true,
				SourceGrantRevocationStopsQuery: true,
			}
		}
	}

	return dto
}

// buildEndpoints 构建服务端点URL
func (s *QueryServiceService) buildEndpoints(service *models.QueryService) map[string]string {
	endpoints := make(map[string]string)

	// REST API 端点
	if service.IsRESTAPIEnabled() {
		endpoints["rest_api"] = fmt.Sprintf("%s/api/query/%s/query", s.baseURL, service.ServiceName)
	}

	// OGC Features 端点
	if service.IsOGCFeaturesEnabled() {
		endpoints["ogc_features"] = fmt.Sprintf("%s/ogc/features/%s", s.baseURL, service.ServiceName)
		endpoints["ogc_features_collections"] = fmt.Sprintf("%s/ogc/features/%s/collections", s.baseURL, service.ServiceName)
	}

	return endpoints
}

func applyQueryChanges(item *models.QueryService, req *models.UpdateQueryServiceRequest) error {
	if req.NamedParameterDefaults != nil {
		definitions, err := queryServiceUpdatedParameterDefaults(item, req.NamedParameterDefaults)
		if err != nil {
			return err
		}
		item.NamedParameters = definitions
	}
	if req.Title != nil {
		item.Title = *req.Title
	}
	if req.Description != nil {
		item.Description = *req.Description
	}
	if req.Keywords != nil {
		item.Keywords = dbtypes.StringArray(req.Keywords)
	}
	if req.DataConfig != nil {
		mutableConfig, err := queryServiceMutableDataConfig(req.DataConfig, item.ConfigType)
		if err != nil {
			return err
		}
		if item.DataConfig == nil {
			item.DataConfig = models.JSONB{}
		}

		for k, v := range mutableConfig {
			item.DataConfig[k] = v
		}
		if err := validateQueryFieldPolicy(item.DataConfig, item.GetTableInfo()); err != nil {
			return err
		}
	}
	if (req.Protocols != nil || req.DataConfig != nil) && !item.HasGeometry() && item.Protocols != nil {
		item.Protocols["ogc_features"] = map[string]interface{}{"enabled": false, "version": "1.0"}
	}
	if req.PublicAccess != nil {
		item.PublicAccess = *req.PublicAccess
	}
	if req.MaxFeatures != nil {
		item.MaxFeatures = *req.MaxFeatures
	}
	if req.Status != nil {
		item.Status = *req.Status
	}
	return nil
}

func (s *QueryServiceService) refreshCandidate(ctx context.Context, service *models.QueryService, tenantID uint) error {
	if !service.IsTableMode() {
		return errors.New("SQL mode uses an output contract snapshot and has no single Meta item to refresh")
	}
	current, err := s.currentTableDependencySnapshot(ctx, service, tenantID)
	if err != nil {
		return err
	}
	stableKey, err := publishedStableKey("table", service.DataConfig, current)
	if err != nil {
		return fmt.Errorf("refresh stable key failed: %w", err)
	}
	dataConfig := service.DataConfig
	if dataConfig == nil {
		dataConfig = models.JSONB{}
	}
	dataConfig["allowed_fields"] = service.GetAllowedFields()
	if err := validateQueryFieldPolicy(dataConfig, current.Table); err != nil {
		return err
	}
	dataConfig["stable_key"] = stableKey
	dataConfig[models.QueryServiceSourceSnapshotKey] = queryServiceSnapshotPayload(current)

	service.DataConfig = dataConfig
	if !service.HasGeometry() {
		protocols := service.Protocols
		if protocols == nil {
			protocols = models.JSONB{}
		}
		if ogc, ok := protocols["ogc_features"].(map[string]interface{}); ok {
			ogc["enabled"] = false
			protocols["ogc_features"] = ogc
		}
		service.Protocols = protocols
	}
	return nil
}
