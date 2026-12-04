CREATE PROCEDURE IF NOT EXISTS lock_iam_tenant_administration(IN target_tenant BIGINT)
READS SQL DATA
BEGIN
    DECLARE locked_generation BIGINT DEFAULT NULL;
    DECLARE snapshot_generation BIGINT DEFAULT NULL;
    DECLARE CONTINUE HANDLER FOR NOT FOUND SET snapshot_generation = NULL;

    SELECT generation INTO locked_generation FROM iam_tenant_administration_guard WHERE tenant_id=target_tenant FOR UPDATE;
    SELECT generation INTO snapshot_generation FROM iam_tenant_administration_guard WHERE tenant_id=target_tenant;
    IF locked_generation IS NULL OR NOT (snapshot_generation <=> locked_generation) THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30002, MESSAGE_TEXT='tenant administration facts changed';
    END IF;
END
