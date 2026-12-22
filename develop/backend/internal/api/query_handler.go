package api

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	commonAuth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/resourcetree"
	developi18n "github.com/addp/develop/backend/i18n"
	developauthorization "github.com/addp/develop/backend/internal/authorization"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/protection"
	"github.com/addp/develop/backend/internal/service"
	"github.com/addp/develop/backend/internal/trino"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// QueryHandler 查询开发 API 处理器
type QueryHandler struct {
	sqlEngine *service.SQLEngineService
	federated *service.FederatedQueryService
}

// PreflightQuery 分析查询语句并返回执行前的权限与风险事实。
// @Summary 查询执行预检 | Preflight a query
// @Tags Query
// @Accept json
// @Produce json
// @Param body body models.QueryPreflightRequest true "查询预检请求 | Query preflight request"
// @Success 200 {object} models.QueryPreflightResponse "预检结果 | Preflight result"
// @Failure 400 {object} models.ErrorResponse "查询无效或联邦来源别名不匹配 (source_reference_unavailable) | Invalid query or unavailable federated SQL alias (source_reference_unavailable)"
// @Failure 422 {object} models.ErrorResponse "Iceberg 不支持多个来源 | Multiple sources are unsupported for Iceberg"
// @Failure 401 {object} models.ErrorResponse "需要登录 | Authentication required"
// @Failure 503 {object} models.ErrorResponse "查询分析服务不可用 | Query analysis unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.execute"]
// @Router /query-preflight [post]
// @Security BearerAuth
func (h *QueryHandler) PreflightQuery(c *gin.Context) {
	var req models.QueryPreflightRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "error_code": "invalid_query_preflight_request"})
		return
	}
	if locator := strings.TrimSpace(req.TargetLocator); locator != "" {
		parsed, parseErr := resourcetree.ParseURI(locator)
		if parseErr != nil || parsed.EngineID != req.EngineID {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, developi18n.MsgQueryTemplateResourceInvalid), "error_code": "query_target_invalid"})
			return
		}
	}
	queryType := strings.ToLower(strings.TrimSpace(req.QueryType))
	if queryType == "" {
		queryType = "sql"
	}
	analysis, err := service.AnalyzeQuery(queryType, req.Query)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": commoni18n.T(c, developi18n.MsgSQLClassificationFailed), "error_code": "query_effect_unclassifiable", "details": err.Error(),
		})
		return
	}
	providerAnalysis, err := h.sqlEngine.AnalyzePreparedQuery(
		c.Request.Context(), tenantIDValue(c), req.EngineID, queryType, req.Query, req.TargetLocator,
		req.Parameters, req.QueryParameters, service.SQLExecutionEffect(analysis.Effect) == service.SQLExecutionEffectRead,
	)
	if err != nil {
		if writeSourceReferenceError(c, err) || writeIcebergQueryError(c, err) {
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": commoni18n.T(c, developi18n.MsgQueryAnalysisUnavailable), "error_code": "query_analysis_unavailable",
		})
		return
	}

	permissionKey := developauthorization.PermissionDevelopDataReadExecute
	switch service.SQLExecutionEffect(analysis.Effect) {
	case service.SQLExecutionEffectWrite:
		permissionKey = developauthorization.PermissionDevelopDataWriteExecute
	case service.SQLExecutionEffectDDL:
		permissionKey = developauthorization.PermissionDevelopDataDdlExecute
	case service.SQLExecutionEffectExternalEffect:
		permissionKey = developauthorization.PermissionDevelopDataExternalEffectExecute
	}
	permissionAllowed := commonAuth.HasRolePermission(c, permissionKey)
	allowed := permissionAllowed
	for _, diagnostic := range providerAnalysis.Diagnostics {
		if diagnostic.Severity == "error" {
			allowed = false
			break
		}
	}
	if analysis.ClassificationConfidence == "unknown" && service.SQLExecutionEffect(analysis.Effect) != service.SQLExecutionEffectRead && strings.TrimSpace(req.TargetLocator) == "" {
		allowed = false
	}
	response := models.QueryPreflightResponse{
		Allowed:                  allowed,
		Effect:                   analysis.Effect,
		Statement:                analysis.Statement,
		ClassificationConfidence: analysis.ClassificationConfidence,
		TargetObjects:            analysis.TargetObjects,
		TargetLocator:            strings.TrimSpace(req.TargetLocator),
		Warnings:                 analysis.Warnings,
		SchemaCoverage:           providerAnalysis.SchemaCoverage,
		Diagnostics:              providerAnalysis.Diagnostics,
		Fingerprint:              analysis.Fingerprint,
		RiskLevel:                analysis.RiskLevel,
		RequiresConfirmation:     analysis.RequiresConfirmation,
		RequiredPermission:       permissionKey,
	}
	if !permissionAllowed {
		response.Warnings = append(response.Warnings, commoni18n.T(c, developi18n.MsgExecutionEffectForbidden))
	}
	if analysis.ClassificationConfidence == "unknown" && service.SQLExecutionEffect(analysis.Effect) != service.SQLExecutionEffectRead && strings.TrimSpace(req.TargetLocator) == "" {
		response.Warnings = append(response.Warnings, "target_required")
	}
	if allowed && analysis.RequiresConfirmation {
		token, expiresAt, tokenErr := h.sqlEngine.IssueQueryConfirmationToken(
			tenantIDValue(c), userIDValue(c), req.EngineID, req.TargetLocator, analysis.Fingerprint, analysis.Effect,
		)
		if tokenErr != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionAuthorizationUnavailable), "error_code": "query_confirmation_unavailable"})
			return
		}
		response.ConfirmationToken = token
		response.ConfirmationExpiresAt = &expiresAt
	}
	c.JSON(http.StatusOK, response)
}

