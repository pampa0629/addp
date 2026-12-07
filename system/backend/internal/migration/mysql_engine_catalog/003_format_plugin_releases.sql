CREATE TABLE IF NOT EXISTS format_plugin_releases (
    plugin_id VARCHAR(128) NOT NULL,
    release_version VARCHAR(128) NOT NULL,
    format_id VARCHAR(128) NOT NULL,
    manifest_digest VARCHAR(71) NOT NULL,
    declaration LONGTEXT NOT NULL,
    approved BOOLEAN NOT NULL,
    PRIMARY KEY (plugin_id, release_version),
    UNIQUE (plugin_id, release_version, format_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin
