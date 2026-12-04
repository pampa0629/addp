CREATE TRIGGER IF NOT EXISTS trg_tenants_require_administrator_after_insert
AFTER INSERT ON tenants FOR EACH ROW
BEGIN
{{if not .NativeMySQL}}    INSERT INTO iam_tenant_administration_guard (tenant_id,generation) VALUES (NEW.id,1);
{{end}}    IF NEW.initialized_at IS NOT NULL AND NEW.status <> 'closed' THEN
        CALL require_tenant_administrator(NEW.id, NULL, NULL);
    END IF;
END
