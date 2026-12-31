package api

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"

	commonapi "github.com/addp/common/api"
	_ "github.com/addp/system/internal/models" // Swagger response definitions
	"github.com/addp/system/internal/repository"
	"github.com/gin-gonic/gin"
)

type FormatManagementPage struct {
	Total      int64 `json:"total"`
	Page       int   `json:"page"`
	PageSize   int   `json:"page_size"`
	TotalPages int   `json:"total_pages"`
}

type FormatReleasePage struct {
	FormatManagementPage
	Data []repository.FormatReleaseSummary `json:"data"`
}

type TenantFormatChoicePage struct {
	FormatManagementPage
	Data []repository.TenantFormatChoice `json:"data"`
}

// ListRuntimeFormatCapabilities godoc
// @Summary 查询 Runtime-bound 内置格式能力 | List built-in Runtime-bound format capabilities
// @Description 返回需要受控 Workflow Runtime 的内置格式及当前 GeoPython 宿主可用性。该清单不代表外部发布或租户启用。 | Returns built-in formats that require a controlled Workflow Runtime and current GeoPython host availability. This inventory is not an external release or tenant activation.
// @Tags 格式插件 | Format plugins
// @Security BearerAuth
// @Produce json
// @Success 200 {array} repository.RuntimeFormatCapability
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.format_release.update"]
// @Router /platform/format-releases/capabilities [get]
func (h *FormatPluginHandler) ListRuntimeFormatCapabilities(c *gin.Context) {
	if _, err := iamPlatformUserActor(c); err != nil {
		formatManagementError(c, err)
		return
	}
	rows, err := repository.ListRuntimeFormatCapabilities(c.Request.Context(), h.db)
	if err != nil {
		formatManagementError(c, err)
		return
	}
	c.JSON(200, rows)
}

// ListTenantRuntimeFormatCapabilities godoc
// @Summary 查询租户可见的 Runtime-bound 内置格式能力 | List tenant-visible built-in Runtime-bound format capabilities
// @Description Runtime 可用性是平台级信号，租户启用仍然只作用于外部格式发布。 | Runtime availability is a platform signal. Tenant activation remains limited to external releases.
// @Tags 格式插件 | Format plugins
// @Security BearerAuth
// @Produce json
// @Success 200 {array} repository.RuntimeFormatCapability
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.format_activation.update"]
// @Router /tenant/format-activations/capabilities [get]
func (h *FormatPluginHandler) ListTenantRuntimeFormatCapabilities(c *gin.Context) {
	if _, _, err := iamTenantUserActor(c); err != nil {
		formatManagementError(c, err)
		return
	}
	rows, err := repository.ListRuntimeFormatCapabilities(c.Request.Context(), h.db)
	if err != nil {
		formatManagementError(c, err)
		return
	}
	c.JSON(200, rows)
}

// ListFormatPluginHosts godoc
// @Summary 查询格式插件核准宿主 | List hosts for format plugin approval
// @Description 返回可作为格式插件部署证据的活动内置 geopython 宿主，不包含连接信息 | Returns active built-in geopython hosts that can provide deployment evidence without connection details
// @Tags 格式插件 | Format plugins
// @Security BearerAuth
// @Produce json
// @Success 200 {array} repository.FormatPluginHost
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.format_release.update"]
// @Router /platform/format-releases/hosts [get]
func (h *FormatPluginHandler) ListFormatPluginHosts(c *gin.Context) {
	if _, err := iamPlatformUserActor(c); err != nil {
		formatManagementError(c, err)
		return
	}
	hosts, err := repository.ListFormatPluginHosts(c.Request.Context(), h.db)
	if err != nil {
		formatManagementError(c, err)
		return
	}
	c.JSON(200, hosts)
}

func formatManagementQuery(query string) (page, size int, search string, err error) {
	values, err := url.ParseQuery(query)
	if err != nil {
		return 0, 0, "", commonapi.ErrBadRequest
	}
	page, size = 1, 20
	for key, items := range values {
		if len(items) != 1 {
			return 0, 0, "", commonapi.ErrBadRequest
		}
		if key == "search" {
			search = strings.TrimSpace(items[0])
			if len([]rune(search)) > 128 || strings.IndexFunc(search, unicode.IsControl) >= 0 {
				return 0, 0, "", commonapi.ErrBadRequest
			}
			continue
		}
		value, err := strconv.Atoi(items[0])
		if err != nil || value < 1 {
			return 0, 0, "", commonapi.ErrBadRequest
		}
		switch {
		case key == "page" && value <= 1_000_000:
			page = value
		case key == "page_size" && value <= 100:
			size = value
		default:
			return 0, 0, "", commonapi.ErrBadRequest
		}
	}
	return page, size, search, nil
}

// ListReleases godoc
// @Summary 查询已登记的格式发布 | List registered format releases
// @Description 返回平台核准或撤回的格式发布 | Returns approved or withdrawn platform format releases
// @Tags 格式插件 | Format plugins
// @Security BearerAuth
// @Produce json
// @Param page query int false "页码 | Page" default(1)
// @Param page_size query int false "每页数量 | Page size" default(20)
// @Param search query string false "按格式、插件或版本搜索 | Search format, plugin or version"
// @Success 200 {object} FormatReleasePage
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.format_release.update"]
// @Router /platform/format-releases [get]
func (h *FormatPluginHandler) ListReleases(c *gin.Context) {
	if _, err := iamPlatformUserActor(c); err != nil {
		formatManagementError(c, err)
		return
	}
	page, size, search, err := formatManagementQuery(c.Request.URL.RawQuery)
	if err != nil {
		formatManagementError(c, err)
		return
	}
	rows, total, err := repository.ListFormatReleases(c.Request.Context(), h.db, page, size, search)
	if err != nil {
		formatManagementError(c, err)
		return
	}
	commonapi.RespondPaginated(c, rows, total, page, size)
}

// ListTenantChoices godoc
// @Summary 查询本租户的格式插件选项 | List format plugin choices for the tenant
// @Description 返回平台核准的候选和本租户保存的选项 | Returns platform-approved candidates and this tenant's saved choices
// @Tags 格式插件 | Format plugins
// @Security BearerAuth
// @Produce json
// @Param page query int false "页码 | Page" default(1)
// @Param page_size query int false "每页数量 | Page size" default(20)
// @Param search query string false "按格式、插件或版本搜索 | Search format, plugin or version"
// @Success 200 {object} TenantFormatChoicePage
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.format_activation.update"]
// @Router /tenant/format-activations [get]
func (h *FormatPluginHandler) ListTenantChoices(c *gin.Context) {
	_, tenant, err := iamTenantUserActor(c)
	if err != nil {
		formatManagementError(c, err)
		return
	}
	page, size, search, err := formatManagementQuery(c.Request.URL.RawQuery)
	if err != nil {
		formatManagementError(c, err)
		return
	}
	rows, total, err := repository.ListTenantFormatChoices(c.Request.Context(), h.db, tenant, page, size, search)
	if err != nil {
		formatManagementError(c, err)
		return
	}
	commonapi.RespondPaginated(c, rows, total, page, size)
}
