BEGIN;
INSERT INTO system.permissions(permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
SELECT 'system.iceberg_read.'||op,'system',op,'high',ARRAY['tenant'],false,false,'active',
       'permissions.system.iceberg_read.'||op||'.name','permissions.system.iceberg_read.'||op||'.description'
FROM (VALUES ('create'),('read')) AS v(op);
INSERT INTO system.role_permissions(role_id,permission_id,source_type)
SELECT r.id,p.id,'product' FROM (VALUES
 ('tenant.manager_runtime','create'),('tenant.develop_runtime','create'),('tenant.duckdb_runtime','read'),('tenant.spark_runtime','read')) v(role_key,op)
JOIN system.roles r ON r.tenant_id IS NULL AND r.role_key=v.role_key
JOIN system.permissions p ON p.permission_key='system.iceberg_read.'||v.op;
COMMIT;
