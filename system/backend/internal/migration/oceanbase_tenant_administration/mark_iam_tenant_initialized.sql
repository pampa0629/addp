CREATE PROCEDURE system.mark_iam_tenant_initialized(
    IN target_tenant BIGINT,
    IN actor_id BIGINT,
    IN initialization_time DATETIME(6)
)
SQL SECURITY DEFINER
MODIFIES SQL DATA
BEGIN
    SAVEPOINT addp_iam_initialize_tenant;
    RELEASE SAVEPOINT addp_iam_initialize_tenant;

    CALL lock_iam_tenant_context_writer(target_tenant);
    UPDATE tenants SET initialized_at=initialization_time, initialized_by_principal_id=actor_id
    WHERE id=target_tenant AND status='active' AND initialized_at IS NULL AND initialized_by_principal_id IS NULL;
    IF ROW_COUNT()<>1 THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30002, MESSAGE_TEXT='tenant is unavailable for initialization';
    END IF;
END
