CREATE TABLE IF NOT EXISTS module_log_source_nodes (
    node VARCHAR(100) PRIMARY KEY,
    boot_id VARCHAR(100) NOT NULL,
    sequence BIGINT NOT NULL,
    sampled_at DATETIME(6) NOT NULL,
    received_at DATETIME(6) NOT NULL,
    complete BOOLEAN NOT NULL CHECK (complete IN (0,1)),
    payload_hash VARCHAR(64) NOT NULL,
    scan_issues JSON CHECK (scan_issues IS NULL OR JSON_TYPE(scan_issues) = 'ARRAY')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin
