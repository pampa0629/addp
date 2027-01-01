package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/format"
	"github.com/addp/system/internal/iam"
	_ "github.com/addp/system/internal/models" // Swagger response definitions
	"github.com/addp/system/internal/repository"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type FormatPluginHandler struct {
	db      *gorm.DB
	engines *service.EngineService
}

type FormatReleaseApproval struct {
	EngineID       uint            `json:"engine_id" binding:"required"`
	ManifestDigest string          `json:"manifest_digest" binding:"required"`
	Manifest       json.RawMessage `json:"manifest" binding:"required" swaggertype:"object"`
}

type FormatBindingResponse struct {
	EngineID       uint            `json:"engine_id"`
	ManifestDigest string          `json:"manifest_digest"`
	Manifest       json.RawMessage `json:"manifest" swaggertype:"object"`
}

type FormatActivation struct {
	EngineID uint   `json:"engine_id" binding:"required"`
	PluginID string `json:"plugin_id" binding:"required,max=128"`
}

func formatManagementError(c *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = commonapi.ErrNotFound
	}
	respondIAMError(c, err)
}

func (h *FormatPluginHandler) change(c *gin.Context, event, entity string, details map[string]any, apply func(*gorm.DB) error) {
	ctx := c.Request.Context()
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := apply(tx); err != nil {
			return err
		}
		return iam.NewAuditWriter(iam.NewRepository(tx)).Write(ctx, iam.AuditEvent{Metadata: iamAuditMetadataWithStatus(c, http.StatusNoContent), EventName: event, Result: iam.AuditResultSucceeded, RiskLevel: iam.AuditRiskHigh, ModuleName: "system", EntityType: "format_plugin", EntityID: entity, Details: details})
	})
	if err != nil {
		formatManagementError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// Approve godoc
// @Summary 核准宿主上已部署的格式发布 | Approve a deployed format release
// @Description 核准宿主上已部署的格式发布 | Approve a deployed format release
// @Tags 格式插件 | Format plugins
// @Security BearerAuth
// @Produce json
// @Accept json
// @Param request body FormatReleaseApproval true "格式发布 | Format release"
// @Success 204 "已完成 | Completed"
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 404 {object} models.ErrorResponse
// @Failure 409 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.format_release.update"]
// @Router /platform/format-releases [put]
func (h *FormatPluginHandler) Approve(c *gin.Context) {
	var req FormatReleaseApproval
	if _, err := iamPlatformUserActor(c); err != nil {
		respondIAMError(c, err)
		return
	}
	if c.ShouldBindJSON(&req) != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	m, err := format.ParseExternalTableRelease(bytes.NewReader(req.Manifest))
	if err != nil || len(m.Descriptor.ID) > 128 || len(m.Descriptor.Version) > 128 || len(m.Descriptor.Format) > 128 {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	h.change(c, "format_release.approved", m.Descriptor.ID, map[string]any{"engine_id": req.EngineID, "release_version": m.Descriptor.Version, "manifest_digest": req.ManifestDigest}, func(tx *gorm.DB) error {
		return repository.ApproveFormatDeployment(tx, req.EngineID, m, req.ManifestDigest)
	})
}

// Withdraw godoc
// @Summary 撤回格式发布 | Withdraw a format release
// @Description 撤回格式发布 | Withdraw a format release
// @Tags 格式插件 | Format plugins
// @Security BearerAuth
// @Produce json
// @Param plugin path string true "插件 ID | Plugin ID"
// @Param version query string true "发布版本 | Release version"
// @Success 204 "已完成 | Completed"
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 404 {object} models.ErrorResponse
// @Failure 409 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.format_release.update"]
// @Router /platform/format-releases/{plugin} [delete]
func (h *FormatPluginHandler) Withdraw(c *gin.Context) {
	if _, err := iamPlatformUserActor(c); err != nil {
		respondIAMError(c, err)
		return
	}
	plugin, version := c.Param("plugin"), c.Query("version")
	if version == "" {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	h.change(c, "format_release.withdrawn", plugin, map[string]any{"release_version": version}, func(tx *gorm.DB) error { return repository.WithdrawFormatRelease(tx, plugin, version) })
}

// Enable godoc
// @Summary 启用租户格式 | Enable a format for the tenant
// @Description 启用租户格式 | Enable a format for the tenant
// @Tags 格式插件 | Format plugins
// @Security BearerAuth
// @Produce json
// @Accept json
// @Param format path string true "格式 ID | Format ID"
// @Param request body FormatActivation true "插件选择 | Selected plugin"
// @Success 204 "已完成 | Completed"
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 404 {object} models.ErrorResponse
// @Failure 409 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.format_activation.update"]
// @Router /tenant/format-activations/{format} [put]
func (h *FormatPluginHandler) Enable(c *gin.Context) {
	_, tenant, err := iamTenantUserActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	var req FormatActivation
	if c.ShouldBindJSON(&req) != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	id := c.Param("format")
	h.change(c, "format_activation.enabled", id, map[string]any{"engine_id": req.EngineID, "plugin_id": req.PluginID}, func(tx *gorm.DB) error {
		return repository.EnableFormatPlugin(tx, tenant, req.EngineID, id, req.PluginID)
	})
}

// Disable godoc
// @Summary 停用租户格式 | Disable a format for the tenant
// @Description 停用租户格式 | Disable a format for the tenant
// @Tags 格式插件 | Format plugins
// @Security BearerAuth
// @Produce json
// @Param format path string true "格式 ID | Format ID"
// @Success 204 "已完成 | Completed"
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 404 {object} models.ErrorResponse
// @Failure 409 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.format_activation.update"]
// @Router /tenant/format-activations/{format} [delete]
func (h *FormatPluginHandler) Disable(c *gin.Context) {
	_, tenant, err := iamTenantUserActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	id := c.Param("format")
	h.change(c, "format_activation.disabled", id, nil, func(tx *gorm.DB) error { return repository.DisableFormatPlugin(tx, tenant, id) })
}

// DisableEngine godoc
// @Summary 停用本租户在宿主上的格式 | Disable tenant formats on a host
// @Description 停用本租户在宿主上的格式 | Disable tenant formats on a host
// @Tags 格式插件 | Format plugins
// @Security BearerAuth
// @Produce json
// @Param id path int true "引擎 ID | Engine ID"
// @Success 204 "已完成 | Completed"
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 404 {object} models.ErrorResponse
// @Failure 409 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.format_activation.update"]
// @Router /tenant/format-activations/engines/{id} [delete]
func (h *FormatPluginHandler) DisableEngine(c *gin.Context) {
	_, tenant, err := iamTenantUserActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	engine, err := parseIAMActorID(c.Param("id"))
	if err != nil {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	h.change(c, "format_engine.disabled", strconv.FormatUint(uint64(engine), 10), nil, func(tx *gorm.DB) error { return repository.DisableTenantFormatEngine(tx, tenant, engine) })
}

// Resolve godoc
// @Summary 解析已启用的格式发布 | Resolve the active tenant format release
// @Description 解析已启用的格式发布 | Resolve the active tenant format release
// @Tags 格式插件 | Format plugins
// @Security BearerAuth
// @Produce json
// @Param format path string true "格式 ID | Format ID"
// @Success 200 {object} FormatBindingResponse
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 404 {object} models.ErrorResponse
// @Failure 409 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_descriptor.read"]
// @Router /runtime/format-bindings/{format} [get]
func (h *FormatPluginHandler) Resolve(c *gin.Context) {
	_, tenant, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	binding, err := repository.EnabledFormatPlugin(c.Request.Context(), h.db, tenant, c.Param("format"))
	if err != nil {
		formatManagementError(c, err)
		return
	}
	c.JSON(http.StatusOK, FormatBindingResponse{EngineID: binding.EngineID, ManifestDigest: binding.ManifestDigest, Manifest: json.RawMessage(binding.Declaration)})
}

// Candidates godoc
// @Summary 按扩展名查找本租户启用的格式 | Discover enabled tenant formats by extension
// @Description 按扩展名查找本租户启用的格式 | Discover enabled tenant formats by extension
// @Tags 格式插件 | Format plugins
// @Security BearerAuth
// @Produce json
// @Param extension query string true "小写扩展名（含点） | Lowercase extension including dot"
// @Success 200 {array} FormatBindingResponse
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 404 {object} models.ErrorResponse
// @Failure 409 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.engine_descriptor.read"]
// @Router /runtime/format-bindings [get]
func (h *FormatPluginHandler) Candidates(c *gin.Context) {
	_, tenant, _, err := iamTenantActor(c)
	if err != nil {
		respondIAMError(c, err)
		return
	}
	ext := c.Query("extension")
	if len(ext) < 2 || ext[0] != '.' {
		respondIAMError(c, commonapi.ErrBadRequest)
		return
	}
	rows, err := repository.FormatCandidates(c.Request.Context(), h.db, tenant, ext)
	if err != nil {
		formatManagementError(c, err)
		return
	}
	result := make([]FormatBindingResponse, 0, len(rows))
	for _, row := range rows {
		result = append(result, FormatBindingResponse{EngineID: row.EngineID, ManifestDigest: row.ManifestDigest, Manifest: json.RawMessage(row.Declaration)})
	}
	c.JSON(http.StatusOK, result)
}

type FormatRuntimeRegistration struct {
	Name   string `json:"name" binding:"required,max=255"`
	Origin string `json:"origin" binding:"required,max=512"`
}

// RegisterFormatRuntime godoc
// @Summary 登记独立格式 Runtime | Register an independent format runtime
// @Description 按公开 HTTPS 地址发现单表格式，登记平台扩展引擎。核准和租户启用另行办理。 | Discover table formats over public HTTPS and register a platform extension engine. Approval and tenant activation are separate.
// @Tags 格式插件 | Format plugins
// @Security BearerAuth
// @Accept json
// @Param request body FormatRuntimeRegistration true "独立格式引擎 | Independent format engine"
// @Success 204 "已登记 | Registered"
// @Failure 400 {object} models.ErrorResponse
// @Failure 401 {object} models.ErrorResponse
// @Failure 403 {object} models.ErrorResponse
// @Failure 409 {object} models.ErrorResponse
// @Failure 500 {object} models.ErrorResponse
// @x-addp-auth-mode "permission"
// @x-addp-required-permissions ["system.format_release.update","platform.engine_deployment.create"]
// @Router /platform/format-releases/hosts [post]
func (h *FormatPluginHandler) RegisterFormatRuntime(c *gin.Context) {
	if _, err := iamPlatformUserActor(c); err != nil {
		formatManagementError(c, err)
		return
	}
	var req FormatRuntimeRegistration
	if c.ShouldBindJSON(&req) != nil {
		formatManagementError(c, commonapi.ErrBadRequest)
		return
	}
	engine, err := h.engines.PrepareFormatRuntime(c.Request.Context(), req.Name, req.Origin)
	if err != nil {
		formatManagementError(c, err)
		return
	}
	details := map[string]any{"engine_type": engine.EngineType}
	h.change(c, "format_runtime.registered", engine.Name, details, func(tx *gorm.DB) error {
		if err := service.RegisterFormatRuntime(tx, engine); err != nil {
			return err
		}
		details["engine_id"] = engine.ID
		return nil
	})
}
