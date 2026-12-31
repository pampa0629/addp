-- Persist opaque Knowledge search continuation state across instances.
-- The state payload is technical metadata only. It must not contain query text,
-- credentials, authorization decisions, source bytes, vectors or highlights.
CREATE TABLE IF NOT EXISTS knowledge_search_cursor (
    handle bytea PRIMARY KEY CHECK (octet_length(handle) = 32),
    state jsonb NOT NULL CHECK (jsonb_typeof(state) = 'object'),
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX IF NOT EXISTS knowledge_search_cursor_expiry
    ON knowledge_search_cursor (expires_at);
