CREATE TRIGGER IF NOT EXISTS trg_tenants_require_administrator_after_update
AFTER UPDATE ON tenants FOR EACH ROW
BEGIN
    IF NEW.initialized_at IS NOT NULL AND NEW.status <> 'closed'
       AND (OLD.initialized_at IS NULL OR OLD.status = 'closed') THEN
        CALL require_tenant_administrator(NEW.id, NULL, NULL);
    END IF;
{{if not .NativeMySQL}}    IF NOT (NEW.initialized_at <=> OLD.initialized_at) OR NEW.status<>OLD.status THEN
        CALL lock_iam_tenant_administration(NEW.id);
        UPDATE iam_tenant_administration_guard SET generation=generation+1 WHERE tenant_id=NEW.id;
    END IF;
{{end}}END
