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

// ListFormatCapabilities godoc
// @Summary 查询格式能力目录 | List format capability inventory
// @Description 返回核心内置格式和依赖可独立管理 Runtime 的系统格式插件。内置格式不需要 Runtime，系统格式插件附带对应的 GeoPython 或 Model3D 宿主可用性。该清单不代表外部发布或租户启用。operations 按识别、元数据提取、读取、预览和写入列出声明方式、所需直接算子和逐宿主核验状态，不代表执行授权。 | Returns core built-in formats and system format plugins that require an independently managed runtime. Built-ins do not require a runtime. System plugins include availability of the corresponding GeoPython or Model3D host. This inventory is not an external release or tenant activation. Operations report declared identification, metadata, read, preview and write methods, required direct operators and per-host checks, without granting execution.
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
func (h *FormatPluginHandler) ListFormatCapabilities(c *gin.Context) {
	if _, err := iamPlatformUserActor(c); err != nil {
		formatManagementError(c, err)
		return
	}
	rows, err := h.engines.ListFormatCapabilities(c.Request.Context())
	if err != nil {
		formatManagementError(c, err)
		return
	}
	c.JSON(200, rows)
}

// ListTenantFormatCapabilities godoc
// @Summary 查询租户可见的格式能力目录 | List tenant-visible format capabilities
// @Description 返回核心内置格式和系统格式插件。Runtime 可用性是平台级信号，租户启用仍然只作用于外部格式发布。operations 按识别、元数据提取、读取、预览和写入列出声明方式、所需直接算子和逐宿主核验状态，不代表执行授权。 | Returns core built-in formats and system format plugins. Runtime availability is a platform signal. Tenant activation remains limited to external releases. Operations report declared identification, metadata, read, preview and write methods, required direct operators and per-host checks, without granting execution.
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
func (h *FormatPluginHandler) ListTenantFormatCapabilities(c *gin.Context) {
	if _, _, err := iamTenantUserActor(c); err != nil {
		formatManagementError(c, err)
		return
	}
	rows, err := h.engines.ListFormatCapabilities(c.Request.Context())
	if err != nil {
		formatManagementError(c, err)
		return
	}
	c.JSON(200, rows)
}

// ListFormatPluginHosts godoc
// @Summary 查询格式插件核准宿主 | List hosts for format plugin approval
// @Description 返回活动 GeoPython 和独立格式宿主及其报告的唯一发布和可选清单，独立宿主显示公开 HTTPS 地址。发现结果仍需核准。 | Returns active GeoPython and independent format hosts with unique reported releases and optional manifests, including public HTTPS origins for independent hosts. Discovery does not grant approval.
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
// @Description 返回平台核准或撤回的格式发布。operations 反映发布和部署状态，不代表租户启用。 | Returns approved or withdrawn format releases. Operations reflect approval and deployment, independent of tenant activation.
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
// @Description 返回平台核准的候选和本租户保存的选项。operations 按操作列出声明方式、Runtime 依赖和启用状态，部署声明缺失时为 null。 | Returns platform-approved candidates and this tenant's saved choices. Operations list declared methods, runtime requirements and activation status, or null for missing deployment declarations.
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
