BEGIN;

-- No implicit assignment to existing administrators or readers.
INSERT INTO system.permissions (permission_key,owner_module,action,risk_level,delegable,allowed_scope_types,
    tenant_customizable,name_i18n_key,description_i18n_key,status)
VALUES ('system.engine_access_grant.approve','system','approve','high',false,ARRAY['tenant']::text[],true,
    'permissions.system.engine_access_grant.approve.name','permissions.system.engine_access_grant.approve.description','active');

ALTER TABLE system.engine_access_grants
 DROP CONSTRAINT engine_access_grant_action,
 ADD CONSTRAINT engine_access_grant_action CHECK ((
   action IN ('read','metadata_read') OR
   (action='create' AND approval_mode='independent' AND recipient_type='user'
    AND expiry_mode='at_time' AND node_recursive IS FALSE
    AND catalog_path->'segments'->(-1)->>'kind'='directory') OR
   (approval_mode='independent' AND metadata_target IS NULL AND file_composition IS NULL AND scope_boundary IS NULL
    AND catalog_path->'segments'->0->>'term'='server'
    AND recipient_type IN ('user','department','project_group') AND action IN ('insert','update','delete','overwrite','create','alter_schema','drop')
    AND (jsonb_array_length(catalog_path->'segments')=1 OR catalog_path->'segments'->1->>'term' IN ('schema','database'))
    AND ((node_recursive IS TRUE AND jsonb_array_length(catalog_path->'segments') IN (1,2)) OR
         (node_recursive IS NULL AND action<>'create' AND jsonb_array_length(catalog_path->'segments')=3
          AND catalog_path->'segments'->2->>'term'='table')))
 ) IS TRUE);
COMMIT;
