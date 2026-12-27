package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/doris"
	"github.com/addp/common/engine/plugins/icebergrest"
	nativeserving "github.com/addp/common/engine/plugins/native_serving"
	engineselection "github.com/addp/common/engine/selection"
	commonauth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	sysi18n "github.com/addp/system/i18n"
	"github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/middleware"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
)

type engineResponse struct {
	DorisSourceID *uint `json:"doris_source_id,omitempty"` // 0 indicates an unbound read-only replica.
	models.Engine
	NodeGrantRoot *engineplugin.EngineCatalogPath `json:"node_grant_root,omitempty"`
	Capabilities  json.RawMessage                 `json:"capabilities,omitempty"`
}

type EngineHandler struct {
	cdcSigner     *cdcSourceSigner
	cdcSourceAuth cdcCaptureSourceAuthorizer
	cdcSources    interface {
		ReadRunningCDCSource(context.Context, uint, uint) (*commonClient.CDCSourceBinding, error)
	}
	cdcTargets interface {
		ReadApprovedCDCTarget(context.Context, uint, uint) (*commonClient.ApprovedCDCTarget, error)
	}
	claimedCDCTargets interface {
		ReadClaimedCDCTarget(context.Context, uint, uint, commonClient.CDCApplyClaim) (*commonClient.ApprovedCDCTarget, error)
	}
	mysqlCDCRegistrarDirectory string
	engineService              *service.EngineService
	storageEngineService       *service.StorageEngineService
}

func NewEngineHandler(engineService *service.EngineService) *EngineHandler {
	return &EngineHandler{
		engineService:        engineService,
		storageEngineService: service.NewStorageEngineService(),
	}
}

// ListEngineTypes godoc
// @Summary      获取可注册引擎类型 | List registerable engine types
// @Description  返回由内置插件声明的引擎类型、注册展示分组、连接表单、能力和 Catalog Model；响应不包含任何连接值或凭据 | Return engine types, registration display groups, connection forms, capabilities, and Catalog Models declared by compiled plugins; no connection values or credentials are included
// @Tags         引擎管理 | Engine Management
// @Produce      json
// @Security     BearerAuth
// @Success      200 {array} engineplugin.EngineTypeDescriptor "可注册引擎类型数组 | Registerable engine type array"
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine.read"]
// @Router       /engine-types [get]
func (h *EngineHandler) ListEngineTypes(c *gin.Context) {
	descriptors, err := h.storageEngineService.ListRegisterableEngineTypes()
	if err != nil {
		commonapi.RespondError(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, descriptors)
}

// Create godoc
// @Summary      创建引擎 | Create engine
// @Description  创建新的引擎连接；声明 addp.workflow/v1 的扩展工作流引擎会在保存前探测 /health 和 /api/operators | Create a new engine connection; addp.workflow/v1 workflow extensions are probed before save
// @Tags         引擎管理 | Engine Management
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body models.EngineCreateRequest true "引擎信息，可选同时登记或关联 Doris 只读副本 | Engine with optional atomic Doris replica registration or binding"
// @Success      200 {object} models.EngineResponse "相同永久身份的幂等注册 | Idempotent registration of the same permanent identity"
// @Success      201 {object} models.EngineResponse
// @Failure      400 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse "Iceberg 和 Doris 绑定需要租户数据授权管理权限 | Iceberg and Doris bindings require tenant data authorization administration"
// @Failure      409 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine.create"]
// @Router       /engines [post]
func (h *EngineHandler) Create(c *gin.Context) {
	var req models.EngineCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		commonapi.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}

	if err := h.probeWorkflowRuntimeBeforeSave(&req); err != nil {
		commonapi.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}

	actorID, tenantID, membershipID, err := iamTenantUserMembershipActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	req.CreatedByMembershipID = &membershipID
	if (req.DorisReadOnly || req.DorisReplica != nil) && (!isDataAuthorizationAdministrator(c, tenantID) || (req.DorisReplica != nil && req.DorisReplica.EngineID != 0 && !hasTenantEnginePermission(c, tenantID, authorization.PermissionSystemEngineUpdate))) {
		h.respondWithResourceError(c, service.ErrResourceForbidden)
		return
	}
	if strings.EqualFold(strings.TrimSpace(req.EngineType), icebergrest.Type) && !isDataAuthorizationAdministrator(c, tenantID) {
		commonapi.RespondError(c, http.StatusForbidden, commoni18n.T(c, sysi18n.MsgIcebergBindingManagement))
		return
	}
	engine, created, err := h.engineService.Create(&req, actorID, tenantID)
	if err != nil {
		h.respondWithResourceError(c, err)
		return
	}

	if created {
		commonapi.RespondCreated(c, toEngineResponse(engine))
		return
	}
	commonapi.RespondSuccess(c, toEngineResponse(engine))
}

// List godoc
// @Summary      获取引擎列表 | List engines
// @Description  按当前 Tenant、引擎类型、能力分组、来源、内置状态和生命周期过滤，返回完整脱敏数组；System 管理页面在前端分页；User 与 Service Principal 使用同一契约 | Filter by current tenant, engine type, capability group, origin, builtin state, and lifecycle, then return the complete masked array; the System management page paginates client-side; users and service principals share the same contract
// @Tags         引擎管理 | Engine Management
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        engine_type query string false "引擎类型 | Engine type"
// @Param        capability_groups query string false "能力分组，逗号分隔：storage,compute,serving | Comma-separated capability groups: storage,compute,serving"
// @Param        engine_origins query string false "引擎来源，逗号分隔：general,extension | Comma-separated engine origins: general,extension"
// @Param        include_builtin query bool false "是否包含内置引擎 | Whether to include builtin engines" default(true)
// @Param        lifecycle_states query string false "生命周期，逗号分隔：active,disabled,deleting,deleted | Comma-separated lifecycle states: active,disabled,deleting,deleted" default(active)
// @Success      200 {array} models.EngineResponse "完整引擎数组 | Complete engine array"
// @Failure      400 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine.read"]
// @Router       /engines [get]
func (h *EngineHandler) List(c *gin.Context) {
	filter := service.EngineListFilter{
		EngineType:       c.Query("engine_type"),
		CapabilityGroups: splitCommaSeparatedQuery(c.Query("capability_groups")),
		EngineOrigins:    splitCommaSeparatedQuery(c.Query("engine_origins")),
		IncludeBuiltin:   c.DefaultQuery("include_builtin", "true") == "true",
		LifecycleStates:  splitCommaSeparatedQuery(c.Query("lifecycle_states")),
	}

	_, tenantID, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	engines, err := h.engineService.List(filter, tenantID)
	if err != nil {
		if errors.Is(err, service.ErrInvalidEngineLifecycle) {
			commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, sysi18n.MsgEngineLifecycleInvalid))
			return
		}
		commonapi.RespondError(c, 500, err.Error())
		return
	}
	c.JSON(http.StatusOK, toEngineResponses(engines))
}

