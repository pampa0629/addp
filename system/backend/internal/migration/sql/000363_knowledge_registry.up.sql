BEGIN;

INSERT INTO system.roles (
    role_key, name_i18n_key, description_i18n_key, role_type,
    allowed_scope_types, allowed_principal_types, immutable, status
) VALUES (
    'platform.knowledge_runtime', 'roles.platform.knowledge_runtime.name',
    'roles.platform.knowledge_runtime.description', 'platform_builtin',
    ARRAY['platform']::text[], ARRAY['service_principal']::text[], true, 'active'
);

INSERT INTO system.role_permissions (role_id, permission_id, source_type)
VALUES (
    (SELECT id FROM system.roles WHERE role_key='platform.knowledge_runtime' AND tenant_id IS NULL),
    (SELECT id FROM system.permissions WHERE permission_key='system.runtime_registry.update' AND status='active'),
    'product'
);

-- Preserve the runtime principal and its credential. Only the deployment client publishes declarations.
WITH principal AS (
    INSERT INTO system.principals (principal_type, status) VALUES ('service_principal', 'active') RETURNING id
), publisher AS (
    INSERT INTO system.service_principals (id, name, description, owner_scope, created_by_principal_id)
    SELECT id, 'addp-knowledge-publisher', 'knowledge declaration publisher', 'platform', id FROM principal RETURNING id
)
INSERT INTO system.oauth_clients (
    client_id, display_name, client_type, client_secret_hash, service_principal_id,
    redirect_uris, grant_types, response_types, allowed_scopes, allowed_audiences, token_endpoint_auth_method, status
)
SELECT 'addp-knowledge-publisher', 'addp-knowledge-publisher', 'confidential', NULL, id,
    ARRAY[]::text[], ARRAY['client_credentials']::text[], ARRAY[]::text[],
    ARRAY['addp.api']::text[], ARRAY['addp.api']::text[], 'client_secret_basic', 'disabled'
FROM publisher;

INSERT INTO system.role_assignments (principal_id,role_id,scope_type,status,valid_from,source_type,grant_reason)
SELECT
    (SELECT id FROM system.service_principals WHERE name=x.client AND owner_scope='platform'),
    (SELECT id FROM system.roles WHERE role_key=x.role_key AND tenant_id IS NULL AND status='active'),
    'platform','active',transaction_timestamp(),'bootstrap',x.reason
FROM (VALUES
    ('addp-knowledge','platform.knowledge_runtime','built-in Knowledge registry runtime'),
    ('addp-knowledge-publisher','platform.module_publisher','Publish this module declaration')
) AS x(client,role_key,reason);

COMMIT;
