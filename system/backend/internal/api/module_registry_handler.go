package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	commonapi "github.com/addp/common/api"
	commonauthmiddleware "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	commonmodels "github.com/addp/common/models"
	sysi18n "github.com/addp/system/i18n"
	"github.com/addp/system/internal/middleware"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"gorm.io/gorm"
)

// ModuleRegistryHandler 模块注册API处理器
type ModuleRegistryHandler struct {
	service     *service.ModuleRegistryService
	runtimeLogs *service.RuntimeLogService
}

const (
	moduleRegistrationInvalidErrorCode    = "module_registration_invalid"
	moduleRuntimeInstanceMissingErrorCode = "module_runtime_instance_not_found"
	moduleRegistryUnauthorizedErrorCode   = "module_registry_unauthorized"
	moduleRegistryForbiddenErrorCode      = "module_registry_forbidden"
	moduleRegistrationFailedErrorCode     = "module_registration_failed"
	moduleHeartbeatFailedErrorCode        = "module_heartbeat_failed"
	moduleDeregistrationFailedErrorCode   = "module_deregistration_failed"
)

// NewModuleRegistryHandler 创建模块注册Handler
func NewModuleRegistryHandler(registry *service.ModuleRegistryService, encryptionKey []byte) *ModuleRegistryHandler {
	return &ModuleRegistryHandler{service: registry, runtimeLogs: service.NewRuntimeLogService(os.Getenv("LOKI_URL"), os.Getenv("LOKI_READ_TOKEN"), encryptionKey)}
}

// GetDeclaration godoc
// @Summary 读取本模块发布基线 | Get module declaration
// @Tags 部署声明 | Deployment declarations
// @Security BearerAuth
// @Produce json
// @Param module_name path string true "模块名称 | Module name"
// @Success 200 {object} models.ModuleDeclarationView
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 404 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.module_declaration.publish"]
// @Router /deployment/module_declarations/{module_name} [get]
func (h *ModuleRegistryHandler) GetDeclaration(c *gin.Context) {
	name := c.Param("module_name")
	if err := iamServiceHasClient(c, "addp-"+name+"-publisher"); err != nil {
		respondModuleRegistryIAMError(c, err)
		return
	}
	definition, err := h.service.GetDeclaration(name)
	if err != nil {
		respondDeclarationError(c, err)
		return
	}
	c.JSON(200, definition.Declaration())
}

// CreateDeclaration godoc
// @Summary 首次发布模块声明 | Create module declaration
// @Tags 部署声明 | Deployment declarations
// @Security BearerAuth
// @Produce json
// @Accept json
// @Param request body models.ModuleDeclarationCreate true "模块声明 | Module declaration"
// @Success 201 {object} models.ModuleDeclarationView
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 409 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.module_declaration.publish"]
// @Router /deployment/module_declarations [post]
func (h *ModuleRegistryHandler) CreateDeclaration(c *gin.Context) {
	var req models.ModuleDeclarationCreate
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 65536)
	if err := commonapi.BindOptionalJSONStrict(c, &req); err != nil || binding.Validator.ValidateStruct(&req) != nil {
		respondDeclarationError(c, service.ErrInvalidModuleRegistration)
		return
	}
	name := req.ModuleName
	if err := iamServiceHasClient(c, "addp-"+name+"-publisher"); err != nil {
		respondModuleRegistryIAMError(c, err)
		return
	}
	definition, err := h.service.PublishDeclaration(name, 0, req.ModuleDeclarationFields)
	if err != nil {
		respondDeclarationError(c, err)
		return
	}
	c.JSON(201, definition.Declaration())
}

// UpdateDeclaration godoc
// @Summary 按版本完整替换模块声明 | Update module declaration
// @Tags 部署声明 | Deployment declarations
// @Security BearerAuth
// @Produce json
// @Param module_name path string true "模块名称 | Module name"
// @Accept json
// @Param request body models.ModuleDeclarationUpdate true "模块声明 | Module declaration"
// @Success 200 {object} models.ModuleDeclarationView
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 404 {object} models.ErrorResponse
// @Failure 409 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.module_declaration.publish"]
// @Router /deployment/module_declarations/{module_name} [put]
func (h *ModuleRegistryHandler) UpdateDeclaration(c *gin.Context) {
	var req models.ModuleDeclarationUpdate
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 65536)
	if err := commonapi.BindOptionalJSONStrict(c, &req); err != nil || binding.Validator.ValidateStruct(&req) != nil {
		respondDeclarationError(c, service.ErrInvalidModuleRegistration)
		return
	}
	name := c.Param("module_name")
	if err := iamServiceHasClient(c, "addp-"+name+"-publisher"); err != nil {
		respondModuleRegistryIAMError(c, err)
		return
	}
	definition, err := h.service.PublishDeclaration(name, req.Version, req.ModuleDeclarationFields)
	if err != nil {
		respondDeclarationError(c, err)
		return
	}
	c.JSON(200, definition.Declaration())
}

