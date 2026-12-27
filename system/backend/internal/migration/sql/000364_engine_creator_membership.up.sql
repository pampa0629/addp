ALTER TABLE system.engines
    ADD COLUMN created_by_membership_id bigint;

-- Bind the creator to the exact membership in the same tenant. Historical
-- engines stay NULL until an administrator explicitly establishes ownership.
ALTER TABLE system.engines
    ADD CONSTRAINT fk_engines_creator_membership
    FOREIGN KEY (tenant_id, created_by_membership_id)
    REFERENCES system.tenant_memberships (tenant_id, id);

ALTER TABLE system.engines
    ADD CONSTRAINT ck_engines_creator_membership_tenant
    CHECK (created_by_membership_id IS NULL OR tenant_id IS NOT NULL);

CREATE INDEX idx_engines_creator_membership
    ON system.engines (tenant_id, created_by_membership_id)
    WHERE created_by_membership_id IS NOT NULL;
