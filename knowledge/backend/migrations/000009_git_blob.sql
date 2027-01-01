-- An old digest cannot establish which Git blob was indexed. Leave it unbound.
ALTER TABLE pdf_generation ADD COLUMN IF NOT EXISTS git_blob text CHECK (git_blob ~ '^[0-9a-f]{40}([0-9a-f]{24})?$');
