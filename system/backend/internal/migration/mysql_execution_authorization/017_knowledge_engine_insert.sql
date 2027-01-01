CREATE TRIGGER IF NOT EXISTS execution_knowledge_engine_insert
BEFORE INSERT ON execution_authorization_engine_accesses FOR EACH ROW
BEGIN
    IF EXISTS (SELECT 1 FROM execution_authorizations a WHERE a.id=NEW.authorization_id AND a.audience='knowledge'
        AND (NEW.effects<>JSON_ARRAY('read') OR NOT EXISTS (
            SELECT 1 FROM JSON_TABLE(a.source_read_scope,'$.knowledge_batch.entries[*]'
              COLUMNS(engine_id BIGINT PATH '$.engine_id' ERROR ON ERROR)) d WHERE d.engine_id=NEW.engine_id))
        FOR SHARE)
    THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30001, MESSAGE_TEXT='unexpected Knowledge source or effect';
    END IF;
END
