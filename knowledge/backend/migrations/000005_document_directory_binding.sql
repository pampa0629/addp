-- Keep a document's directory independent from index generations.
-- Refreshing or replacing a generation must preserve its library organization.
CREATE TABLE IF NOT EXISTS library_document_directory (
    tenant bigint NOT NULL,
    library bigint NOT NULL,
    engine bigint NOT NULL,
    item bigint NOT NULL,
    directory bigint NOT NULL,
    PRIMARY KEY (tenant, library, engine, item),
    FOREIGN KEY (tenant, library) REFERENCES library(tenant,id),
    FOREIGN KEY (tenant, library, directory) REFERENCES library_directory(tenant, library, id)
);
