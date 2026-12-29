package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/addp/common/cleanup"
	"github.com/addp/common/dataprotection/projectionstore"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/exportartifact"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	"github.com/addp/manager/internal/config"
	"github.com/addp/manager/internal/models"
	"gorm.io/gorm"
)

// DatabaseVersion advances whenever prepareManagerPostgres or
// prepareManagerMySQL gains a schema change that must run for existing
// installations. Cleanup resolution is persisted by MigrateCleanupArtifactSchema,
// so existing Manager databases must re-enter the owner migration once.
const DatabaseVersion int64 = 4

func platformDatabaseConfig(cfg *config.Config) database.Config {
	return database.Config{Host: cfg.DBHost, Port: cfg.DBPort, DBName: cfg.DBName, Schema: "manager", ConnectTimeout: 5 * time.Second}
}

// PrepareDatabase owns Manager's installation. The root launcher supplies the
// same deployment identity used by the other module installers.
func PrepareDatabase(ctx context.Context, pg database.Config, index, endpoint string, reconcile func(context.Context, *gorm.DB, *ContentIndexDeliveryRepository) error) error {
	db, err := bootstrap.OpenPlatformInstallation(pg, "manager")
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	db = db.WithContext(ctx)
	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		return err
	}
	if db.Dialector.Name() == "mysql" {
		// The protection store holds and verifies its own schema revision and
		// connection-scoped migration lock before Manager publishes its revision.
		if _, err := projectionstore.Migrate(db, "manager", "manager", nil); err != nil {
			return err
		}
		err = schema.MigrateMySQL(db, "manager", DatabaseVersion, prepareManagerMySQL)
	} else {
		err = schema.Migrate(db, "manager", DatabaseVersion, prepareManagerPostgres)
	}
	if err != nil {
		return err
	}
	return confirmDeployedSearchTarget(ctx, db, index, endpoint, reconcile)
}

func prepareManagerPostgres(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.EmbeddingConfiguration{}, &models.InferenceScenarioBinding{}); err != nil {
		return err
	}
	if err := migrateImportSources(db); err != nil {
		return fmt.Errorf("prepare Manager import sources: %w", err)
	}
	if err := exportartifact.EnsureStore(db, "manager.export_sessions"); err != nil {
		return fmt.Errorf("failed to ensure export session store: %w", err)
	}
	if err := migrateImportObjectReferences(db); err != nil {
		return err
	}
	if err := dropLegacyExportSessionTransferTaskID(db); err != nil {
		return fmt.Errorf("failed to remove legacy export session transfer task identity: %w", err)
	}

	var vectorAvailable bool
	if err := db.Raw("SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_available_extensions WHERE name='vector')").Scan(&vectorAvailable).Error; err != nil {
		return err
	}
	if vectorAvailable {
		if err := ensureEmbeddingArtifactStateSchema(db, models.EmbeddingVectorDimension); err != nil {
			return fmt.Errorf("failed to ensure embedding artifact state schema: %w", err)
		}
		if err := db.AutoMigrate(&models.EmbeddingTask{}); err != nil {
			return err
		}
		if err := ensureEmbeddingTaskDefinitionSchema(db); err != nil {
			return err
		}
	}
	if err := ensureEmbeddingConfigurationSchema(db); err != nil {
		return fmt.Errorf("failed to ensure embedding configuration schema: %w", err)
	}
	if err := preparePreviewPolicies(db); err != nil {
		return fmt.Errorf("prepare Manager preview policies: %w", err)
	}
	if err := dropLegacyQuickViewTables(db); err != nil {
		return fmt.Errorf("failed to drop legacy quick view tables: %w", err)
	}
	if err := dropLegacyCADPreviewTables(db); err != nil {
		return fmt.Errorf("failed to drop legacy CAD preview tables: %w", err)
	}
	return prepareManagerStores(db)
}

func prepareManagerStores(db *gorm.DB) error {
	if err := db.Exec("CREATE TABLE IF NOT EXISTS manager.content_search_binding (singleton integer PRIMARY KEY CHECK (singleton=1), index_name varchar(128) NOT NULL)").Error; err != nil {
		return err
	}
	if err := db.AutoMigrate(&models.ProtectionRead{}); err != nil {
		return fmt.Errorf("prepare Manager protection reads: %w", err)
	}
	if err := ensureTaskDefinitionSchema(db); err != nil {
		return fmt.Errorf("failed to ensure unified Manager task definition schema: %w", err)
	}
	if err := preparePreviewArtifacts(db); err != nil {
		return err
	}
	if err := ensureDataProfileSchema(db); err != nil {
		return fmt.Errorf("failed to ensure data profile schema: %w", err)
	}
	if err := MigrateCleanupArtifactSchema(db); err != nil {
		return err
	}
	if db.Dialector.Name() == "mysql" {
		// Return all DBA statements together before certifying the owner revision.
		if err := cleanup.PrepareMySQLResultTable(db, "manager"); err != nil {
			return err
		}
		if err := prepareManagerMySQLTables(db, mysqlContentIndexTables); err != nil {
			return err
		}
		if err := schema.CheckMySQLTriggers(db, append(contentIndexMySQLTriggers(), cleanup.MySQLResultUpdateGuard)); err != nil {
			return err
		}
	} else {
		if err := cleanup.MigrateResults(db, "manager"); err != nil {
			return err
		}
		if err := MigrateContentIndexDeliverySchema(db); err != nil {
			return fmt.Errorf("failed to ensure content index delivery schema: %w", err)
		}
	}
	if err := MigrateSearchSchema(db); err != nil {
		return fmt.Errorf("failed to migrate Manager search schema: %w", err)
	}
	if db.Dialector.Name() == "postgres" {
		if err := normalizePreviewArtifactSchemaNames(db); err != nil {
			return err
		}
	}
	if err := PrepareSearchMaintenance(db); err != nil {
		return err
	}
	if db.Dialector.Name() == "mysql" {
		return nil
	}
	_, err := projectionstore.Migrate(db, "manager", "manager", nil)
	return err
}

func prepareManagerMySQL(db *gorm.DB) error {
	if err := prepareManagerMySQLTables(db, mysqlInferenceSettingsTables); err != nil {
		return err
	}
	if err := migrateImportSources(db); err != nil {
		return err
	}
	if err := exportartifact.EnsureStore(db, "manager.export_sessions"); err != nil {
		return err
	}
	if err := MigratePreviewStateSchema(db); err != nil {
		return err
	}
	if err := preparePreviewPolicies(db); err != nil {
		return err
	}
	return prepareManagerStores(db)
}

