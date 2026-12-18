BEGIN;

INSERT INTO system.permissions (permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
SELECT k,m,a,'medium',ARRAY['tenant']::text[],false,false,'active','permissions.'||k||'.name','permissions.'||k||'.description'
FROM (VALUES
    ('develop.detection_execution.read','develop','read'),
    ('inference.detection_profile.read','inference','read'),
    ('inference.oriented_detection.execute','inference','execute')
) AS x(k,m,a);

DO $$
DECLARE affected integer;
BEGIN
    INSERT INTO system.role_permissions (role_id, permission_id, source_type)
    SELECT r.id,p.id,'product' FROM (VALUES
        ('tenant.inference_runtime', 'develop.detection_execution.read'),
        ('tenant.develop_runtime', 'inference.detection_profile.read'),
        ('tenant.ai_workflow_runtime', 'inference.oriented_detection.execute')
    ) AS x(role_key, permission_key)
    JOIN system.roles r ON r.role_key=x.role_key AND r.tenant_id IS NULL AND r.status='active'
    JOIN system.permissions p ON p.permission_key=x.permission_key;
    GET DIAGNOSTICS affected = ROW_COUNT;
    IF affected <> 3 THEN RAISE EXCEPTION 'missing detection runtime role'; END IF;
END $$;

UPDATE system.refresh_token_families f
SET revoked_at=now(), revoked_reason='authorization_catalog_changed', updated_at=now()
WHERE f.revoked_at IS NULL AND EXISTS (
    SELECT 1 FROM system.role_assignments a JOIN system.roles r ON r.id=a.role_id
    WHERE a.principal_id=f.principal_id AND a.status='active' AND r.tenant_id IS NULL
      AND r.role_key IN ('tenant.ai_workflow_runtime','tenant.inference_runtime','tenant.develop_runtime')
);

COMMIT;
