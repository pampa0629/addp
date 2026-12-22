BEGIN;
CREATE TABLE system.service_source_grants (
 revision uuid PRIMARY KEY,
 tenant_id bigint NOT NULL,
 service_type varchar(8) NOT NULL CHECK (service_type IN ('query','map')),
 service_id bigint NOT NULL,
 definition_hash char(64) NOT NULL,
 engine_id bigint NOT NULL,
 item_id bigint NOT NULL,
 item_fingerprint char(64) NOT NULL,
 boundary_hash char(64) NOT NULL,
 source_name text NOT NULL,
 connection_version bigint NOT NULL,
 relation_identity varchar(64) NOT NULL,
 issuer_id bigint NOT NULL,
 issued_at timestamptz NOT NULL,
 expires_at timestamptz,
 revoked_at timestamptz,
 revoked_by bigint,
 reason text,
 CHECK (expires_at IS NULL OR expires_at > issued_at),
 CHECK ((revoked_at IS NULL AND revoked_by IS NULL AND reason IS NULL) OR
        (revoked_at IS NOT NULL AND revoked_by IS NOT NULL AND reason IS NOT NULL))
);
CREATE INDEX service_source_engine ON system.service_source_grants(tenant_id,engine_id,item_id);
COMMIT;
