BEGIN;

-- One immutable origin per action. A read withdrawal never cascades to writes.
ALTER TABLE system.engine_access_grants
 ADD COLUMN creator_origin_id uuid REFERENCES system.engine_access_grants(request_id),
 ADD CONSTRAINT creator_grant_origin CHECK ((
   (approval_mode='table_creator' AND creator_origin_id IS NOT NULL AND recipient_type='user'
    AND recipient_id=operator_principal_id AND node_recursive IS NULL AND expiry_mode='until_revoked'
    AND expires_at IS NULL AND action IN ('insert','update','delete','overwrite','alter_schema','drop'))
   OR (approval_mode<>'table_creator' AND creator_origin_id IS NULL)
 ) IS TRUE),
 DROP CONSTRAINT engine_access_grant_origin,
 ADD CONSTRAINT engine_access_grant_origin CHECK(
 (approval_mode='catalog' AND catalog_request_id=request_id AND catalog_request_id IS NOT NULL AND reason IS NULL) OR
 (approval_mode='independent' AND catalog_request_id IS NULL AND reason IS NOT NULL AND reason=btrim(reason) AND length(reason) BETWEEN 1 AND 2000) OR
 (approval_mode IN ('task_production','upload_creation','table_creator') AND catalog_request_id IS NULL AND reason IS NULL)),
 DROP CONSTRAINT engine_access_grant_action,
 ADD CONSTRAINT engine_access_grant_action CHECK ((
   action IN ('read','metadata_read') OR
   (action='create' AND approval_mode='independent' AND recipient_type='user'
    AND expiry_mode='at_time' AND node_recursive IS FALSE
    AND catalog_path->'segments'->(-1)->>'kind'='directory') OR
   (approval_mode IN ('independent','table_creator') AND metadata_target IS NULL AND file_composition IS NULL AND scope_boundary IS NULL
    AND catalog_path->'segments'->0->>'term'='server'
    AND recipient_type IN ('user','department','project_group') AND action IN ('insert','update','delete','overwrite','create','alter_schema','drop')
    AND (jsonb_array_length(catalog_path->'segments')=1 OR catalog_path->'segments'->1->>'term' IN ('schema','database'))
    AND ((node_recursive IS TRUE AND jsonb_array_length(catalog_path->'segments') IN (1,2)) OR
         (node_recursive IS NULL AND action<>'create' AND jsonb_array_length(catalog_path->'segments')=3
          AND catalog_path->'segments'->2->>'term'='table')))
 ) IS TRUE);

CREATE UNIQUE INDEX idx_creator_grant_action ON system.engine_access_grants(creator_origin_id,action)
 WHERE creator_origin_id IS NOT NULL;

CREATE OR REPLACE FUNCTION system.guard_source_grant_relation() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF NEW.approval_mode='table_creator' AND NOT EXISTS (
  SELECT 1 FROM system.engine_access_grants p WHERE p.request_id=NEW.creator_origin_id
   AND p.approval_mode='task_production' AND p.action='read' AND p.tenant_id=NEW.tenant_id
   AND p.engine_id=NEW.engine_id AND p.catalog_path=NEW.catalog_path AND p.item_fingerprint=NEW.item_fingerprint
   AND p.recipient_id=NEW.recipient_id AND p.operator_membership_id=NEW.operator_membership_id
   AND p.operator_authorization_version=NEW.operator_authorization_version
 ) THEN
  RAISE EXCEPTION 'creator grant requires its original production' USING ERRCODE='23514',CONSTRAINT='creator_grant_origin';
 END IF;
 PERFORM pg_advisory_xact_lock(hashtextextended('source_grant_relation|' || jsonb_build_array(
  NEW.tenant_id,NEW.engine_id,NEW.catalog_path,NEW.node_recursive,NEW.recipient_type,NEW.recipient_id,NEW.action)::text,0));
 IF EXISTS (SELECT 1 FROM system.engine_access_grants g WHERE g.request_id<>NEW.request_id
  AND g.tenant_id=NEW.tenant_id AND g.engine_id=NEW.engine_id AND g.catalog_path=NEW.catalog_path
  AND g.creator_origin_id IS NOT DISTINCT FROM NEW.creator_origin_id
  AND g.node_recursive IS NOT DISTINCT FROM NEW.node_recursive AND g.recipient_type=NEW.recipient_type
  AND g.recipient_id=NEW.recipient_id AND g.action=NEW.action AND g.granted_at<=clock_timestamp()
  AND (g.expires_at IS NULL OR g.expires_at>clock_timestamp())
  AND NOT EXISTS(SELECT 1 FROM system.engine_access_grant_revocations r WHERE r.request_id=g.request_id)) THEN
  RAISE EXCEPTION 'source authorization relation already exists; withdraw before changing expiry'
   USING ERRCODE='23505',CONSTRAINT='engine_access_grant_relation_exists';
 END IF;
 RETURN NEW;
END;
$$;
COMMIT;
