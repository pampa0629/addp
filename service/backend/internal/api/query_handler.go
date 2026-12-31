package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/engine/plugin"
	commonauth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	servicei18n "github.com/addp/service/i18n"
	serviceauthorization "github.com/addp/service/internal/authorization"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/protection"
	svc "github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
)

type restQueryExecutor interface {
	ExecuteQuery(context.Context, *models.QueryService, *models.QueryExecutionRequest) (*models.QueryExecutionResult, error)
	FormatAsCSV(*models.QueryExecutionResult) ([]byte, error)
	FormatAsGeoJSON(*models.QueryExecutionResult, *models.QueryService) ([]byte, error)
	PreviewExecutionQuery(context.Context, *models.QueryService, *models.QueryExecutionRequest) (*models.ExecutionQueryPreview, error)
	QueryProtectionOptions(context.Context, uint, *models.QueryProtectionOptionsRequest) (*models.QueryProtectionOptionsResponse, error)
}

// QueryServiceHandler 处理查询服务相关的 HTTP 请求
type QueryServiceHandler struct {
	svc                  *svc.QueryServiceService
	executorSvc          restQueryExecutor
	executionAuditWriter QueryExecutionAuditWriter
	queryAccess          *svc.QueryAccess
}

func (h *QueryServiceHandler) SetExecutionAuditWriter(writer QueryExecutionAuditWriter) {
	h.executionAuditWriter = writer
}

func (h *QueryServiceHandler) SetQueryAccess(access *svc.QueryAccess) { h.queryAccess = access }

// NewQueryServiceHandler 创建新的查询服务处理器
func NewQueryServiceHandler(s *svc.QueryServiceService, executorSvc *svc.QueryExecutorService) *QueryServiceHandler {
	return &QueryServiceHandler{
		svc:         s,
		executorSvc: executorSvc,
	}
}

// ===== 服务管理 API =====

// CreateService 创建新的查询服务
// @Summary 创建查询服务 | Create query service
// @Description 表和 SQL 服务的 data_config.allowed_fields 为非空输出清单，省略时冻结发布时的全部输出字段。默认字段和过滤字段必须在清单内。 | Table and SQL services use a nonempty data_config.allowed_fields list. Omission freezes all current fields. Defaults and filters must be subsets.
// @Description PostgreSQL 原生单表创建时同步核实发布权限和来源读权，绑定服务版本。 | Native PostgreSQL tables require publish permission and source read access to bind the service revision.
// @Tags QueryService
// @Accept json
// @Produce json
// @Param request body models.CreateQueryServiceRequest true "创建请求 | Create request"
// @Success 201 {object} models.QueryServiceDTO
// @Failure 403 {object} map[string]string "发布、来源或数据保护拒绝 | Publication, source or data protection denied"
// @Failure 503 {object} map[string]string "来源授权核验暂不可用 | Source authorization unavailable"
// @Failure 409 {object} map[string]string "脱敏选择已变更或不适用 | Masking selection changed or unavailable"
// @Failure 400 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.create"]
// @Router /query [post]
// @Security BearerAuth
func (h *QueryServiceHandler) CreateService(c *gin.Context) {
	var req models.CreateQueryServiceRequest

	if err := bindServiceDefinition(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidQueryRequest), "error_code": "invalid_query_request"})
		return
	}

	// 从 JWT token 中获取租户 ID 和用户 ID
	tenantID := tenantIDValue(c)
	userID := userIDValue(c)

	if !serviceActor(c).Valid(tenantID) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Missing tenant_id or user_id in token"})
		return
	}

	result, err := h.svc.CreateService(queryProtectionContext(c), &req, tenantID, userID)
	if err != nil {
		if writeQueryProtectionError(c, err) {
			return
		}
		// 区分不同的错误类型
		if errors.Is(err, svc.ErrInvalidParameterOptions) {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidParameterOptions)})
		} else if errors.Is(err, commonapi.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		} else {
			// 验证错误和业务错误都返回 400
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		}
		return
	}

	result.ServiceOwner = serviceActor(c).Owns(tenantIDValue(c), result.OwnerMembershipID, result.CreatedBy)
	c.JSON(http.StatusCreated, result)
}

