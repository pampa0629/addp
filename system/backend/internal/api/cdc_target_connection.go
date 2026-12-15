package api

import (
	"context"
	"net/http"
	"time"

	commonapi "github.com/addp/common/api"
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	engineselection "github.com/addp/common/engine/selection"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
)

// ReadCDCTargetConnection godoc
// @Summary 发放已领取 CDC 执行的目标连接 | Issue the target connection of a claimed CDC execution
// @Description 仅持续 Worker 调用。按实际领取的租约回查当前逐表批准和引擎版本 | Continuous Worker only. Check the active claim, exact table approval and engine revision.
// @Tags 运行时控制面 | Runtime Control Plane
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "任务 ID | Task ID"
// @Param request body commonClient.CDCApplyClaim true "执行领取凭据 | Execution claim proof"
// @Success 200 {object} commonClient.CDCTargetConnection
// @Failure 400,401,403,409,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.transfer_cdc_target_connection.read"]
// @Router /runtime/cdc-tasks/{id}/target-connection [post]
func (h *EngineHandler) ReadCDCTargetConnection(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	task, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	_, tenant, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	var claim commonClient.CDCApplyClaim
	if err := commonapi.BindOptionalJSONStrict(c, &claim); err != nil || binding.Validator.ValidateStruct(&claim) != nil {
		commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, "system.cdc_target.invalid"))
		return
	}
	if h.claimedCDCTargets == nil {
		commonapi.RespondError(c, http.StatusServiceUnavailable, commoni18n.T(c, "system.cdc_target.unavailable"))
		return
	}
	ctx := c.Request.Context()
	read := func() *commonClient.ApprovedCDCTarget {
		approved, err := h.claimedCDCTargets.ReadClaimedCDCTarget(ctx, tenant, task, claim)
		if err != nil {
			status, _ := commonClient.TenantAPIStatusCode(err)
			if status == http.StatusForbidden || status == http.StatusNotFound {
				commonapi.RespondError(c, http.StatusForbidden, commoni18n.T(c, "system.cdc_target.denied"))
			} else {
				commonapi.RespondError(c, http.StatusServiceUnavailable, commoni18n.T(c, "system.cdc_target.unavailable"))
			}
			return nil
		}
		return approved
	}
	approved := read()
	if approved == nil {
		return
	}
	engine, err := h.engineService.GetForConnection(approved.EngineID, tenant)
	if err != nil {
		commonapi.RespondError(c, http.StatusServiceUnavailable, commoni18n.T(c, "system.cdc_target.unavailable"))
		return
	}
	descriptor, err := h.engineService.GetRuntimeDescriptor(approved.EngineID, tenant)
	if err != nil {
		commonapi.RespondError(c, http.StatusServiceUnavailable, commoni18n.T(c, "system.cdc_target.unavailable"))
		return
	}
	if engine.Version != approved.EngineVersion || descriptor.Version != engine.Version || descriptor.EngineType != engine.EngineType ||
		!engineselection.IsAvailable(descriptor.AsEngine()) {
		commonapi.RespondError(c, http.StatusConflict, commoni18n.T(c, "system.cdc_target.engine_changed"))
		return
	}
	// Automatic retries skip explicit Resume. Only System can renew the
	// existing MySQL registration, using the approval read from Transfer.
	if engine.EngineType == "mysql" {
		if !approved.HasCapture || !approved.ExpiresAt.After(time.Now()) {
			commonapi.RespondError(c, http.StatusForbidden, commoni18n.T(c, "system.cdc_target.denied"))
			return
		}
		bounded, cancel := context.WithDeadline(ctx, approved.ExpiresAt)
		err = service.RefreshMySQLCDCTarget(bounded, h.mysqlCDCRegistrarDirectory, plugin.ConnectionInfo(engine.ConnectionInfo), approved)
		cancel()
		if err != nil {
			commonapi.RespondError(c, http.StatusServiceUnavailable, commoni18n.T(c, "system.cdc_target.registration_failed"))
			return
		}
		descriptor, err = h.engineService.GetRuntimeDescriptor(approved.EngineID, tenant)
		if err != nil {
			commonapi.RespondError(c, http.StatusServiceUnavailable, commoni18n.T(c, "system.cdc_target.unavailable"))
			return
		}
		if descriptor.EngineType != engine.EngineType || descriptor.Version != approved.EngineVersion || !engineselection.IsAvailable(descriptor.AsEngine()) {
			commonapi.RespondError(c, http.StatusConflict, commoni18n.T(c, "system.cdc_target.engine_changed"))
			return
		}
	}
	// The owner uses its database clock for both expiry checks. Recheck once
	// credentials are loaded so a changed claim or approval prevents disclosure.
	latest := read()
	if latest == nil {
		return
	}
	if *latest != *approved {
		commonapi.RespondError(c, http.StatusConflict, commoni18n.T(c, "system.cdc_target.changed"))
		return
	}
	commonapi.RespondSuccess(c, commonClient.CDCTargetConnection{
		EngineID: descriptor.ID, EngineVersion: descriptor.Version, EngineType: descriptor.EngineType,
		Capabilities: descriptor.Capabilities, ConnectionInfo: engine.ConnectionInfo,
		Namespace: approved.Namespace, Table: approved.Table,
	})
}
