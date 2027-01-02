-- A refresh keeps the link ID. A new link, even to the same item, starts anew.
ALTER TABLE pdf_generation ADD COLUMN git_link uuid;
UPDATE pdf_generation SET git_link=generation WHERE git_blob IS NOT NULL AND state='active';

CREATE TABLE knowledge_git_publication (
    revision uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant bigint NOT NULL,
    library bigint NOT NULL,
    engine bigint NOT NULL CHECK (engine > 0),
    item bigint NOT NULL CHECK (item > 0),
    git_link uuid NOT NULL,
    initial_generation uuid NOT NULL,
    item_fingerprint text NOT NULL CHECK (item_fingerprint ~ '^[0-9a-f]{64}$'),
    source_format text NOT NULL CHECK (source_format IN ('text','markdown','pdf')),
    configured_by bigint NOT NULL CHECK (configured_by > 0),
    configured_membership bigint NOT NULL CHECK (configured_membership > 0),
    configured_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    stopped_at timestamptz,
    stopped_by bigint,
    CHECK ((stopped_at IS NULL) = (stopped_by IS NULL)),
    FOREIGN KEY (tenant, library) REFERENCES library(tenant,id)
);
CREATE UNIQUE INDEX knowledge_git_publication_current
    ON knowledge_git_publication (tenant,library,engine,item,git_link) WHERE stopped_at IS NULL;