// ListServices 列出租户下的所有查询服务
// @Summary 查询服务列表 | List query services
// @Tags QueryService
// @Produce json
// @Param page query int false "页码 | Page" default(1)
// @Param limit query int false "每页数量 | Limit" default(20)
// @Param search query string false "搜索词 | Search"
// @Param metric_implementation_id query int false "指标实现 ID，须与修订 ID 同时提供 | Metric implementation ID, paired with revision ID" minimum(1)
// @Param metric_revision_id query int false "精确修订 ID，须与实现 ID 同时提供 | Exact revision ID, paired with implementation ID" minimum(1)
// @Failure 400 {object} map[string]string
// @Success 200 {object} map[string]interface{}
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.read"]
// @Router /query [get]
// @Security BearerAuth
func (h *QueryServiceHandler) ListServices(c *gin.Context) {
	commonapi.NoStore(c)
	tenantID := tenantIDValue(c)
	if tenantID == 0 {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Missing tenant_id in token"})
		return
	}

	// 分页参数
	page := 1
	if p := c.Query("page"); p != "" {
		if parsed, err := strconv.Atoi(p); err == nil && parsed > 0 {
			page = parsed
		}
	}

	limit := 20
	if l := c.Query("limit"); l != "" {
		if parsed, err := strconv.Atoi(l); err == nil && parsed > 0 && parsed <= 100 {
			limit = parsed
		}
	}

	offset := (page - 1) * limit

	metricSource, err := queryServiceMetricFilter(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidQueryRequest), "error_code": "invalid_query_request"})
		return
	}
	results, total, err := h.svc.ListServices(tenantID, offset, limit, models.QueryServiceListFilter{Actor: serviceActor(c), Search: c.Query("search"), MetricSource: metricSource})

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list services: " + err.Error()})
		return
	}

	actor := serviceActor(c)
	for i := range results {
		r := &results[i]
		r.ServiceOwner = r.CanManage && actor.Owns(tenantID, r.OwnerMembershipID, r.CreatedBy)
	}
	c.JSON(http.StatusOK, gin.H{
		"data":  results,
		"total": total,
		"page":  page,
		"limit": limit,
		"pages": (total + int64(limit) - 1) / int64(limit),
	})
}

func queryServiceMetricFilter(c *gin.Context) (*models.MetricSourceRequest, error) {
	values := c.Request.URL.Query()
	implementation, hasImplementation := values["metric_implementation_id"]
	revision, hasRevision := values["metric_revision_id"]
	if !hasImplementation && !hasRevision {
		return nil, nil
	}
	if len(implementation) != 1 || len(revision) != 1 {
		return nil, errors.New("invalid metric reference")
	}
	parseID := func(raw string) (int64, error) {
		for _, ch := range raw {
			if ch < '0' || ch > '9' {
				return 0, errors.New("invalid metric reference")
			}
		}
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return 0, errors.New("invalid metric reference")
		}
		return id, nil
	}
	implementationID, err := parseID(implementation[0])
	if err != nil {
		return nil, err
	}
	revisionID, err := parseID(revision[0])
	if err != nil {
		return nil, err
	}
	return &models.MetricSourceRequest{ImplementationID: implementationID, RevisionID: revisionID}, nil
}

// GetService 获取服务详情
// @Summary 获取查询服务详情 | Get query service
// @Tags QueryService
// @Produce json
// @Param id path int true "服务ID | Service ID"
// @Success 200 {object} models.QueryServiceDTO
// @Failure 404 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.read"]
// @Router /query/{id} [get]
// @Security BearerAuth
func (h *QueryServiceHandler) GetService(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service ID"})
		return
	}

	result, err := h.svc.GetService(uint(id), tenantIDValue(c))
	if err != nil {
		if errors.Is(err, commonapi.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Service not found"})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get service: " + err.Error()})
		}
		return
	}

	if c.GetBool("queryApplicationOnly") {
		c.JSON(http.StatusOK, models.QueryServiceDTO{ID: result.ID, Title: result.Title, ServiceName: result.ServiceName, Status: result.Status})
		return
	}
	result.Draft, err = h.svc.Draft(c.Request.Context(), result.TenantID, result.ID)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	result.ServiceOwner = serviceActor(c).Owns(tenantIDValue(c), result.OwnerMembershipID, result.CreatedBy)
	c.JSON(http.StatusOK, result)
}

