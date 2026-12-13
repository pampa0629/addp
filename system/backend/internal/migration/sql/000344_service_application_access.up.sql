ALTER TABLE system.api_consumer_service_grants
    DROP CONSTRAINT api_consumer_service_grants_service_type_check,
    ADD CONSTRAINT api_consumer_service_grants_service_type_check CHECK (service_type IN ('query', 'map'));

INSERT INTO system.permissions (
    permission_key, owner_module, action, risk_level, allowed_scope_types,
    tenant_customizable, delegable, status, name_i18n_key, description_i18n_key
)
VALUES
    ('service.application_access.update', 'service', 'update', 'high', ARRAY['tenant']::text[], true, false,
     'active', 'permissions.service.application_access.update.name', 'permissions.service.application_access.update.description'),
    ('system.service_application_access.execute', 'system', 'execute', 'high', ARRAY['tenant']::text[], false, false,
     'active', 'permissions.system.service_application_access.execute.name', 'permissions.system.service_application_access.execute.description');

INSERT INTO system.role_permissions (role_id, permission_id, source_type)
SELECT role.id, permission.id, 'product'
FROM (VALUES
    ('tenant.service_publisher', 'service.application_access.update'),
    ('tenant.service_runtime', 'system.service_application_access.execute')
) AS binding(role_key, permission_key)
JOIN system.roles role ON role.role_key = binding.role_key AND role.tenant_id IS NULL
JOIN system.permissions permission ON permission.permission_key = binding.permission_key;
