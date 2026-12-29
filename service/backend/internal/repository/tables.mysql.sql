CREATE TABLE IF NOT EXISTS catalog_resource_changes (
    `id` bigint NOT NULL AUTO_INCREMENT,
    `tenant_id` bigint NOT NULL,
    `source_type` varchar(32) NOT NULL,
    `source_identity` bigint NOT NULL,
    `operation` varchar(16) NOT NULL,
    `snapshot` json NOT NULL,
    `observed_at` datetime(6) NOT NULL,
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS data_migrations (
    `version` bigint NOT NULL,
    `name` longtext NOT NULL,
    `applied_at` datetime(6) DEFAULT CURRENT_TIMESTAMP(6) NOT NULL,
    PRIMARY KEY (version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS graph_query_services (
    `id` bigint NOT NULL AUTO_INCREMENT,
    `tenant_id` bigint NOT NULL,
    `service_name` varchar(255) NOT NULL,
    `title` varchar(255) NOT NULL,
    `description` longtext,
    `keywords` json,
    `engine_id` bigint NOT NULL,
    `database_name` varchar(255) DEFAULT 'neo4j' NOT NULL,
    `config_type` varchar(50) NOT NULL,
    `node_shape` varchar(255),
    `node_labels` json,
    `cypher_query` longtext,
    `data_config` json{{if .NativeMySQL}} DEFAULT ('{}'){{end}} NOT NULL,
    `public_access` boolean DEFAULT false,
    `max_records` bigint DEFAULT 500,
    `status` varchar(50) DEFAULT 'active' NOT NULL,
    `error_message` longtext,
    `created_by` bigint NOT NULL,
    `created_at` datetime(6),
    `updated_at` datetime(6),
    CONSTRAINT chk_service_graph_query_services_config_type CHECK (config_type IN ('shape', 'cypher')),
    CONSTRAINT chk_service_graph_query_services_status CHECK (status IN ('active', 'inactive', 'error')),
    PRIMARY KEY (id),
    KEY idx_graph_query_services_engine (engine_id),
    KEY idx_graph_query_services_tenant (tenant_id),
    UNIQUE KEY unique_graph_service_name (service_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS query_services (
    `id` bigint NOT NULL AUTO_INCREMENT,
    `version` bigint DEFAULT 1 NOT NULL,
    `tenant_id` bigint NOT NULL,
    `service_name` varchar(255) NOT NULL,
    `title` varchar(255) NOT NULL,
    `description` longtext,
    `keywords` json,
    `config_type` varchar(50) NOT NULL,
    `engine_id` bigint,
    `runtime_engine_id` bigint,
    `schema_name` varchar(255),
    `table_name` varchar(255),
    `sql_query` longtext,
    `named_parameters` json{{if .NativeMySQL}} DEFAULT ('[]'){{end}} NOT NULL,
    `data_config` json{{if .NativeMySQL}} DEFAULT ('{}'){{end}} NOT NULL,
    `protocols` json{{if .NativeMySQL}} DEFAULT ('{"rest_api": {"enabled": true, "formats": ["json", "csv", "geojson"]}, "ogc_features": {"enabled": false, "version": "1.0"}}'){{end}} NOT NULL,
    `public_access` boolean DEFAULT false,
    `max_features` bigint DEFAULT 1000,
    `status` varchar(50) DEFAULT 'active',
    `error_message` longtext,
    `created_by` bigint NOT NULL,
    `created_at` datetime(6),
    `updated_at` datetime(6),
    CONSTRAINT chk_query_service_version CHECK ((version > 0)),
    CONSTRAINT chk_service_query_services_status CHECK (status IN ('active', 'inactive', 'error')),
    CONSTRAINT query_services_config_type_check CHECK (config_type IN ('table', 'sql', 'analytical')),
    CONSTRAINT query_services_explicit_execution_engine_check CHECK (((((config_type) = 'table') AND (engine_id IS NOT NULL)) OR (((config_type) = 'sql') AND ((engine_id IS NOT NULL) <> (runtime_engine_id IS NOT NULL))) OR (((config_type) = 'analytical') AND (engine_id IS NULL) AND (runtime_engine_id IS NULL) AND (COALESCE(sql_query, '') = '') AND ((COALESCE(schema_name, '')) = '') AND ((COALESCE(table_name, '')) = '') AND (JSON_LENGTH(named_parameters)=0 AND JSON_TYPE(named_parameters)='ARRAY')))),
    PRIMARY KEY (id),
    KEY idx_query_services_config_type (config_type),
    KEY idx_query_services_engine (engine_id),
    KEY idx_query_services_runtime_engine (runtime_engine_id),
    KEY idx_query_services_status (status),
    KEY idx_query_services_tenant (tenant_id),
    UNIQUE KEY unique_query_service_name (service_name),
    owner_membership_id BIGINT UNSIGNED NOT NULL DEFAULT 0
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS registered_services (
    `id` bigint NOT NULL AUTO_INCREMENT,
    `tenant_id` bigint NOT NULL,
    `service_name` varchar(255) NOT NULL,
    `title` varchar(255) NOT NULL,
    `description` longtext,
    `keywords` json,
    `service_type` varchar(50) NOT NULL,
    `endpoint_url` longtext NOT NULL,
    `metadata` json{{if .NativeMySQL}} DEFAULT ('{}'){{end}},
    `auth_type` varchar(50) DEFAULT 'none',
    `auth_config` json{{if .NativeMySQL}} DEFAULT ('{}'){{end}},
    `health_check_url` longtext,
    `last_checked_at` datetime(6),
    `status` varchar(50) DEFAULT 'active',
    `error_message` longtext,
    `created_by` bigint NOT NULL,
    `created_at` datetime(6),
    `updated_at` datetime(6),
    CONSTRAINT chk_service_registered_services_auth_type CHECK (auth_type IN ('none', 'basic', 'bearer', 'api_key')),
    CONSTRAINT chk_service_registered_services_service_type CHECK (service_type IN ('wms', 'wfs', 'wmts', 'ogc_api', 'xyz', 'rest')),
    CONSTRAINT chk_service_registered_services_status CHECK (status IN ('active', 'inactive', 'error')),
    PRIMARY KEY (id),
    KEY idx_registered_services_status (status),
    KEY idx_registered_services_tenant (tenant_id),
    KEY idx_registered_services_type (service_type),
    UNIQUE KEY unique_registered_service_name (service_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS protection_reads (
    read_id varchar(36) NOT NULL,
    tenant_id bigint NOT NULL,
    process_instance_id varchar(100) NOT NULL,
    started_at datetime(6) NOT NULL,
    PRIMARY KEY (read_id),
    KEY idx_protection_reads_tenant (tenant_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS maintenance_progress (
    job varchar(32) NOT NULL,
    slot bigint NOT NULL,
    last_id bigint NOT NULL,
    upper_id bigint NOT NULL,
    PRIMARY KEY (job)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS runtime_policy (
    `id` bigint NOT NULL DEFAULT 1,
    `version` bigint NOT NULL,
    `health_check_cron` varchar(120) NOT NULL,
    `metadata_refresh_cron` varchar(120) NOT NULL,
    `updated_by` bigint NOT NULL,
    `created_at` datetime(6),
    `updated_at` datetime(6),
    CONSTRAINT chk_service_runtime_policy_id CHECK ((id = 1)),
    PRIMARY KEY (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS tile_services (
    `id` bigint NOT NULL AUTO_INCREMENT,
    `tenant_id` bigint NOT NULL,
    `service_name` varchar(255) NOT NULL,
    `title` varchar(255) NOT NULL,
    `description` longtext,
    `keywords` json,
    `default_srid` integer DEFAULT 3857,
    `extent` json,
    `protocols` json NOT NULL,
    `status` varchar(50) DEFAULT 'active',
    `error_message` longtext,
    `created_by` bigint NOT NULL,
    `created_at` datetime(6),
    `updated_at` datetime(6),
    `serving_engine_id` bigint unsigned NULL,
    PRIMARY KEY (id),
    KEY idx_tile_services_tenant (tenant_id),
    UNIQUE KEY unique_tile_service_name (service_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS registered_service_layers (
    `id` bigint NOT NULL AUTO_INCREMENT,
    `service_id` bigint NOT NULL,
    `layer_name` varchar(255) NOT NULL,
    `display_name` varchar(255),
    `description` longtext,
    `geometry_type` varchar(50),
    `crs` varchar(50),
    `b_box` json,
    `metadata` json{{if .NativeMySQL}} DEFAULT ('{}'){{end}},
    `enabled` boolean DEFAULT true,
    `created_at` datetime(6),
    `updated_at` datetime(6),
    PRIMARY KEY (id),
    KEY idx_registered_layers_enabled (enabled),
    KEY idx_registered_layers_service (service_id),
    UNIQUE KEY unique_service_layer (service_id, layer_name),
    CONSTRAINT fk_service_registered_services_layers FOREIGN KEY (service_id) REFERENCES registered_services(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS tile_service_layers (
    `id` bigint NOT NULL AUTO_INCREMENT,
    `service_id` bigint NOT NULL,
    `layer_name` varchar(255) NOT NULL,
    `title` varchar(255) NOT NULL,
    `description` longtext,
    `layer_type` varchar(50) NOT NULL,
    `layer_config` json NOT NULL,
    `display_order` integer DEFAULT 0,
    `enabled` boolean DEFAULT true,
    `created_at` datetime(6),
    `updated_at` datetime(6),
    PRIMARY KEY (id),
    KEY idx_tile_service_layers_service (service_id),
    CONSTRAINT fk_service_tile_services_layers FOREIGN KEY (service_id) REFERENCES tile_services(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS map_services (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    version BIGINT NOT NULL DEFAULT 1,
    CONSTRAINT chk_map_service_version CHECK (version > 0),
    tenant_id BIGINT UNSIGNED NOT NULL,
    name VARCHAR(63) NOT NULL,
    title VARCHAR(200) NOT NULL,
    serving_engine_id BIGINT UNSIGNED NOT NULL,
    source_item_id BIGINT UNSIGNED NOT NULL,
    map_name VARCHAR(200) NOT NULL,
    publisher_id BIGINT UNSIGNED NOT NULL,
    remote_name VARCHAR(37) NOT NULL DEFAULT '',
    workspace_path TEXT NOT NULL{{if .NativeMySQL}} DEFAULT (''){{end}},
    targets JSON,
    published BOOLEAN NOT NULL DEFAULT FALSE,
    offline BOOLEAN NOT NULL DEFAULT FALSE,
    upstream_store TEXT NOT NULL{{if .NativeMySQL}} DEFAULT (''){{end}},
    UNIQUE KEY idx_map_services_name (name),
    INDEX idx_map_services_tenant_id (tenant_id),
    created_by BIGINT UNSIGNED NOT NULL DEFAULT 0,
    owner_membership_id BIGINT UNSIGNED NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS map_access_rules (
    tenant_id       bigint unsigned NOT NULL,
    map_service_id  bigint unsigned NOT NULL,
    membership_id   bigint unsigned NOT NULL,
    publisher_id    bigint unsigned NOT NULL,
    permission      varchar(64) NOT NULL,
    effect          varchar(16) NOT NULL,
    granted_at      datetime(6) NOT NULL,
    revoked_at      datetime(6) NULL,
    PRIMARY KEY (tenant_id, map_service_id, membership_id)
);

CREATE TABLE IF NOT EXISTS application_managers (
    tenant_id bigint unsigned NOT NULL,
    service_type varchar(16) NOT NULL,
    service_id bigint unsigned NOT NULL,
    membership_id bigint unsigned NOT NULL,
    PRIMARY KEY (tenant_id, service_type, service_id, membership_id)
);

CREATE TABLE IF NOT EXISTS service_managers (
    tenant_id bigint unsigned NOT NULL,
    service_type varchar(16) NOT NULL,
    service_id bigint unsigned NOT NULL,
    membership_id bigint unsigned NOT NULL,
    PRIMARY KEY (tenant_id, service_type, service_id, membership_id)
);

CREATE TABLE IF NOT EXISTS query_access_rules (
    tenant_id bigint unsigned NOT NULL,
    query_service_id bigint unsigned NOT NULL,
    membership_id bigint unsigned NOT NULL,
    owner_id bigint unsigned NOT NULL,
    permission varchar(64) NOT NULL,
    effect varchar(16) NOT NULL,
    granted_at datetime(6) NOT NULL,
    revoked_at datetime(6) NULL,
    PRIMARY KEY (tenant_id, query_service_id, membership_id)
);

CREATE TABLE IF NOT EXISTS query_asset_grants (
    id CHAR(36) NOT NULL,
    tenant_id bigint unsigned NOT NULL,
    query_service_id bigint unsigned NOT NULL,
    membership_id bigint unsigned NOT NULL,
    principal_id bigint unsigned NOT NULL,
    permission varchar(64) NOT NULL,
    effect varchar(16) NOT NULL,
    source_module varchar(64) NOT NULL,
    source_identity varchar(128) NOT NULL,
    contract_fingerprint varchar(128) NOT NULL,
    expires_at datetime(6) NULL,
    revoked_at datetime(6) NULL,
    created_at datetime(6),
    updated_at datetime(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_query_asset_grants_source (tenant_id, source_module, source_identity),
    KEY idx_query_asset_grants_runtime (tenant_id, query_service_id, membership_id, expires_at),
    CONSTRAINT chk_query_asset_grant_id CHECK (IS_UUID(id))
);

CREATE TABLE IF NOT EXISTS tile_asset_grants (
    id CHAR(36) NOT NULL,
    tenant_id bigint unsigned NOT NULL,
    tile_service_id bigint unsigned NOT NULL,
    membership_id bigint unsigned NOT NULL,
    principal_id bigint unsigned NOT NULL,
    permission varchar(64) NOT NULL,
    effect varchar(16) NOT NULL,
    source_module varchar(64) NOT NULL,
    source_identity varchar(128) NOT NULL,
    contract_fingerprint varchar(128) NOT NULL,
    expires_at datetime(6) NULL,
    revoked_at datetime(6) NULL,
    created_at datetime(6),
    updated_at datetime(6),
    PRIMARY KEY (id),
    UNIQUE KEY uq_tile_asset_grants_source (tenant_id, source_module, source_identity),
    KEY idx_tile_asset_grants_runtime (tenant_id, tile_service_id, membership_id, expires_at),
    CONSTRAINT chk_tile_asset_grant_id CHECK (IS_UUID(id))
);

CREATE TABLE IF NOT EXISTS query_service_drafts (
    tenant_id bigint NOT NULL,
    query_service_id bigint NOT NULL,
    revision varchar(36) NOT NULL,
    payload longtext NOT NULL,
    PRIMARY KEY (tenant_id, query_service_id)
);
