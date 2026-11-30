package api

import (
	"context"
	"github.com/addp/common/authorization"
	"net/http"

	commonapi "github.com/addp/common/api"
	"github.com/addp/system/internal/engineaccess"
	"github.com/gin-gonic/gin"
)

type cdcTargetApprovalScopeHandler struct {
	service interface {
		GetCDCTargetApprovalScope(context.Context, engineaccess.Actor, int64) (*authorization.CDCTargetApprovalScope, error)
	}
}

// Get godoc
// @Summary 核验 CDC 目标表审批资格 | Check CDC target approval qualification
// @Description 按当前用户及目标引擎核验权限与管理范围，返回引擎版本 | Checks current user permission and management scope for the target engine and returns its revision
// @Tags 引擎管理 | Engine Management
// @Produce json
// @Security BearerAuth
// @Param id path string true "引擎 ID | Engine ID"
// @Success 200 {object} authorization.CDCTargetApprovalScope
// @Failure 400,401,403,404,500 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["transfer.cdc_target.approve"]
// @Router /engines/{id}/cdc_target_approval_scope [get]
func (h *cdcTargetApprovalScopeHandler) Get(c *gin.Context) {
	actor, id, ok := engineAccessActor(c)
	if !ok {
		return
	}
	if c.Request.URL.RawQuery != "" || c.Request.ContentLength != 0 {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	result, err := h.service.GetCDCTargetApprovalScope(c.Request.Context(), actor, id)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, result)
}
