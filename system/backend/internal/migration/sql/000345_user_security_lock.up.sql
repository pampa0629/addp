ALTER TABLE system.principals
    ADD COLUMN security_locked boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT security_lock_user_only CHECK (NOT security_locked OR principal_type = 'user');

INSERT INTO system.permissions (
    permission_key, owner_module, action, risk_level, allowed_scope_types,
    tenant_customizable, delegable, status, name_i18n_key, description_i18n_key
) VALUES
    ('iam.user_security_lock.create', 'system', 'create', 'high', ARRAY['platform']::text[], false, false,
     'active', 'permissions.iam.user_security_lock.create.name', 'permissions.iam.user_security_lock.create.description'),
    ('iam.user_security_lock.release', 'system', 'release', 'high', ARRAY['platform']::text[], false, false,
     'active', 'permissions.iam.user_security_lock.release.name', 'permissions.iam.user_security_lock.release.description');

INSERT INTO system.role_permissions (role_id, permission_id, source_type)
SELECT r.id, p.id, 'product'
FROM system.roles r JOIN system.permissions p
    ON p.permission_key IN ('iam.user_security_lock.create', 'iam.user_security_lock.release')
WHERE r.role_key = 'platform.security_administrator' AND r.role_type = 'platform_builtin'
  AND r.tenant_id IS NULL AND r.status = 'active';
