CREATE TABLE IF NOT EXISTS service_source_grants (
 revision CHAR(36) CHARACTER SET ascii COLLATE ascii_bin PRIMARY KEY,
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
 issued_at DATETIME(6) NOT NULL,
 expires_at DATETIME(6),
 revoked_at DATETIME(6),
 revoked_by bigint,
 reason text,
 CHECK (expires_at IS NULL OR expires_at > issued_at),
 CHECK ((revoked_at IS NULL AND revoked_by IS NULL AND reason IS NULL) OR
        (revoked_at IS NOT NULL AND revoked_by IS NOT NULL AND reason IS NOT NULL)),
 KEY service_source_engine(tenant_id,engine_id,item_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin
