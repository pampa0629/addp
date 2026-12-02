package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataprotection"
	commonauth "github.com/addp/common/middleware/auth"
	"github.com/addp/security/internal/models"
	"github.com/addp/security/internal/service"
	"github.com/gin-gonic/gin"
)

type EnrollmentHandler struct{ svc *service.EnrollmentService }

func NewEnrollmentHandler(svc *service.EnrollmentService) *EnrollmentHandler {
	return &EnrollmentHandler{svc: svc}
}

// @Summary 保护纳管列表 | List protection enrollments
// @Description 分页返回当前租户的显式保护纳管、最近成功发现摘要，以及必要 Owner 的保护规则同步状态和当前 action/effect 规则；同步确认不表示某次数据请求已执行成功 | Return explicit protection enrollments, latest successful discovery summaries, required-owner protection-rule synchronization status, and current action/effect rules for the current tenant; synchronization acknowledgement does not mean a data request has executed successfully
// @Tags Protection Enrollment
// @Produce json
// @Param page query int false "页码 | Page number"
// @Param page_size query int false "每页数量，最大 100 | Page size, maximum 100"
// @Param scope query string false "生命周期视图，current 为保护中，released 为按退出完成时间倒序的已退出历史，all 为全部；默认 current | Lifecycle view: current for in-progress protection, released for exited history ordered by completion time descending, all for both; current by default" Enums(current,released,all) default(current)
// @Param resource_name query string false "资源完整名称的字面子串，最多 200 字符 | Literal substring of the full resource name, maximum 200 characters"
// @Param engine_id query int false "引擎 ID，必须为正整数 | Engine ID, must be a positive integer"
// @Param state query string false "生命周期状态，与 scope 取交集 | Lifecycle state, intersected with scope" Enums(activating,enrolling,active,releasing,released)
// @Success 200 {object} models.ProtectionEnrollmentListResponse
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["security.enrollment.read"]
// @Router /protection-enrollments [get]
// @Security BearerAuth
func (h *EnrollmentHandler) List(c *gin.Context) {
	page, pageSize := commonapi.ParsePagination(c)
	scope := strings.TrimSpace(c.DefaultQuery("scope", models.EnrollmentListScopeCurrent))
	filter := models.ProtectionEnrollmentFilter{ResourceName: c.Query("resource_name"), State: strings.TrimSpace(c.Query("state"))}
	if values, exists := c.Request.URL.Query()["engine_id"]; exists {
		if len(values) != 1 {
			respondError(c, errBadRequest)
			return
		}
		id, err := strconv.ParseUint(values[0], 10, strconv.IntSize-1)
		if err != nil || id == 0 {
			respondError(c, errBadRequest)
			return
		}
		filter.EngineID = uint(id)
	}
	result, err := h.svc.List(c.Request.Context(), getTenantID(c), scope, int64(page), int64(pageSize), filter)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// @Summary 创建保护纳管 | Create protection enrollment
// @Description 使用 Meta 资源树返回的标准 DataItem locator 创建完整资源纳管；Security 向 Meta 核实同租户选中项的完整身份，创建后固定返回 activating，只有 Manager、Transfer、Develop 和 Service 全部同步 enrolling 门禁并确认后才进入 enrolling | Create whole-resource enrollment from a standard DataItem locator returned by the Meta resource tree; Security resolves the exact selected identity with Meta and always returns activating until Manager, Transfer, Develop, and Service synchronize and acknowledge the enrolling gate
// @Tags Protection Enrollment
// @Accept json
// @Produce json
// @Param request body models.CreateProtectionEnrollmentRequest true "DataItem 资源定位符 | DataItem resource locator"
// @Success 201 {object} models.ProtectionEnrollmentResponse
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 503 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["security.enrollment.create"]
// @Router /protection-enrollments [post]
// @Security BearerAuth
func (h *EnrollmentHandler) Create(c *gin.Context) {
	var request models.CreateProtectionEnrollmentRequest
	if c.ShouldBindJSON(&request) != nil {
		respondError(c, errBadRequest)
		return
	}
	result, err := h.svc.Create(c.Request.Context(), getTenantID(c), getUserID(c), request)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, result)
}