// HasEmbeddingStorage reads the installed capability. A partially installed
// PostgreSQL vector schema must be repaired during deployment.
func HasEmbeddingStorage(db *gorm.DB) (bool, error) {
	if db.Dialector.Name() == "mysql" {
		return false, nil
	}
	var state struct{ Extension, Artifacts, Tasks bool }
	err := db.Raw(`SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_extension WHERE extname = 'vector') AS extension,
		to_regclass('manager.embeddings') IS NOT NULL AS artifacts,
		to_regclass('manager.embedding_tasks') IS NOT NULL AS tasks`).Scan(&state).Error
	if err != nil {
		return false, err
	}
	if state.Extension != state.Artifacts || state.Artifacts != state.Tasks {
		return false, fmt.Errorf("incomplete Manager embedding storage")
	}
	return state.Artifacts, nil
}

func InitDatabase(cfg *config.Config) (*gorm.DB, error) {
	db, err := bootstrap.OpenPlatformRuntime(platformDatabaseConfig(cfg), "manager", &gorm.Config{})
	if err != nil {
		return nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("failed to get underlying sql.DB: %w", err)
	}

	// Retain connections across concurrent tile requests, then release the
	// unused burst capacity independently of the lifetime of busy connections.
	sqlDB.SetMaxOpenConns(100)
	sqlDB.SetMaxIdleConns(20)
	sqlDB.SetConnMaxIdleTime(time.Minute)
	sqlDB.SetConnMaxLifetime(10 * time.Minute)

	if err := schema.Require(db, "common", schema.CommonVersion); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	if err := schema.Require(db, "manager", DatabaseVersion); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}

	return db, nil
}

func dropLegacyExportSessionTransferTaskID(db *gorm.DB) error {
	if db == nil || !db.Migrator().HasColumn("manager.export_sessions", "transfer_task_id") {
		return nil
	}
	return db.Migrator().DropColumn("manager.export_sessions", "transfer_task_id")
}

func preparePreviewArtifacts(db *gorm.DB) error {
	if db.Dialector.Name() == "mysql" {
		return prepareManagerMySQLTables(db, mysqlPreviewArtifactTables)
	}
	if err := ensureTileCacheStateSchema(db); err != nil {
		return fmt.Errorf("failed to ensure tile cache state schema: %w", err)
	}
	if err := ensureVectorMaterializedViewSchema(db); err != nil {
		return fmt.Errorf("failed to ensure vector materialized view schema: %w", err)
	}
	if err := ensureRasterCOGSchema(db); err != nil {
		return fmt.Errorf("failed to ensure raster COG schema: %w", err)
	}
	if err := ensureRasterMosaicSchema(db); err != nil {
		return fmt.Errorf("failed to ensure raster mosaic schema: %w", err)
	}
	if err := ensureVectorTileSetSchema(db); err != nil {
		return fmt.Errorf("failed to ensure vector tile set schema: %w", err)
	}
	if err := ensureModel3DGLBSchema(db); err != nil {
		return fmt.Errorf("failed to ensure model 3d GLB schema: %w", err)
	}
	if err := ensureGaussianSplatKSplatSchema(db); err != nil {
		return fmt.Errorf("failed to ensure gaussian splat KSplat schema: %w", err)
	}
	if err := ensurePointCloudCOPCSchema(db); err != nil {
		return fmt.Errorf("failed to ensure point cloud COPC schema: %w", err)
	}
	if err := ensurePPTXPDFSchema(db); err != nil {
		return fmt.Errorf("failed to ensure PPTX PDF schema: %w", err)
	}
	if err := ensureModel3DTilesSchema(db); err != nil {
		return fmt.Errorf("failed to ensure model 3d tiles schema: %w", err)
	}
	return nil
}

func preparePreviewPolicies(db *gorm.DB) error {
	if db.Dialector.Name() == "mysql" {
		return prepareManagerMySQLTables(db, mysqlPreviewPolicyTables)
	}
	if err := db.AutoMigrate(&models.QuickViewPolicy{}, &models.BaseMapProvider{}); err != nil {
		return err
	}
	return db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS uq_manager_base_map_scope_provider
		ON manager.base_map_providers (scope_type, COALESCE(tenant_id, 0), provider)`).Error
}

func dropLegacyCADPreviewTables(db *gorm.DB) error {
	if err := db.Exec(`
		DELETE FROM common.task_executions
		WHERE module = 'manager'
		  AND task_type = 'cad_preview_generation'
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`DROP TABLE IF EXISTS manager.cad_previews`).Error; err != nil {
		return err
	}
	return db.Exec(`DROP TABLE IF EXISTS manager.cad_preview_tasks`).Error
}

func ensureDataProfileSchema(db *gorm.DB) error {
	if db.Dialector.Name() == "mysql" {
		return prepareManagerMySQLTables(db, mysqlProfileTables)
	}
	return db.AutoMigrate(&models.DataProfile{}, &models.DataProfileField{})
}

func ensureTaskDefinitionSchema(db *gorm.DB) error {
	if db.Dialector.Name() == "mysql" {
		return prepareManagerMySQLTables(db, mysqlTaskDefinitionTables)
	}
	legacyTables := []string{
		"vector_materialized_view_tasks",
		"vector_tile_cache_tasks",
		"vector_tile_set_tasks",
		"raster_cog_tasks",
		"raster_mosaic_tasks",
		"model_3d_glb_tasks",
		"model3d_tiles_tasks",
		"model_3d_tiles_tasks",
		"gaussian_splat_ksplat_tasks",
		"point_cloud_copc_tasks",
	}
	var hasLegacy bool
	for _, table := range legacyTables {
		var exists bool
		if err := db.Raw(`SELECT to_regclass(?) IS NOT NULL`, "manager."+table).Scan(&exists).Error; err != nil {
			return err
		}
		hasLegacy = hasLegacy || exists
	}
	if hasLegacy {
		resultTables := []string{"vector_tile_cache", "vector_materialized_view", "raster_cog", "model_3d_glb", "model3d_tiles", "gaussian_splat_ksplat", "point_cloud_copc"}
		for _, table := range resultTables {
			if !db.Migrator().HasTable("manager." + table) {
				continue
			}
			if err := db.Exec(fmt.Sprintf(`UPDATE manager.%q SET task_id = NULL, last_execution_id = NULL`, table)).Error; err != nil {
				return err
			}
		}
		if err := db.Exec(`DELETE FROM common.task_executions WHERE module = 'manager' AND task_type IN ?`, ManagerDerivedTaskTypes()).Error; err != nil {
			return err
		}
	}
	for _, table := range legacyTables {
		if err := db.Exec(fmt.Sprintf(`DROP TABLE IF EXISTS manager.%q CASCADE`, table)).Error; err != nil {
			return err
		}
	}
	if err := db.AutoMigrate(&models.TaskDefinition{}, &models.TaskResourceBinding{}); err != nil {
		return err
	}
	if err := normalizeTaskDefinitionBindingStatus(db); err != nil {
		return err
	}
	if err := db.Exec(`
		CREATE INDEX IF NOT EXISTS idx_manager_task_definitions_tenant_binding_status
		ON manager.task_definitions (tenant_id, binding_status)
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS uq_manager_task_definition_semantic
		ON manager.task_definitions (tenant_id, task_type, semantic_key)
		WHERE deleted_at IS NULL AND semantic_key <> ''
	`).Error; err != nil {
		return err
	}
	return db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS uq_manager_task_resource_binding
		ON manager.task_resource_bindings (task_definition_id, role, ordinal)
	`).Error
}

func normalizeTaskDefinitionBindingStatus(db *gorm.DB) error {
	return db.Exec(`
		UPDATE manager.task_definitions
		SET binding_status = 'missing',
			binding_issue = last_execution_status,
			last_execution_status = NULL
		WHERE last_execution_status IN ('missing_engine', 'missing_source')
	`).Error
}

func ensureVectorTileSetSchema(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.VectorTileSetTask{}); err != nil {
		return err
	}
	if err := db.Exec(`UPDATE manager.task_definitions SET schedule = '', next_run_at = NULL WHERE task_type = 'vector_tile_set_generation' AND (COALESCE(schedule, '') <> '' OR next_run_at IS NOT NULL)`).Error; err != nil {
		return err
	}
	if err := db.Exec(`DROP INDEX IF EXISTS manager.idx_vector_tile_set_tasks_schedule`).Error; err != nil {
		return err
	}
	return db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_vector_tile_set_tasks_semantic_unique
		ON manager.task_definitions (tenant_id, task_type, (config->>'semantic_hash'))
		WHERE deleted_at IS NULL AND task_type = 'vector_tile_set_generation'
	`).Error
}

