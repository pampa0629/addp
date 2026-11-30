INSERT INTO system.permissions(permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
VALUES ('transfer.cdc_target.approve','transfer','approve','high',ARRAY['tenant']::text[],true,false,'active','permissions.transfer.cdc_target.approve.name','permissions.transfer.cdc_target.approve.description');
