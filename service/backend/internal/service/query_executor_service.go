package service

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/protection"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// QueryExecutorService 执行已发布查询服务的结构化查询计划。
type QueryExecutorService struct {
	modelClient    *client.ModelClient
	systemClient   *client.SystemClient
	systemService  *client.SystemServiceClient
	tokenCodec     *queryTokenCodec
	protectionGate interface {
		BeginPreparedQuery(context.Context, uint, plugin.EnginePlugin, plugin.PreparedQuery, *dataprotection.QueryRoleSelection, ...string) (*protection.PreparedQueryProtection, func(), error)
		BeginUnresolvedRead(context.Context, uint) (func(), error)
	}
}

func (s *QueryExecutorService) SetProtectionGate(gate interface {
	BeginPreparedQuery(context.Context, uint, plugin.EnginePlugin, plugin.PreparedQuery, *dataprotection.QueryRoleSelection, ...string) (*protection.PreparedQueryProtection, func(), error)
	BeginUnresolvedRead(context.Context, uint) (func(), error)
}) {
	s.protectionGate = gate
}

func NewQueryExecutorService(
	systemClient *client.SystemClient,
	systemService *client.SystemServiceClient,
	encryptionKey []byte,
) *QueryExecutorService {
	return &QueryExecutorService{
		systemClient: systemClient, systemService: systemService,
		tokenCodec: newQueryTokenCodec(encryptionKey),
	}
}

func (s *QueryExecutorService) SetModelClient(c *client.ModelClient) { s.modelClient = c }

// ExecuteQuery 执行 REST 查询服务请求。
func (s *QueryExecutorService) ExecuteQuery(
	ctx context.Context,
	queryService *models.QueryService,
	request *models.QueryExecutionRequest,
) (*models.QueryExecutionResult, error) {
	return s.execute(ctx, queryService, request, queryProtocolREST)
}

// ExecuteOGCQuery 执行 OGC API Features 适配后的结构化请求。
func (s *QueryExecutorService) ExecuteOGCQuery(
	ctx context.Context,
	queryService *models.QueryService,
	request *models.QueryExecutionRequest,
) (*models.QueryExecutionResult, error) {
	return s.execute(ctx, queryService, request, queryProtocolOGC)
}

