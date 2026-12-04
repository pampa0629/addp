CREATE PROCEDURE system.revoke_tenant_role_assignment(
    IN assignment_id BIGINT,
    IN actor_id BIGINT,
    IN reason TEXT,
    IN revoked_at_value DATETIME(6)
)
SQL SECURITY DEFINER
MODIFIES SQL DATA
BEGIN
    DECLARE target_tenant BIGINT DEFAULT NULL;
    DECLARE target_status VARCHAR(16);
    DECLARE target_valid_from DATETIME(6);
    DECLARE target_valid_until DATETIME(6);
    DECLARE locked_generation BIGINT DEFAULT NULL;
    DECLARE snapshot_generation BIGINT DEFAULT NULL;
    DECLARE administrator BIGINT DEFAULT NULL;
    DECLARE CONTINUE HANDLER FOR NOT FOUND SET administrator = NULL;

    SAVEPOINT addp_iam_tenant_revoke_entry;
    RELEASE SAVEPOINT addp_iam_tenant_revoke_entry;

    SELECT tenant_id INTO target_tenant FROM role_assignments
    WHERE id=assignment_id AND scope_type='tenant';
    IF target_tenant IS NULL THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30002, MESSAGE_TEXT='tenant role assignment changed';
    END IF;

    SELECT generation INTO locked_generation FROM iam_tenant_administration_guard WHERE tenant_id=target_tenant FOR UPDATE;
    SELECT generation INTO snapshot_generation FROM iam_tenant_administration_guard WHERE tenant_id=target_tenant;
    IF locked_generation IS NULL OR NOT (snapshot_generation <=> locked_generation) THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30002, MESSAGE_TEXT='tenant administration facts changed';
    END IF;

    SELECT status,valid_from,valid_until INTO target_status,target_valid_from,target_valid_until
    FROM role_assignments WHERE id=assignment_id AND scope_type='tenant' AND tenant_id=target_tenant FOR UPDATE;
    IF target_status IS NULL OR target_status <> 'active' THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30002, MESSAGE_TEXT='tenant role assignment changed';
    END IF;
    IF target_valid_until IS NOT NULL AND target_valid_until<=CURRENT_TIMESTAMP(6) THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30003, MESSAGE_TEXT='expired role assignment is read-only';
    END IF;

    IF target_valid_until IS NULL AND target_valid_from<=CURRENT_TIMESTAMP(6) THEN
        SELECT t.id INTO administrator
        FROM tenants t WHERE t.id=target_tenant AND
            (t.initialized_at IS NULL OR t.status='closed' OR EXISTS (
                SELECT 1 FROM role_assignments a
                JOIN roles r ON r.id=a.role_id
                JOIN principals p ON p.id=a.principal_id
                JOIN tenant_memberships m ON m.principal_id=a.principal_id AND m.tenant_id=a.tenant_id
                WHERE a.id<>assignment_id AND a.tenant_id=t.id AND a.scope_type='tenant' AND a.status='active'
                    AND a.valid_until IS NULL AND a.valid_from<=CURRENT_TIMESTAMP(6)
                    AND r.tenant_id IS NULL AND r.role_key='tenant.administrator' AND r.status='active'
                    AND p.status='active' AND m.status='active' AND m.expires_at IS NULL
            ));
        IF administrator IS NULL THEN
            SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30001, MESSAGE_TEXT='tenant must retain an effective tenant administrator';
        END IF;
    END IF;

    UPDATE role_assignments
    SET status='revoked', revoked_by_principal_id=actor_id, revoked_at=revoked_at_value, revoked_reason=reason
    WHERE id=assignment_id AND tenant_id=target_tenant AND status='active';
    UPDATE iam_tenant_administration_guard SET generation=generation+1 WHERE tenant_id=target_tenant;
END
