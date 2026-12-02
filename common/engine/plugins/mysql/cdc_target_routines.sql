-- Install with the native mysql client in the approved business database.
-- The locked DEFINER and its scoped grants are provisioned by the target DBA.
DELIMITER //
CREATE DEFINER='addp_cdc_owner'@'localhost' PROCEDURE IF NOT EXISTS _addp_transfer_cdc_check(
    IN identity_key CHAR(36), IN exact_table VARCHAR(64) CHARACTER SET utf8mb4
)
SQL SECURITY DEFINER READS SQL DATA
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM _addp_transfer_cdc_approvals a
        JOIN information_schema.innodb_tables t
          ON t.table_id=a.innodb_table_id AND BINARY t.name=a.innodb_name
        WHERE a.apply_identity=identity_key AND a.target_name=BINARY exact_table
          AND a.server_uuid=@@server_uuid AND a.expires_at>UTC_TIMESTAMP(6)
    ) THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='CDC target ownership or approval cannot be verified';
    END IF;
END//

-- Only the DEFINER calls this routine, while holding the staging lock. Let
-- MySQL encode its own identifiers (including Unicode and reserved filenames).
CREATE DEFINER='addp_cdc_owner'@'localhost' PROCEDURE IF NOT EXISTS _addp_transfer_cdc_filename(
    IN stage_name VARCHAR(64), IN object_id BIGINT UNSIGNED,
    IN logical_name VARCHAR(64) CHARACTER SET utf8mb4, OUT encoded VARBINARY(512)
)
SQL SECURITY DEFINER
BEGIN
    DECLARE stage_ref, alias_ref TEXT;
    SET stage_ref=CONCAT('`addp_transfer_cdc_stage`.`',REPLACE(stage_name,'`','``'),'`');
    SET alias_ref=CONCAT('`addp_transfer_cdc_stage`.`',REPLACE(logical_name,'`','``'),'`');
    IF BINARY stage_ref <> BINARY alias_ref THEN
        SET @cdc_ddl=CONCAT('RENAME TABLE ',stage_ref,' TO ',alias_ref);
        PREPARE cdc_stmt FROM @cdc_ddl; EXECUTE cdc_stmt; DEALLOCATE PREPARE cdc_stmt;
    END IF;
    SELECT SUBSTRING_INDEX(name,'/',-1) INTO encoded FROM information_schema.innodb_tables
        WHERE table_id=object_id AND BINARY SUBSTRING_INDEX(name,'/',1)='addp_transfer_cdc_stage';
    IF encoded IS NULL THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='Cannot identify private CDC staging table'; END IF;
    IF BINARY stage_ref <> BINARY alias_ref THEN
        SET @cdc_ddl=CONCAT('RENAME TABLE ',alias_ref,' TO ',stage_ref);
        PREPARE cdc_stmt FROM @cdc_ddl; EXECUTE cdc_stmt; DEALLOCATE PREPARE cdc_stmt;
    END IF;
END//

