package migration

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"text/template"

	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

const mysqlIAMFoundationOwner = "system_iam_foundation"

// MySQLIAMFoundationVersion is the shared MySQL and OceanBase IAM installation revision.
const MySQLIAMFoundationVersion int64 = 57

//go:embed mysql_iam/[0-9]*.sql mysql_module_registry/[0-9]*.sql mysql_engine_catalog/[0-9]*.sql mysql_target_locks/[0-9]*.sql mysql_source_grant_catalog/[0-9]*.sql mysql_engine_delegations/[0-9]*.sql mysql_cleanup/[0-9]*.sql mysql_execution_authorization/[0-9]*.sql mysql_search_authorization/[0-9]*.sql oceanbase_iam/[0-9]*.sql
var mysqlIAMFoundationSQL embed.FS

// RequireMySQLIAMFoundation checks the installed owner revision without DDL.
func RequireMySQLIAMFoundation(db *gorm.DB) error {
	return schema.RequireMySQL(db, mysqlIAMFoundationOwner, MySQLIAMFoundationVersion)
}

// MigrateMySQLIAMFoundation installs the staged System IAM schema.
func MigrateMySQLIAMFoundation(db *gorm.DB) error {
	return migrateSystemMySQL(db, mysqlIAMFoundationOwner, MySQLIAMFoundationVersion, "mysql_iam", installMySQLIAMCatalog)
}

const mysqlModuleRegistryOwner = "system_module_registry"
const mysqlModuleRegistryVersion int64 = 3

// CheckMySQLSystemStartup verifies the installed owners using the runtime connection.
func CheckMySQLSystemStartup(db *gorm.DB) error {
	if err := RequireMySQLIAMFoundation(db); err != nil {
		return err
	}
	if err := schema.RequireMySQL(db, mysqlRequestLocksOwner, mysqlRequestLocksVersion); err != nil {
		return err
	}
	if err := schema.RequireMySQL(db, mysqlTargetLocksOwner, mysqlTargetLocksVersion); err != nil {
		return err
	}
	if err := schema.RequireMySQL(db, mysqlModuleRegistryOwner, mysqlModuleRegistryVersion); err != nil {
		return err
	}
	if err := schema.RequireMySQL(db, mysqlEngineCatalogOwner, mysqlEngineCatalogVersion); err != nil {
		return err
	}
	if err := schema.RequireMySQL(db, mysqlExecutionAuthorizationOwner, mysqlExecutionAuthorizationVersion); err != nil {
		return err
	}
	if err := schema.RequireMySQL(db, mysqlSourceGrantCatalogOwner, mysqlSourceGrantCatalogVersion); err != nil {
		return err
	}
	if err := schema.RequireMySQL(db, mysqlEngineDelegationsOwner, mysqlEngineDelegationsVersion); err != nil {
		return err
	}
	if err := schema.RequireMySQL(db, mysqlCleanupOwner, mysqlCleanupVersion); err != nil {
		return err
	}
	if err := schema.RequireMySQL(db, mysqlSearchAuthorizationOwner, mysqlSearchAuthorizationVersion); err != nil {
		return err
	}
	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		return err
	}
	if database.IsOceanBase(db) {
		if err := schema.RequireMySQL(db, oceanBaseTenantAdministrationOwner, oceanBaseTenantAdministrationVersion); err != nil {
			return err
		}
	}
	return schema.RequireMySQL(db, mysqlGrantProcedureOwner, mysqlGrantProcedureVersion)
}

const mysqlSearchAuthorizationOwner = "system_search_authorization"
const mysqlSearchAuthorizationVersion = 1

// MigrateMySQLSearchAuthorization prepares the tenant revisions consumed by search.
func MigrateMySQLSearchAuthorization(db *gorm.DB) error {
	return migrateSystemMySQL(db, mysqlSearchAuthorizationOwner, mysqlSearchAuthorizationVersion, "mysql_search_authorization", nil)
}

const mysqlCleanupOwner = "system_cleanup_requests"
const mysqlCleanupVersion = 1

func MigrateMySQLCleanupRequests(db *gorm.DB) error {
	return migrateSystemMySQL(db, mysqlCleanupOwner, mysqlCleanupVersion, "mysql_cleanup", nil)
}

const mysqlEngineDelegationsOwner = "system_engine_delegations"
const mysqlEngineDelegationsVersion = 1

