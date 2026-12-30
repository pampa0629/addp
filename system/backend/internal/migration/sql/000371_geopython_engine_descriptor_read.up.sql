BEGIN;

INSERT INTO system.role_permissions (role_id, permission_id, source_type)
SELECT role.id, permission.id, 'product'
FROM system.roles role
JOIN system.permissions permission
  ON permission.permission_key = 'system.engine_descriptor.read'
 AND permission.status = 'active'
LEFT JOIN system.role_permissions existing
  ON existing.role_id = role.id
 AND existing.permission_id = permission.id
WHERE role.tenant_id IS NULL
  AND role.role_key = 'tenant.geopython_runtime'
  AND role.status = 'active'
  AND existing.role_id IS NULL;

COMMIT;
