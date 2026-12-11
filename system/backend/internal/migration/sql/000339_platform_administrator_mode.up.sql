BEGIN;

ALTER TABLE system.iam_bootstrap_state ADD COLUMN administrator_mode text NOT NULL DEFAULT 'standard'
    CHECK (administrator_mode IN ('standard', 'simple'));

CREATE OR REPLACE FUNCTION system.validate_iam_bootstrap_transition()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.administrator_mode IS DISTINCT FROM OLD.administrator_mode
       OR NEW.singleton IS DISTINCT FROM OLD.singleton
       OR NEW.prepared_at IS DISTINCT FROM OLD.prepared_at
       OR NEW.expires_at IS DISTINCT FROM OLD.expires_at THEN
        RAISE EXCEPTION 'IAM bootstrap identity and preparation facts are immutable';
    END IF;
    IF OLD.status <> 'prepared'
       OR NEW.status <> 'completed'
       OR NEW.secret_hash IS NOT NULL
       OR NEW.completed_at IS NULL THEN
        RAISE EXCEPTION 'IAM bootstrap may only transition from prepared to completed';
    END IF;
    RETURN NEW;
END;
$$;

CREATE FUNCTION system.is_simple_platform_administrator(subject_id bigint)
RETURNS boolean
LANGUAGE sql STABLE
AS $$
    SELECT EXISTS (
        SELECT 1 FROM system.iam_bootstrap_state state
        JOIN system.role_assignments assignment ON assignment.principal_id = subject_id
        JOIN system.roles role ON role.id = assignment.role_id
        WHERE state.singleton AND state.status = 'completed' AND state.administrator_mode = 'simple'
          AND assignment.scope_type = 'platform' AND assignment.status = 'active'
          AND assignment.source_type = 'bootstrap' AND assignment.valid_until IS NULL
          AND assignment.valid_from <= statement_timestamp()
          AND role.status = 'active' AND role.role_key = 'platform.simple_administrator'
    );
$$;

CREATE FUNCTION system.validate_simple_administrator_assignment()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM system.roles WHERE id = NEW.role_id AND role_key = 'platform.simple_administrator') THEN
        PERFORM 1 FROM system.iam_bootstrap_state
          WHERE singleton AND administrator_mode = 'simple' AND status = 'prepared'
          FOR UPDATE;
        IF NOT FOUND OR NEW.scope_type <> 'platform' OR NEW.source_type <> 'bootstrap'
           OR NEW.valid_until IS NOT NULL
           OR EXISTS (SELECT 1 FROM system.role_assignments WHERE role_id = NEW.role_id) THEN
            RAISE EXCEPTION 'simple administrator must be assigned once by simple bootstrap' USING ERRCODE = '23514';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER trg_simple_platform_administrator_insert
BEFORE INSERT ON system.role_assignments
FOR EACH ROW EXECUTE FUNCTION system.validate_simple_administrator_assignment();

CREATE OR REPLACE FUNCTION system.validate_context_selection_option()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
    target_ticket system.context_selection_tickets%ROWTYPE;
BEGIN
    SELECT * INTO target_ticket
    FROM system.context_selection_tickets
    WHERE id = NEW.ticket_id
    FOR UPDATE;

    IF target_ticket.consumed_at IS NOT NULL OR target_ticket.expires_at <= now() THEN
        RAISE EXCEPTION 'context selection ticket is not pending'
            USING ERRCODE = '23514';
    END IF;
    IF NEW.context_type = 'platform' AND (
        (target_ticket.assurance_level NOT IN ('aal2', 'aal3')
          AND NOT (target_ticket.assurance_level = 'aal1' AND system.is_simple_platform_administrator(target_ticket.principal_id)))
          OR NOT EXISTS (
            SELECT 1
            FROM system.role_assignments assignment
            WHERE assignment.principal_id = target_ticket.principal_id
              AND assignment.scope_type = 'platform'
              AND assignment.status = 'active'
              AND assignment.valid_from <= now()
              AND (assignment.valid_until IS NULL OR assignment.valid_until > now())
        )
    ) THEN
        RAISE EXCEPTION 'platform context option requires aal2 and an effective platform role'
            USING ERRCODE = '23514';
    END IF;
    IF NEW.context_type = 'tenant' AND NOT EXISTS (
        SELECT 1
        FROM system.tenant_memberships membership
        JOIN system.tenants tenant ON tenant.id = membership.tenant_id
        WHERE membership.id = NEW.tenant_membership_id
          AND membership.principal_id = target_ticket.principal_id
          AND membership.status = 'active'
          AND tenant.status = 'active'
          AND (membership.expires_at IS NULL OR membership.expires_at > now())
    ) THEN
        RAISE EXCEPTION 'tenant context option requires an active membership for the ticket principal'
            USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION system.validate_token_family()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
    target_principal system.principals%ROWTYPE;
