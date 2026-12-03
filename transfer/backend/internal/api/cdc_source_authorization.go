package api

import (
	"net/http"

	commonAPI "github.com/addp/common/api"
	commonAuth "github.com/addp/common/middleware/auth"
	"github.com/gin-gonic/gin"
)

// ReauthorizeCDCSource godoc
// @Summary 重新授权 CDC 源表 | Reauthorize the CDC source table
// @Description 以当前用户替换暂停任务的源授权主体并保留原捕获代次和位点 | Replace the paused task's source authorization subject with the current user while preserving its capture generation and positions
// @Tags 任务管理 | Task Management
// @Security BearerAuth
// @Param id path int true "任务 ID | Task ID"
// @Success 204
// @Failure 400,401,403,404,409,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.task.execute"]
// @Router /task-definitions/{id}/cdc-source-authorization [put]
func (h *TaskHandler) ReauthorizeCDCSource(c *gin.Context) {
	id, ok := commonAPI.ParseUintParam(c, "id")
	if !ok {
		return
	}
	if err := h.taskService.ReauthorizeCDCSource(transferTaskAuthorizationContext(c), commonAuth.GetTenantID(c), id); err != nil {
		respondTaskServiceError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
