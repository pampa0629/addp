package api

import (
	"errors"
	"net/http"
	"strings"

	commonapi "github.com/addp/common/api"
	commonAuth "github.com/addp/common/middleware/auth"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
)

type QueryAssetGrantHandler struct {
	grants *service.QueryAssetGrantService
}

func NewQueryAssetGrantHandler(grants *service.QueryAssetGrantService) *QueryAssetGrantHandler {
	return &QueryAssetGrantHandler{grants: grants}
}

// FulfillAssetGrant creates one idempotent Service query grant from an Asset authorization.
// @Summary 履约 Asset 查询服务授权 | Fulfill an Asset query service grant
// @Tags Service Resource Grants
// @Accept json
// @Produce json
// @Param source_identity path string true "Asset Authorization ID"
// @Param request body models.AssetQueryResourceGrantRequest true "查询服务授权目标 | Query service grant target"
// @Success 200 {object} models.AssetQueryResourceGrantResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.resource_grant.create"]
// @Router /runtime/resource-grants/query/{source_identity} [put]
func (h *QueryAssetGrantHandler) FulfillAssetGrant(c *gin.Context) {
	var request models.AssetQueryResourceGrantRequest
	if err := commonapi.BindOptionalJSONStrict(c, &request); err != nil {
		respondQueryAssetGrantError(c, service.ErrInvalidQueryAssetGrant)
		return
	}
	response, err := h.grants.Fulfill(c.Request.Context(), commonAuth.GetTenantID(c), strings.TrimSpace(c.Param("source_identity")), request)
	if err != nil {
		respondQueryAssetGrantError(c, err)
		return
	}
	c.JSON(http.StatusOK, response)
}

// RevokeAssetGrant idempotently creates a revocation tombstone for an Asset query grant.
// @Summary 撤销 Asset 查询服务授权 | Revoke an Asset query service grant
// @Tags Service Resource Grants
// @Accept json
// @Produce json
// @Param source_identity path string true "Asset Authorization ID"
// @Param request body models.AssetQueryResourceGrantRequest true "查询服务授权目标 | Query service grant target"
// @Success 200 {object} models.AssetQueryResourceGrantResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 403 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.resource_grant.revoke"]
// @Router /runtime/resource-grants/query/{source_identity} [delete]
func (h *QueryAssetGrantHandler) RevokeAssetGrant(c *gin.Context) {
	var request models.AssetQueryResourceGrantRequest
	if err := commonapi.BindOptionalJSONStrict(c, &request); err != nil {
		respondQueryAssetGrantError(c, service.ErrInvalidQueryAssetGrant)
		return
	}
	response, err := h.grants.Revoke(c.Request.Context(), commonAuth.GetTenantID(c), strings.TrimSpace(c.Param("source_identity")), request)
	if err != nil {
		respondQueryAssetGrantError(c, err)
		return
	}
	c.JSON(http.StatusOK, response)
}

func respondQueryAssetGrantError(c *gin.Context, err error) {
	status, code := http.StatusInternalServerError, "service_query_asset_grant_failed"
	switch {
	case errors.Is(err, service.ErrInvalidQueryAssetGrant):
		status, code = http.StatusBadRequest, "service_query_asset_grant_invalid"
	case errors.Is(err, service.ErrQueryAssetGrantContractDrift):
		status, code = http.StatusConflict, "service_query_asset_grant_contract_drift"
	case errors.Is(err, service.ErrQueryAssetGrantConflict):
		status, code = http.StatusConflict, "service_query_asset_grant_conflict"
	case errors.Is(err, service.ErrQueryAssetGrantUnavailable):
		status, code = http.StatusServiceUnavailable, "service_query_asset_grant_unavailable"
	}
	c.JSON(status, gin.H{"error": code, "error_code": code})
}