func MigrateMySQLEngineDelegations(db *gorm.DB) error {
	return migrateSystemMySQL(db, mysqlEngineDelegationsOwner, mysqlEngineDelegationsVersion, "mysql_engine_delegations", nil)
}

const mysqlSourceGrantCatalogOwner = "system_source_grant_catalog"
const mysqlSourceGrantCatalogVersion = 21

//go:embed mysql_source_grant_relation_v19.sql
var mysqlGrantRelationV19 string

//go:embed mysql_source_grant_creator_relation.sql
var mysqlGrantCreatorRelation string

//go:embed mysql_source_grant_node.sql
var mysqlSourceGrantNode string

//go:embed mysql_source_grant_node_v12.sql
var mysqlSourceGrantNodeV12 string

//go:embed mysql_source_grant_node_v5.sql
var mysqlSourceGrantNodeV5 string

//go:embed mysql_source_grant_node_v4.sql
var mysqlSourceGrantNodeV4 string

//go:embed mysql_source_identity.sql.tmpl
var mysqlSourceIdentitySQL string

func MigrateMySQLSourceGrantCatalog(db *gorm.DB) error {
	return migrateSystemMySQL(db, mysqlSourceGrantCatalogOwner, mysqlSourceGrantCatalogVersion, "mysql_source_grant_catalog", nil)
}

const mysqlEngineCatalogOwner = "system_engine_catalog"
const mysqlEngineCatalogVersion int64 = 7

func MigrateMySQLEngineCatalog(db *gorm.DB) error {
	return migrateSystemMySQL(db, mysqlEngineCatalogOwner, mysqlEngineCatalogVersion, "mysql_engine_catalog", nil)
}

const mysqlExecutionAuthorizationOwner = "system_execution_authorization"
const mysqlExecutionAuthorizationVersion = 11

//go:embed mysql_execution_authorization_update_v1.sql
var executionAuthorizationUpdateV1 string

//go:embed mysql_develop_file_sources_v3.sql
var developFileSourcesV3 string

//go:embed mysql_develop_file_paths.sql
var developFilePaths string

//go:embed mysql_develop_file_raster_paths.sql
var developFileRasterPaths string

//go:embed mysql_develop_file_raster_scope.sql
var developFileRasterScope string

//go:embed mysql_develop_file_tiff_sources.sql
var developFileTIFFSources string

//go:embed mysql_develop_file_cog_targets.sql
var developFileCOGTargets string

//go:embed mysql_develop_file_root_deadline.sql
var developFileRootDeadline string

//go:embed mysql_develop_file_guard.sql.tmpl
var developFileGuardSQL string

//go:embed mysql_notebook_execution_insert.sql
var notebookExecutionInsert string

//go:embed mysql_notebook_execution_update.sql
var notebookExecutionUpdate string

//go:embed mysql_execution_authorization_scope.sql
var executionAuthorizationScope string

// MigrateMySQLExecutionAuthorization installs the general execution grants after the IAM and engine tables.
func MigrateMySQLExecutionAuthorization(db *gorm.DB) error {
	return migrateSystemMySQL(db, mysqlExecutionAuthorizationOwner, mysqlExecutionAuthorizationVersion, "mysql_execution_authorization", nil)
}

// MigrateMySQLModuleRegistry installs the System registry and its first routing revision.
func MigrateMySQLModuleRegistry(db *gorm.DB) error {
	return migrateSystemMySQL(db, mysqlModuleRegistryOwner, mysqlModuleRegistryVersion, "mysql_module_registry", func(tx *gorm.DB, previous int64) error {
		if previous != 0 {
			return nil
		}
		return tx.Exec("INSERT INTO module_registry_state (id, revision) VALUES (1,1)").Error
	})
}