// NewQueryHandler 创建 查询处理器
func NewQueryHandler(sqlEngine *service.SQLEngineService, federated *service.FederatedQueryService) *QueryHandler {
	return &QueryHandler{sqlEngine: sqlEngine, federated: federated}
}

// TestConnectionRequest 测试连接请求
type TestConnectionRequest struct {
	EngineID uint `json:"engine_id" binding:"required"`
}

// GetSampleQuery 获取所选数据资源的可执行查询模板
// @Summary 获取查询模板 | Get query template
// @Tags Query
// @Header all {string} Cache-Control "no-store；禁止缓存此响应 | no-store; do not cache this response"
// @Produce json
// @Param id path int true "引擎ID | Engine ID"
// @Param locator query string true "显式选中的数据项定位符；原生查询须属于当前引擎，联邦查询须属于受支持的来源引擎 | Selected data item locator; native queries require the selected engine, federated queries require a supported source engine"
// @Param join_locator query string false "Trino 联查右表定位符，联查时须提供条件及两侧关联和结果字段 | Trino right table locator, requires the join kind, both keys and both output fields"
// @Param join_kind query string false "联查条件，包含按左表包含右表计算 | Join condition, contains tests left containing right" Enums(equal,intersects,contains,distance)
// @Param left_field query string false "左表关联字段 | Left join field"
// @Param right_field query string false "右表关联字段 | Right join field"
// @Param left_result query string false "左表结果字段 | Left output field"
// @Param right_result query string false "右表结果字段 | Right output field"
// @Param distance query number false "仅距离条件必填，正数，单位与坐标一致 | Positive threshold in coordinate units, required only for distance"
// @Success 200 {object} map[string]interface{}
// @Failure 400 {object} map[string]interface{} "数据项无效或所选表在查询连接中不可见（table_not_found） | Invalid data item or selected table not visible to the query connection (table_not_found)"
// @Failure 401 {object} map[string]interface{} "需要登录 | Authentication required"
// @Failure 403 {object} map[string]interface{} "无执行或数据读取权限，或数据保护校验未通过 | Execution/data-read permission denied or data protection required"
// @Failure 409 {object} map[string]interface{} "授权状态冲突或 trino_source_binding_stale | Authorization conflict or trino_source_binding_stale"
// @Failure 422 {object} map[string]interface{} "所选数据项为空或无法生成模板，或 Iceberg 语法不支持 (iceberg_query_unsupported)、字段元数据不完整 (iceberg_metadata_incomplete) | Empty item or no query template, unsupported Iceberg syntax (iceberg_query_unsupported) or incomplete field metadata (iceberg_metadata_incomplete)"
// @Failure 500 {object} map[string]interface{}
// @Failure 502 {object} models.ErrorResponse "来源连接或读取失败 | Source connection or read failed"
// @Failure 503 {object} map[string]interface{} "授权服务或 Trino Worker 不可用 | Authorization service or Trino workers unavailable"
// @Failure 504 {object} map[string]interface{} "查询运行时准备超时 | Query runtime preparation timed out"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.execute","develop.data_read.execute"]
// @Router /engines/{id}/sample-query [get]
// @Security BearerAuth
func (h *QueryHandler) GetSampleQuery(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	idStr := c.Param("id")
	engineID, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的引擎ID"})
		return
	}
	locator, err := resourcetree.ParseURI(strings.TrimSpace(c.Query("locator")))
	join, valid := parseSampleJoin(c)
	if err != nil || locator.ItemID == nil || !valid || (join != nil && *locator.ItemID == *join.Right.ItemID) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":      commoni18n.T(c, developi18n.MsgQueryTemplateResourceInvalid),
			"error_code": "query_template_resource_invalid",
		})
		return
	}

	userAccessToken, err := requestUserAccessToken(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": commoni18n.T(c, developi18n.MsgAuthenticationRequired), "error_code": "authentication_required",
		})
		return
	}
	tenantID := tenantIDValue(c)
	if h.federated != nil && h.federated.IsRuntime(c.Request.Context(), tenantID, uint(engineID)) {
		h.getFederatedSampleQuery(c, tenantID, uint(engineID), userAccessToken, locator, join)
		return
	}
	if join != nil || locator.EngineID != uint(engineID) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": commoni18n.T(c, developi18n.MsgQueryTemplateResourceInvalid), "error_code": "query_template_resource_invalid",
		})
		return
	}
	query, language, err := h.sqlEngine.GenerateAuthorizedSampleQuery(
		c.Request.Context(), tenantID, userAccessToken, uuid.New(), uint(engineID),
		locator,
	)
	if err != nil {
		if h.writeExecutionAuthorizationError(c, err) {
			return
		}
		if errors.Is(err, service.ErrSampleQueryResourceEmpty) {
			c.JSON(http.StatusUnprocessableEntity, gin.H{
				"error": commoni18n.T(c, developi18n.MsgSampleQueryResourceEmpty), "error_code": "sample_query_resource_empty",
			})
			return
		}
		if errors.Is(err, service.ErrSampleQueryUnavailable) {
			c.JSON(http.StatusUnprocessableEntity, gin.H{
				"error": commoni18n.T(c, developi18n.MsgSampleQueryUnavailable), "error_code": "sample_query_unavailable",
			})
			return
		}
		if errors.Is(err, service.ErrSampleQueryResourceInvalid) {
			c.JSON(http.StatusBadRequest, gin.H{
				"error":      commoni18n.T(c, developi18n.MsgQueryTemplateResourceInvalid),
				"error_code": "query_template_resource_invalid",
			})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"query":    query,
		"language": language,
	})
}