// ListCatalogSelectors godoc
// @Summary      获取目录选择用引擎列表 | List engines for catalog selection
// @Description  仅返回当前 Tenant 可见且声明实时 Catalog Model 的引擎最小选择投影，不包含连接信息或管理字段 | Return a minimal selection projection of visible engines declaring a live Catalog Model, without connection details or management fields
// @Tags         引擎目录 | Engine Catalog
// @Produce      json
// @Security     BearerAuth
// @Param        engine_type query string false "引擎类型 | Engine type"
// @Success      200 {array} models.EngineCatalogSelector
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_catalog.read"]
// @Router       /engine-catalog/engines [get]
func (h *EngineHandler) ListCatalogSelectors(c *gin.Context) {
	_, tenantID, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	engines, err := h.engineService.List(service.EngineListFilter{
		EngineType:      c.Query("engine_type"),
		IncludeBuiltin:  true,
		LifecycleStates: []string{models.EngineLifecycleActive},
	}, tenantID)
	if err != nil {
		commonapi.RespondError(c, http.StatusInternalServerError, err.Error())
		return
	}
	selectors := make([]models.EngineCatalogSelector, 0, len(engines))
	for _, engine := range engines {
		if service.IsDorisReplica(&engine) || !hasLiveEngineCatalogCapability(&engine) {
			continue
		}
		var capabilities json.RawMessage
		if engine.Capabilities != nil && *engine.Capabilities != "" {
			capabilities = json.RawMessage(*engine.Capabilities)
		}
		selectors = append(selectors, models.EngineCatalogSelector{
			ID:               engine.ID,
			Name:             engine.Name,
			EngineType:       engine.EngineType,
			EngineOrigin:     engine.EngineOrigin,
			LifecycleState:   engine.LifecycleState,
			ConnectionStatus: engine.ConnectionStatus,
			Capabilities:     capabilities,
		})
	}
	c.JSON(http.StatusOK, selectors)
}

func hasLiveEngineCatalogCapability(engine *models.Engine) bool {
	if engine == nil {
		return false
	}
	capabilities, err := engineselection.ParseCapabilities(engine.Capabilities)
	return err == nil && capabilities != nil && capabilities.Storage != nil &&
		capabilities.Storage.Catalog != nil && capabilities.Storage.Catalog.Supported &&
		capabilities.Storage.Catalog.RealTime && capabilities.Storage.CatalogModel != nil
}

func requireLiveEngineCatalogCapability(engine *models.Engine) error {
	if hasLiveEngineCatalogCapability(engine) {
		return nil
	}
	return engineplugin.WrapEngineCatalogError(engineplugin.EngineCatalogErrorUnsupported,
		errors.New("engine has no real-time catalog capability"))
}

// ListRuntimeDescriptors godoc
// @Summary      获取引擎运行时描述列表 | List engine runtime descriptors
// @Description  返回同 Tenant 可见的脱敏控制面投影；工作流、脚本、联邦查询和 AI 推理运行时包含 protocol/host/port，数据引擎不返回 connection_info | Return same-tenant masked control-plane projections; workflow, script, federated-query, and AI inference runtimes include protocol/host/port while data engines never expose connection_info
// @Tags         运行时控制面 | Runtime Control Plane
// @Produce      json
// @Security     BearerAuth
// @Param        page query int false "页码 | Page number" default(1)
// @Param        page_size query int false "每页数量 | Page size" default(10)
// @Param        engine_type query string false "引擎类型 | Engine type"
// @Param        capability_groups query string false "能力分组，逗号分隔：storage,compute,serving | Comma-separated capability groups: storage,compute,serving"
// @Param        engine_origins query string false "引擎来源，逗号分隔：general,extension | Comma-separated engine origins: general,extension"
// @Success      200 {object} object{data=[]models.EngineRuntimeDescriptor,total=int,page=int,page_size=int}
// @Failure      400 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_descriptor.read"]
// @Router       /runtime/engine-descriptors [get]
func (h *EngineHandler) ListRuntimeDescriptors(c *gin.Context) {
	page, pageSize := commonapi.ParsePagination(c)
	filter := service.EngineListFilter{
		EngineType:       c.Query("engine_type"),
		CapabilityGroups: splitCommaSeparatedQuery(c.Query("capability_groups")),
		EngineOrigins:    splitCommaSeparatedQuery(c.Query("engine_origins")),
		IncludeBuiltin:   c.DefaultQuery("include_builtin", "true") == "true",
		LifecycleStates:  []string{models.EngineLifecycleActive},
	}
	_, tenantID, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	descriptors, total, err := h.engineService.ListRuntimeDescriptors(page, pageSize, filter, tenantID)
	if err != nil {
		commonapi.RespondError(c, http.StatusInternalServerError, err.Error())
		return
	}
	commonapi.RespondPaginated(c, descriptors, total, page, pageSize)
}

// DetectionInference godoc
// @Summary      获取目标检测推理服务地址 | Resolve the detection inference origin
// @Description  仅限 AI Workflow 租户服务。只返回唯一可用的内置推理服务地址。 | Restricted to the AI Workflow tenant service. Returns only the unique active and online built-in Inference origin.
// @Tags         运行时控制面 | Runtime Control Plane
// @Produce      json
// @Security     BearerAuth
// @Success      200 {object} object{origin=string}
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      503 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["inference.oriented_detection.execute"]
// @Router       /runtime/detection-inference [get]
func (h *EngineHandler) DetectionInference(c *gin.Context) {
	h.SemanticInference(c)
}

// PromptInference godoc
// @Summary      获取批量分割推理服务地址 | Resolve the batch segmentation inference origin
// @Description  仅限 AI Workflow 租户服务。只返回唯一可用的内置推理服务地址。 | Restricted to the AI Workflow tenant service. Returns only the unique active and online built-in Inference origin.
// @Tags         运行时控制面 | Runtime Control Plane
// @Produce      json
// @Security     BearerAuth
// @Success      200 {object} object{origin=string}
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      503 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["inference.prompt_segment.execute"]
// @Router       /runtime/prompt-inference [get]
func (h *EngineHandler) PromptInference(c *gin.Context) {
	h.SemanticInference(c)
}

