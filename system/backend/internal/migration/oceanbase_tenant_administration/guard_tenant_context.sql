CREATE TRIGGER IF NOT EXISTS trg_tenants_guard_context
BEFORE UPDATE ON tenants FOR EACH ROW
BEGIN
    IF NEW.status<>OLD.status OR NOT (NEW.initialized_at <=> OLD.initialized_at) THEN
        CALL lock_iam_tenant_context_writer(OLD.id);
    END IF;
END
