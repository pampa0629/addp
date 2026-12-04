CREATE TABLE IF NOT EXISTS iam_principal_lock_slots (
    principal_id BIGINT NOT NULL,
    slot TINYINT NOT NULL CHECK (slot BETWEEN 1 AND 32),
    PRIMARY KEY (principal_id, slot)
)
