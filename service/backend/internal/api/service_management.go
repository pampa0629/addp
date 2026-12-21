package api

import (
	"net/http"
	"strconv"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/middleware/auth"
	serviceauthorization "github.com/addp/service/internal/authorization"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/repository"
	"github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func serviceActor(c *gin.Context) models.ServiceActor {
	facts, ok := auth.AuthContextFromGin(c)
	if !ok || facts.Context.TenantMembershipID == nil || facts.Context.TenantID == nil {
		return models.ServiceActor{}
	}
	mid, err := strconv.ParseUint(*facts.Context.TenantMembershipID, 10, 64)
	if err != nil {
		return models.ServiceActor{}
	}
	a := models.ServiceActor{Tenant: tenantIDValue(c), Principal: userIDValue(c), Membership: uint(mid)}
	a.ManageApplications = authorization.HasContextPermissions(facts, serviceauthorization.PermissionServiceApplicationAccessUpdate)
	for _, role := range facts.Authorization.RoleAssignments {
		if role.RoleKey == "tenant.administrator" && role.Scope.Type == "tenant" && role.Scope.TenantID != nil && *role.Scope.TenantID == *facts.Context.TenantID {
			a.Administrator = true
		}
	}
	return a
}

func bindServiceActor(c *gin.Context) {
	c.Request = c.Request.WithContext(repository.WithActor(c.Request.Context(), serviceActor(c)))
}

func queryManagement(db *gorm.DB, allowAppSummary bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		commonapi.NoStore(c)
		id, err := commonapi.BindIDParam(c, "id")
		if err != nil {
			c.Abort()
			return
		}
		if db == nil {
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		a := repository.Actor(c.Request.Context())
		r, err := repository.ResponsibilityFor(db.WithContext(c.Request.Context()), a, "query", id, false)
		if err != nil {
			accessError(c, err)
			c.Abort()
			return
		}
		if !r.Owner && !r.Manager && allowAppSummary && a.ManageApplications {
			var count int64
			if err := repository.ApplicationServices(db.WithContext(c.Request.Context()), a, "query").Where("service_id=?", id).Count(&count).Error; err != nil {
				accessError(c, err)
				c.Abort()
				return
			}
			if count > 0 {
				c.Set("queryApplicationOnly", true)
				return
			}
		}
		if !r.Owner && (c.Request.Method == http.MethodDelete || !r.Manager) {
			c.AbortWithStatus(http.StatusForbidden)
		}
	}
}

type managementHandler struct{ management service.Management }

// @Summary 查看服务负责人和管理者 | List service owner and managers
// @Tags ServiceConsumer
// @Security BearerAuth
// @Param kind path string true "服务类型 | Service type" Enums(query,map)
// @Param id path int true "服务 ID | Service ID"
// @Success 200 {object} service.ManagementView
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.read"]
// @Router /management/{kind}/{id} [get]
func (h managementHandler) List(c *gin.Context) { h.handle(c) }

// @Summary 搜索服务管理人选 | Search service management candidates
// @Tags ServiceConsumer
// @Security BearerAuth
// @Accept json
// @Param kind path string true "服务类型 | Service type" Enums(query,map)
// @Param id path int true "服务 ID | Service ID"
// @Param request body memberSearch true "姓名或账号关键词 | Name or username term"
// @Success 200 {array} client.ServiceMember
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /management/{kind}/{id}/member-search [post]
func (h managementHandler) Search(c *gin.Context) { h.handle(c) }

// @Summary 指定服务管理者或移交负责人 | Assign a manager or transfer ownership
// @Tags ServiceConsumer
// @Security BearerAuth
// @Param kind path string true "服务类型 | Service type" Enums(query,map)
// @Param id path int true "服务 ID | Service ID"
// @Param target path string true "操作对象 | Target" Enums(managers,owner)
// @Param membership_id path string true "租户成员 ID | Tenant membership ID"
// @Success 204
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /management/{kind}/{id}/{target}/{membership_id} [put]
func (h managementHandler) Assign(c *gin.Context) { h.handle(c) }

// @Summary 移除服务管理者 | Remove a service manager
// @Tags ServiceConsumer
// @Security BearerAuth
// @Param kind path string true "服务类型 | Service type" Enums(query,map)
// @Param id path int true "服务 ID | Service ID"
// @Param membership_id path string true "租户成员 ID | Tenant membership ID"
// @Success 204
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.definition.update"]
// @Router /management/{kind}/{id}/managers/{membership_id} [delete]
func (h managementHandler) Remove(c *gin.Context) { h.handle(c) }

func (h managementHandler) handle(c *gin.Context) {
	commonapi.NoStore(c)
	facts, ok := auth.AuthContextFromGin(c)
	if !ok || facts.Delegation != nil || facts.Token.Type != "first_party_access_token" || !serviceActor(c).Valid(tenantIDValue(c)) {
		c.Status(http.StatusForbidden)
		return
	}
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	ref := client.APIConsumerServiceReference{ServiceType: c.Param("kind"), ServiceID: id}
	if !ref.Valid() {
		c.Status(http.StatusBadRequest)
		return
	}
	ctx := c.Request.Context()
	switch c.Request.Method {
	case http.MethodGet:
		view, err := h.management.List(ctx, ref)
		if err != nil {
			accessError(c, err)
			return
		}
		c.JSON(http.StatusOK, view)
	case http.MethodPost:
		searchMembers(c, func(term string) ([]client.ServiceMember, error) { return h.management.Search(ctx, ref, term) })
	default:
		mid, err := commonapi.BindIDParam(c, "membership_id")
		if err != nil {
			return
		}
		target := c.Param("target")
		if c.Request.Method == http.MethodDelete {
			target = "managers"
		}
		if err = h.management.Change(ctx, ref, target, mid, c.Request.Method == http.MethodPut); err != nil {
			accessError(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}
