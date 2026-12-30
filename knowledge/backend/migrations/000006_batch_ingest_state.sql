-- Persist a folder-ingest plan and its aggregate state without creating a
-- second per-document generation lifecycle. The plan and item-state payloads
-- are validated by the Knowledge contract layer before they are written.
CREATE TABLE IF NOT EXISTS knowledge_batch (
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
    FOREIGN KEY (tenant, library) REFERENCES library(tenant, id)
);
CREATE INDEX IF NOT EXISTS knowledge_batch_library_updated
    ON knowledge_batch (tenant, library, updated_at DESC, batch DESC);