func (s *QueryExecutorService) execute(
	ctx context.Context,
	queryService *models.QueryService,
	request *models.QueryExecutionRequest,
	protocol queryProtocol,
) (*models.QueryExecutionResult, error) {
	if queryService == nil || request == nil {
		return nil, fmt.Errorf("%w: query service request is incomplete", ErrInvalidStructuredQuery)
	}
	if request.RequireUntransformed {
		if protocol != queryProtocolREST || len(request.Select) == 0 || request.Page.Limit < 1 || request.Page.Limit > 2 ||
			request.Page.Cursor != "" || (request.Format != "" && request.Format != "json") ||
			request.ExpectedServiceID == 0 || request.ExpectedServiceVersion == "" {
			return nil, ErrInvalidStructuredQuery
		}
		version := QueryServiceVersion(queryService)
		snapshot := queryService.SourceSnapshot()
		if queryService.PublicAccess || queryService.UsesFederatedQueryRuntime() || queryService.ConfigType != "sql" ||
			snapshot == nil || snapshot.VerificationStatus != "verified" ||
			request.ExpectedServiceID != queryService.ID || request.ExpectedServiceVersion != version {
			return unknownQueryFacts(version, request.Page.Limit), nil
		}
	} else if request.ExpectedServiceID != 0 || request.ExpectedServiceVersion != "" {
		return nil, ErrInvalidStructuredQuery
	}
	if err := s.checkQuerySource(ctx, queryService); err != nil {
		return nil, err
	}
	if err := s.validateMetricSource(ctx, queryService, request.Parameters); err != nil {
		return nil, err
	}
	if queryService.UsesFederatedQueryRuntime() {
		if _, err := s.serviceRoleSelection(ctx, queryService); err != nil {
			return nil, err
		}
		return s.executeFederatedQuery(ctx, queryService, request, protocol)
	}
	result, err := s.executeDirectQuery(ctx, queryService, request, protocol)
	if err != nil {
		return nil, err
	}
	if err := s.checkQuerySource(ctx, queryService); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *QueryExecutorService) executeDirectQuery(
	ctx context.Context,
	queryService *models.QueryService,
	request *models.QueryExecutionRequest,
	protocol queryProtocol,
) (*models.QueryExecutionResult, error) {
	engine, err := s.systemClient.GetEngineForTenant(ctx, queryService.TenantID, queryService.GetEngineID())
	if err != nil {
		return nil, fmt.Errorf("failed to get engine: %w", err)
	}
	if request.RequireUntransformed && engine.EngineType != "postgresql" {
		return unknownQueryFacts(QueryServiceVersion(queryService), request.Page.Limit), nil
	}
	var execution *compiledQueryPlan
	var query plugin.QueryRequest
	var baseSQL string
	if queryService.ConfigType == "analytical" {
		execution, query, err = compileAnalyticalQuery(queryService, request, protocol, engine, s.tokenCodec)
	} else {
		baseSQL, err = directSourceSQL(queryService, engine.EngineType)
		if err != nil {
			return nil, err
		}
		var baseArgs []interface{}
		var resolvedParameters map[string]interface{}
		baseSQL, baseArgs, resolvedParameters, err = bindQueryServiceNamedParameters(queryService, engine.EngineType, baseSQL, request.Parameters)
		if err != nil {
			return nil, err
		}
		execution, err = compileQueryPlan(queryService, request, protocol, engine.EngineType, baseSQL, baseArgs, resolvedParameters, s.tokenCodec)
		if err == nil {
			query = plugin.QueryRequest{EngineID: engine.ID, Language: "sql", Query: execution.SQL, Options: plugin.QueryOptions{EngineID: engine.ID, EngineType: engine.EngineType, Limit: execution.Limit + 1, Timeout: 60 * time.Second, ReadOnly: true, Args: execution.Args, Spatial: queryService.HasGeometry()}}
		}
	}
	if err != nil {
		return nil, err
	}
	enginePlugin, err := plugin.Get(engine.EngineType)
	if err != nil {
		return nil, err
	}
	provider, ok := enginePlugin.(plugin.QueryRuntimeProvider)
	if !ok {
		return nil, fmt.Errorf("engine %d does not implement query runtime", engine.ID)
	}
	prepared, err := provider.PrepareQuery(ctx, plugin.ConnectionInfo(engine.ConnectionInfo), query)
	if err != nil {
		return nil, err
	}
	if s.protectionGate == nil {
		return nil, fmt.Errorf("Service 查询保护门禁未配置")
	}
	var roleSource *queryRoleSource
	choices, err := queryService.ProtectionChoices()
	if err != nil {
		return nil, err
	}
	if len(choices) > 0 || request.RequireUntransformed {
		if queryService.ConfigType == "sql" {
			roleSQL := ""
			if len(choices) > 0 {
				roleSQL = baseSQL
			}
			roleSource, err = sqlRoleSource(ctx, enginePlugin, prepared, queryService.GetEngineID(), roleSQL)
		} else {
			roleSource, err = tableRoleSource(queryService)
		}
		if err != nil && len(choices) > 0 {
			return nil, err
		}
	}
	selection, err := s.roleSelectionForSource(ctx, queryService, roleSource)
	if err != nil {
		return nil, err
	}
	// Effective ordering includes the stable key. finalizeResult seals both
	// token types from these original values before applying result protection.
	tokenFields := make([]string, len(execution.OrderBy))
	for index, order := range execution.OrderBy {
		tokenFields[index] = order.Field
	}
	protect, end, err := s.protectionGate.BeginPreparedQuery(ctx, queryService.TenantID, enginePlugin, prepared, selection, tokenFields...)
	if err != nil {
		return nil, err
	}
	defer end()
	result, err := prepared.Execute(ctx)
	if err != nil {
		return nil, fmt.Errorf("execute query plan: %w", err)
	}
	if selection != nil {
		if _, err := s.roleSelectionForSource(ctx, queryService, roleSource); err != nil {
			return nil, err
		}
	}
	delivered, err := s.finalizeResult(queryService, execution, result, protect.Apply)
	if err != nil || !request.RequireUntransformed {
		return delivered, err
	}
	for _, field := range execution.SelectedFields {
		if roleSource == nil || !roleSource.outputs[field] || slices.Contains(protect.DerivedFields, field) ||
			!slices.Contains(delivered.Fields, field) {
			return unknownQueryFacts(delivered.ServiceVersion, delivered.Page.Limit), nil
		}
		for _, row := range delivered.Data {
			if _, present := row[field]; !present {
				return unknownQueryFacts(delivered.ServiceVersion, delivered.Page.Limit), nil
			}
		}
	}
	delivered.FactStatus = models.QueryFactsVerified
	delivered.Page.NextCursor = ""
	return delivered, nil
}