func respondDeclarationError(c *gin.Context, err error) {
	status, msg, code := http.StatusInternalServerError, sysi18n.MsgInternalError, "module_declaration_failed"
	switch {
	case errors.Is(err, service.ErrModuleDefinitionVersionConflict):
		status, msg, code = http.StatusConflict, sysi18n.MsgModuleVersionConflict, "resource_version_conflict"
	case errors.Is(err, commonapi.ErrNotFound):
		status, msg, code = http.StatusNotFound, sysi18n.MsgModuleNotFound, "module_definition_not_found"
	case errors.Is(err, service.ErrInvalidModuleRegistration):
		status, msg, code = http.StatusBadRequest, sysi18n.MsgModuleDeclarationInvalid, "module_declaration_invalid"
	}
	respondModuleRegistryError(c, status, commoni18n.T(c, msg), code)
}

// RegisterService godoc
// @Summary      注册当前运行模块 | Register current runtime module
// @Description  平台运行身份在已发布的模块定义下登记当前实例 | Register the current instance against its published module definition
// @Tags         运行时注册 | Runtime Registry
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body models.ModuleRegistrationRequest true "模块注册信息 | Module registration"
// @Success      200 {object} object{message=string,module=string}
// @Failure      400 {object} models.ErrorResponse
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      409 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.runtime_registry.update"]
// @Router       /runtime/modules [post]
func (h *ModuleRegistryHandler) RegisterService(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 65536)
	var req models.ModuleRegistrationRequest
	if err := commonapi.BindOptionalJSONStrict(c, &req); err != nil || binding.Validator.ValidateStruct(&req) != nil {
		respondModuleRegistryError(c, http.StatusBadRequest, commoni18n.T(c, sysi18n.MsgModuleRegistrationInvalid), moduleRegistrationInvalidErrorCode)
		return
	}
	if err := iamServiceOwnsModule(c, req.ModuleName); err != nil {
		respondModuleRegistryIAMError(c, err)
		return
	}
	authContext, _ := middleware.IAMAuthContextFromGin(c)
	req.RegistrationClientID = *authContext.Client.ClientID
	if err := h.service.Register(&req); err != nil {
		if errors.Is(err, service.ErrModuleDeclarationNotPublished) {
			respondModuleRegistryError(c, http.StatusConflict, commoni18n.T(c, sysi18n.MsgModuleDeclarationMissing), "module_declaration_not_published")
			return
		}
		if errors.Is(err, service.ErrInvalidModuleRegistration) {
			respondModuleRegistryError(c, http.StatusBadRequest, commoni18n.T(c, sysi18n.MsgModuleRegistrationInvalid), moduleRegistrationInvalidErrorCode)
			return
		}
		respondModuleRegistryError(c, http.StatusInternalServerError, commoni18n.T(c, sysi18n.MsgInternalError), moduleRegistrationFailedErrorCode)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": commoni18n.T(c, sysi18n.MsgModuleRegistered), "module": req.ModuleName})
}

