package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	commonauth "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/modulelifecycle"
	_ "github.com/addp/ontology/docs"
	permissions "github.com/addp/ontology/internal/authorization"
	"github.com/addp/ontology/internal/service"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

func SetupRouter(systemURL string, lifecycle *modulelifecycle.Controller, revisions RevisionCommands, platformDefinitions PlatformContextReader, issuer service.ExecutionAuthorizationIssuer) *gin.Engine {
	router := modulelifecycle.NewRouter()
	router.Use(commoni18n.I18nMiddleware())
	swaggerHandler := *swaggerFiles.Handler
	router.GET("/swagger/*any", ginSwagger.WrapHandler(&swaggerHandler, ginSwagger.InstanceName("ontology")))
	lifecycle.RegisterHealthRoutes(router)
	router.Use(lifecycle.RequireReady())
	api := router.Group("/api/v1/ontology")
	api.Use(commonauth.MustNewMiddleware(commonauth.MiddlewareConfig{SystemURL: systemURL}))
	h := &Handler{revisions: revisions, platformDefinitions: platformDefinitions, issuer: issuer}
	inspection := api.Group("/platform/definitions")
	inspection.Use(commonauth.MustNewContextGuard("platform"), platformUserBoundary,
		commonauth.MustNewPermissionGuard(permissions.PermissionOntologyPlatformDefinitionRead), platformReadScope)
	inspection.GET("", h.PlatformDefinitions)
	inspection.GET("/:capability", h.PlatformDefinition)
	api.Use(commonauth.MustNewContextGuard("tenant"))
	api.GET("/execution-read-scope", GetExecutionReadScope)
	api.GET("/platform/capabilities", semanticBoundary("platform.capabilities.list"), tenantPermissions(permissions.PermissionOntologySemanticRead), h.PlatformCapabilities)
	api.GET("/platform/capabilities/:capability", semanticBoundary("platform.capability.context"), tenantPermissions(permissions.PermissionOntologySemanticRead), h.PlatformCapabilityContext)
	api.GET("/ontologies/:ontology_id/semantic/classes", semanticBoundary("ontology.classes.list"), tenantPermissions(permissions.PermissionOntologySemanticRead), h.ListClasses)
	api.GET("/ontologies/:ontology_id/semantic/classes/:class_id", semanticBoundary("ontology.class.context"), tenantPermissions(permissions.PermissionOntologySemanticRead), h.ClassContext)
	api.POST("/ontologies/:ontology_id/semantic/rules/:rule_id/evaluate", semanticBoundaryWithTimeout("ontology.rule.evaluate", 15*time.Second), tenantPermissions(permissions.PermissionOntologySemanticRead), h.EvaluateBusiness)
	api.Use(userBoundary)
	api.POST("/ontologies/:ontology_id/semantic/rules/:rule_id/trial", commonauth.MustNewPermissionGuard(permissions.PermissionOntologySemanticRead), tenantPermissions(permissions.PermissionOntologySemanticRead), h.Trial)
	api.GET("/ontologies", commonauth.MustNewPermissionGuard(permissions.PermissionOntologyRevisionRead), tenantPermissions(permissions.PermissionOntologyRevisionRead), h.ListOntologies)
	api.GET("/ontologies/:ontology_id/revisions", commonauth.MustNewPermissionGuard(permissions.PermissionOntologyRevisionRead), tenantPermissions(permissions.PermissionOntologyRevisionRead), h.ListRevisions)
	api.GET("/ontologies/:ontology_id", commonauth.MustNewPermissionGuard(permissions.PermissionOntologyRevisionRead), tenantPermissions(permissions.PermissionOntologyRevisionRead), h.Head)
	api.POST("/ontologies/:ontology_id/revisions", commonauth.MustNewPermissionGuard(permissions.PermissionOntologyRevisionUpdate), tenantPermissions(permissions.PermissionOntologyRevisionUpdate), h.Create)
	api.GET("/ontologies/:ontology_id/revisions/:revision", commonauth.MustNewPermissionGuard(permissions.PermissionOntologyRevisionRead), tenantPermissions(permissions.PermissionOntologyRevisionRead), h.Get)
	api.PUT("/ontologies/:ontology_id/revisions/:revision", commonauth.MustNewPermissionGuard(permissions.PermissionOntologyRevisionUpdate), tenantPermissions(permissions.PermissionOntologyRevisionUpdate), h.Save)
	api.POST("/ontologies/:ontology_id/revisions/:revision/submit", commonauth.MustNewPermissionGuard(permissions.PermissionOntologyRevisionUpdate), tenantPermissions(permissions.PermissionOntologyRevisionUpdate), h.Submit)
	api.POST("/ontologies/:ontology_id/revisions/:revision/return", commonauth.MustNewPermissionGuard(permissions.PermissionOntologyRevisionUpdate), tenantPermissions(permissions.PermissionOntologyRevisionUpdate), h.Return)
	api.POST("/ontologies/:ontology_id/revisions/:revision/publish", commonauth.MustNewPermissionGuard(permissions.PermissionOntologyRevisionPublish, "system.execution_authorization.create"), tenantPermissions(permissions.PermissionOntologyRevisionPublish, "system.execution_authorization.create"), h.Publish)
	api.POST("/ontologies/:ontology_id/revisions/:revision/withdraw", commonauth.MustNewPermissionGuard(permissions.PermissionOntologyRevisionPublish), tenantPermissions(permissions.PermissionOntologyRevisionPublish), h.Withdraw)
	api.POST("/ontologies/:ontology_id/revisions/:revision/rebuild", commonauth.MustNewPermissionGuard(permissions.PermissionOntologyRevisionPublish, "system.execution_authorization.create"), tenantPermissions(permissions.PermissionOntologyRevisionPublish, "system.execution_authorization.create"), h.Rebuild)
	api.GET("/ontologies/:ontology_id/projections/:generation", commonauth.MustNewPermissionGuard(permissions.PermissionOntologyRevisionRead), tenantPermissions(permissions.PermissionOntologyRevisionRead), h.Projection)
	api.GET("/ontologies/:ontology_id/revisions/:revision/projection", commonauth.MustNewPermissionGuard(permissions.PermissionOntologyRevisionRead), tenantPermissions(permissions.PermissionOntologyRevisionRead), h.LatestProjection)
	return router
}