// ReissueSource 重新签发查询服务的来源读取授权，保留旧修订的撤销记录。
// @Summary 重新签发查询服务来源授权 | Reissue query service source grant
// @Tags QueryService
// @Produce json
// @Param id path int true "服务ID | Service ID"
// @Param request body models.QueryServiceVersionRequest true "当前资源版本 | Current resource version"
// @Success 200 {object} models.QueryServiceDTO
// @Failure 403 {object} map[string]string
// @Failure 409 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /query/{id}/source-grant/reissue [post]
// @Security BearerAuth
func (h *QueryServiceHandler) ReissueSource(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service ID"})
		return
	}
	var req models.QueryServiceVersionRequest
	if err := bindServiceDefinition(c, &req); err != nil || req.Version <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidQueryRequest), "error_code": "invalid_query_request"})
		return
	}
	result, err := h.svc.ReissueSource(queryProtectionContext(c), uint(id), tenantIDValue(c), req.Version)
	if err != nil {
		if writeQueryProtectionError(c, err) {
			return
		}
		if writeServiceVersionConflict(c, err) {
			return
		}
		if errors.Is(err, commonapi.ErrForbidden) || errors.Is(err, svc.ErrSourceDenied) {
			c.JSON(http.StatusForbidden, gin.H{"error": "source grant reissue denied"})
			return
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	result.ServiceOwner = serviceActor(c).Owns(tenantIDValue(c), result.OwnerMembershipID, result.CreatedBy)
	c.JSON(http.StatusOK, result)
}

// UpdateService 更新服务
// @Summary 更新查询服务 | Update query service
// @Description 仅更新标题、描述、关键词及启停状态，其他配置须保存草稿。 | Only title, description, keywords and status are accepted. Save other changes as a draft.
// @Description 提交状态还需启用或停用权限。 | Status updates also require publish or offline permission.
// @Description 仅提交版本和停用状态时保留失效脱敏选择并允许停用，重新启用或任何其他配置更新仍核验当前角色方式 | A version and inactive-status-only update preserves invalid masking choices and permits deactivation; reactivation and all other configuration updates verify current role methods
// @Tags QueryService
// @Accept json
// @Produce json
// @Param id path int true "服务ID | Service ID"
// @Param request body models.LiveQueryRequest true "更新请求 | Update request"
// @Success 200 {object} models.QueryServiceDTO
// @Failure 403 {object} map[string]string "角色资格或数据保护拒绝 | Role eligibility or data protection refusal"
// @Failure 400 {object} map[string]string
// @Failure 409 {object} map[string]string "资源版本冲突或脱敏选择已变更 | Resource version conflict or changed masking selection"
// @Failure 404 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /query/{id} [put]
// @Security BearerAuth
func (h *QueryServiceHandler) UpdateService(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service ID"})
		return
	}

	var req models.LiveQueryRequest
	if err := bindServiceDefinition(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body: " + err.Error()})
		return
	}

	if req.Status != nil {
		required := serviceauthorization.PermissionServiceDefinitionOffline
		if *req.Status == "active" {
			required = serviceauthorization.PermissionServiceDefinitionPublish
		}
		facts, _ := commonauth.AuthContextFromGin(c)
		if !authorization.HasContextPermissions(facts, required) {
			c.Status(http.StatusForbidden)
			return
		}
	}
	result, err := h.svc.UpdateService(queryProtectionContext(c), uint(id), tenantIDValue(c), &models.UpdateQueryServiceRequest{Version: req.Version, Title: req.Title, Description: req.Description, Keywords: req.Keywords, Status: req.Status})
	if err != nil {
		if writeQueryParameterDefaultsError(c, err) {
			return
		}
		if writeQueryProtectionError(c, err) {
			return
		}
		if writeServiceVersionConflict(c, err) {
			return
		}
		if errors.Is(err, commonapi.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Service not found"})
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		}
		return
	}

	result.ServiceOwner = serviceActor(c).Owns(tenantIDValue(c), result.OwnerMembershipID, result.CreatedBy)
	c.JSON(http.StatusOK, result)
}

func writeQueryParameterDefaultsError(c *gin.Context, err error) bool {
	if !errors.Is(err, svc.ErrInvalidNamedParameterDefaults) {
		return false
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidNamedParameterDefaults), "error_code": "invalid_named_parameter_defaults"})
	return true
}

// DeleteService 删除服务
// @Summary 删除查询服务 | Delete query service
// @Tags QueryService
// @Accept json
// @Produce json
// @Param id path int true "服务ID | Service ID"
// @Param request body models.QueryServiceVersionRequest true "当前资源版本 | Current resource version"
// @Success 200 {object} map[string]string
// @Failure 409 {object} map[string]string "资源版本冲突 | Resource version conflict"
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.delete"]
// @Router /query/{id} [delete]
// @Security BearerAuth
func (h *QueryServiceHandler) DeleteService(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid service ID"})
		return
	}

	var req models.QueryServiceVersionRequest
	if err := bindServiceDefinition(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidQueryRequest), "error_code": "invalid_query_request"})
		return
	}
	if err := h.svc.DeleteService(c.Request.Context(), uint(id), tenantIDValue(c), req.Version); err != nil {
		if writeServiceVersionConflict(c, err) {
			return
		}
		if errors.Is(err, commonapi.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Service not found"})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete service: " + err.Error()})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Service deleted successfully"})
}

