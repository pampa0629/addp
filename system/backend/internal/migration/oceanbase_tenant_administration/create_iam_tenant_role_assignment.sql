CREATE PROCEDURE system.create_iam_tenant_role_assignment(
    IN target_tenant BIGINT,
    IN target_principal BIGINT,
    IN target_role BIGINT,
    IN assignment_source VARCHAR(16),
    IN assignment_valid_from DATETIME(6),
    IN assignment_valid_until DATETIME(6),
    IN actor_id BIGINT,
    IN assignment_reason TEXT
)
SQL SECURITY DEFINER
MODIFIES SQL DATA
BEGIN
    DECLARE target_status VARCHAR(16) DEFAULT NULL;
    DECLARE initialized DATETIME(6) DEFAULT NULL;
    DECLARE CONTINUE HANDLER FOR NOT FOUND SET target_status = NULL;

    SAVEPOINT addp_iam_initial_role;
    RELEASE SAVEPOINT addp_iam_initial_role;

    SELECT status,initialized_at INTO target_status,initialized FROM tenants
    WHERE id=target_tenant FOR UPDATE;
    IF target_status IS NULL OR target_status<>'active' OR NOT EXISTS (
        SELECT 1 FROM roles role
        JOIN tenant_memberships member ON member.tenant_id=target_tenant AND member.principal_id=target_principal
        WHERE role.id=target_role AND member.status='active'
          AND (member.expires_at IS NULL OR member.expires_at>assignment_valid_from)
          AND (assignment_valid_until IS NULL OR (assignment_valid_until>assignment_valid_from
                AND role.role_key<>'tenant.administrator'))
          AND ((initialized IS NULL AND member.source_type=assignment_source
                AND role.role_type='tenant_builtin' AND role.tenant_id IS NULL
                AND ((assignment_source='manual' AND role.role_key='tenant.administrator') OR
                     (assignment_source='bootstrap' AND EXISTS (SELECT 1 FROM service_principals service
                       WHERE service.id=target_principal AND service.owner_scope='platform'
                         AND service.name LIKE 'addp-%'
                         AND role.role_key=CONCAT('tenant.',REPLACE(SUBSTRING(service.name,6),'-','_'),'_runtime')))))
               OR (initialized IS NOT NULL AND assignment_source='manual'
                   AND NOT EXISTS (SELECT 1 FROM service_principals service WHERE service.id=target_principal
                     AND (service.owner_scope<>'tenant' OR service.owner_tenant_id<>target_tenant))))
    ) THEN
        SIGNAL SQLSTATE '45000' SET MYSQL_ERRNO=30002, MESSAGE_TEXT='invalid tenant role assignment';
    END IF;

    INSERT INTO role_assignments (principal_id,role_id,scope_type,tenant_id,valid_from,valid_until,source_type,created_by_principal_id,grant_reason)
    VALUES (target_principal,target_role,'tenant',target_tenant,assignment_valid_from,assignment_valid_until,assignment_source,actor_id,assignment_reason);
    SELECT LAST_INSERT_ID();
END