// HeartbeatService godoc
// @Summary      更新当前运行模块心跳 | Update current runtime module heartbeat
// @Tags         运行时注册 | Runtime Registry
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body models.HeartbeatRequest true "模块心跳 | Module heartbeat"
// @Success      200 {object} object{message=string,module=string}
// @Failure      400 {object} models.ErrorResponse
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      404 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.runtime_registry.update"]
// @Router       /runtime/modules/heartbeat [post]
func (h *ModuleRegistryHandler) HeartbeatService(c *gin.Context) {
	var req models.HeartbeatRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondModuleRegistryError(c, http.StatusBadRequest, commoni18n.T(c, sysi18n.MsgModuleRegistrationInvalid), moduleRegistrationInvalidErrorCode)
		return
	}
	if err := iamServiceOwnsModule(c, req.ModuleName); err != nil {
		respondModuleRegistryIAMError(c, err)
		return
	}
	result, err := h.service.SendHeartbeatWithResult(req.ModuleName, req.InstanceID)
	if err != nil {
		if errors.Is(err, commonapi.ErrNotFound) {
			respondModuleRegistryError(c, http.StatusNotFound, commoni18n.T(c, sysi18n.MsgModuleRuntimeInstanceMissing), moduleRuntimeInstanceMissingErrorCode)
			return
		}
		respondModuleRegistryError(c, http.StatusInternalServerError, commoni18n.T(c, sysi18n.MsgInternalError), moduleHeartbeatFailedErrorCode)
		return
	}
	if !result.Recovered {
		middleware.SuppressRoutineHeartbeatAudit(c)
	}
	c.JSON(http.StatusOK, gin.H{"message": commoni18n.T(c, sysi18n.MsgModuleHeartbeat), "module": req.ModuleName})
}

// DeregisterService godoc
// @Summary      注销当前模块运行实例 | Deregister current module runtime instance
// @Description  正常退出的模块进程将自身实例立即标记为 down 并记录 graceful 原因；持久模块定义和实例历史保留 | A normally exiting module process immediately marks its own instance down with a graceful reason while preserving the persistent definition and instance history
// @Tags         运行时注册 | Runtime Registry
// @Produce      json
// @Security     BearerAuth
// @Param        module_name path string true "模块名 | Module name"
// @Param        instance_id path string true "运行实例 ID | Runtime instance ID"
// @Success      204
// @Failure      400 {object} models.ErrorResponse
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.runtime_registry.update"]
// @Router       /runtime/modules/{module_name}/instances/{instance_id} [delete]
func (h *ModuleRegistryHandler) DeregisterService(c *gin.Context) {
	moduleName := c.Param("module_name")
	if err := iamServiceOwnsModule(c, moduleName); err != nil {
		respondModuleRegistryIAMError(c, err)
		return
	}
	if err := h.service.Deregister(moduleName, c.Param("instance_id")); err != nil {
		if errors.Is(err, service.ErrInvalidModuleRegistration) {
			respondModuleRegistryError(c, http.StatusBadRequest, commoni18n.T(c, sysi18n.MsgModuleRegistrationInvalid), moduleRegistrationInvalidErrorCode)
			return
		}
		respondModuleRegistryError(c, http.StatusInternalServerError, commoni18n.T(c, sysi18n.MsgInternalError), moduleDeregistrationFailedErrorCode)
		return
	}
	c.Status(http.StatusNoContent)
}

func respondModuleRegistryIAMError(c *gin.Context, err error) {
	status := commonapi.MapErrorToHTTPStatus(err)
	switch status {
	case http.StatusUnauthorized:
		respondModuleRegistryError(c, status, commoni18n.T(c, commoni18n.MsgUnauthorized), moduleRegistryUnauthorizedErrorCode)
	case http.StatusForbidden:
		respondModuleRegistryError(c, status, commoni18n.T(c, commoni18n.MsgForbidden), moduleRegistryForbiddenErrorCode)
	default:
		respondModuleRegistryError(c, http.StatusInternalServerError, commoni18n.T(c, sysi18n.MsgInternalError), moduleRegistrationFailedErrorCode)
	}
}

func respondModuleRegistryError(c *gin.Context, status int, message, errorCode string) {
	c.JSON(status, gin.H{"error": message, "error_code": errorCode})
}

// ListModulesService godoc
// @Summary      查询平台注册模块 | List registered platform modules
// @Description  平台 Service Principal 查询持久模块定义及运行实例；status=up 仅返回已启用且存在有效 Backend 租约的模块 | A platform service principal lists persistent module definitions and runtime instances; status=up returns only enabled modules with a valid Backend lease
// @Tags         运行时注册 | Runtime Registry
// @Produce      json
// @Security     BearerAuth
// @Param        status query string false "模块状态过滤 | Module status filter"
// @Success      200 {object} object{modules=[]models.ModuleInfo,count=int}
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.runtime_registry.read"]
// @Router       /runtime/modules [get]
func (h *ModuleRegistryHandler) ListModulesService(c *gin.Context) {
	status := c.Query("status")
	var modules []*models.ModuleInfo
	var err error
	if status == "up" {
		modules, err = h.service.ListActiveModules()
	} else {
		modules, err = h.service.ListModules()
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"modules": modules, "count": len(modules)})
}