func unknownQueryFacts(version string, limit int) *models.QueryExecutionResult {
	return &models.QueryExecutionResult{Data: []map[string]any{}, Page: models.QueryPageResult{Limit: limit},
		ServiceVersion: version, FactStatus: models.QueryFactsUnknown}
}

func directSourceSQL(queryService *models.QueryService, engineType string) (string, error) {
	if queryService.ConfigType == "sql" {
		query := strings.TrimSpace(queryService.SqlQuery)
		if query == "" {
			return "", fmt.Errorf("query service SQL is missing")
		}
		return query, nil
	}
	if queryService.ConfigType != "table" || strings.TrimSpace(queryService.TargetTable) == "" {
		return "", fmt.Errorf("query service table source is missing")
	}
	outputContract := queryService.GetTableInfo()
	if outputContract == nil || len(outputContract.Fields) == 0 {
		return "", fmt.Errorf("query service output contract is missing")
	}
	dialect, err := queryPlanDialect(engineType)
	if err != nil {
		return "", err
	}
	columns := make([]string, 0, len(outputContract.Fields))
	seen := make(map[string]struct{}, len(outputContract.Fields))
	needed := stringSet(append(queryService.GetAllowedFields(), queryService.GetStableKey()...))
	for _, field := range outputContract.Fields {
		if _, ok := needed[field.Name]; !ok {
			continue
		}
		name := strings.TrimSpace(field.Name)
		if name == "" {
			return "", fmt.Errorf("query service output contract contains an empty field")
		}
		if _, duplicate := seen[name]; duplicate {
			return "", fmt.Errorf("query service output contract contains duplicate field %s", name)
		}
		seen[name] = struct{}{}
		columns = append(columns, dialect.QuoteIdentifier(name))
	}
	table := dialect.QuoteIdentifier(queryService.TargetTable)
	if strings.TrimSpace(queryService.SchemaName) != "" {
		table = dialect.QuoteIdentifier(queryService.SchemaName) + "." + table
	}
	return "SELECT " + strings.Join(columns, ", ") + " FROM " + table, nil
}

