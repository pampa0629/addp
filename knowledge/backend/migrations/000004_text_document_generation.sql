-- Bind each generation to Meta's canonical source format.
-- Existing rows are PDF generations and remain unchanged in behavior.
ALTER TABLE pdf_generation
    ADD COLUMN IF NOT EXISTS source_format text NOT NULL DEFAULT 'pdf';

ALTER TABLE pdf_generation
    DROP CONSTRAINT IF EXISTS pdf_generation_source_format_check;

ALTER TABLE pdf_generation
    ADD CONSTRAINT pdf_generation_source_format_check
    CHECK (source_format IN ('pdf', 'text', 'markdown'));