func parseSampleJoin(c *gin.Context) (*service.TrinoSampleJoin, bool) {
	params := c.Request.URL.Query()
	present := false
	for _, name := range []string{"join_locator", "join_kind", "left_field", "right_field", "left_result", "right_result", "distance"} {
		if len(params[name]) > 1 {
			return nil, false
		}
		present = present || params.Has(name)
	}
	if !present {
		return nil, true
	}
	right, err := resourcetree.ParseURI(params.Get("join_locator"))
	if err != nil || right.ItemID == nil {
		return nil, false
	}
	join := &service.TrinoSampleJoin{
		Right: right, Kind: params.Get("join_kind"), LeftField: params.Get("left_field"), RightField: params.Get("right_field"),
		LeftResult: params.Get("left_result"), RightResult: params.Get("right_result"),
	}
	for _, field := range []string{join.LeftField, join.RightField, join.LeftResult, join.RightResult} {
		if strings.TrimSpace(field) == "" || strings.ContainsRune(field, 0) {
			return nil, false
		}
	}
	switch join.Kind {
	case "equal", "contains", "intersects":
		if params.Has("distance") {
			return nil, false
		}
	case "distance":
		join.Distance, err = strconv.ParseFloat(params.Get("distance"), 64)
		if err != nil || !(join.Distance > 0) || math.IsInf(join.Distance, 1) {
			return nil, false
		}
	default:
		return nil, false
	}
	return join, true
}