// ListModuleEndpoints godoc
// @Summary 查询指定模块的路由端点 | Get one module's routing endpoints
// @Description 仅供 Monitor 查询执行所属模块和 Transfer 查询 Manager、Develop | Monitor resolves execution owners and Transfer resolves Manager or Develop
// @Tags 运行时注册 | Runtime Registry
// @Produce json
// @Security BearerAuth
// @Param module_name path string true "模块名称 | Module name"
// @Success 200 {array} commonmodels.ModuleRoutingEndpoint
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.runtime_registry.read"]
// @Router /runtime/modules/{module_name}/endpoints [get]
func (h *ModuleRegistryHandler) ListModuleEndpoints(c *gin.Context) {
	auth, _ := middleware.IAMAuthContextFromGin(c)
	module := c.Param("module_name")
	if !moduleEndpointTargetAllowed(*auth.Client.ClientID, module) {
		respondModuleRegistryError(c, http.StatusForbidden, commoni18n.T(c, commoni18n.MsgForbidden), moduleRegistryForbiddenErrorCode)
		return
	}
	endpoints, err := h.service.ListModuleEndpoints(c.Request.Context(), module)
	if err != nil {
		respondModuleRegistryError(c, http.StatusInternalServerError, commoni18n.T(c, sysi18n.MsgInternalError), "module_endpoint_read_failed")
		return
	}
	c.JSON(http.StatusOK, endpoints)
}

func moduleEndpointTargetAllowed(caller, module string) bool {
	switch caller {
	case "addp-transfer":
		return module == "manager" || module == "develop"
	case "addp-monitor":
		switch module {
		case "asset", "develop", "graph", "manager", "meta", "model", "ontology", "orchestrator", "quality", "security", "service", "standard", "system", "transfer":
			return true
		}
	}
	return false
}

// WatchModulesService godoc
// @Summary      等待模块路由快照 | Watch module routing snapshot
// @Description  仅供 Gateway 获取有效路由端点及绝对截止时间。修订变化或等待超时返回完整快照 | Returns forwarding endpoints and absolute expiry times to Gateway when the revision changes or the wait expires
// @Tags         运行时注册 | Runtime Registry
// @Produce      json
// @Security     BearerAuth
// @Param        revision query int false "客户端当前修订号 | Client current revision" default(0)
// @Param        wait_seconds query int false "最长等待秒数，范围 0-30 | Maximum wait in seconds, range 0-30" default(10)
// @Success      200 {object} commonmodels.ModuleRoutingSnapshot
// @Failure      400 {object} models.ErrorResponse
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.runtime_registry.read"]
// @Router       /runtime/modules/watch [get]
func (h *ModuleRegistryHandler) WatchModulesService(c *gin.Context) {
	revision, err := strconv.ParseInt(c.DefaultQuery("revision", "0"), 10, 64)
	if err != nil || revision < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "revision must be a non-negative integer"})
		return
	}
	waitSeconds, err := strconv.Atoi(c.DefaultQuery("wait_seconds", "10"))
	if err != nil || waitSeconds < 0 || waitSeconds > 30 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "wait_seconds must be between 0 and 30"})
		return
	}
	snapshot, err := h.service.WatchRoutingSnapshot(c.Request.Context(), revision, time.Duration(waitSeconds)*time.Second)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, snapshot)
}

// ListModulesPlatform godoc
// @Summary      查询平台模块定义与运行实例 | List platform module definitions and runtime instances
// @Description  平台系统管理员读取持久模块定义及 Backend、Worker、Scheduler 当前租约投影 | A platform system administrator reads persistent module definitions and current Backend, Worker, and Scheduler lease projections
// @Tags         平台模块管理 | Platform Module Management
// @Produce      json
// @Security     BearerAuth
// @Success      200 {object} object{modules=[]models.ModuleInfo,count=int}
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["platform.module.read"]
// @Router       /platform/modules [get]
func (h *ModuleRegistryHandler) ListModulesPlatform(c *gin.Context) {
	modules, err := h.service.ListModules()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"modules": modules, "count": len(modules)})
}