// CheckSourceSnapshot 检查查询服务依赖快照。
// @Summary 检查查询服务依赖快照 | Check query service dependency snapshot
// @Description 仅在显式管理动作中读取 Meta 当前事实并与已发布快照比较 | Read current Meta facts only during an explicit management action and compare them with the published snapshot
// @Tags QueryService
// @Produce json
// @Param id path int true "服务ID | Service ID"
// @Success 200 {object} models.QueryServiceSnapshotDiff "快照差异 | Snapshot diff"
// @Failure 400 {object} map[string]string "请求错误 | Bad request"
// @Failure 404 {object} map[string]string "服务不存在 | Service not found"
// @Failure 500 {object} map[string]string "检查失败 | Check failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.read"]
// @Router /query/{id}/source-snapshot-diff [get]
// @Security BearerAuth
func (h *QueryServiceHandler) CheckSourceSnapshot(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, commoni18n.MsgInvalidID)})
		return
	}
	result, err := h.svc.CheckSourceSnapshot(c.Request.Context(), uint(id), tenantIDValue(c))
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, commonapi.ErrNotFound) {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": commoni18n.TWithDetail(c, servicei18n.MsgSnapshotCheckFailed, err.Error())})
		return
	}
	c.JSON(http.StatusOK, result)
}

// RefreshSourceSnapshot 刷新查询服务依赖快照。
// @Summary 刷新查询服务依赖快照 | Refresh query service dependency snapshot
// @Description 将当前表结构存为草稿，发布后生效 | Stage current table metadata for publication
// @Tags QueryService
// @Accept json
// @Produce json
// @Param id path int true "服务ID | Service ID"
// @Param request body models.QueryServiceVersionRequest true "当前资源版本 | Current resource version"
// @Success 200 {object} models.QueryServiceDTO "当前服务及待发布草稿 | Current service with draft"
// @Failure 403 {object} map[string]string "角色资格或数据保护拒绝 | Role eligibility or data protection refusal"
// @Failure 400 {object} map[string]string "请求错误 | Bad request"
// @Failure 409 {object} map[string]string "资源版本冲突或脱敏选择已变更 | Resource version conflict or changed masking selection"
// @Failure 404 {object} map[string]string "服务不存在 | Service not found"
// @Failure 500 {object} map[string]string "刷新失败 | Refresh failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /query/{id}/refresh-source-snapshot [post]
// @Security BearerAuth
func (h *QueryServiceHandler) RefreshSourceSnapshot(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, commoni18n.MsgInvalidID)})
		return
	}
	var req models.QueryServiceVersionRequest
	if err := bindServiceDefinition(c, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidQueryRequest), "error_code": "invalid_query_request"})
		return
	}
	h.saveDraft(c, uint(id), models.QueryDraftView{Version: req.Version, Refresh: true})
}

// ===== REST 查询 API =====

