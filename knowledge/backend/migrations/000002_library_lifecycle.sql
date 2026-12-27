-- Adopt the post-install Knowledge schema used by the current API.

ALTER TABLE library_member ADD COLUMN IF NOT EXISTS role text;
UPDATE library_member SET role = 'viewer' WHERE role IS NULL;
ALTER TABLE library_member ALTER COLUMN role SET DEFAULT 'viewer';
ALTER TABLE library_member ALTER COLUMN role SET NOT NULL;
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM pg_constraint
        WHERE conrelid = 'library_member'::regclass
          AND conname = 'library_member_role_check'
    ) THEN
        ALTER TABLE library_member
            ADD CONSTRAINT library_member_role_check CHECK (role IN ('viewer', 'editor'));
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS library_join_request (
    tenant bigint NOT NULL,
    library bigint NOT NULL,
    membership bigint NOT NULL CHECK (membership > 0),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    requested_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz,
    PRIMARY KEY (tenant, library, membership),
    FOREIGN KEY (tenant, library) REFERENCES library(tenant, id)
);

CREATE TABLE IF NOT EXISTS library_directory (
    tenant bigint NOT NULL,
    library bigint NOT NULL,
    id bigint GENERATED ALWAYS AS IDENTITY,
    parent bigint,
    name text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 120),
    PRIMARY KEY (tenant, library, id),
    FOREIGN KEY (tenant, library) REFERENCES library(tenant, id),
    FOREIGN KEY (tenant, library, parent) REFERENCES library_directory(tenant, library, id),
    CHECK (parent IS NULL OR parent <> id),
    UNIQUE (tenant, library, parent, name)
);

ALTER TABLE pdf_generation ADD COLUMN IF NOT EXISTS failure_code text;
ALTER TABLE pdf_generation DROP CONSTRAINT IF EXISTS pdf_generation_state_check;
ALTER TABLE pdf_generation
    ADD CONSTRAINT pdf_generation_state_check
    CHECK (state IN ('building', 'active', 'failed', 'retired'));

DROP INDEX IF EXISTS one_current;
CREATE UNIQUE INDEX one_current ON pdf_generation (tenant, library, engine, item)
    WHERE state IN ('building', 'active');
