CREATE PROCEDURE system.lock_iam_tenant_context_reader(
    IN target_tenant BIGINT
)
SQL SECURITY DEFINER
MODIFIES SQL DATA
BEGIN
    DECLARE candidate INT DEFAULT 1;
    DECLARE locked_slot INT DEFAULT NULL;
    DECLARE CONTINUE HANDLER FOR NOT FOUND SET locked_slot = NULL;

    SAVEPOINT addp_iam_context_lock;
    RELEASE SAVEPOINT addp_iam_context_lock;

    WHILE candidate<=32 AND locked_slot IS NULL DO
        SELECT slot INTO locked_slot FROM iam_tenant_context_slots
        WHERE tenant_id=target_tenant AND slot=candidate FOR UPDATE SKIP LOCKED;
        SET candidate=candidate+1;
    END WHILE;
    IF locked_slot IS NULL THEN
        SELECT slot INTO locked_slot FROM iam_tenant_context_slots
        WHERE tenant_id=target_tenant AND slot=1 FOR UPDATE;
    END IF;
    IF locked_slot IS NULL THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30004, MESSAGE_TEXT='tenant context not found';
    END IF;
END
