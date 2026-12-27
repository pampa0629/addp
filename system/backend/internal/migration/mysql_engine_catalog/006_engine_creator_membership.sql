ALTER TABLE engines
    ADD COLUMN created_by_membership_id BIGINT,
    ADD KEY idx_engines_creator_membership (tenant_id, created_by_membership_id),
    ADD CONSTRAINT fk_engines_creator_membership
        FOREIGN KEY (tenant_id, created_by_membership_id)
        REFERENCES tenant_memberships (tenant_id, id),
    ADD CONSTRAINT ck_engines_creator_membership_tenant
        CHECK (created_by_membership_id IS NULL OR tenant_id IS NOT NULL)
