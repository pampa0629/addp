CREATE PROCEDURE system.lock_iam_tenant_context_writer(
    IN target_tenant BIGINT
)
SQL SECURITY DEFINER
MODIFIES SQL DATA
BEGIN
    DECLARE candidate INT DEFAULT 1;
    DECLARE locked_slot INT;
    DECLARE EXIT HANDLER FOR NOT FOUND
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30004, MESSAGE_TEXT='tenant context not found';

    SAVEPOINT addp_iam_context_lock;
    RELEASE SAVEPOINT addp_iam_context_lock;

    WHILE candidate<=32 DO
        SELECT slot INTO locked_slot FROM iam_tenant_context_slots
        WHERE tenant_id=target_tenant AND slot=candidate FOR UPDATE;
        SET candidate=candidate+1;
    END WHILE;
END