// QueryData 查询服务数据
// @Summary 执行查询服务 | Execute query service
// @Description 保护门禁拒绝返回 403、data_protection_required 和按类型细分的本地化原因及处理建议，不返回原始错误或数据 | Protection refusals return 403, data_protection_required and a typed localized reason with a suggested action, without raw errors or data
// @Description 选列、显式排序和过滤均受允许输出字段限制，导出和 API Key 调用遵循相同限制。 | The output allowlist applies to selection, explicit ordering and filtering, including exports and API Key calls.
// @Description CSV 中缺失字段及空值输出为空单元格，保留实际字符串与非空标量 | CSV encodes missing and null fields as empty cells while preserving literal strings and non-null scalars
// @Description require_untransformed 仅用于当前用户的私有 JSON 查询；要求 select、expected_service_id、expected_service_version 和 1 或 2 行首屏。unknown 不交付数据。 | require_untransformed is for private JSON reads by the current user. Requires select, expected_service_id, expected_service_version, and a first page of one or two rows. Unknown delivers no data.
// @Tags QueryExecution
// @Accept json
// @Produce json
// @Param serviceName path string true "服务名称 | Service name"
// @Param X-ADDP-Query-Intent header string false "查询用途 | Query intent" Enums(query,export) default(query)
// @Param request body models.QueryExecutionRequest true "结构化查询请求 | Structured query request"
// @Success 200 {object} models.QueryExecutionResult
// @Failure 409 {object} map[string]string "脱敏选择已变更或不适用 | Masking selection changed or unavailable"
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Failure 501 {object} map[string]string "REST 查询协议未启用 | REST query protocol is disabled"
// @Failure 503 {object} map[string]string "查询服务未启用 | Query service is inactive"
// @Header all {string} Cache-Control "no-store；查询结果及拒绝响应禁止缓存 | no-store; do not cache query results or refusals"
// @x-addp-auth-mode "public"
// @Router /api/query/{serviceName}/query [post]
func (h *QueryServiceHandler) QueryData(c *gin.Context) {
	commonapi.NoStore(c)
	ensureQueryRequestID(c)
	serviceName := c.Param("serviceName")

	// 从 JWT token 中获取租户 ID（如果是公开服务则可能没有）
	tenantID := tenantIDValue(c)

	// 先通过服务名称查找服务(不过滤租户),然后检查权限
	service, err := h.svc.GetServiceModelByNameOnly(serviceName)
	if err != nil {
		if errors.Is(err, commonapi.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, servicei18n.MsgServiceNotFound), "error_code": "service_not_found"})
		} else {
			c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.T(c, servicei18n.MsgServiceLookupFailed), "error_code": "service_lookup_failed"})
		}
		return
	}
	markExternalServiceID(c, service.ID)
	auditState := &queryExecutionAuditState{
		service: service, intent: "query", serviceVersion: svc.QueryServiceVersion(service),
	}
	defer h.writeQueryExecutionAudit(c, auditState)
	intentHeaders := c.Request.Header.Values(svc.ConsumerQueryIntentHeader)
	intent := ""
	if len(intentHeaders) == 1 {
		intent = strings.ToLower(strings.TrimSpace(intentHeaders[0]))
	}
	if intent == "" {
		intent = "query"
	}
	auditState.intent = intent
	if len(intentHeaders) > 1 || (intent != "query" && intent != "export") {
		auditState.errorCode = "invalid_query_intent"
		c.JSON(http.StatusBadRequest, gin.H{
			"error": commoni18n.T(c, servicei18n.MsgInvalidQueryIntent), "error_code": auditState.errorCode,
		})
		return
	}

	// 检查服务状态
	if service.Status != "active" {
		auditState.errorCode = "service_inactive"
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": commoni18n.T(c, servicei18n.MsgServiceInactive), "error_code": auditState.errorCode})
		return
	}

	// API Consumer Credential 始终要求当前 Tenant 与精确 Query Service Grant 匹配；
	// 未携带 API Consumer Credential 时继续执行公开访问或 User AuthContext 路径。
	if status, apiConsumerRequest := apiConsumerServiceAccessStatus(
		c, service.TenantID, models.ConsumerServiceTypeQuery, service.ID,
	); apiConsumerRequest {
		if status != 0 {
			auditState.errorCode = "api_consumer_service_denied"
			c.JSON(status, gin.H{
				"error": commoni18n.T(c, commoni18n.MsgForbidden), "error_code": auditState.errorCode,
			})
			return
		}
	} else if !service.PublicAccess {
		// 非公开服务需要认证且租户匹配
		if tenantID == 0 {
			auditState.errorCode = "authentication_required"
			c.JSON(http.StatusUnauthorized, gin.H{"error": commoni18n.T(c, commoni18n.MsgUnauthorized), "error_code": auditState.errorCode})
			return
		}
		if service.TenantID != tenantID {
			auditState.errorCode = "service_access_denied"
			c.JSON(http.StatusForbidden, gin.H{"error": commoni18n.T(c, commoni18n.MsgForbidden), "error_code": auditState.errorCode})
			return
		}
		if !hasQueryExecutionAccess(c, service, h.queryAccess, intent) {
			auditState.errorCode = "permission_denied"
			c.JSON(http.StatusForbidden, gin.H{
				"error": commoni18n.T(c, commoni18n.MsgForbidden), "error_code": auditState.errorCode,
			})
			return
		}
	}

	// 检查 REST API 是否启用
	if !service.IsRESTAPIEnabled() {
		auditState.errorCode = "rest_api_disabled"
		c.JSON(http.StatusNotImplemented, gin.H{"error": commoni18n.T(c, servicei18n.MsgRESTAPIDisabled), "error_code": auditState.errorCode})
		return
	}

	var request models.QueryExecutionRequest
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(&request); err != nil {
		auditState.errorCode = "invalid_query_request"
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.TWithDetail(c, servicei18n.MsgInvalidQueryRequest, err.Error()), "error_code": auditState.errorCode})
		return
	}
	auditState.request = &request
	var trailing interface{}
	if err := decoder.Decode(&trailing); err != io.EOF {
		auditState.errorCode = "invalid_query_request"
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidQueryRequest), "error_code": auditState.errorCode})
		return
	}
	request.Format = strings.ToLower(strings.TrimSpace(request.Format))
	if request.Format == "" {
		request.Format = "json"
	}
	if request.RequireUntransformed {
		facts, user := commonauth.AuthContextFromGin(c)
		_, application := c.Get(apiConsumerContextKey)
		validToken := facts.Token.Type == "first_party_access_token" ||
			(facts.Token.Type == "oauth_access_token" && slices.Contains(facts.Client.Scopes, "addp.api") && slices.Contains(facts.Client.Audiences, "addp.api"))
		if service.PublicAccess || application || !hasTenantQueryExecutionPermission(c, tenantID) || c.GetHeader("X-API-Key") != "" || !user ||
			facts.Principal.Type != "user" || facts.Delegation != nil || !validToken {
			auditState.errorCode = "permission_denied"
			c.JSON(http.StatusForbidden, gin.H{"error": commoni18n.T(c, commoni18n.MsgForbidden), "error_code": auditState.errorCode})
			return
		}
		if intent != "query" {
			auditState.errorCode = "invalid_query_intent"
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidQueryIntent), "error_code": auditState.errorCode})
			return
		}
	}
	if !svc.QueryServiceSupportsRESTFormat(service, request.Format) {
		auditState.errorCode = "invalid_query_format"
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidQueryFormat), "error_code": auditState.errorCode})
		return
	}

	result, err := h.executorSvc.ExecuteQuery(queryProtectionContext(c), service, &request)
	if err != nil {
		log.Printf("[QueryService] Query execution failed: %v", err)
		auditState.errorCode = queryExecutionErrorCode(err)
		writeQueryExecutionError(c, err)
		return
	}
	auditState.serviceVersion = result.ServiceVersion
	auditState.rowCount = len(result.Data)
	auditState.hasMore = result.Page.HasMore

	switch request.Format {
	case "csv":
		csvData, err := h.executorSvc.FormatAsCSV(result)
		if err != nil {
			auditState.errorCode = "query_format_failed"
			c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.TWithDetail(c, servicei18n.MsgQueryFormatFailed, err.Error()), "error_code": auditState.errorCode})
			return
		}
		c.Header("Content-Type", "text/csv")
		c.Header("Content-Disposition", "attachment; filename="+serviceName+".csv")
		c.Header("X-ADDP-Has-More", strconv.FormatBool(result.Page.HasMore))
		c.Header("X-ADDP-Next-Cursor", result.Page.NextCursor)
		c.Header("X-ADDP-Service-Version", result.ServiceVersion)
		c.Data(http.StatusOK, "text/csv", csvData)

	case "geojson":
		geojsonData, err := h.executorSvc.FormatAsGeoJSON(result, service)
		if err != nil {
			auditState.errorCode = "query_format_failed"
			c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.TWithDetail(c, servicei18n.MsgQueryFormatFailed, err.Error()), "error_code": auditState.errorCode})
			return
		}
		c.Header("Content-Type", "application/geo+json")
		c.Header("X-ADDP-Has-More", strconv.FormatBool(result.Page.HasMore))
		c.Header("X-ADDP-Next-Cursor", result.Page.NextCursor)
		c.Header("X-ADDP-Service-Version", result.ServiceVersion)
		c.Data(http.StatusOK, "application/geo+json", geojsonData)

	default: // json
		c.JSON(http.StatusOK, result)
	}
	auditState.result = "succeeded"
}

func writeQueryExecutionError(c *gin.Context, err error) {
	if writeQueryProtectionError(c, err) {
		return
	}
	if errors.Is(err, svc.ErrInvalidParameterOptions) {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidParameterOptions), "error_code": queryExecutionErrorCode(err)})
		return
	}
	errorCode := queryExecutionErrorCode(err)
	if errors.Is(err, svc.ErrInvalidStructuredQuery) || errors.Is(err, svc.ErrInvalidQueryCursor) || errors.Is(err, svc.ErrInvalidFeatureID) {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.TWithDetail(c, servicei18n.MsgInvalidStructuredQuery, err.Error()), "error_code": errorCode})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.TWithDetail(c, servicei18n.MsgQueryExecutionFailed, err.Error()), "error_code": errorCode})
}

func queryExecutionErrorCode(err error) string {
	if errors.Is(err, svc.ErrSourceDenied) {
		return "service_source_denied"
	}
	if errors.Is(err, svc.ErrSourceUnavailable) {
		return "service_source_unavailable"
	}
	// Provider-confirmed query failures remain query failures even when catalog
	// resolution happened inside a protection gate.
	var state interface{ SQLState() string }
	if plugin.QueryErrorCodeOf(err) != "" || errors.As(err, &state) {
		return "query_execution_failed"
	}
	if errors.Is(err, dataprotection.ErrRoleOptionIneligible) {
		return "query_protection_roles_unavailable"
	}
	if errors.Is(err, dataprotection.ErrRoleOptionUnavailable) {
		return "query_protection_choice_invalid"
	}
	if errors.Is(err, protection.ErrRequired) || errors.Is(err, dataprotection.ErrDenied) {
		return "data_protection_required"
	}
	if errors.Is(err, svc.ErrInvalidStructuredQuery) || errors.Is(err, svc.ErrInvalidQueryCursor) || errors.Is(err, svc.ErrInvalidFeatureID) {
		return "invalid_structured_query"
	}
	return "query_execution_failed"
}

