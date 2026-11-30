DECLARE
    existing_table NUMBER;
BEGIN
    SELECT COUNT(*) INTO existing_table FROM all_tables
    WHERE owner = SYS_CONTEXT('USERENV','CURRENT_SCHEMA')
      AND table_name = '_ADDP_TRANSFER_APPLY_POSITIONS';
    IF existing_table = 0 THEN
        EXECUTE IMMEDIATE 'CREATE TABLE "_ADDP_TRANSFER_APPLY_POSITIONS" (
            apply_identity VARCHAR2(36 CHAR) NOT NULL,
            source_identity VARCHAR2(4000 CHAR) NOT NULL,
            target_identity VARCHAR2(4000 CHAR) NOT NULL,
            partition_key VARCHAR2(255 CHAR) NOT NULL,
            position_type VARCHAR2(50 CHAR) NOT NULL,
            position_version VARCHAR2(20 CHAR) NOT NULL,
            next_offset NUMBER(19,0) NOT NULL CHECK (next_offset >= 0),
            created_at TIMESTAMP(6) DEFAULT SYSTIMESTAMP NOT NULL,
            updated_at TIMESTAMP(6) DEFAULT SYSTIMESTAMP NOT NULL,
            PRIMARY KEY (apply_identity, partition_key))';
        EXECUTE IMMEDIATE 'COMMENT ON TABLE "_ADDP_TRANSFER_APPLY_POSITIONS" IS ''ADDP transfer apply positions v1''';
    END IF;
END;
/
