CREATE TRIGGER IF NOT EXISTS execution_source_scope_update
BEFORE UPDATE ON execution_authorizations FOR EACH ROW
BEGIN
    IF NOT (NEW.source_read_scope <=> OLD.source_read_scope) THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30001, MESSAGE_TEXT='execution source boundary is immutable';
    END IF;
END
