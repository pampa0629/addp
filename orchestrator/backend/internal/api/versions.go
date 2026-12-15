package api

import (
	"net/http"
	"strconv"
	"time"

	commonAuth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/orchestrator/internal/models"
	"github.com/addp/orchestrator/internal/repository"
	"github.com/addp/orchestrator/internal/service"
	"github.com/gin-gonic/gin"
)

func releaseConflict(c *gin.Context) {
	c.JSON(http.StatusConflict, gin.H{"error": commoni18n.T(c, "orchestrator.error.release_conflict")})
}
func (h *OrchestrationHandler) versionTask(c *gin.Context, includeDraft bool) *models.Orchestration {
	tenant, ok := requireTenantID(c)
	if !ok {
		return nil
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		c.JSON(400, gin.H{"error": commoni18n.T(c, "orchestrator.error.invalid_id")})
		return nil
	}
	var o *models.Orchestration
	if includeDraft {
		o, err = h.orchRepo.GetByIDAndTenant(uint(id), tenant)
	} else {
		o, err = h.orchRepo.ReleaseIdentity(c.Request.Context(), uint(id), tenant)
	}
	if err != nil {
		c.JSON(404, gin.H{"error": commoni18n.T(c, "orchestrator.error.orchestration_not_found")})
		return nil
	}
	return o
}

// @Summary 版本与发布历史 | Version and release history
// @Tags Orchestrator
// @Produce json
// @Param id path int true "编排 ID | Orchestration ID"
// @Param before query int false "早于记录号 | Before number"
// @Success 200 {object} map[string]interface{}
// @Failure 409 {object} models.ErrorResponse "版本或依赖不可用 | Version or dependency unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["orchestrator.workflow.read"]
// @Router /orchestrations/{id}/versions [get]
// @Security BearerAuth
func (h *OrchestrationHandler) Versions(c *gin.Context) {
	o := h.versionTask(c, true)
	if o == nil {
		return
	}
	ctx := c.Request.Context()
	n, err := strconv.ParseInt(c.DefaultQuery("before", "0"), 10, 64)
	if err != nil || n < 0 {
		releaseConflict(c)
		return
	}
	data, err := h.orchRepo.History(ctx, o, n)
	if err != nil {
		releaseConflict(c)
		return
	}
	c.JSON(200, data)
}

// @Summary 查看固定版本 | Inspect a revision
// @Tags Orchestrator
// @Produce json
// @Param id path int true "编排 ID | Orchestration ID"
// @Param number path int true "版本号 | Revision number"
// @Success 200 {object} map[string]interface{}
// @Failure 409 {object} models.ErrorResponse "版本或依赖不可用 | Version or dependency unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["orchestrator.workflow.read"]
// @Router /orchestrations/{id}/versions/{number} [get]
// @Security BearerAuth
func (h *OrchestrationHandler) Version(c *gin.Context) {
	o := h.versionTask(c, false)
	if o == nil {
		return
	}
	ctx := c.Request.Context()
	n, err := strconv.ParseInt(c.Param("number"), 10, 64)
	if err != nil || n <= 0 {
		releaseConflict(c)
		return
	}
	data, err := h.orchRepo.InspectVersion(ctx, o, n)
	if err != nil {
		releaseConflict(c)
		return
	}
	c.JSON(200, data)
}

