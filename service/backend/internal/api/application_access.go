package api

import (
	"errors"
	"net/http"
	"strconv"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/middleware/auth"
	"github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type applicationAccessHandler struct{ access *service.ApplicationAccess }

// @Summary 查看服务的应用调用权 | List application access
// @Tags ServiceConsumer
// @Security BearerAuth
// @Param kind path string true "服务类型 | Service type" Enums(query,map)
// @Param id path string true "服务 ID | Service ID"
// @Success 200 {object} service.ApplicationAccessView
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.application_access.update"]
// @Router /application-access/{kind}/{id} [get]
func (h applicationAccessHandler) List(c *gin.Context) { h.handle(c) }

// @Summary 授予应用调用权或指定管理者 | Grant invocation or designate a manager
// @Tags ServiceConsumer
// @Security BearerAuth
// @Param kind path string true "服务类型 | Service type" Enums(query,map)
// @Param id path string true "服务 ID | Service ID"
// @Param target path string true "操作对象 | Target" Enums(consumers,managers)
// @Param target_id path string true "消费方或租户成员 ID | Consumer or tenant membership ID"
// @Success 204
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.application_access.update"]
// @Router /application-access/{kind}/{id}/{target}/{target_id} [put]
func (h applicationAccessHandler) Grant(c *gin.Context) { h.handle(c) }

// @Summary 撤销调用权或移除管理者 | Revoke invocation or remove a manager
// @Tags ServiceConsumer
// @Security BearerAuth
// @Param kind path string true "服务类型 | Service type" Enums(query,map)
// @Param id path string true "服务 ID | Service ID"
// @Param target path string true "操作对象 | Target" Enums(consumers,managers)
// @Param target_id path string true "消费方或租户成员 ID | Consumer or tenant membership ID"
// @Success 204
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.application_access.update"]
// @Router /application-access/{kind}/{id}/{target}/{target_id} [delete]
func (h applicationAccessHandler) Revoke(c *gin.Context) { h.handle(c) }

// @Summary 搜索本服务的候选授权管理者 | Search for service access managers
// @Tags ServiceConsumer
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param kind path string true "服务类型 | Service type" Enums(query,map)
// @Param id path string true "服务 ID | Service ID"
// @Param request body memberSearch true "姓名或账号关键词 | Name or username term"
// @Success 200 {array} client.ServiceMember
// @Failure 400,401,403,404,503 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.application_access.update"]
// @Router /application-access/{kind}/{id}/member-search [post]
func (h applicationAccessHandler) SearchMembers(c *gin.Context) { h.handle(c) }

type memberSearch struct {
	Search string `json:"search"`
}

func searchMembers(c *gin.Context, lookup func(string) ([]client.ServiceMember, error)) {
	var input memberSearch
	if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &input) != nil {
		c.Status(http.StatusBadRequest)
		return
	}
	rows, err := lookup(input.Search)
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusOK, rows)
}

func (h applicationAccessHandler) handle(c *gin.Context) {
	commonapi.NoStore(c)
	tenant, user, ok := firstPartyUser(c)
	current, _ := auth.AuthContextFromGin(c)
	if !ok || current.Context.TenantMembershipID == nil {
		c.Status(http.StatusForbidden)
		return
	}
	mid, err := strconv.ParseUint(*current.Context.TenantMembershipID, 10, 64)
	if err != nil || mid == 0 {
		c.Status(http.StatusForbidden)
		return
	}
	id, err := commonapi.BindIDParam(c, "id")
	if err != nil {
		return
	}
	scope := service.ApplicationScope{Tenant: tenant, Principal: user, Membership: uint(mid), Ref: client.APIConsumerServiceReference{ServiceType: c.Param("kind"), ServiceID: id}}
	if c.Request.Method == http.MethodPost {
		searchMembers(c, func(term string) ([]client.ServiceMember, error) {
			return h.access.ManagerCandidates(c.Request.Context(), scope, term)
		})
		return
	}
	if c.Request.Method == http.MethodGet {
		var view *service.ApplicationAccessView
		view, err = h.access.List(c.Request.Context(), scope)
		if err == nil {
			c.JSON(http.StatusOK, view)
			return
		}
	} else {
		targetID, bindErr := commonapi.BindIDParam(c, "target_id")
		if bindErr != nil {
			return
		}
		err = h.access.Change(c.Request.Context(), scope, c.Param("target"), targetID, c.Request.Method == http.MethodPut)
		if err == nil {
			c.Status(http.StatusNoContent)
			return
		}
	}
	accessError(c, err)
}

func accessError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, commonapi.ErrForbidden), errors.Is(err, service.ErrMapDenied), errors.Is(err, service.ErrQueryDenied):
		c.Status(http.StatusForbidden)
	case errors.Is(err, commonapi.ErrBadRequest):
		c.Status(http.StatusBadRequest)
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.Status(http.StatusNotFound)
	default:
		c.Status(http.StatusServiceUnavailable)
	}
}
