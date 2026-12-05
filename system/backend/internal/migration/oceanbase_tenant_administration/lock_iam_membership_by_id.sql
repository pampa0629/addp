CREATE PROCEDURE system.lock_iam_membership_by_id(
    IN target_membership BIGINT
)
SQL SECURITY DEFINER
MODIFIES SQL DATA
BEGIN
    DECLARE locked_id BIGINT;
    DECLARE EXIT HANDLER FOR NOT FOUND
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30004, MESSAGE_TEXT='tenant membership not found';

    SAVEPOINT addp_iam_context_lock;
    RELEASE SAVEPOINT addp_iam_context_lock;

    SELECT id INTO locked_id FROM tenant_memberships WHERE id=target_membership FOR UPDATE;
END
