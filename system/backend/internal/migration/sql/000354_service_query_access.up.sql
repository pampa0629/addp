INSERT INTO system.permissions (permission_key, owner_module, action, risk_level, allowed_scope_types, tenant_customizable, delegable, status, name_i18n_key, description_i18n_key)
VALUES ('service.query_access.update', 'service', 'update', 'high', ARRAY['tenant']::text[], true, false, 'active', 'permissions.service.query_access.update.name', 'permissions.service.query_access.update.description')
ON CONFLICT (permission_key) DO UPDATE SET status = EXCLUDED.status;
INSERT INTO system.role_permissions (role_id, permission_id, source_type)
SELECT role.id, permission.id, 'product'
FROM (VALUES ('tenant.service_publisher', 'service.query_access.update')) AS binding(role_key, permission_key)
JOIN system.roles role ON role.role_key = binding.role_key AND role.tenant_id IS NULL
JOIN system.permissions permission ON permission.permission_key = binding.permission_key
ON CONFLICT DO NOTHING;
