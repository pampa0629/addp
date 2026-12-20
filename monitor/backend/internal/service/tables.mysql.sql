CREATE TABLE IF NOT EXISTS `alert_incidents` (
    `id` bigint unsigned AUTO_INCREMENT,
    `tenant_id` bigint NOT NULL,
    `module` varchar(50) NOT NULL,
    `task_type` varchar(100) NOT NULL,
    `source_task_id` varchar(255) NOT NULL,
    `execution_id` varchar(255) NOT NULL,
    `alert_rule_id` bigint unsigned,
    `rule_id` varchar(100) NOT NULL DEFAULT '',
    `rule_name` varchar(100) NOT NULL DEFAULT '',
    `signal_code` varchar(100) NOT NULL,
    `fingerprint` varchar(64) NOT NULL,
    `severity` varchar(20) NOT NULL,
    `status` varchar(20) NOT NULL,
    `details` json NOT NULL {{if .NativeMySQL}}DEFAULT (JSON_OBJECT()){{end}},
    `opened_at` datetime(6) NOT NULL,
    `last_observed_at` datetime(6) NOT NULL,
    `acknowledged_at` datetime(6) NULL,
    `acknowledged_by` varchar(255),
    `suppressed_until` datetime(6) NULL,
    `resolved_at` datetime(6) NULL,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    INDEX `idx_monitor_alert_tenant_status` (`tenant_id`,`status`),
    INDEX `idx_monitor_alert_incidents_execution_id` (`execution_id`),
    INDEX `idx_monitor_alert_incidents_alert_rule_id` (`alert_rule_id`),
    INDEX `idx_monitor_alert_incidents_rule_id` (`rule_id`),
    INDEX `idx_monitor_alert_incidents_fingerprint` (`fingerprint`),
    INDEX `idx_monitor_alert_incidents_severity` (`severity`),
    INDEX `idx_monitor_alert_incidents_opened_at` (`opened_at`),
    active_slot TINYINT GENERATED ALWAYS AS (CASE WHEN status IN ('open', 'acknowledged') THEN 1 END) STORED,
    UNIQUE KEY uq_monitor_active_alert_fingerprint (fingerprint, active_slot)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `alert_events` (
    `id` bigint unsigned AUTO_INCREMENT,
    `event_id` varchar(36) NOT NULL,
    `tenant_id` bigint NOT NULL,
    `incident_id` bigint unsigned NOT NULL,
    `event_type` varchar(20) NOT NULL,
    `from_severity` varchar(20),
    `to_severity` varchar(20) NOT NULL,
    `occurred_at` datetime(6) NOT NULL,
    `created_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `idx_monitor_alert_events_event_id` (`event_id`),
    INDEX `idx_monitor_alert_event_tenant_time` (`tenant_id`,`occurred_at` desc),
    INDEX `idx_monitor_alert_events_incident_id` (`incident_id`),
    INDEX `idx_monitor_alert_events_event_type` (`event_type`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `alert_rules` (
    `id` bigint unsigned AUTO_INCREMENT,
    `rule_id` varchar(36) NOT NULL,
    `tenant_id` bigint NOT NULL,
    `name` varchar(100) NOT NULL,
    `module` varchar(50) NOT NULL,
    `task_type` varchar(100) NOT NULL,
    `source_task_id` varchar(255) NOT NULL,
    `source_task_name` varchar(255),
    `backlog_threshold` varchar(20) NOT NULL DEFAULT '',
    `cdc_window` json NOT NULL {{if .NativeMySQL}}DEFAULT (JSON_OBJECT()){{end}},
    `rule_type` varchar(50) NOT NULL,
    `failure_threshold` bigint NOT NULL DEFAULT 1,
    `severity` varchar(20) NOT NULL,
    `enabled` boolean NOT NULL,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `idx_monitor_alert_rules_rule_id` (`rule_id`),
    UNIQUE INDEX `uq_monitor_alert_rule_name` (`tenant_id`,`name`),
    INDEX `idx_monitor_alert_rule_tenant_enabled` (`tenant_id`,`enabled`),
    INDEX `idx_monitor_alert_rule_target` (`module`,`task_type`,`source_task_id`),
    INDEX `idx_monitor_alert_rules_rule_type` (`rule_type`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `notification_routes` (
    `id` bigint unsigned AUTO_INCREMENT,
    `tenant_id` bigint NOT NULL,
    `alert_rule_id` bigint unsigned NOT NULL,
    `channel` varchar(20) NOT NULL,
    `destination_id` bigint unsigned NOT NULL,
    `created_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    INDEX `idx_monitor_notification_routes_tenant_id` (`tenant_id`),
    UNIQUE INDEX `uq_monitor_notification_route` (`alert_rule_id`,`channel`,`destination_id`),
    INDEX `idx_monitor_notification_routes_alert_rule_id` (`alert_rule_id`),
    CONSTRAINT `fk_monitor_alert_rules_routes` FOREIGN KEY (`alert_rule_id`) REFERENCES `alert_rules`(`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `webhook_destinations` (
    `id` bigint unsigned AUTO_INCREMENT,
    `tenant_id` bigint NOT NULL,
    `name` varchar(100) NOT NULL,
    `url` varchar(2048) NOT NULL,
    `secret_ciphertext` text NOT NULL,
    `enabled` boolean NOT NULL,
    `event_types` json NOT NULL,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `uq_monitor_webhook_destination_name` (`tenant_id`,`name`),
    INDEX `idx_monitor_webhook_destination_tenant_enabled` (`tenant_id`,`enabled`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `webhook_deliveries` (
    `id` bigint unsigned AUTO_INCREMENT,
    `delivery_id` varchar(36) NOT NULL,
    `tenant_id` bigint NOT NULL,
    `destination_id` bigint unsigned NOT NULL,
    `destination_name` varchar(100) NOT NULL,
    `alert_event_id` bigint unsigned NOT NULL,
    `incident_id` bigint unsigned NOT NULL,
    `event_type` varchar(20) NOT NULL,
    `request_url` varchar(2048) NOT NULL,
    `secret_ciphertext` text,
    `payload` json NOT NULL,
    `status` varchar(20) NOT NULL,
    `attempt_count` bigint NOT NULL DEFAULT 0,
    `retry_base_attempt_count` bigint NOT NULL DEFAULT 0,
    `manual_retry_count` bigint NOT NULL DEFAULT 0,
    `next_attempt_at` datetime(6) NULL,
    `claimed_by` varchar(255),
    `lease_expires_at` datetime(6) NULL,
    `last_http_status` bigint,
    `last_error` text,
    `delivered_at` datetime(6) NULL,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `idx_monitor_webhook_deliveries_delivery_id` (`delivery_id`),
    INDEX `idx_monitor_webhook_delivery_tenant_time` (`tenant_id`,`created_at` desc),
    UNIQUE INDEX `uq_monitor_webhook_event_destination` (`alert_event_id`,`destination_id`),
    INDEX `idx_monitor_webhook_deliveries_destination_id` (`destination_id`),
    INDEX `idx_monitor_webhook_deliveries_alert_event_id` (`alert_event_id`),
    INDEX `idx_monitor_webhook_deliveries_incident_id` (`incident_id`),
    INDEX `idx_monitor_webhook_deliveries_event_type` (`event_type`),
    INDEX `idx_monitor_webhook_deliveries_status` (`status`),
    KEY idx_delivery_due (status, next_attempt_at, id),
    KEY idx_expired_lease (status, lease_expires_at, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `email_destinations` (
    `id` bigint unsigned AUTO_INCREMENT,
    `tenant_id` bigint NOT NULL,
    `name` varchar(100) NOT NULL,
    `recipients` json NOT NULL,
    `enabled` boolean NOT NULL,
    `event_types` json NOT NULL,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `uq_monitor_email_destination_name` (`tenant_id`,`name`),
    INDEX `idx_monitor_email_destination_tenant_enabled` (`tenant_id`,`enabled`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `email_deliveries` (
    `id` bigint unsigned AUTO_INCREMENT,
    `delivery_id` varchar(36) NOT NULL,
    `tenant_id` bigint NOT NULL,
    `destination_id` bigint unsigned NOT NULL,
    `destination_name` varchar(100) NOT NULL,
    `alert_event_id` bigint unsigned NOT NULL,
    `incident_id` bigint unsigned NOT NULL,
    `event_type` varchar(20) NOT NULL,
    `recipients` json NOT NULL,
    `subject` varchar(500) NOT NULL,
    `text_body` text NOT NULL,
    `html_body` text NOT NULL,
    `status` varchar(20) NOT NULL,
    `attempt_count` bigint NOT NULL DEFAULT 0,
    `retry_base_attempt_count` bigint NOT NULL DEFAULT 0,
    `manual_retry_count` bigint NOT NULL DEFAULT 0,
    `next_attempt_at` datetime(6) NULL,
    `claimed_by` varchar(255),
    `lease_expires_at` datetime(6) NULL,
    `last_error` text,
    `delivered_at` datetime(6) NULL,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `idx_monitor_email_deliveries_delivery_id` (`delivery_id`),
    INDEX `idx_monitor_email_delivery_tenant_time` (`tenant_id`,`created_at` desc),
    UNIQUE INDEX `uq_monitor_email_event_destination` (`alert_event_id`,`destination_id`),
    INDEX `idx_monitor_email_deliveries_destination_id` (`destination_id`),
    INDEX `idx_monitor_email_deliveries_alert_event_id` (`alert_event_id`),
    INDEX `idx_monitor_email_deliveries_incident_id` (`incident_id`),
    INDEX `idx_monitor_email_deliveries_event_type` (`event_type`),
    INDEX `idx_monitor_email_deliveries_status` (`status`),
    KEY idx_delivery_due (status, next_attempt_at, id),
    KEY idx_expired_lease (status, lease_expires_at, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `resource_query_policy` (
    `id` bigint unsigned AUTO_INCREMENT,
    `version` bigint unsigned NOT NULL,
    `max_metrics` bigint,
    `max_series` bigint,
    `max_points_per_series` bigint,
    `max_total_points` bigint,
    `max_range_seconds` bigint,
    `timeout_seconds` bigint,
    `subject_concurrency` bigint,
    `process_concurrency` bigint,
    `updated_by` bigint unsigned,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `runtime_policy` (
    `id` bigint unsigned,
    `version` bigint unsigned NOT NULL,
    `alert_evaluation_interval_sec` bigint NOT NULL,
    `webhook_dispatch_interval_sec` bigint NOT NULL,
    `webhook_http_timeout_sec` bigint NOT NULL,
    `webhook_lease_duration_sec` bigint NOT NULL,
    `webhook_max_attempts` bigint NOT NULL,
    `webhook_retry_initial_sec` bigint NOT NULL,
    `webhook_retry_max_sec` bigint NOT NULL,
    `email_dispatch_interval_sec` bigint NOT NULL,
    `email_smtp_timeout_sec` bigint NOT NULL,
    `email_lease_duration_sec` bigint NOT NULL,
    `email_max_attempts` bigint NOT NULL,
    `email_retry_initial_sec` bigint NOT NULL,
    `email_retry_max_sec` bigint NOT NULL,
    `updated_by` bigint unsigned NOT NULL,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    CONSTRAINT `chk_monitor_runtime_policy_id` CHECK (id = 1)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `monitoring_targets` (
    `id` char(36),
    `node_id` char(36) NOT NULL,
    `monitor_kind` varchar(32) NOT NULL,
    `source_type` varchar(32) NOT NULL,
    `endpoint` varchar(512) NOT NULL,
    `enabled` boolean NOT NULL,
    `version` bigint NOT NULL,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    INDEX `idx_monitor_monitoring_targets_node_id` (`node_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `automatic_collection_scopes` (
    `id` varchar(128),
    `kind` longtext,
    `module_name` longtext,
    `role` longtext,
    `runtime_name` longtext,
    `enabled` boolean NOT NULL,
    `version` bigint NOT NULL,
    `changed_at` datetime(6) NOT NULL,
    PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `smtp_relay` (
    `id` bigint unsigned,
    `version` bigint unsigned NOT NULL,
    `enabled` boolean NOT NULL,
    `host` varchar(255) NOT NULL,
    `port` bigint NOT NULL,
    `tls_mode` varchar(20) NOT NULL,
    `from_address` varchar(320) NOT NULL,
    `from_name` varchar(255) NOT NULL,
    `username` varchar(255) NOT NULL,
    `credential_ciphertext` text,
    `credential_version` bigint unsigned NOT NULL,
    `updated_by` bigint unsigned NOT NULL,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    CONSTRAINT `chk_monitor_smtp_relay_id` CHECK (id = 1)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `resource_alert_rules` (
    `id` varchar(36),
    `version` bigint unsigned NOT NULL,
    `name` varchar(100) NOT NULL,
    `node_id` varchar(36) NOT NULL,
    `metric_key` varchar(100) NOT NULL,
    `dimensions` json NOT NULL {{if .NativeMySQL}}DEFAULT (JSON_OBJECT()){{end}},
    `mount_key` varchar(64) NOT NULL DEFAULT '',
    `trigger_percent` double,
    `recovery_percent` double,
    `trigger_seconds` bigint,
    `recovery_seconds` bigint,
    `enabled` boolean NOT NULL,
    `window_signature` varchar(64),
    `window_since` datetime(6) NULL,
    `last_evaluated_at` datetime(6) NULL,
    `last_verdict` varchar(20),
    `last_error` varchar(40),
    `last_sample_at` datetime(6) NULL,
    `last_value` double,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `uq_resource_rule_mount` (`node_id`,`metric_key`,`mount_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `http_alert_rules` (
    `id` varchar(36),
    `subject_key` varchar(64) NOT NULL,
    `anchor_instance_id` bigint unsigned NOT NULL,
    `version` bigint unsigned NOT NULL,
    `name` varchar(100) NOT NULL,
    `module_name` varchar(50) NOT NULL,
    `role` varchar(20) NOT NULL,
    `route` text,
    `method` varchar(16) NOT NULL,
    `metric_key` varchar(100) NOT NULL,
    `trigger_value` double,
    `recovery_value` double,
    `trigger_seconds` bigint,
    `recovery_seconds` bigint,
    `enabled` boolean NOT NULL,
    `window_signature` varchar(64),
    `window_since` datetime(6) NULL,
    `last_evaluated_at` datetime(6) NULL,
    `last_verdict` varchar(20),
    `last_error` varchar(40),
    `last_value` double,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `idx_monitor_http_alert_rules_subject_key` (`subject_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `process_alert_rules` (
    `id` varchar(36),
    `subject_key` varchar(64) NOT NULL,
    `anchor_instance_id` bigint unsigned NOT NULL,
    `version` bigint unsigned NOT NULL,
    `name` varchar(100) NOT NULL,
    `module_name` varchar(50) NOT NULL,
    `role` varchar(20) NOT NULL,
    `runtime_instance_id` varchar(100) NOT NULL,
    `process_started_at` varchar(40) NOT NULL,
    `metric_key` varchar(100) NOT NULL,
    `trigger_value` double,
    `recovery_value` double,
    `trigger_seconds` bigint,
    `recovery_seconds` bigint,
    `enabled` boolean NOT NULL,
    `window_signature` varchar(64),
    `window_since` datetime(6) NULL,
    `last_evaluated_at` datetime(6) NULL,
    `last_verdict` varchar(20),
    `last_error` varchar(40),
    `last_value` double,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `idx_monitor_process_alert_rules_subject_key` (`subject_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `service_availability_rules` (
    `id` varchar(36),
    `subject_key` varchar(64) NOT NULL,
    `version` bigint unsigned NOT NULL,
    `name` varchar(100) NOT NULL,
    `deployment_id` varchar(64) NOT NULL,
    `module_name` varchar(50) NOT NULL,
    `role` varchar(20) NOT NULL,
    `runtime_name` varchar(50) NOT NULL,
    `trigger_seconds` bigint,
    `recovery_seconds` bigint,
    `enabled` boolean NOT NULL,
    `confirmed_signature` varchar(64),
    `confirmed_at` datetime(6) NULL,
    `window_signature` varchar(64),
    `window_since` datetime(6) NULL,
    `window_samples` bigint NOT NULL DEFAULT 0,
    `last_evaluated_at` datetime(6) NULL,
    `last_observed_at` datetime(6) NULL,
    `last_verdict` varchar(20),
    `last_error` varchar(40),
    `online_replicas` bigint,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `idx_monitor_service_availability_rules_subject_key` (`subject_key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `log_pipeline_policy` (
    `id` bigint unsigned AUTO_INCREMENT,
    `version` bigint unsigned NOT NULL DEFAULT 1,
    `failure_samples` bigint NOT NULL,
    `recovery_samples` bigint NOT NULL,
    `stale_seconds` bigint NOT NULL,
    `delay_ms` bigint NOT NULL,
    `capacity_percent` bigint NOT NULL,
    `recovery_percent` bigint NOT NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `log_pipeline_nodes` (
    `node` varchar(100),
    `received_at` datetime(6) NULL,
    `started_at` datetime(6) NULL,
    `observation` json NOT NULL,
    `signals` json NOT NULL,
    `registry_valid` boolean,
    PRIMARY KEY (`node`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `log_observer_boots` (
    `boot_id` varchar(100),
    `node` varchar(100) NOT NULL,
    PRIMARY KEY (`boot_id`),
    INDEX `idx_monitor_log_observer_boots_node` (`node`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `platform_alert_incidents` (
    `availability_evidence` json,
    `credential_expiry_evidence` json,
    `process_evidence` json,
    `http_evidence` json,
    `resource_evidence` json,
    `id` bigint unsigned AUTO_INCREMENT,
    `version` bigint unsigned NOT NULL DEFAULT 1,
    `category` varchar(32) NOT NULL,
    `subject_kind` varchar(32) NOT NULL,
    `subject_id` varchar(100) NOT NULL,
    `signal` varchar(160) NOT NULL,
    `instance_id` varchar(100),
    `severity` varchar(20) NOT NULL,
    `status` varchar(20) NOT NULL,
    `opened_at` datetime(6) NULL,
    `last_observed_at` datetime(6) NULL,
    `resolved_at` datetime(6) NULL,
    `acknowledged_by` bigint,
    `acknowledged_at` datetime(6) NULL,
    `suppressed_until` datetime(6) NULL,
    PRIMARY KEY (`id`),
    INDEX `idx_monitor_platform_alert_incidents_subject_id` (`subject_id`),
    INDEX `idx_monitor_platform_alert_incidents_status` (`status`),
    active_slot TINYINT GENERATED ALWAYS AS (CASE WHEN status IN ('open', 'acknowledged') THEN 1 END) STORED,
    UNIQUE KEY uq_monitor_platform_alert_active (`category`, `subject_kind`, `subject_id`, `signal`, `active_slot`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `platform_alert_events` (
    `availability_evidence` json,
    `credential_expiry_evidence` json,
    `process_evidence` json,
    `http_evidence` json,
    `resource_evidence` json,
    `id` varchar(36),
    `incident_id` bigint unsigned NOT NULL,
    `type` varchar(20) NOT NULL,
    `severity` varchar(20) NOT NULL,
    `occurred_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    INDEX `idx_monitor_platform_alert_events_incident_id` (`incident_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `platform_alert_destinations` (
    `id` bigint unsigned AUTO_INCREMENT,
    `version` bigint unsigned NOT NULL DEFAULT 1,
    `name` varchar(100) NOT NULL,
    `channel` varchar(20) NOT NULL,
    `url` varchar(2048),
    `recipients` json NOT NULL,
    `categories` json NOT NULL,
    `event_types` json NOT NULL,
    `secret_ciphertext` text,
    `enabled` boolean NOT NULL,
    `created_at` datetime(6) NULL,
    `updated_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `idx_monitor_platform_alert_destinations_name` (`name`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS `platform_alert_deliveries` (
    `id` varchar(36),
    `event_id` varchar(36) NOT NULL,
    `destination_id` bigint unsigned NOT NULL,
    `channel` varchar(20) NOT NULL,
    `url` varchar(2048),
    `secret_ciphertext` text,
    `recipients` json NOT NULL,
    `payload` text NOT NULL,
    `status` varchar(20) NOT NULL,
    `attempt_count` bigint NOT NULL,
    `retry_base_attempt_count` bigint NOT NULL DEFAULT 0,
    `manual_retry_count` bigint NOT NULL DEFAULT 0,
    `next_attempt_at` datetime(6) NULL,
    `claim_id` varchar(36),
    `lease_expires_at` datetime(6) NULL,
    `last_error` varchar(100),
    `delivered_at` datetime(6) NULL,
    `created_at` datetime(6) NULL,
    PRIMARY KEY (`id`),
    UNIQUE INDEX `uq_platform_alert_event_destination` (`event_id`,`destination_id`),
    INDEX `idx_monitor_platform_alert_deliveries_status` (`status`),
    INDEX `idx_monitor_platform_alert_deliveries_created_at` (`created_at`),
    KEY idx_delivery_due (status, next_attempt_at, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS platform_alert_identity_locks (
    identity_key BINARY(32) NOT NULL PRIMARY KEY
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS configuration_locks (
    configuration_key VARCHAR(96) CHARACTER SET ascii COLLATE ascii_bin NOT NULL PRIMARY KEY
) ENGINE=InnoDB;

INSERT INTO configuration_locks (configuration_key) VALUES ('monitor.monitoring-targets')
ON DUPLICATE KEY UPDATE configuration_key=configuration_key;

CREATE TABLE IF NOT EXISTS `cdc_target_write_windows` (
    `tenant_id` bigint unsigned NOT NULL,
    `task_id` bigint unsigned NOT NULL,
    `generation` bigint unsigned NOT NULL,
    `reason` varchar(40) NOT NULL,
    `started_at` datetime(6) NOT NULL,
    `sampled_at` datetime(6) NOT NULL,
    `expires_at` datetime(6) NOT NULL,
    PRIMARY KEY (`tenant_id`, `task_id`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
