CREATE PROCEDURE system.create_iam_tenant(
    IN tenant_code LONGTEXT,
    IN tenant_name LONGTEXT,
    IN tenant_description LONGTEXT
)
SQL SECURITY DEFINER
MODIFIES SQL DATA
BEGIN
    SAVEPOINT addp_iam_create_tenant;
    RELEASE SAVEPOINT addp_iam_create_tenant;

    INSERT INTO tenants (code,name,description) VALUES (tenant_code,tenant_name,tenant_description);
    SELECT LAST_INSERT_ID();
END