func dropLegacyQuickViewTables(db *gorm.DB) error {
	legacyTaskTypes := []string{
		"quick_view_optimization",
		"quick_view_optimization_generation",
		"vector_quick_view_target_generation",
		"tile_cache_generation",
		"cog_artifact_generation",
		"mvt_generation",
		"model_3d_quick_view_generation",
		"model_3d_tiles_generation",
		"gaussian_splat_quick_view_generation",
	}
	if err := db.Exec(`
		DELETE FROM common.task_executions
		WHERE module = 'manager'
		  AND task_type IN ?
	`, legacyTaskTypes).Error; err != nil {
		return err
	}

	legacyTables := []string{
		"quick_view",
		"quick_view_optimization",
		"quick_view_optimization_tasks",
		"vector_quick_view_target_tasks",
		"vector_quick_view_targets",
		"model_3d_quick_view_tasks",
		"model_3d_quick_view",
		"gaussian_splat_quick_view_tasks",
		"gaussian_splat_quick_view",
		"tile_cache",
		"tile_cache_tasks",
		"cog_artifacts",
		"cog_artifact_tasks",
		"vector_tile_cache_artifacts",
		"mvt_tasks",
	}
	for _, table := range legacyTables {
		if err := db.Exec(fmt.Sprintf(`DROP TABLE IF EXISTS manager.%q`, table)).Error; err != nil {
			return err
		}
	}
	return nil
}

func normalizePreviewArtifactSchemaNames(db *gorm.DB) error {
	constraints := []struct {
		tableName     string
		legacyName    string
		canonicalName string
	}{
		{"preview_state", "quick_view_pkey", "preview_state_pkey"},
		{"vector_materialized_view_tasks", "vector_quick_view_target_tasks_pkey", "vector_materialized_view_tasks_pkey"},
		{"vector_materialized_view", "vector_quick_view_targets_pkey", "vector_materialized_view_pkey"},
		{"model_3d_glb_tasks", "model_3d_quick_view_tasks_pkey", "model_3d_glb_tasks_pkey"},
		{"model_3d_glb", "model_3d_quick_view_pkey", "model_3d_glb_pkey"},
		{"gaussian_splat_ksplat_tasks", "gaussian_splat_quick_view_tasks_pkey", "gaussian_splat_ksplat_tasks_pkey"},
		{"gaussian_splat_ksplat", "gaussian_splat_quick_view_pkey", "gaussian_splat_ksplat_pkey"},
	}
	for _, constraint := range constraints {
		if err := db.Exec(fmt.Sprintf(`
			DO $$
			BEGIN
				IF EXISTS (
					SELECT 1
					FROM pg_constraint
					WHERE conrelid = to_regclass('manager.%s')
					  AND conname = '%s'
				) AND NOT EXISTS (
					SELECT 1
					FROM pg_constraint
					WHERE conrelid = to_regclass('manager.%s')
					  AND conname = '%s'
				) THEN
					EXECUTE format(
						'ALTER TABLE manager.%%I RENAME CONSTRAINT %%I TO %%I',
						'%s', '%s', '%s'
					);
				END IF;
			END $$;
		`,
			constraint.tableName,
			constraint.legacyName,
			constraint.tableName,
			constraint.canonicalName,
			constraint.tableName,
			constraint.legacyName,
			constraint.canonicalName,
		)).Error; err != nil {
			return err
		}
	}

	legacyIndexes := []string{
		"idx_qvo_tasks_tenant",
		"idx_qvo_tasks_schedule",
		"idx_qvo_tasks_last_execution",
		"idx_qvo_tasks_deleted_at",
		"idx_qvo_tenant_item_fingerprint",
		"idx_qvo_tenant_item",
		"idx_qvo_task",
		"idx_qvo_execution",
		"idx_qvo_status",
		"idx_qvo_deleted_at",
		"idx_qvo_current_target_unique",
		"idx_model_3d_quick_view_tasks_tenant",
		"idx_model_3d_quick_view_tasks_last_execution",
		"idx_model_3d_quick_view_tasks_deleted_at",
		"idx_model_3d_quick_view_tasks_source_unique",
		"idx_model_3d_quick_view_tenant_item",
		"idx_model_3d_quick_view_tenant_item_fingerprint",
		"idx_model_3d_quick_view_task",
		"idx_model_3d_quick_view_execution",
		"idx_model_3d_quick_view_status",
		"idx_model_3d_quick_view_deleted_at",
		"idx_model_3d_quick_view_current_unique",
		"idx_gaussian_splat_quick_view_tasks_tenant",
		"idx_gaussian_splat_quick_view_tasks_last_execution",
		"idx_gaussian_splat_quick_view_tasks_deleted_at",
		"idx_gaussian_splat_quick_view_tasks_source_unique",
		"idx_gaussian_splat_quick_view_tenant_item",
		"idx_gaussian_splat_quick_view_tenant_item_fingerprint",
		"idx_gaussian_splat_quick_view_task",
		"idx_gaussian_splat_quick_view_execution",
		"idx_gaussian_splat_quick_view_status",
		"idx_gaussian_splat_quick_view_deleted_at",
		"idx_gaussian_splat_quick_view_current_unique",
	}
	for _, indexName := range legacyIndexes {
		if err := db.Exec(fmt.Sprintf(`DROP INDEX IF EXISTS manager.%q`, indexName)).Error; err != nil {
			return err
		}
	}
	return nil
}

