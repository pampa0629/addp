CREATE TABLE IF NOT EXISTS module_log_source_boots (
    boot_id VARCHAR(100) PRIMARY KEY,
    expires_at DATETIME(6) NOT NULL,
    INDEX (expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin
