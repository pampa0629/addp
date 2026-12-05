CREATE PROCEDURE system.create_iam_user_principal(
)
SQL SECURITY DEFINER
MODIFIES SQL DATA
BEGIN
    DECLARE bootstrap_status VARCHAR(16) DEFAULT NULL;
    DECLARE CONTINUE HANDLER FOR NOT FOUND SET bootstrap_status = NULL;

    SAVEPOINT addp_iam_create_user;
    RELEASE SAVEPOINT addp_iam_create_user;

    SELECT status INTO bootstrap_status FROM iam_bootstrap_state WHERE singleton=TRUE FOR UPDATE;
    IF bootstrap_status IS NULL OR bootstrap_status<>'completed' THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30002, MESSAGE_TEXT='offline IAM bootstrap is incomplete';
    END IF;

    INSERT INTO principals (principal_type) VALUES ('user');
    SELECT LAST_INSERT_ID();
END
