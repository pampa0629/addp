CREATE TABLE IF NOT EXISTS format_plugin_activations (
    tenant_id BIGINT NOT NULL,
    format_id VARCHAR(128) NOT NULL,
    engine_id BIGINT NOT NULL,
    plugin_id VARCHAR(128) NOT NULL,
    PRIMARY KEY (tenant_id, format_id),
    FOREIGN KEY (tenant_id) REFERENCES tenants(id),
    FOREIGN KEY (engine_id, format_id) REFERENCES format_plugin_deployments(engine_id, format_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin
