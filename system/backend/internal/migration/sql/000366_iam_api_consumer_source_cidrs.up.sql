BEGIN;

ALTER TABLE system.api_consumer_credentials
    ADD COLUMN allowed_source_cidrs jsonb NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE system.api_consumer_credentials
    ADD CONSTRAINT api_consumer_credentials_source_cidrs_check
    CHECK (jsonb_typeof(allowed_source_cidrs) = 'array'
        AND jsonb_array_length(allowed_source_cidrs) <= 64);

COMMIT;