// @Summary 保护纳管详情 | Get protection enrollment
// @Description 返回纳管状态、最近成功发现摘要、资源版本，以及每个必要 Owner 的保护规则同步状态和当前 action/effect 规则；具体请求仍由 Owner 按运行时能力执行或保守拒绝 | Return enrollment state, latest successful discovery summary, resource version, and each required owner's protection-rule synchronization status and current action/effect rules; each request is still executed or conservatively denied by the owner according to runtime capability
// @Tags Protection Enrollment
// @Produce json
// @Param id path string true "纳管 ID | Enrollment ID"
// @Success 200 {object} models.ProtectionEnrollmentResponse
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["security.enrollment.read"]
// @Router /protection-enrollments/{id} [get]
// @Security BearerAuth
func (h *EnrollmentHandler) Get(c *gin.Context) {
	result, err := h.svc.Get(c.Request.Context(), getTenantID(c), c.Param("id"))
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// @Summary 重新纳入数据保护 | Re-enroll data protection
// @Description 从已退出记录冻结的目标引用创建全新的 activating 纳管并重新经过所有必要 Owner 的保护激活屏障；成功后递增来源记录版本并返回 source_enrollment_version 与完整新 enrollment，旧记录的状态和退出审计保持只读；版本冲突返回 409 + resource_version_conflict，同一目标已有未退出纳管返回 409 + protection_enrollment_already_active | Create a new activating enrollment from the target reference frozen in a released record and run the required owners through the protection activation barrier again; on success, increment the source record version and return source_enrollment_version plus the complete new enrollment while keeping the old state and exit audit read-only; version conflicts return 409 + resource_version_conflict, and an existing live enrollment returns 409 + protection_enrollment_already_active
// @Tags Protection Enrollment
// @Accept json
// @Produce json
// @Param id path string true "已退出纳管 ID | Released enrollment ID"
// @Param request body models.ReEnrollProtectionEnrollmentRequest true "已退出记录版本 | Released record version"
// @Success 201 {object} models.ReEnrollProtectionEnrollmentResponse
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["security.enrollment.create"]
// @Router /protection-enrollments/{id}/re-enrollments [post]
// @Security BearerAuth
func (h *EnrollmentHandler) ReEnroll(c *gin.Context) {
	var request models.ReEnrollProtectionEnrollmentRequest
	if c.ShouldBindJSON(&request) != nil {
		respondError(c, errBadRequest)
		return
	}
	result, err := h.svc.ReEnroll(c.Request.Context(), getTenantID(c), getUserID(c), c.Param("id"), request)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, result)
}

// @Summary 退出保护纳管 | Release protection enrollment
// @Description 沿单一 release 路径发布退出变化并等待所有必要 Owner 原子删除本地纳管索引；basis=manual 表示常规人工退出，basis=no_supported_findings 仅在最近成功发现零命中且无进行中发现时接受并冻结来源快照；等待期间继续保持保护；版本冲突返回 409 + resource_version_conflict，零命中证据不再成立返回 409 + no_supported_findings_release_unavailable | Publish release changes through the single release path and wait for every required owner to atomically remove its local enrollment index; basis=manual is a regular manual release, while basis=no_supported_findings is accepted only when the latest successful discovery has zero findings and no discovery is running, and freezes the source snapshot; protection remains in force while waiting; version conflicts return 409 + resource_version_conflict, while invalidated zero-finding evidence returns 409 + no_supported_findings_release_unavailable
// @Tags Protection Enrollment
// @Accept json
// @Produce json
// @Param id path string true "纳管 ID | Enrollment ID"
// @Param request body models.ReleaseProtectionEnrollmentRequest true "资源版本、退出依据与原因 | Resource version, release basis, and reason"
// @Success 200 {object} models.ProtectionEnrollmentResponse
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["security.enrollment.update"]
// @Router /protection-enrollments/{id}/releases [post]
// @Security BearerAuth
func (h *EnrollmentHandler) Release(c *gin.Context) {
	var request models.ReleaseProtectionEnrollmentRequest
	if c.ShouldBindJSON(&request) != nil {
		respondError(c, errBadRequest)
		return
	}
	result, err := h.svc.Release(c.Request.Context(), getTenantID(c), getUserID(c), c.Param("id"), request)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// @Summary 创建重新发现执行 | Create rediscovery execution
// @Description 为已进入 enrolling 或 active 的纳管创建一次有界重新发现并返回递增后的 enrollment_version；版本冲突返回 409 + resource_version_conflict，同一纳管已有 pending/running 执行时返回 409 + protection_discovery_execution_in_progress | Create one bounded rediscovery for an enrollment in enrolling or active state and return the incremented enrollment_version; version conflicts return 409 + resource_version_conflict, while an existing pending or running execution returns 409 + protection_discovery_execution_in_progress
// @Tags Protection Enrollment
// @Accept json
// @Produce json
// @Param id path string true "纳管 ID | Enrollment ID"
// @Param request body models.CreateProtectionDiscoveryExecutionRequest true "资源版本 | Resource version"
// @Success 201 {object} models.ProtectionDiscoveryExecutionResponse
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["security.enrollment.update"]
// @Router /protection-enrollments/{id}/discovery-executions [post]
// @Security BearerAuth
func (h *EnrollmentHandler) CreateDiscoveryExecution(c *gin.Context) {
	var request models.CreateProtectionDiscoveryExecutionRequest
	if c.ShouldBindJSON(&request) != nil {
		respondError(c, errBadRequest)
		return
	}
	result, err := h.svc.CreateDiscoveryExecution(c.Request.Context(), getTenantID(c), getUserID(c), c.Param("id"), request)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, result)
}

