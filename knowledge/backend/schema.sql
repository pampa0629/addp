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
CREATE TABLE library_document_directory (
    tenant bigint NOT NULL,
    library bigint NOT NULL,
    engine bigint NOT NULL,
    item bigint NOT NULL,
    directory bigint NOT NULL,
    PRIMARY KEY (tenant, library, engine, item),
    FOREIGN KEY (tenant, library) REFERENCES library(tenant,id),
    FOREIGN KEY (tenant, library, directory) REFERENCES library_directory(tenant, library, id)
);
CREATE TABLE knowledge_batch (
    batch uuid PRIMARY KEY,
    tenant bigint NOT NULL,
    library bigint NOT NULL,
    state text NOT NULL CHECK (state IN ('planned', 'running', 'succeeded', 'partial_failed', 'failed', 'canceled')),
    plan jsonb NOT NULL CHECK (jsonb_typeof(plan) = 'object'),
    item_states jsonb NOT NULL CHECK (jsonb_typeof(item_states) = 'object'),
    cancel_requested boolean NOT NULL DEFAULT false,
    unknown_remote_writes boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant, library) REFERENCES library(tenant,id)
);
CREATE INDEX knowledge_batch_library_updated
    ON knowledge_batch (tenant, library, updated_at DESC, batch DESC);
CREATE TABLE pdf_generation (
    tenant bigint NOT NULL, library bigint NOT NULL, engine bigint NOT NULL, item bigint NOT NULL,
    FOREIGN KEY (tenant,library) REFERENCES library(tenant,id),
    generation uuid PRIMARY KEY, digest text NOT NULL,
    git_blob text CHECK (git_blob ~ '^[0-9a-f]{40}([0-9a-f]{24})?$'),
    source_format text NOT NULL DEFAULT 'pdf' CHECK (source_format IN ('pdf', 'text', 'markdown')),
    state text NOT NULL CHECK (state IN ('building', 'active', 'failed', 'retired')),
    writer_open boolean NOT NULL DEFAULT true,
    profile text NOT NULL, model_version bigint, deployment text, parts jsonb,
    failure_code text
);
CREATE UNIQUE INDEX one_current ON pdf_generation (tenant, library, engine, item)
    WHERE state IN ('building', 'active');
