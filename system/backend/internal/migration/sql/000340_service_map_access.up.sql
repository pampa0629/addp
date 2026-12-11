INSERT INTO system.permissions (
    permission_key, owner_module, action, risk_level, allowed_scope_types,
    tenant_customizable, delegable, status, name_i18n_key, description_i18n_key
)
VALUES
    ('service.map_access.update', 'service', 'update', 'high', ARRAY['tenant']::text[], true, false,
     'active', 'permissions.service.map_access.update.name', 'permissions.service.map_access.update.description'),
    ('system.service_map_access.execute', 'system', 'execute', 'low', ARRAY['tenant']::text[], false, false,
     'active', 'permissions.system.service_map_access.execute.name', 'permissions.system.service_map_access.execute.description');

INSERT INTO system.role_permissions (role_id, permission_id, source_type)
SELECT role.id, permission.id, 'product'
FROM (VALUES
    ('tenant.service_publisher', 'service.map_access.update'),
    ('tenant.service_runtime', 'system.service_map_access.execute')
) AS binding(role_key, permission_key)
JOIN system.roles role ON role.role_key = binding.role_key AND role.tenant_id IS NULL
JOIN system.permissions permission ON permission.permission_key = binding.permission_key;
