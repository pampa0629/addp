CREATE PROCEDURE system.set_tenant_membership_lifecycle(
    IN membership_id BIGINT,
    IN expected_status VARCHAR(16),
    IN new_status VARCHAR(16),
    IN new_ended_at DATETIME(6),
    IN new_expires_at DATETIME(6)
)
SQL SECURITY DEFINER
MODIFIES SQL DATA
BEGIN
    DECLARE target_tenant BIGINT DEFAULT NULL;
    DECLARE target_principal BIGINT DEFAULT NULL;
    DECLARE old_status VARCHAR(16) DEFAULT NULL;
    DECLARE old_expires_at DATETIME(6);
    DECLARE CONTINUE HANDLER FOR NOT FOUND SET old_status = NULL;

    SAVEPOINT addp_iam_membership_entry;
    RELEASE SAVEPOINT addp_iam_membership_entry;

    SELECT principal_id INTO target_principal FROM tenant_memberships WHERE id=membership_id;
    IF target_principal IS NULL THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30004, MESSAGE_TEXT='tenant membership not found';
    END IF;
    CALL lock_iam_principal_writer(target_principal);
    SELECT tenant_id,status,expires_at INTO target_tenant,old_status,old_expires_at
    FROM tenant_memberships WHERE id=membership_id FOR UPDATE;
    IF old_status IS NULL THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30004, MESSAGE_TEXT='tenant membership not found';
    END IF;

    IF expected_status IS NOT NULL AND old_status<>expected_status THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30002, MESSAGE_TEXT='tenant membership status changed';
    END IF;

    CALL protect_tenant_administrator(target_tenant, NULL, target_principal,
        old_status='active' AND old_expires_at IS NULL AND (new_status<>'active' OR new_expires_at IS NOT NULL));
    UPDATE tenant_memberships SET status=new_status, ended_at=new_ended_at, expires_at=new_expires_at WHERE id=membership_id;
    UPDATE iam_tenant_administration_guard SET generation=generation+1 WHERE tenant_id=target_tenant;
END