// ListModuleStartupFailuresPlatform godoc
// @Summary      查询开发后端启动失败 | List development backend startup failures
// @Description  只返回当前部署已证实的后端启动失败，不改变实例状态 | Returns confirmed startup failures in the current deployment without changing instance status
// @Tags         平台模块管理 | Platform Module Management
// @Produce      json
// @Security     BearerAuth
// @Success      200 {object} models.ModuleStartupFailuresResponse
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["platform.module.read"]
// @Router       /platform/module_startup_failures [get]
func (h *ModuleRegistryHandler) ListModuleStartupFailuresPlatform(c *gin.Context) {
	failures, err := h.service.ListModuleStartupFailures(c.Request.Context())
	if err != nil {
		commonapi.RespondError(c, http.StatusInternalServerError, commoni18n.T(c, sysi18n.MsgInternalError))
		return
	}
	c.JSON(http.StatusOK, models.ModuleStartupFailuresResponse{Data: failures})
}

// GetModulePlatform godoc
// @Summary      查询平台模块详情 | Get platform module details
// @Tags         平台模块管理 | Platform Module Management
// @Produce      json
// @Security     BearerAuth
// @Param        module_name path string true "模块名 | Module name"
// @Success      200 {object} models.ModuleInfo
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      404 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["platform.module.read"]
// @Router       /platform/modules/{module_name} [get]
func (h *ModuleRegistryHandler) GetModulePlatform(c *gin.Context) {
	module, err := h.service.GetModule(c.Param("module_name"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, sysi18n.MsgModuleNotFound)})
		return
	}
	c.JSON(http.StatusOK, module)
}

