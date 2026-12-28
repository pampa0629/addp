BEGIN;

-- Console and Portal use the asset entry read boundary for tenant-scoped
-- navigation. Publish it to the built-in tenant administrator role for
-- existing and newly initialized tenants alike.
WITH inserted_bindings AS (
    INSERT INTO system.role_permissions (role_id, permission_id, source_type, created_by_principal_id)
    SELECT role.id, permission.id, 'product', NULL
    FROM system.roles AS role
    JOIN system.permissions AS permission
      ON permission.permission_key = 'asset.entry.read'
     AND permission.status = 'active'
    WHERE role.tenant_id IS NULL
      AND role.role_key = 'tenant.administrator'
      AND role.status = 'active'
    ON CONFLICT (role_id, permission_id) DO NOTHING
    RETURNING role_id
), affected_principals AS (
    SELECT DISTINCT assignment.principal_id
    FROM system.role_assignments AS assignment
    JOIN inserted_bindings AS binding ON binding.role_id = assignment.role_id
    WHERE assignment.status = 'active'
)
UPDATE system.principals AS principal
SET authorization_version = principal.authorization_version + 1,
    updated_at = now()
FROM affected_principals AS affected
WHERE principal.id = affected.principal_id;

COMMIT;