CREATE DEFINER='addp_cdc_owner'@'localhost' PROCEDURE IF NOT EXISTS _addp_transfer_cdc_prepare(
    IN identity_key CHAR(36), IN exact_table VARCHAR(64) CHARACTER SET utf8mb4,
    IN fields_json JSON, IN keys_json JSON, IN spatial_index JSON, IN require_absent BOOLEAN
)
SQL SECURITY DEFINER
prepare_target: BEGIN
    DECLARE object_id BIGINT UNSIGNED;
    DECLARE native_name VARBINARY(1024);
    DECLARE native_db,native_table VARBINARY(512);
    DECLARE stage_name VARCHAR(64);
    DECLARE stage_ref, target_ref, definitions, column_name_value, native_type, key_list TEXT;
    DECLARE i INT DEFAULT 0;
    DECLARE held INT DEFAULT 0;
    DECLARE EXIT HANDLER FOR SQLEXCEPTION
    BEGIN
        IF held=1 THEN DO RELEASE_LOCK('addp_transfer_cdc_stage.prepare'); END IF;
        RESIGNAL;
    END;
    IF DATABASE()='addp_transfer_cdc_stage' OR LOWER(exact_table) IN ('_addp_transfer_apply_positions','_addp_transfer_cdc_approvals')
       OR NOT IS_UUID(identity_key) THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='Invalid CDC target';
    END IF;
    -- Serialize the short DDL sequence in the private staging namespace.
    SET held=GET_LOCK('addp_transfer_cdc_stage.prepare',10);
    IF NOT (held <=> 1) THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='CDC staging namespace busy'; END IF;
    IF NOT EXISTS (SELECT 1 FROM _addp_transfer_cdc_approvals WHERE apply_identity=identity_key
        AND target_name=BINARY exact_table AND server_uuid=@@server_uuid AND expires_at>UTC_TIMESTAMP(6)) THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='Active CDC target registration required';
    END IF;
    SELECT innodb_table_id,innodb_name INTO object_id,native_name FROM _addp_transfer_cdc_approvals WHERE apply_identity=identity_key;
    SET stage_name=CONCAT('t_',REPLACE(identity_key,'-',''));
    SET stage_ref=CONCAT('`addp_transfer_cdc_stage`.`',stage_name,'`');
    SET target_ref=CONCAT('`',REPLACE(DATABASE(),'`','``'),'`.`',REPLACE(exact_table,'`','``'),'`');
    IF native_name IS NOT NULL AND EXISTS (SELECT 1 FROM information_schema.innodb_tables
            WHERE table_id=object_id AND BINARY name=native_name) THEN
        IF require_absent THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='CDC target already exists'; END IF;
        DO RELEASE_LOCK('addp_transfer_cdc_stage.prepare');
        LEAVE prepare_target;
    END IF;
    IF object_id IS NULL THEN
        IF JSON_TYPE(fields_json)<>'ARRAY' OR JSON_LENGTH(fields_json)=0 OR JSON_TYPE(keys_json)<>'ARRAY' OR JSON_LENGTH(keys_json)=0
           OR fields_json IS NULL OR keys_json IS NULL THEN
            SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='Invalid CDC table definition';
        END IF;
        SET definitions='';
        WHILE i<JSON_LENGTH(fields_json) DO
            SET column_name_value=JSON_UNQUOTE(JSON_EXTRACT(fields_json,CONCAT('$[',i,'].name')));
            SET native_type=JSON_UNQUOTE(JSON_EXTRACT(fields_json,CONCAT('$[',i,'].type')));
            IF column_name_value IS NULL OR CHAR_LENGTH(column_name_value) NOT BETWEEN 1 AND 64 OR native_type IS NULL
               OR REGEXP_LIKE(native_type,'[^A-Z0-9(), ]','c')
               OR NOT REGEXP_LIKE(native_type,'^(TEXT|LONGTEXT|BLOB|LONGBLOB|JSON|DATE|BOOL|BOOLEAN|INT|SMALLINT|BIGINT|FLOAT|DOUBLE|TINYINT([(][0-9]+[)])?|(TIME|DATETIME)([(][0-6][)])?|(VARCHAR|CHAR|BINARY|VARBINARY)[(][0-9]+[)]|(DECIMAL|NUMERIC)[(][0-9]+(,[0-9]+)?[)]|(GEOMETRY|POINT|LINESTRING|POLYGON|MULTIPOINT|MULTILINESTRING|MULTIPOLYGON|GEOMETRYCOLLECTION)( SRID [0-9]+)?)$','c') THEN
                SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='Unsupported CDC column definition';
            END IF;
            SET definitions=CONCAT(definitions,IF(i=0,'',','),'`',REPLACE(column_name_value,'`','``'),'` ',native_type,
                IF(JSON_EXTRACT(fields_json,CONCAT('$[',i,'].nullable'))=true,' NULL',' NOT NULL'));
            SET i=i+1;
        END WHILE;
        SET i=0,key_list='';
        WHILE i<JSON_LENGTH(keys_json) DO
            SET column_name_value=JSON_UNQUOTE(JSON_EXTRACT(keys_json,CONCAT('$[',i,']')));
            SET key_list=CONCAT(key_list,IF(i=0,'',','),'`',REPLACE(column_name_value,'`','``'),'`');
            SET i=i+1;
        END WHILE;
        SET definitions=CONCAT(definitions,', PRIMARY KEY (',key_list,')');
        IF JSON_TYPE(spatial_index)='OBJECT' THEN
            SET definitions=CONCAT(definitions,', SPATIAL INDEX `',REPLACE(JSON_UNQUOTE(JSON_EXTRACT(spatial_index,'$.name')),'`','``'),
                '` (`',REPLACE(JSON_UNQUOTE(JSON_EXTRACT(spatial_index,'$.column')),'`','``'),'`)');
        END IF;
        SET @cdc_ddl=CONCAT('CREATE TABLE ',stage_ref,' (',definitions,') ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci');
        PREPARE cdc_stmt FROM @cdc_ddl; EXECUTE cdc_stmt; DEALLOCATE PREPARE cdc_stmt;
        SELECT table_id INTO object_id FROM information_schema.innodb_tables WHERE BINARY name=CONCAT('addp_transfer_cdc_stage/',stage_name);
        IF object_id IS NULL THEN SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='Cannot identify newly created CDC table'; END IF;
        UPDATE _addp_transfer_cdc_approvals SET innodb_table_id=object_id WHERE apply_identity=identity_key;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM information_schema.innodb_tables WHERE table_id=object_id AND BINARY name=CONCAT('addp_transfer_cdc_stage/',stage_name)) THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='Previously created CDC table is missing or replaced';
    END IF;
    IF native_name IS NULL THEN
        CALL _addp_transfer_cdc_filename(stage_name,object_id,DATABASE(),native_db);
        CALL _addp_transfer_cdc_filename(stage_name,object_id,exact_table,native_table);
        SET native_name=CONCAT(native_db,'/',native_table);
        UPDATE _addp_transfer_cdc_approvals SET innodb_name=native_name WHERE apply_identity=identity_key;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM _addp_transfer_cdc_approvals WHERE apply_identity=identity_key AND expires_at>UTC_TIMESTAMP(6)) THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='CDC target approval expired';
    END IF;
    SET @cdc_ddl=CONCAT('RENAME TABLE ',stage_ref,' TO ',target_ref);
    PREPARE cdc_stmt FROM @cdc_ddl; EXECUTE cdc_stmt; DEALLOCATE PREPARE cdc_stmt;
    CALL _addp_transfer_cdc_check(identity_key,exact_table);
    DO RELEASE_LOCK('addp_transfer_cdc_stage.prepare');
END//
DELIMITER ;
