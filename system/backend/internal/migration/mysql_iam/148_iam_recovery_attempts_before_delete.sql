CREATE TRIGGER IF NOT EXISTS trg_iam_recovery_attempts_before_delete
BEFORE DELETE ON iam_recovery_attempts FOR EACH ROW
BEGIN
    SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'IAM recovery attempts are immutable security facts';
END