func (h *QueryHandler) getFederatedSampleQuery(c *gin.Context, tenantID, runtimeEngineID uint, userAccessToken string, locator *resourcetree.ResourceLocator, join *service.TrinoSampleJoin) {
	query, err := h.federated.SampleQuery(c.Request.Context(), tenantID, runtimeEngineID, locator, join)
	if err != nil {
		if errors.Is(err, service.ErrSampleQueryResourceInvalid) {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, developi18n.MsgQueryTemplateResourceInvalid), "error_code": "query_template_resource_invalid"})
			return
		}
		h.writeSQLExecutionError(c, err)
		return
	}
	binding, err := h.federated.FreezeBinding(c.Request.Context(), tenantID, runtimeEngineID, query)
	if err != nil {
		h.writeSQLExecutionError(c, err)
		return
	}
	executionID := uuid.New()
	authorization, err := h.sqlEngine.IssueFederatedReadExecutionAuthorization(
		c.Request.Context(), tenantID, userAccessToken, executionID, binding, 30,
	)
	if err != nil {
		if !h.writeExecutionAuthorizationError(c, err) {
			h.writeSQLExecutionError(c, err)
		}
		return
	}
	result, err := h.federated.ExecuteQuery(
		c.Request.Context(), tenantID, binding, executionID,
		authorization.AuthorizationID, query, 30, 1, userAccessToken,
	)
	if err != nil {
		h.writeSQLExecutionError(c, err)
		return
	}
	if result == nil || (join == nil && result.RowCount == 0) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{
			"error": commoni18n.T(c, developi18n.MsgSampleQueryResourceEmpty), "error_code": "sample_query_resource_empty",
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{"query": query, "language": "sql"})
}

// TestConnection 测试数据源连接
// @Summary 测试数据源连接 | Test data source connection
// @Tags Query
// @Accept json
// @Produce json
// @Param id path int true "资源ID | Resource ID"
// @Success 200 {object} map[string]string "连接测试成功 | Connection test successful"
// @Failure 400 {object} map[string]interface{} "资源ID无效 | Invalid resource ID"
// @Failure 401 {object} map[string]interface{} "需要登录 | Authentication required"
// @Failure 403 {object} map[string]interface{} "无执行或数据读取权限 | Execution or data-read permission denied"
// @Failure 409 {object} map[string]interface{} "授权状态冲突 | Authorization conflict"
// @Failure 502 {object} map[string]interface{} "数据源连接失败 | Data source connection failed"
// @Failure 503 {object} map[string]interface{} "授权服务不可用 | Authorization service unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.execute","develop.data_read.execute"]
// @Router /test/{id} [get]
func (h *QueryHandler) TestConnection(c *gin.Context) {
	idStr := c.Param("id")
	engineID, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的资源ID"})
		return
	}

	userAccessToken, err := requestUserAccessToken(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error":      commoni18n.T(c, developi18n.MsgAuthenticationRequired),
			"error_code": "authentication_required",
		})
		return
	}
	if err := h.sqlEngine.TestAuthorizedConnection(
		c.Request.Context(), tenantIDValue(c), userAccessToken, uuid.New(), uint(engineID),
	); err != nil {
		h.writeConnectionTestError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": commoni18n.T(c, developi18n.MsgConnectionTestSuccess),
	})
}

func (h *QueryHandler) writeConnectionTestError(c *gin.Context, err error) {
	if h.writeExecutionAuthorizationError(c, err) {
		return
	}
	status := http.StatusInternalServerError
	if errors.Is(err, service.ErrSQLConnectionTestFailed) {
		status = http.StatusBadGateway
	}
	c.JSON(status, gin.H{
		"error":      commoni18n.T(c, developi18n.MsgConnectionTestFailed),
		"error_code": "connection_test_failed",
	})
}

func writeSourceReferenceError(c *gin.Context, err error) bool {
	if plugin.QueryErrorCodeOf(err) != plugin.QueryErrorCodeSourceReferenceUnavailable {
		return false
	}
	c.JSON(http.StatusBadRequest, models.ErrorResponse{Error: commoni18n.T(c, developi18n.MsgQuerySourceReferenceUnavailable), ErrorCode: string(plugin.QueryErrorCodeSourceReferenceUnavailable)})
	return true
}

func writeIcebergQueryError(c *gin.Context, err error) bool {
	code := plugin.QueryErrorCodeOf(err)
	var key string
	switch code {
	case plugin.QueryErrorCodeIcebergQueryUnsupported:
		key = developi18n.MsgIcebergQueryUnsupported
	case plugin.QueryErrorCodeIcebergMetadataIncomplete:
		key = developi18n.MsgIcebergMetadataIncomplete
	default:
		return false
	}
	c.JSON(http.StatusUnprocessableEntity, gin.H{"error": commoni18n.T(c, key), "error_code": code})
	return true
}

