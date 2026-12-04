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
    DECLARE target_principal BIGINT DEFAULT NULL;
    DECLARE target_status VARCHAR(16);
    DECLARE target_valid_from DATETIME(6);
    DECLARE target_valid_until DATETIME(6);
    DECLARE CONTINUE HANDLER FOR NOT FOUND SET target_status = NULL;

    SAVEPOINT addp_iam_tenant_revoke_entry;
    RELEASE SAVEPOINT addp_iam_tenant_revoke_entry;

    SELECT tenant_id,principal_id INTO target_tenant,target_principal FROM role_assignments
    WHERE id=assignment_id AND scope_type='tenant';
    IF target_tenant IS NULL THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30002, MESSAGE_TEXT='tenant role assignment changed';
    END IF;

    CALL lock_iam_principal_writer(target_principal);
    SELECT status,valid_from,valid_until INTO target_status,target_valid_from,target_valid_until
    FROM role_assignments WHERE id=assignment_id AND scope_type='tenant' AND tenant_id=target_tenant FOR UPDATE;
    IF target_status IS NULL OR target_status <> 'active' THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30002, MESSAGE_TEXT='tenant role assignment changed';
    END IF;
    IF target_valid_until IS NOT NULL AND target_valid_until<=CURRENT_TIMESTAMP(6) THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30003, MESSAGE_TEXT='expired role assignment is read-only';
    END IF;

    CALL protect_tenant_administrator(target_tenant, assignment_id, NULL,
        target_valid_until IS NULL AND target_valid_from<=CURRENT_TIMESTAMP(6));

    UPDATE role_assignments
    SET status='revoked', revoked_by_principal_id=actor_id, revoked_at=revoked_at_value, revoked_reason=reason
    WHERE id=assignment_id AND tenant_id=target_tenant AND status='active';
    UPDATE iam_tenant_administration_guard SET generation=generation+1 WHERE tenant_id=target_tenant;
END
