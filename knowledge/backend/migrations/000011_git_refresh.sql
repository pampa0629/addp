-- A Git replacement is not a second live association. It can only be
-- promoted by retiring the exact active generation in the same transaction.
ALTER TABLE pdf_generation ADD COLUMN git_predecessor uuid,
    ADD CONSTRAINT git_predecessor_valid CHECK (git_predecessor IS NULL OR
        (state <> 'active' AND git_predecessor <> generation AND git_link IS NOT NULL AND git_blob IS NOT NULL));
DROP INDEX one_current;
CREATE UNIQUE INDEX one_current ON pdf_generation (tenant, library, engine, item)
    WHERE state IN ('building', 'active') AND git_predecessor IS NULL;