func ensureTileCacheStateSchema(db *gorm.DB) error {
	var legacyQuickViewColumns int64
	if err := db.Raw(`
		SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_schema = 'manager'
		  AND table_name = 'preview_state'
		  AND column_name IN (
		    'engine_id', 'schema_name', 'table_name', 'min_zoom', 'max_zoom',
		    'actual_max_zoom', 'total_tiles', 'cached_tiles', 'fingerprint',
		    'extent', 'extent_srid', 'optimization_config', 'preparation_status',
		    'started_at', 'completed_at', 'item_id'
		  )
	`).Scan(&legacyQuickViewColumns).Error; err != nil {
		return err
	}

	var quickViewDerivedColumns int64
	if err := db.Raw(`
		SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_schema = 'manager'
		  AND table_name = 'preview_state'
		  AND column_name IN (
		    'can_use_quick_view', 'can_generate_vector_tile_cache', 'default_artifact_id',
		    'status', 'unavailable_reason', 'last_checked_at'
		  )
	`).Scan(&quickViewDerivedColumns).Error; err != nil {
		return err
	}

	var quickViewRequiredColumns int64
	if err := db.Raw(`
		SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_schema = 'manager'
		  AND table_name = 'preview_state'
		  AND column_name IN ('item_fingerprint', 'preferred_mode')
	`).Scan(&quickViewRequiredColumns).Error; err != nil {
		return err
	}

	if legacyQuickViewColumns > 0 || quickViewDerivedColumns > 0 || quickViewRequiredColumns < 2 {
		if err := db.Exec(`DROP TABLE IF EXISTS manager.preview_state`).Error; err != nil {
			return err
		}
	}
	if err := MigratePreviewStateSchema(db); err != nil {
		return err
	}

	var tileTaskLegacyColumns int64
	if err := db.Raw(`
		SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_schema = 'manager'
		  AND table_name = 'vector_tile_cache_tasks'
		  AND column_name IN ('engine_id', 'schema_name', 'table_name', 'min_zoom', 'max_zoom', 'optimization_config')
	`).Scan(&tileTaskLegacyColumns).Error; err != nil {
		return err
	}

	var hasTileTaskConfig bool
	if err := db.Raw(`
		SELECT EXISTS (
			SELECT 1
			FROM information_schema.columns
			WHERE table_schema = 'manager'
			  AND table_name = 'vector_tile_cache_tasks'
			  AND column_name = 'config'
		)
	`).Scan(&hasTileTaskConfig).Error; err != nil {
		return err
	}

	if tileTaskLegacyColumns > 0 || !hasTileTaskConfig {
		if err := db.Exec(`DROP TABLE IF EXISTS manager.vector_tile_cache_tasks`).Error; err != nil {
			return err
		}
	}

	var hasTileCacheItemFingerprint bool
	if err := db.Raw(`
		SELECT EXISTS (
			SELECT 1
			FROM information_schema.columns
			WHERE table_schema = 'manager'
			  AND table_name = 'vector_tile_cache'
			  AND column_name = 'item_fingerprint'
		)
	`).Scan(&hasTileCacheItemFingerprint).Error; err != nil {
		return err
	}
	if !hasTileCacheItemFingerprint {
		if err := db.Exec(`DROP TABLE IF EXISTS manager.vector_tile_cache`).Error; err != nil {
			return err
		}
	}

	var tileCacheIdentityColumns int64
	if err := db.Raw(`
		SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_schema = 'manager'
		  AND table_name = 'vector_tile_cache'
		  AND column_name IN ('source_version', 'profile_hash')
	`).Scan(&tileCacheIdentityColumns).Error; err != nil {
		return err
	}
	if tileCacheIdentityColumns != 2 {
		if err := db.Exec(`DROP TABLE IF EXISTS manager.vector_tile_cache`).Error; err != nil {
			return err
		}
	}

	var tileCacheConfigHashColumn int64
	if err := db.Raw(`
		SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_schema = 'manager'
		  AND table_name = 'vector_tile_cache'
		  AND column_name = 'config_hash'
	`).Scan(&tileCacheConfigHashColumn).Error; err != nil {
		return err
	}
	if tileCacheConfigHashColumn > 0 {
		if err := db.Exec(`DROP TABLE IF EXISTS manager.vector_tile_cache`).Error; err != nil {
			return err
		}
	}

	if err := db.AutoMigrate(&models.TileCacheTask{}, &models.TileCache{}); err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.task_definitions
		SET schedule = '', next_run_at = NULL
		WHERE task_type = 'vector_tile_cache_generation'
		  AND (COALESCE(schedule, '') <> '' OR next_run_at IS NOT NULL)
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`DROP INDEX IF EXISTS manager.idx_vector_tile_cache_tasks_schedule`).Error; err != nil {
		return err
	}
	if err := db.Exec(`DROP INDEX IF EXISTS manager.idx_vector_tile_cache_tasks_source_format_unique`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		DELETE FROM manager.task_definitions
		WHERE task_type = 'vector_tile_cache_generation'
		  AND (config->'tile' ? 'format'
		   OR COALESCE(config->'tile'->>'archive_format', '') <> 'pmtiles'
		   OR COALESCE(config->'tile'->>'tile_type', '') <> 'mvt'
		   OR COALESCE(config->>'profile_hash', '') = ''
		   OR COALESCE(config->'storage'->>'storage_ref', '') = '')
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		DELETE FROM common.task_executions AS execution
		WHERE execution.module = 'manager'
		  AND execution.task_type = 'vector_tile_cache_generation'
		  AND NOT EXISTS (
			SELECT 1
			FROM manager.task_definitions AS task
			WHERE task.id::text = execution.source_task_id
			  AND task.tenant_id = execution.tenant_id
			  AND task.task_type = 'vector_tile_cache_generation'
		  )
	`).Error; err != nil {
		return err
	}
	if err := normalizePreviewStateViewState(db); err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.task_definitions
		SET config = config - 'preparation'
		WHERE task_type = 'vector_tile_cache_generation' AND config ? 'preparation'
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		DELETE FROM manager.preview_state
		WHERE COALESCE(item_fingerprint, '') = ''
		   OR item_fingerprint LIKE 'locator:%'
		   OR COALESCE(locator, '') = ''
		   OR locator NOT LIKE 'addp://engine/%/path/%?%item_id=%'
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		DELETE FROM manager.vector_tile_cache
		WHERE COALESCE(item_fingerprint, '') = ''
		   OR item_fingerprint LIKE 'locator:%'
		   OR COALESCE(locator, '') = ''
		   OR locator NOT LIKE 'addp://engine/%/path/%?%item_id=%'
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`ALTER TABLE manager.task_definitions ALTER COLUMN enabled DROP DEFAULT`).Error; err != nil {
		return err
	}
	if err := db.Exec(`DROP INDEX IF EXISTS manager.idx_vector_tile_cache_tenant_fingerprint_config_unique`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_vector_tile_cache_tasks_source_profile_unique
		ON manager.task_definitions (
			tenant_id,
			task_type,
			(config->'target'->>'item_fingerprint'),
			(config->>'profile_hash')
		)
		WHERE deleted_at IS NULL AND task_type = 'vector_tile_cache_generation'
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE common.task_executions
		SET metadata = jsonb_set(
			metadata,
			'{tile_generation_target}',
			((metadata->'tile_generation_target') - 'prepared_3857') || jsonb_build_object(
				'target_kind',
				CASE
					WHEN metadata->'tile_generation_target'->>'target_kind' IS NOT NULL
						THEN metadata->'tile_generation_target'->>'target_kind'
					WHEN metadata->'tile_generation_target'->>'prepared_3857' = 'true'
						AND (
							metadata->'tile_generation_target'->>'table' LIKE 'addp_qvo_%'
							OR metadata->'tile_generation_target'->>'table' LIKE 'addp_vmv_%'
						)
						THEN 'source_schema_materialized_view'
					WHEN metadata->'tile_generation_target'->>'prepared_3857' = 'true'
						THEN 'external_3857_materialized_view'
					ELSE 'source_table'
				END
			),
			true
		)
		WHERE module = 'manager'
		  AND task_type = 'vector_tile_cache_generation'
		  AND metadata ? 'tile_generation_target'
		  AND (
		    NOT (metadata->'tile_generation_target' ? 'target_kind')
		    OR metadata->'tile_generation_target' ? 'prepared_3857'
		  )
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		DROP INDEX IF EXISTS manager.idx_vector_tile_cache_tenant_fingerprint_format_unique;
		CREATE UNIQUE INDEX IF NOT EXISTS idx_vector_tile_cache_tenant_fingerprint_profile_unique
		ON manager.vector_tile_cache (tenant_id, item_fingerprint, profile_hash)
		WHERE deleted_at IS NULL
	`).Error; err != nil {
		return err
	}
	return nil
}