func migrateSystemMySQL(db *gorm.DB, owner string, version int64, directory string, data func(*gorm.DB, int64) error) error {
	if db == nil || db.Dialector.Name() != "mysql" {
		return fmt.Errorf("System migration requires a MySQL connection")
	}
	var name string
	if err := db.Raw("SELECT DATABASE()").Scan(&name).Error; err != nil {
		return err
	}
	if name != "system" {
		return fmt.Errorf("System migration requires the deployed system database")
	}

	return schema.MigrateMySQLWithData(db, owner, version, func(conn *gorm.DB) error {
		migrations, err := fs.ReadDir(mysqlIAMFoundationSQL, directory)
		if err != nil {
			return err
		}
		var triggers []string
		var retiredAdministratorModeTriggers []string
		for _, migration := range migrations {
			ddl, err := mysqlIAMFoundationSQL.ReadFile(directory + "/" + migration.Name())
			if err != nil {
				return err
			}
			statement, err := database.RenderMySQLDDL(conn, string(ddl))
			if err != nil {
				return fmt.Errorf("render System MySQL migration %s/%s: %w", directory, migration.Name(), err)
			}
			if statement == "" {
				continue
			}
			if database.IsOceanBase(conn) && strings.HasPrefix(statement, "CREATE PROCEDURE ") {
				// The remaining procedures validate writes from their trigger callers.
				statement = strings.ReplaceAll(statement, "FOR SHARE", "LOCK IN SHARE MODE")
			}
			if strings.HasPrefix(statement, "CREATE TRIGGER ") {
				if owner == mysqlIAMFoundationOwner && isRetiredAdministratorModeTrigger(migration.Name()) {
					retiredAdministratorModeTriggers = append(retiredAdministratorModeTriggers, statement)
					continue
				}
				triggers = append(triggers, statement)
				continue
			}
			if database.IsOceanBase(conn) && owner == mysqlEngineCatalogOwner && migration.Name() == "006_engine_creator_membership.sql" {
				// OceanBase resolves ALTER TABLE references against the pre-DDL schema when
				// this column, index, foreign key and check are submitted as one clause.
				// Keep the MySQL migration text canonical, but commit each catalog
				// component as its own DDL statement for the distributed engine.
				for _, part := range []string{
					"ALTER TABLE engines ADD COLUMN created_by_membership_id BIGINT",
					"ALTER TABLE engines ADD KEY idx_engines_creator_membership (tenant_id, created_by_membership_id)",
					"ALTER TABLE engines ADD CONSTRAINT fk_engines_creator_membership FOREIGN KEY (tenant_id, created_by_membership_id) REFERENCES tenant_memberships (tenant_id, id)",
					"ALTER TABLE engines ADD CONSTRAINT ck_engines_creator_membership_tenant CHECK (created_by_membership_id IS NULL OR tenant_id IS NOT NULL)",
				} {
					if err := conn.Exec(part).Error; err != nil {
						return fmt.Errorf("apply System MySQL migration %s/%s (%s): %w", directory, migration.Name(), part, err)
					}
				}
				continue
			}
			if err := conn.Exec(statement).Error; err != nil {
				return fmt.Errorf("apply System MySQL migration %s/%s: %w", directory, migration.Name(), err)
			}
			if owner == mysqlIAMFoundationOwner && migration.Name() == "001_principals.sql" && database.IsOceanBase(conn) {
				var err error
				triggers, err = prepareOceanBaseIAMPrincipalLocks(conn, triggers)
				if err != nil {
					return err
				}
			}
		}
		if owner == mysqlIAMFoundationOwner {
			if version >= 43 {
				if err := schema.EnsureMySQLCheckedColumn(conn, "principals", "security_locked", "BOOLEAN NOT NULL DEFAULT false",
					"security_lock_user_only", "NOT security_locked OR principal_type = 'user'"); err != nil {
					return err
				}
			}
			if version >= 47 {
				if err := schema.EnsureMySQLCheckedColumn(conn, "iam_security_policy", "login_rate_limit_per_minute", "INT NOT NULL DEFAULT 60",
					"ck_iam_login_rate_limit", "login_rate_limit_per_minute BETWEEN 1 AND 10000"); err != nil {
					return err
				}
			}
			if err := installMySQLAdministratorMode(conn, triggers, retiredAdministratorModeTriggers); err != nil {
				return err
			}
			return nil
		}
		if owner == mysqlEngineCatalogOwner && !conn.Migrator().HasColumn("engines", "runtime_registrar") {
			if err := conn.Exec("ALTER TABLE engines ADD COLUMN runtime_registrar VARCHAR(96)").Error; err != nil {
				return err
			}
		}
		if owner == mysqlEngineCatalogOwner {
			if !conn.Migrator().HasColumn("engines", "connection_version") {
				if err := conn.Exec("ALTER TABLE engines ADD COLUMN connection_version BIGINT NULL").Error; err != nil {
					return err
				}
			}
			if !conn.Migrator().HasConstraint("engines", "ck_engine_connection_version") {
				for _, statement := range []string{
					"UPDATE engines SET connection_version = version WHERE connection_version IS NULL",
					"ALTER TABLE engines MODIFY COLUMN connection_version BIGINT NOT NULL DEFAULT 1",
					"ALTER TABLE engines ADD CONSTRAINT ck_engine_connection_version CHECK (connection_version BETWEEN 1 AND version)",
				} {
					if err := conn.Exec(statement).Error; err != nil {
						return err
					}
				}
			}
			if err := schema.EnsureMySQLCheckedColumn(conn, "engines", "pool_only_since_version", "BIGINT NULL",
				"ck_engine_pool_version", "pool_only_since_version >= 1 AND pool_only_since_version < version"); err != nil {
				return err
			}
		}
		if owner == mysqlExecutionAuthorizationOwner {
			if !conn.Migrator().HasColumn("develop_file_create_approvals", "create_grant_request_id") {
				if err := conn.Exec("ALTER TABLE develop_file_create_approvals ADD COLUMN create_grant_request_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin").Error; err != nil {
					return err
				}
			}
			if err := installExecutionAuthorizationScope(conn, triggers); err != nil {
				return err
			}
			if database.IsOceanBase(conn) || conn.Migrator().HasConstraint("execution_authorizations", "ck_execution_authorization_audience_v4") {
				return nil
			}
			prior := "ck_execution_authorization_audience_v2"
			if conn.Migrator().HasConstraint("execution_authorizations", "ck_execution_authorization_audience_v3") {
				prior = "ck_execution_authorization_audience_v3"
			}
			return conn.Exec(`ALTER TABLE execution_authorizations DROP CHECK ` + prior + `,
                ADD CONSTRAINT ck_execution_authorization_audience_v4 CHECK
                (audience IN ('model','quality','develop','transfer','service','duckdb','spark','ontology','trino','knowledge'))`).Error
		}
		if owner == mysqlSourceGrantCatalogOwner {
			if err := installCreatorGrantOrigin(conn); err != nil {
				return err
			}
			if err := installCreateGrantAction(conn); err != nil {
				return err
			}
			oldPosition := len(triggers)
			identity, err := template.New("source item identity").Parse(mysqlSourceIdentitySQL)
			if err != nil {
				return err
			}
			type sourceIdentityMode struct{ Grant, Iceberg, Parquet, NativeDataset, OceanBase, NetCDF, TableFile, Index, Keyspace, Topic, HTML bool }
			receiptMode := sourceIdentityMode{}
			wholeItemMode := sourceIdentityMode{Grant: true, Iceberg: true, Parquet: true, NativeDataset: true}
			render := func(mode sourceIdentityMode) (string, error) {
				var trigger strings.Builder
				err := identity.Execute(&trigger, mode)
				return trigger.String(), err
			}
			var oldItem, oldNativeItem, oldDatasetItem string
			for _, mode := range []sourceIdentityMode{
				{Grant: true}, {Grant: true, Iceberg: true}, {Grant: true, Iceberg: true, Parquet: true},
			} {
				trigger, err := render(mode)
				if err != nil {
					return err
				}
				switch {
				case !mode.Iceberg:
					oldItem = trigger
				case !mode.Parquet:
					oldNativeItem = trigger
				default:
					oldDatasetItem = trigger
				}
			}
			oldWholeItem, err := render(wholeItemMode)
			if err != nil {
				return err
			}
			type retiredGuard struct{ name, ddl string }
			retired := []retiredGuard{
				{"source_grant_item_target", oldItem},
				{"source_grant_native_item_target", oldNativeItem},
				{"source_grant_dataset_item_target", oldDatasetItem},
				{"source_grant_whole_item_target", oldWholeItem},
				{"source_grant_node_target", mysqlSourceGrantNodeV4},
				{"source_grant_catalog_node", mysqlSourceGrantNodeV5},
				{"source_grant_namespace_node", mysqlSourceGrantNodeV12},
			}
			if database.IsOceanBase(conn) {
				// JSON_UNQUOTE returns utf8mb4_bin, which OceanBase cannot compare
				// implicitly to utf8mb4_0900_bin locals. Use byte comparisons and
				// ordinal array reads instead of cached paths in PL assignments.
				oldReceipt, err := render(receiptMode)
				if err != nil {
					return err
				}
				receiptMode.OceanBase = true
				wholeItemMode.OceanBase = true
				oldExactItem, err := render(wholeItemMode)
				if err != nil {
					return err
				}
				retired = append(retired, retiredGuard{"source_receipt_item_target", oldReceipt},
					retiredGuard{"source_grant_exact_item_target", oldExactItem})
			}
			receipt, err := render(receiptMode)
			if err != nil {
				return err
			}
			wholeItemMode.NetCDF = true
			netcdfItem, err := render(wholeItemMode)
			if err != nil {
				return err
			}
			retired = append(retired, retiredGuard{"source_grant_netcdf_item_target", netcdfItem})
			wholeItemMode.TableFile = true
			oldTableFile, err := render(wholeItemMode)
			if err != nil {
				return err
			}
			retired = append(retired, retiredGuard{"source_grant_table_file_item_target", oldTableFile})
			wholeItemMode.Index = true
			oldIndex, err := render(wholeItemMode)
			if err != nil {
				return err
			}
			retired = append(retired, retiredGuard{"source_grant_index_item_target", oldIndex})
			wholeItemMode.Keyspace = true
			oldKeyspace, err := render(wholeItemMode)
			if err != nil {
				return err
			}
			retired = append(retired, retiredGuard{"source_grant_keyspace_item_target", oldKeyspace})
			wholeItemMode.Topic = true
			oldTopic, err := render(wholeItemMode)
			if err != nil {
				return err
			}
			retired = append(retired, retiredGuard{"source_grant_topic_item_target", oldTopic})
			wholeItemMode.HTML = true
			wholeItem, err := render(wholeItemMode)
			if err != nil {
				return err
			}
			// Append the new guard after any installed exact-item guard. During
			// upgrade the old node guard stays in its original slot until verified.
			triggers = append(triggers, receipt, mysqlSourceGrantNode, wholeItem)

			// Install the replacement guards before retiring the old guards.
			withOld := append([]string{}, triggers...)
			retired = append(retired, retiredGuard{"source_grant_active_relation", mysqlGrantRelationV19})
			var retireNames []string
			for _, old := range retired {
				var present bool
				if err := conn.Raw("SELECT EXISTS (SELECT 1 FROM information_schema.triggers WHERE trigger_schema=DATABASE() AND trigger_name=?)", old.name).Row().Scan(&present); err != nil {
					return err
				}
				if present {
					withOld = insertRetiredGrantTrigger(withOld, oldPosition, old.name, old.ddl, oldItem)
					retireNames = append(retireNames, old.name)
				}
			}
			// Append after the existing item guards so their action order is
			// unchanged until the v19 relation has been verified and retired.
			triggers = append(triggers, mysqlGrantCreatorRelation)
			withOld = append(withOld, mysqlGrantCreatorRelation)
			if len(retireNames) > 0 {
				if err := checkSystemMySQLTriggers(conn, withOld); err != nil {
					return err
				}
			}
			for _, name := range retireNames {
				retire := "DROP TRIGGER " + name
				if err := conn.Exec(retire).Error; err != nil {
					var denied *mysqlDriver.MySQLError
					if errors.As(err, &denied) && denied.Number == 1419 {
						return &schema.PendingMySQLTriggers{Statements: []string{retire}}
					}
					return err
				}
			}
		}
		return checkSystemMySQLTriggers(conn, triggers)
	}, data)
}

