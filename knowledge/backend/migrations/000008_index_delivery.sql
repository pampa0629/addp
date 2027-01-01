-- An immutable owner generation can issue one add and one recovery delete.
-- Never infer the original endpoint or task from a pre-migration writer.
CREATE TABLE knowledge_index_delivery (
    generation uuid NOT NULL REFERENCES pdf_generation(generation) ON DELETE CASCADE,
    operation text NOT NULL CHECK (operation IN ('write','cleanup')),
    endpoint_hash text NOT NULL CHECK (endpoint_hash ~ '^[0-9a-f]{64}$'),
    task_uid bigint CHECK (task_uid >= 0),
    enqueued_at text CHECK (length(enqueued_at) > 0),
    PRIMARY KEY (generation, operation),
    CHECK ((task_uid IS NULL) = (enqueued_at IS NULL))
);
