BEGIN;

CREATE TABLE system.format_plugin_releases (
    plugin_id VARCHAR(128) NOT NULL,
    release_version VARCHAR(128) NOT NULL,
    format_id VARCHAR(128) NOT NULL,
    manifest_digest VARCHAR(71) NOT NULL,
    declaration TEXT NOT NULL,
    approved BOOLEAN NOT NULL,
    PRIMARY KEY (plugin_id, release_version),
    UNIQUE (plugin_id, release_version, format_id)
);

CREATE TABLE system.format_plugin_deployments (
    engine_id BIGINT NOT NULL,
    format_id VARCHAR(128) NOT NULL,
    plugin_id VARCHAR(128) NOT NULL,
    release_version VARCHAR(128) NOT NULL,
    registrar VARCHAR(96) NOT NULL,
    PRIMARY KEY (engine_id, format_id),
    FOREIGN KEY (engine_id) REFERENCES system.engines(id),
    FOREIGN KEY (plugin_id, release_version, format_id)
        REFERENCES system.format_plugin_releases(plugin_id, release_version, format_id)
);

CREATE TABLE system.format_plugin_activations (
    tenant_id BIGINT NOT NULL,
    format_id VARCHAR(128) NOT NULL,
    engine_id BIGINT NOT NULL,
    plugin_id VARCHAR(128) NOT NULL,
    PRIMARY KEY (tenant_id, format_id),
    FOREIGN KEY (tenant_id) REFERENCES system.tenants(id),
    FOREIGN KEY (engine_id, format_id) REFERENCES system.format_plugin_deployments(engine_id, format_id)
);

CREATE INDEX idx_format_plugin_deployments_release
    ON system.format_plugin_deployments(plugin_id, release_version, format_id);
CREATE INDEX idx_format_plugin_activations_deployment
    ON system.format_plugin_activations(engine_id, format_id);

INSERT INTO system.permissions(permission_key, owner_module, action, risk_level, allowed_scope_types, tenant_customizable, delegable, status, name_i18n_key, description_i18n_key)
VALUES ('system.format_release.update', 'system', 'update', 'high', ARRAY['platform']::text[], false, false, 'active', 'permissions.system.format_release.update.name', 'permissions.system.format_release.update.description');

INSERT INTO system.role_permissions(role_id, permission_id, source_type)
SELECT r.id, p.id, 'product' FROM system.roles r JOIN system.permissions p ON p.permission_key = 'system.format_release.update'
WHERE r.role_key = 'platform.system_administrator' AND r.tenant_id IS NULL;

INSERT INTO system.permissions(permission_key, owner_module, action, risk_level, allowed_scope_types, tenant_customizable, delegable, status, name_i18n_key, description_i18n_key)
VALUES ('system.format_activation.update', 'system', 'update', 'high', ARRAY['tenant']::text[], false, false, 'active', 'permissions.system.format_activation.update.name', 'permissions.system.format_activation.update.description');

INSERT INTO system.role_permissions(role_id, permission_id, source_type)
SELECT r.id, p.id, 'product' FROM system.roles r JOIN system.permissions p ON p.permission_key = 'system.format_activation.update'
WHERE r.role_key = 'tenant.administrator' AND r.tenant_id IS NULL;

COMMIT;
