package migration

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"time"

	commonauth "github.com/addp/common/authorization"
	"github.com/addp/common/infra/database"
	"gorm.io/gorm"
)

// Versioned installation data for the platform clients, independent of tenant setup.
//
//go:embed mysql_iam_v14.json
var mysqlIAMMachineCatalogV14 []byte

//go:embed mysql_iam_v15.json
var mysqlIAMTenantCatalogV15 []byte

//go:embed mysql_iam_v16.json
var mysqlIAMAdministratorCatalogV16 []byte

//go:embed mysql_iam_v17.json
var mysqlIAMFunctionalRolesV17 []byte

//go:embed mysql_iam_v38.json
var mysqlIAMTransferCDCWorkerV38 []byte

//go:embed mysql_iam_v40.json
var mysqlIAMAdministratorModeV40 []byte

//go:embed mysql_iam_v44.json
var mysqlIAMAIWorkflowV44 []byte

type platformMachine struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	Role        string `json:"role"`
	Reason      string `json:"reason"`
}

type machineCatalog struct {
	Permissions []commonauth.PermissionDescriptor
	Roles       []commonauth.BuiltinRoleDescriptor
	Services    []platformMachine
}

var platformAdministratorRoles = []string{"platform.system_administrator", "platform.security_administrator", "platform.audit_administrator"}

//go:embed mysql_iam_v45.json
var mysqlIAMSemanticV45 []byte

//go:embed mysql_iam_v46.json
var mysqlIAMDetectionV46 []byte

//go:embed mysql_iam_v49.json
var mysqlIAMTableWriteV49 []byte

//go:embed mysql_iam_v50.json
var mysqlIAMKnowledgeV50 []byte

//go:embed mysql_iam_v51.json
var mysqlIAMPromptV51 []byte

//go:embed mysql_iam_v52.json
var mysqlIAMKnowledgeRegistryV52 []byte

//go:embed mysql_iam_v56.json
var mysqlIAMAPIConsumerCredentialV56 []byte

//go:embed mysql_iam_v58.json
var mysqlIAMAIUserV58 []byte

func installMySQLIAMCatalog(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough57(tx, from); err != nil || from >= 58 {
		return err
	}
	// Publish the existing AI role without assigning it to any principal.
	return installMySQLCatalogRevision(tx, mysqlIAMAIUserV58)
}

func installMySQLIAMCatalogThrough57(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough56(tx, from); err != nil || from >= 57 {
		return err
	}
	result := tx.Exec(`INSERT INTO role_permissions(role_id,permission_id,source_type)
 SELECT r.id,p.id,'product' FROM roles r JOIN permissions p
 ON p.permission_key='system.execution_authorization.execute' AND p.status='active'
 WHERE r.tenant_id IS NULL AND r.role_key='tenant.knowledge_runtime' AND r.status='active'`)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("expected one Knowledge execution binding, got %d", result.RowsAffected)
	}
	return nil
}

func installMySQLIAMCatalogThrough56(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough55(tx, from); err != nil || from >= 56 {
		return err
	}
	if err := installMySQLCatalogRevision(tx, mysqlIAMAPIConsumerCredentialV56); err != nil {
		return err
	}
	// The role_permissions insert trigger advances active holders' authorization versions.
	result := tx.Exec(`INSERT INTO role_permissions (role_id,permission_id,source_type)
		SELECT r.id,p.id,'product' FROM roles r
		JOIN permissions p ON p.permission_key='iam.api_consumer_credential.update' AND p.status='active'
		WHERE r.tenant_id IS NULL AND r.role_key='tenant.administrator'
		  AND r.role_type='tenant_builtin' AND r.status='active'`)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("expected one tenant administrator API consumer credential update binding, got %d", result.RowsAffected)
	}
	return nil
}

