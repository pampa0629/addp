BEGIN;
ALTER TABLE system.execution_authorizations
    DROP CONSTRAINT execution_authorizations_audience_check,
    ADD CONSTRAINT execution_authorizations_audience_check
        CHECK (audience IN ('model','quality','develop','transfer','service','duckdb','ontology','manager','cleanup','spark','trino'));
COMMIT;