// Check each retired guard in the position used by its original installer.
// The current node and HTML guards are the last two entries until verification.
func insertRetiredGrantTrigger(withOld []string, oldPosition int, name, ddl, oldItem string) []string {
	position := len(withOld) - 2
	switch name {
	case "source_grant_active_relation", "source_grant_node_target", "source_receipt_item_target":
		position = oldPosition
	case "source_grant_table_file_item_target", "source_grant_index_item_target",
		"source_grant_keyspace_item_target", "source_grant_topic_item_target":
		// v13 installed NetCDF before multipart_node. From v14 the node
		// guard came first and the item guard followed it, including on upgrades.
		position = len(withOld) - 1
	case "source_grant_namespace_node":
		// v6 had the original item guard before the node guard.
		// From v7 on the replacement item guards followed it.
		if withOld[oldPosition+1] != oldItem {
			position = oldPosition + 1
		}
	}
	return slices.Insert(withOld, position, ddl)
}

// Other System trigger checks protect DML, so keep their locking reads on
// OceanBase. Shared authorization entry points use their narrower lock slots.
func checkSystemMySQLTriggers(conn *gorm.DB, scripts []string) error {
	if database.IsOceanBase(conn) {
		scripts = slices.Clone(scripts)
		for i, script := range scripts {
			scripts[i] = strings.ReplaceAll(script, "FOR SHARE", "LOCK IN SHARE MODE")
		}
	}
	return schema.CheckMySQLTriggers(conn, scripts)
}