func installMySQLIAMCatalogThrough55(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough51(tx, from); err != nil {
		return err
	}
	if from < 52 {
		if err := installMySQLCatalogRevision(tx, mysqlIAMKnowledgeRegistryV52); err != nil {
			return err
		}
		// The runtime already exists in v50 and the publisher role in v14.
		for _, binding := range [][3]string{
			{"addp-knowledge", "platform.knowledge_runtime", "built-in Knowledge registry runtime"},
			{"addp-knowledge-publisher", "platform.module_publisher", "Publish this module declaration"},
		} {
			// Use VALUES so OceanBase assignment triggers can lock their own tables.
			var principalID, roleID int64
			if err := tx.Raw(`SELECT s.id,r.id FROM service_principals s
            JOIN roles r ON r.role_key=? AND r.tenant_id IS NULL AND r.status='active'
            WHERE s.name=? AND s.owner_scope='platform'`, binding[1], binding[0]).Row().Scan(&principalID, &roleID); err != nil {
				return fmt.Errorf("resolve %s: %w", binding[0], err)
			}
			if err := tx.Exec(`INSERT INTO role_assignments (principal_id,role_id,scope_type,source_type,grant_reason)
            VALUES (?,?,'platform','bootstrap',?)`, principalID, roleID, binding[2]).Error; err != nil {
				return fmt.Errorf("assign %s: %w", binding[0], err)
			}
		}
	}
	if from < 53 {
		result := tx.Exec(`INSERT INTO role_permissions (role_id,permission_id,source_type)
            SELECT r.id,p.id,'product' FROM roles r JOIN permissions p
            ON p.permission_key IN ('security.protection_projection.read','security.protection_projection.update')
            WHERE r.tenant_id IS NULL AND r.role_key='tenant.knowledge_runtime' AND r.status='active' AND p.status='active'
            ON DUPLICATE KEY UPDATE source_type=VALUES(source_type)`)
		if result.Error != nil {
			return result.Error
		}
		var count int64
		if err := tx.Raw(`SELECT COUNT(*) FROM role_permissions rp
            JOIN roles r ON r.id=rp.role_id JOIN permissions p ON p.id=rp.permission_id
            WHERE r.tenant_id IS NULL AND r.role_key='tenant.knowledge_runtime'
              AND p.permission_key IN ('security.protection_projection.read','security.protection_projection.update')`).Scan(&count).Error; err != nil {
			return err
		}
		if count != 2 {
			return fmt.Errorf("missing Knowledge protection runtime permissions")
		}
	}
	if from < 54 {
		result := tx.Exec(`INSERT INTO role_permissions (role_id,permission_id,source_type)
            SELECT r.id,p.id,'product' FROM roles r
            JOIN permissions p ON p.permission_key='asset.entry.read' AND p.status='active'
            LEFT JOIN role_permissions binding ON binding.role_id=r.id AND binding.permission_id=p.id
            WHERE r.tenant_id IS NULL AND r.role_key='tenant.administrator' AND r.status='active'
              AND binding.role_id IS NULL`)
		if result.Error != nil {
			return result.Error
		}
		var count int64
		if err := tx.Raw(`SELECT COUNT(*) FROM role_permissions rp
            JOIN roles r ON r.id=rp.role_id JOIN permissions p ON p.id=rp.permission_id
            WHERE r.tenant_id IS NULL AND r.role_key='tenant.administrator'
              AND p.permission_key='asset.entry.read'`).Scan(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("missing tenant administrator asset entry read permission")
		}
	}
	if from < 55 {
		result := tx.Exec(`INSERT INTO role_permissions (role_id,permission_id,source_type)
            SELECT r.id,p.id,'product' FROM roles r
            JOIN permissions p ON p.permission_key='system.engine_descriptor.read' AND p.status='active'
            LEFT JOIN role_permissions binding ON binding.role_id=r.id AND binding.permission_id=p.id
            WHERE r.tenant_id IS NULL AND r.role_key='tenant.geopython_runtime' AND r.status='active'
              AND binding.role_id IS NULL`)
		if result.Error != nil {
			return result.Error
		}
		var count int64
		if err := tx.Raw(`SELECT COUNT(*) FROM role_permissions rp
            JOIN roles r ON r.id=rp.role_id JOIN permissions p ON p.id=rp.permission_id
            WHERE r.tenant_id IS NULL AND r.role_key='tenant.geopython_runtime'
              AND p.permission_key='system.engine_descriptor.read'`).Scan(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("missing GeoPython engine descriptor read permission")
		}
	}
	return installMySQLIAMCatalogThrough53(tx, from)
}

