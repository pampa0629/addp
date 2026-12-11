CREATE TRIGGER IF NOT EXISTS trg_simple_platform_administrator_insert
BEFORE INSERT ON role_assignments FOR EACH ROW
BEGIN
    DECLARE bootstrap_status VARCHAR(16) DEFAULT NULL;
    IF EXISTS (SELECT 1 FROM roles WHERE id=NEW.role_id AND role_key='platform.simple_administrator') THEN
        SELECT status INTO bootstrap_status FROM iam_bootstrap_state
         WHERE singleton=TRUE AND administrator_mode='simple' FOR UPDATE;
        IF bootstrap_status IS NULL OR bootstrap_status <> 'prepared'
           OR NEW.scope_type <> 'platform' OR NEW.source_type <> 'bootstrap' OR NEW.valid_until IS NOT NULL
           OR EXISTS (SELECT 1 FROM role_assignments WHERE role_id=NEW.role_id) THEN
            SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'simple administrator must be assigned once by simple bootstrap';
        END IF;
    END IF;
END
