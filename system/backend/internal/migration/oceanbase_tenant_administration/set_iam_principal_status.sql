CREATE PROCEDURE system.set_iam_principal_status(
    IN target_principal BIGINT,
    IN expected_status VARCHAR(16),
    IN new_status VARCHAR(16),
    IN new_deactivated_at DATETIME(6)
)
SQL SECURITY DEFINER
MODIFIES SQL DATA
BEGIN
    DECLARE old_status VARCHAR(16) DEFAULT NULL;
    DECLARE affected_tenant BIGINT;
    DECLARE operation_time DATETIME(6);
    DECLARE finished BIGINT DEFAULT 0;
    DECLARE affected_tenants CURSOR FOR
        SELECT DISTINCT a.tenant_id FROM role_assignments a
        WHERE a.principal_id=target_principal AND a.scope_type='tenant' AND a.status='active'
          AND a.valid_until IS NULL AND a.valid_from<=operation_time
        ORDER BY a.tenant_id;
    DECLARE CONTINUE HANDLER FOR NOT FOUND SET finished = 1;

    SAVEPOINT addp_iam_principal_entry;
    RELEASE SAVEPOINT addp_iam_principal_entry;

    IF NOT EXISTS (SELECT 1 FROM principals WHERE id=target_principal) THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30004, MESSAGE_TEXT='principal not found';
    END IF;
    CALL lock_iam_principal_writer(target_principal);
    SELECT status INTO old_status FROM principals WHERE id=target_principal FOR UPDATE;
    IF old_status IS NULL THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30004, MESSAGE_TEXT='principal not found';
    END IF;
    IF old_status = new_status OR (expected_status IS NOT NULL AND old_status<>expected_status) THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30002, MESSAGE_TEXT='principal status changed';
    END IF;

    SET operation_time = CURRENT_TIMESTAMP(6);
    OPEN affected_tenants;
    tenant_checks: LOOP
        FETCH affected_tenants INTO affected_tenant;
        IF finished THEN LEAVE tenant_checks; END IF;
        CALL protect_tenant_administrator(affected_tenant, NULL, target_principal,
            old_status='active' AND new_status<>'active');
    END LOOP;
    CLOSE affected_tenants;

    UPDATE principals SET status=new_status, deactivated_at=new_deactivated_at,
        authorization_version=authorization_version+1 WHERE id=target_principal;
    UPDATE iam_tenant_administration_guard SET generation=generation+1 WHERE tenant_id IN (
        SELECT a.tenant_id FROM role_assignments a
        WHERE a.principal_id=target_principal AND a.scope_type='tenant' AND a.status='active'
          AND a.valid_until IS NULL AND a.valid_from<=operation_time
    );
END