// Keep the v1 guards in force until all new triggers have been verified.
// The final ALTER replaces both checks atomically, including on a resumed deployment.
func installExecutionAuthorizationScope(conn *gorm.DB, triggers []string) error {
	var oldSources bool
	if err := conn.Raw("SELECT EXISTS (SELECT 1 FROM information_schema.triggers WHERE trigger_schema=DATABASE() AND trigger_name='develop_file_validate_sources')").Row().Scan(&oldSources); err != nil {
		return err
	}
	if oldSources {
		triggers = append(triggers, developFileSourcesV3)
	}
	guard, err := template.New("Develop file execution").Parse(developFileGuardSQL)
	if err != nil {
		return err
	}
	for _, insert := range []bool{true, false} {
		var sql strings.Builder
		if err := guard.Execute(&sql, struct{ Insert bool }{insert}); err != nil {
			return err
		}
		triggers = append(triggers, sql.String())
	}
	var oldFilePaths bool
	if err := conn.Raw("SELECT EXISTS (SELECT 1 FROM information_schema.triggers WHERE trigger_schema=DATABASE() AND trigger_name='develop_file_validate_paths')").Row().Scan(&oldFilePaths); err != nil {
		return err
	}
	if oldFilePaths {
		triggers = append(triggers, developFilePaths)
	}
	triggers = append(triggers, developFileRootDeadline, notebookExecutionInsert, notebookExecutionUpdate)
	var oldRasterGuards []string
	for _, previous := range []struct{ name, definition string }{
		{"develop_file_validate_raster_paths", developFileRasterPaths},
		{"develop_file_validate_raster_scope", developFileRasterScope},
		{"develop_file_validate_tiff_sources", developFileTIFFSources},
	} {
		var exists bool
		if err := conn.Raw("SELECT EXISTS (SELECT 1 FROM information_schema.triggers WHERE trigger_schema=DATABASE() AND trigger_name=?)", previous.name).Row().Scan(&exists); err != nil {
			return err
		}
		if exists {
			triggers = append(triggers, previous.definition)
			oldRasterGuards = append(oldRasterGuards, previous.name)
		}
	}
	triggers = append(triggers, developFileCOGTargets)
	var old bool
	if err := conn.Raw("SELECT EXISTS (SELECT 1 FROM information_schema.triggers WHERE trigger_schema=DATABASE() AND trigger_name='execution_authorization_validate_update')").Row().Scan(&old); err != nil {
		return err
	}
	if old {
		if err := checkSystemMySQLTriggers(conn, append([]string{executionAuthorizationUpdateV1}, triggers...)); err != nil {
			return err
		}
		if err := retireExecutionTrigger(conn, "DROP TRIGGER execution_authorization_validate_update"); err != nil {
			return err
		}
	}
	if err := checkSystemMySQLTriggers(conn, triggers); err != nil {
		return err
	}
	if oldSources {
		if err := retireExecutionTrigger(conn, "DROP TRIGGER develop_file_validate_sources"); err != nil {
			return err
		}
	}
	if oldFilePaths {
		if err := retireExecutionTrigger(conn, "DROP TRIGGER develop_file_validate_paths"); err != nil {
			return err
		}
	}
	for _, name := range oldRasterGuards {
		if err := retireExecutionTrigger(conn, "DROP TRIGGER "+name); err != nil {
			return err
		}
	}
	if database.IsOceanBase(conn) {
		return installOceanBaseExecutionChecks(conn)
	}
	var version string
	if err := conn.Raw(`SELECT constraint_name FROM information_schema.table_constraints WHERE constraint_schema=DATABASE()
        AND table_name='execution_authorizations' AND constraint_name IN ('ck_execution_authorization_generic_scope','ck_execution_authorization_scope_v2','ck_execution_authorization_scope_v3','ck_execution_authorization_scope_v5','ck_execution_authorization_scope_v6')`).Row().Scan(&version); err != nil {
		return err
	}
	switch version {
	case "ck_execution_authorization_scope_v6":
		return nil
	case "ck_execution_authorization_scope_v5":
		scope, _, ok := strings.Cut(executionAuthorizationScope, ",\n    ADD CONSTRAINT fk_execution_notebook_session")
		if !ok {
			return fmt.Errorf("cannot isolate execution scope")
		}
		return conn.Exec("ALTER TABLE execution_authorizations DROP CHECK ck_execution_authorization_scope_v5, " + scope).Error
	case "ck_execution_authorization_scope_v3":
		return conn.Exec("ALTER TABLE execution_authorizations DROP CHECK ck_execution_authorization_scope_v3, " + executionAuthorizationScope).Error
	case "ck_execution_authorization_scope_v2":
		return conn.Exec("ALTER TABLE execution_authorizations DROP CHECK ck_execution_authorization_scope_v2, " + executionAuthorizationScope).Error
	default:
		return conn.Exec(`ALTER TABLE execution_authorizations DROP CHECK ck_execution_authorization_generic_scope,
        DROP CHECK ck_execution_authorization_audience, ADD CONSTRAINT ck_execution_authorization_audience_v2 CHECK (
            audience IN ('model','quality','develop','transfer','service','duckdb','spark','ontology')), ` + executionAuthorizationScope).Error
	}
}

