CREATE TRIGGER IF NOT EXISTS trg_principals_guard_version
BEFORE UPDATE ON principals FOR EACH ROW
BEGIN
    IF OLD.authorization_version <> NEW.authorization_version OR OLD.status <> NEW.status THEN
        CALL lock_iam_principal_writer(OLD.id);
    END IF;
END
