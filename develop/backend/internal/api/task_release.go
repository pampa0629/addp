package api

import (
	"errors"
	"strconv"

	commonAPI "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/addp/common/middleware/i18n"
	msg "github.com/addp/develop/backend/i18n"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/addp/develop/backend/internal/service"
	"github.com/gin-gonic/gin"
)

type releaseHandler struct {
	tasks    *service.DevTaskService
	executor *service.DevExecutor
}

func releaseError(c *gin.Context, err error) {
	if writeTaskVersionError(c, err) || writeExecutionAuthorizationError(c, err) || writeQueryProtectionError(c, err) {
		return
	}
	status, key, code := 500, msg.MsgReleaseFailed, "release_failed"
	switch {
	case errors.Is(err, repository.ErrReleaseConflict):
		status, key, code = 409, msg.MsgReleaseConflict, "release_conflict"
	case errors.Is(err, service.ErrReleaseInvalid):
		status, key, code = 400, msg.MsgReleaseInvalid, "release_invalid"
	case errors.Is(err, service.ErrReleasePermission):
		status, key, code = 403, msg.MsgReleasePermission, "release_forbidden"
	case errors.Is(err, service.ErrReleaseEvidence):
		status, key, code = 409, msg.MsgReleaseEvidence, "release_test_required"
	case errors.Is(err, service.ErrReleasePlan), errors.Is(err, service.ErrEnvironmentBinding):
		status, key, code = 409, msg.MsgReleasePlan, "release_plan_invalid"
	case errors.Is(err, service.ErrStorageEngineDiscovery), errors.Is(err, service.ErrEnvironmentContract):
		status, key, code = 503, msg.MsgEnvironmentUnavailable, "environment_unavailable"
	}
	c.JSON(status, gin.H{"error": i18n.T(c, key), "error_code": code})
}

func (h *releaseHandler) change(c *gin.Context, id uint, commit, offline bool) {
	var req models.TaskReleaseRequest
	if _, _, ok := revisionParams(c, &req); !ok {
		return
	}
	if (req.Action == "offline") != offline {
		releaseError(c, service.ErrReleaseInvalid)
		return
	}
	bearer, err := requestUserAccessToken(c)
	if err != nil {
		releaseError(c, service.ErrReleasePermission)
		return
	}
	result, err := h.tasks.ChangeRelease(c.Request.Context(), h.executor, tenantIDValue(c), id, userIDValue(c), bearer, req, commit)
	if err != nil {
		releaseError(c, err)
		return
	}
	c.JSON(200, result)
}

// @Summary 查看生产发布历史 | List task releases
// @Tags DevTask
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Param before query int false "此序号之前的记录 | Before this release number"
// @Success 200 {object} models.TaskReleaseList "查看生产发布历史 | List task releases"
// @Failure 400,403,404,409,500,503 {object} models.ErrorResponse "发布请求无效、冲突或不可用 | Invalid request, conflict or unavailable release"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /task-definitions/{id}/releases [get]
func (h *releaseHandler) ListReleases(c *gin.Context) {
	id, _, ok := revisionParams(c, nil)
	if !ok {
		return
	}
	before, err := strconv.ParseInt(c.DefaultQuery("before", "0"), 10, 64)
	if err != nil || before < 0 {
		releaseError(c, service.ErrReleaseInvalid)
		return
	}
	result, err := h.tasks.Releases(c.Request.Context(), tenantIDValue(c), id, before)
	if err != nil {
		releaseError(c, err)
		return
	}
	c.JSON(200, result)
}

// @Summary 检查生产发布 | Check a task release
// @Tags DevTask
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Accept json
// @Param body body models.TaskReleaseRequest true "发布操作和当前序号 | Release action and expected head"
// @Success 200 {object} models.TaskReleasePreview "检查生产发布 | Check a task release"
// @Failure 400,403,404,409,500,503 {object} models.ErrorResponse "发布请求无效、冲突或不可用 | Invalid request, conflict or unavailable release"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read","develop.task.update","develop.task.execute"]
// @x-addp-conditional-permissions ["develop.data_read.execute","develop.data_write.execute","develop.data_ddl.execute","develop.data_external_effect.execute","transfer.task.execute"]
// @Router /task-definitions/{id}/release-checks [post]
func (h *releaseHandler) CheckRelease(c *gin.Context) {
	id, _, ok := revisionParams(c, nil)
	if !ok {
		return
	}
	h.change(c, id, false, false)

}

