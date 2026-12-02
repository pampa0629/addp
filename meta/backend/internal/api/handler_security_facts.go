package api

import (
	"errors"
	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dataprotection"
	middlewarei18n "github.com/addp/common/middleware/i18n"
	metai18n "github.com/addp/meta/i18n"
	"net/http"
	"strings"

	commonAuth "github.com/addp/common/middleware/auth"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// GetDataItemSecurityFacts godoc
// @Summary 获取单个 DataItem 的安全技术事实 | Get security technical facts for one DataItem
// @Description 仅供 addp-security 使用，按当前 Tenant 和精确 fingerprint 返回无原值的字段结构事实 | Restricted to addp-security; returns value-free field structure facts by current tenant and exact fingerprint
// @Tags Meta Runtime
// @Produce json
// @Param fingerprint path string true "DataItem 指纹 | DataItem fingerprint"
// @Success 200 {object} dataprotection.DataItemSecurityFacts "安全技术事实 | Security technical facts"
// @Failure 404 {object} map[string]interface{} "DataItem 不存在 | DataItem not found"
// @Failure 422 {object} map[string]interface{} "结构事实不可用 | Structure facts unavailable"
// @Failure 500 {object} map[string]interface{} "服务器内部错误 | Internal server error"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["meta.security_facts.read"]
// @Router /runtime/data-items/{fingerprint}/security-facts [get]
// @Security BearerAuth
func (h *Handler) GetDataItemSecurityFacts(c *gin.Context) {
	fingerprint := strings.TrimSpace(c.Param("fingerprint"))
	facts, err := h.metadataQueryService.GetDataItemSecurityFacts(commonAuth.GetTenantID(c), fingerprint)
	if err != nil {
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "DataItem not found"})
		case strings.Contains(err.Error(), "unavailable"):
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "DataItem structure facts unavailable"})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read DataItem security facts"})
		}
		return
	}
	c.JSON(http.StatusOK, facts)
}

// ResolveProtectionItem godoc
// @Summary 核实选定保护数据项 | Resolve selected protection item
// @Description 仅供同租户 addp-security 核对选中项的引擎、数据项 ID 和完整路径，返回 Meta 规范身份 | Restricted to addp-security in the same tenant; verifies the selected engine, item ID and full path and returns its Meta identity
// @Tags Meta Runtime
// @Accept json
// @Produce json
// @Param request body dataprotection.SelectedItemRequest true "选中项 | Selected item"
// @Success 200 {object} dataprotection.SelectedItemIdentity "规范身份 | Canonical identity"
// @Failure 400 {object} map[string]interface{} "无效定位 | Invalid locator"
// @Failure 404 {object} map[string]interface{} "选中项不存在 | Selected item not found"
// @Failure 500 {object} map[string]interface{} "内部错误 | Internal error"
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["meta.security_facts.read"]
// @Router /runtime/data-items/security-identity [post]
// @Security BearerAuth
func (h *Handler) ResolveProtectionItem(c *gin.Context) {
	var request dataprotection.SelectedItemRequest
	if c.ShouldBindJSON(&request) != nil {
		commonapi.RespondError(c, http.StatusBadRequest, middlewarei18n.T(c, middlewarei18n.MsgInvalidParams))
		return
	}
	identity, err := h.metadataQueryService.ResolveProtectionItem(c.Request.Context(), commonAuth.GetTenantID(c), request.Locator)
	if err != nil {
		switch {
		case errors.Is(err, commonapi.ErrBadRequest):
			commonapi.RespondError(c, http.StatusBadRequest, middlewarei18n.T(c, middlewarei18n.MsgInvalidParams))
		case errors.Is(err, gorm.ErrRecordNotFound):
			commonapi.RespondError(c, http.StatusNotFound, middlewarei18n.T(c, metai18n.MsgItemSnapshotNotFound))
		default:
			commonapi.RespondError(c, http.StatusInternalServerError, middlewarei18n.T(c, metai18n.MsgItemSnapshotReadFailed))
		}
		return
	}
	c.JSON(http.StatusOK, identity)
}
