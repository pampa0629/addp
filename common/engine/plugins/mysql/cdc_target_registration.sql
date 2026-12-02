CREATE TABLE IF NOT EXISTS _addp_transfer_cdc_approvals (
    apply_identity CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    tenant_id BIGINT UNSIGNED NOT NULL,
    task_id BIGINT UNSIGNED NOT NULL,
    engine_id BIGINT UNSIGNED NOT NULL,
    target_name VARBINARY(256) NOT NULL,
    server_uuid CHAR(36) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    engine_version BIGINT NOT NULL,
    definition_hash CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL,
    revision BIGINT UNSIGNED NOT NULL,
    expires_at DATETIME(6) NOT NULL,
    innodb_table_id BIGINT UNSIGNED NULL,
    innodb_name VARBINARY(1024) NULL,
    PRIMARY KEY (apply_identity)
) ENGINE=InnoDB
