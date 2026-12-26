-- Run this installation as the owner in one transaction, in an empty private schema.
CREATE TABLE library (
    tenant bigint NOT NULL CHECK (tenant > 0),
    id bigint GENERATED ALWAYS AS IDENTITY,
    name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 120),
    owner_membership bigint NOT NULL CHECK (owner_membership > 0),
    PRIMARY KEY (tenant,id)
);
CREATE TABLE library_member (
    tenant bigint NOT NULL, library bigint NOT NULL,
    membership bigint NOT NULL CHECK (membership > 0),
    role text NOT NULL DEFAULT 'viewer' CHECK (role IN ('viewer', 'editor')),
    PRIMARY KEY (tenant,library,membership),
    FOREIGN KEY (tenant,library) REFERENCES library(tenant,id)
);
CREATE TABLE library_join_request (
    tenant bigint NOT NULL,
    library bigint NOT NULL,
    membership bigint NOT NULL CHECK (membership > 0),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    requested_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz,
    PRIMARY KEY (tenant, library, membership),
    FOREIGN KEY (tenant, library) REFERENCES library(tenant,id)
);
CREATE TABLE library_directory (
    tenant bigint NOT NULL,
    library bigint NOT NULL,
    id bigint GENERATED ALWAYS AS IDENTITY,
    parent bigint,
    name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 120),
    PRIMARY KEY (tenant, library, id),
    FOREIGN KEY (tenant, library) REFERENCES library(tenant,id),
    FOREIGN KEY (tenant, library, parent) REFERENCES library_directory(tenant, library, id),
    CHECK (parent IS NULL OR parent <> id),
    UNIQUE (tenant, library, parent, name)
);
CREATE TABLE pdf_generation (
    tenant bigint NOT NULL, library bigint NOT NULL, engine bigint NOT NULL, item bigint NOT NULL,
    FOREIGN KEY (tenant,library) REFERENCES library(tenant,id),
    generation uuid PRIMARY KEY, digest text NOT NULL,
    state text NOT NULL CHECK (state IN ('building', 'active', 'failed', 'retired')),
    writer_open boolean NOT NULL DEFAULT true,
    profile text NOT NULL, model_version bigint, deployment text, parts jsonb,
    failure_code text
);
CREATE UNIQUE INDEX one_current ON pdf_generation (tenant, library, engine, item)
    WHERE state IN ('building', 'active');

-- Knowledge keeps its own optional Security consumer projection. The cursor
-- is acknowledged only after these rows and a generation publication commit.
CREATE TABLE knowledge_protection_checkpoint (
    tenant bigint PRIMARY KEY CHECK (tenant > 0),
    cursor text NOT NULL CHECK (length(cursor) > 0)
);
CREATE TABLE knowledge_protection_projection (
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
CREATE TABLE knowledge_generation_protection (
    generation uuid PRIMARY KEY REFERENCES pdf_generation(generation) ON DELETE CASCADE,
    text_snapshot_hash text NOT NULL,
    parser_version text NOT NULL,
    normalization_profile text NOT NULL,
    projection_id text NOT NULL,
    protection_revision text NOT NULL
);