// @Summary 上线或回滚任务版本 | Publish or roll back a task revision
// @Tags DevTask
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Accept json
// @Param body body models.TaskReleaseRequest true "发布操作和当前序号 | Release action and expected head"
// @Success 200 {object} models.TaskReleasePreview "上线或回滚任务版本 | Publish or roll back a task revision"
// @Failure 400,403,404,409,500,503 {object} models.ErrorResponse "发布请求无效、冲突或不可用 | Invalid request, conflict or unavailable release"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read","develop.task.update","develop.task.execute"]
// @x-addp-conditional-permissions ["develop.data_read.execute","develop.data_write.execute","develop.data_ddl.execute","develop.data_external_effect.execute","transfer.task.execute"]
// @Router /task-definitions/{id}/releases [post]
func (h *releaseHandler) PublishRelease(c *gin.Context) {
	id, _, ok := revisionParams(c, nil)
	if !ok {
		return
	}
	h.change(c, id, true, false)

}

// @Summary 下线生产任务 | Take a task offline
// @Tags DevTask
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Accept json
// @Param body body models.TaskReleaseRequest true "发布操作和当前序号 | Release action and expected head"
// @Success 200 {object} models.TaskReleasePreview "下线生产任务 | Take a task offline"
// @Failure 400,403,404,409,500,503 {object} models.ErrorResponse "发布请求无效、冲突或不可用 | Invalid request, conflict or unavailable release"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read","develop.task.update"]
// @Router /task-definitions/{id}/release-withdrawals [post]
func (h *releaseHandler) WithdrawRelease(c *gin.Context) {
	id, _, ok := revisionParams(c, nil)
	if !ok {
		return
	}
	h.change(c, id, true, true)

}

// @Summary 按指定发布手工执行生产任务 | Run the current production release
// @Tags DevTask
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Param number path int true "当前发布序号 | Current release number"
// @Success 202 {object} models.TaskReleaseRun "按指定发布手工执行生产任务 | Run the current production release"
// @Failure 400,403,404,409,500,503 {object} models.ErrorResponse "发布请求无效、冲突或不可用 | Invalid request, conflict or unavailable release"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read","develop.task.execute"]
// @x-addp-conditional-permissions ["develop.data_read.execute","develop.data_write.execute","develop.data_ddl.execute","develop.data_external_effect.execute","transfer.task.execute"]
// @Router /task-definitions/{id}/releases/{number}/executions [post]
func (h *releaseHandler) RunRelease(c *gin.Context) {
	id, n, ok := revisionParams(c, &struct{}{})
	if !ok {
		return
	}
	bearer, err := requestUserAccessToken(c)
	if err != nil {
		releaseError(c, service.ErrReleasePermission)
		return
	}
	executionID, err := h.tasks.RunRelease(c.Request.Context(), h.executor, tenantIDValue(c), id, userIDValue(c), bearer, n)
	result := models.TaskReleaseRun{ExecutionID: executionID}
	if err != nil {
		releaseError(c, err)
		return
	}
	c.JSON(202, result)
}

// @Summary 查看生产发布的运行健康对比 | Compare production release runs
// @Description 当前发布及前一发布可见的最早记录和最近二十次执行 | First retained and latest twenty visible executions per release
// @Tags DevTask
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Param number path int true "发布号 | Release number"
// @Success 200 {object} execution.ReleaseHealth
// @Failure 400,403,404,409,500 {object} models.ErrorResponse "无法读取发布运行记录 | Cannot read release history"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read","develop.data_read.execute"]
// @Router /task-definitions/{id}/releases/{number}/health [get]
func (h *releaseHandler) ReleaseHealth(c *gin.Context) {
	commonAPI.NoStore(c)
	id, n, ok := revisionParams(c, nil)
	if !ok {
		return
	}
	result, err := h.executor.ReleaseHealth(c.Request.Context(), tenantIDValue(c), id, n)
	if errors.Is(err, execution.ErrReleaseUnavailable) {
		err = service.ErrReleaseInvalid
	}
	if err != nil {
		releaseError(c, err)
		return
	}
	c.JSON(200, result)
}