// SemanticInference godoc
// @Summary      获取语义分割推理服务地址 | Resolve the semantic inference origin
// @Description  仅限 AI Workflow 租户服务。只返回唯一可用的内置推理服务地址。 | Restricted to the AI Workflow tenant service. Returns only the unique active and online built-in Inference origin.
// @Tags         运行时控制面 | Runtime Control Plane
// @Produce      json
// @Security     BearerAuth
// @Success      200 {object} object{origin=string}
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      503 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["inference.semantic_segment.execute"]
// @Router       /runtime/semantic-inference [get]
func (h *EngineHandler) SemanticInference(c *gin.Context) {
	_, tenantID, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	origin, err := h.engineService.SemanticInferenceOrigin(tenantID)
	if err != nil {
		commonapi.RespondError(c, http.StatusServiceUnavailable, commoni18n.T(c, sysi18n.MsgEngineCatalogEngineUnavailable))
		return
	}
	c.JSON(http.StatusOK, gin.H{"origin": origin})
}

// GetRuntimeDescriptor godoc
// @Summary      获取引擎运行时描述 | Get engine runtime descriptor
// @Description  返回单个同 Tenant Engine Instance 的脱敏控制面投影，不返回数据引擎明文连接 | Return one same-tenant masked Engine Instance control-plane projection without data-engine plaintext connection details
// @Tags         运行时控制面 | Runtime Control Plane
// @Produce      json
// @Security     BearerAuth
// @Param        id path int true "引擎ID | Engine ID"
// @Success      200 {object} models.EngineRuntimeDescriptor{version=int64} "单项引擎描述及 System 登记版本 | Engine descriptor with its System record revision"
// @Failure      400 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      404 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_descriptor.read"]
// @Router       /runtime/engine-descriptors/{id} [get]
func (h *EngineHandler) GetRuntimeDescriptor(c *gin.Context) {
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	_, tenantID, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	descriptor, err := h.engineService.GetRuntimeDescriptor(id, tenantID)
	if err != nil {
		h.respondWithResourceError(c, err)
		return
	}
	commonapi.RespondSuccess(c, descriptor)
}

// CheckCDCSource godoc
// @Summary 核对 CDC 捕获源身份 | Check CDC capture source identity
// @Description 仅同租户 addp-transfer 可核对捕获代次已登记的源身份；只返回当前可用性与身份的匹配结果，不连接源库 | Only the tenant addp-transfer client can check a captured source identity. Returns a match against an available registered engine without opening a database connection.
// @Tags 运行时控制面 | Runtime Control Plane
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "源引擎 ID | Source engine ID"
// @Param request body commonClient.CDCSourceCheck true "捕获代次源身份 | Frozen capture source identity"
// @Success 200 {object} commonClient.CDCSourceCheckResult
// @Failure 400,401,403,404,500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_descriptor.read"]
// @Router /runtime/engine-descriptors/{id}/cdc-source-check [post]
func (h *EngineHandler) CheckCDCSource(c *gin.Context) {
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	_, tenant, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	var req commonClient.CDCSourceCheck
	if err := c.ShouldBindJSON(&req); err != nil {
		commonapi.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}
	engine, err := h.engineService.GetByID(id, tenant)
	if err != nil {
		h.respondWithResourceError(c, err)
		return
	}
	db, fingerprint := engineplugin.CDCSourceIdentity(engine.EngineType, engineplugin.ConnectionInfo(engine.ConnectionInfo), req.Database)
	commonapi.RespondSuccess(c, commonClient.CDCSourceCheckResult{Matched: engineselection.IsAvailable(engine) && req.Provider == engine.EngineType && req.Database == db && req.Fingerprint == fingerprint})
}

func splitCommaSeparatedQuery(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		if value := strings.TrimSpace(part); value != "" {
			values = append(values, value)
		}
	}
	return values
}

// GetByID godoc
// @Summary      获取引擎详情 | Get engine detail
// @Description  User 返回脱敏连接信息；具有 system.engine.read 的 Tenant Service Principal 返回同租户连接信息；iServer 密码仅向 Service 返回，Iceberg 凭据仅向 Meta 返回 | Return masked details to users and same-tenant details to authorized service principals. iServer credentials are restricted to Service and Iceberg credentials to Meta
// @Tags         引擎管理 | Engine Management
// @Produce      json
// @Security     BearerAuth
// @Param        id path int true "引擎ID | Engine ID"
// @Success      200 {object} models.EngineResponse
// @Failure      400 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      404 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine.read"]
// @Router       /engines/{id} [get]
func (h *EngineHandler) GetByID(c *gin.Context) {
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}

	_, tenantID, principalType, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	var engine *models.Engine
	if principalType == "service_principal" {
		auth, _ := middleware.IAMAuthContextFromGin(c)
		clientID := ""
		if auth.Client.ClientID != nil {
			clientID = *auth.Client.ClientID
		}
		engine, err = h.engineService.GetForServiceDetail(c.Request.Context(), id, tenantID, clientID)
	} else {
		engine, err = h.engineService.GetByID(id, tenantID)
	}
	if err != nil {
		h.respondWithResourceError(c, err)
		return
	}

	commonapi.RespondSuccess(c, toEngineDetailResponse(engine))
}

// Update godoc
// @Summary      更新引擎 | Update engine
// @Description  同一实际引擎搬迁时可确认后修改连接地址并保留 ID 与引用；新地址不得被其他引擎占用 | Confirm a move of the same physical engine to update its address while preserving its ID and references; the new address must be unoccupied
// @Tags         引擎管理 | Engine Management
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path int true "引擎ID | Engine ID"
// @Param        request body models.EngineUpdateRequest true "更新引擎，可关联 Doris 只读副本 | Update engine with optional Doris replica binding"
// @Success      200 {object} models.EngineResponse
// @Failure      400 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse "Iceberg 和 Doris 绑定需要租户数据授权管理权限 | Iceberg and Doris bindings require tenant data authorization administration"
// @Failure      404 {object} models.ErrorResponse
// @Failure      409 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine.update"]
// @Router       /engines/{id} [put]
func (h *EngineHandler) Update(c *gin.Context) {
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}

	var req models.EngineUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		commonapi.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}

	actorID, tenantID, err := iamTenantUserActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	if req.ConnectionInfo != nil && !h.allowManagedConnection(c, id, tenantID) {
		return
	}
	if req.DorisReplica != nil && (!isDataAuthorizationAdministrator(c, tenantID) || (req.DorisReplica.EngineID == 0 && !hasTenantEnginePermission(c, tenantID, authorization.PermissionSystemEngineCreate))) {
		h.respondWithResourceError(c, service.ErrResourceForbidden)
		return
	}
	engine, err := h.engineService.UpdateWithReplica(id, tenantID, actorID, &req)
	if err != nil {
		h.respondWithResourceError(c, err)
		return
	}

	commonapi.RespondSuccess(c, toEngineResponse(engine))
}