func (s *QueryExecutorService) executeFederatedQuery(
	ctx context.Context,
	queryService *models.QueryService,
	request *models.QueryExecutionRequest,
	protocol queryProtocol,
) (*models.QueryExecutionResult, error) {
	snapshot := queryService.SourceSnapshot()
	if snapshot == nil || queryService.RuntimeEngineID == nil || *queryService.RuntimeEngineID == 0 || s.systemService == nil {
		return nil, fmt.Errorf("query service dependency snapshot is missing")
	}
	if snapshot.DependencyHash == "" || queryServiceDependencyHash(snapshot) != snapshot.DependencyHash {
		return nil, fmt.Errorf("query service dependency snapshot hash is invalid")
	}
	runtimeDescriptor, err := s.systemService.WithTenantID(queryService.TenantID).
		GetEngineRuntimeDescriptor(ctx, *queryService.RuntimeEngineID)
	if err != nil {
		return nil, fmt.Errorf("get federated query runtime: %w", err)
	}
	enginePlugin, err := plugin.Get(runtimeDescriptor.EngineType)
	if err != nil {
		return nil, err
	}
	provider, ok := enginePlugin.(plugin.FederatedQueryRuntimeProvider)
	if !ok {
		return nil, fmt.Errorf("engine %d does not implement federated query runtime", *queryService.RuntimeEngineID)
	}
	if s.protectionGate == nil {
		return nil, fmt.Errorf("Service 联邦查询保护门禁未配置")
	}
	end, err := s.protectionGate.BeginUnresolvedRead(ctx, queryService.TenantID)
	if err != nil {
		return nil, err
	}
	defer end()
	baseSQL, sourceEngineIDs, objectTables, err := s.federatedSourceSQL(ctx, queryService)
	if err != nil {
		return nil, err
	}
	if len(sourceEngineIDs) == 0 {
		return nil, fmt.Errorf("query service dependency snapshot has no source engine")
	}
	boundSQL, baseArgs, resolvedParameters, err := bindQueryServiceNamedParameters(queryService, runtimeDescriptor.EngineType, baseSQL, request.Parameters)
	if err != nil {
		return nil, err
	}
	plan, err := compileQueryPlan(queryService, request, protocol, runtimeDescriptor.EngineType, boundSQL, baseArgs, resolvedParameters, s.tokenCodec)
	if err != nil {
		return nil, err
	}
	executionID := uuid.New()
	issued, err := s.systemService.WithTenantID(queryService.TenantID).
		IssueExecutionAuthorizationFromServiceDefinition(ctx, client.IssueExecutionAuthorizationFromServiceDefinitionRequest{
			ExecutionID: executionID.String(), Accesses: readServiceEngineAccessScopes(sourceEngineIDs),
			DefinitionID: strconv.FormatUint(uint64(queryService.ID), 10), DefinitionVersion: snapshot.DependencyHash,
			ExpiresIn: 60,
		})
	if err != nil {
		return nil, fmt.Errorf("issue service definition execution authorization: %w", err)
	}
	callerToken, err := s.systemService.TenantServiceAccessToken(ctx, queryService.TenantID)
	if err != nil {
		return nil, err
	}
	result, err := provider.ExecuteFederatedQuery(ctx, plugin.ConnectionInfo(runtimeDescriptor.AsEngine().ConnectionInfo), plugin.FederatedQueryRequest{
		ExecutionID: executionID.String(), ExecutionAuthorizationID: issued.ID,
		SourceEngineIDs: sourceEngineIDs, ObjectTables: objectTables,
		Query: plan.SQL, Language: "sql",
		Options:           federatedQueryOptions(queryService, plan),
		CallerAccessToken: callerToken,
	})
	if err != nil {
		return nil, fmt.Errorf("execute federated query plan: %w", err)
	}
	return s.finalizeResult(queryService, plan, result, nil)
}

func federatedQueryOptions(queryService *models.QueryService, plan *compiledQueryPlan) plugin.QueryOptions {
	return plugin.QueryOptions{
		Limit: plan.Limit + 1, Timeout: 60 * time.Second, ReadOnly: true, Args: plan.Args,
		Spatial: queryService.HasGeometry(),
	}
}

