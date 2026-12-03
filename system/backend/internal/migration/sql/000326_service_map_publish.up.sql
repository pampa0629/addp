BEGIN;

UPDATE system.permissions
SET status = 'active'
WHERE permission_key = 'service.definition.publish';

INSERT INTO system.role_permissions (role_id, permission_id, source_type)
SELECT r.id, p.id, 'product'
FROM system.roles r
JOIN system.permissions p ON p.permission_key = 'service.definition.publish'
WHERE r.role_key = 'tenant.service_publisher' AND r.tenant_id IS NULL
ON CONFLICT DO NOTHING;

COMMIT;
