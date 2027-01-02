package api

import (
	"io"
	"net/http"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/engineaccess"
	"github.com/gin-gonic/gin"
)

// @Summary 按次核验知识库 Git 同步 | Authorize one Knowledge Git sync execution
// @Description 仅限原租户 Knowledge 服务和当前执行租约。issue 返回授权编号，probe 核对版本，read 仅交付一次。 | Requires the current Knowledge service lease. Issue, probe or fetch one snapshot.
// @Tags 源数据授权 | Source Data Grants
// @Accept json
// @Produce json,octet-stream
// @Security BearerAuth
// @Param request body engineaccess.GitSyncRequest true "执行与租约 | Execution and lease"
// @Success 201 {object} map[string]string "授权编号 | Authorization reference"
// @Success 204 "当前版本 | Current Git blob"
// @Success 200 {file} binary "原件 | Document"
// @Header 200,204 {string} X-ADDP-Git-Blob "文件对象版本 | Blob ID"
// @Failure 400,401,403,404,409,500,503 {object} IAMErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.execution_authorization.execute"]
// @Router /knowledge/git-sync-accesses [post]
func (h knowledgeGitHandler) syncAccess(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	actor, tenant, ok := knowledgeMachine(c)
	if !ok {
		return
	}
	var req engineaccess.GitSyncRequest
	if bindManagerFileRequest(c, &req, "execution_id", "lease_token", "authorization_id", "operation") != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	ctx := c.Request.Context()
	a, err := h.service.AuthorizeGitSync(ctx, tenant, actor, req, "")
	if err != nil {
		respondIndependentGrantError(c, err)
		return
	}
	if req.Operation == "issue" {
		c.JSON(http.StatusCreated, gin.H{"authorization_id": a.AuthorizationID})
		return
	}
	engine, err := h.engines.GetForConnection(a.Target.EngineID, tenant)
	if err != nil || engine == nil || engine.EngineType != "git" || engine.ConnectionVersion != a.ConnectionVersion {
		respondIAMError(c, commonapi.ErrForbidden)
		return
	}
	provider, err := plugin.Get(engine.EngineType)
	reader, ok := provider.(plugin.ContentReadableProvider)
	if err != nil || !ok {
		respondIndependentGrantError(c, engineaccess.ErrIndependentGrantSourceUnavailable)
		return
	}
	conn := plugin.ConnectionInfo(engine.ConnectionInfo)
	blob, err := knowledgeGitBlob(ctx, reader, conn, a.Target)
	if err != nil {
		respondIndependentGrantError(c, engineaccess.ErrIndependentGrantSourceUnavailable)
		return
	}
	var body []byte
	if req.Operation == "read" {
		stream, err := reader.OpenContent(ctx, conn, a.Target, plugin.ReadOptions{})
		if err != nil {
			respondIndependentGrantError(c, engineaccess.ErrIndependentGrantSourceUnavailable)
			return
		}
		const max = 8 << 20
		body, err = io.ReadAll(io.LimitReader(stream, max+1))
		stream.Close()
		if err != nil || len(body) == 0 || len(body) > max {
			respondIndependentGrantError(c, engineaccess.ErrIndependentGrantSourceUnavailable)
			return
		}
	}
	if _, err = h.service.AuthorizeGitSync(ctx, tenant, actor, req, blob); err != nil {
		respondIndependentGrantError(c, err)
		return
	}
	c.Header("X-ADDP-Git-Blob", blob)
	if req.Operation == "probe" {
		c.Status(http.StatusNoContent)
		return
	}
	writeKnowledgeDocument(c, "application/octet-stream", body)
}
