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

type TileAssetGrantHandler struct {
	grants *service.TileAssetGrantService
}

func NewTileAssetGrantHandler(grants *service.TileAssetGrantService) *TileAssetGrantHandler {
	return &TileAssetGrantHandler{grants: grants}
}

// FulfillAssetGrant creates one idempotent Service tile grant from an Asset authorization.
// @Summary 履约 Asset 瓦片服务授权 | Fulfill an Asset tile service grant
// @Tags Service Resource Grants
// @Accept json
// @Produce json
// @Param source_identity path string true "Asset Authorization ID"
// @Param request body models.AssetTileResourceGrantRequest true "瓦片服务授权目标 | Tile service grant target"
// @Success 200 {object} models.AssetTileResourceGrantResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 503 {object} map[string]interface{}
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.resource_grant.create"]
// @Router /runtime/resource-grants/tile/{source_identity} [put]
func (h *TileAssetGrantHandler) FulfillAssetGrant(c *gin.Context) {
	var request models.AssetTileResourceGrantRequest
	if err := commonapi.BindOptionalJSONStrict(c, &request); err != nil {
		respondTileAssetGrantError(c, service.ErrInvalidTileAssetGrant)
		return
	}
	response, err := h.grants.Fulfill(c.Request.Context(), commonAuth.GetTenantID(c), strings.TrimSpace(c.Param("source_identity")), request)
	if err != nil {
		respondTileAssetGrantError(c, err)
		return
	}
	c.JSON(http.StatusOK, response)
}

// RevokeAssetGrant idempotently creates a revocation tombstone for an Asset tile grant.
// @Summary 撤销 Asset 瓦片服务授权 | Revoke an Asset tile service grant
// @Tags Service Resource Grants
// @Accept json
// @Produce json
// @Param source_identity path string true "Asset Authorization ID"
// @Param request body models.AssetTileResourceGrantRequest true "瓦片服务授权目标 | Tile service grant target"
// @Success 200 {object} models.AssetTileResourceGrantResponse
// @Failure 400 {object} map[string]interface{}
// @Failure 409 {object} map[string]interface{}
// @Failure 503 {object} map[string]interface{}
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["service.resource_grant.revoke"]
// @Router /runtime/resource-grants/tile/{source_identity} [delete]
func (h *TileAssetGrantHandler) RevokeAssetGrant(c *gin.Context) {
	var request models.AssetTileResourceGrantRequest
	if err := commonapi.BindOptionalJSONStrict(c, &request); err != nil {
		respondTileAssetGrantError(c, service.ErrInvalidTileAssetGrant)
		return
	}
	response, err := h.grants.Revoke(c.Request.Context(), commonAuth.GetTenantID(c), strings.TrimSpace(c.Param("source_identity")), request)
	if err != nil {
		respondTileAssetGrantError(c, err)
		return
	}
	c.JSON(http.StatusOK, response)
}

func respondTileAssetGrantError(c *gin.Context, err error) {
	status, code := http.StatusInternalServerError, "service_tile_asset_grant_failed"
	switch {
	case errors.Is(err, service.ErrInvalidTileAssetGrant):
		status, code = http.StatusBadRequest, "service_tile_asset_grant_invalid"
	case errors.Is(err, service.ErrTileAssetGrantContractDrift):
		status, code = http.StatusConflict, "service_tile_asset_grant_contract_drift"
	case errors.Is(err, service.ErrTileAssetGrantConflict):
		status, code = http.StatusConflict, "service_tile_asset_grant_conflict"
	case errors.Is(err, service.ErrTileAssetGrantUnavailable):
		status, code = http.StatusServiceUnavailable, "service_tile_asset_grant_unavailable"
	}
	c.JSON(status, gin.H{"error": code, "error_code": code})
}
