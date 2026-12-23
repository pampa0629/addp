package api

import (
	"net/http"

	commoninference "github.com/addp/common/inference"
	commonauth "github.com/addp/common/middleware/auth"
	i18nmiddleware "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/modulelifecycle"
	_ "github.com/addp/inference/docs"
	inferencei18n "github.com/addp/inference/i18n"
	inferenceauthorization "github.com/addp/inference/internal/authorization"
	"github.com/addp/inference/internal/config"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

func SetupRouter(cfg *config.Config, handler *Handler, lifecycle *modulelifecycle.Controller) *gin.Engine {
	router := modulelifecycle.NewRouter()
	router.Use(i18nmiddleware.I18nMiddleware())
	router.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
	lifecycle.RegisterHealthRoutes(router)
	router.Use(lifecycle.RequireReady())
	router.GET("/api/v1/inference/capabilities", handler.Capabilities)
	authMiddleware := commonauth.MustNewMiddleware(commonauth.MiddlewareConfig{SystemURL: cfg.SystemURL})
	permission := func(keys ...string) gin.HandlerFunc { return commonauth.MustNewPermissionGuard(keys...) }
	control := router.Group("/api/v1/inference")
	control.Use(authMiddleware)
	control.GET("/model-labels", commonauth.MustNewContextGuard("tenant"), permission(inferenceauthorization.PermissionInferenceModelLabelRead), handler.ListModelLabels)
	control.GET("/semantic-profile-labels", commonauth.MustNewContextGuard("tenant"), permission(inferenceauthorization.PermissionInferenceModelLabelRead), handler.ListSemanticProfileLabels)
	control.GET("/detection-profile-labels", commonauth.MustNewContextGuard("tenant"), permission(inferenceauthorization.PermissionInferenceModelLabelRead), handler.ListDetectionProfileLabels)
	control.GET("/prompt-profile-labels", commonauth.MustNewContextGuard("tenant"), permission(inferenceauthorization.PermissionInferenceModelLabelRead), handler.ListPromptProfileLabels)
	control.GET("/provider-templates", permission(inferenceauthorization.PermissionInferenceProviderRead), handler.ListProviderTemplates)
	providers := control.Group("/provider-connections")
	providers.GET("", permission(inferenceauthorization.PermissionInferenceProviderRead), handler.ListProviders)
	providers.POST("", permission(inferenceauthorization.PermissionInferenceProviderCreate), handler.CreateProvider)
	providers.GET("/:id", permission(inferenceauthorization.PermissionInferenceProviderRead), handler.GetProvider)
	providers.PUT("/:id", permission(inferenceauthorization.PermissionInferenceProviderUpdate), handler.UpdateProvider)
	providers.DELETE("/:id", permission(inferenceauthorization.PermissionInferenceProviderDelete), handler.DeleteProvider)
	providers.PUT("/:id/credential", permission(inferenceauthorization.PermissionInferenceProviderCredentialUpdate), handler.SetCredential)
	providers.DELETE("/:id/credential", permission(inferenceauthorization.PermissionInferenceProviderCredentialUpdate), handler.DeleteCredential)
	providers.POST("/:id/discover-models", permission(inferenceauthorization.PermissionInferenceProviderRead, inferenceauthorization.PermissionInferenceDeploymentExecute), handler.DiscoverModels)
	deployments := control.Group("/model-deployments")
	deployments.GET("", permission(inferenceauthorization.PermissionInferenceDeploymentRead), handler.ListDeployments)
	deployments.POST("", permission(inferenceauthorization.PermissionInferenceDeploymentCreate), handler.CreateDeployment)
	deployments.GET("/:id", permission(inferenceauthorization.PermissionInferenceDeploymentRead), handler.GetDeployment)
	deployments.PUT("/:id", permission(inferenceauthorization.PermissionInferenceDeploymentUpdate), handler.UpdateDeployment)
	deployments.DELETE("/:id", permission(inferenceauthorization.PermissionInferenceDeploymentDelete), handler.DeleteDeployment)
	deployments.POST("/:id/probe", permission(inferenceauthorization.PermissionInferenceDeploymentExecute), handler.ProbeDeployment)
	profiles := control.Group("/model-profiles")
	profiles.GET("", permission(inferenceauthorization.PermissionInferenceProfileRead), handler.ListProfiles)
	profiles.POST("", permission(inferenceauthorization.PermissionInferenceProfileCreate), handler.CreateProfile)
	profiles.GET("/:id", permission(inferenceauthorization.PermissionInferenceProfileRead), handler.GetProfile)
	profiles.PUT("/:id", permission(inferenceauthorization.PermissionInferenceProfileUpdate), handler.UpdateProfile)
	semantic := router.Group("/api/v1/inference/internal/semantic")
	semantic.Use(authMiddleware, commonauth.MustNewContextGuard("tenant"), requireServicePrincipal())
	semantic.POST("/profiles/resolve", commonauth.MustNewServiceClientGuard("addp-develop"), permission(inferenceauthorization.PermissionInferenceSemanticProfileRead), handler.ResolveSemanticProfile)
	workflow := commonauth.MustNewServiceClientGuard("addp-ai-workflow")
	execute := permission(inferenceauthorization.PermissionInferenceSemanticSegmentExecute)
	semantic.POST("/check", workflow, execute, handler.SemanticCheck)
	semantic.POST("/window", workflow, execute, handler.SemanticWindow)
	detection := router.Group("/api/v1/inference/internal/detection")
	detection.Use(authMiddleware, commonauth.MustNewContextGuard("tenant"), requireServicePrincipal())
	detection.POST("/profiles/resolve", commonauth.MustNewServiceClientGuard("addp-develop"), permission(inferenceauthorization.PermissionInferenceDetectionProfileRead), handler.ResolveDetectionProfile)
	detect := permission(inferenceauthorization.PermissionInferenceOrientedDetectionExecute)
	detection.POST("/check", workflow, detect, handler.DetectionCheck)
	detection.POST("/window", workflow, detect, handler.DetectionWindow)
	prompt := router.Group("/api/v1/inference/internal/prompt")
	prompt.Use(authMiddleware, commonauth.MustNewContextGuard("tenant"), requireServicePrincipal())
	prompt.POST("/profiles/resolve", commonauth.MustNewServiceClientGuard("addp-develop"), permission(inferenceauthorization.PermissionInferencePromptProfileRead), handler.ResolvePromptProfile)
	batch := permission(inferenceauthorization.PermissionInferencePromptSegmentExecute)
	prompt.POST("/check", workflow, batch, handler.PromptCheck)
	prompt.POST("/window", workflow, batch, handler.PromptWindow)
	internal := router.Group("/api/v1/inference/internal")
	internal.Use(authMiddleware, commonauth.MustNewContextGuard("tenant"), requireServicePrincipal(), permission(inferenceauthorization.PermissionInferenceRuntimeExecute))
	internal.POST("/chat", handler.Chat)
	internal.POST("/profiles/resolve", handler.ResolveProfile)
	internal.POST("/embeddings", handler.Embed)
	internal.POST("/segment", commonauth.MustNewServiceClientGuard("addp-manager"), handler.Segment)
	internal.POST("/rerank", handler.Rerank)
	return router
}

func requireServicePrincipal() gin.HandlerFunc {
	return func(c *gin.Context) {
		value, ok := commonauth.AuthContextFromGin(c)
		if !ok || value.Principal.Type != "service_principal" {
			c.AbortWithStatusJSON(http.StatusForbidden, commoninference.ErrorResponse{ErrorCode: "inference_scope_forbidden", Error: i18nmiddleware.T(c, inferencei18n.MsgScopeForbidden)})
			return
		}
		c.Next()
	}
}