// EnableSpatialWorkspace godoc
// @Summary      启用空间工作区 | Enable spatial workspace
// @Description  通过已绑定的 SuperMap 工作流运行时对 PostgreSQL 引擎执行高危启用动作，并根据 kind 初始化 SuperMap SDX+ for PostGIS 或 SuperMap SDX+ for PostgreSQL 空间工作区。| Trigger the bound SuperMap workflow runtime to initialize the SuperMap SDX+ for PostGIS or SuperMap SDX+ for PostgreSQL workspace selected by kind on a PostgreSQL engine.
// @Tags         引擎管理 | Engine Management
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path int true "引擎ID | Engine ID"
// @Param        ecosystem path string true "空间工作区生态 | Spatial workspace ecosystem"
// @Param        kind path string true "空间工作区类型 | Spatial workspace kind"
// @Success      200 {object} models.EngineResponse
// @Failure      400 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      404 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine.execute"]
// @Router       /engines/{id}/spatial-workspaces/{ecosystem}/{kind}/enable [post]
func (h *EngineHandler) EnableSpatialWorkspace(c *gin.Context) {
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}

	ecosystem := strings.ToLower(strings.TrimSpace(c.Param("ecosystem")))
	kind := strings.ToLower(strings.TrimSpace(c.Param("kind")))
	if ecosystem == "" || kind == "" {
		commonapi.RespondError(c, http.StatusBadRequest, "空间工作区生态和类型不能为空")
		return
	}

	_, tenantID, err := iamTenantUserActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	engine, err := h.engineService.EnableSpatialWorkspace(c.Request.Context(), id, ecosystem, kind, tenantID)
	if err != nil {
		h.respondWithResourceError(c, err)
		return
	}

	commonapi.RespondSuccess(c, toEngineResponse(engine))
}

// CreateDeletionAssessment godoc
// @Summary      评估删除引擎的影响 | Assess engine deletion impact
// @Description  在不改变引擎生命周期的前提下，请各 owner 模块扫描任务、服务、运行执行和派生产物影响 | Ask owner modules to scan task, service, running execution, and derived artifact impact without changing the engine lifecycle
// @Tags         引擎管理 | Engine Management
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path int true "引擎ID | Engine ID"
// @Param        request body models.EngineDeletionAssessmentRequest true "幂等请求标识和外部产物策略 | Idempotency request ID and external artifact policy"
// @Success      202 {object} models.EngineDeletionAssessmentResponse
// @Failure      400 {object} models.ErrorResponse
// @Failure      404 {object} models.ErrorResponse
// @Failure      409 {object} models.ErrorResponse
// @Failure      503 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine.delete"]
// @Router       /engines/{id}/deletion-assessments [post]
func (h *EngineHandler) CreateDeletionAssessment(c *gin.Context) {
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	actorID, tenantID, err := iamTenantUserActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	var req models.EngineDeletionAssessmentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, commoni18n.MsgInvalidParams))
		return
	}
	assessmentID, err := h.engineService.CreateDeletionAssessment(cleanupUserContext(c), req.RequestID, id, tenantID, actorID, req.ExternalArtifactPolicy)
	if err != nil {
		h.respondWithResourceError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, models.EngineDeletionAssessmentResponse{AssessmentID: assessmentID})
}

// GetDeletionAssessment godoc
// @Summary      查询删除引擎影响评估 | Get engine deletion impact assessment
// @Tags         引擎管理 | Engine Management
// @Produce      json
// @Security     BearerAuth
// @Param        id path int true "引擎ID | Engine ID"
// @Param        assessment_id path string true "影响评估ID | Impact assessment ID"
// @Success      200 {object} models.TaskStatusResponse
// @Failure      400 {object} models.ErrorResponse
// @Failure      404 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine.delete"]
// @Router       /engines/{id}/deletion-assessments/{assessment_id} [get]
func (h *EngineHandler) GetDeletionAssessment(c *gin.Context) {
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	reader, err := cleanupReader(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	assessment, err := h.engineService.GetDeletionAssessment(c.Request.Context(), id, c.Param("assessment_id"), reader)
	if err != nil {
		h.respondWithResourceError(c, err)
		return
	}
	commonapi.RespondSuccess(c, assessment)
}

// Delete godoc
// @Summary      删除引擎 | Delete engine
// @Description  必须引用已完成的影响评估并提交与引擎名称一致的确认文本；确认后引擎进入 deleting 并执行权威复扫 | Requires a completed impact assessment and a confirmation token equal to the engine name; the engine then enters deleting and performs an authoritative rescan
// @Tags         引擎管理 | Engine Management
// @Produce      json
// @Security     BearerAuth
// @Param        id path int true "引擎ID | Engine ID"
// @Param        request body models.EngineDeleteRequest true "评估引用、确认文本与外部产物策略 | Assessment reference, confirmation token, and external artifact policy"
// @Success      202 {object} object{message=string,engine=models.EngineResponse}
// @Failure      400 {object} models.ErrorResponse
// @Failure      404 {object} models.ErrorResponse
// @Failure      409 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine.delete"]
// @Router       /engines/{id} [delete]
func (h *EngineHandler) Delete(c *gin.Context) {
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}

	actorID, tenantID, err := iamTenantUserActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	var req models.EngineDeleteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		commonapi.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}
	engine, err := h.engineService.BeginDeletion(cleanupUserContext(c), id, tenantID, actorID, &req)
	if err != nil {
		h.respondWithResourceError(c, err)
		return
	}

	c.JSON(http.StatusAccepted, gin.H{
		"message": commoni18n.T(c, sysi18n.MsgEngineDeletionStarted),
		"engine":  toEngineResponse(engine),
	})
}

