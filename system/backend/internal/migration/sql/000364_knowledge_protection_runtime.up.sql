BEGIN;

-- Existing installations already have the Knowledge runtime role from 000361.
-- Add only the projection feed and acknowledgement permissions. No tenant
-- grants or new role assignments are created by this patch.
INSERT INTO system.role_permissions (role_id, permission_id, source_type)
SELECT r.id, p.id, 'product'
FROM system.roles r
JOIN system.permissions p ON p.permission_key IN (
    'security.protection_projection.read',
    'security.protection_projection.update'
)
WHERE r.role_key = 'tenant.knowledge_runtime'
  AND r.tenant_id IS NULL
  AND r.status = 'active'
  AND p.status = 'active'
ON CONFLICT (role_id, permission_id) DO NOTHING;

COMMIT;