func installMySQLIAMCatalogThrough53(tx *gorm.DB, from int64) error {
	if from >= 53 {
		return nil
	}
	for _, permission := range [][2]string{
		{"service.resource_grant.create", "create"},
		{"service.resource_grant.revoke", "revoke"},
	} {
		if err := tx.Exec(`INSERT INTO permissions(permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
 VALUES (?,?,?, 'high', JSON_ARRAY('tenant'), false, false, 'active', ?, ?)
 ON DUPLICATE KEY UPDATE owner_module=VALUES(owner_module), action=VALUES(action), risk_level=VALUES(risk_level), allowed_scope_types=VALUES(allowed_scope_types), tenant_customizable=VALUES(tenant_customizable), delegable=VALUES(delegable), status=VALUES(status), name_i18n_key=VALUES(name_i18n_key), description_i18n_key=VALUES(description_i18n_key)`, permission[0], "service", permission[1], "permissions."+permission[0]+".name", "permissions."+permission[0]+".description").Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions(role_id,permission_id,source_type)
 SELECT r.id,p.id,'product' FROM roles r JOIN permissions p ON p.permission_key=?
 WHERE r.tenant_id IS NULL AND r.role_key='tenant.asset_runtime' AND r.status='active'
 ON DUPLICATE KEY UPDATE source_type=VALUES(source_type)`, permission[0]).Error; err != nil {
			return err
		}
	}
	return tx.Exec(`UPDATE principals p
 JOIN role_assignments a ON a.principal_id=p.id AND a.status='active'
 JOIN roles r ON r.id=a.role_id AND r.tenant_id IS NULL AND r.role_key='tenant.asset_runtime'
 SET p.authorization_version=p.authorization_version+1, p.updated_at=NOW()`).Error
}

func installMySQLIAMCatalogThrough51(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough50(tx, from); err != nil || from >= 51 {
		return err
	}
	if err := installMySQLCatalogRevision(tx, mysqlIAMPromptV51); err != nil {
		return err
	}
	return bindRecognitionPermissions(tx, [][2]string{
		{"tenant.inference_runtime", "develop.prompt_execution.read"},
		{"tenant.develop_runtime", "inference.prompt_profile.read"},
		{"tenant.ai_workflow_runtime", "inference.prompt_segment.execute"},
	})
}

func bindRecognitionPermissions(tx *gorm.DB, bindings [][2]string) error {
	for _, binding := range bindings {
		result := tx.Exec(`INSERT INTO role_permissions (role_id,permission_id,source_type)
            SELECT r.id,p.id,'product' FROM roles r JOIN permissions p ON p.permission_key=?
            WHERE r.tenant_id IS NULL AND r.role_key=? AND r.status='active'`, binding[1], binding[0])
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("missing recognition runtime role %s", binding[0])
		}
	}
	if err := tx.Exec(`UPDATE refresh_token_families f
        SET revoked_at=CURRENT_TIMESTAMP(6),revoked_reason='authorization_catalog_changed',updated_at=CURRENT_TIMESTAMP(6)
        WHERE f.revoked_at IS NULL AND EXISTS (
            SELECT 1 FROM role_assignments a JOIN roles r ON r.id=a.role_id
            WHERE a.principal_id=f.principal_id AND a.status='active' AND r.tenant_id IS NULL
              AND r.role_key IN ('tenant.ai_workflow_runtime','tenant.inference_runtime','tenant.develop_runtime'))`).Error; err != nil {
		return err
	}
	return nil
}
func installMySQLIAMCatalogThrough50(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough49(tx, from); err != nil || from >= 50 {
		return err
	}
	if err := installMySQLCatalogRevision(tx, mysqlIAMKnowledgeV50); err != nil {
		return err
	}
	if err := tx.Exec(`INSERT INTO tenant_memberships (tenant_id,principal_id,status,source_type,joined_at,created_by_principal_id)
SELECT t.id,s.id,'active','bootstrap',t.initialized_at,t.initialized_by_principal_id
FROM tenants t JOIN service_principals s ON s.name='addp-knowledge' AND s.owner_scope='platform'
WHERE t.initialized_at IS NOT NULL ORDER BY t.id`).Error; err != nil {
		return err
	}
	const insert = `INSERT INTO role_assignments (principal_id,role_id,scope_type,tenant_id,status,valid_from,source_type,grant_reason) `
	const source = ` FROM tenants t JOIN service_principals s ON s.name='addp-knowledge' AND s.owner_scope='platform'
JOIN roles r ON r.role_key='tenant.knowledge_runtime' AND r.tenant_id IS NULL
WHERE t.initialized_at IS NOT NULL`
	if !database.IsOceanBase(tx) {
		return tx.Exec(insert + `SELECT s.id,r.id,'tenant',t.id,'active',t.initialized_at,'bootstrap','built-in service runtime'` + source + " ORDER BY t.id").Error
	}
	// OceanBase rejects INSERT ... SELECT with 1442 when the assignment
	// triggers lock the same table. Keep their conflict and validity checks
	// on each VALUES insert, inside the migration completion transaction.
	const pageSize = 256
	var after int64
	for {
		var page []struct {
			PrincipalID, RoleID, TenantID int64
			InitializedAt                 time.Time
		}
		if err := tx.Raw(`SELECT s.id AS principal_id,r.id AS role_id,t.id AS tenant_id,t.initialized_at`+
			source+" AND t.id > ? ORDER BY t.id LIMIT ?", after, pageSize).Scan(&page).Error; err != nil {
			return err
		}
		for _, row := range page {
			if err := tx.Exec(insert+`VALUES (?,?,'tenant',?,'active',?,'bootstrap','built-in service runtime')`,
				row.PrincipalID, row.RoleID, row.TenantID, row.InitializedAt).Error; err != nil {
				return fmt.Errorf("assign Knowledge runtime for tenant %d: %w", row.TenantID, err)
			}
		}
		if len(page) < pageSize {
			return nil
		}
		after = page[len(page)-1].TenantID
	}
}

func installMySQLIAMCatalogThrough49(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough48(tx, from); err != nil || from >= 49 {
		return err
	}
	return installMySQLCatalogRevision(tx, mysqlIAMTableWriteV49)
}

func installMySQLIAMCatalogThrough48(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough47(tx, from); err != nil || from >= 48 {
		return err
	}
	if err := tx.Exec(`INSERT INTO permissions(permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
 VALUES ('service.query_access.update','service','update','high',JSON_ARRAY('tenant'),true,false,'active','permissions.service.query_access.update.name','permissions.service.query_access.update.description')`).Error; err != nil {
		return err
	}
	result := tx.Exec(`INSERT INTO role_permissions(role_id,permission_id,source_type)
 SELECT r.id,p.id,'product' FROM roles r JOIN permissions p ON p.permission_key='service.query_access.update'
 WHERE r.tenant_id IS NULL AND r.role_key='tenant.service_publisher' AND r.status='active'`)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("missing service publisher role")
	}
	return nil
}

func installMySQLIAMCatalogThrough47(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough45(tx, from); err != nil {
		return err
	}
	if from < 46 {
		if err := installMySQLCatalogRevision(tx, mysqlIAMDetectionV46); err != nil {
			return err
		}
		if err := bindRecognitionPermissions(tx, [][2]string{
			{"tenant.inference_runtime", "develop.detection_execution.read"},
			{"tenant.develop_runtime", "inference.detection_profile.read"},
			{"tenant.ai_workflow_runtime", "inference.oriented_detection.execute"},
		}); err != nil {
			return err
		}
	}
	return nil
}

func installMySQLIAMCatalogThrough45(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough44(tx, from); err != nil {
		return err
	}
	if from >= 45 {
		return nil
	}
	if err := installMySQLCatalogRevision(tx, mysqlIAMSemanticV45); err != nil {
		return err
	}
	for _, statement := range []string{`INSERT INTO role_permissions (role_id,permission_id,source_type)
SELECT r.id,p.id,'product' FROM roles r JOIN permissions p ON p.permission_key='inference.semantic_profile.read'
WHERE r.role_key='tenant.develop_runtime' AND r.tenant_id IS NULL`,
		`INSERT INTO tenant_memberships (tenant_id,principal_id,status,source_type,joined_at,created_by_principal_id)
SELECT t.id,s.id,'active','bootstrap',t.initialized_at,t.initialized_by_principal_id
FROM tenants t JOIN service_principals s ON s.name IN ('addp-ai-workflow','addp-inference') AND s.owner_scope='platform'
WHERE t.initialized_at IS NOT NULL ORDER BY t.id,s.id`,
		`INSERT INTO role_assignments (principal_id,role_id,scope_type,tenant_id,status,valid_from,source_type,grant_reason)
SELECT s.id,r.id,'tenant',t.id,'active',t.initialized_at,'bootstrap','built-in service runtime'
FROM tenants t JOIN service_principals s ON s.name IN ('addp-ai-workflow','addp-inference') AND s.owner_scope='platform'
JOIN roles r ON r.role_key=CASE s.name WHEN 'addp-ai-workflow' THEN 'tenant.ai_workflow_runtime' ELSE 'tenant.inference_runtime' END
    AND r.tenant_id IS NULL
WHERE t.initialized_at IS NOT NULL ORDER BY t.id,s.id`} {
		if err := tx.Exec(statement).Error; err != nil {
			return err
		}
	}
	return nil
}

func installMySQLIAMCatalogThrough44(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough43(tx, from); err != nil {
		return err
	}
	if from < 44 {
		return installMySQLCatalogRevision(tx, mysqlIAMAIWorkflowV44)
	}
	return nil
}

func installMySQLIAMCatalogThrough43(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough42(tx, from); err != nil {
		return err
	}
	if from < 43 {
		if err := tx.Exec(`INSERT INTO permissions (
    permission_key, owner_module, action, risk_level, allowed_scope_types,
    tenant_customizable, delegable, status, name_i18n_key, description_i18n_key
) VALUES
    ('iam.user_security_lock.create', 'system', 'create', 'high', JSON_ARRAY('platform'), false, false,
     'active', 'permissions.iam.user_security_lock.create.name', 'permissions.iam.user_security_lock.create.description'),
    ('iam.user_security_lock.release', 'system', 'release', 'high', JSON_ARRAY('platform'), false, false,
     'active', 'permissions.iam.user_security_lock.release.name', 'permissions.iam.user_security_lock.release.description')`).Error; err != nil {
			return err
		}
		return tx.Exec(`INSERT INTO role_permissions (role_id, permission_id, source_type)
SELECT r.id, p.id, 'product'
FROM roles r JOIN permissions p
    ON p.permission_key IN ('iam.user_security_lock.create', 'iam.user_security_lock.release')
WHERE r.role_key = 'platform.security_administrator' AND r.role_type = 'platform_builtin'
  AND r.tenant_id IS NULL AND r.status = 'active'`).Error
	}
	return nil
}

func installMySQLIAMCatalogThrough42(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough41(tx, from); err != nil {
		return err
	}
	if from < 42 {
		if err := tx.Exec(`INSERT INTO permissions(permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
VALUES ('service.application_access.update','service','update','high',JSON_ARRAY('tenant'),true,false,'active','permissions.service.application_access.update.name','permissions.service.application_access.update.description'),
       ('system.service_application_access.execute','system','execute','high',JSON_ARRAY('tenant'),false,false,'active','permissions.system.service_application_access.execute.name','permissions.system.service_application_access.execute.description')`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions(role_id,permission_id,source_type)
SELECT r.id,p.id,'product' FROM roles r JOIN permissions p
ON (r.role_key='tenant.service_publisher' AND p.permission_key='service.application_access.update')
OR (r.role_key='tenant.service_runtime' AND p.permission_key='system.service_application_access.execute')
WHERE r.tenant_id IS NULL`).Error; err != nil {
			return err
		}
	}
	return nil
}

func installMySQLIAMCatalogThrough41(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough40(tx, from); err != nil {
		return err
	}
	if from < 41 {
		if err := tx.Exec(`INSERT INTO permissions(permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
VALUES ('service.map_access.update','service','update','high',JSON_ARRAY('tenant'),true,false,'active','permissions.service.map_access.update.name','permissions.service.map_access.update.description'),
       ('system.service_map_access.execute','system','execute','low',JSON_ARRAY('tenant'),false,false,'active','permissions.system.service_map_access.execute.name','permissions.system.service_map_access.execute.description')`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions(role_id,permission_id,source_type)
SELECT r.id,p.id,'product' FROM roles r JOIN permissions p
ON (r.role_key='tenant.service_publisher' AND p.permission_key='service.map_access.update')
OR (r.role_key='tenant.service_runtime' AND p.permission_key='system.service_map_access.execute')
WHERE r.tenant_id IS NULL`).Error; err != nil {
			return err
		}
	}
	return nil
}

func installMySQLIAMCatalogThrough40(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough38(tx, from); err != nil {
		return err
	}
	if from < 39 {
		if err := tx.Exec(`INSERT INTO permissions(permission_key, owner_module, action, risk_level, allowed_scope_types, tenant_customizable, delegable, status, name_i18n_key, description_i18n_key)
VALUES ('system.format_release.update', 'system', 'update', 'high', JSON_ARRAY('platform'), false, false, 'active', 'permissions.system.format_release.update.name', 'permissions.system.format_release.update.description')`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions(role_id, permission_id, source_type)
SELECT r.id, p.id, 'product' FROM roles r JOIN permissions p ON p.permission_key = 'system.format_release.update'
WHERE r.role_key = 'platform.system_administrator' AND r.tenant_id IS NULL`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO permissions(permission_key, owner_module, action, risk_level, allowed_scope_types, tenant_customizable, delegable, status, name_i18n_key, description_i18n_key)
VALUES ('system.format_activation.update', 'system', 'update', 'high', JSON_ARRAY('tenant'), false, false, 'active', 'permissions.system.format_activation.update.name', 'permissions.system.format_activation.update.description')`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions(role_id, permission_id, source_type)
SELECT r.id, p.id, 'product' FROM roles r JOIN permissions p ON p.permission_key = 'system.format_activation.update'
WHERE r.role_key = 'tenant.administrator' AND r.tenant_id IS NULL`).Error; err != nil {
			return err
		}
	}
	if from < 40 {
		return installMySQLCatalogRevision(tx, mysqlIAMAdministratorModeV40)
	}
	return nil
}

func installMySQLIAMCatalogThrough38(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough37(tx, from); err != nil {
		return err
	}
	if from < 38 {
		if err := installMySQLCatalogRevision(tx, mysqlIAMTransferCDCWorkerV38); err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO tenant_memberships (tenant_id, principal_id, status, source_type, joined_at, created_by_principal_id)
SELECT t.id,s.id,'active','bootstrap',t.initialized_at,t.initialized_by_principal_id
FROM tenants t JOIN service_principals s ON s.name='addp-transfer-continuous-worker'
WHERE t.initialized_at IS NOT NULL ORDER BY t.id`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_assignments (principal_id, role_id, scope_type, tenant_id, status, valid_from, source_type, grant_reason)
SELECT s.id,r.id,'tenant',t.id,'active',t.initialized_at,'bootstrap','built-in service runtime'
FROM tenants t JOIN service_principals s ON s.name='addp-transfer-continuous-worker'
JOIN roles r ON r.role_key='tenant.transfer_continuous_worker_runtime' AND r.tenant_id IS NULL
WHERE t.initialized_at IS NOT NULL ORDER BY t.id`).Error; err != nil {
			return err
		}
	}
	return nil
}

