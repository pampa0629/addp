CREATE TABLE IF NOT EXISTS _addp_transfer_apply_positions (
    apply_identity CHAR(36) NOT NULL,
    source_identity TEXT NOT NULL,
    target_identity TEXT NOT NULL,
    partition_key VARCHAR(255) NOT NULL,
    position_type VARCHAR(50) NOT NULL,
    position_version VARCHAR(20) NOT NULL,
    next_offset BIGINT UNSIGNED NOT NULL,
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
    PRIMARY KEY (apply_identity, partition_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