// Restore godoc
// @Summary      恢复已删除引擎 | Restore deleted engine
// @Description  确认仍为同一实际引擎并提交完整连接配置和新凭据，沿用原永久 ID；地址不得被其他引擎占用 | Confirm the same physical engine and restore it with complete connection details and fresh credentials while retaining its permanent ID; the address must be unoccupied
// @Tags         引擎管理 | Engine Management
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path int true "引擎ID | Engine ID"
// @Param        request body models.EngineRestoreRequest true "恢复信息 | Restore info"
// @Success      200 {object} models.EngineResponse
// @Failure      400 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse "Iceberg 和 Doris 绑定需要租户数据授权管理权限 | Iceberg and Doris bindings require tenant data authorization administration"
// @Failure      404 {object} models.ErrorResponse
// @Failure      409 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine.update"]
// @Router       /engines/{id}/restore [post]
func (h *EngineHandler) Restore(c *gin.Context) {
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	var req models.EngineRestoreRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		commonapi.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}
	actorID, tenantID, err := iamTenantUserActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	if !h.allowManagedConnection(c, id, tenantID) {
		return
	}
	engine, err := h.engineService.Restore(id, tenantID, actorID, &req)
	if err != nil {
		h.respondWithResourceError(c, err)
		return
	}
	commonapi.RespondSuccess(c, toEngineResponse(engine))
}

func isDataAuthorizationAdministrator(c *gin.Context, tenant uint) bool {
	return hasTenantEnginePermission(c, tenant, authorization.PermissionSystemEngineAccessDelegationCreate)
}
func hasTenantEnginePermission(c *gin.Context, tenant uint, permission string) bool {
	id := strconv.FormatUint(uint64(tenant), 10)
	for _, scope := range commonauth.RolePermissionScopes(c, permission) {
		if scope.Type == "tenant" && scope.TenantID != nil && *scope.TenantID == id {
			return true
		}
	}
	return false
}

// Changing a catalog binding changes which objects can be granted independently.
// Use the existing tenant data-authorization administrator permission.
func (h *EngineHandler) allowManagedConnection(c *gin.Context, id, tenant uint) bool {
	if isDataAuthorizationAdministrator(c, tenant) {
		return true
	}
	engine, err := h.engineService.GetByID(id, tenant)
	if err != nil {
		h.respondWithResourceError(c, err)
		return false
	}
	if service.IsDorisReplica(engine) {
		h.respondWithResourceError(c, service.ErrResourceForbidden)
		return false
	}
	if engine.EngineType == icebergrest.Type {
		commonapi.RespondError(c, http.StatusForbidden, commoni18n.T(c, sysi18n.MsgIcebergBindingManagement))
		return false
	}
	return true
}

func (h *EngineHandler) respondWithResourceError(c *gin.Context, err error) {
	var overlap *repository.WarehouseOverlap
	var grantConflict *engineaccess.WarehouseGrantConflict
	switch {
	case errors.Is(err, service.ErrDorisReplica):
		commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, sysi18n.MsgDorisReplica))
	case errors.As(err, &grantConflict):
		commonapi.RespondError(c, http.StatusConflict, commoni18n.TWithData(c, sysi18n.MsgIcebergGrantConflict, map[string]interface{}{"Path": grantConflict.Path}))
	case errors.As(err, &overlap):
		commonapi.RespondError(c, http.StatusConflict, commoni18n.TWithData(c, sysi18n.MsgIcebergBindingOverlap, map[string]interface{}{"Catalog": overlap.Catalog, "Bucket": overlap.Bucket, "Prefix": overlap.Prefix}))
	case errors.Is(err, commonClient.ErrExecutionOwnerUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error_code": "execution_owner_unavailable", "error": commoni18n.T(c, commoni18n.MsgAuthorizationServiceUnavailable)})
	case errors.Is(err, service.ErrResourceNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, commonapi.ErrForbidden), errors.Is(err, service.ErrResourceForbidden):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrBuiltinResourceImmutable):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrUnsupportedEngineType):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrSpatialWorkspaceNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, service.ErrEngineAddressConflict):
		commonapi.RespondError(c, http.StatusConflict, commoni18n.T(c, sysi18n.MsgEngineAddressConflict))
	case errors.Is(err, service.ErrEngineRelocationUnconfirmed):
		commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, sysi18n.MsgEngineRelocationUnconfirmed))
	case errors.Is(err, service.ErrEngineDeleting):
		commonapi.RespondError(c, http.StatusConflict, commoni18n.T(c, sysi18n.MsgEngineDeleting))
	case errors.Is(err, service.ErrEngineDeleted):
		commonapi.RespondError(c, http.StatusConflict, commoni18n.T(c, sysi18n.MsgEngineDeleted))
	case errors.Is(err, service.ErrEngineVersionConflict):
		c.JSON(http.StatusConflict, gin.H{
			"error":      commoni18n.T(c, sysi18n.MsgEngineVersionConflict),
			"error_code": "resource_version_conflict",
		})
	case errors.Is(err, service.ErrInvalidEngineLifecycle):
		commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, sysi18n.MsgEngineLifecycleInvalid))
	case errors.Is(err, service.ErrInvalidArtifactPolicy):
		commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, sysi18n.MsgEngineArtifactPolicyInvalid))
	case errors.Is(err, service.ErrEngineCleanupUnavailable):
		commonapi.RespondError(c, http.StatusServiceUnavailable, commoni18n.T(c, sysi18n.MsgEngineCleanupUnavailable))
	case errors.Is(err, service.ErrDeletionAssessmentInvalid):
		commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, sysi18n.MsgEngineDeletionAssessmentInvalid))
	case errors.Is(err, service.ErrDeletionConfirmation):
		commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, sysi18n.MsgEngineDeletionConfirmationInvalid))
	case errors.Is(err, service.ErrDeletionAssessmentPending):
		commonapi.RespondError(c, http.StatusConflict, commoni18n.T(c, sysi18n.MsgEngineDeletionAssessmentPending))
	case errors.Is(err, service.ErrDeletionAssessmentExpired):
		commonapi.RespondError(c, http.StatusConflict, commoni18n.T(c, sysi18n.MsgEngineDeletionAssessmentExpired))
	case errors.Is(err, service.ErrDeletionImpactChanged):
		commonapi.RespondError(c, http.StatusConflict, commoni18n.T(c, sysi18n.MsgEngineDeletionImpactChanged))
	case errors.Is(err, service.ErrDeletionRunningExecutions):
		commonapi.RespondError(c, http.StatusConflict, commoni18n.T(c, sysi18n.MsgEngineDeletionRunningExecutions))
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.ErrorMessage(c, err)})
	}
}