// OceanBase requires separate constraint statements. Install replacements
// before retiring the old checks, and inspect each step on resumption.
func installOceanBaseExecutionChecks(conn *gorm.DB) error {
	const table = "execution_authorizations"
	const audience = `ADD CONSTRAINT ck_execution_authorization_audience_v4 CHECK
		(audience IN ('model','quality','develop','transfer','service','duckdb','spark','ontology','trino','knowledge'))`
	const foreignKey = "ADD CONSTRAINT fk_execution_notebook_session"
	scope, relationship, found := strings.Cut(executionAuthorizationScope, ",\n    "+foreignKey)
	if !found {
		return fmt.Errorf("execution authorization scope and notebook foreign key must be separately installable")
	}
	for _, constraint := range []struct{ name, ddl string }{
		{"ck_execution_authorization_audience_v4", audience},
		{"ck_execution_authorization_scope_v6", scope},
		{"fk_execution_notebook_session", foreignKey + relationship},
	} {
		if !conn.Migrator().HasConstraint(table, constraint.name) {
			if err := conn.Exec("ALTER TABLE " + table + " " + constraint.ddl).Error; err != nil {
				return err
			}
		}
	}
	for _, obsolete := range []string{
		"ck_execution_authorization_audience", "ck_execution_authorization_audience_v2", "ck_execution_authorization_audience_v3", "ck_execution_authorization_scope_v5",
		"ck_execution_authorization_generic_scope", "ck_execution_authorization_scope_v2", "ck_execution_authorization_scope_v3",
	} {
		if conn.Migrator().HasConstraint(table, obsolete) {
			if err := conn.Exec("ALTER TABLE " + table + " DROP CONSTRAINT " + obsolete).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// The lock table requires principals. Its triggers join the same review and
// verification sequence as the other IAM triggers before catalog data is seeded.
func prepareOceanBaseIAMPrincipalLocks(conn *gorm.DB, triggers []string) ([]string, error) {
	const directory = "oceanbase_iam"
	files, err := fs.ReadDir(mysqlIAMFoundationSQL, directory)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		ddl, err := mysqlIAMFoundationSQL.ReadFile(directory + "/" + file.Name())
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(string(ddl), "CREATE TRIGGER ") {
			triggers = append(triggers, string(ddl))
			continue
		}
		if err := conn.Exec(string(ddl)).Error; err != nil {
			return nil, fmt.Errorf("prepare System OceanBase principal lock %s: %w", file.Name(), err)
		}
	}
	return triggers, nil
}

func retireExecutionTrigger(conn *gorm.DB, statement string) error {
	err := conn.Exec(statement).Error
	var denied *mysqlDriver.MySQLError
	if errors.As(err, &denied) && denied.Number == 1419 {
		return &schema.PendingMySQLTriggers{Statements: []string{statement}}
	}
	return err
}

// Replace the unnamed action check on the original Grant table. Retain the
// operator version check and the existing node shape and identity guards.
func installCreateGrantAction(conn *gorm.DB) error {
	const name = "ck_creator_write_action"
	return replaceSourceGrantCheck(conn, name, "c.check_clause LIKE '%operator_authorization_version%' AND c.check_clause LIKE '%metadata_read%'", creatorWriteCheck)
}

func replaceSourceGrantCheck(conn *gorm.DB, name, predicate, add string) error {
	var names []string
	if err := conn.Raw(`SELECT t.constraint_name FROM information_schema.table_constraints t
 JOIN information_schema.check_constraints c ON c.constraint_schema=t.constraint_schema AND c.constraint_name=t.constraint_name
 WHERE t.constraint_schema=DATABASE() AND t.table_name='engine_access_grants'
 AND t.constraint_type='CHECK' AND (t.constraint_name=? OR
 (`+predicate+`))`, name).Scan(&names).Error; err != nil {
		return err
	}
	var previous string
	for _, candidate := range names {
		if candidate == name {
			continue
		}
		if previous != "" || candidate == "" || strings.Contains(candidate, "`") {
			return errors.New("ambiguous or invalid source grant constraint")
		}
		previous = candidate
	}
	return schema.ReplaceMySQLCheck(conn, "engine_access_grants", previous, add, slices.Contains(names, name))
}

func installCreatorGrantOrigin(conn *gorm.DB) error {
	if !conn.Migrator().HasColumn("engine_access_grants", "creator_origin_id") {
		if err := conn.Exec(`ALTER TABLE engine_access_grants
 ADD COLUMN creator_origin_id CHAR(36) CHARACTER SET ascii COLLATE ascii_bin,
 ADD UNIQUE KEY uq_creator_grant_action(creator_origin_id,action)`).Error; err != nil {
			return err
		}
	}
	const add = `ADD CONSTRAINT ck_creator_grant_origin CHECK ((
 (approval_mode='table_creator' AND creator_origin_id IS NOT NULL AND recipient_type='user'
  AND recipient_id=operator_principal_id AND node_recursive IS NULL AND expiry_mode='until_revoked'
  AND action IN ('insert','update','delete','overwrite','alter_schema','drop')
  AND catalog_request_id IS NULL AND reason IS NULL)
 OR (creator_origin_id IS NULL AND (
 (approval_mode='catalog' AND catalog_request_id IS NOT NULL AND catalog_request_id=request_id AND reason IS NULL)
 OR (approval_mode='independent' AND catalog_request_id IS NULL AND reason IS NOT NULL
     AND reason=TRIM(reason) AND CHAR_LENGTH(reason) BETWEEN 1 AND 2000)
 OR (approval_mode IN ('task_production','upload_creation') AND catalog_request_id IS NULL AND reason IS NULL)))
 ) IS TRUE)`
	return replaceSourceGrantCheck(conn, "ck_creator_grant_origin", "c.check_clause LIKE '%catalog_request_id%' AND c.check_clause LIKE '%reason%'", add)
}

const creatorWriteCheck = `ADD CONSTRAINT ck_creator_write_action CHECK ((operator_authorization_version>0 AND
 (action IN ('read','metadata_read') OR
 (action='create' AND approval_mode='independent' AND recipient_type='user'
 AND expiry_mode='at_time' AND node_recursive=0
 AND JSON_UNQUOTE(JSON_EXTRACT(catalog_path,'$.segments[last].kind'))='directory') OR
 (approval_mode IN ('independent','table_creator') AND metadata_target IS NULL AND file_composition IS NULL AND scope_boundary IS NULL
 AND catalog_path->>'$.segments[0].term'='server'
 AND recipient_type IN ('user','department','project_group') AND action IN ('insert','update','delete','overwrite','create','alter_schema','drop')
 AND (JSON_LENGTH(catalog_path,'$.segments')=1 OR catalog_path->>'$.segments[1].term' IN ('database','schema'))
 AND ((node_recursive=1 AND JSON_LENGTH(catalog_path,'$.segments') IN (1,2)) OR
 (node_recursive IS NULL AND action<>'create' AND JSON_LENGTH(catalog_path,'$.segments')=3
 AND catalog_path->>'$.segments[2].term'='table'))))) IS TRUE)`