// RebindMetricSource 显式切换查询服务的指标来源修订。
// @Summary 切换指标来源修订 | Rebind metric source revision
// @Description 将新的指标来源修订存为草稿，发布后生效 | Stage a metric revision for publication
// @Tags QueryService
// @Accept json
// @Produce json
// @Param id path int true "服务 ID | Service ID"
// @Param request body models.RebindMetricSourceRequest true "指标绑定与当前定义并发版本 | Metric binding and current definition concurrency version"
// @Success 200 {object} models.QueryServiceDTO
// @Failure 403 {object} map[string]string "角色资格或数据保护拒绝 | Role eligibility or data protection refusal"
// @Failure 400 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /query/{id}/metric-source [put]
// @Security BearerAuth
func (h *QueryServiceHandler) RebindMetricSource(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	var req models.RebindMetricSourceRequest
	if err != nil || id == 0 || bindServiceDefinition(c, &req) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidQueryRequest), "error_code": "invalid_metric_publication"})
		return
	}
	h.saveDraft(c, uint(id), models.QueryDraftView{Version: req.Version, Metric: req.MetricSource})
}

// Publications accept owner references, never arbitrary plan or source overrides.
func bindServiceDefinition(c *gin.Context, destination interface{}) error {
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("expected a single JSON object")
	}
	return binding.Validator.ValidateStruct(destination)
}

func writeServiceVersionConflict(c *gin.Context, err error) bool {
	if !errors.Is(err, commonapi.ErrConflict) {
		return false
	}
	c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, servicei18n.MsgQueryVersionConflict), "error_code": "resource_version_conflict"})
	return true
}

// SaveDraft 保存查询服务草稿。
// @Summary 保存查询服务草稿 | Save query service draft
// @Description 已有草稿须提交 draft_revision。仅编辑配置，不接受状态、服务名或来源快照。 | Supply draft_revision to replace a draft. Status, service name and source snapshots cannot be set.
// @Tags QueryService
// @Accept json
// @Produce json
// @Param id path int true "服务 ID | Service ID"
// @Param request body models.SaveQueryDraftRequest true "草稿及版本 | Draft and version"
// @Success 200 {object} models.QueryServiceDTO
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Failure 503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /query/{id}/draft [put]
// @Security BearerAuth
func (h *QueryServiceHandler) SaveDraft(c *gin.Context) {
	var req models.SaveQueryDraftRequest
	id, ok := draftInput(c, &req)
	if !ok {
		return
	}
	h.saveDraft(c, id, models.QueryDraftView{Version: req.Version, Revision: req.DraftRevision, Changes: &req.UpdateQueryServiceRequest})
}

