CREATE TABLE IF NOT EXISTS module_log_sources (
    instance_id VARCHAR(100) PRIMARY KEY,
    module_name VARCHAR(100) NOT NULL,
    role VARCHAR(30) NOT NULL CHECK (role IN ('backend','worker','scheduler','ingress')),
    host_node_name VARCHAR(100) NOT NULL,
    capture_started_at DATETIME(6) NOT NULL,
    observed_at DATETIME(6) NOT NULL,
    expires_at DATETIME(6) NOT NULL,
    CHECK (observed_at >= capture_started_at AND expires_at > observed_at),
    INDEX (expires_at),
    INDEX (capture_started_at DESC, instance_id DESC)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin
