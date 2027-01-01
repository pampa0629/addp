package authorization

import (
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestEmergencySessionPermissionsPreserveGovernanceAndTenantBoundary(t *testing.T) {
	report, err := LoadRepositoryAuthorizationCatalog(testRepositoryRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range report.Permissions {
		if !strings.HasPrefix(p.Key, "iam.emergency_session_revocation.") {
			continue
		}
		if p.Delegable {
			t.Fatalf("emergency permission is delegable: %s", p.Key)
		}
		if p.Action == "approve" || p.Action == "reject" || p.Action == "revoke" {
			if p.TenantCustomizable || !reflect.DeepEqual(p.AllowedScopeTypes, []string{"platform"}) {
				t.Fatalf("platform governance escaped boundary: %s", p.Key)
			}
		}
	}
	for _, r := range report.Roles {
		for _, key := range r.Permissions {
			if !strings.HasPrefix(key, "iam.emergency_session_revocation.") {
				continue
			}
			allowed := r.Key == "platform.system_administrator" || r.Key == "platform.security_administrator" || r.Key == "platform.audit_administrator" && key == "iam.emergency_session_revocation.read"
			if !allowed {
				t.Fatalf("built-in role %s gained emergency authority %s", r.Key, key)
			}
		}
	}
}

func TestRepositoryPermissionManifests(t *testing.T) {
	report, err := LoadRepositoryAuthorizationCatalog(testRepositoryRoot(t))
	if err != nil {
		t.Fatalf("LoadRepositoryAuthorizationCatalog() error = %v", err)
	}
	descriptors := report.Permissions
	if len(descriptors) != 589 {
		t.Fatalf("descriptor count = %d, want 589", len(descriptors))
	}
	for _, descriptor := range descriptors {
		if descriptor.Key == "copilot.sql.execute" && (descriptor.Status != "active" || descriptor.OwnerModule != "copilot" || descriptor.Action != "execute" || !descriptor.Delegable || !slices.Equal(descriptor.AllowedScopeTypes, []string{"tenant"})) {
			t.Fatal("query.draft.generate requires the tenant-only Copilot permission")
		}
		if strings.HasPrefix(descriptor.Key, "system.infra_configuration.") &&
			(descriptor.TenantCustomizable || descriptor.Delegable || !reflect.DeepEqual(descriptor.AllowedScopeTypes, []string{"platform"})) {
			t.Fatalf("Infra configuration permission escaped its fixed Platform scope: %s", descriptor.Key)
		}
		if (descriptor.Key == "system.workflow_private_files.execute" || descriptor.Key == "system.manager_parquet_content.execute" || descriptor.Key == "system.manager_pg_read_check.execute" || descriptor.Key == "system.develop_query_read_check.execute") && (descriptor.OwnerModule != "system" || descriptor.Action != "execute" || descriptor.Delegable || descriptor.TenantCustomizable || !reflect.DeepEqual(descriptor.AllowedScopeTypes, []string{"tenant"})) {
			t.Fatal("private Runtime transport permission escaped fixed Tenant machine qualification")
		}
		if descriptor.Key == "transfer.cdc_risk_observation.read" && (descriptor.Delegable || descriptor.TenantCustomizable || !reflect.DeepEqual(descriptor.AllowedScopeTypes, []string{"platform"})) {
			t.Fatal("CDC risk inventory must remain a fixed Platform Service permission")
		}
		if (descriptor.Key == "service.ontology_fact.read" || descriptor.Key == "system.ontology_fact.execute") &&
			(descriptor.TenantCustomizable || descriptor.Delegable || !reflect.DeepEqual(descriptor.AllowedScopeTypes, []string{"tenant"})) {
			t.Fatalf("ontology fact permission escaped its fixed runtime scope: %+v", descriptor)
		}
		if descriptor.Key == "system.meta_collection.execute" && (descriptor.Delegable || !reflect.DeepEqual(descriptor.AllowedScopeTypes, []string{"tenant"}) || descriptor.TenantCustomizable == (descriptor.Action == "execute")) {
			t.Fatalf("collection permission escaped its fixed scope: %+v", descriptor)
		}
		if (descriptor.Key == "meta.inspect.execute" || descriptor.Key == "meta.node_identity.read") && (descriptor.TenantCustomizable || descriptor.Delegable || !reflect.DeepEqual(descriptor.AllowedScopeTypes, []string{"tenant"})) {
			t.Fatal("Infra inspection must remain a non-customizable, non-delegable Tenant runtime permission")
		}
		if descriptor.Key == "develop.production_receipt.read" && (descriptor.TenantCustomizable || descriptor.Delegable || !reflect.DeepEqual(descriptor.AllowedScopeTypes, []string{"tenant"})) {
			t.Fatal("Develop receipt authority escaped its fixed Tenant machine scope")
		}
		if descriptor.OwnerModule == "security" && !reflect.DeepEqual(descriptor.AllowedScopeTypes, []string{"tenant"}) {
			t.Fatalf("Security permission %q scopes = %#v, want tenant only", descriptor.Key, descriptor.AllowedScopeTypes)
		}
	}
	if descriptors[0].Key != "agent.configuration.read" || descriptors[len(descriptors)-1].Key != "workbench.resource_grant.revoke" {
		t.Fatalf("descriptor boundary keys = %q, %q", descriptors[0].Key, descriptors[len(descriptors)-1].Key)
	}

	roles := report.Roles
	const simpleAdministrator = "platform.simple_administrator"
	assertRepositoryRolePrincipalTypes(t, roles, simpleAdministrator, []string{"user"})
	assertRepositoryRoleScopes(t, roles, simpleAdministrator, []string{"platform"})
	expectedSimplePermissions := map[string]bool{"audit.event.read": true}
	for _, role := range roles {
		if role.Key != "platform.system_administrator" && role.Key != "platform.security_administrator" {
			continue
		}
		for _, permission := range role.Permissions {
			if !strings.HasPrefix(permission, "iam.user_security_lock.") &&
				!strings.HasPrefix(permission, "iam.emergency_session_revocation.") &&
				!strings.HasPrefix(permission, "iam.platform_administrator_change.") {
				expectedSimplePermissions[permission] = true
			}
		}
	}
	for _, permission := range []string{"iam.user_security_lock.create", "iam.user_security_lock.release"} {
		for _, role := range roles {
			if slices.Contains(role.Permissions, permission) != (role.Key == "platform.security_administrator") {
				t.Fatalf("unexpected %s binding for %s", permission, role.Key)
			}
		}
	}
	expectedSimple := make([]string, 0, len(expectedSimplePermissions))
	for permission := range expectedSimplePermissions {
		expectedSimple = append(expectedSimple, permission)
	}
	slices.Sort(expectedSimple)
	assertRepositoryRolePermissions(t, roles, simpleAdministrator, expectedSimple)
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.catalog_runtime", []string{"service_principal"})
	assertRepositoryRoleScopes(t, roles, "tenant.catalog_runtime", []string{"tenant"})
	assertRepositoryRolePrincipalTypes(t, roles, "platform.prometheus_runtime", []string{"service_principal"})
	assertRepositoryRoleScopes(t, roles, "platform.prometheus_runtime", []string{"platform"})
	assertRepositoryRolePermissions(t, roles, "platform.prometheus_runtime", []string{"monitor.metrics_discovery.read"})
	for _, role := range roles {
		for _, key := range role.Permissions {
			if strings.HasPrefix(key, "system.infra_configuration.") && role.Key != "platform.system_administrator" && role.Key != simpleAdministrator {
				t.Fatalf("built-in role %q unexpectedly grants Infra configuration permission %q", role.Key, key)
			}
			if strings.HasPrefix(key, "system.meta_collection_qualification.") {
				t.Fatalf("retired collection authority %s in %s", key, role.Key)
			}
			if strings.HasPrefix(key, "system.meta_collection.") && (key != "system.meta_collection.execute" || role.Key != "tenant.meta_runtime") {
				t.Fatalf("unexpected collection authority %s in %s", key, role.Key)
			}
			if key == "system.engine_access_initial_grant.execute" && role.Key != "tenant.transfer_runtime" && role.Key != "tenant.manager_runtime" && role.Key != "tenant.develop_runtime" {
				t.Fatalf("unexpected initial production runtime role %q", role.Key)
			}
			if key == "system.iceberg_read.create" && role.Key != "tenant.manager_runtime" && role.Key != "tenant.develop_runtime" || key == "system.iceberg_read.read" && role.Key != "tenant.spark_runtime" && role.Key != "tenant.duckdb_runtime" {
				t.Fatalf("unexpected Iceberg runtime permission %s in %s", key, role.Key)
			}
			if (key == "system.manager_pg_read_check.execute" || key == "system.manager_parquet_content.execute") && role.Key != "tenant.manager_runtime" {
				t.Fatal("PG handoff permission escaped Manager runtime")
			}
			if key == "system.develop_query_read_check.execute" && role.Key != "tenant.develop_runtime" {
				t.Fatal("query source observation escaped Develop runtime")
			}
			if key == "system.workflow_private_files.execute" && role.Key != "tenant.develop_runtime" {
				t.Fatalf("unexpected private file Runtime caller %q", role.Key)
			}
			if key == "develop.file_execution.read" && role.Key != "tenant.system_runtime" {
				t.Fatalf("unexpected Develop frozen facts reader %q", role.Key)
			}
			if key == "develop.production_receipt.read" && role.Key != "tenant.meta_runtime" && role.Key != "tenant.system_runtime" {
				t.Fatalf("unexpected Develop receipt reader %q", role.Key)
			}
			if key == "manager.upload_receipt.read" && role.Key != "tenant.meta_runtime" && role.Key != "tenant.system_runtime" {
				t.Fatalf("unexpected upload receipt reader %q", role.Key)
			}
			if (key == "meta.inspect.execute" || key == "system.transfer_field_connection.read" || key == "system.transfer_cdc_target.execute") && role.Key != "tenant.transfer_runtime" {
				t.Fatalf("unexpected Transfer runtime permission %s on role %s", key, role.Key)
			}
			if (key == "system.transfer_cdc_target_connection.read") != (role.Key == "tenant.transfer_continuous_worker_runtime") {
				t.Fatalf("unexpected CDC target connection permission %s on role %s", key, role.Key)
			}
			if (key == "meta.data_item_identity.read" || key == "meta.node_identity.read") && role.Key != "tenant.system_runtime" {
				t.Fatalf("identity enumeration assigned to %s", role.Key)
			}
			if key == "meta.authorization_facts.read" && role.Key != "tenant.system_runtime" && role.Key != "tenant.catalog_runtime" && role.Key != "tenant.manager_runtime" {
				t.Fatalf("unexpected authorization facts role %q", role.Key)
			}
			if key == "ontology.platform_definition.read" && role.Key != "platform.system_administrator" && role.Key != simpleAdministrator {
				t.Fatalf("built-in role %q unexpectedly grants platform inspection", role.Key)
			}
			if key == PlatformDefinitionPublishPermission && role.Key != "platform.ontology_runtime" {
				t.Fatalf("built-in role %q unexpectedly grants platform publication", role.Key)
			}
			if key == "system.engine_access_grant.approve" {
				t.Fatalf("built-in role %q unexpectedly grants write approval", role.Key)
			}
			if (key == "system.engine_access_grant.create" || key == "system.engine_access_grant.read") && role.Key != "tenant.source_data_authorizer" && role.Key != "tenant.engine_access_delegation_administrator" {
				t.Fatalf("built-in role %q unexpectedly grants independent source Grant permission %q", role.Key, key)
			}
			if strings.HasPrefix(key, "platform.engine_deployment.") && role.Key != "platform.system_administrator" && role.Key != simpleAdministrator {
				t.Fatalf("unexpected engine deployment role %q", role.Key)
			}
			if strings.HasPrefix(key, "monitor.platform_alert.") || strings.HasPrefix(key, "monitor.platform_alert_notification.") || strings.HasPrefix(key, "monitor.platform_resource_rule.") || strings.HasPrefix(key, "monitor.platform_http_rule.") || strings.HasPrefix(key, "monitor.platform_service_availability_rule.") {
				if role.Key != "platform.system_administrator" && role.Key != simpleAdministrator {
					t.Fatalf("built-in role %q unexpectedly grants platform alert permission %q", role.Key, key)
				}
			}
			if strings.HasPrefix(key, "monitor.log_notification.") {
				t.Fatalf("built-in role %q retains disabled notification permission %q", role.Key, key)
			}
			if key == "monitor.metrics_discovery.read" && role.Key != "platform.prometheus_runtime" {
				t.Fatalf("unexpected metrics discovery role %q", role.Key)
			}
			if (key == "monitor.resource_observation.read" || key == "monitor.http_observation.read" || key == "monitor.trace.read" || strings.HasPrefix(key, "monitor.monitoring_target.")) && role.Key != "platform.system_administrator" && role.Key != simpleAdministrator {
				t.Fatalf("unexpected target management role %q", role.Key)
			}
			if key == "system.observability_identity.read" && role.Key != "platform.monitor_runtime" {
				t.Fatalf("built-in role %q unexpectedly grants background observability identities", role.Key)
			}
			if key == "system.engine_access_deny.create" || key == "system.engine_access_deny.release" {
				t.Fatalf("built-in role %q unexpectedly grants source Deny command %q", role.Key, key)
			}
			if key == "system.engine_access_grant.revoke" && role.Key != "tenant.source_data_authorizer" && role.Key != "tenant.engine_access_delegation_administrator" {
				t.Fatalf("built-in role %q unexpectedly grants source Grant revocation", role.Key)
			}
			if key == "system.engine_access_fulfillment.execute" && role.Key != "tenant.catalog_runtime" {
				t.Fatalf("built-in role %q unexpectedly grants Catalog recovery", role.Key)
			}
			if key == "system.engine_access_fulfillment.create" && role.Key != "tenant.source_data_authorizer" {
				t.Fatalf("built-in role %q unexpectedly grants human business handling", role.Key)
			}
			if key == "catalog.sharing_decision.create" {
				t.Fatalf("built-in role %q unexpectedly grants business confirmation", role.Key)
			}
			if (key == "system.engine_access_delegation.create" || key == "system.engine_access_delegation.read" || key == "system.engine_access_delegation.revoke") && role.Key != "tenant.engine_access_delegation_administrator" {
				t.Fatalf("built-in role %q unexpectedly grants management delegation permission %q", role.Key, key)
			}
		}
	}
	assertRepositoryRolePrincipalTypes(t, roles, "platform.ai_workflow_runtime", []string{"service_principal"})
	assertRepositoryRoleScopes(t, roles, "platform.ai_workflow_runtime", []string{"platform"})
	assertRepositoryRolePermissions(t, roles, "platform.ai_workflow_runtime", []string{"system.runtime_registry.update"})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.ai_workflow_runtime", []string{"service_principal"})
	assertRepositoryRoleScopes(t, roles, "tenant.ai_workflow_runtime", []string{"tenant"})
	assertRepositoryRolePermissions(t, roles, "tenant.ai_workflow_runtime", []string{"inference.oriented_detection.execute", "inference.prompt_segment.execute", "inference.semantic_segment.execute"})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.inference_runtime", []string{"service_principal"})
	assertRepositoryRoleScopes(t, roles, "tenant.inference_runtime", []string{"tenant"})
	assertRepositoryRolePermissions(t, roles, "tenant.inference_runtime", []string{"develop.detection_execution.read", "develop.prompt_execution.read", "develop.semantic_execution.read"})
	assertRepositoryRolePrincipalTypes(t, roles, "platform.knowledge_runtime", []string{"service_principal"})
	assertRepositoryRoleScopes(t, roles, "platform.knowledge_runtime", []string{"platform"})
	assertRepositoryRolePermissions(t, roles, "platform.knowledge_runtime", []string{"system.runtime_registry.update"})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.knowledge_runtime", []string{"service_principal"})
	assertRepositoryRoleScopes(t, roles, "tenant.knowledge_runtime", []string{"tenant"})
	assertRepositoryRolePermissions(t, roles, "tenant.knowledge_runtime", []string{"inference.runtime.execute", "security.protection_projection.read", "security.protection_projection.update", "system.engine_descriptor.read", "system.execution_authorization.execute"})
	for _, role := range roles {
		for _, key := range role.Permissions {
			if strings.HasPrefix(key, "knowledge.") {
				t.Fatalf("library access granted by default to %s", role.Key)
			}
		}
	}
	if len(roles) != 86 {
		t.Fatalf("role count = %d, want 86", len(roles))
	}
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.engine_management_reader", []string{"user"})
	assertRepositoryRoleScopes(t, roles, "tenant.engine_management_reader", []string{"tenant"})
	assertRepositoryRolePermissions(t, roles, "tenant.engine_management_reader", []string{"system.engine.read"})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.engine_lifecycle_operator", []string{"user"})
	assertRepositoryRoleScopes(t, roles, "tenant.engine_lifecycle_operator", []string{"tenant"})
	assertRepositoryRolePermissions(t, roles, "tenant.engine_lifecycle_operator", []string{
		"system.cleanup.read", "system.engine.create", "system.engine.delete", "system.engine.read",
	})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.source_data_authorizer", []string{"user"})
	assertRepositoryRoleScopes(t, roles, "tenant.source_data_authorizer", []string{"tenant"})
	assertRepositoryRolePermissions(t, roles, "tenant.source_data_authorizer", []string{
		"catalog.entry.read",
		"iam.department.read", "iam.project_group.read", "iam.tenant_membership.read", "system.engine.read",
		"system.engine_access_fulfillment.create",
		"system.engine_access_grant.create", "system.engine_access_grant.read", "system.engine_access_grant.revoke",
		"system.engine_catalog.read",
	})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.engine_access_delegation_administrator", []string{"user"})
	assertRepositoryRoleScopes(t, roles, "tenant.engine_access_delegation_administrator", []string{"tenant"})
	assertRepositoryRolePermissions(t, roles, "tenant.engine_access_delegation_administrator", []string{
		"iam.department.read", "iam.project_group.read",
		"iam.tenant_membership.read",
		"system.engine.read",
		"system.engine_access_delegation.create",
		"system.engine_access_delegation.read",
		"system.engine_access_delegation.revoke",
		"system.engine_access_grant.create", "system.engine_access_grant.read", "system.engine_access_grant.revoke",
		"system.engine_catalog.read",
	})
	if roles[0].Key != "platform.agent_runtime" || roles[len(roles)-1].Key != "tenant.transfer_runtime" {
		t.Fatalf("role boundary keys = %q, %q", roles[0].Key, roles[len(roles)-1].Key)
	}
	assertRepositoryRolePermissions(t, roles, "platform.jupyter_runtime", []string{"system.runtime_metrics.update"})
	assertRepositoryRolePermissions(t, roles, "platform.supermap_runtime", []string{"system.runtime_metrics.update"})
	assertRepositoryRolePermissions(t, roles, "platform.inference_runtime", []string{"system.runtime_metrics.update", "system.runtime_registry.update"})
	assertRepositoryRolePermissions(t, roles, "platform.catalog_runtime", []string{"platform.tenant.read", "system.runtime_registry.update"})
	assertRepositoryRolePermissions(t, roles, "tenant.catalog_runtime", []string{"develop.catalog.read", "iam.department.read", "iam.project_group.read", "iam.tenant_membership.read", "meta.authorization_facts.read", "meta.catalog.read", "model.catalog.read", "quality.catalog.read", "service.catalog.read", "standard.catalog.read", "standard.domain.read", "standard.element.read", "standard.glossary.read", "system.engine_access_fulfillment.execute", "system.engine_descriptor.read", "workbench.catalog.read"})
	assertRepositoryRolePermissions(t, roles, "tenant.system_runtime", []string{"catalog.sharing_fulfillment.read", "develop.file_execution.read", "develop.production_receipt.read", "manager.upload_receipt.read", "meta.authorization_facts.read", "meta.data_item_identity.read", "meta.node_identity.read", "meta.task_provider.read", "transfer.cdc_source.read", "transfer.cdc_target.read", "transfer.production_receipt.read"})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.system_runtime", []string{"service_principal"})
	assertRepositoryRolePermissions(t, roles, "platform.duckdb_runtime", []string{"system.runtime_metrics.update", "system.runtime_registry.update"})
	assertRepositoryRolePermissions(t, roles, "tenant.duckdb_runtime", []string{"system.execution_authorization.execute", "system.iceberg_read.read"})
	assertRepositoryRolePermissions(t, roles, "tenant.ontology_runtime", []string{"service.ontology_fact.read", "system.execution_authorization.execute"})
	assertRepositoryRolePermissions(t, roles, "platform.ontology_runtime", []string{PlatformDefinitionPublishPermission, "system.runtime_registry.update"})
	assertRepositoryRolePrincipalTypes(t, roles, "platform.ontology_runtime", []string{"service_principal"})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.ontology_runtime", []string{"service_principal"})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.duckdb_runtime", []string{"service_principal"})
	assertRepositoryRolePermissions(t, roles, "tenant.agent_runtime", []string{"inference.runtime.execute", "system.engine_descriptor.read"})
	assertRepositoryRolePermissions(t, roles, "tenant.copilot_runtime", []string{"develop.task.read", "inference.runtime.execute", "system.engine_descriptor.read"})
	assertRepositoryRolePermissions(t, roles, "tenant.security_runtime", []string{"iam.tenant_membership.read", "meta.security_facts.read"})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.data_architect", []string{"user"})
	assertRepositoryRoleScopes(t, roles, "tenant.data_architect", []string{"tenant"})
	assertRepositoryRolePermissions(t, roles, "tenant.data_architect", []string{
		"develop.data_ddl.execute",
		"develop.data_read.execute",
		"develop.data_write.execute",
		"develop.task.execute",
		"model.dw_layer.create",
		"model.dw_layer.delete",
		"model.dw_layer.read",
		"model.dw_layer.update",
		"model.entity.approve",
		"model.entity.create",
		"model.entity.delete",
		"model.entity.read",
		"model.entity.update",
		"model.entity_relation.create",
		"model.entity_relation.delete",
		"model.entity_relation.read",
		"model.entity_relation.update",
		"model.logical_model.create",
		"model.logical_model.delete",
		"model.logical_model.read",
		"model.logical_model.update",
		"model.materialization.execute",
		"model.materialized_target.delete",
		"model.metric_implementation.create",
		"model.metric_implementation.delete",
		"model.metric_implementation.offline",
		"model.metric_implementation.publish",
		"model.metric_implementation.read",
		"model.metric_implementation.update",
		"standard.domain.read",
		"standard.element.read",
		"standard.metric.read",
		"standard.unit.read",
		"system.execution_authorization.create",
	})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.manager_runtime", []string{"service_principal"})
	assertRepositoryRolePermissions(t, roles, "tenant.manager_runtime", []string{
		"audit.tenant_event.create",
		"inference.runtime.execute",
		"meta.authorization_facts.read",
		"meta.catalog.read",
		"meta.scan_task.execute",
		"security.protection_projection.read",
		"security.protection_projection.update",
		"system.cleanup_authorization.execute",
		"system.engine.read",
		"system.engine_access_initial_grant.execute",
		"system.engine_catalog.read",
		"system.engine_descriptor.read",
		"system.execution_authorization.execute", "system.iceberg_read.create",
		"system.manager_parquet_content.execute",
		"system.manager_pg_read_check.execute",
		"transfer.execution.create",
		"transfer.execution.read",
		"transfer.task.create",
		"transfer.task.execute",
		"transfer.task.read",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.meta_runtime", []string{
		"audit.tenant_event.create",
		"develop.production_receipt.read",
		"manager.content_index.update",
		"manager.upload_receipt.read",
		"system.cleanup_authorization.execute",
		"system.engine.read",
		"system.engine_catalog.read",
		"system.engine_descriptor.read",
		"system.meta_collection.execute",
		"transfer.production_receipt.read",
	})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.model_runtime", []string{"service_principal"})
	assertRepositoryRolePermissions(t, roles, "tenant.model_runtime", []string{
		"meta.catalog.read",
		"standard.domain.read",
		"standard.element.read",
		"standard.metric.read",
		"system.cleanup_authorization.execute",
		"system.engine_descriptor.read",
		"system.execution_authorization.execute",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.orchestrator_runtime", []string{
		"audit.tenant_event.create",
		"develop.task_provider.execute",
		"develop.task_provider.read",
		"graph.task_provider.execute",
		"graph.task_provider.read",
		"manager.task_provider.execute",
		"manager.task_provider.read",
		"meta.task_provider.execute",
		"meta.task_provider.read",
		"model.task_provider.execute",
		"model.task_provider.read",
		"orchestrator.task_provider.execute",
		"orchestrator.task_provider.read",
		"quality.task_provider.execute",
		"quality.task_provider.read",
		"system.task_authorization.execute",
		"transfer.task_provider.execute",
		"transfer.task_provider.read",
	})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.standard_runtime", []string{"service_principal"})
	assertRepositoryRolePermissions(t, roles, "tenant.standard_runtime", []string{
		"copilot.standard_document.execute",
		"model.standard_reference.update",
		"quality.standard_reference.update",
		"system.cleanup_authorization.execute",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.transfer_runtime", []string{
		"audit.tenant_event.create",
		"develop.export_provenance.read",
		"manager.export_provenance.read",
		"manager.import_provenance.read",
		"meta.catalog.read",
		"meta.inspect.execute",
		"meta.scan_task.execute",
		"security.protection_projection.read",
		"security.protection_projection.update",
		"system.cleanup_authorization.execute",
		"system.engine.read",
		"system.engine_access_initial_grant.execute",
		"system.engine_catalog.read",
		"system.engine_descriptor.read",
		"system.execution_authorization.execute",
		"system.task_authorization.execute",
		"system.transfer_cdc_target.execute",
		"system.transfer_field_connection.read",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.graph_runtime", []string{
		"copilot.knowledge_graph.execute",
		"model.entity.read",
		"model.entity_relation.read",
		"security.protection_projection.read",
		"security.protection_projection.update",
		"system.cleanup_authorization.execute",
		"system.engine.read",
		"system.engine_catalog.read",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.geopython_runtime", []string{"manager.derived_artifact.create", "system.engine_descriptor.read"})
	assertRepositoryRolePermissions(t, roles, "tenant.document_runtime", []string{"manager.derived_artifact.create"})
	assertRepositoryRolePermissions(t, roles, "tenant.model3d_runtime", []string{"manager.derived_artifact.create"})
	assertRepositoryRolePermissions(t, roles, "tenant.pointcloud_runtime", []string{"manager.derived_artifact.create"})
	assertRepositoryRolePermissions(t, roles, "tenant.spark_runtime", []string{"system.engine_catalog.read", "system.execution_authorization.execute", "system.iceberg_read.read"})
	assertRepositoryRolePermissions(t, roles, "tenant.monitor_runtime", []string{
		"audit.tenant_event.create",
		"meta.scan_task.read",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.quality_runtime", []string{
		"meta.catalog.read",
		"standard.domain.read",
		"standard.element.read",
		"system.cleanup_authorization.execute",
		"system.engine_catalog.read",
		"system.engine_descriptor.read",
		"system.execution_authorization.execute",
	})
	assertRepositoryRolePrincipalTypes(t, roles, "platform.manager_runtime", []string{"service_principal"})
	assertRepositoryRolePermissions(t, roles, "platform.manager_runtime", []string{
		"platform.tenant.read",
		"system.runtime_registry.update",
	})
	assertRepositoryRolePermissions(t, roles, "platform.monitor_runtime", []string{
		"audit.event.create",
		"system.observability_identity.read",
		"system.runtime_registry.read",
		"system.runtime_registry.update",
		"transfer.cdc_risk_observation.read",
	})
	assertRepositoryRolePermissions(t, roles, "platform.gateway_runtime", []string{
		"iam.api_consumer_runtime.read",
		"system.runtime_registry.read",
		"system.runtime_registry.update",
	})
	assertRepositoryRolePermissions(t, roles, "platform.model_runtime", []string{
		"system.runtime_registry.update",
	})
	assertRepositoryRolePermissions(t, roles, "platform.quality_runtime", []string{
		"system.runtime_registry.update",
	})
	assertRepositoryRolePermissions(t, roles, "platform.security_runtime", []string{
		"system.runtime_registry.update",
	})
	assertRepositoryRolePermissions(t, roles, "platform.service_runtime", []string{
		"iam.api_consumer_runtime.read",
		"platform.tenant.read",
		"system.runtime_registry.update",
	})
	assertRepositoryRolePermissions(t, roles, "platform.standard_runtime", []string{
		"system.runtime_registry.update",
	})
	assertRepositoryRolePermissions(t, roles, "platform.transfer_runtime", []string{
		"platform.tenant.read",
		"system.runtime_registry.read",
		"system.runtime_registry.update",
	})
	assertRepositoryRolePermissions(t, roles, "platform.workbench_runtime", []string{
		"system.runtime_registry.update",
	})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.asset_runtime", []string{"service_principal"})
	assertRepositoryRolePermissions(t, roles, "tenant.asset_runtime", []string{
		"catalog.reference.read",
		"service.resource_grant.create",
		"service.resource_grant.revoke",
		"system.cleanup_authorization.execute",
		"workbench.resource_grant.create",
		"workbench.resource_grant.revoke",
	})
	assertRepositoryRolePermissions(t, roles, "platform.develop_runtime", []string{
		"platform.tenant.read",
		"system.runtime_registry.update",
	})
	assertRepositoryRolePrincipalTypes(t, roles, "platform.portal_runtime", []string{"service_principal"})
	assertRepositoryRolePermissions(t, roles, "platform.portal_runtime", []string{
		"system.runtime_registry.update",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.data_viewer", []string{
		"develop.data_read.execute",
		"manager.content.read",
		"manager.data_item.read",
		"manager.search.execute",
		"meta.catalog.read",
		"meta.lineage.read",
		"service.data_read.execute",
		"workbench.data_application.create",
		"workbench.data_application.delete",
		"workbench.data_application.execute",
		"workbench.data_application.publish",
		"workbench.data_application.read",
		"workbench.data_application.update",
	})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.ai_user", []string{"user"})
	assertRepositoryRoleScopes(t, roles, "tenant.ai_user", []string{"tenant"})
	assertRepositoryRolePermissions(t, roles, "tenant.ai_user", []string{
		"agent.run.cancel",
		"agent.run.create",
		"agent.run.execute",
		"agent.run.read",
		"agent.session.create",
		"agent.session.delete",
		"agent.session.read",
		"agent.session.update",
		"copilot.notebook.execute",
		"copilot.sql.execute",
		"copilot.transfer.execute",
		"copilot.workflow.execute",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.data_steward", []string{
		"develop.data_read.execute",
		"develop.data_write.execute",
		"inference.model_label.read",
		"manager.content.read",
		"manager.data_item.create",
		"manager.data_item.read",
		"manager.data_item.update",
		"manager.derived_artifact.create",
		"manager.derived_artifact.delete",
		"manager.derived_artifact.read",
		"manager.derived_artifact.update",
		"manager.search.execute",
		"meta.catalog.read",
		"meta.lineage.read",
		"meta.scan_task.create",
		"meta.scan_task.delete",
		"meta.scan_task.execute",
		"meta.scan_task.read",
		"meta.scan_task.update",
		"system.engine_catalog.read",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.data_engineer", []string{
		"develop.data_read.execute",
		"develop.data_write.execute",
		"develop.notebook.create",
		"develop.notebook.delete",
		"develop.notebook.execute",
		"develop.notebook.read",
		"develop.notebook.update",
		"develop.task.create",
		"develop.task.delete",
		"develop.task.execute",
		"develop.task.read",
		"develop.task.update",
		"manager.content.read",
		"manager.data_item.read",
		"manager.data_profile.execute",
		"manager.search.execute",
		"meta.catalog.read",
		"monitor.execution.read",
		"orchestrator.workflow.create",
		"orchestrator.workflow.delete",
		"orchestrator.workflow.execute",
		"orchestrator.workflow.read",
		"orchestrator.workflow.update",
		"system.execution_authorization.create",
		"transfer.task.create",
		"transfer.task.delete",
		"transfer.task.execute",
		"transfer.task.read",
		"transfer.task.update",
	})
	assertRepositoryRolePrincipalTypes(t, roles, "tenant.develop_runtime", []string{"service_principal"})
	assertRepositoryRolePermissions(t, roles, "tenant.develop_runtime", []string{
		"audit.tenant_event.create",
		"inference.detection_profile.read",
		"inference.prompt_profile.read",
		"inference.semantic_profile.read",
		"meta.catalog.read",
		"meta.lineage.create",
		"meta.scan_task.execute",
		"security.protection_projection.read",
		"security.protection_projection.update",
		"system.cleanup_authorization.execute",
		"system.develop_query_read_check.execute",
		"system.engine_access_initial_grant.execute",
		"system.engine_descriptor.read",
		"system.execution_authorization.execute", "system.iceberg_read.create",
		"system.notebook_session_authorization.execute",
		"system.workflow_private_files.execute",
		"transfer.execution.create",
		"transfer.execution.read",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.service_publisher", []string{
		"manager.content.read",
		"manager.data_item.read",
		"manager.search.execute",
		"meta.catalog.read",
		"service.application_access.update",
		"service.data_read.execute",
		"service.definition.create",
		"service.definition.delete",
		"service.definition.offline",
		"service.definition.publish",
		"service.definition.read",
		"service.definition.update",
		"service.external_registration.create",
		"service.external_registration.delete",
		"service.external_registration.read",
		"service.external_registration.update",
		"service.map_access.update",
		"service.query_access.update",
		"system.engine_catalog.read",
		"system.execution_authorization.create",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.service_runtime", []string{
		"audit.tenant_event.create",
		"meta.catalog.read",
		"meta.lineage.create",
		"model.metric_implementation.read",
		"security.protection_projection.read",
		"security.protection_projection.update",
		"system.cleanup_authorization.execute",
		"system.engine.read",
		"system.engine_catalog.read",
		"system.engine_descriptor.read",
		"system.execution_authorization.execute",
		"system.ontology_fact.execute",
		"system.service_application_access.execute",
		"system.service_map_access.execute",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.asset_consumer", []string{
		"asset.application.create",
		"asset.application.read",
		"asset.authorization.read",
		"asset.category.read",
		"asset.entry.read",
		"asset.rating.create",
		"asset.rating.read",
		"asset.rating.update",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.asset_manager", []string{
		"asset.application.approve",
		"asset.application.create",
		"asset.application.read",
		"asset.application.reject",
		"asset.application.revoke",
		"asset.authorization.read",
		"asset.authorization.revoke",
		"asset.category.create",
		"asset.category.delete",
		"asset.category.read",
		"asset.category.update",
		"asset.entry.delete",
		"asset.entry.offline",
		"asset.entry.publish",
		"asset.entry.read",
		"asset.entry.update",
		"asset.management.read",
		"asset.rating.create",
		"asset.rating.read",
		"asset.rating.update",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.governance_manager", []string{
		"develop.data_read.execute",
		"meta.catalog.read",
		"meta.lineage.read",
		"monitor.execution.read",
		"quality.issue.read",
		"quality.issue.update",
		"quality.plan.create",
		"quality.plan.delete",
		"quality.plan.execute",
		"quality.plan.read",
		"quality.plan.update",
		"quality.rule.create",
		"quality.rule.delete",
		"quality.rule.read",
		"quality.rule.update",
		"standard.code_set.create",
		"standard.code_set.delete",
		"standard.code_set.publish",
		"standard.code_set.read",
		"standard.code_set.update",
		"standard.document.create",
		"standard.document.delete",
		"standard.document.publish",
		"standard.document.read",
		"standard.document.update",
		"standard.document_extraction.create",
		"standard.domain.create",
		"standard.domain.delete",
		"standard.domain.read",
		"standard.domain.update",
		"standard.element.create",
		"standard.element.delete",
		"standard.element.publish",
		"standard.element.read",
		"standard.element.update",
		"standard.glossary.create",
		"standard.glossary.delete",
		"standard.glossary.publish",
		"standard.glossary.read",
		"standard.glossary.update",
		"standard.metric.create",
		"standard.metric.delete",
		"standard.metric.publish",
		"standard.metric.read",
		"standard.metric.update",
		"standard.unit.create",
		"standard.unit.delete",
		"standard.unit.read",
		"standard.unit.update",
		"system.engine_catalog.read",
		"system.execution_authorization.create",
	})
	assertRepositoryRoleScopes(t, roles, "tenant.protected_data_requester", []string{"tenant"})
	assertRepositoryRolePermissions(t, roles, "tenant.protected_data_requester", []string{
		"security.protection_access_request.create",
		"security.protection_access_request.read",
	})
	assertRepositoryRoleScopes(t, roles, "tenant.security_manager", []string{"tenant"})
	assertRepositoryRolePermissions(t, roles, "tenant.security_manager", []string{
		"meta.catalog.read",
		"security.assessment.create",
		"security.assessment.read",
		"security.assessment.update",
		"security.classification.create",
		"security.classification.delete",
		"security.classification.read",
		"security.classification.update",
		"security.detector.create",
		"security.detector.delete",
		"security.detector.read",
		"security.detector.update",
		"security.enrollment.create",
		"security.enrollment.read",
		"security.enrollment.update",
		"security.finding.read",
		"security.finding.update",
		"security.grade.create",
		"security.grade.delete",
		"security.grade.read",
		"security.grade.update",
		"security.policy.create",
		"security.policy.delete",
		"security.policy.read",
		"security.policy.update",
		"security.protection_access_request.create",
		"security.protection_access_request.read",
		"security.protection_access_request.update",
		"security.protection_baseline.create",
		"security.protection_baseline.delete",
		"security.protection_baseline.read",
		"security.protection_baseline.update",
		"security.protection_exemption.delete",
		"security.protection_exemption.read",
		"security.sensitive_data_type.create",
		"security.sensitive_data_type.delete",
		"security.sensitive_data_type.read",
		"security.sensitive_data_type.update",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.monitoring_operator", []string{
		"monitor.alert_incident.read",
		"monitor.alert_incident.update",
		"monitor.alert_rule.create",
		"monitor.alert_rule.delete",
		"monitor.alert_rule.read",
		"monitor.alert_rule.update",
		"monitor.execution.read",
		"monitor.health.read",
		"monitor.notification_delivery.read",
		"monitor.notification_delivery.retry",
		"monitor.notification_destination.create",
		"monitor.notification_destination.delete",
		"monitor.notification_destination.execute",
		"monitor.notification_destination.read",
		"monitor.notification_destination.update",
		"monitor.statistics.read",
	})
	assertRepositoryRolePermissions(t, roles, "tenant.graph_engineer", []string{
		"graph.analysis.execute",
		"graph.analysis.read",
		"graph.build_task.cancel",
		"graph.build_task.create",
		"graph.build_task.delete",
		"graph.build_task.execute",
		"graph.build_task.read",
		"graph.build_task.update",
		"graph.graph.create",
		"graph.graph.delete",
		"graph.graph.read",
		"graph.graph.update",
		"graph.ontology.create",
		"graph.ontology.delete",
		"graph.ontology.read",
		"graph.ontology.update",
		"graph.review.approve",
		"graph.review.read",
		"graph.review.reject",
		"graph.review.update",
		"system.engine_catalog.read",
	})
}

func assertRepositoryRolePrincipalTypes(t *testing.T, roles []BuiltinRoleDescriptor, key string, want []string) {
	t.Helper()
	for _, role := range roles {
		if role.Key == key {
			if !reflect.DeepEqual(role.AllowedPrincipalTypes, want) {
				t.Fatalf("role %q principal types = %v, want %v", key, role.AllowedPrincipalTypes, want)
			}
			return
		}
	}
	t.Fatalf("role %q not found", key)
}

func assertRepositoryRoleScopes(t *testing.T, roles []BuiltinRoleDescriptor, key string, want []string) {
	t.Helper()
	for _, role := range roles {
		if role.Key == key {
			if !reflect.DeepEqual(role.AllowedScopeTypes, want) {
				t.Fatalf("role %q scopes = %v, want %v", key, role.AllowedScopeTypes, want)
			}
			return
		}
	}
	t.Fatalf("role %q not found", key)
}

func assertRepositoryRolePermissions(t *testing.T, roles []BuiltinRoleDescriptor, key string, want []string) {
	t.Helper()
	for _, role := range roles {
		if role.Key == key {
			if !reflect.DeepEqual(role.Permissions, want) {
				t.Fatalf("role %q permissions = %v, want %v", key, role.Permissions, want)
			}
			return
		}
	}
	t.Fatalf("role %q not found", key)
}

func testRepositoryRoot(t *testing.T) string {
	t.Helper()
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve current test file")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(currentFile), "..", ".."))
}

func TestGraphReconcileIsNarrowAndNeverGrantedByDefault(t *testing.T) {
	report, err := LoadRepositoryAuthorizationCatalog(testRepositoryRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range report.Permissions {
		if p.Key == "graph.graph.reconcile" {
			found = true
			if p.Delegable || p.RiskLevel != "high" || !reflect.DeepEqual(p.AllowedScopeTypes, []string{"tenant"}) {
				t.Fatalf("reconcile authority widened: %+v", p)
			}
		}
	}
	if !found {
		t.Fatal("reconcile permission missing")
	}
	for _, r := range report.Roles {
		for _, key := range r.Permissions {
			if key == "graph.graph.reconcile" {
				t.Fatalf("role %s received reconcile by default", r.Key)
			}
		}
	}
}

func TestCleanupRuntimePermissionHasOnlyExactOwnerRoles(t *testing.T) {
	report, err := LoadRepositoryAuthorizationCatalog(testRepositoryRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]bool{}
	for _, owner := range []string{"asset", "develop", "graph", "manager", "meta", "model", "quality", "service", "standard", "transfer"} {
		expected["tenant."+owner+"_runtime"] = true
	}
	for _, role := range report.Roles {
		for _, key := range role.Permissions {
			if key != "system.cleanup_authorization.execute" {
				continue
			}
			if !expected[role.Key] || !reflect.DeepEqual(role.AllowedPrincipalTypes, []string{"service_principal"}) || !reflect.DeepEqual(role.AllowedScopeTypes, []string{"tenant"}) {
				t.Fatal("cleanup authority escaped Owner runtime", role.Key)
			}
			delete(expected, role.Key)
		}
	}
	if len(expected) != 0 {
		t.Fatal("missing cleanup runtime authority", expected)
	}
	for _, permission := range report.Permissions {
		if permission.Key == "system.cleanup_authorization.execute" && (permission.TenantCustomizable || permission.Delegable || !reflect.DeepEqual(permission.AllowedScopeTypes, []string{"tenant"})) {
			t.Fatal("cleanup authorization may not be delegated or customized")
		}
	}
}

func TestCleanupProfessionalPermissionsAreNarrowAndNeverGrantedByDefault(t *testing.T) {
	report, err := LoadRepositoryAuthorizationCatalog(testRepositoryRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]bool{}
	for _, owner := range []string{"asset", "develop", "graph", "manager", "meta", "model", "quality", "service", "standard", "transfer"} {
		expected[owner+".cleanup_result.read"] = true
	}
	for _, p := range report.Permissions {
		if !expected[p.Key] {
			continue
		}
		if p.Delegable || !p.TenantCustomizable || p.RiskLevel != "medium" || !reflect.DeepEqual(p.AllowedScopeTypes, []string{"tenant"}) {
			t.Fatal("professional result authority widened", p.Key)
		}
		delete(expected, p.Key)
	}
	if len(expected) != 0 {
		t.Fatal("missing result permission", expected)
	}
	for _, r := range report.Roles {
		for _, key := range r.Permissions {
			if strings.HasSuffix(key, ".cleanup_result.read") {
				t.Fatal("result permission granted by default", r.Key, key)
			}
		}
	}
}
