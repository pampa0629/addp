CREATE PROCEDURE system.protect_tenant_administrator(
    IN target_tenant BIGINT,
    IN excluded_assignment BIGINT,
    IN excluded_principal BIGINT,
    IN check_alternate BIGINT
)
SQL SECURITY DEFINER
READS SQL DATA
BEGIN
    CALL lock_iam_tenant_administration(target_tenant);

    IF check_alternate AND EXISTS (
        SELECT 1 FROM tenants t WHERE t.id=target_tenant AND t.initialized_at IS NOT NULL AND t.status<>'closed'
        AND NOT EXISTS (
            SELECT 1 FROM role_assignments a
            JOIN roles r ON r.id=a.role_id
            JOIN principals p ON p.id=a.principal_id
            JOIN tenant_memberships m ON m.principal_id=a.principal_id AND m.tenant_id=a.tenant_id
            WHERE a.tenant_id=t.id AND a.scope_type='tenant' AND a.status='active'
                AND (excluded_assignment IS NULL OR a.id<>excluded_assignment)
                AND (excluded_principal IS NULL OR a.principal_id<>excluded_principal)
                AND a.valid_until IS NULL AND a.valid_from<=CURRENT_TIMESTAMP(6)
                AND r.tenant_id IS NULL AND r.role_key='tenant.administrator' AND r.status='active'
                AND p.status='active' AND m.status='active' AND m.expires_at IS NULL
        )
    ) THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30001, MESSAGE_TEXT='tenant must retain an effective tenant administrator';
    END IF;
END
