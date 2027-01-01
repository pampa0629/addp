package api

import (
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/middleware"
	"github.com/gin-gonic/gin"
)

func RegisterFormatPluginRoutes(api *gin.RouterGroup, runtime *IAMRuntime, h *FormatPluginHandler) error {
	platform, err := middleware.NewIAMContextGuard("platform")
	if err != nil {
		return err
	}
	tenant, err := middleware.NewIAMContextGuard("tenant")
	if err != nil {
		return err
	}
	serviceTenant, err := middleware.NewIAMServiceContextGuard("tenant")
	if err != nil {
		return err
	}
	p := api.Group("/platform/format-releases")
	p.Use(runtime.Authentication, runtime.UserAccessCredential, platform, sharedauth.MustNewPermissionGuard(authorization.PermissionSystemFormatReleaseUpdate))
	p.GET("", h.ListReleases)
	p.GET("/hosts", h.ListFormatPluginHosts)
	p.POST("/hosts", sharedauth.MustNewPermissionGuard(authorization.PermissionPlatformEngineDeploymentCreate), h.RegisterFormatRuntime)
	p.GET("/capabilities", h.ListFormatCapabilities)
	p.PUT("", h.Approve)
	p.DELETE("/:plugin", h.Withdraw)
	t := api.Group("/tenant/format-activations")
	t.Use(runtime.Authentication, runtime.UserAccessCredential, tenant, sharedauth.MustNewPermissionGuard(authorization.PermissionSystemFormatActivationUpdate))
	t.GET("", h.ListTenantChoices)
	t.GET("/capabilities", h.ListTenantFormatCapabilities)
	t.PUT("/:format", h.Enable)
	t.DELETE("/:format", h.Disable)
	t.DELETE("/engines/:id", h.DisableEngine)
	bindings := api.Group("/runtime/format-bindings")
	bindings.Use(runtime.Authentication, runtime.ServiceCredential, serviceTenant, sharedauth.MustNewPermissionGuard(authorization.PermissionSystemEngineDescriptorRead), sharedauth.MustNewServiceClientGuard("addp-geopython", "addp-meta", "addp-manager", "addp-transfer"))
	bindings.GET("/:format", h.Resolve)
	bindings.GET("", h.Candidates)
	return nil
}
