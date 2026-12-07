package api

import (
	"errors"
	"net/http"

	commonAPI "github.com/addp/common/api"
	"github.com/addp/common/client"
	commonAuth "github.com/addp/common/middleware/auth"
	i18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/transfer/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"gorm.io/gorm"
)

// ReviewCDCTarget godoc
// @Summary 查看 CDC 目标业务表审批内容 | Review the CDC target business table
// @Description 读取当前任务目标与对应审批记录 | Reads the current task target and its approval record
// @Tags Task Approval
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Success 200 {object} models.CDCTargetReview
// @Failure 400,401,403,404,500,503 {object} map[string]string
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.cdc_target.approve"]
// @Router /task-definitions/{id}/cdc-target-approval [get]
func (h *TaskHandler) ReviewCDCTarget(c *gin.Context) { h.cdcTargetDecision(c, nil) }

// DecideCDCTarget godoc
// @Summary 批准或撤销 CDC 目标业务表写入 | Approve or revoke CDC business table writes
// @Description 以展示给用户的任务、目标和引擎版本核对当前定义，按表记录决定 | Checks the reviewed task, target and engine revision against the current definition and records the decision for one table
// @Tags Task Approval
// @Accept json
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Param request body models.CDCTargetDecision true "逐表审批决定 | Per-table approval decision"
// @Success 200 {object} models.CDCTargetReview
// @Failure 400,401,403,404,409,500,503 {object} map[string]string
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.cdc_target.approve"]
// @Router /task-definitions/{id}/cdc-target-approval [post]
func (h *TaskHandler) DecideCDCTarget(c *gin.Context) {
	var decision models.CDCTargetDecision
	if err := commonAPI.BindOptionalJSONStrict(c, &decision); err != nil {
		commonAPI.BadRequestError(c, i18n.T(c, i18n.MsgInvalidParams))
		return
	}
	h.cdcTargetDecision(c, &decision)
}

func (h *TaskHandler) cdcTargetDecision(c *gin.Context, decision *models.CDCTargetDecision) {
	id, ok := commonAPI.ParseUintParam(c, "id")
	if !ok {
		return
	}
	review, err := h.taskService.ReviewCDCTarget(transferTaskAuthorizationContext(c), id, commonAuth.GetTenantID(c), decision)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		commonAPI.NotFoundError(c, i18n.T(c, "transfer.task.not_found"))
	case errors.Is(err, commonAPI.ErrBadRequest):
		commonAPI.BadRequestError(c, i18n.T(c, i18n.MsgInvalidParams))
	case errors.Is(err, commonAPI.ErrConflict):
		c.JSON(http.StatusConflict, gin.H{"error": i18n.T(c, "transfer.cdc_target_review_changed")})
	case err != nil:
		respondTaskServiceError(c, err)
	default:
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, review)
	}
}

// ReadApprovedCDCTarget godoc
// @Summary 回查任务获批目标 | Read the approved CDC target
// @Description System 按租户和任务回查当前有效的目标 | Read the current target approval for System
// @Tags Task Approval
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Success 200 {object} client.ApprovedCDCTarget
// @Failure 400,401,403,404,500 {object} map[string]string
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.cdc_target.read"]
// @Router /runtime/tasks/{id}/cdc-target [get]
func (h *TaskHandler) ReadApprovedCDCTarget(c *gin.Context) {
	id, ok := commonAPI.ParseUintParam(c, "id")
	if !ok {
		return
	}
	v, err := h.taskService.ReadApprovedCDCTarget(c.Request.Context(), commonAuth.GetTenantID(c), id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		commonAPI.NotFoundError(c, i18n.T(c, "transfer.task.not_found"))
		return
	}
	if err != nil {
		respondTaskServiceError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, v)
}

// ReadClaimedCDCTarget godoc
// @Summary 回查领取中的 CDC 任务目标 | Read the target of a claimed CDC task
// @Description System 核验当前执行租约及目标写批准 | System checks the active execution lease and target write approval
// @Tags Task Approval
// @Accept json
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Param request body client.CDCApplyClaim true "执行与领取凭据 | Execution and claim proof"
// @Success 200 {object} client.ApprovedCDCTarget
// @Failure 400,401,403,404,500 {object} map[string]string
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.cdc_target.read"]
// @Router /runtime/tasks/{id}/cdc-target/apply-claim-check [post]
func (h *TaskHandler) ReadClaimedCDCTarget(c *gin.Context) {
	id, ok := commonAPI.ParseUintParam(c, "id")
	if !ok {
		return
	}
	var req client.CDCApplyClaim
	if err := commonAPI.BindOptionalJSONStrict(c, &req); err != nil || binding.Validator.ValidateStruct(&req) != nil {
		commonAPI.BadRequestError(c, i18n.T(c, i18n.MsgInvalidParams))
		return
	}
	c.Header("Cache-Control", "no-store")
	v, err := h.taskService.ReadClaimedCDCTarget(c.Request.Context(), commonAuth.GetTenantID(c), id, req)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		commonAPI.NotFoundError(c, i18n.T(c, "transfer.task.not_found"))
		return
	}
	if err != nil {
		respondTaskServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, v)
}

// ReadRunningCDCSource godoc
// @Summary 回查当前捕获源 | Read the current CDC capture source
// @Description System 回查原授权主体和捕获代次 | Read the recorded source subject and capture generation for System
// @Tags Task Approval
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Success 200 {object} client.CDCSourceBinding
// @Failure 400,401,403,404,500 {object} map[string]string
// @Security BearerAuth
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.cdc_source.read"]
// @Router /runtime/tasks/{id}/cdc-source [get]
func (h *TaskHandler) ReadRunningCDCSource(c *gin.Context) {
	id, ok := commonAPI.ParseUintParam(c, "id")
	if !ok {
		return
	}
	v, err := h.taskService.ReadRunningCDCSource(c.Request.Context(), commonAuth.GetTenantID(c), id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		commonAPI.NotFoundError(c, i18n.T(c, "transfer.task.not_found"))
		return
	}
	if err != nil {
		respondTaskServiceError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, v)
}
