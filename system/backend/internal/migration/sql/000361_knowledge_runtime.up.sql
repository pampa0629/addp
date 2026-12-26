BEGIN;

INSERT INTO system.permissions (permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
SELECT k,'knowledge',a,r,ARRAY['tenant']::text[],true,false,'active','permissions.'||k||'.name','permissions.'||k||'.description'
FROM (VALUES ('knowledge.library.create','create','medium'), ('knowledge.library.read','read','low'),
             ('knowledge.library.update','update','high')) AS x(k,a,r);

INSERT INTO system.roles (role_key,role_type,allowed_scope_types,allowed_principal_types,immutable,status,name_i18n_key,description_i18n_key)
VALUES ('tenant.knowledge_runtime','tenant_builtin',ARRAY['tenant']::text[],ARRAY['service_principal']::text[],true,'active',
        'roles.tenant.knowledge_runtime.name','roles.tenant.knowledge_runtime.description');

INSERT INTO system.role_permissions (role_id,permission_id,source_type)
SELECT r.id,p.id,'product' FROM system.roles r JOIN system.permissions p
  ON p.permission_key IN ('inference.runtime.execute','security.protection_projection.read','security.protection_projection.update','system.engine_descriptor.read')
WHERE r.role_key='tenant.knowledge_runtime' AND r.tenant_id IS NULL;

WITH principal AS (
    INSERT INTO system.principals (principal_type, status) VALUES ('service_principal', 'active') RETURNING id
), service_principal AS (
    INSERT INTO system.service_principals (id, name, description, owner_scope, created_by_principal_id)
    SELECT id, 'addp-knowledge', 'ADDP Knowledge runtime', 'platform', id FROM principal RETURNING id
)
INSERT INTO system.oauth_clients (
    client_id, display_name, client_type, client_secret_hash, service_principal_id,
    redirect_uris, grant_types, response_types, allowed_scopes, allowed_audiences, token_endpoint_auth_method, status
)
SELECT 'addp-knowledge', 'ADDP Knowledge runtime', 'confidential', NULL, id,
    ARRAY[]::text[], ARRAY['client_credentials']::text[], ARRAY[]::text[],
    ARRAY['addp.api']::text[], ARRAY['addp.api']::text[], 'client_secret_basic', 'disabled'
FROM service_principal;

INSERT INTO system.tenant_memberships (tenant_id,principal_id,status,source_type,joined_at,created_by_principal_id)
SELECT t.id,s.id,'active','bootstrap',t.initialized_at,t.initialized_by_principal_id
FROM system.tenants t JOIN system.service_principals s ON s.name = 'addp-knowledge' AND s.owner_scope='platform'
WHERE t.initialized_at IS NOT NULL ORDER BY t.id,s.id;

INSERT INTO system.role_assignments (principal_id,role_id,scope_type,tenant_id,status,valid_from,source_type,grant_reason)
SELECT s.id,r.id,'tenant',t.id,'active',t.initialized_at,'bootstrap','built-in service runtime'
FROM system.tenants t JOIN system.service_principals s ON s.name = 'addp-knowledge' AND s.owner_scope='platform'
JOIN system.roles r ON r.role_key='tenant.knowledge_runtime'
    AND r.tenant_id IS NULL
WHERE t.initialized_at IS NOT NULL ORDER BY t.id,s.id;

COMMIT;
