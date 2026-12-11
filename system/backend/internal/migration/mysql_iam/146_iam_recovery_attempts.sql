CREATE TABLE IF NOT EXISTS iam_recovery_attempts (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    secret_hash CHAR(64),
    status VARCHAR(16) NOT NULL DEFAULT 'prepared',
    prepared_at DATETIME(6) NOT NULL,
    expires_at DATETIME(6) NOT NULL,
    completed_at DATETIME(6),
    expired_at DATETIME(6),
    created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
    prepared_slot TINYINT GENERATED ALWAYS AS (CASE WHEN status='prepared' THEN 1 ELSE NULL END) STORED,
    UNIQUE KEY uq_iam_recovery_attempts_prepared (prepared_slot),
    KEY idx_iam_recovery_attempts_expiry (status, expires_at),
    CONSTRAINT ck_iam_recovery_attempt_state CHECK (
        (status='prepared' AND secret_hash IS NOT NULL AND completed_at IS NULL AND expired_at IS NULL)
        OR (status='completed' AND secret_hash IS NULL AND completed_at IS NOT NULL AND expired_at IS NULL)
        OR (status='expired' AND secret_hash IS NULL AND completed_at IS NULL AND expired_at IS NOT NULL)
    ),
    CHECK (expires_at > prepared_at),
    CHECK (completed_at IS NULL OR completed_at >= prepared_at),
    CHECK (expired_at IS NULL OR expired_at >= prepared_at)
)
