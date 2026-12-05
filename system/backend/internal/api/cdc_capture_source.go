package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	commonapi "github.com/addp/common/api"
	commonClient "github.com/addp/common/client"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/middleware"
	"github.com/addp/system/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
)

type cdcCaptureSourceAuthorizer interface {
	AuthorizeCDCCaptureSource(context.Context, commonClient.CDCSourceBinding, string) (*models.Engine, commonClient.CDCCaptureSubject, *time.Time, error)
	RenewCDCSourceLease(context.Context, commonClient.CDCSourceBinding) (*engineaccess.CDCLeaseWindow, error)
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
	engine, subject, expires, err := h.cdcSourceAuth.AuthorizeCDCCaptureSource(ctx, commonClient.CDCSourceBinding{TenantID: tenant, TaskID: task, ApplyIdentity: saved.ApplyIdentity, DefinitionHash: saved.DefinitionHash, Source: saved.Source}, req.UserCredential)
	if err != nil {
		switch {
		case errors.Is(err, commonapi.ErrForbidden), errors.Is(err, commonapi.ErrUnauthorized), errors.Is(err, commonapi.ErrNotFound), errors.Is(err, engineaccess.ErrAuthorizationBoundaryChanged):
			deny()
		default:
			unavailable()
		}
		return
	}
	if saved.HasCapture && !engineaccess.CDCCaptureSourceMatches(engine, saved.Source) {
		deny()
		return
	}
	var conn models.ConnectionInfo
	if !saved.HasCapture || req.UserCredential == "" {
		conn, err = h.engineService.DecryptTransferFieldConnection(engine)
		if err != nil {
			unavailable()
			return
		}
	}
	commonapi.RespondSuccess(c, commonClient.CDCCaptureSourceConnection{
		EngineID: engine.ID, Provider: engine.EngineType, ConnectionInfo: conn, Subject: subject, ExpiresAt: expires,
	})
}

// RenewCDCSourceLease godoc
// @Summary 复核运行中 CDC 源授权 | Renew the running CDC source authorization
// @Description 按原授权主体、源表和捕获代次返回最迟停采时间 | Return the capture deadline for the recorded subject, source table and generation
// @Tags 运行时控制面 | Runtime Control Plane
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "任务 ID | Task ID"
// @Param request body commonClient.CDCSourceLeaseRequest true "源授权与代次绑定 | Source subject and capture generation"
// @Success 200 {object} commonClient.CDCSourceLease
// @Failure 400,401,403,503 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_descriptor.read"]
// @Router /runtime/cdc-tasks/{id}/source-lease [post]
func (h *EngineHandler) RenewCDCSourceLease(c *gin.Context) {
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
	var req commonClient.CDCSourceLeaseRequest
	if err := commonapi.BindOptionalJSONStrict(c, &req); err != nil || binding.Validator.ValidateStruct(&req) != nil {
		commonapi.RespondError(c, http.StatusBadRequest, commoni18n.T(c, "system.cdc_source.invalid"))
		return
	}
	deny := func() { commonapi.RespondError(c, http.StatusForbidden, commoni18n.T(c, "system.cdc_source.denied")) }
	unavailable := func() {
		commonapi.RespondError(c, http.StatusServiceUnavailable, commoni18n.T(c, "system.cdc_source.unavailable"))
	}
	if h.cdcSources == nil || h.cdcSourceAuth == nil {
		unavailable()
		return
	}
	ctx := c.Request.Context()
	saved, err := h.cdcSources.ReadRunningCDCSource(ctx, tenant, task)
	if err != nil {
		status, _ := commonClient.TenantAPIStatusCode(err)
		if status == http.StatusForbidden || status == http.StatusNotFound {
			deny()
		} else {
			unavailable()
		}
		return
	}
	expected := commonClient.CDCCaptureSubject{PrincipalID: req.PrincipalID, MembershipID: req.MembershipID, DefinitionHash: req.DefinitionHash}
	if saved == nil || saved.TenantID != tenant || saved.TaskID != task || saved.ApplyIdentity != req.ApplyIdentity || saved.DefinitionHash != req.DefinitionHash || saved.Source.CaptureID != req.CaptureID || saved.Source.Generation != req.Generation || saved.Source.Subject != expected {
		deny()
		return
	}
	window, err := h.cdcSourceAuth.RenewCDCSourceLease(ctx, *saved)
	if err != nil {
		if errors.Is(err, commonapi.ErrForbidden) || errors.Is(err, commonapi.ErrUnauthorized) || errors.Is(err, commonapi.ErrNotFound) || errors.Is(err, engineaccess.ErrAuthorizationBoundaryChanged) {
			deny()
		} else {
			unavailable()
		}
		return
	}
	if window == nil || h.cdcSigner == nil {
		unavailable()
		return
	}
	assertion, err := h.cdcSigner.sign(*saved, req.Challenge, window.CheckedAt, window.ExpiresAt)
	if err != nil {
		unavailable()
		return
	}
	middleware.RecordCDCSourceLeaseWindow(c, window.CheckedAt, window.ExpiresAt)
	commonapi.RespondSuccess(c, commonClient.CDCSourceLease{Assertion: assertion})
}
