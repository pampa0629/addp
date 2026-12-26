-- Add the optional Security consumer projection to an existing Knowledge schema.
-- The migration is also used by fresh installs after the base schema adoption.
CREATE TABLE IF NOT EXISTS knowledge_protection_checkpoint (
    tenant bigint PRIMARY KEY CHECK (tenant > 0),
    cursor text NOT NULL CHECK (length(cursor) > 0)
);

CREATE TABLE IF NOT EXISTS knowledge_protection_projection (
    tenant bigint NOT NULL CHECK (tenant > 0),
    fingerprint text NOT NULL CHECK (length(fingerprint) > 0),
    projection_id text NOT NULL,
    revision text NOT NULL,
    state text NOT NULL,
    source_snapshot_hash text NOT NULL,
    payload jsonb NOT NULL,
    expires_at timestamptz,
    PRIMARY KEY (tenant, fingerprint)
);

-- Bind every published generation to the exact protected document snapshot
-- and Security projection revision used to build its index.
CREATE TABLE IF NOT EXISTS knowledge_generation_protection (
    generation uuid PRIMARY KEY REFERENCES pdf_generation(generation) ON DELETE CASCADE,
    text_snapshot_hash text NOT NULL,
    parser_version text NOT NULL,
    normalization_profile text NOT NULL,
    projection_id text NOT NULL,
    protection_revision text NOT NULL
);
