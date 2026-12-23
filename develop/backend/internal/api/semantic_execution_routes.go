package api

import (
	"context"
	"net/http"

	"github.com/addp/common/inference"
	commonauth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	developi18n "github.com/addp/develop/backend/i18n"
	developauthorization "github.com/addp/develop/backend/internal/authorization"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type semanticExecutionReader interface {
	Read(context.Context, uint, string) (inference.SemanticExecution, error)
}
type semanticExecutionHandler struct{ reader semanticExecutionReader }

func registerSemanticExecutionRoutes(api *gin.RouterGroup, reader semanticExecutionReader) {
	h := semanticExecutionHandler{reader}
	api.GET("/runtime/semantic-executions/:execution_id", commonauth.MustNewServiceClientGuard("addp-inference"), commonauth.MustNewPermissionGuard(developauthorization.PermissionDevelopSemanticExecutionRead), h.Get)
	api.GET("/runtime/detection-executions/:execution_id", commonauth.MustNewServiceClientGuard("addp-inference"), commonauth.MustNewPermissionGuard(developauthorization.PermissionDevelopDetectionExecutionRead), h.Detection)
	api.GET("/runtime/prompt-executions/:execution_id", commonauth.MustNewServiceClientGuard("addp-inference"), commonauth.MustNewPermissionGuard(developauthorization.PermissionDevelopPromptExecutionRead), h.Prompt)
}

// Get godoc
// @Summary 核验语义分割执行绑定 | Verify a live semantic execution binding
// @Description 仅同租户 Inference 可回查当前工作流尝试及其冻结档案。 | Only same-tenant Inference may check the current workflow attempt and pinned profile.
// @Tags Execution authorization
// @Produce json
// @Param execution_id path string true "执行 UUID | Execution UUID"
// @Success 200 {object} inference.SemanticExecution
// @Failure 400,401,403,404 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.semantic_execution.read"]
// @Router /runtime/semantic-executions/{execution_id} [get]
// @Security BearerAuth
func (h semanticExecutionHandler) Get(c *gin.Context) {
	h.read(c, false, false)
}

// Detection godoc
// @Summary 核验目标检测执行绑定 | Verify a live detection execution binding
// @Description 仅同租户 Inference 可回查当前工作流尝试及其冻结档案。 | Only same-tenant Inference may check the current workflow attempt and pinned profile.
// @Tags Execution authorization
// @Produce json
// @Param execution_id path string true "执行 UUID | Execution UUID"
// @Success 200 {object} inference.SemanticExecution
// @Failure 400,401,403,404 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.detection_execution.read"]
// @Router /runtime/detection-executions/{execution_id} [get]
// @Security BearerAuth
func (h semanticExecutionHandler) Detection(c *gin.Context) {
	h.read(c, true, false)
}

// Prompt godoc
// @Summary 核验批量分割执行绑定 | Verify a live prompt execution binding
// @Description 仅同租户 Inference 可回查当前工作流尝试及其冻结档案。 | Only same-tenant Inference may check the current workflow attempt and pinned profile.
// @Tags Execution authorization
// @Produce json
// @Param execution_id path string true "执行 UUID | Execution UUID"
// @Success 200 {object} inference.SemanticExecution
// @Failure 400,401,403,404 {object} map[string]string
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["develop.prompt_execution.read"]
// @Router /runtime/prompt-executions/{execution_id} [get]
// @Security BearerAuth
func (h semanticExecutionHandler) Prompt(c *gin.Context) {
	h.read(c, false, true)
}

func (h semanticExecutionHandler) read(c *gin.Context, detection, prompt bool) {
	c.Header("Cache-Control", "no-store")
	id := c.Param("execution_id")
	parsed, err := uuid.Parse(id)
	if err != nil || parsed == uuid.Nil || parsed.String() != id || c.Request.URL.RawQuery != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionParametersInvalid), "error_code": "execution_parameters_invalid"})
		return
	}
	b, err := h.reader.Read(c.Request.Context(), tenantIDValue(c), id)
	if err != nil || b.Detection != detection || (b.PromptTarget != "") != prompt {
		c.JSON(http.StatusNotFound, gin.H{"error": commoni18n.T(c, developi18n.MsgExecutionNotFound), "error_code": "execution_not_found"})
		return
	}
	c.JSON(http.StatusOK, b)
}