func normalizePreviewStateViewState(db *gorm.DB) error {
	if err := db.Exec(`
		WITH normalized AS (
			SELECT
				id,
				CASE
					WHEN jsonb_typeof(view_state->'basic_preview') = 'object' THEN view_state->'basic_preview'
					ELSE '{}'::jsonb
				END AS basic_state,
				CASE
					WHEN jsonb_typeof(view_state->'quick_view') = 'object' THEN view_state->'quick_view'
					ELSE '{}'::jsonb
				END AS quick_state,
				COALESCE(view_state->'map', '{}'::jsonb) AS flat_map_state,
				(
					COALESCE(view_state->'model_3d', '{}'::jsonb) ||
					COALESCE(view_state->'tiles_3d', '{}'::jsonb) ||
					COALESCE(view_state->'gaussian_splat', '{}'::jsonb)
				) AS flat_scene_3d_state
			FROM manager.preview_state
		)
		UPDATE manager.preview_state AS qv
		SET view_state = jsonb_build_object(
			'basic_preview',
			jsonb_strip_nulls(jsonb_build_object(
				'map',
				NULLIF(normalized.basic_state->'map', '{}'::jsonb),
				'scene_3d',
				NULLIF((
					COALESCE(normalized.basic_state->'model_3d', '{}'::jsonb) ||
					COALESCE(normalized.basic_state->'tiles_3d', '{}'::jsonb) ||
					COALESCE(normalized.basic_state->'gaussian_splat', '{}'::jsonb) ||
					COALESCE(normalized.basic_state->'scene_3d', '{}'::jsonb)
				), '{}'::jsonb),
				'table',
				NULLIF(normalized.basic_state->'table', '{}'::jsonb)
			)),
			'quick_view',
			jsonb_strip_nulls(jsonb_build_object(
				'map',
				NULLIF((
					normalized.flat_map_state ||
					COALESCE(normalized.quick_state->'map', '{}'::jsonb)
				), '{}'::jsonb),
				'scene_3d',
				NULLIF((
					normalized.flat_scene_3d_state ||
					COALESCE(normalized.quick_state->'model_3d', '{}'::jsonb) ||
					COALESCE(normalized.quick_state->'tiles_3d', '{}'::jsonb) ||
					COALESCE(normalized.quick_state->'gaussian_splat', '{}'::jsonb) ||
					COALESCE(normalized.quick_state->'scene_3d', '{}'::jsonb)
				), '{}'::jsonb),
				'table',
				NULLIF(normalized.quick_state->'table', '{}'::jsonb)
			))
		)
		FROM normalized
		WHERE qv.id = normalized.id
		  AND (
			  qv.view_state ? 'map'
			  OR qv.view_state ? 'model_3d'
			  OR qv.view_state ? 'tiles_3d'
			  OR qv.view_state ? 'gaussian_splat'
			  OR normalized.basic_state ? 'model_3d'
			  OR normalized.basic_state ? 'tiles_3d'
			  OR normalized.basic_state ? 'gaussian_splat'
			  OR normalized.quick_state ? 'model_3d'
			  OR normalized.quick_state ? 'tiles_3d'
			  OR normalized.quick_state ? 'gaussian_splat'
		  )
	`).Error; err != nil {
		return err
	}
	return db.Exec(`
		COMMENT ON COLUMN manager.preview_state.view_state IS
		'预览交互状态。顶层按显示模式分为 basic_preview 和 quick_view，模式内按渲染域保存 map 地图视口、scene_3d 三维相机和 table 表格显示状态'
	`).Error
}

func ensureVectorMaterializedViewSchema(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.VectorMaterializedViewTask{}, &models.VectorMaterializedView{}); err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.task_definitions
		SET enabled = false
		WHERE task_type = 'vector_materialized_view_generation' AND enabled IS NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.task_definitions
		SET created_at = NOW()
		WHERE task_type = 'vector_materialized_view_generation' AND created_at IS NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.task_definitions
		SET updated_at = NOW()
		WHERE task_type = 'vector_materialized_view_generation' AND updated_at IS NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.vector_materialized_view
		SET created_at = NOW()
		WHERE created_at IS NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.vector_materialized_view
		SET updated_at = NOW()
		WHERE updated_at IS NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		ALTER TABLE manager.task_definitions
			ALTER COLUMN id TYPE BIGINT,
			ALTER COLUMN tenant_id TYPE BIGINT,
			ALTER COLUMN created_by TYPE BIGINT,
			ALTER COLUMN enabled SET NOT NULL,
			ALTER COLUMN created_at SET NOT NULL,
			ALTER COLUMN updated_at SET NOT NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		ALTER TABLE manager.vector_materialized_view
			ALTER COLUMN id TYPE BIGINT,
			ALTER COLUMN tenant_id TYPE BIGINT,
			ALTER COLUMN item_id TYPE BIGINT,
			ALTER COLUMN task_id TYPE BIGINT,
			ALTER COLUMN source_engine_id TYPE BIGINT,
			ALTER COLUMN source_srid TYPE BIGINT,
			ALTER COLUMN target_srid TYPE BIGINT,
			ALTER COLUMN render_extent_srid TYPE BIGINT,
			ALTER COLUMN created_by TYPE BIGINT,
			ALTER COLUMN created_at SET NOT NULL,
			ALTER COLUMN updated_at SET NOT NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`DROP INDEX IF EXISTS manager.idx_manager_vector_materialized_view_tasks_deleted_at`).Error; err != nil {
		return err
	}
	if err := db.Exec(`DROP INDEX IF EXISTS manager.idx_manager_vector_materialized_view_generation_deleted_at`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_vector_materialized_view_current_unique
		ON manager.vector_materialized_view (tenant_id, item_fingerprint, source_geometry_column, target_srid)
		WHERE deleted_at IS NULL
	`).Error; err != nil {
		return err
	}
	return nil
}

func ensureRasterCOGSchema(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.RasterCOGTask{}, &models.RasterCOG{}); err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.task_definitions
		SET config = jsonb_set(config - 'artifact', '{result}', config->'artifact', true)
		WHERE task_type = 'raster_cog_generation' AND config ? 'artifact'
		  AND NOT (config ? 'result')
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.task_definitions
		SET config = config - 'artifact'
		WHERE task_type = 'raster_cog_generation' AND config ? 'artifact'
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.task_definitions
		SET enabled = false
		WHERE task_type = 'raster_cog_generation' AND enabled IS NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		ALTER TABLE manager.task_definitions
			ALTER COLUMN id TYPE BIGINT,
			ALTER COLUMN tenant_id TYPE BIGINT,
			ALTER COLUMN created_by TYPE BIGINT,
			ALTER COLUMN enabled SET NOT NULL,
			ALTER COLUMN created_at SET NOT NULL,
			ALTER COLUMN updated_at SET NOT NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		return tx.Exec(`
            CREATE UNIQUE INDEX IF NOT EXISTS idx_raster_cog_current_message_unique
            ON manager.raster_cog (tenant_id, item_fingerprint, (coalesce(metadata->'grib_map'->>'message', '')))
            WHERE deleted_at IS NULL AND status <> 'deleted';
            CREATE UNIQUE INDEX IF NOT EXISTS idx_raster_cog_tasks_source_message_unique
            ON manager.task_definitions (tenant_id, task_type, (config->'target'->>'item_fingerprint'), (coalesce(config->'raster'->>'message', '')))
            WHERE deleted_at IS NULL AND task_type = 'raster_cog_generation';
            DROP INDEX IF EXISTS manager.idx_raster_cog_current_unique;
            DROP INDEX IF EXISTS manager.idx_raster_cog_tasks_source_unique;
        `).Error
	}); err != nil {
		return err
	}
	if err := db.Exec(`
		ALTER TABLE manager.raster_cog
			ALTER COLUMN source_crs TYPE TEXT
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		ALTER TABLE manager.raster_cog
			DROP COLUMN IF EXISTS source_locator
	`).Error; err != nil {
		return err
	}
	return nil
}

func ensureRasterMosaicSchema(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.RasterMosaicTask{}); err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.task_definitions
		SET enabled = false
		WHERE task_type = 'raster_mosaic_generation' AND enabled IS NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		ALTER TABLE manager.task_definitions
			ALTER COLUMN id TYPE BIGINT,
			ALTER COLUMN tenant_id TYPE BIGINT,
			ALTER COLUMN created_by TYPE BIGINT,
			ALTER COLUMN enabled SET NOT NULL,
			ALTER COLUMN created_at SET NOT NULL,
			ALTER COLUMN updated_at SET NOT NULL
	`).Error; err != nil {
		return err
	}
	return nil
}

func ensureModel3DTilesSchema(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.Model3DTilesTask{}, &models.Model3DTiles{}); err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.task_definitions
		SET enabled = false
		WHERE task_type = 'model3d_tiles_generation' AND enabled IS NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		ALTER TABLE manager.task_definitions
			ALTER COLUMN id TYPE BIGINT,
			ALTER COLUMN tenant_id TYPE BIGINT,
			ALTER COLUMN created_by TYPE BIGINT,
			ALTER COLUMN enabled SET NOT NULL,
			ALTER COLUMN created_at SET NOT NULL,
			ALTER COLUMN updated_at SET NOT NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		WITH ranked AS (
			SELECT
				id,
				ROW_NUMBER() OVER (
					PARTITION BY tenant_id, config->'source'->>'item_fingerprint', config->>'target_format'
					ORDER BY updated_at DESC, id DESC
				) AS rn
			FROM manager.task_definitions
			WHERE deleted_at IS NULL
				AND task_type = 'model3d_tiles_generation'
				AND COALESCE(config->'source'->>'item_fingerprint', '') <> ''
				AND COALESCE(config->>'target_format', '') <> ''
		)
		UPDATE manager.task_definitions AS tasks
		SET deleted_at = NOW(), updated_at = NOW(), enabled = false
		FROM ranked
		WHERE tasks.id = ranked.id AND ranked.rn > 1
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_model3d_tiles_tasks_source_format_unique
		ON manager.task_definitions (
			tenant_id,
			task_type,
			((config->'source'->>'item_fingerprint')),
			((config->>'target_format'))
		)
		WHERE deleted_at IS NULL
			AND task_type = 'model3d_tiles_generation'
			AND COALESCE(config->'source'->>'item_fingerprint', '') <> ''
			AND COALESCE(config->>'target_format', '') <> ''
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_model3d_tiles_current_unique
		ON manager.model3d_tiles (tenant_id, item_fingerprint, target_format)
		WHERE deleted_at IS NULL AND status <> 'deleted'
	`).Error; err != nil {
		return err
	}
	return nil
}

func ensureModel3DGLBSchema(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.Model3DGLBTask{}, &models.Model3DGLB{}); err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.task_definitions
		SET enabled = false
		WHERE task_type = 'model_3d_glb_generation' AND enabled IS NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		ALTER TABLE manager.task_definitions
			ALTER COLUMN id TYPE BIGINT,
			ALTER COLUMN tenant_id TYPE BIGINT,
			ALTER COLUMN created_by TYPE BIGINT,
			ALTER COLUMN enabled SET NOT NULL,
			ALTER COLUMN created_at SET NOT NULL,
			ALTER COLUMN updated_at SET NOT NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		ALTER TABLE manager.model_3d_glb
			ALTER COLUMN id TYPE BIGINT,
			ALTER COLUMN tenant_id TYPE BIGINT,
			ALTER COLUMN item_id TYPE BIGINT,
			ALTER COLUMN task_id TYPE BIGINT,
			ALTER COLUMN source_engine_id TYPE BIGINT,
			ALTER COLUMN created_by TYPE BIGINT,
			ALTER COLUMN created_at SET NOT NULL,
			ALTER COLUMN updated_at SET NOT NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		WITH ranked AS (
			SELECT
				id,
				ROW_NUMBER() OVER (
					PARTITION BY tenant_id, config->'source'->>'item_fingerprint'
					ORDER BY updated_at DESC, id DESC
				) AS rn
			FROM manager.task_definitions
			WHERE deleted_at IS NULL
				AND task_type = 'model_3d_glb_generation'
				AND COALESCE(config->'source'->>'item_fingerprint', '') <> ''
		)
		UPDATE manager.task_definitions AS tasks
		SET deleted_at = NOW(), updated_at = NOW(), enabled = false
		FROM ranked
		WHERE tasks.id = ranked.id AND ranked.rn > 1
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_model_3d_glb_tasks_source_unique
		ON manager.task_definitions (tenant_id, task_type, ((config->'source'->>'item_fingerprint')))
		WHERE deleted_at IS NULL AND task_type = 'model_3d_glb_generation' AND COALESCE(config->'source'->>'item_fingerprint', '') <> ''
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_model_3d_glb_current_unique
		ON manager.model_3d_glb (tenant_id, item_fingerprint)
		WHERE deleted_at IS NULL AND status <> 'deleted'
	`).Error; err != nil {
		return err
	}
	return nil
}

func ensureGaussianSplatKSplatSchema(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.GaussianSplatKSplatTask{}, &models.GaussianSplatKSplat{}); err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.task_definitions
		SET enabled = false
		WHERE task_type = 'gaussian_splat_ksplat_generation' AND enabled IS NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		ALTER TABLE manager.task_definitions
			ALTER COLUMN id TYPE BIGINT,
			ALTER COLUMN tenant_id TYPE BIGINT,
			ALTER COLUMN created_by TYPE BIGINT,
			ALTER COLUMN enabled SET NOT NULL,
			ALTER COLUMN created_at SET NOT NULL,
			ALTER COLUMN updated_at SET NOT NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		ALTER TABLE manager.gaussian_splat_ksplat
			ALTER COLUMN id TYPE BIGINT,
			ALTER COLUMN tenant_id TYPE BIGINT,
			ALTER COLUMN item_id TYPE BIGINT,
			ALTER COLUMN task_id TYPE BIGINT,
			ALTER COLUMN source_engine_id TYPE BIGINT,
			ALTER COLUMN created_by TYPE BIGINT,
			ALTER COLUMN created_at SET NOT NULL,
			ALTER COLUMN updated_at SET NOT NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		WITH ranked AS (
			SELECT
				id,
				ROW_NUMBER() OVER (
					PARTITION BY tenant_id, config->'source'->>'item_fingerprint'
					ORDER BY updated_at DESC, id DESC
				) AS rn
			FROM manager.task_definitions
			WHERE deleted_at IS NULL
				AND task_type = 'gaussian_splat_ksplat_generation'
				AND COALESCE(config->'source'->>'item_fingerprint', '') <> ''
		)
		UPDATE manager.task_definitions AS tasks
		SET deleted_at = NOW(), updated_at = NOW(), enabled = false
		FROM ranked
		WHERE tasks.id = ranked.id AND ranked.rn > 1
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_gaussian_splat_ksplat_tasks_source_unique
		ON manager.task_definitions (tenant_id, task_type, ((config->'source'->>'item_fingerprint')))
		WHERE deleted_at IS NULL AND task_type = 'gaussian_splat_ksplat_generation' AND COALESCE(config->'source'->>'item_fingerprint', '') <> ''
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_gaussian_splat_ksplat_current_unique
		ON manager.gaussian_splat_ksplat (tenant_id, item_fingerprint)
		WHERE deleted_at IS NULL AND status <> 'deleted'
	`).Error; err != nil {
		return err
	}
	return nil
}

func ensurePointCloudCOPCSchema(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.PointCloudCOPCTask{}, &models.PointCloudCOPC{}); err != nil {
		return err
	}
	if err := db.Exec(`
		UPDATE manager.task_definitions
		SET enabled = false
		WHERE task_type = 'point_cloud_copc_generation' AND enabled IS NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		ALTER TABLE manager.task_definitions
			ALTER COLUMN id TYPE BIGINT,
			ALTER COLUMN tenant_id TYPE BIGINT,
			ALTER COLUMN created_by TYPE BIGINT,
			ALTER COLUMN enabled SET NOT NULL,
			ALTER COLUMN created_at SET NOT NULL,
			ALTER COLUMN updated_at SET NOT NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		ALTER TABLE manager.point_cloud_copc
			ALTER COLUMN id TYPE BIGINT,
			ALTER COLUMN tenant_id TYPE BIGINT,
			ALTER COLUMN item_id TYPE BIGINT,
			ALTER COLUMN task_id TYPE BIGINT,
			ALTER COLUMN source_engine_id TYPE BIGINT,
			ALTER COLUMN created_by TYPE BIGINT,
			ALTER COLUMN created_at SET NOT NULL,
			ALTER COLUMN updated_at SET NOT NULL
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		WITH ranked AS (
			SELECT
				id,
				ROW_NUMBER() OVER (
					PARTITION BY tenant_id, config->'source'->>'item_fingerprint'
					ORDER BY updated_at DESC, id DESC
				) AS rn
			FROM manager.task_definitions
			WHERE deleted_at IS NULL
				AND task_type = 'point_cloud_copc_generation'
				AND COALESCE(config->'source'->>'item_fingerprint', '') <> ''
		)
		UPDATE manager.task_definitions AS tasks
		SET deleted_at = NOW(), updated_at = NOW(), enabled = false
		FROM ranked
		WHERE tasks.id = ranked.id AND ranked.rn > 1
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_point_cloud_copc_tasks_source_unique
		ON manager.task_definitions (tenant_id, task_type, ((config->'source'->>'item_fingerprint')))
		WHERE deleted_at IS NULL AND task_type = 'point_cloud_copc_generation' AND COALESCE(config->'source'->>'item_fingerprint', '') <> ''
	`).Error; err != nil {
		return err
	}
	if err := db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_point_cloud_copc_current_unique
		ON manager.point_cloud_copc (tenant_id, item_fingerprint)
		WHERE deleted_at IS NULL AND status <> 'deleted'
	`).Error; err != nil {
		return err
	}
	return nil
}

func ensurePPTXPDFSchema(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.PPTXPDF{}); err != nil {
		return err
	}
	var hasLegacyTasks bool
	if err := db.Raw(`SELECT to_regclass('manager.pptx_pdf_tasks') IS NOT NULL`).Scan(&hasLegacyTasks).Error; err != nil {
		return err
	}
	if hasLegacyTasks {
		if err := db.Exec(`UPDATE manager.pptx_pdf SET task_id = NULL, last_execution_id = NULL`).Error; err != nil {
			return err
		}
		if err := db.Exec(`DELETE FROM common.task_executions WHERE module = 'manager' AND task_type = ?`, commonExecution.TaskTypePPTXPDFGeneration).Error; err != nil {
			return err
		}
		if err := db.Exec(`DROP TABLE manager.pptx_pdf_tasks CASCADE`).Error; err != nil {
			return err
		}
	}
	return db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_pptx_pdf_current_unique
		ON manager.pptx_pdf (tenant_id, item_fingerprint, artifact_variant)
		WHERE deleted_at IS NULL AND status <> 'deleted'
	`).Error
}

func ensureEmbeddingArtifactStateSchema(db *gorm.DB, vectorDimension int) error {
	if err := db.Exec(`CREATE EXTENSION IF NOT EXISTS vector SCHEMA manager`).Error; err != nil {
		return err
	}
	if err := db.Exec(`DROP TABLE IF EXISTS manager.document_embeddings`).Error; err != nil {
		return err
	}
	if vectorDimension <= 0 {
		vectorDimension = 2560
	}

	var tableExists bool
	if err := db.Raw(`
		SELECT EXISTS (
			SELECT 1
			FROM information_schema.tables
			WHERE table_schema = 'manager'
			  AND table_name = 'embeddings'
			  AND table_type = 'BASE TABLE'
		)
	`).Scan(&tableExists).Error; err != nil {
		return err
	}
	if !tableExists {
		return db.AutoMigrate(&models.Embedding{})
	}

	var legacyCount int64
	if err := db.Raw(`
		SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_schema = 'manager'
		  AND table_name = 'embeddings'
		  AND column_name IN ('fingerprint', 'modality', 'bucket', 'path', 'name', 'model')
	`).Scan(&legacyCount).Error; err != nil {
		return err
	}

	var requiredColumnCount int64
	if err := db.Raw(`
		SELECT COUNT(*) FROM information_schema.columns
		WHERE table_schema = 'manager' AND table_name = 'embeddings'
		  AND column_name IN ('item_fingerprint', 'model_profile_id', 'profile_version', 'deployment_id')
	`).Scan(&requiredColumnCount).Error; err != nil {
		return err
	}

	var embeddingTypmod int
	if err := db.Raw(`
		SELECT COALESCE(a.atttypmod, -1)
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'manager'
		  AND c.relname = 'embeddings'
		  AND a.attname = 'embedding'
		  AND a.attnum > 0
		  AND NOT a.attisdropped
	`).Scan(&embeddingTypmod).Error; err != nil {
		return err
	}
	hasExpectedVectorDimension := embeddingTypmod == vectorDimension

	if legacyCount > 0 || requiredColumnCount != 4 || !hasExpectedVectorDimension {
		if err := db.Exec(`DROP TABLE IF EXISTS manager.embeddings`).Error; err != nil {
			return err
		}
		if err := db.AutoMigrate(&models.Embedding{}); err != nil {
			return err
		}
	}
	return db.AutoMigrate(&models.Embedding{})
}

func ensureEmbeddingConfigurationSchema(db *gorm.DB) error {
	var legacyCount int64
	if err := db.Raw(`
		SELECT COUNT(*) FROM information_schema.columns
		WHERE table_schema = 'manager' AND table_name = 'embedding_configuration'
		  AND column_name IN ('base_url', 'model', 'timeout_seconds')
	`).Scan(&legacyCount).Error; err != nil {
		return err
	}
	if legacyCount > 0 {
		if err := db.Exec(`DROP TABLE manager.embedding_configuration`).Error; err != nil {
			return err
		}
	}
	if err := db.AutoMigrate(&models.EmbeddingConfiguration{}, &models.InferenceScenarioBinding{}); err != nil {
		return err
	}
	statements := []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_manager_inference_binding_platform ON manager.inference_scenario_bindings (scenario_code) WHERE scope_type = 'platform' AND tenant_id IS NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_manager_inference_binding_tenant ON manager.inference_scenario_bindings (scenario_code, tenant_id) WHERE scope_type = 'tenant' AND tenant_id IS NOT NULL`,
	}
	for _, statement := range statements {
		if err := db.Exec(statement).Error; err != nil {
			return err
		}
	}
	return nil
}

func ensureEmbeddingTaskDefinitionSchema(db *gorm.DB) error {
	var legacyCount int64
	if err := db.Raw(`
		SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_schema = 'manager'
		  AND table_name = 'embedding_tasks'
		  AND column_name IN ('engine_id', 'bucket', 'prefix', 'recursive', 'modality', 'file_types')
	`).Scan(&legacyCount).Error; err != nil {
		return err
	}

	var hasConfig bool
	if err := db.Raw(`
		SELECT EXISTS (
			SELECT 1
			FROM information_schema.columns
			WHERE table_schema = 'manager'
			  AND table_name = 'embedding_tasks'
			  AND column_name = 'config'
		)
	`).Scan(&hasConfig).Error; err != nil {
		return err
	}

	if legacyCount > 0 || !hasConfig {
		if err := db.Exec(`DROP TABLE IF EXISTS manager.embedding_tasks`).Error; err != nil {
			return err
		}
		if err := db.AutoMigrate(&models.EmbeddingTask{}); err != nil {
			return err
		}
	}
	if legacyCount == 0 && hasConfig {
		if err := db.AutoMigrate(&models.EmbeddingTask{}); err != nil {
			return err
		}
	}
	if err := db.Exec(`ALTER TABLE manager.embedding_tasks ALTER COLUMN enabled DROP DEFAULT`).Error; err != nil {
		return err
	}
	return nil
}

// MigrateContentIndexDeliverySchema installs the current single delivery contract.
func MigrateContentIndexDeliverySchema(db *gorm.DB) error {
	if db.Dialector.Name() == "mysql" {
		return prepareMySQLContentIndex(db)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.ContentIndexOutlet{}, &models.ContentIndexDelivery{}, &models.ContentIndexDeletionFence{}, &models.CleanupIndexOperation{}, &models.CleanupIndexTarget{}, &models.CleanupIndexAssessment{}); err != nil {
			return err
		}
		if err := tx.Exec("ALTER TABLE manager.content_index_deliveries DROP CONSTRAINT IF EXISTS content_delivery_kind").Error; err != nil {
			return err
		}
		return tx.Migrator().CreateConstraint(&models.ContentIndexDelivery{}, "content_delivery_kind")
	})
}
