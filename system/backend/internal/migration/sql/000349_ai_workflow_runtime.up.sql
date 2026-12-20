BEGIN;

INSERT INTO system.roles (role_key, name_i18n_key, description_i18n_key, role_type,
    allowed_scope_types, allowed_principal_types, immutable, status)
VALUES ('platform.ai_workflow_runtime', 'roles.platform.ai_workflow_runtime.name',
    'roles.platform.ai_workflow_runtime.description', 'platform_builtin',
    ARRAY['platform']::text[], ARRAY['service_principal']::text[], true, 'active');

INSERT INTO system.role_permissions (role_id, permission_id, source_type)
SELECT r.id, p.id, 'product' FROM system.roles r
JOIN system.permissions p ON p.permission_key = 'system.runtime_registry.update'
WHERE r.tenant_id IS NULL AND r.role_key = 'platform.ai_workflow_runtime';

WITH principal AS (
    INSERT INTO system.principals (principal_type, status) VALUES ('service_principal', 'active') RETURNING id
), service_principal AS (
    INSERT INTO system.service_principals (id, name, description, owner_scope, created_by_principal_id)
    SELECT id, 'addp-ai-workflow', 'ADDP AI Workflow runtime', 'platform', id FROM principal RETURNING id
)
INSERT INTO system.oauth_clients (
    client_id, display_name, client_type, client_secret_hash, service_principal_id,
    redirect_uris, grant_types, response_types, allowed_scopes, allowed_audiences, token_endpoint_auth_method, status
)
SELECT 'addp-ai-workflow', 'ADDP AI Workflow runtime', 'confidential', NULL, id,
    ARRAY[]::text[], ARRAY['client_credentials']::text[], ARRAY[]::text[],
    ARRAY['addp.api']::text[], ARRAY['addp.api']::text[], 'client_secret_basic', 'disabled'
FROM service_principal;

INSERT INTO system.role_assignments (principal_id, role_id, scope_type, status, valid_from, source_type, grant_reason)
SELECT s.id, r.id, 'platform', 'active', transaction_timestamp(), 'bootstrap', 'built-in AI workflow runtime registration'
FROM system.service_principals s
JOIN system.roles r ON r.role_key = 'platform.ai_workflow_runtime' AND r.tenant_id IS NULL
WHERE s.name = 'addp-ai-workflow' AND s.owner_scope = 'platform';

COMMIT;