func (s *QueryExecutorService) federatedSourceSQL(
	ctx context.Context,
	queryService *models.QueryService,
) (string, []uint, map[string]map[string]string, error) {
	snapshot := queryService.SourceSnapshot()
	if queryService.ConfigType == "table" && queryService.IsObjectTable() {
		if queryService.EngineID == nil || *queryService.EngineID == 0 || queryService.GetObjectTablePhysicalPath() == "" ||
			len(snapshot.FederatedSourceEngineIDs) != 1 || snapshot.FederatedSourceEngineIDs[0] != *queryService.EngineID {
			return "", nil, nil, fmt.Errorf("object table source snapshot is incomplete")
		}
		descriptor, err := s.systemService.WithTenantID(queryService.TenantID).GetEngineRuntimeDescriptor(ctx, *queryService.EngineID)
		if err != nil {
			return "", nil, nil, err
		}
		engineName := sanitizeFederatedIdentifier(descriptor.Name)
		tableName := sanitizeFederatedIdentifier(queryService.TargetTable)
		return fmt.Sprintf("SELECT * FROM %s.%s", engineName, tableName),
			[]uint{*queryService.EngineID},
			map[string]map[string]string{engineName: {tableName: queryService.GetObjectTablePhysicalPath()}}, nil
	}
	if queryService.ConfigType != "sql" || strings.TrimSpace(queryService.SqlQuery) == "" {
		return "", nil, nil, fmt.Errorf("federated query service SQL is missing")
	}
	return queryService.SqlQuery, append([]uint(nil), snapshot.FederatedSourceEngineIDs...),
		cloneObjectTableMap(snapshot.FederatedObjectTables), nil
}

func (s *QueryExecutorService) finalizeResult(
	queryService *models.QueryService,
	plan *compiledQueryPlan,
	result *plugin.QueryResult,
	protect func(*plugin.QueryResult) error,
) (*models.QueryExecutionResult, error) {
	if result == nil {
		return nil, errors.New("query service returned no result")
	}
	rows := result.Rows
	if rows == nil {
		rows = make([]map[string]interface{}, 0)
	}
	if err := normalizePublishedResultRows(rows, queryService.GetTableInfo()); err != nil {
		return nil, err
	}
	hasMore := len(rows) > plan.Limit
	if hasMore {
		rows = rows[:plan.Limit]
	}
	result.Rows = rows
	if len(result.Columns) == 0 {
		result.Columns = append(append([]string(nil), plan.SelectedFields...), plan.HiddenFields...)
	}
	featureIDs := make([]string, len(rows))
	for index, row := range rows {
		featureID, err := s.encodeFeatureID(queryService, row)
		if err != nil {
			return nil, err
		}
		featureIDs[index] = featureID
	}
	nextCursor := ""
	if hasMore && len(rows) > 0 {
		values, err := rowValues(rows[len(rows)-1], plan.OrderBy)
		if err != nil {
			return nil, err
		}
		nextCursor, err = s.tokenCodec.encodeCursor(queryCursorPayload{
			ServiceID: queryService.ID, ServiceVersion: plan.ServiceVersion,
			QueryHash: plan.QueryHash, OrderBy: plan.OrderBy, Values: values,
		})
		if err != nil {
			return nil, err
		}
	}
	if protect != nil {
		if err := protect(result); err != nil {
			return nil, err
		}
	}
	// 保护策略可以进一步缩小结果。仅交付选中且保护后仍可见的列。
	visible := visibleProtectedFields(plan.SelectedFields, result.Columns)
	keep := stringSet(visible)
	rows = result.Rows
	for _, row := range rows {
		for name := range row {
			if _, ok := keep[name]; !ok {
				delete(row, name)
			}
		}
	}
	return &models.QueryExecutionResult{
		Data:           rows,
		Page:           models.QueryPageResult{Limit: plan.Limit, HasMore: hasMore, NextCursor: nextCursor},
		ServiceVersion: plan.ServiceVersion,
		Fields:         visible, FeatureIDs: featureIDs,
	}, nil
}

