package api

import (
	"context"
	"net/http"

	commonapi "github.com/addp/common/api"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
)

type mapAccessGrantList struct {
	Data []models.MapAccessRule `json:"data"`
}

// @Summary 列出已授权的地图服务调用者 | List granted map service callers
// @Tags MapService
// @Param id path string true "地图服务 ID | Map service ID"
// @Success 200 {object} mapAccessGrantList
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.map_access.update"]
// @Router /maps/{id}/access-grants [get]
func (h mapServiceHandler) ListAccessGrants(c *gin.Context) {
	tenant, actor, ok := firstPartyUser(c)
	if !ok {
		mapError(c, service.ErrMapDenied)
		return
	}
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	grants, err := h.maps.ListAccessRules(c.Request.Context(), tenant, actor, id)
	if err != nil {
		mapError(c, err)
		return
	}
	commonapi.NoStore(c)
	c.JSON(http.StatusOK, mapAccessGrantList{Data: grants})
}

// @Summary 授予同租户用户 WMS 调用权 | Grant WMS invocation to a tenant user
// @Tags MapService
// @Param id path string true "地图服务 ID | Map service ID"
// @Param membership_id path string true "接收方租户成员 ID | Recipient tenant membership ID"
// @Success 204
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.map_access.update"]
// @Router /maps/{id}/access-grants/{membership_id} [put]
func (h mapServiceHandler) GrantAccess(c *gin.Context) {
	h.mutateAccess(c, h.maps.GrantAccess)
}

// @Summary 撤销同租户用户 WMS 调用权 | Revoke WMS invocation for a tenant user
// @Tags MapService
// @Param id path string true "地图服务 ID | Map service ID"
// @Param membership_id path string true "接收方租户成员 ID | Recipient tenant membership ID"
// @Success 204
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.map_access.update"]
// @Router /maps/{id}/access-grants/{membership_id} [delete]
func (h mapServiceHandler) RevokeAccess(c *gin.Context) {
	h.mutateAccess(c, h.maps.RevokeAccess)
}

func (h mapServiceHandler) mutateAccess(c *gin.Context, mutate func(context.Context, uint, uint, uint, uint) error) {
	tenant, actor, ok := firstPartyUser(c)
	if !ok {
		mapError(c, service.ErrMapDenied)
		return
	}
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	member, err := commonapi.BindIDParam(c, "membership_id")
	if err != nil {
		return
	}
	if err := mutate(c.Request.Context(), tenant, actor, id, member); err != nil {
		mapError(c, err)
		return
	}
	commonapi.NoStore(c)
	c.Status(http.StatusNoContent)
}