// @Summary 提交或恢复草稿，发布、回滚、暂停、恢复或下线生产计划 | Submit or restore a draft, publish, roll back, pause, resume or withdraw production
// @Tags Orchestrator
// @Produce json
// @Param id path int true "编排 ID | Orchestration ID"
// @Description 启用定时计划另须创建执行授权主体 | Enabling a schedule also requires authorization subject creation
// @Accept json
// @Param command body models.VersionCommand true "版本操作 | Version action"
// @Success 200 {object} map[string]interface{}
// @Failure 409 {object} models.ErrorResponse "版本或依赖不可用 | Version or dependency unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["orchestrator.workflow.update","orchestrator.workflow.execute"]
// @Router /orchestrations/{id}/versions [post]
// @Security BearerAuth
func (h *OrchestrationHandler) ChangeVersion(c *gin.Context) {
	o := h.versionTask(c, false)
	if o == nil {
		return
	}
	ctx := c.Request.Context()
	var cmd models.VersionCommand
	if !bindOrchestrationRequest(c, &cmd) {
		return
	}
	actor := commonAuth.GetUserID(c)
	if cmd.Version != o.Version || actor == 0 {
		releaseConflict(c)
		return
	}
	if cmd.Action == "restore" {
		content, err := h.orchRepo.Version(ctx, o, cmd.Number)
		if err != nil {
			releaseConflict(c)
			return
		}
		restored := *o
		content.Definition.ApplyTo(&restored)
		if !h.validateOrchestrationDefinition(c, &restored) {
			return
		}
	}
	if cmd.Action == "submit" || cmd.Action == "restore" {
		if err := h.orchRepo.SaveVersion(ctx, o, actor, cmd); err != nil {
			releaseConflict(c)
			return
		}
		c.JSON(200, gin.H{"version": cmd.Version + 1})
		return
	}
	row, err := h.orchRepo.PrepareRelease(ctx, o, actor, cmd)
	if err != nil {
		releaseConflict(c)
		return
	}
	if o.Enabled {
		if !h.authorizeOrchestrationDefinition(c, o, row.Digest) {
			return
		}
		if err = service.ApplyOrchestrationSchedule(o, time.Now().UTC()); err != nil {
			respondOrchestrationValidationError(c, err)
			return
		}
	}
	if err = h.orchRepo.Activate(ctx, o, row); err != nil {
		releaseConflict(c)
		return
	}
	c.JSON(200, row)
}

// @Summary 运行当前线上发布 | Run current production release
// @Tags Orchestrator
// @Produce json
// @Param id path int true "编排 ID | Orchestration ID"
// @Param number path int true "发布号 | Release number"
// @Success 202 {object} map[string]interface{}
// @Failure 409 {object} models.ErrorResponse "版本或依赖不可用 | Version or dependency unavailable"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["orchestrator.workflow.execute"]
// @Router /orchestrations/{id}/production/{number} [post]
// @Security BearerAuth
func (h *OrchestrationHandler) RunProduction(c *gin.Context) {
	o := h.versionTask(c, false)
	if o == nil {
		return
	}
	ctx := c.Request.Context()
	n, err := strconv.ParseInt(c.Param("number"), 10, 64)
	if err != nil || n <= 0 {
		releaseConflict(c)
		return
	}
	item, err := h.executionService.RunProduction(ctx, o.ID, o.TenantID, n, executionActorFromGin(c))
	if err != nil {
		releaseConflict(c)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"id": item.ID, "execution_id": item.ExecutionID, "status": item.Status})
}

// @Summary 查询在线编排对任务的固定引用 | Inspect online production dependencies
// @Description 包含间接引用和暂停调度的线上编排 | Includes transitive references and paused online schedules
// @Tags Orchestrator
// @Produce json
// @Param module path string true "任务模块 | Task module" Enums(develop,orchestrator)
// @Param id path int true "任务编号 | Task ID"
// @Success 200 {array} repository.Impact
// @Failure 400 {object} models.ErrorResponse "任务引用无效 | Invalid reference"
// @Failure 500 {object} models.ErrorResponse "依赖读取失败 | Dependency lookup failed"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["orchestrator.workflow.read"]
// @Router /production-dependencies/{module}/{id} [get]
// @Security BearerAuth
func (h *OrchestrationHandler) Impacts(c *gin.Context) {
	tenant, ok := requireTenantID(c)
	if !ok {
		return
	}
	module := c.Param("module")
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 || module != "develop" && module != "orchestrator" {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, "orchestrator.error.invalid_id")})
		return
	}
	var rows []repository.Impact
	rows, err = h.orchRepo.Impacts(c.Request.Context(), tenant, module, uint(id))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.T(c, "orchestrator.error.release_conflict")})
		return
	}
	c.JSON(http.StatusOK, rows)
}