func writeTrinoQueryError(c *gin.Context, err error) bool {
	var status int
	var code, key string
	switch {
	case errors.Is(err, trino.ErrNoAvailableWorker):
		status, code, key = http.StatusServiceUnavailable, "trino_no_available_worker", developi18n.MsgTrinoNoAvailableWorker
	case errors.Is(err, trino.ErrSourceTableUnavailable):
		status, code, key = http.StatusBadRequest, string(plugin.QueryErrorCodeTableNotFound), developi18n.MsgSampleQueryTableUnavailable
	case errors.Is(err, trino.SourceReadDenied):
		status, code, key = http.StatusBadGateway, string(trino.SourceReadDenied), developi18n.MsgTrinoSourceReadDenied
	case errors.Is(err, trino.SourceConnectionFailed):
		status, code, key = http.StatusBadGateway, string(trino.SourceConnectionFailed), developi18n.MsgTrinoSourceConnectionFailed
	case errors.Is(err, trino.SourceRelationUnsupported):
		status, code, key = http.StatusUnprocessableEntity, string(trino.SourceRelationUnsupported), developi18n.MsgTrinoSourceRelationUnsupported
	case errors.Is(err, trino.TypeMismatch):
		status, code, key = http.StatusUnprocessableEntity, string(trino.TypeMismatch), developi18n.MsgTrinoTypeMismatch
	default:
		return false
	}
	c.JSON(status, models.ErrorResponse{Error: commoni18n.T(c, key), ErrorCode: code})
	return true
}

func (h *QueryHandler) writeSQLExecutionError(c *gin.Context, err error) {
	if errors.Is(err, commonClient.ErrTrinoSourceBindingStale) {
		c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, developi18n.MsgTrinoSourceBindingStale), "error_code": commonClient.TrinoSourceBindingStaleCode})
		return
	}
	if writeSourceReferenceError(c, err) || writeTrinoQueryError(c, err) || writeIcebergQueryError(c, err) {
		return
	}
	switch plugin.QueryErrorCodeOf(err) {
	case plugin.QueryErrorCodePreparationTimeout:
		c.JSON(http.StatusGatewayTimeout, gin.H{"error": commoni18n.T(c, developi18n.MsgQueryPreparationTimeout), "error_code": plugin.QueryErrorCodePreparationTimeout})
		return
	case plugin.QueryErrorCodePermissionDenied:
		c.JSON(http.StatusForbidden, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionEffectForbidden), "error_code": plugin.QueryErrorCodePermissionDenied})
		return
	}
	if errors.Is(err, commonClient.ErrDevelopQueryReadDenied) {
		c.JSON(http.StatusForbidden, gin.H{"error": commoni18n.T(c, developi18n.MsgQuerySourceReadDenied), "error_code": "query_source_read_denied"})
		return
	}
	if writeQueryProtectionError(c, err) {
		return
	}
	if errors.Is(err, protection.ErrRequired) {
		c.JSON(http.StatusForbidden, gin.H{"error": commoni18n.T(c, developi18n.MsgQueryResultProtectionRequired), "error_code": "data_protection_required"})
		return
	}
	if errors.Is(err, service.ErrControlledSQLExecutionUnsupported) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":      commoni18n.T(c, developi18n.MsgControlledSQLEngineUnsupported),
			"error_code": "controlled_sql_engine_unsupported",
		})
		return
	}
	if h.writeExecutionAuthorizationError(c, err) {
		return
	}
	if errors.Is(err, service.ErrSQLExecutionUnclassifiable) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":      commoni18n.T(c, developi18n.MsgSQLClassificationFailed),
			"error_code": "sql_effect_unclassifiable", "details": err.Error(),
		})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{
		"error":      commoni18n.T(c, developi18n.MsgSQLExecutionFailed),
		"error_code": "sql_execution_failed",
	})
}

func (h *QueryHandler) writeExecutionAuthorizationError(c *gin.Context, err error) bool {
	return writeExecutionAuthorizationError(c, err)
}

func requestUserAccessToken(c *gin.Context) (string, error) {
	values := c.Request.Header.Values("Authorization")
	if len(values) != 1 {
		return "", fmt.Errorf("Authorization header must be singular")
	}
	parts := strings.Fields(values[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || !strings.HasPrefix(parts[1], "addp_at_") || len(parts[1]) == len("addp_at_") {
		return "", fmt.Errorf("Authorization header must contain a canonical Bearer token")
	}
	return parts[1], nil
}
