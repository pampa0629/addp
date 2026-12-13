package api

import (
	"errors"

	systemauthorization "github.com/addp/system/internal/authorization"
	"github.com/addp/system/internal/middleware"
	"github.com/gin-gonic/gin"
)

func RegisterIAMManagementRoutes(api *gin.RouterGroup, runtime *IAMRuntime, moduleHandler *ModuleRegistryHandler) error {
	if api == nil || runtime == nil || runtime.Authentication == nil || runtime.FirstPartyCredential == nil ||
		runtime.PlatformTenantHandler == nil || runtime.PlatformUserHandler == nil ||
		runtime.TenantMembershipHandler == nil || runtime.OrganizationHandler == nil || runtime.OAuthClientManagementHandler == nil || runtime.TenantServiceAccountHandler == nil || runtime.AuditHandler == nil ||
		runtime.TenantInvitationHandler == nil ||
		runtime.TenantRoleHandler == nil ||
		runtime.AdministratorChangeHandler == nil || runtime.SecurityPolicyHandler == nil || moduleHandler == nil {
		return errors.New("IAM 管理路由依赖不完整")
	}
	platformContext, err := middleware.NewIAMContextGuard("platform")
	if err != nil {
		return err
	}
	tenantContext, err := middleware.NewIAMContextGuard("tenant")
	if err != nil {
		return err
	}
	permission := func(key string) (gin.HandlerFunc, error) {
		return middleware.NewIAMPermissionGuard(key)
	}

	platformTenantPermissions, err := permissionGuards(permission, []string{
		"platform.tenant.close", "platform.tenant.create", "platform.tenant.read",
		"platform.tenant.initialize", "platform.tenant.restore", "platform.tenant.suspend", "platform.tenant.update",
	})
	if err != nil {
		return err
	}
	platformUserPermissions, err := permissionGuards(permission, []string{
		"iam.local_account.reset", "iam.mfa_credential.reset", "iam.user.create", "iam.user.read",
		"iam.user_security_lock.create", "iam.user_security_lock.release",
		"iam.user.reactivate", "iam.user.suspend", "iam.user.update",
	})
	if err != nil {
		return err
	}
	auditEventRead, err := permission("audit.event.read")
	if err != nil {
		return err
	}
	auditEventExport, err := permission("audit.event.export")
	if err != nil {
		return err
	}
	administratorChangePermissions, err := permissionGuards(permission, []string{
		"iam.platform_administrator_change.approve", "iam.platform_administrator_change.create",
		"iam.platform_administrator_change.read", "iam.platform_administrator_change.reject",
	})
	if err != nil {
		return err
	}
	securityPolicyRead, err := permission("iam.security_policy.read")
	if err != nil {
		return err
	}
	securityPolicyUpdate, err := permission("iam.security_policy.update")
	if err != nil {
		return err
	}
	platformModuleRead, err := permission("platform.module.read")
	if err != nil {
		return err
	}
	platformLogRead, err := permission("platform.module_log.read")
	if err != nil {
		return err
	}
	platformModuleUpdate, err := permission("platform.module.update")
	if err != nil {
		return err
	}

	platform := api.Group("/platform")
	platform.Use(runtime.Authentication, runtime.FirstPartyCredential, platformContext)
	{
		platform.GET("/security_policy", securityPolicyRead, runtime.SecurityPolicyHandler.Get)
		platform.PUT("/security_policy", securityPolicyUpdate, runtime.SecurityPolicyHandler.Update)
		modules := platform.Group("/modules")
		{
			modules.GET("", platformModuleRead, moduleHandler.ListModulesPlatform)
			modules.POST("", platformModuleUpdate, moduleHandler.CreateModulePlatform)
			modules.GET("/:module_name", platformModuleRead, moduleHandler.GetModulePlatform)
			modules.GET("/:module_name/instances/:instance_id/logs", platformLogRead, moduleHandler.GetModuleRuntimeLogs)
			modules.PUT("/:module_name", platformModuleUpdate, moduleHandler.UpdateModulePlatform)
		}
		platform.GET("/module-log-sources", platformLogRead, moduleHandler.ListLogSources)
		platform.GET("/module-instances", platformModuleRead, moduleHandler.ListModuleRuntimeInstancesPlatform)
		platform.GET("/module_startup_failures", platformModuleRead, moduleHandler.ListModuleStartupFailuresPlatform)
		platform.GET("/tenant_administrator_candidates", platformTenantPermissions["platform.tenant.create"], runtime.PlatformTenantHandler.ListAdministratorCandidates)
		tenants := platform.Group("/tenants")
		{
			tenants.GET("", platformTenantPermissions["platform.tenant.read"], runtime.PlatformTenantHandler.List)
			tenants.POST("", platformTenantPermissions["platform.tenant.create"], runtime.PlatformTenantHandler.Create)
			tenants.POST("/:id/initialization", platformTenantPermissions["platform.tenant.initialize"], runtime.PlatformTenantHandler.Initialize)
			tenants.GET("/:id", platformTenantPermissions["platform.tenant.read"], runtime.PlatformTenantHandler.Get)
			tenants.PUT("/:id", platformTenantPermissions["platform.tenant.update"], runtime.PlatformTenantHandler.Update)
			tenants.POST("/:id/suspend", platformTenantPermissions["platform.tenant.suspend"], runtime.PlatformTenantHandler.Suspend)
			tenants.POST("/:id/restore", platformTenantPermissions["platform.tenant.restore"], runtime.PlatformTenantHandler.Restore)
			tenants.POST("/:id/close", platformTenantPermissions["platform.tenant.close"], runtime.PlatformTenantHandler.Close)
		}
		users := platform.Group("/users")
		{
			users.GET("", platformUserPermissions["iam.user.read"], runtime.PlatformUserHandler.List)
			users.POST("", platformUserPermissions["iam.user.create"], runtime.PlatformUserHandler.Create)
			users.GET("/:id", platformUserPermissions["iam.user.read"], runtime.PlatformUserHandler.Get)
			users.PUT("/:id", platformUserPermissions["iam.user.update"], runtime.PlatformUserHandler.Update)
			users.POST("/:id/reset-password", platformUserPermissions["iam.local_account.reset"], runtime.PlatformUserHandler.ResetLocalAccountPassword)
			users.POST("/:id/reset-mfa", platformUserPermissions["iam.mfa_credential.reset"], runtime.PlatformUserHandler.ResetMFACredential)
			users.POST("/:id/security-lock", platformUserPermissions["iam.user_security_lock.create"], runtime.PlatformUserHandler.SecurityLock)
			users.POST("/:id/security-unlock", platformUserPermissions["iam.user_security_lock.release"], runtime.PlatformUserHandler.SecurityUnlock)
			users.POST("/:id/suspend", platformUserPermissions["iam.user.suspend"], runtime.PlatformUserHandler.Suspend)
			users.POST("/:id/reactivate", platformUserPermissions["iam.user.reactivate"], runtime.PlatformUserHandler.Reactivate)
		}
		administratorChanges := platform.Group("/administrator_changes")
		{
			administratorChanges.GET("", administratorChangePermissions["iam.platform_administrator_change.read"], runtime.AdministratorChangeHandler.List)
			administratorChanges.POST("", administratorChangePermissions["iam.platform_administrator_change.create"], runtime.AdministratorChangeHandler.Create)
			administratorChanges.GET("/candidates", administratorChangePermissions["iam.platform_administrator_change.create"], runtime.AdministratorChangeHandler.Candidates)
			administratorChanges.GET("/:id", administratorChangePermissions["iam.platform_administrator_change.read"], runtime.AdministratorChangeHandler.Get)
			administratorChanges.POST("/:id/approve", administratorChangePermissions["iam.platform_administrator_change.approve"], runtime.AdministratorChangeHandler.Approve)
			administratorChanges.POST("/:id/cancel", administratorChangePermissions["iam.platform_administrator_change.create"], runtime.AdministratorChangeHandler.Cancel)
			administratorChanges.POST("/:id/reject", administratorChangePermissions["iam.platform_administrator_change.reject"], runtime.AdministratorChangeHandler.Reject)
		}
		auditEvents := platform.Group("/audit/events")
		{
			auditEvents.GET("", auditEventRead, runtime.AuditHandler.PlatformList)
			auditEvents.GET("/summary", auditEventRead, runtime.AuditHandler.PlatformSummary)
			auditEvents.GET("/trends", auditEventRead, runtime.AuditHandler.PlatformTrends)
			auditEvents.GET("/export", auditEventExport, runtime.AuditHandler.PlatformExport)
			auditEvents.GET("/:id", auditEventRead, runtime.AuditHandler.PlatformGet)
		}
	}

	membershipPermissions, err := permissionGuards(permission, []string{
		"iam.tenant_membership.close", "iam.tenant_membership.read", "iam.tenant_membership.restore",
		"iam.tenant_membership.suspend", "iam.tenant_membership.update",
	})
	if err != nil {
		return err
	}
	invitationPermissions, err := permissionGuards(permission, []string{
		"iam.tenant_invitation.create", "iam.tenant_invitation.read", "iam.tenant_invitation.revoke",
	})
	if err != nil {
		return err
	}
	tenantRolePermissions, err := permissionGuards(permission, []string{
		"iam.tenant_role.create", "iam.tenant_role.delete", "iam.tenant_role.read", "iam.tenant_role.update",
		"iam.tenant_role_assignment.create", "iam.tenant_role_assignment.read", "iam.tenant_role_assignment.revoke",
	})
	if err != nil {
		return err
	}
	tenantAuditRead, err := permission("audit.tenant_event.read")
	if err != nil {
		return err
	}
	tenantAuditExport, err := permission("audit.tenant_event.export")
	if err != nil {
		return err
	}
	organizationPermissions, err := permissionGuards(permission, []string{
		systemauthorization.PermissionIamDepartmentCreate, systemauthorization.PermissionIamDepartmentRead,
		systemauthorization.PermissionIamDepartmentRestore, systemauthorization.PermissionIamDepartmentUpdate,
		systemauthorization.PermissionIamDepartmentMembershipClose, systemauthorization.PermissionIamDepartmentMembershipCreate,
		systemauthorization.PermissionIamDepartmentMembershipRead, systemauthorization.PermissionIamDepartmentMembershipUpdate,
		systemauthorization.PermissionIamProjectGroupClose, systemauthorization.PermissionIamProjectGroupCreate,
		systemauthorization.PermissionIamProjectGroupRead, systemauthorization.PermissionIamProjectGroupUpdate,
		systemauthorization.PermissionIamProjectGroupMembershipClose, systemauthorization.PermissionIamProjectGroupMembershipCreate,
		systemauthorization.PermissionIamProjectGroupMembershipRead, systemauthorization.PermissionIamProjectGroupMembershipUpdate,
	})
	if err != nil {
		return err
	}
	oauthClientPermissions, err := permissionGuards(permission, []string{
		systemauthorization.PermissionIamOauthClientCreate,
		systemauthorization.PermissionIamOauthClientRead,
		systemauthorization.PermissionIamOauthClientRestore,
		systemauthorization.PermissionIamOauthClientSuspend,
		systemauthorization.PermissionIamOauthClientUpdate,
	})
	if err != nil {
		return err
	}
	serviceAccountPermissions, err := permissionGuards(permission, []string{
		systemauthorization.PermissionIamServiceAccountCreate,
		systemauthorization.PermissionIamServiceAccountRead,
		systemauthorization.PermissionIamServiceAccountRestore,
		systemauthorization.PermissionIamServiceCredentialUpdate,
		systemauthorization.PermissionIamServiceAccountSuspend,
		systemauthorization.PermissionIamServiceAccountUpdate,
	})
	if err != nil {
		return err
	}
	tenant := api.Group("/tenant")
	tenant.Use(runtime.Authentication, runtime.FirstPartyCredential, tenantContext)
	{
		departments := tenant.Group("/departments")
		{
			departments.GET("", organizationPermissions[systemauthorization.PermissionIamDepartmentRead], runtime.OrganizationHandler.ListDepartments)
			departments.POST("", organizationPermissions[systemauthorization.PermissionIamDepartmentCreate], runtime.OrganizationHandler.CreateDepartment)
			departments.GET("/:id", organizationPermissions[systemauthorization.PermissionIamDepartmentRead], runtime.OrganizationHandler.GetDepartment)
			departments.PUT("/:id", organizationPermissions[systemauthorization.PermissionIamDepartmentUpdate], runtime.OrganizationHandler.UpdateDepartment)
			departments.POST("/:id/disable", organizationPermissions[systemauthorization.PermissionIamDepartmentUpdate], runtime.OrganizationHandler.DisableDepartment)
			departments.POST("/:id/restore", organizationPermissions[systemauthorization.PermissionIamDepartmentRestore], runtime.OrganizationHandler.RestoreDepartment)
			departments.GET("/:id/memberships", organizationPermissions[systemauthorization.PermissionIamDepartmentMembershipRead], runtime.OrganizationHandler.ListDepartmentMemberships)
			departments.POST("/:id/memberships", organizationPermissions[systemauthorization.PermissionIamDepartmentMembershipCreate], runtime.OrganizationHandler.CreateDepartmentMembership)
			departments.PUT("/:id/memberships/:membership_id", organizationPermissions[systemauthorization.PermissionIamDepartmentMembershipUpdate], runtime.OrganizationHandler.UpdateDepartmentMembership)
			departments.POST("/:id/memberships/:membership_id/close", organizationPermissions[systemauthorization.PermissionIamDepartmentMembershipClose], runtime.OrganizationHandler.CloseDepartmentMembership)
		}
		projectGroups := tenant.Group("/project_groups")
		{
			projectGroups.GET("", organizationPermissions[systemauthorization.PermissionIamProjectGroupRead], runtime.OrganizationHandler.ListProjectGroups)
			projectGroups.POST("", organizationPermissions[systemauthorization.PermissionIamProjectGroupCreate], runtime.OrganizationHandler.CreateProjectGroup)
			projectGroups.GET("/:id", organizationPermissions[systemauthorization.PermissionIamProjectGroupRead], runtime.OrganizationHandler.GetProjectGroup)
			projectGroups.PUT("/:id", organizationPermissions[systemauthorization.PermissionIamProjectGroupUpdate], runtime.OrganizationHandler.UpdateProjectGroup)
			projectGroups.POST("/:id/close", organizationPermissions[systemauthorization.PermissionIamProjectGroupClose], runtime.OrganizationHandler.CloseProjectGroup)
			projectGroups.GET("/:id/memberships", organizationPermissions[systemauthorization.PermissionIamProjectGroupMembershipRead], runtime.OrganizationHandler.ListProjectGroupMemberships)
			projectGroups.POST("/:id/memberships", organizationPermissions[systemauthorization.PermissionIamProjectGroupMembershipCreate], runtime.OrganizationHandler.CreateProjectGroupMembership)
			projectGroups.PUT("/:id/memberships/:membership_id", organizationPermissions[systemauthorization.PermissionIamProjectGroupMembershipUpdate], runtime.OrganizationHandler.UpdateProjectGroupMembership)
			projectGroups.POST("/:id/memberships/:membership_id/close", organizationPermissions[systemauthorization.PermissionIamProjectGroupMembershipClose], runtime.OrganizationHandler.CloseProjectGroupMembership)
		}
		oauthClients := tenant.Group("/oauth_clients")
		{
			oauthClients.GET("", oauthClientPermissions[systemauthorization.PermissionIamOauthClientRead], runtime.OAuthClientManagementHandler.List)
			oauthClients.POST("", oauthClientPermissions[systemauthorization.PermissionIamOauthClientCreate], runtime.OAuthClientManagementHandler.Create)
			oauthClients.GET("/:client_id", oauthClientPermissions[systemauthorization.PermissionIamOauthClientRead], runtime.OAuthClientManagementHandler.Get)
			oauthClients.PUT("/:client_id", oauthClientPermissions[systemauthorization.PermissionIamOauthClientUpdate], runtime.OAuthClientManagementHandler.Update)
			oauthClients.POST("/:client_id/suspend", oauthClientPermissions[systemauthorization.PermissionIamOauthClientSuspend], runtime.OAuthClientManagementHandler.Suspend)
			oauthClients.POST("/:client_id/restore", oauthClientPermissions[systemauthorization.PermissionIamOauthClientRestore], runtime.OAuthClientManagementHandler.Restore)
		}
		serviceAccounts := tenant.Group("/service_accounts")
		{
			serviceAccounts.GET("", serviceAccountPermissions[systemauthorization.PermissionIamServiceAccountRead], runtime.TenantServiceAccountHandler.List)
			serviceAccounts.POST("", serviceAccountPermissions[systemauthorization.PermissionIamServiceAccountCreate], runtime.TenantServiceAccountHandler.Create)
			serviceAccounts.GET("/:id", serviceAccountPermissions[systemauthorization.PermissionIamServiceAccountRead], runtime.TenantServiceAccountHandler.Get)
			serviceAccounts.PUT("/:id", serviceAccountPermissions[systemauthorization.PermissionIamServiceAccountUpdate], runtime.TenantServiceAccountHandler.Update)
			serviceAccounts.POST("/:id/suspend", serviceAccountPermissions[systemauthorization.PermissionIamServiceAccountSuspend], runtime.TenantServiceAccountHandler.Suspend)
			serviceAccounts.POST("/:id/restore", serviceAccountPermissions[systemauthorization.PermissionIamServiceAccountRestore], runtime.TenantServiceAccountHandler.Restore)
			serviceAccounts.POST("/:id/rotate-secret", serviceAccountPermissions[systemauthorization.PermissionIamServiceCredentialUpdate], runtime.TenantServiceAccountHandler.RotateSecret)
		}
		tenant.GET("/role_permissions", tenantRolePermissions["iam.tenant_role.read"], runtime.TenantRoleHandler.ListAssignablePermissions)
		roles := tenant.Group("/roles")
		{
			roles.GET("", tenantRolePermissions["iam.tenant_role.read"], runtime.TenantRoleHandler.ListRoles)
			roles.POST("", tenantRolePermissions["iam.tenant_role.create"], runtime.TenantRoleHandler.CreateRole)
			roles.PUT("/:id", tenantRolePermissions["iam.tenant_role.update"], runtime.TenantRoleHandler.UpdateRole)
			roles.DELETE("/:id", tenantRolePermissions["iam.tenant_role.delete"], runtime.TenantRoleHandler.DeleteRole)
		}
		roleAssignments := tenant.Group("/role_assignments")
		{
			roleAssignments.GET("", tenantRolePermissions["iam.tenant_role_assignment.read"], runtime.TenantRoleHandler.ListAssignments)
			roleAssignments.GET("/:id", tenantRolePermissions["iam.tenant_role_assignment.read"], runtime.TenantRoleHandler.GetAssignment)
			roleAssignments.POST("", tenantRolePermissions["iam.tenant_role_assignment.create"], runtime.TenantRoleHandler.CreateAssignments)
			roleAssignments.POST("/:id/revoke", tenantRolePermissions["iam.tenant_role_assignment.revoke"], runtime.TenantRoleHandler.RevokeAssignment)
		}
		invitations := tenant.Group("/invitations")
		{
			invitations.GET("", invitationPermissions["iam.tenant_invitation.read"], runtime.TenantInvitationHandler.List)
			invitations.POST("", invitationPermissions["iam.tenant_invitation.create"], runtime.TenantInvitationHandler.Create)
			invitations.GET("/:id", invitationPermissions["iam.tenant_invitation.read"], runtime.TenantInvitationHandler.Get)
			invitations.POST("/:id/revoke", invitationPermissions["iam.tenant_invitation.revoke"], runtime.TenantInvitationHandler.Revoke)
		}
		memberships := tenant.Group("/memberships")
		{
			memberships.GET("", membershipPermissions["iam.tenant_membership.read"], runtime.TenantMembershipHandler.List)
			memberships.GET("/:id", membershipPermissions["iam.tenant_membership.read"], runtime.TenantMembershipHandler.Get)
			memberships.PUT("/:id", membershipPermissions["iam.tenant_membership.update"], runtime.TenantMembershipHandler.Update)
			memberships.POST("/:id/suspend", membershipPermissions["iam.tenant_membership.suspend"], runtime.TenantMembershipHandler.Suspend)
			memberships.POST("/:id/restore", membershipPermissions["iam.tenant_membership.restore"], runtime.TenantMembershipHandler.Restore)
			memberships.POST("/:id/close", membershipPermissions["iam.tenant_membership.close"], runtime.TenantMembershipHandler.Close)
		}
		auditEvents := tenant.Group("/audit/events")
		{
			auditEvents.GET("", tenantAuditRead, runtime.AuditHandler.TenantList)
			auditEvents.GET("/summary", tenantAuditRead, runtime.AuditHandler.TenantSummary)
			auditEvents.GET("/trends", tenantAuditRead, runtime.AuditHandler.TenantTrends)
			auditEvents.GET("/export", tenantAuditExport, runtime.AuditHandler.TenantExport)
			auditEvents.GET("/:id", tenantAuditRead, runtime.AuditHandler.TenantGet)
		}
	}
	return nil
}

func permissionGuards(
	build func(string) (gin.HandlerFunc, error),
	keys []string,
) (map[string]gin.HandlerFunc, error) {
	guards := make(map[string]gin.HandlerFunc, len(keys))
	for _, key := range keys {
		guard, err := build(key)
		if err != nil {
			return nil, err
		}
		guards[key] = guard
	}
	return guards, nil
}
