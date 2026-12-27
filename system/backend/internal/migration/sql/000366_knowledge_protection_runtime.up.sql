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

-- The migration runner may apply this catalog change while role-permission
-- authorization triggers are unavailable during schema upgrades. Capture the
-- existing Knowledge holders and invalidate their authorization facts
-- explicitly so already-issued runtime credentials cannot retain the old
-- permission set.
CREATE TEMP TABLE knowledge_protection_affected_principals ON COMMIT DROP AS
SELECT DISTINCT assignment.principal_id
FROM system.role_assignments assignment
JOIN system.roles role ON role.id = assignment.role_id
WHERE assignment.status = 'active'
  AND role.tenant_id IS NULL
  AND role.role_key = 'tenant.knowledge_runtime'
UNION
SELECT service_principal.id
FROM system.service_principals service_principal
WHERE service_principal.name = 'addp-knowledge';

UPDATE system.principals principal
SET authorization_version = principal.authorization_version + 1,
    updated_at = now()
FROM knowledge_protection_affected_principals affected
WHERE principal.id = affected.principal_id;

COMMIT;