// DiscardDraft 丢弃查询服务草稿。
// @Summary 丢弃查询服务草稿 | Discard query service draft
// @Tags QueryService
// @Accept json
// @Produce json
// @Param id path int true "服务 ID | Service ID"
// @Param request body models.QueryDraftRequest true "草稿及版本 | Draft and version"
// @Success 204 "成功 | Success"
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Failure 503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /query/{id}/draft/discard [post]
// @Security BearerAuth
func (h *QueryServiceHandler) DiscardDraft(c *gin.Context) {
	var req models.QueryDraftRequest
	id, ok := draftInput(c, &req)
	if !ok {
		return
	}
	if err := h.svc.DiscardDraft(c.Request.Context(), id, tenantIDValue(c), req); err != nil {
		draftError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ReviewDraft 复核草稿的授权影响。
// @Summary 复核草稿的授权影响 | Review draft access impact
// @Tags QueryService
// @Accept json
// @Produce json
// @Param id path int true "服务 ID | Service ID"
// @Param request body models.QueryDraftRequest true "草稿及版本 | Draft and version"
// @Success 200 {object} models.QueryDraftReview
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Failure 503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update", "service.definition.publish"]
// @Router /query/{id}/draft/review [post]
// @Security BearerAuth
func (h *QueryServiceHandler) ReviewDraft(c *gin.Context) {
	var req models.QueryDraftRequest
	id, ok := draftInput(c, &req)
	if !ok {
		return
	}
	review, err := h.svc.ReviewDraft(queryProtectionContext(c), id, tenantIDValue(c), req, nil, svc.DraftAuthority{})
	if err != nil {
		draftError(c, err)
		return
	}
	c.JSON(http.StatusOK, review)
}

// PublishDraft 确认授权范围并原址发布草稿。
// @Summary 确认授权范围并原址发布草稿 | Confirm audience and publish in place
// @Description 携带复核返回的 token。扩大范围须明确确认，保留成员和应用须有各自授权权限并分别确认，公开访问另行确认。 | Supply the review token. Confirm expansion and public access separately. Retaining each audience requires its own grant permission and confirmation.
// @Tags QueryService
// @Accept json
// @Produce json
// @Param id path int true "服务 ID | Service ID"
// @Param request body models.PublishQueryDraftRequest true "草稿及版本 | Draft and version"
// @Success 204 "成功 | Success"
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Failure 503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update", "service.definition.publish"]
// @Router /query/{id}/draft/publish [post]
// @Security BearerAuth
func (h *QueryServiceHandler) PublishDraft(c *gin.Context) {
	var req models.PublishQueryDraftRequest
	id, ok := draftInput(c, &req)
	if !ok {
		return
	}
	facts, _ := commonauth.AuthContextFromGin(c)
	auth := svc.DraftAuthority{Members: authorization.HasContextPermissions(facts, serviceauthorization.PermissionServiceQueryAccessUpdate), Applications: authorization.HasContextPermissions(facts, serviceauthorization.PermissionServiceApplicationAccessUpdate)}
	if _, err := h.svc.ReviewDraft(queryProtectionContext(c), id, tenantIDValue(c), req.QueryDraftRequest, &req, auth); err != nil {
		draftError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func draftInput(c *gin.Context, body any) (uint, bool) {
	if _, _, ok := firstPartyUser(c); !ok {
		c.Status(http.StatusForbidden)
		return 0, false
	}
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return 0, false
	}
	if bindServiceDefinition(c, body) != nil {
		c.Status(http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

func draftError(c *gin.Context, err error) {
	if writeQueryParameterDefaultsError(c, err) || writeQueryProtectionError(c, err) || writeServiceVersionConflict(c, err) {
		return
	}
	switch {
	case errors.Is(err, commonapi.ErrForbidden), errors.Is(err, svc.ErrSourceDenied):
		c.Status(http.StatusForbidden)
	case errors.Is(err, commonapi.ErrNotFound):
		c.Status(http.StatusNotFound)
	case errors.Is(err, svc.ErrSourceUnavailable):
		c.Status(http.StatusServiceUnavailable)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, servicei18n.MsgInvalidQueryRequest), "error_code": "invalid_query_request"})
	}
}

func (h *QueryServiceHandler) saveDraft(c *gin.Context, id uint, d models.QueryDraftView) {
	tenant, _, ok := firstPartyUser(c)
	if !ok {
		c.Status(http.StatusForbidden)
		return
	}
	draft, err := h.svc.SaveDraft(queryProtectionContext(c), id, tenant, d)
	if err != nil {
		draftError(c, err)
		return
	}
	result, err := h.svc.GetService(id, tenant)
	if err != nil {
		draftError(c, err)
		return
	}
	result.Draft = draft
	result.ServiceOwner = serviceActor(c).Owns(tenant, result.OwnerMembershipID, result.CreatedBy)
	c.JSON(http.StatusOK, result)
}
