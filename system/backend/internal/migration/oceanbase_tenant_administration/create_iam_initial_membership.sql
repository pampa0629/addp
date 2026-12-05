CREATE PROCEDURE system.create_iam_initial_membership(
    IN target_tenant BIGINT,
    IN target_principal BIGINT,
    IN membership_source VARCHAR(16),
    IN membership_joined_at DATETIME(6),
    IN actor_id BIGINT
)
SQL SECURITY DEFINER
MODIFIES SQL DATA
BEGIN
    DECLARE target_status VARCHAR(16) DEFAULT NULL;
    DECLARE CONTINUE HANDLER FOR NOT FOUND SET target_status = NULL;

    SAVEPOINT addp_iam_initial_member;
    RELEASE SAVEPOINT addp_iam_initial_member;

    SELECT status INTO target_status FROM tenants
    WHERE id=target_tenant AND initialized_at IS NULL FOR UPDATE;
    IF target_status IS NULL OR target_status<>'active' OR NOT (
        (membership_source='manual' AND EXISTS (SELECT 1 FROM principals
            WHERE id=target_principal AND principal_type='user' AND status='active')
          AND NOT EXISTS (SELECT 1 FROM role_assignments
            WHERE principal_id=target_principal AND scope_type='platform' AND status='active'
              AND valid_from<=membership_joined_at AND (valid_until IS NULL OR valid_until>membership_joined_at)))
        OR (membership_source='bootstrap' AND EXISTS (SELECT 1 FROM service_principals
            WHERE id=target_principal AND owner_scope='platform'))
    ) THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30002, MESSAGE_TEXT='invalid initial tenant membership';
    END IF;

    INSERT INTO tenant_memberships (tenant_id,principal_id,source_type,joined_at,created_by_principal_id)
    VALUES (target_tenant,target_principal,membership_source,membership_joined_at,actor_id);
    SELECT LAST_INSERT_ID();
END