// ListModuleRuntimeInstancesPlatform godoc
// @Summary      跨模块分页查询运行实例 | List runtime instances across modules
// @Description  按模块、节点、角色、当前有效状态及登记或离线判定时间组合查询实例；恢复后退出离线时间查询，不重建历史在线状态 | Search instances by module, node, role, current effective status and registration or offline determination time; recovered instances leave offline-time results, without reconstructing past availability
// @Tags         平台模块管理 | Platform Module Management
// @Produce      json
// @Security     BearerAuth
// @Param        module_name query string false "稳定模块名，精确匹配 | Stable module name, exact match"
// @Param        ids query string false "最多 100 个不重复规范正整数实例记录 ID，以逗号分隔，精确过滤 | Up to 100 unique canonical positive instance record IDs, comma-separated, exact filtering"
// @Param        node_name query string false "宿主节点名或运行环境主机名，不区分大小写的精确匹配 | Host node name or runtime hostname, case-insensitive exact match"
// @Param        node_ip query string false "宿主节点 IPv4/IPv6，规范化后精确匹配 | Host node IPv4/IPv6, canonical exact match"
// @Param        instance_ids query string false "启动实例标识精确集合，最多100个 | Exact startup instance identities, at most 100"
// @Param        registered_host query string false "登记端点主机名或 IP，精确匹配 | Registered endpoint hostname or IP, exact match"
// @Param        role query string false "角色过滤：backend、worker、scheduler、ingress | Role filter: backend, worker, scheduler, ingress"
// @Param        status query string false "有效状态过滤：up、down | Effective status filter: up, down"
// @Param        process_metrics_declared query boolean false "是否已声明进程采集；只接受单个 true/false，省略不限制，不表示采集成功 | Process collection declaration; one canonical true/false only, omitted means unrestricted, does not indicate successful collection"
// @Param        stop_reason query string false "当前下线原因：graceful 正常退出、lease_expired 租约超时；未扫描的过期租约同样匹配，恢复实例不匹配 | Current stop reason; expired leases match before scanning, recovered instances do not match" Enums(graceful,lease_expired)
// @Param        time_basis query string false "时间依据：registered 登记、offline 离线判定 | Time basis: registered or offline determination" Enums(registered,offline) default(registered)
// @Param        time_from query string false "选定时间依据的下界，RFC3339，含 | Lower bound of the selected time basis, RFC3339, inclusive"
// @Param        time_to query string false "选定时间依据的上界，RFC3339，不含 | Upper bound of the selected time basis, RFC3339, exclusive"
// @Param        page query int false "页码 | Page number" default(1)
// @Param        page_size query int false "每页数量，最大 100 | Page size, maximum 100" default(10)
// @Success      200 {object} object{data=[]models.ModuleRuntimeInstanceRecord,total=int64,page=int,page_size=int,total_pages=int}
// @Failure      400 {object} models.ErrorResponse
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["platform.module.read"]
// @Router       /platform/module-instances [get]
func (h *ModuleRegistryHandler) ListModuleRuntimeInstancesPlatform(c *gin.Context) {
	page, pageSize := commonapi.ParsePagination(c)
	var processMetricsDeclared *bool
	if values, exists := c.Request.URL.Query()["process_metrics_declared"]; exists {
		if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
			commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, commoni18n.MsgInvalidParams))
			return
		}
		declared := values[0] == "true"
		processMetricsDeclared = &declared
	}
	var ids []uint
	if values, exists := c.Request.URL.Query()["ids"]; exists {
		var err error
		if len(values) != 1 {
			commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, commoni18n.MsgInvalidParams))
			return
		}
		ids, err = commonmodels.ParseRuntimeInstanceIDs(values[0])
		if err != nil {
			commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, commoni18n.MsgInvalidParams))
			return
		}
	}
	var instanceIDs []string
	if values, exists := c.Request.URL.Query()["instance_ids"]; exists {
		var err error
		if len(values) != 1 {
			commonapi.RespondError(c, 400, commoni18n.T(c, commoni18n.MsgInvalidParams))
			return
		}
		instanceIDs, err = commonmodels.ParseProcessInstanceIDs(values[0])
		if err != nil {
			commonapi.RespondError(c, 400, commoni18n.T(c, commoni18n.MsgInvalidParams))
			return
		}
	}
	var timeFrom, timeTo time.Time
	for _, bound := range []struct {
		value  string
		target *time.Time
	}{
		{c.Query("time_from"), &timeFrom},
		{c.Query("time_to"), &timeTo},
	} {
		if bound.value == "" {
			continue
		}
		parsed, parseErr := time.Parse(time.RFC3339, bound.value)
		if parseErr != nil {
			commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, commoni18n.MsgInvalidParams))
			return
		}
		*bound.target = parsed
	}
	instances, total, err := h.service.ListModuleRuntimeInstances(models.ModuleRuntimeInstanceFilter{
		ProcessMetricsDeclared: processMetricsDeclared,
		IDs:                    ids,
		InstanceIDs:            instanceIDs,
		ModuleName:             c.Query("module_name"), RegisteredHost: c.Query("registered_host"), NodeName: c.Query("node_name"),
		NodeIP: c.Query("node_ip"),
		Role:   c.Query("role"), Status: c.Query("status"), StopReason: c.Query("stop_reason"),
		TimeBasis: c.Query("time_basis"), TimeFrom: timeFrom, TimeTo: timeTo,
		Page: page, PageSize: pageSize,
	})
	switch {
	case errors.Is(err, service.ErrInvalidModuleRuntimeInstanceQuery):
		commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, commoni18n.MsgInvalidParams))
	case err != nil:
		commonapi.RespondError(c, http.StatusInternalServerError, commoni18n.T(c, sysi18n.MsgInternalError))
	default:
		commonapi.RespondPaginated(c, instances, total, page, pageSize)
	}
}

// CreateModulePlatform godoc
// @Summary      登记 Catalog 部署意图 | Declare Catalog deployment intent
// @Description  由平台模块管理员显式登记尚不存在的 Catalog 启用状态；不创建运行实例，已有定义返回冲突且不覆盖 | Explicitly creates a missing Catalog definition using platform module management authority; creates no runtime instance and never overwrites an existing definition
// @Tags         平台模块管理 | Platform Module Management
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body models.ModuleDefinitionCreateRequest true "部署声明 | Deployment declaration"
// @Success      201 {object} models.ModuleInfo
// @Failure      400 {object} models.ErrorResponse
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      409 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["platform.module.update"]
// @Router       /platform/modules [post]
func (h *ModuleRegistryHandler) CreateModulePlatform(c *gin.Context) {
	var req models.ModuleDefinitionCreateRequest
	if err := commonapi.BindOptionalJSONStrict(c, &req); err != nil {
		commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, sysi18n.MsgModuleRegistrationInvalid))
		return
	}
	module, err := h.service.CreateModuleDefinition(&req)
	switch {
	case errors.Is(err, service.ErrModuleDefinitionVersionConflict):
		c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, sysi18n.MsgModuleVersionConflict), "error_code": "resource_version_conflict"})
	case errors.Is(err, service.ErrInvalidModuleRegistration):
		commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, sysi18n.MsgModuleRegistrationInvalid))
	case err != nil:
		commonapi.RespondError(c, http.StatusInternalServerError, commoni18n.T(c, sysi18n.MsgInternalError))
	default:
		c.JSON(http.StatusCreated, module)
	}
}

