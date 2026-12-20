BEGIN;

INSERT INTO system.permissions (permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
SELECT k,m,a,'medium',ARRAY['tenant']::text[],false,false,'active','permissions.'||k||'.name','permissions.'||k||'.description'
FROM (VALUES
    ('develop.semantic_execution.read','develop','read'),
    ('inference.semantic_profile.read','inference','read'),
    ('inference.semantic_segment.execute','inference','execute')
) AS x(k,m,a);

INSERT INTO system.roles (role_key,role_type,allowed_scope_types,allowed_principal_types,immutable,status,name_i18n_key,description_i18n_key)
SELECT k,'tenant_builtin',ARRAY['tenant']::text[],ARRAY['service_principal']::text[],true,'active','roles.'||k||'.name','roles.'||k||'.description'
FROM (VALUES ('tenant.ai_workflow_runtime'),('tenant.inference_runtime')) AS x(k);

INSERT INTO system.role_permissions (role_id,permission_id,source_type)
SELECT r.id,p.id,'product' FROM (VALUES
    ('tenant.ai_workflow_runtime','inference.semantic_segment.execute'),
    ('tenant.inference_runtime','develop.semantic_execution.read')
) AS x(role_key,permission_key)
JOIN system.roles r ON r.role_key=x.role_key AND r.tenant_id IS NULL
JOIN system.permissions p ON p.permission_key=x.permission_key;

INSERT INTO system.role_permissions (role_id,permission_id,source_type)
SELECT r.id,p.id,'product' FROM system.roles r JOIN system.permissions p ON p.permission_key='inference.semantic_profile.read'
WHERE r.role_key='tenant.develop_runtime' AND r.tenant_id IS NULL;

INSERT INTO system.tenant_memberships (tenant_id,principal_id,status,source_type,joined_at,created_by_principal_id)
SELECT t.id,s.id,'active','bootstrap',t.initialized_at,t.initialized_by_principal_id
FROM system.tenants t JOIN system.service_principals s ON s.name IN ('addp-ai-workflow','addp-inference') AND s.owner_scope='platform'
WHERE t.initialized_at IS NOT NULL ORDER BY t.id,s.id;

INSERT INTO system.role_assignments (principal_id,role_id,scope_type,tenant_id,status,valid_from,source_type,grant_reason)
SELECT s.id,r.id,'tenant',t.id,'active',t.initialized_at,'bootstrap','built-in service runtime'
FROM system.tenants t JOIN system.service_principals s ON s.name IN ('addp-ai-workflow','addp-inference') AND s.owner_scope='platform'
JOIN system.roles r ON r.role_key=CASE s.name WHEN 'addp-ai-workflow' THEN 'tenant.ai_workflow_runtime' ELSE 'tenant.inference_runtime' END
    AND r.tenant_id IS NULL
WHERE t.initialized_at IS NOT NULL ORDER BY t.id,s.id;

COMMIT;
