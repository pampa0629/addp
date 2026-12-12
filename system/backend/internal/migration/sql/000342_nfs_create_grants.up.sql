BEGIN;

-- Node identity and shape are checked by the existing Catalog path constraints.
-- System checks the NFS engine and Meta node before issuance.
ALTER TABLE system.engine_access_grants
 DROP CONSTRAINT engine_access_grant_action,
 ADD CONSTRAINT engine_access_grant_action CHECK ((
   action IN ('read','metadata_read') OR
   (action='create' AND approval_mode='independent' AND recipient_type='user'
    AND expiry_mode='at_time' AND node_recursive IS FALSE
    AND catalog_path->'segments'->(-1)->>'kind'='directory')
 ) IS TRUE);

ALTER TABLE system.develop_file_create_approvals
 ADD COLUMN create_grant_request_id uuid;

COMMIT;
