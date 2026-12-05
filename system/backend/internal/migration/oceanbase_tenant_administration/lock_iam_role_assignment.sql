CREATE PROCEDURE system.lock_iam_role_assignment(
    IN target_tenant BIGINT,
    IN target_assignment BIGINT
)
SQL SECURITY DEFINER
MODIFIES SQL DATA
BEGIN
    DECLARE locked_id BIGINT;
    DECLARE EXIT HANDLER FOR NOT FOUND
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30004, MESSAGE_TEXT='tenant role assignment not found';

    SAVEPOINT addp_iam_context_lock;
    RELEASE SAVEPOINT addp_iam_context_lock;

    SELECT id INTO locked_id FROM role_assignments WHERE id=target_assignment AND tenant_id=target_tenant FOR UPDATE;
END