// TestConnection 测试存储引擎连接（用户手动触发，同步返回结果）
// @Summary      测试已有引擎连接 | Test existing engine connection
// @Tags         引擎管理 | Engine Management
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        id path int true "引擎ID | Engine ID"
// @Param        request body models.EngineConnectionTestRequest false "临时连接配置 | Temporary connection info"
// @Success      200 {object} models.EngineConnectionTestResponse
// @Failure      400 {object} models.ErrorResponse
// @Failure      404 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine.execute"]
// @Router       /engines/{id}/test [post]
func (h *EngineHandler) TestConnection(c *gin.Context) {
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}

	var req models.EngineConnectionTestRequest
	var override *models.ConnectionInfo
	if c.Request.Body != nil && c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			commonapi.RespondError(c, http.StatusBadRequest, err.Error())
			return
		}
		override = req.ConnectionInfo
	}

	_, tenantID, err := iamTenantUserActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	if override != nil && !h.allowManagedConnection(c, id, tenantID) {
		return
	}
	engine, err := h.engineService.BuildConnectionTestEngine(id, tenantID, override)
	if err != nil {
		h.respondWithResourceError(c, err)
		return
	}

	probe, err := h.testEngineConnection(engine)
	if err != nil {
		if override == nil {
			h.engineService.RecordConnectionStatusForAddress(id, engine.IdentityKey, "offline", err.Error(), "")
		}

		commonapi.RespondSuccess(c, gin.H{
			"success": false,
			"message": "连接失败",
			"error":   commoni18n.ErrorMessage(c, err),
		})
		return
	}

	if override == nil {
		h.engineService.RecordSuccessfulConnectionTest(engine, probe.ServerVersion)
	}

	commonapi.RespondSuccess(c, gin.H{
		"success": true,
		"message": "连接成功",
		"probe":   probe,
	})
}

// TestConnectionBeforeCreate 创建前测试连接
// @Summary      创建前测试连接 | Test connection before create
// @Tags         引擎管理 | Engine Management
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body models.EngineCreateRequest true "引擎信息 | Engine info"
// @Success      200 {object} models.EngineConnectionTestResponse
// @Failure      400 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine.execute"]
// @Router       /engines/test-connection [post]
func (h *EngineHandler) TestConnectionBeforeCreate(c *gin.Context) {
	var req models.EngineCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		commonapi.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}

	// 构建临时资源对象用于测试
	engine := &models.Engine{
		EngineType:     req.EngineType,
		EngineOrigin:   req.EngineOrigin,
		Name:           req.Name,
		ConnectionInfo: req.ConnectionInfo,
		Capabilities:   req.Capabilities,
	}

	probe, err := h.testEngineConnection(engine)
	if err != nil {
		commonapi.RespondSuccess(c, gin.H{
			"success": false,
			"message": "连接失败",
			"error":   commoni18n.ErrorMessage(c, err),
		})
		return
	}

	commonapi.RespondSuccess(c, gin.H{
		"success": true,
		"message": "连接成功",
		"probe":   probe,
	})
}

func (h *EngineHandler) testEngineConnection(engine *models.Engine) (*models.EngineConnectionProbe, error) {
	if h.storageEngineService.ShouldProbeWorkflowRuntime(engine) {
		operatorCount, err := h.storageEngineService.ProbeWorkflowRuntimeContract(engine)
		if err != nil {
			return nil, err
		}
		return &models.EngineConnectionProbe{
			RuntimeProtocol: engineplugin.WorkflowRuntimeAPIAddpV1,
			OperatorsCount:  &operatorCount,
		}, nil
	}
	result, err := h.storageEngineService.ProbeConnection(engine)
	if err != nil {
		return nil, err
	}
	return &models.EngineConnectionProbe{ServerVersion: result.ServerVersion}, nil
}

func (h *EngineHandler) probeWorkflowRuntimeBeforeSave(req *models.EngineCreateRequest) error {
	if req == nil {
		return nil
	}
	engine := &models.Engine{
		EngineType:     req.EngineType,
		EngineOrigin:   req.EngineOrigin,
		Name:           req.Name,
		ConnectionInfo: req.ConnectionInfo,
		Capabilities:   req.Capabilities,
	}
	if !h.storageEngineService.ShouldProbeWorkflowRuntime(engine) {
		return nil
	}
	_, err := h.testEngineConnection(engine)
	return err
}

func toEngineResponses(engines []models.Engine) []engineResponse {
	responses := make([]engineResponse, 0, len(engines))
	for i := range engines {
		responses = append(responses, toEngineResponse(&engines[i]))
	}
	return responses
}

func toEngineResponse(engine *models.Engine) engineResponse {
	engineCopy := *engine
	if engineCopy.Capabilities != nil && *engineCopy.Capabilities != "" {
		engineCopy.CapabilitiesView = service.BuildCapabilitiesView(engineCopy.Capabilities, engineCopy.EngineType)
	}
	response := engineResponse{Engine: engineCopy, DorisSourceID: service.DorisSourceID(engine)}
	if service.IsDorisReplica(engine) {
		if response.DorisSourceID == nil {
			response.DorisSourceID = new(uint)
		}
		response.ConnectionInfo = maps.Clone(engine.ConnectionInfo)
		delete(response.ConnectionInfo, doris.ReplicaSourceKey)
	}
	if root, ok := authorizationfacts.NavigationRoot(engine.EngineType, engine.ID); ok && response.DorisSourceID == nil {
		response.NodeGrantRoot = &root
	}
	if engine.Capabilities != nil && *engine.Capabilities != "" {
		response.Capabilities = json.RawMessage(*engine.Capabilities)
	}
	return response
}

func toEngineDetailResponse(engine *models.Engine) engineResponse {
	return toEngineResponse(engine)
}

// ListEngineCatalogChildren 列出指定引擎的实时 catalog 子节点。
// @Summary 列出实时 catalog 子节点 | List live catalog children
// @Description 基于声明了实时目录能力的引擎连接信息浏览真实 catalog。请求空 path 返回显性结构 root；不支持目录的引擎返回 422。| Browse a real catalog using an engine declaring live catalog capability. An empty path returns the structural root; engines without catalog support return 422.
// @Tags 引擎目录 | Engine Catalog
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "引擎ID | Engine ID"
// @Param request body models.EngineCatalogListChildrenRequest true "Catalog 路径请求 | Catalog path request"
// @Success 200 {object} models.EngineCatalogListChildrenResponse
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 404 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @Failure 422 {object} models.ErrorResponse "引擎不支持实时目录 | Engine does not support a live catalog"
// @Failure 502 {object} models.ErrorResponse
// @Failure 503 {object} models.ErrorResponse
// @Failure 504 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_catalog.read"]
// @Router /engines/{id}/catalog/children [post]
func (h *EngineHandler) ListEngineCatalogChildren(c *gin.Context) {
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}

	var req models.EngineCatalogListChildrenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		commonapi.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}

	_, tenantID, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	engine, err := h.engineService.GetForConnection(id, tenantID)
	if err != nil {
		h.respondWithResourceError(c, err)
		return
	}
	if err := requireLiveEngineCatalogCapability(engine); err != nil {
		respondEngineCatalogProviderError(c, err)
		return
	}

	nodes, err := h.storageEngineService.ListEngineCatalogChildren(c.Request.Context(), engine, req)
	if err != nil {
		respondEngineCatalogProviderError(c, err)
		return
	}

	commonapi.RespondSuccess(c, models.EngineCatalogListChildrenResponse{Nodes: nodes})
}