BEGIN
    SELECT * INTO target_principal
    FROM system.principals
    WHERE id = NEW.principal_id
    FOR UPDATE;

    IF NEW.revoked_at IS NOT NULL
       OR target_principal.status <> 'active'
       OR NEW.issued_authorization_version <> target_principal.authorization_version THEN
        RAISE EXCEPTION 'token family requires an active principal at the current authorization version'
            USING ERRCODE = '23514';
    END IF;
    IF NEW.context_type = 'platform' THEN
        IF target_principal.principal_type = 'user' AND NEW.assurance_level NOT IN ('aal2', 'aal3')
           AND NOT (NEW.assurance_level = 'aal1' AND NEW.auth_type = 'first_party' AND NEW.client_id = 'addp-web'
                    AND system.is_simple_platform_administrator(NEW.principal_id)) THEN
            RAISE EXCEPTION 'platform user token family requires aal2'
                USING ERRCODE = '23514';
        END IF;
        IF NOT EXISTS (
            SELECT 1
            FROM system.role_assignments assignment
            WHERE assignment.principal_id = NEW.principal_id
              AND assignment.scope_type = 'platform'
              AND assignment.status = 'active'
              AND assignment.valid_from <= now()
              AND (assignment.valid_until IS NULL OR assignment.valid_until > now())
        ) THEN
            RAISE EXCEPTION 'platform token family requires an effective platform role'
                USING ERRCODE = '23514';
        END IF;
    ELSIF NOT EXISTS (
        SELECT 1
        FROM system.tenant_memberships membership
        JOIN system.tenants tenant ON tenant.id = membership.tenant_id
        WHERE membership.id = NEW.tenant_membership_id
          AND membership.principal_id = NEW.principal_id
          AND membership.status = 'active'
          AND tenant.status = 'active'
          AND (membership.expires_at IS NULL OR membership.expires_at > now())
    ) THEN
        RAISE EXCEPTION 'tenant token family requires an active membership for the principal'
            USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;

INSERT INTO system.roles
    (role_key, role_type, name_i18n_key, description_i18n_key, allowed_scope_types, allowed_principal_types, immutable)
VALUES
    ('platform.simple_administrator', 'platform_builtin', 'roles.platform.simple_administrator.name', 'roles.platform.simple_administrator.description', ARRAY['platform']::text[], ARRAY['user']::text[], true);

INSERT INTO system.role_permissions (role_id, permission_id, source_type)
SELECT role.id, permission.id, 'product'
FROM system.roles role
JOIN system.permissions permission ON permission.permission_key IN (
    'agent.configuration.read',
    'agent.configuration.update',
    'audit.event.read',
    'copilot.configuration.read',
    'copilot.configuration.update',
    'develop.configuration.read',
    'develop.configuration.update',
    'iam.local_account.reset',
    'iam.mfa_credential.reset',
    'iam.security_policy.read',
    'iam.security_policy.update',
    'iam.user.create',
    'iam.user.reactivate',
    'iam.user.read',
    'iam.user.suspend',
    'iam.user.update',
    'inference.deployment.create',
    'inference.deployment.delete',
    'inference.deployment.execute',
    'inference.deployment.read',
    'inference.deployment.update',
    'inference.profile.create',
    'inference.profile.read',
    'inference.profile.update',
    'inference.provider.create',
    'inference.provider.delete',
    'inference.provider.read',
    'inference.provider.update',
    'inference.provider_credential.update',
    'manager.configuration.read',
    'manager.configuration.update',
    'monitor.configuration.read',
    'monitor.configuration.update',
    'monitor.http_observation.read',
    'monitor.log_pipeline.read',
    'monitor.log_pipeline.update',
    'monitor.monitoring_target.create',
    'monitor.monitoring_target.delete',
    'monitor.monitoring_target.read',
    'monitor.monitoring_target.update',
    'monitor.platform_alert.read',
    'monitor.platform_alert.update',
    'monitor.platform_alert_notification.read',
    'monitor.platform_alert_notification.update',
    'monitor.platform_http_rule.create',
    'monitor.platform_http_rule.delete',
    'monitor.platform_http_rule.read',
    'monitor.platform_http_rule.update',
    'monitor.platform_resource_rule.create',
    'monitor.platform_resource_rule.delete',
    'monitor.platform_resource_rule.read',
    'monitor.platform_resource_rule.update',
    'monitor.platform_service_availability_rule.create',
    'monitor.platform_service_availability_rule.delete',
    'monitor.platform_service_availability_rule.read',
    'monitor.platform_service_availability_rule.update',
    'monitor.resource_observation.read',
    'monitor.trace.read',
    'ontology.platform_definition.read',
    'platform.engine_deployment.create',
    'platform.engine_deployment.read',
    'platform.engine_deployment.update',
    'platform.host_node.create',
    'platform.host_node.read',
    'platform.host_node.update',
    'platform.module.read',
    'platform.module.update',
    'platform.module_log.read',
    'platform.tenant.close',
    'platform.tenant.create',
    'platform.tenant.initialize',
    'platform.tenant.read',
    'platform.tenant.restore',
    'platform.tenant.suspend',
    'platform.tenant.update',
    'service.configuration.read',
    'service.configuration.update',
    'standard.unit.create',
    'standard.unit.delete',
    'standard.unit.read',
    'standard.unit.update',
    'system.engine_raster_policy.read',
    'system.engine_raster_policy.update',
    'system.format_release.update',
    'system.infra_configuration.read',
    'system.infra_configuration.update',
    'transfer.configuration.read',
    'transfer.configuration.update'
)
WHERE role.role_key = 'platform.simple_administrator';

COMMIT;
