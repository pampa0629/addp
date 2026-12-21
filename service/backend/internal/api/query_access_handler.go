package api

import (
	"net/http"
	"strconv"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/middleware/auth"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
)

// A member grant covers one private service, never the tenant consumer catalog.
func hasQueryExecutionAccess(c *gin.Context, row *models.QueryService, access *service.QueryAccess) bool {
	tenant := auth.GetTenantID(c)
	if tenant == 0 || tenant != row.TenantID {
		return false
	}
	if hasTenantQueryExecutionPermission(c, tenant) {
		return true
	}
	facts, ok := auth.AuthContextFromGin(c)
	if access == nil || !ok || facts.Token.Type != "first_party_access_token" || facts.Principal.Type != "user" || facts.Delegation != nil || facts.Context.TenantMembershipID == nil {
		return false
	}
	mid, err := strconv.ParseUint(*facts.Context.TenantMembershipID, 10, 64)
	return err == nil && access.Allows(c.Request.Context(), tenant, uint(mid), row.ID)
}

type queryAccessGrantList struct {
	Data []service.QueryAccessGrant `json:"data"`
}

// @Summary 搜索查询服务调用权接收方 | Search query service recipients
// @Tags QueryService
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "服务 ID | Service ID"
// @Param request body memberSearch true "姓名或账号关键词 | Name or username term"
// @Success 200 {array} client.ServiceMember
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.query_access.update"]
// @Router /query/{id}/access-grants/member-search [post]
func (h *QueryServiceHandler) SearchAccessMembers(c *gin.Context) { h.handleAccess(c) }

// @Summary 查看查询服务成员调用权 | List query service member access
// @Tags QueryService
// @Produce json
// @Security BearerAuth
// @Param id path int true "服务 ID | Service ID"
// @Success 200 {object} queryAccessGrantList
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.query_access.update"]
// @Router /query/{id}/access-grants [get]
func (h *QueryServiceHandler) ListAccessGrants(c *gin.Context) { h.handleAccess(c) }

// @Summary 授予查询服务成员调用权 | Grant query service member access
// @Tags QueryService
// @Security BearerAuth
// @Param id path int true "服务 ID | Service ID"
// @Param membership_id path string true "租户成员 ID | Tenant membership ID"
// @Success 204
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.query_access.update"]
// @Router /query/{id}/access-grants/{membership_id} [put]
func (h *QueryServiceHandler) GrantAccess(c *gin.Context) { h.handleAccess(c) }

// @Summary 撤销查询服务成员调用权 | Revoke query service member access
// @Tags QueryService
// @Security BearerAuth
// @Param id path int true "服务 ID | Service ID"
// @Param membership_id path string true "租户成员 ID | Tenant membership ID"
// @Success 204
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.query_access.update"]
// @Router /query/{id}/access-grants/{membership_id} [delete]
func (h *QueryServiceHandler) RevokeAccess(c *gin.Context) { h.handleAccess(c) }

func (h *QueryServiceHandler) handleAccess(c *gin.Context) {
	commonapi.NoStore(c)
	tenant, actor, ok := firstPartyUser(c)
	if !ok {
		c.Status(http.StatusForbidden)
		return
	}
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	if h.queryAccess == nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	ctx := c.Request.Context()
	switch c.Request.Method {
	case http.MethodPost:
		searchMembers(c, func(term string) ([]client.ServiceMember, error) {
			return h.queryAccess.Search(ctx, tenant, actor, id, term)
		})
		return
	case http.MethodGet:
		var rows []service.QueryAccessGrant
		rows, err = h.queryAccess.List(ctx, tenant, actor, id)
		if err == nil {
			c.JSON(http.StatusOK, queryAccessGrantList{Data: rows})
			return
		}
	case http.MethodPut, http.MethodDelete:
		recipient, bindErr := commonapi.BindIDParam(c, "membership_id")
		if bindErr != nil {
			return
		}
		err = h.queryAccess.Change(ctx, tenant, actor, id, recipient, c.Request.Method == http.MethodPut)
		if err == nil {
			c.Status(http.StatusNoContent)
			return
		}
	}
	accessError(c, err)
}
