package api

import (
	"errors"
	"net/http"
	"strconv"

	commonapi "github.com/addp/common/api"
	commoni18n "github.com/addp/common/middleware/i18n"
	developi18n "github.com/addp/develop/backend/i18n"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/service"
	"github.com/gin-gonic/gin"
)

// @Summary 查看任务环境配置 | Read task environment bindings
// @Tags DevTask
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Success 200 {object} models.TaskEnvironment "任务环境配置 | Task environment"
// @Failure 400,403,404,409,500,503 {object} models.ErrorResponse "配置无效、过期或暂不可用 | Invalid, stale or unavailable environment"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /task-definitions/{id}/environment-bindings [get]
func (h *DevTaskHandler) GetTaskEnvironment(c *gin.Context) { h.taskEnvironment(c) }

// @Summary 检查任务环境配置 | Check task environment bindings
// @Tags DevTask
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Accept json
// @Param body body models.TaskEnvironmentRequest true "当前版本和全部差异 | Current version and all overrides"
// @Success 200 {object} models.TaskEnvironment "任务环境配置 | Task environment"
// @Failure 400,403,404,409,500,503 {object} models.ErrorResponse "配置无效、过期或暂不可用 | Invalid, stale or unavailable environment"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read"]
// @Router /task-definitions/{id}/environment-binding-checks [post]
func (h *DevTaskHandler) CheckTaskEnvironment(c *gin.Context) { h.taskEnvironment(c) }

// @Summary 保存任务环境配置 | Replace task environment bindings
// @Tags DevTask
// @Produce json
// @Param id path int true "任务 ID | Task ID"
// @Accept json
// @Param body body models.TaskEnvironmentRequest true "当前版本和全部差异 | Current version and all overrides"
// @Success 200 {object} models.TaskEnvironment "任务环境配置 | Task environment"
// @Failure 400,403,404,409,500,503 {object} models.ErrorResponse "配置无效、过期或暂不可用 | Invalid, stale or unavailable environment"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.task.read","develop.task.update"]
// @Router /task-definitions/{id}/environment-bindings [put]
func (h *DevTaskHandler) SaveTaskEnvironment(c *gin.Context) { h.taskEnvironment(c) }

func (h *DevTaskHandler) taskEnvironment(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	var req *models.TaskEnvironmentRequest
	if c.Request.Method != http.MethodGet {
		req = &models.TaskEnvironmentRequest{}
	}
	if err != nil || id == 0 || req != nil && commonapi.BindOptionalJSONStrict(c, req) != nil {
		c.JSON(400, gin.H{"error": commoni18n.T(c, developi18n.MsgEnvironmentInvalid), "error_code": "invalid_environment_binding"})
		return
	}
	view, err := h.devTaskService.TaskEnvironment(c.Request.Context(), tenantIDValue(c), uint(id), userIDValue(c), req, c.Request.Method == http.MethodPut)
	if err == nil {
		c.JSON(200, view)
		return
	}
	if writeTaskVersionError(c, err) {
		return
	}
	switch {
	case errors.Is(err, service.ErrEnvironmentBinding):
		c.JSON(400, gin.H{"error": commoni18n.T(c, developi18n.MsgEnvironmentInvalid), "error_code": "invalid_environment_binding"})
	case errors.Is(err, service.ErrStorageEngineDiscovery), errors.Is(err, service.ErrEnvironmentContract):
		c.JSON(503, gin.H{"error": commoni18n.T(c, developi18n.MsgEnvironmentUnavailable), "error_code": "environment_unavailable"})
	default:
		c.JSON(500, gin.H{"error": commoni18n.T(c, developi18n.MsgEnvironmentFailed), "error_code": "environment_failed"})
	}
}
