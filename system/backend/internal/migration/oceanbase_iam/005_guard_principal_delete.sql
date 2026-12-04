CREATE TRIGGER IF NOT EXISTS trg_principals_guard_delete
BEFORE DELETE ON principals FOR EACH ROW
BEGIN
    CALL lock_iam_principal_writer(OLD.id);
    DELETE FROM iam_principal_lock_slots WHERE principal_id = OLD.id;
END
