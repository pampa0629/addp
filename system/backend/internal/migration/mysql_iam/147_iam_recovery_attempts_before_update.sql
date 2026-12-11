CREATE TRIGGER IF NOT EXISTS trg_iam_recovery_attempts_before_update
BEFORE UPDATE ON iam_recovery_attempts FOR EACH ROW
BEGIN
    IF OLD.status <> 'prepared' OR NEW.status NOT IN ('completed','expired') OR NEW.id <> OLD.id
       OR NEW.prepared_at <> OLD.prepared_at OR NEW.expires_at <> OLD.expires_at OR NEW.created_at <> OLD.created_at THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'IAM recovery may only close its original preparation';
    END IF;
END