func visibleProtectedFields(selected, protectedColumns []string) []string {
	visible := make(map[string]struct{}, len(protectedColumns))
	for _, field := range protectedColumns {
		visible[field] = struct{}{}
	}
	result := make([]string, 0, len(selected))
	for _, field := range selected {
		if _, exists := visible[field]; exists {
			result = append(result, field)
		}
	}
	return result
}

// normalizePublishedResultRows makes engine-native scalar values obey the
// frozen public output contract before cursor encoding and protocol rendering.
// MySQL BOOLEAN reaches database/sql as TINYINT even when the publisher has
// explicitly contracted the output field as bool.
func normalizePublishedResultRows(rows []map[string]interface{}, table *datatype.TableInfo) error {
	if table == nil {
		return errors.New("query service output contract is missing")
	}
	boolFields := make([]string, 0)
	for _, field := range table.Fields {
		if field.Type == datatype.FieldTypeBool {
			boolFields = append(boolFields, field.Name)
		}
	}
	for _, row := range rows {
		for _, field := range boolFields {
			value, exists := row[field]
			if !exists || value == nil {
				continue
			}
			normalized, ok := publishedBool(value)
			if !ok {
				return fmt.Errorf("query result field %s does not satisfy published bool contract", field)
			}
			row[field] = normalized
		}
	}
	return nil
}

func publishedBool(value interface{}) (bool, bool) {
	switch typed := value.(type) {
	case bool:
		return typed, true
	case int:
		return typed == 1, typed == 0 || typed == 1
	case int8:
		return typed == 1, typed == 0 || typed == 1
	case int16:
		return typed == 1, typed == 0 || typed == 1
	case int32:
		return typed == 1, typed == 0 || typed == 1
	case int64:
		return typed == 1, typed == 0 || typed == 1
	case uint:
		return typed == 1, typed <= 1
	case uint8:
		return typed == 1, typed <= 1
	case uint16:
		return typed == 1, typed <= 1
	case uint32:
		return typed == 1, typed <= 1
	case uint64:
		return typed == 1, typed <= 1
	case []byte:
		return publishedBool(string(typed))
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "1", "true":
			return true, true
		case "0", "false":
			return false, true
		}
	}
	return false, false
}

func rowValues(row map[string]interface{}, orderBy []models.QueryOrder) ([]interface{}, error) {
	values := make([]interface{}, len(orderBy))
	for index, order := range orderBy {
		value, exists := row[order.Field]
		if !exists || value == nil {
			return nil, fmt.Errorf("query result is missing stable order field %s", order.Field)
		}
		values[index] = value
	}
	return values, nil
}

func (s *QueryExecutorService) encodeFeatureID(queryService *models.QueryService, row map[string]interface{}) (string, error) {
	stableKey := queryService.GetStableKey()
	values := make([]interface{}, len(stableKey))
	for index, field := range stableKey {
		value, exists := row[field]
		if !exists || value == nil {
			return "", fmt.Errorf("query result is missing stable key field %s", field)
		}
		values[index] = value
	}
	return s.tokenCodec.encodeFeatureID(featureIDPayload{
		ServiceID: queryService.ID, ServiceVersion: serviceDependencyVersion(queryService),
		Fields: stableKey, Values: values,
	})
}

func (s *QueryExecutorService) DecodeFeatureID(queryService *models.QueryService, token string) (*models.QueryFilter, error) {
	payload, err := s.tokenCodec.decodeFeatureID(token)
	stableKey := queryService.GetStableKey()
	if err != nil || payload.ServiceID != queryService.ID || payload.ServiceVersion != serviceDependencyVersion(queryService) ||
		len(payload.Fields) != len(stableKey) || len(payload.Values) != len(stableKey) {
		return nil, ErrInvalidFeatureID
	}
	filters := make([]models.QueryFilter, len(stableKey))
	for index, field := range stableKey {
		if payload.Fields[index] != field || payload.Values[index] == nil {
			return nil, ErrInvalidFeatureID
		}
		filters[index] = models.QueryFilter{Field: field, Op: "eq", Value: payload.Values[index]}
	}
	if len(filters) == 1 {
		return &filters[0], nil
	}
	return &models.QueryFilter{And: filters}, nil
}

