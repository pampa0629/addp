ALTER TABLE system.engines ADD COLUMN connection_version bigint;
UPDATE system.engines SET connection_version = version;
ALTER TABLE system.engines
    ALTER COLUMN connection_version SET DEFAULT 1,
    ALTER COLUMN connection_version SET NOT NULL,
    ADD CONSTRAINT ck_engine_connection_version CHECK (connection_version BETWEEN 1 AND version);
