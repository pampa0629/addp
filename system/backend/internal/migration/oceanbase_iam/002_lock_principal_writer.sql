CREATE PROCEDURE IF NOT EXISTS lock_iam_principal_writer(IN subject_id BIGINT)
READS SQL DATA
BEGIN
    DECLARE next_slot INT DEFAULT 1;
    DECLARE locked_slot INT;
    DECLARE EXIT HANDLER FOR NOT FOUND
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'incomplete IAM principal row locks';

    WHILE next_slot <= 32 DO
        SELECT slot INTO locked_slot FROM iam_principal_lock_slots
        WHERE principal_id = subject_id AND slot = next_slot FOR UPDATE;
        SET next_slot = next_slot + 1;
    END WHILE;
END
