package api

import (
	"errors"
	"net/http"
	"strconv"

	commonAPI "github.com/addp/common/api"
	"github.com/addp/common/engine/plugin"
	commonauth "github.com/addp/common/middleware/auth"
	manageri18n "github.com/addp/manager/i18n"
	"github.com/addp/manager/internal/service"
	"github.com/gin-gonic/gin"
)

// GitHistory godoc
// @Summary Git 文件历史 | Git file history
// @Description 按当前引用和精确路径查询，每页 20 条，需要历史读取授权。 | Lists 20 commits per page on the exact live ref and file with history access.
// @Tags 数据探查 | Data Explorer
// @Produce json
// @Security BearerAuth
// @Param locator query string true "当前文件定位符 | Current file locator"
// @Param page query int false "从 1 开始 | One-based page"
// @Success 200 {object} service.GitHistoryPage
// @Failure 400,401,403,404,503 {object} map[string]interface{} "请求、权限或来源错误 | Request, permission or source error"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["manager.content.read","manager.data_item.read"]
// @Router /git-history [get]
func (h *ExplorerHandler) GitHistory(c *gin.Context) { h.serveGitHistory(c, false) }

// GitHistoryContent godoc
// @Summary 预览历史文件 | Preview file revision
// @Description 在指定历史页复核完整提交，内嵌图片须同源且单独核权。 | Verify the full commit on this history page. Embedded images require independent authorization on the same ref.
// @Tags 数据探查 | Data Explorer
// @Produce octet-stream
// @Security BearerAuth
// @Param locator query string true "当前文件定位符 | Current file locator"
// @Param page query int false "从 1 开始 | One-based page"
// @Param revision query string true "完整提交 ID | Full commit ID"
// @Param image_locator query string false "同一引用下的图片定位符 | Image locator on the same ref"
// @Success 200 {file} binary "文本或图片 | Text or image"
// @Failure 400,401,403,404,503 {object} map[string]interface{} "请求、权限或来源错误 | Request, permission or source error"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["manager.content.read","manager.data_item.read"]
// @Router /git-history/content [get]
func (h *ExplorerHandler) GitHistoryContent(c *gin.Context) { h.serveGitHistory(c, true) }

func (h *ExplorerHandler) serveGitHistory(c *gin.Context, content bool) {
	commonAPI.NoStore(c)
	tenant := tenantIDFromContext(c)
	principal, ok := commonauth.PrincipalFromGin(c)
	if tenant == nil || !ok || principal.Type != "user" {
		accessDeniedToEngine(c)
		return
	}
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	q := service.GitHistoryQuery{Tenant: *tenant, Credential: commonauth.CanonicalBearerToken(c.GetHeader("Authorization")), Locator: c.Query("locator"), Page: page, Revision: c.Query("revision"), ImageLocator: c.Query("image_locator")}
	if err != nil || page < 1 || page > 100000 || q.Locator == "" || (!content && (q.Revision != "" || q.ImageLocator != "")) || (content && !(plugin.EngineCatalogSegment{Term: "ref", Kind: "commit", Name: q.Revision}).ValidGitRef()) {
		managerError(c, http.StatusBadRequest, manageri18n.MsgInvalidParam)
		return
	}
	result, body, mime, err := h.metadataService.GitHistory(c.Request.Context(), q, h.protectionStore)
	if err != nil {
		if writePreviewAuthorizationError(c, err) || writeCatalogPreviewError(c, err) {
			return
		}
		if errors.Is(err, service.ErrEngineAccessDenied) || errors.Is(err, service.ErrDownloadNotSupported) {
			accessDeniedToEngine(c)
			return
		}
		engineUnavailable(c)
		return
	}
	if !content {
		c.JSON(http.StatusOK, result)
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Disposition", "attachment")
	c.Data(http.StatusOK, mime, body)
}