func installMySQLIAMCatalogThrough37(tx *gorm.DB, from int64) error {
	if err := installMySQLIAMCatalogThrough34(tx, from); err != nil {
		return err
	}
	if from < 35 {
		if err := tx.Exec(`INSERT INTO permissions(permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
VALUES ('transfer.cdc_source.read','transfer','read','low',JSON_ARRAY('tenant'),false,false,'active','permissions.transfer.cdc_source.read.name','permissions.transfer.cdc_source.read.description')`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions(role_id,permission_id,source_type) SELECT r.id,p.id,'product' FROM roles r JOIN permissions p ON p.permission_key='transfer.cdc_source.read' WHERE r.tenant_id IS NULL AND r.role_key='tenant.system_runtime'`).Error; err != nil {
			return err
		}
	}
	if from < 36 {
		if err := tx.Exec(`INSERT INTO permissions(permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
VALUES ('system.manager_parquet_content.execute','system','execute','low',JSON_ARRAY('tenant'),false,false,'active','permissions.system.manager_parquet_content.execute.name','permissions.system.manager_parquet_content.execute.description')`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions(role_id,permission_id,source_type) SELECT r.id,p.id,'product' FROM roles r JOIN permissions p ON p.permission_key='system.manager_parquet_content.execute' WHERE r.tenant_id IS NULL AND r.role_key='tenant.manager_runtime'`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE refresh_token_families f
SET revoked_at=UTC_TIMESTAMP(6), revoked_reason='authorization_catalog_changed', updated_at=UTC_TIMESTAMP(6)
WHERE f.revoked_at IS NULL AND EXISTS (
 SELECT 1 FROM role_assignments a JOIN roles r ON r.id=a.role_id
 WHERE a.principal_id=f.principal_id AND a.status='active' AND r.tenant_id IS NULL AND r.role_key='tenant.manager_runtime'
)`).Error; err != nil {
			return err
		}
	}
	if from < 37 {
		if err := tx.Exec(`INSERT INTO permissions (permission_key,owner_module,action,risk_level,delegable,allowed_scope_types,tenant_customizable,name_i18n_key,description_i18n_key,status)
			VALUES ('service.definition.offline','service','offline','high',false,JSON_ARRAY('tenant'),true,'permissions.service.definition.offline.name','permissions.service.definition.offline.description','active')
			ON DUPLICATE KEY UPDATE status='active'`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions (role_id,permission_id,source_type)
			SELECT r.id,p.id,'product' FROM roles r JOIN permissions p ON p.permission_key='service.definition.offline'
			LEFT JOIN role_permissions binding ON binding.role_id=r.id AND binding.permission_id=p.id
			WHERE r.tenant_id IS NULL AND r.role_key='tenant.service_publisher' AND binding.role_id IS NULL`).Error; err != nil {
			return err
		}
	}
	return nil
}

func installMySQLIAMCatalogThrough34(tx *gorm.DB, from int64) error {
	if from < 14 {
		if err := installMySQLCatalogRevision(tx, mysqlIAMMachineCatalogV14); err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO oauth_clients (client_id,display_name,client_type,redirect_uris,grant_types,response_types,
		allowed_scopes,allowed_audiences,token_endpoint_auth_method,request_uris)
		VALUES ('addp-cli','ADDP CLI','public',JSON_ARRAY('http://127.0.0.1/callback'),
		JSON_ARRAY('authorization_code','refresh_token','urn:ietf:params:oauth:grant-type:device_code'),
		JSON_ARRAY('code'),JSON_ARRAY('addp.api'),JSON_ARRAY('addp.api'),'none',JSON_ARRAY())`).Error; err != nil {
			return err
		}
	}
	if from < 15 {
		if err := installMySQLCatalogRevision(tx, mysqlIAMTenantCatalogV15); err != nil {
			return err
		}
	}
	if from < 16 {
		if err := installMySQLCatalogRevision(tx, mysqlIAMAdministratorCatalogV16); err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_conflicts (role_id_low,role_id_high,reason) SELECT a.id,b.id,'platform_three_administrators_separation_of_duties' FROM roles a JOIN roles b ON a.id<b.id WHERE a.role_key IN ? AND b.role_key IN ?`, platformAdministratorRoles, platformAdministratorRoles).Error; err != nil {
			return err
		}
	}
	if from < 17 {
		if err := installMySQLCatalogRevision(tx, mysqlIAMFunctionalRolesV17); err != nil {
			return err
		}
	}
	if from < 18 {
		if err := tx.Exec(`INSERT INTO iam_security_policy (
			id,version,applied_version,access_token_ttl_minutes,delegated_access_token_ttl_minutes,resource_access_ticket_ttl_minutes,
			refresh_token_ttl_days,oauth_authorization_code_ttl_minutes,oauth_device_code_ttl_minutes,oauth_device_poll_interval_seconds,
			tenant_invitation_ttl_hours,oauth_public_rate_limit_per_minute,oauth_user_rate_limit_per_minute)
			VALUES (1,1,0,15,2,15,30,5,10,5,168,60,30)`).Error; err != nil {
			return err
		}
	}
	if from < 19 {
		if err := tx.Exec(`DELETE FROM role_permissions
			WHERE role_id = (SELECT id FROM roles WHERE tenant_id IS NULL AND role_key = 'tenant.quality_runtime')
			AND permission_id = (SELECT id FROM permissions WHERE permission_key = 'system.engine.read')
			AND source_type = 'product'`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions (role_id,permission_id,source_type)
			SELECT r.id,p.id,'product' FROM roles r JOIN permissions p ON p.permission_key='system.engine_descriptor.read'
			WHERE r.tenant_id IS NULL AND r.role_key='tenant.quality_runtime'`).Error; err != nil {
			return err
		}
	}
	if from < 20 {
		if err := tx.Exec(`DELETE FROM role_permissions
			WHERE role_id = (SELECT id FROM roles WHERE tenant_id IS NULL AND role_key='tenant.spark_runtime')
			  AND permission_id = (SELECT id FROM permissions WHERE permission_key='system.engine.read')
			  AND source_type='product'`).Error; err != nil {
			return err
		}
	}
	if from < 31 {
		if err := tx.Exec(`INSERT INTO permissions(permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
VALUES ('system.transfer_cdc_target.execute','system','execute','high',JSON_ARRAY('tenant'),false,false,'active','permissions.system.transfer_cdc_target.execute.name','permissions.system.transfer_cdc_target.execute.description')`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions(role_id,permission_id,source_type) SELECT r.id,p.id,'product' FROM roles r JOIN permissions p ON p.permission_key='system.transfer_cdc_target.execute' WHERE r.tenant_id IS NULL AND r.role_key='tenant.transfer_runtime'`).Error; err != nil {
			return err
		}
	}
	if from < 30 {
		if err := tx.Exec(`INSERT INTO permissions(permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
VALUES ('transfer.cdc_target.read','transfer','read','low',JSON_ARRAY('tenant'),false,false,'active','permissions.transfer.cdc_target.read.name','permissions.transfer.cdc_target.read.description')`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions(role_id,permission_id,source_type) SELECT r.id,p.id,'product' FROM roles r JOIN permissions p ON p.permission_key='transfer.cdc_target.read' WHERE r.tenant_id IS NULL AND r.role_key='tenant.system_runtime'`).Error; err != nil {
			return err
		}
	}
	if from < 29 {
		if err := tx.Exec(`INSERT INTO permissions(permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
VALUES ('transfer.cdc_target.approve','transfer','approve','high',JSON_ARRAY('tenant'),true,false,'active','permissions.transfer.cdc_target.approve.name','permissions.transfer.cdc_target.approve.description')`).Error; err != nil {
			return err
		}
	}
	if from < 32 {
		for _, rule := range []struct{ action, owners string }{{"create", "'tenant.manager_runtime','tenant.develop_runtime'"}, {"read", "'tenant.duckdb_runtime','tenant.spark_runtime'"}} {
			key := "system.iceberg_read." + rule.action
			if err := tx.Exec(`INSERT INTO permissions(permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
				VALUES (?,'system',?,'high',JSON_ARRAY('tenant'),false,false,'active',?,?)`, key, rule.action, "permissions."+key+".name", "permissions."+key+".description").Error; err != nil {
				return err
			}
			if err := tx.Exec(`INSERT INTO role_permissions(role_id,permission_id,source_type) SELECT r.id,p.id,'product' FROM roles r JOIN permissions p ON p.permission_key=? WHERE r.tenant_id IS NULL AND r.role_key IN (`+rule.owners+`)`, key).Error; err != nil {
				return err
			}
		}
	}
	if from < 24 {
		if err := tx.Exec(`INSERT INTO permissions(permission_key,owner_module,action,risk_level,allowed_scope_types,tenant_customizable,delegable,status,name_i18n_key,description_i18n_key)
VALUES ('system.transfer_field_connection.read','system','read','high',JSON_ARRAY('tenant'),false,false,'active','permissions.system.transfer_field_connection.read.name','permissions.system.transfer_field_connection.read.description')`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions(role_id,permission_id,source_type) SELECT r.id,p.id,'product' FROM roles r JOIN permissions p ON p.permission_key='system.transfer_field_connection.read' WHERE r.tenant_id IS NULL AND r.role_key='tenant.transfer_runtime'`).Error; err != nil {
			return err
		}
	}
	// Revision 33 could be recorded without installing the map publication permission.
	if from < 34 {
		if err := tx.Exec(`INSERT INTO permissions (permission_key,owner_module,action,risk_level,delegable,allowed_scope_types,tenant_customizable,name_i18n_key,description_i18n_key,status)
			SELECT 'service.definition.publish','service','publish','high',false,JSON_ARRAY('tenant'),true,'permissions.service.definition.publish.name','permissions.service.definition.publish.description','active'
			WHERE NOT EXISTS (SELECT 1 FROM permissions WHERE permission_key='service.definition.publish' AND status='active')
			ON DUPLICATE KEY UPDATE status='active'`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO role_permissions (role_id,permission_id,source_type)
			SELECT r.id,p.id,'product' FROM roles r JOIN permissions p ON p.permission_key='service.definition.publish'
			LEFT JOIN role_permissions binding ON binding.role_id=r.id AND binding.permission_id=p.id
			WHERE r.tenant_id IS NULL AND r.role_key='tenant.service_publisher' AND binding.role_id IS NULL`).Error; err != nil {
			return err
		}
	}

	return nil
}

func installMySQLCatalogRevision(tx *gorm.DB, release []byte) error {
	var catalog machineCatalog
	if err := json.Unmarshal(release, &catalog); err != nil {
		return err
	}
	insertID := func(query string, args ...any) (int64, error) {
		result, err := tx.Statement.ConnPool.ExecContext(tx.Statement.Context, query, args...)
		if err != nil {
			return 0, err
		}
		return result.LastInsertId()
	}

	for _, p := range catalog.Permissions {
		scopes, err := json.Marshal(p.AllowedScopeTypes)
		if err != nil {
			return err
		}
		err = tx.Exec(`INSERT INTO permissions (permission_key, owner_module, action, risk_level, allowed_scope_types,
			tenant_customizable, delegable, status, name_i18n_key, description_i18n_key) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			p.Key, p.OwnerModule, p.Action, p.RiskLevel, string(scopes), p.TenantCustomizable, p.Delegable, p.Status, p.NameI18nKey, p.DescriptionI18nKey).Error
		if err != nil {
			return fmt.Errorf("install permission %s: %w", p.Key, err)
		}
	}
	var installed []struct {
		ID            int64
		PermissionKey string
	}
	if err := tx.Raw("SELECT id,permission_key FROM permissions").Scan(&installed).Error; err != nil {
		return err
	}
	permissions := make(map[string]int64, len(installed))
	for _, p := range installed {
		permissions[p.PermissionKey] = p.ID
	}
	roles := make(map[string]int64, len(catalog.Roles))
	for _, r := range catalog.Roles {
		scopeTypes, err := json.Marshal(r.AllowedScopeTypes)
		if err != nil {
			return err
		}
		principalTypes, err := json.Marshal(r.AllowedPrincipalTypes)
		if err != nil {
			return err
		}
		id, err := insertID(`INSERT INTO roles (role_key, role_type, allowed_scope_types, allowed_principal_types,
			immutable, name_i18n_key, description_i18n_key) VALUES (?, ?, ?, ?, true, ?, ?)`, r.Key, r.RoleType, string(scopeTypes), string(principalTypes), r.NameI18nKey, r.DescriptionI18nKey)
		if err != nil {
			return fmt.Errorf("install role %s: %w", r.Key, err)
		}
		roles[r.Key] = id
		for _, key := range r.Permissions {
			if err := tx.Exec("INSERT INTO role_permissions (role_id,permission_id,source_type) VALUES (?,?,'product')", id, permissions[key]).Error; err != nil {
				return fmt.Errorf("bind %s to %s: %w", r.Key, key, err)
			}
		}
	}
	for _, service := range catalog.Services {
		id, err := insertID("INSERT INTO principals (principal_type) VALUES ('service_principal')")
		if err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO service_principals (id,name,description,owner_scope,created_by_principal_id)
			VALUES (?,?,?,'platform',?)`, id, service.ID, service.Description, id).Error; err != nil {
			return fmt.Errorf("install service principal %s: %w", service.ID, err)
		}
		if err := tx.Exec(`INSERT INTO oauth_clients (client_id,display_name,client_type,redirect_uris,grant_types,response_types,
			allowed_scopes,allowed_audiences,token_endpoint_auth_method,status,service_principal_id,request_uris)
			VALUES (?,?,'confidential',JSON_ARRAY(),JSON_ARRAY('client_credentials'),JSON_ARRAY(),JSON_ARRAY('addp.api'),
			JSON_ARRAY('addp.api'),'client_secret_basic','disabled',?,JSON_ARRAY())`, service.ID, service.DisplayName, id).Error; err != nil {
			return fmt.Errorf("install service client %s: %w", service.ID, err)
		}
		if service.Role != "" {
			if err := tx.Exec(`INSERT INTO role_assignments (principal_id,role_id,scope_type,source_type,grant_reason)
				VALUES (?,?,'platform','bootstrap',?)`, id, roles[service.Role], service.Reason).Error; err != nil {
				return fmt.Errorf("assign %s to %s: %w", service.Role, service.ID, err)
			}
		}
	}
	return nil
}