// DescribeEngineCatalogFacts 返回指定实时 catalog 叶子的结构事实。
// @Summary 获取实时 catalog 叶子事实 | Describe live catalog leaf facts
// @Description 从声明了实时目录能力的引擎读取一个 catalog 叶子的结构事实；不支持目录的引擎返回 422。| Read facts for a catalog leaf from an engine declaring live catalog capability; engines without catalog support return 422.
// @Tags 引擎目录 | Engine Catalog
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "引擎ID | Engine ID"
// @Param request body models.EngineCatalogDescribeFactsRequest true "Catalog 叶子路径 | Catalog leaf path"
// @Success 200 {object} plugin.EngineCatalogFacts
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 404 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @Failure 422 {object} models.ErrorResponse "引擎不支持实时目录 | Engine does not support a live catalog"
// @Failure 502 {object} models.ErrorResponse
// @Failure 503 {object} models.ErrorResponse
// @Failure 504 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_catalog.read"]
// @Router /engines/{id}/catalog/facts [post]
func (h *EngineHandler) DescribeEngineCatalogFacts(c *gin.Context) {
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	var req models.EngineCatalogDescribeFactsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		commonapi.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}
	_, tenantID, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	engine, err := h.engineService.GetForConnection(id, tenantID)
	if err != nil {
		h.respondWithResourceError(c, err)
		return
	}
	if err := requireLiveEngineCatalogCapability(engine); err != nil {
		respondEngineCatalogProviderError(c, err)
		return
	}
	facts, err := h.storageEngineService.DescribeEngineCatalogFacts(c.Request.Context(), engine, req)
	if err != nil {
		respondEngineCatalogProviderError(c, err)
		return
	}
	commonapi.RespondSuccess(c, facts)
}

// RuntimeEngineRegistrationRequest 是内置 Engine Runtime 的平台注册请求。
type RuntimeEngineRegistrationRequest struct {
	EngineType     string                 `json:"engine_type" binding:"required"`
	Name           string                 `json:"name" binding:"required"`
	Description    string                 `json:"description"`
	ConnectionInfo map[string]interface{} `json:"connection_info" binding:"required"`
	Capabilities   *models.JSONString     `json:"capabilities"`
	IsBuiltin      bool                   `json:"is_builtin"` // 是否为内置引擎（对所有租户可见）
}

// RegisterRuntimeEngine godoc
// @Summary      注册内置 Engine Runtime | Register built-in engine runtime
// @Description  平台 Service Principal 注册自身内置 Runtime；同地址重复注册沿用原 ID 并刷新经过校验的能力声明，保留管理员设置及最新连接观测，再异步检测连接 | A platform service principal registers its runtime; repeat registration keeps the ID and refreshes validated capabilities while preserving administrator settings and connectivity observations, then checks connectivity asynchronously
// @Tags         运行时注册 | Runtime Registry
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body RuntimeEngineRegistrationRequest true "Runtime 注册信息 | Runtime registration"
// @Success      202 {object} object{success=bool,message=string,engine_id=int,engine_type=string}
// @Failure      400 {object} models.ErrorResponse
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      409 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.runtime_registry.update"]
// @Router       /runtime/engines [post]
func (h *EngineHandler) RegisterRuntimeEngine(c *gin.Context) {
	var req RuntimeEngineRegistrationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		commonapi.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}

	registrar := ""
	if req.IsBuiltin {
		registrar = service.WorkflowRegistrar(req.EngineType)
	}
	if strings.EqualFold(strings.TrimSpace(req.EngineType), nativeserving.Type) {
		if req.EngineType != nativeserving.Type || !req.IsBuiltin {
			respondIAMError(c, commonapi.ErrForbidden)
			return
		}
		registrar = "addp-service"
	}
	// AI Workflow may only register its own built-in runtime. Reserve the canonical
	// type on this platform endpoint even for requests claiming to be extensions.
	aiType := strings.EqualFold(strings.TrimSpace(req.EngineType), service.AIWorkflowType)
	if registrar != service.AIWorkflowRegistrar && (aiType || iamServiceHasClient(c, service.AIWorkflowRegistrar) == nil) {
		respondIAMError(c, commonapi.ErrForbidden)
		return
	}
	if registrar != "" && iamServiceHasClient(c, registrar) != nil {
		respondIAMError(c, commonapi.ErrForbidden)
		return
	}

	fmt.Printf("[RegisterEngine] 📥 收到引擎注册请求: type=%s, name=%s\n", req.EngineType, req.Name)

	if err := h.engineService.ValidateSystemEngineRegistration(req.EngineType, req.Capabilities); err != nil {
		commonapi.RespondError(c, http.StatusBadRequest, err.Error())
		return
	}

	// 1. Runtime 可以声明稳定的可达服务名；未声明时才使用请求来源地址。
	requestedHost, _ := req.ConnectionInfo["host"].(string)
	requestedHost = strings.TrimSpace(requestedHost)
	if requestedHost == "" {
		clientIP := c.ClientIP()
		if clientIP == "::1" || clientIP == "127.0.0.1" || clientIP == "localhost" {
			requestedHost = "localhost"
		} else {
			requestedHost = clientIP
		}
	}
	req.ConnectionInfo["host"] = requestedHost
	fmt.Printf("[RegisterEngine] 🌐 Runtime advertised host: %s\n", requestedHost)

	// 2. 按永久身份键幂等注册；重复注册沿用原 ID，不覆盖 disabled 管理状态。
	newEngine := models.Engine{
		Name:                   req.Name,
		EngineType:             req.EngineType,
		EngineOrigin:           "extension",
		Description:            req.Description,
		ConnectionInfo:         req.ConnectionInfo,
		Capabilities:           req.Capabilities,
		LifecycleState:         models.EngineLifecycleActive,
		ExternalArtifactPolicy: models.ExternalArtifactPolicyDelete,
		IsBuiltin:              req.IsBuiltin,
		RuntimeRegistrar:       registrar,
		TenantID:               nil,
		ConnectionStatus:       models.EngineConnectionUnknown,
	}
	engine, created, err := h.engineService.CreateEngine(&newEngine)
	if err != nil {
		fmt.Printf("[RegisterEngine] ❌ 注册引擎失败: %v\n", err)
		h.respondWithResourceError(c, err)
		return
	}
	fmt.Printf("[RegisterEngine] ✅ 引擎注册成功，ID=%d, created=%v\n", engine.ID, created)

	// 3. 异步触发连接检查
	fmt.Printf("[RegisterEngine] 🔍 触发异步连接测试...\n")
	if engine.LifecycleState != models.EngineLifecycleActive {
		fmt.Printf("[RegisterEngine] ⏭️  引擎当前为 %s，不触发连接检查\n", engine.LifecycleState)
	} else if err := h.engineService.AsyncCheckConnection(engine.ID); err != nil {
		// 连接检查失败不影响注册成功，只记录日志
		fmt.Printf("[RegisterEngine] ⚠️  触发连接检查失败: %v\n", err)
	} else {
		fmt.Printf("[RegisterEngine] ✅ 异步连接测试已启动\n")
	}

	c.JSON(http.StatusAccepted, gin.H{
		"success":     true,
		"message":     "引擎注册成功，连接检查已启动",
		"engine_id":   engine.ID,
		"engine_type": req.EngineType,
	})
}