// @Summary 拉取保护投影变化 | Pull protection projection changes
// @Description 按当前 Tenant Service Access Token 的固定 OAuth Client 返回对应 Owner 的 append-only 变化；调用方不能选择其他 consumer | Return append-only changes for the owner fixed by the current Tenant Service Access Token OAuth Client; callers cannot select another consumer
// @Tags Protection Projection Runtime
// @Produce json
// @Param after_cursor query string false "上次原子提交的不透明游标；空值从历史起点开始 | Opaque cursor committed atomically by the owner; empty starts from history origin"
// @Param limit query int false "批大小，默认 200，最大 500 | Batch size, default 200, maximum 500"
// @Success 200 {object} dataprotection.ProjectionChangesResponse
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Failure 503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["security.protection_projection.read"]
// @Router /runtime/protection-projections/changes [get]
// @Security BearerAuth
func (h *EnrollmentHandler) ListChanges(c *gin.Context) {
	limit := 200
	if raw := c.Query("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			respondError(c, errBadRequest)
			return
		}
		limit = parsed
	}
	result, err := h.svc.ListChanges(c.Request.Context(), getTenantID(c), protectionConsumerOwner(c), c.Query("after_cursor"), limit)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// @Summary 确认保护投影游标 | Acknowledge protection projection cursor
// @Description 确认当前固定 Owner 已在本地事务中原子同步该游标；重复确认幂等，倒退或伪造游标冲突 | Confirm that the current fixed owner atomically synchronized the cursor in its local transaction; duplicate acknowledgement is idempotent and regressing or forged cursors conflict
// @Tags Protection Projection Runtime
// @Accept json
// @Produce json
// @Param request body dataprotection.ProjectionAcknowledgementRequest true "已应用游标 | Applied cursor"
// @Success 204
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Failure 503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["security.protection_projection.update"]
// @Router /runtime/protection-projection-acknowledgements [post]
// @Security BearerAuth
func (h *EnrollmentHandler) Acknowledge(c *gin.Context) {
	var request dataprotection.ProjectionAcknowledgementRequest
	if c.ShouldBindJSON(&request) != nil {
		respondError(c, errBadRequest)
		return
	}
	if err := h.svc.Acknowledge(c.Request.Context(), getTenantID(c), protectionConsumerOwner(c), request.AppliedCursor); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func protectionConsumerOwner(c *gin.Context) string {
	switch commonauth.GetClientID(c) {
	case "addp-manager":
		return "manager"
	case "addp-transfer":
		return "transfer"
	case "addp-develop":
		return "develop"
	case "addp-service":
		return "service"
	case "addp-graph":
		return "graph"
	default:
		return ""
	}
}

// @Summary 修改资源保护有效期 | Update resource protection validity
// @Description 资源级长期有效或指定未来截止时间；同事务递增版本并同步所有必需 Owner 新修订，不重新发现或解除保护；版本冲突返回 409 resource_version_conflict | Set permanent protection or an explicit future deadline; atomically increment the enrollment version and publish all required owner revisions without rediscovery or release; stale versions return 409 resource_version_conflict
// @Tags Protection Enrollment
// @Accept json
// @Produce json
// @Param id path string true "纳管 ID | Enrollment ID"
// @Param request body models.UpdateProtectionValidityRequest true "资源版本和有效期 | Resource version and validity"
// @Success 200 {object} models.ProtectionEnrollmentResponse
// @Failure 400 {object} map[string]string
// @Failure 401 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 409 {object} map[string]string
// @Failure 500 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["security.enrollment.update"]
// @Router /protection-enrollments/{id}/validity [put]
// @Security BearerAuth
func (h *EnrollmentHandler) UpdateValidity(c *gin.Context) {
	var request models.UpdateProtectionValidityRequest
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil {
		respondError(c, errBadRequest)
		return
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		respondError(c, errBadRequest)
		return
	}
	result, err := h.svc.UpdateValidity(c.Request.Context(), getTenantID(c), getUserID(c), c.Param("id"), request)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}
