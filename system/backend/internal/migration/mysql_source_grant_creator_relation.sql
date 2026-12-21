CREATE TRIGGER IF NOT EXISTS source_grant_creator_relation
BEFORE INSERT ON engine_access_grants FOR EACH ROW
BEGIN
    IF NEW.approval_mode='table_creator' AND NOT EXISTS (
        SELECT 1 FROM engine_access_grants p JOIN engine_access_initial_grant_outcomes o
          ON o.grant_request_id=p.request_id AND o.tenant_id=p.tenant_id AND o.producer_owner=p.producer_owner
          AND o.execution_id=p.production_execution_id AND o.result_id=p.production_result_id
        WHERE p.request_id=NEW.creator_origin_id AND p.producer_owner='transfer'
          AND p.approval_mode='task_production' AND p.action='read'
          AND p.tenant_id=NEW.tenant_id AND p.engine_id=NEW.engine_id AND p.catalog_path=NEW.catalog_path
          AND p.item_fingerprint=NEW.item_fingerprint AND p.boundary_hash<>NEW.boundary_hash
          AND p.recipient_id=NEW.recipient_id AND p.operator_membership_id=NEW.operator_membership_id
          AND p.operator_authorization_version=NEW.operator_authorization_version
    ) THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='creator grant requires its original production';
    END IF;
    INSERT INTO engine_access_target_locks(target_key) VALUES (UNHEX(SHA2(CAST(JSON_ARRAY('source_grant_relation',
        NEW.tenant_id,NEW.engine_id,NEW.catalog_path,NEW.node_recursive,NEW.recipient_type,NEW.recipient_id,NEW.action)
        AS CHAR CHARACTER SET utf8mb4),256))) ON DUPLICATE KEY UPDATE lock_marker=0;
    IF NEW.approval_mode<>'table_creator' AND EXISTS (SELECT 1 FROM engine_access_grants g WHERE g.request_id<>NEW.request_id
        AND g.tenant_id=NEW.tenant_id AND g.engine_id=NEW.engine_id AND g.catalog_path=NEW.catalog_path
        AND g.node_recursive<=>NEW.node_recursive AND g.recipient_type=NEW.recipient_type AND g.recipient_id=NEW.recipient_id
        AND g.approval_mode<>'table_creator' AND g.action=NEW.action AND g.granted_at<=SYSDATE(6) AND (g.expires_at IS NULL OR g.expires_at>SYSDATE(6))
        AND NOT EXISTS (SELECT 1 FROM engine_access_grant_revocations r WHERE r.request_id=g.request_id FOR SHARE)
        FOR SHARE) THEN
        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='engine_access_grant_relation_exists';
    END IF;
END