// PrepareCDCTarget godoc
// @Summary 准备 CDC 获批目标 | Prepare an approved CDC target
// @Description 复核 Transfer 逐表批准和位点设施；MySQL 由 System 独立登记批准绑定，仅返回准备结果 | Recheck Transfer approval and target facilities. System independently registers the approved MySQL binding. Only readiness is returned.
// @Tags 运行时控制面 | Runtime Control Plane
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "任务 ID | Task ID"
// @Param request body commonClient.CDCTargetCheck true "任务绑定和启动阶段 | Task binding and capture phase"
// @Success 200 {object} commonClient.CDCTargetCheckResult
// @Failure 400,401,403,404,409,503 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.transfer_cdc_target.execute"]
// @Router /runtime/cdc-tasks/{id}/target-prepare [post]
func (h *EngineHandler) PrepareCDCTarget(c *gin.Context) {
	task, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	_, tenant, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	var req commonClient.CDCTargetCheck
	if err := commonapi.BindOptionalJSONStrict(c, &req); err != nil || binding.Validator.ValidateStruct(&req) != nil {
		commonapi.RespondError(c, 400, commoni18n.T(c, "system.cdc_target.invalid"))
		return
	}
	if h.cdcTargets == nil {
		commonapi.RespondError(c, 503, commoni18n.T(c, "system.cdc_target.unavailable"))
		return
	}
	ctx := c.Request.Context()
	read := func(ctx context.Context) *commonClient.ApprovedCDCTarget {
		v, err := h.cdcTargets.ReadApprovedCDCTarget(ctx, tenant, task)
		if err != nil {
			status, _ := commonClient.TenantAPIStatusCode(err)
			if status == 403 || status == 404 {
				commonapi.RespondError(c, 403, commoni18n.T(c, "system.cdc_target.denied"))
			} else {
				commonapi.RespondError(c, 503, commoni18n.T(c, "system.cdc_target.unavailable"))
			}
			return nil
		}
		if v.HasCapture != (req.Phase == "resume") || v.DefinitionHash != req.DefinitionHash || v.ApplyIdentity != req.ApplyIdentity || v.EngineVersion != req.EngineVersion || !v.ExpiresAt.After(time.Now()) {
			commonapi.RespondError(c, 403, commoni18n.T(c, "system.cdc_target.changed"))
			return nil
		}
		return v
	}
	binding := read(ctx)
	if binding == nil {
		return
	}
	probeCtx, cancel := context.WithDeadline(ctx, binding.ExpiresAt)
	defer cancel()
	engine, err := h.engineService.GetForConnection(binding.EngineID, tenant)
	if err != nil {
		commonapi.RespondError(c, 503, commoni18n.T(c, "system.cdc_target.unavailable"))
		return
	}
	if engine.Version != binding.EngineVersion || !engineselection.IsAvailable(engine) {
		commonapi.RespondError(c, 409, commoni18n.T(c, "system.cdc_target.engine_changed"))
		return
	}
	provider, err := engineplugin.Get(engine.EngineType)
	checker, ok := provider.(engineplugin.CDCTargetChecker)
	if err != nil || !ok {
		commonapi.RespondError(c, 503, commoni18n.T(c, "system.cdc_target.probe_failed"))
		return
	}
	probeErr := checker.CheckCDCTarget(probeCtx, engineplugin.ConnectionInfo(engine.ConnectionInfo), binding.Namespace, binding.Table, req.Phase == "initial")
	latest := read(ctx)
	if latest == nil {
		return
	}
	if *latest != *binding {
		commonapi.RespondError(c, 409, commoni18n.T(c, "system.cdc_target.changed"))
		return
	}
	descriptor, err := h.engineService.GetRuntimeDescriptor(binding.EngineID, tenant)
	if err != nil || descriptor.Version != binding.EngineVersion || !engineselection.IsAvailable(descriptor.AsEngine()) {
		commonapi.RespondError(c, 409, commoni18n.T(c, "system.cdc_target.engine_changed"))
		return
	}
	if !binding.ExpiresAt.After(time.Now()) {
		commonapi.RespondError(c, 403, commoni18n.T(c, "system.cdc_target.changed"))
		return
	}
	if errors.Is(probeErr, engineplugin.ErrCDCTargetExists) {
		commonapi.RespondError(c, 409, commoni18n.T(c, "system.cdc_target.exists"))
		return
	}
	if probeErr != nil {
		commonapi.RespondError(c, 503, commoni18n.T(c, "system.cdc_target.probe_failed"))
		return
	}
	if engine.EngineType == "mysql" {
		if err := service.RegisterMySQLCDCTarget(probeCtx, h.mysqlCDCRegistrarDirectory, engineplugin.ConnectionInfo(engine.ConnectionInfo), binding); err != nil {
			commonapi.RespondError(c, 503, commoni18n.T(c, "system.cdc_target.registration_failed"))
			return
		}
		// Registration is only a copy of the approval. A concurrent revocation
		// must also prevent a successful start response.
		current := read(ctx)
		if current == nil {
			return
		}
		if *current != *binding {
			commonapi.RespondError(c, 409, commoni18n.T(c, "system.cdc_target.changed"))
			return
		}
	}
	c.Header("Cache-Control", "no-store")
	commonapi.RespondSuccess(c, commonClient.CDCTargetCheckResult{Ready: true})
}
