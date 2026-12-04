CREATE TABLE IF NOT EXISTS iam_tenant_administration_guard (
    tenant_id BIGINT NOT NULL PRIMARY KEY,
    generation BIGINT NOT NULL CHECK (generation > 0)
)
