BEGIN;

-- User source-read intents are separate from the access grant records.  A request
-- never carries a connection or grants access by itself.  The existing System
-- grant workflow remains the only writer of the source grant table.
CREATE TABLE system.source_read_requests (
    request_id uuid PRIMARY KEY,
    tenant_id bigint NOT NULL,
    engine_id bigint NOT NULL,
    item_id bigint NOT NULL CHECK (item_id > 0),
    catalog_path jsonb NOT NULL,
    source_locator text NOT NULL CHECK (btrim(source_locator) <> '' AND length(source_locator) <= 8192),
    item_fingerprint text NOT NULL CHECK (item_fingerprint ~ '^[0-9a-f]{64}$'),
    boundary_hash text NOT NULL CHECK (boundary_hash ~ '^[0-9a-f]{64}$'),
    library_id bigint,
    purpose text NOT NULL CHECK (btrim(purpose) <> '' AND length(purpose) <= 2048),
    reason text NOT NULL CHECK (btrim(reason) <> '' AND length(reason) <= 8000),
    requested_action text NOT NULL DEFAULT 'read' CHECK (requested_action = 'read'),
    expiry_mode text NOT NULL DEFAULT 'until_revoked' CHECK (expiry_mode = 'until_revoked'),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected','expired','cancelled')),
    requester_principal_id bigint NOT NULL,
    requester_membership_id bigint NOT NULL,
    requester_authorization_version bigint NOT NULL CHECK (requester_authorization_version > 0),
    requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    decided_at timestamptz,
    cancelled_at timestamptz
);

CREATE INDEX idx_source_read_requests_requester
    ON system.source_read_requests (tenant_id, requester_principal_id, requester_membership_id, requested_at DESC);
CREATE INDEX idx_source_read_requests_status
    ON system.source_read_requests (tenant_id, status, requested_at DESC);
CREATE UNIQUE INDEX uq_source_read_requests_pending
    ON system.source_read_requests (tenant_id, requester_principal_id, requester_membership_id, item_fingerprint, requested_action)
    WHERE status = 'pending';

COMMIT;
