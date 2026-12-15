package api

import (
	"errors"
	"net/http"
	"strconv"

	commonapi "github.com/addp/common/api"
	commoni18n "github.com/addp/common/middleware/i18n"
	developi18n "github.com/addp/develop/backend/i18n"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/addp/develop/backend/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func writeTaskVersionError(c *gin.Context, err error) bool {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, developi18n.MsgTaskNotFound), "error_code": "task_not_found"})
	case errors.Is(err, repository.ErrDevTaskConcurrentUpdate):
		c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, developi18n.MsgDraftConflict), "error_code": "resource_version_conflict"})
	default:
		return false
	}
	return true
}

func revisionResponse(c *gin.Context, result any, err error) {
	if err == nil {
		c.JSON(http.StatusOK, result)
		return
	}
	if writeTaskVersionError(c, err) || writeWorkflowParametersError(c, err) || writeQueryProtectionError(c, err) {
		return
	}
	switch {
	case errors.Is(err, service.ErrInvalidRevision):
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, developi18n.MsgRevisionInvalid), "error_code": "invalid_task_revision"})
	case errors.Is(err, repository.ErrUnchangedTask):
		c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, developi18n.MsgRevisionUnchanged), "error_code": "task_revision_unchanged"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.T(c, developi18n.MsgRevisionFailed), "error_code": "task_revision_failed"})
	}
}

func revisionParams(c *gin.Context, body any) (uint, int64, bool) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		revisionResponse(c, nil, service.ErrInvalidRevision)
		return 0, 0, false
	}
	var number int64
	if v := c.Param("number"); v != "" {
		number, err = strconv.ParseInt(v, 10, 64)
		if err != nil || number < 1 {
			revisionResponse(c, nil, service.ErrInvalidRevision)
			return 0, 0, false
		}
	}
	if body != nil && commonapi.BindOptionalJSONStrict(c, body) != nil {
		revisionResponse(c, nil, service.ErrInvalidRevision)
		return 0, 0, false
	}
	return uint(id), number, true
}

// @Summary 查询任务版本历史 | List saved task revisions
// @Tags DevTask
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Param page query int false "页码 | Page"
// @Param page_size query int false "每页数量 | Page size"
// @Success 200 {object} models.TaskRevisionList "版本摘要 | Revision summaries"
// @Failure 400,404,500 {object} models.ErrorResponse "无法查询版本 | Cannot list revisions"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /task-definitions/{id}/revisions [get]
func (h *DevTaskHandler) ListRevisions(c *gin.Context) {
	id, _, ok := revisionParams(c, nil)
	if !ok {
		return
	}
	page, size := commonapi.GetPaginationParams(c)
	result, err := h.devTaskService.ListRevisions(c.Request.Context(), tenantIDValue(c), id, page, size)
	revisionResponse(c, result, err)
}

// @Summary 获取指定任务版本 | Get a task revision
// @Tags DevTask
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Param number path int true "版本号 | Revision number"
// @Success 200 {object} models.TaskRevisionDetail "历史定义 | Historical definition"
// @Failure 400,404,500 {object} models.ErrorResponse "无法读取版本 | Cannot read revision"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /task-definitions/{id}/revisions/{number} [get]
func (h *DevTaskHandler) GetRevision(c *gin.Context) {
	id, n, ok := revisionParams(c, nil)
	if !ok {
		return
	}
	result, err := h.devTaskService.Revision(c.Request.Context(), tenantIDValue(c), id, n)
	revisionResponse(c, result, err)
}

// @Summary 提交已保存的任务草稿 | Submit the saved task draft
// @Tags DevTask
// @Accept json
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Param body body models.SubmitTaskRevision true "当前版本与说明 | Current version and message"
// @Success 200 {object} models.TaskRevisionResult "提交结果 | Submitted revision"
// @Failure 400,404,409,500 {object} models.ErrorResponse "提交失败或草稿冲突 | Submission failed or draft conflict"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read","develop.task.update"]
// @Router /task-definitions/{id}/revisions [post]
func (h *DevTaskHandler) SubmitRevision(c *gin.Context) {
	var req models.SubmitTaskRevision
	id, _, ok := revisionParams(c, &req)
	if !ok {
		return
	}
	result, err := h.devTaskService.SubmitRevision(c.Request.Context(), tenantIDValue(c), id, userIDValue(c), req)
	revisionResponse(c, result, err)
}

// @Summary 恢复任务版本到草稿 | Restore a task revision to the draft
// @Tags DevTask
// @Accept json
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Param number path int true "版本号 | Revision number"
// @Param body body models.RestoreTaskRevision true "当前并发版本 | Current draft version"
// @Success 200 {object} models.DevTaskSwagger "恢复后的草稿 | Restored draft"
// @Failure 400,403,404,409,500 {object} models.ErrorResponse "恢复失败或草稿冲突 | Restore failed or draft conflict"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read","develop.task.update"]
// @x-addp-conditional-permissions ["transfer.task.execute"]
// @Router /task-definitions/{id}/revisions/{number}/restore [post]
func (h *DevTaskHandler) RestoreRevision(c *gin.Context) {
	var req models.RestoreTaskRevision
	id, n, ok := revisionParams(c, &req)
	if !ok {
		return
	}
	bearer, _ := requestUserAccessToken(c)
	result, err := h.devTaskService.RestoreRevision(c.Request.Context(), bearer, tenantIDValue(c), id, userIDValue(c), n, req.Version)
	revisionResponse(c, result, err)
}
