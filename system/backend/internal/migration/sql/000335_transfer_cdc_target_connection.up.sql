BEGIN;

INSERT INTO system.permissions (permission_key, owner_module, action, risk_level, delegable,
    allowed_scope_types, tenant_customizable, name_i18n_key, description_i18n_key, status)
VALUES ('system.transfer_cdc_target_connection.read', 'system', 'read', 'high', false,
    ARRAY['tenant']::text[], false, 'permissions.system.transfer_cdc_target_connection.read.name',
    'permissions.system.transfer_cdc_target_connection.read.description', 'active');

INSERT INTO system.roles (role_key, name_i18n_key, description_i18n_key, role_type,
    allowed_scope_types, allowed_principal_types, immutable, status)
VALUES ('tenant.transfer_continuous_worker_runtime', 'roles.tenant.transfer_continuous_worker_runtime.name',
    'roles.tenant.transfer_continuous_worker_runtime.description', 'tenant_builtin',
    ARRAY['tenant']::text[], ARRAY['service_principal']::text[], true, 'active');

INSERT INTO system.role_permissions (role_id, permission_id, source_type)
SELECT r.id, p.id, 'product' FROM system.roles r
JOIN system.permissions p ON p.permission_key = 'system.transfer_cdc_target_connection.read'
WHERE r.tenant_id IS NULL AND r.role_key = 'tenant.transfer_continuous_worker_runtime';

WITH principal AS (
    INSERT INTO system.principals (principal_type, status) VALUES ('service_principal', 'active') RETURNING id
), service_principal AS (
    INSERT INTO system.service_principals (id, name, description, owner_scope, created_by_principal_id)
    SELECT id, 'addp-transfer-continuous-worker', 'ADDP Transfer continuous worker', 'platform', id FROM principal RETURNING id
)
INSERT INTO system.oauth_clients (
    client_id, display_name, client_type, client_secret_hash, service_principal_id,
    redirect_uris, grant_types, response_types, allowed_scopes, allowed_audiences, token_endpoint_auth_method, status
)
SELECT 'addp-transfer-continuous-worker', 'ADDP Transfer continuous worker', 'confidential', NULL, id,
    ARRAY[]::text[], ARRAY['client_credentials']::text[], ARRAY[]::text[],
    ARRAY['addp.api']::text[], ARRAY['addp.api']::text[], 'client_secret_basic', 'disabled'
FROM service_principal;

INSERT INTO system.tenant_memberships (tenant_id, principal_id, status, source_type, joined_at, created_by_principal_id)
SELECT t.id, s.id, 'active', 'bootstrap', t.initialized_at, t.initialized_by_principal_id
FROM system.tenants t JOIN system.service_principals s ON s.name = 'addp-transfer-continuous-worker'
WHERE t.initialized_at IS NOT NULL ORDER BY t.id;

INSERT INTO system.role_assignments (principal_id, role_id, scope_type, tenant_id, status, valid_from, source_type, grant_reason)
SELECT s.id, r.id, 'tenant', t.id, 'active', t.initialized_at, 'bootstrap', 'built-in service runtime'
FROM system.tenants t JOIN system.service_principals s ON s.name = 'addp-transfer-continuous-worker'
JOIN system.roles r ON r.role_key = 'tenant.transfer_continuous_worker_runtime' AND r.tenant_id IS NULL
WHERE t.initialized_at IS NOT NULL ORDER BY t.id;

COMMIT;
