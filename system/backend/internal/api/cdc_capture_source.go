package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	commonapi "github.com/addp/common/api"
	commonClient "github.com/addp/common/client"
	engineplugin "github.com/addp/common/engine/plugin"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
)

type cdcCaptureSourceAuthorizer interface {
	AuthorizeCDCCaptureSource(context.Context, commonClient.ApprovedCDCTarget, string) (*models.Engine, commonClient.CDCCaptureSubject, *time.Time, error)
}

// AuthorizeCDCCaptureSource godoc
// @Summary 授权 CDC 源连接 | Authorize a CDC source connection
// @Description 首次启动核验原用户，恢复时复核登记的授权主体与当前源表读取权 | Verify the originating user at first start and recheck the recorded subject and current source table read grant on resume
// @Tags 运行时控制面 | Runtime Control Plane
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "任务 ID | Task ID"
// @Param request body commonClient.CDCCaptureSourceRequest true "当前任务和捕获代次绑定 | Current task and capture binding"
// @Success 200 {object} commonClient.CDCCaptureSourceConnection
// @Failure 400,401,403,503 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine.read"]
// @Router /runtime/cdc-tasks/{id}/source-connection [post]
func (h *EngineHandler) AuthorizeCDCCaptureSource(c *gin.Context) {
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
	var req commonClient.CDCCaptureSourceRequest
	if err := commonapi.BindOptionalJSONStrict(c, &req); err != nil || binding.Validator.ValidateStruct(&req) != nil ||
		(req.CaptureID == 0) != (req.Generation == 0) || (req.CaptureID == 0 && req.UserCredential == "") {
		commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, "system.cdc_source.invalid"))
		return
	}

	ctx := c.Request.Context()
	deny := func() {
		commonapi.RespondError(c, http.StatusForbidden, commoni18n.T(c, "system.cdc_source.denied"))
	}
	unavailable := func() {
		commonapi.RespondError(c, http.StatusServiceUnavailable, commoni18n.T(c, "system.cdc_source.unavailable"))
	}
	if h.cdcTargets == nil || h.cdcSourceAuth == nil {
		unavailable()
		return
	}
	saved, err := h.cdcTargets.ReadApprovedCDCTarget(ctx, tenant, task)
	if err != nil {
		status, _ := commonClient.TenantAPIStatusCode(err)
		if status == http.StatusForbidden || status == http.StatusNotFound {
			deny()
		} else {
			unavailable()
		}
		return
	}
	if saved == nil || saved.TenantID != tenant || saved.TaskID != task || saved.ApplyIdentity != req.ApplyIdentity ||
		saved.DefinitionHash != req.DefinitionHash || saved.HasCapture != (req.CaptureID != 0) ||
		saved.Source.CaptureID != req.CaptureID || saved.Source.Generation != req.Generation {
		deny()
		return
	}
	engine, subject, expires, err := h.cdcSourceAuth.AuthorizeCDCCaptureSource(ctx, *saved, req.UserCredential)
	if err != nil {
		switch {
		case errors.Is(err, commonapi.ErrForbidden), errors.Is(err, commonapi.ErrUnauthorized), errors.Is(err, commonapi.ErrNotFound), errors.Is(err, engineaccess.ErrAuthorizationBoundaryChanged):
			deny()
		default:
			unavailable()
		}
		return
	}
	conn, err := h.engineService.DecryptTransferFieldConnection(engine)
	if err != nil {
		unavailable()
		return
	}
	if saved.HasCapture {
		db, fingerprint := engineplugin.CDCSourceIdentity(engine.EngineType, engineplugin.ConnectionInfo(conn), saved.Source.Database)
		if db != saved.Source.Database || fingerprint != saved.Source.Fingerprint {
			deny()
			return
		}
	}
	if saved.HasCapture && req.UserCredential != "" {
		// Explicit reauthorization changes the subject without releasing credentials.
		conn = nil
	}
	commonapi.RespondSuccess(c, commonClient.CDCCaptureSourceConnection{
		EngineID: engine.ID, Provider: engine.EngineType, ConnectionInfo: conn, Subject: subject, ExpiresAt: expires,
	})
}
