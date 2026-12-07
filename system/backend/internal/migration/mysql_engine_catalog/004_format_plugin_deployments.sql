CREATE TABLE IF NOT EXISTS format_plugin_deployments (
    engine_id BIGINT NOT NULL,
    format_id VARCHAR(128) NOT NULL,
    plugin_id VARCHAR(128) NOT NULL,
    release_version VARCHAR(128) NOT NULL,
    registrar VARCHAR(96) NOT NULL,
    PRIMARY KEY (engine_id, format_id),
    FOREIGN KEY (engine_id) REFERENCES engines(id),
    FOREIGN KEY (plugin_id, release_version, format_id)
        REFERENCES format_plugin_releases(plugin_id, release_version, format_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin
