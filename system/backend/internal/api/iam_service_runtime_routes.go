package api

import (
	"errors"
	sharedauth "github.com/addp/common/middleware/auth"

	"github.com/addp/system/internal/middleware"
	"github.com/gin-gonic/gin"
)

// RegisterIAMServiceRuntimeRoutes registers the Bearer-only System surface for
// first-party Service Principals. Tenant and platform contexts are explicit.
func RegisterIAMServiceRuntimeRoutes(
	api *gin.RouterGroup,
	runtime *IAMRuntime,
	moduleHandler *ModuleRegistryHandler,
	taskProviderHandler *TaskProviderHandler,
	engineHandler *EngineHandler,
) error {
	if api == nil || runtime == nil || runtime.Authentication == nil || runtime.ServiceCredential == nil ||
		runtime.InternalAuditHandler == nil || runtime.ExecutionAuthorizationHandler == nil ||
		runtime.TaskAuthorizationSubjectHandler == nil || moduleHandler == nil ||
		runtime.CatalogReferenceHandler == nil || runtime.PlatformTenantHandler == nil ||
		taskProviderHandler == nil || engineHandler == nil {
		return errors.New("IAM Service Runtime 路由依赖不完整")
	}
	platformContext, err := middleware.NewIAMServiceContextGuard("platform")
	if err != nil {
		return err
	}
	tenantContext, err := middleware.NewIAMServiceContextGuard("tenant")
	if err != nil {
		return err
	}
	runtimeRegistryUpdate, err := middleware.NewIAMPermissionGuard("system.runtime_registry.update")
	if err != nil {
		return err
	}
	runtimeMetricsUpdate, err := middleware.NewIAMPermissionGuard("system.runtime_metrics.update")
	if err != nil {
		return err
	}
	runtimeRegistryRead, err := middleware.NewIAMPermissionGuard("system.runtime_registry.read")
	if err != nil {
		return err
	}
	platformTenantRead, err := middleware.NewIAMPermissionGuard("platform.tenant.read")
	if err != nil {
		return err
	}
	platformAuditCreate, err := middleware.NewIAMPermissionGuard("audit.event.create")
	if err != nil {
		return err
	}
	tenantAuditCreate, err := middleware.NewIAMPermissionGuard("audit.tenant_event.create")
	if err != nil {
		return err
	}
	engineDescriptorRead, err := middleware.NewIAMPermissionGuard("system.engine_descriptor.read")
	if err != nil {
		return err
	}
	executionAuthorizationIssue, err := middleware.NewIAMPermissionGuard("system.execution_authorization.execute")
	if err != nil {
		return err
	}
	taskAuthorizationResolve, err := middleware.NewIAMPermissionGuard("system.task_authorization.execute")
	if err != nil {
		return err
	}
	catalogReferenceResolveRead, err := middleware.NewIAMPermissionGuard("iam.department.read", "iam.project_group.read", "iam.tenant_membership.read")
	if err != nil {
		return err
	}
	catalogReferenceCandidateRead, err := middleware.NewIAMPermissionGuard("iam.department.read", "iam.project_group.read", "iam.tenant_membership.read")
	if err != nil {
		return err
	}
	if err != nil {
		return err
	}
	securityAccessActorRead, err := middleware.NewIAMPermissionGuard("iam.tenant_membership.read")
	if err != nil {
		return err
	}

	publish, err := middleware.NewIAMPermissionGuard("system.module_declaration.publish")
	if err != nil {
		return err
	}
	declarations := api.Group("/deployment/module_declarations")
	declarations.Use(runtime.Authentication, runtime.ServiceCredential, platformContext, publish)
	declarations.GET("/:module_name", moduleHandler.GetDeclaration)
	declarations.POST("", moduleHandler.CreateDeclaration)
	declarations.PUT("/:module_name", moduleHandler.UpdateDeclaration)

	runtimeRoutes := api.Group("/runtime")
	runtimeRoutes.Use(runtime.Authentication, runtime.ServiceCredential)
	platformRoutes := runtimeRoutes.Group("")
	platformRoutes.Use(platformContext, runtimeRegistryUpdate)
	{
		platformRoutes.POST("/modules", moduleHandler.RegisterService)
		platformRoutes.POST("/modules/heartbeat", moduleHandler.HeartbeatService)
		platformRoutes.DELETE("/modules/:module_name/instances/:instance_id", moduleHandler.DeregisterService)
		platformRoutes.POST("/engines", engineHandler.RegisterRuntimeEngine)
	}
	runtimeRoutes.PUT("/engines/:id/metrics", platformContext, runtimeMetricsUpdate, sharedauth.MustNewServiceClientGuard("addp-geopython", "addp-spark", "addp-model3d", "addp-pointcloud", "addp-document", "addp-supermap", "addp-duckdb", "addp-jupyter", "addp-inference"), engineHandler.DeclareRuntimeMetrics)
	platformReadRoutes := runtimeRoutes.Group("")
	platformReadRoutes.Use(platformContext, runtimeRegistryRead)
	{
		platformReadRoutes.GET("/task-providers", taskProviderHandler.ListService)
		platformReadRoutes.GET("/task-providers/:module_name", taskProviderHandler.GetService)
		platformReadRoutes.GET("/modules", moduleHandler.ListModulesService)
		platformReadRoutes.GET("/modules/watch", sharedauth.MustNewServiceClientGuard("addp-gateway"), moduleHandler.WatchModulesService)
		platformReadRoutes.GET("/modules/:module_name/endpoints", sharedauth.MustNewServiceClientGuard("addp-monitor", "addp-transfer"), moduleHandler.ListModuleEndpoints)
		platformReadRoutes.GET("/modules/:module_name", moduleHandler.GetModuleService)
	}
	platformTenantRoutes := runtimeRoutes.Group("")
	platformTenantRoutes.Use(platformContext, platformTenantRead)
	{
		platformTenantRoutes.GET("/tenants", runtime.PlatformTenantHandler.ListRuntime)
	}
	runtimeRoutes.POST("/cdc-tasks/:id/target-prepare", tenantContext, sharedauth.MustNewServiceClientGuard("addp-transfer"), sharedauth.MustNewPermissionGuard("system.transfer_cdc_target.execute"), engineHandler.PrepareCDCTarget)
	runtimeRoutes.POST("/cdc-tasks/:id/target-connection", tenantContext, sharedauth.MustNewServiceClientGuard("addp-transfer-continuous-worker"), sharedauth.MustNewPermissionGuard("system.transfer_cdc_target_connection.read"), engineHandler.ReadCDCTargetConnection)
	runtimeRoutes.POST("/cdc-tasks/:id/source-connection", tenantContext, sharedauth.MustNewServiceClientGuard("addp-transfer"), sharedauth.MustNewPermissionGuard("system.engine.read"), engineHandler.AuthorizeCDCCaptureSource)
	runtimeRoutes.POST("/cdc-tasks/:id/source-lease", tenantContext, sharedauth.MustNewServiceClientGuard("addp-transfer"), sharedauth.MustNewPermissionGuard("system.engine_descriptor.read"), engineHandler.RenewCDCSourceLease)
	runtimeRoutes.GET("/semantic-inference", tenantContext, sharedauth.MustNewServiceClientGuard("addp-ai-workflow"), sharedauth.MustNewPermissionGuard("inference.semantic_segment.execute"), engineHandler.SemanticInference)
	runtimeRoutes.GET("/detection-inference", tenantContext, sharedauth.MustNewServiceClientGuard("addp-ai-workflow"), sharedauth.MustNewPermissionGuard("inference.oriented_detection.execute"), engineHandler.DetectionInference)
	runtimeRoutes.GET("/prompt-inference", tenantContext, sharedauth.MustNewServiceClientGuard("addp-ai-workflow"), sharedauth.MustNewPermissionGuard("inference.prompt_segment.execute"), engineHandler.PromptInference)
	tenantEngineRoutes := runtimeRoutes.Group("/engine-descriptors")
	tenantEngineRoutes.Use(tenantContext, engineDescriptorRead)
	{
		tenantEngineRoutes.GET("", engineHandler.ListRuntimeDescriptors)
		tenantEngineRoutes.GET("/:id", engineHandler.GetRuntimeDescriptor)
		tenantEngineRoutes.POST("/:id/cdc-source-check", sharedauth.MustNewServiceClientGuard("addp-transfer"), engineHandler.CheckCDCSource)
	}
	logSourceCreate, err := middleware.NewIAMPermissionGuard("system.module_log_source.create")
	if err != nil {
		return err
	}
	runtimeRoutes.POST("/module-log-probes/confirm", platformContext, logSourceCreate, moduleHandler.ConfirmLogProbe)
	runtimeRoutes.POST("/module-log-source-observations", platformContext, logSourceCreate, moduleHandler.ReportLogSources)
	runtimeRoutes.POST("/execution-authorizations", tenantContext, executionAuthorizationIssue, runtime.ExecutionAuthorizationHandler.IssueFromExecution)
	runtimeRoutes.POST("/execution-authorizations/service-definitions", tenantContext, executionAuthorizationIssue, runtime.ExecutionAuthorizationHandler.IssueFromServiceDefinition)
	runtimeRoutes.POST("/task-authorization-subjects/:id/resolve", tenantContext, taskAuthorizationResolve, runtime.TaskAuthorizationSubjectHandler.Resolve)
	runtimeRoutes.POST("/catalog-references/resolve", tenantContext, catalogReferenceResolveRead, runtime.CatalogReferenceHandler.Resolve)
	runtimeRoutes.GET("/catalog-references/candidates", tenantContext, catalogReferenceCandidateRead, runtime.CatalogReferenceHandler.ListCandidates)
	runtimeRoutes.POST("/security-access-actors/resolve", tenantContext, securityAccessActorRead, runtime.CatalogReferenceHandler.ResolveSecurityAccessActors)

	api.POST("/platform/audit/events", runtime.Authentication, runtime.ServiceCredential, platformContext, platformAuditCreate, runtime.InternalAuditHandler.CreatePlatformService)
	api.POST("/tenant/audit/events", runtime.Authentication, runtime.ServiceCredential, tenantContext, tenantAuditCreate, runtime.InternalAuditHandler.CreateService)
	return nil
}