func semanticBoundary(tool string) gin.HandlerFunc {
	return semanticBoundaryWithTimeout(tool, 5*time.Second)
}

func semanticBoundaryWithTimeout(tool string, timeout time.Duration) gin.HandlerFunc {
	guard, err := commonauth.NewDelegatedRouteGuard(commonauth.DelegatedRouteGuardConfig{
		Audience: "ontology", RequiredScopes: []string{tool}, RequiredPermissions: []string{permissions.PermissionOntologySemanticRead},
	})
	if err != nil {
		panic(err)
	}
	return func(c *gin.Context) {
		a, ok := commonauth.AuthContextFromGin(c)
		if ok && a.Token.Type == "delegated_access_token" {
			if a.Context.TenantMembershipID == nil {
				c.AbortWithStatusJSON(http.StatusForbidden, ErrorResponse{Error: commoni18n.T(c, commoni18n.MsgForbidden), ErrorCode: "permission_denied"})
				return
			}
			ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
			defer cancel()
			c.Request = c.Request.WithContext(ctx)
			guard(c)
			return
		}
		userBoundary(c)
	}
}

func userBoundary(c *gin.Context) {
	userTokenBoundary(c, true)
}

func platformUserBoundary(c *gin.Context) {
	userTokenBoundary(c, false)
}

func userTokenBoundary(c *gin.Context, tenant bool) {
	a, ok := commonauth.AuthContextFromGin(c)
	fields := strings.Fields(c.GetHeader("Authorization"))
	validToken := a.Token.Type == "first_party_access_token" ||
		(a.Token.Type == "oauth_access_token" && slices.Contains(a.Client.Scopes, "addp.api") && slices.Contains(a.Client.Audiences, "addp.api"))
	if !ok || a.Principal.Type != "user" || (tenant && a.Context.TenantMembershipID == nil) || !validToken ||
		len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") || !strings.HasPrefix(fields[1], "addp_at_") {
		c.AbortWithStatusJSON(http.StatusForbidden, ErrorResponse{Error: commoni18n.T(c, commoni18n.MsgForbidden), ErrorCode: "permission_denied"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 35*time.Second)
	defer cancel()
	c.Request = c.Request.WithContext(ctx)
	c.Next()
}

func platformReadScope(c *gin.Context) {
	for _, scope := range commonauth.RolePermissionScopes(c, permissions.PermissionOntologyPlatformDefinitionRead) {
		if scope.Type == "platform" {
			c.Next()
			return
		}
	}
	c.AbortWithStatusJSON(http.StatusForbidden, ErrorResponse{Error: commoni18n.T(c, commoni18n.MsgForbidden), ErrorCode: "permission_denied"})
}

// A Role Permission candidate is not an effective Tenant-wide grant.
func tenantPermissions(required ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		a, _ := commonauth.AuthContextFromGin(c)
		for _, permission := range required {
			allowed := false
			for _, scope := range commonauth.RolePermissionScopes(c, permission) {
				if scope.Type == "tenant" && scope.TenantID != nil && a.Context.TenantID != nil && *scope.TenantID == *a.Context.TenantID {
					allowed = true
					break
				}
			}
			if !allowed {
				c.AbortWithStatusJSON(http.StatusForbidden, ErrorResponse{Error: commoni18n.T(c, commoni18n.MsgForbidden), ErrorCode: "permission_denied"})
				return
			}
		}
		c.Next()
	}
}