// UpdateModulePlatform godoc
// @Summary      更新平台模块启用状态 | Update platform module enabled state
// @Description  只更新业务模块的管理员 enabled 意图；System 与 Gateway 固定启用，更新返回 409 bootstrap_module_immutable | Updates only business module enabled intent; System and Gateway are always enabled, and updates return 409 bootstrap_module_immutable
// @Tags         平台模块管理 | Platform Module Management
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        module_name path string true "模块名 | Module name"
// @Param        request body models.ModuleDefinitionUpdateRequest true "模块定义更新 | Module definition update"
// @Success      200 {object} models.ModuleInfo
// @Failure      400 {object} models.ErrorResponse
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      404 {object} models.ErrorResponse
// @Failure      409 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["platform.module.update"]
// @Router       /platform/modules/{module_name} [put]
func (h *ModuleRegistryHandler) UpdateModulePlatform(c *gin.Context) {
	var req models.ModuleDefinitionUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	module, err := h.service.UpdateModuleDefinition(c.Param("module_name"), &req)
	switch {
	case errors.Is(err, service.ErrBootstrapModuleImmutable):
		c.JSON(http.StatusConflict, gin.H{
			"error": commoni18n.T(c, sysi18n.MsgBootstrapModuleImmutable), "error_code": "bootstrap_module_immutable",
		})
		return
	case errors.Is(err, service.ErrModuleDefinitionVersionConflict):
		c.JSON(http.StatusConflict, gin.H{
			"error": commoni18n.T(c, sysi18n.MsgModuleVersionConflict), "error_code": "resource_version_conflict",
		})
		return
	case errors.Is(err, service.ErrInvalidModuleRegistration):
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, sysi18n.MsgModuleRegistrationInvalid)})
		return
	case err != nil:
		if errors.Is(err, commonapi.ErrNotFound) || errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, sysi18n.MsgModuleNotFound)})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, module)
}

// ListConfigurationManagementEntries godoc
// @Summary      查询当前上下文可见的配置管理入口 | List visible configuration management entries
// @Tags         配置管理 | Configuration Management
// @Produce      json
// @Security     BearerAuth
// @Success      200 {array} models.ConfigurationManagementEntryView
// @Failure      401 {object} models.ErrorResponse
// @Failure      500 {object} models.ErrorResponse
// @x-addp-auth-mode "self"
// @Router       /configuration-management/entries [get]
func (h *ModuleRegistryHandler) ListConfigurationManagementEntries(c *gin.Context) {
	authContext, exists := commonauthmiddleware.AuthContextFromGin(c)
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	permissions := make(map[string]struct{})
	for _, assignment := range authContext.Authorization.RoleAssignments {
		for _, permission := range assignment.Permissions {
			permissions[permission] = struct{}{}
		}
	}
	entries, err := h.service.ListConfigurationManagementEntries(authContext.Context.Type, permissions)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, entries)
}

// GetModuleService godoc
// @Summary      查询平台注册模块详情 | Get registered platform module
// @Description  平台 Service Principal 按模块名查询运行模块注册信息 | A platform service principal gets runtime module registration by module name
// @Tags         运行时注册 | Runtime Registry
// @Produce      json
// @Security     BearerAuth
// @Param        module_name path string true "模块名 | Module name"
// @Success      200 {object} models.ModuleInfo
// @Failure      401 {object} models.ErrorResponse
// @Failure      403 {object} models.ErrorResponse
// @Failure      404 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.runtime_registry.read"]
// @Router       /runtime/modules/{module_name} [get]
func (h *ModuleRegistryHandler) GetModuleService(c *gin.Context) {
	module, err := h.service.GetModule(c.Param("module_name"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, sysi18n.MsgModuleNotFound)})
		return
	}
	c.JSON(http.StatusOK, module)
}