func readServiceEngineAccessScopes(engineIDs []uint) []client.ExecutionEngineAccessScope {
	values := make([]client.ExecutionEngineAccessScope, len(engineIDs))
	for index, engineID := range engineIDs {
		values[index] = client.ExecutionEngineAccessScope{
			EngineID: strconv.FormatUint(uint64(engineID), 10), Effects: []string{"read"},
		}
	}
	return values
}

func (s *QueryExecutorService) FormatAsCSV(result *models.QueryExecutionResult) ([]byte, error) {
	if result == nil || len(result.Data) == 0 {
		return []byte{}, nil
	}
	columns := append([]string(nil), result.Fields...)
	if len(columns) == 0 {
		for column := range result.Data[0] {
			columns = append(columns, column)
		}
		sort.Strings(columns)
	}
	var buffer strings.Builder
	writer := csv.NewWriter(&buffer)
	if err := writer.Write(columns); err != nil {
		return nil, err
	}
	for _, row := range result.Data {
		record := make([]string, len(columns))
		for index, column := range columns {
			if value := row[column]; value != nil {
				record[index] = fmt.Sprint(value)
			}
		}
		if err := writer.Write(record); err != nil {
			return nil, err
		}
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return nil, err
	}
	return []byte(buffer.String()), nil
}

func (s *QueryExecutorService) FormatAsGeoJSON(result *models.QueryExecutionResult, queryService *models.QueryService) ([]byte, error) {
	features, err := s.geoJSONFeatures(result, queryService)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]interface{}{
		"type": "FeatureCollection", "features": features,
		"page": result.Page, "service_version": result.ServiceVersion,
	})
}

func (s *QueryExecutorService) FormatFirstAsGeoJSON(result *models.QueryExecutionResult, queryService *models.QueryService) ([]byte, error) {
	features, err := s.geoJSONFeatures(result, queryService)
	if err != nil {
		return nil, err
	}
	if len(features) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	return json.Marshal(features[0])
}

func (s *QueryExecutorService) geoJSONFeatures(result *models.QueryExecutionResult, queryService *models.QueryService) ([]map[string]interface{}, error) {
	if result == nil || queryService == nil || !queryService.HasGeometry() {
		return nil, fmt.Errorf("service does not have geometry column")
	}
	if len(result.FeatureIDs) != len(result.Data) {
		return nil, errors.New("query result feature ids are incomplete")
	}
	geometryColumn := queryService.GetGeometryColumn()
	features := make([]map[string]interface{}, len(result.Data))
	for index, row := range result.Data {
		geometryValue, exists := row[geometryColumn]
		if !exists {
			return nil, fmt.Errorf("geometry column %s not found in row", geometryColumn)
		}
		var geometry map[string]interface{}
		switch value := geometryValue.(type) {
		case string:
			if err := json.Unmarshal([]byte(value), &geometry); err != nil {
				return nil, fmt.Errorf("failed to parse geometry: %w", err)
			}
		case []byte:
			if err := json.Unmarshal(value, &geometry); err != nil {
				return nil, fmt.Errorf("failed to parse geometry: %w", err)
			}
		case map[string]interface{}:
			geometry = value
		default:
			return nil, fmt.Errorf("geometry data has unsupported type %T", geometryValue)
		}
		properties := make(map[string]interface{}, len(row)-1)
		for key, value := range row {
			if key != geometryColumn {
				properties[key] = value
			}
		}
		features[index] = map[string]interface{}{
			"type": "Feature", "id": result.FeatureIDs[index],
			"geometry": geometry, "properties": properties,
		}
	}
	return features, nil
}
