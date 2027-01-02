-- Approval is scoped to one publication. Never reuse a withdrawn publication ID.
CREATE TABLE system.knowledge_git_sources (
    revision uuid PRIMARY KEY CHECK (revision <> '00000000-0000-0000-0000-000000000000'),
    tenant_id bigint NOT NULL CHECK (tenant_id > 0),
    library_id bigint NOT NULL CHECK (library_id > 0),
    initial_generation uuid NOT NULL CHECK (initial_generation <> '00000000-0000-0000-0000-000000000000'),
    engine_id bigint NOT NULL CHECK (engine_id > 0),
    connection_version bigint NOT NULL CHECK (connection_version > 0),
    item_id bigint NOT NULL CHECK (item_id > 0),
    item_fingerprint text NOT NULL CHECK (item_fingerprint ~ '^[0-9a-f]{64}$'),
    boundary_hash text NOT NULL CHECK (boundary_hash ~ '^[0-9a-f]{64}$'),
    source_format text NOT NULL CHECK (source_format IN ('markdown','text','pdf')),
    issuer_id bigint NOT NULL CHECK (issuer_id > 0),
    issuer_membership_id bigint NOT NULL CHECK (issuer_membership_id > 0),
    issued_at timestamptz NOT NULL,
    reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 2000),
    expires_at timestamptz CHECK (expires_at > issued_at),
    revoked_at timestamptz,
    revoked_by bigint,
    revoke_reason text,
    CHECK ((revoked_at IS NULL AND revoked_by IS NULL AND revoke_reason IS NULL)
        OR (revoked_at IS NOT NULL AND revoked_by IS NOT NULL AND revoked_by > 0
            AND revoke_reason IS NOT NULL AND length(btrim(revoke_reason)) BETWEEN 1 AND 2000
            AND revoked_at >= issued_at AND (expires_at IS NULL OR revoked_at < expires_at)))
);
CREATE INDEX knowledge_git_sources_by_item
    ON system.knowledge_git_sources (tenant_id, engine_id, item_id, issued_at DESC);
