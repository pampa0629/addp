package repository

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	commonExecution "github.com/addp/common/execution"
	"github.com/google/uuid"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/testpg"
	"gorm.io/gorm"
)

func TestCaptureRepositoryReusesGenerationAndRejectsStoppedRestart(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	createCaptureRepositoryTestTables(t, db)
	task := createTaskRepositoryTestTask(t, db, 7, "cdc")
	repo := NewCaptureRepository(db)
	identity := CaptureIdentity{
		TaskID: task.ID, TenantID: task.TenantID, ApplyIdentity: task.ApplyIdentity, DefinitionHash: captureTestDefinitionHash(t, task), SourceType: models.CaptureSourcePostgreSQL, SourceIdentity: "addp://engine/12/path/public/orders?type=table",
		SourceConnectionFingerprint: "fingerprint",
		SourceEngineID:              12, SourceDatabase: "business", SourceSchema: "public", SourceTable: "orders",
	}
	first, err := repo.BeginGeneration(context.Background(), identity)
	if err != nil {
		t.Fatal(err)
	}
	second, err := repo.BeginGeneration(context.Background(), identity)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID || first.Generation != 1 {
		t.Fatalf("generation not reused: first=%+v second=%+v", first, second)
	}
	if first.PostgreSQL == nil || first.MySQL != nil || first.PostgreSQL.SlotName == "" || first.PostgreSQL.PublicationName == "" {
		t.Fatalf("PostgreSQL provider facts = %#v/%#v", first.PostgreSQL, first.MySQL)
	}
	identity.SourceSpatialInfo = models.JSONMap(datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("shape", "Point", 4326, 2)))
	if _, err := repo.BeginGeneration(context.Background(), identity); err == nil || err.Error() != "capture source identity changed after generation creation" {
		t.Fatalf("BeginGeneration() spatial identity error = %v", err)
	}
	if err := repo.ForceUpdate(context.Background(), first.ID, map[string]interface{}{"status": models.CaptureStatusCleanupFailed}); err != nil {
		t.Fatal(err)
	}
	if stopped, err := repo.HasStopInitiatedGeneration(context.Background(), task.ID, task.TenantID); err != nil || !stopped {
		t.Fatalf("HasStopInitiatedGeneration() = %v, %v, want true, nil", stopped, err)
	}
	if _, err := repo.BeginGeneration(context.Background(), identity); !errors.Is(err, ErrCaptureTerminal) {
		t.Fatalf("BeginGeneration() cleanup_failed error = %v, want ErrCaptureTerminal", err)
	}
	if err := repo.ForceUpdate(context.Background(), first.ID, map[string]interface{}{"status": models.CaptureStatusStopped}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.BeginGeneration(context.Background(), identity); !errors.Is(err, ErrCaptureTerminal) {
		t.Fatalf("BeginGeneration() error = %v, want ErrCaptureTerminal", err)
	}

	spatialTask := createTaskRepositoryTestTask(t, db, 7, "cdc")
	spatialIdentity := CaptureIdentity{
		TaskID: spatialTask.ID, TenantID: spatialTask.TenantID, ApplyIdentity: spatialTask.ApplyIdentity, DefinitionHash: captureTestDefinitionHash(t, spatialTask), SourceType: models.CaptureSourcePostgreSQL, SourceIdentity: "addp://engine/12/path/public/roads?type=table",
		SourceConnectionFingerprint: "fingerprint",
		SourceEngineID:              12, SourceDatabase: "business", SourceSchema: "public", SourceTable: "roads",
		SourceSpatialInfo: models.JSONMap(datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("shape", "Point", 4549, 2))),
	}
	spatialFirst, err := repo.BeginGeneration(context.Background(), spatialIdentity)
	if err != nil {
		t.Fatal(err)
	}
	spatialSecond, err := repo.BeginGeneration(context.Background(), spatialIdentity)
	if err != nil || spatialSecond.ID != spatialFirst.ID {
		t.Fatalf("spatial generation was not reused after JSON round trip: first=%#v second=%#v err=%v", spatialFirst, spatialSecond, err)
	}
	spatialIdentity.SourceSpatialInfo["srid"] = 4326
	if _, err := repo.BeginGeneration(context.Background(), spatialIdentity); err == nil || err.Error() != "capture source identity changed after generation creation" {
		t.Fatalf("BeginGeneration() changed spatial identity error = %v", err)
	}
}

func TestCaptureRepositoryPersistsOriginalSourceAuthorization(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	createCaptureRepositoryTestTables(t, db)
	task := createTaskRepositoryTestTask(t, db, 7, "cdc")
	digest := captureTestDefinitionHash(t, task)
	subject := client.CDCCaptureSubject{PrincipalID: 40, MembershipID: 41, DefinitionHash: digest}
	proof := &client.CDCCaptureSourceConnection{EngineID: 12, Provider: "postgresql", Subject: subject}
	ctx := WithCDCSourceAdmission(t.Context(), CDCSourceAdmission{Connection: proof})
	identity := CaptureIdentity{
		TaskID: task.ID, TenantID: task.TenantID, ApplyIdentity: task.ApplyIdentity, DefinitionHash: digest,
		SourceType: models.CaptureSourcePostgreSQL, SourceIdentity: "addp://engine/12/path/public/orders?type=table",
		SourceEngineID: 12, SourceDatabase: "business", SourceSchema: "public", SourceTable: "orders",
		SourceConnectionFingerprint: "fingerprint",
	}
	repo := NewCaptureRepository(db)
	if _, err := repo.BeginGeneration(ctx, identity); err != nil {
		t.Fatal(err)
	}
	proof.Subject.PrincipalID++
	if _, err := repo.BeginGeneration(ctx, identity); err == nil {
		t.Fatal("concurrent initial authorization took over an existing capture")
	}
	stored, err := repo.GetLatest(t.Context(), task.ID, task.TenantID)
	if err != nil || stored.SourcePrincipalID != subject.PrincipalID ||
		stored.SourceMembershipID != subject.MembershipID || stored.SourceDefinitionHash != digest {
		t.Fatalf("unexpected source subject in the saved generation: %+v %v", stored, err)
	}
}

func createCaptureRepositoryTestTables(t *testing.T, db *gorm.DB) {
	testpg.EnsureCleanupSQLite(t, db)
	t.Helper()
	if err := db.Exec(`
		CREATE TABLE transfer.capture_resources (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			task_id INTEGER NOT NULL,
			tenant_id INTEGER NOT NULL,
			generation INTEGER NOT NULL,
			connector_name TEXT NOT NULL UNIQUE,
			topic_name TEXT NOT NULL UNIQUE,
			consumer_group TEXT NOT NULL UNIQUE,
			source_type TEXT NOT NULL,
			source_identity TEXT NOT NULL,
			source_connection_fingerprint TEXT NOT NULL,
			source_engine_id INTEGER NOT NULL,
			source_database TEXT NOT NULL,
			source_schema TEXT NOT NULL,
			source_table TEXT NOT NULL,
			source_principal_id INTEGER NOT NULL DEFAULT 0,
			source_membership_id INTEGER NOT NULL DEFAULT 0,
			source_definition_hash TEXT NOT NULL DEFAULT '',
			source_spatial_info TEXT NOT NULL DEFAULT '{}',
			status TEXT NOT NULL,
			connector_status TEXT,
			connector_error TEXT,
			source_status TEXT,
			source_error TEXT,
			source_recovery JSONB NOT NULL DEFAULT '{}',
			source_recovery_error TEXT,
			source_transactions JSONB NOT NULL DEFAULT '{}',
			source_transactions_error TEXT,
            buffer_observation JSONB NOT NULL DEFAULT '{}',
 health_observation JSONB NOT NULL DEFAULT '{}',
 postgresql_observation JSONB NOT NULL DEFAULT '{}',
 delay_observation JSONB NOT NULL DEFAULT '{}',
			topic_created BOOLEAN NOT NULL DEFAULT FALSE,
			connector_created BOOLEAN NOT NULL DEFAULT FALSE,
			resource_version INTEGER NOT NULL DEFAULT 1,
			schema_revision INTEGER NOT NULL DEFAULT 1,
			last_observed_at DATETIME,
			stopped_at DATETIME,
			created_at DATETIME,
			updated_at DATETIME,
			UNIQUE(task_id, generation)
		)
	`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE transfer.postgresql_capture_resources (
		capture_resource_id INTEGER PRIMARY KEY, slot_name TEXT NOT NULL UNIQUE, publication_name TEXT NOT NULL UNIQUE,
		slot_owned BOOLEAN NOT NULL DEFAULT FALSE, publication_owned BOOLEAN NOT NULL DEFAULT FALSE
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE transfer.mysql_capture_resources (
		capture_resource_id INTEGER PRIMARY KEY, connector_server_id INTEGER NOT NULL UNIQUE,
		schema_history_topic_name TEXT NOT NULL UNIQUE, schema_history_topic_owned BOOLEAN NOT NULL DEFAULT TRUE
	)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE transfer.oracle_capture_resources (
		capture_resource_id INTEGER PRIMARY KEY,
		schema_history_topic_name TEXT NOT NULL UNIQUE, schema_history_topic_owned BOOLEAN NOT NULL DEFAULT TRUE,
		spatial_mirror_table_name TEXT NOT NULL DEFAULT '', spatial_row_trigger_name TEXT NOT NULL DEFAULT '',
		spatial_ddl_guard_name TEXT NOT NULL DEFAULT '',
		spatial_artifacts_owned BOOLEAN NOT NULL DEFAULT FALSE
	)`).Error; err != nil {
		t.Fatal(err)
	}
}

func TestCaptureRepositoryCreatesMySQLProviderFacts(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	createCaptureRepositoryTestTables(t, db)
	task := createTaskRepositoryTestTask(t, db, 7, "mysql-cdc")
	resource, err := NewCaptureRepository(db).BeginGeneration(context.Background(), CaptureIdentity{
		TaskID: task.ID, TenantID: task.TenantID, ApplyIdentity: task.ApplyIdentity, DefinitionHash: captureTestDefinitionHash(t, task), SourceType: models.CaptureSourceMySQL,
		SourceIdentity: "addp://engine/13/path/business/orders?type=table", SourceConnectionFingerprint: "fingerprint",
		SourceEngineID: 13, SourceDatabase: "business", SourceSchema: "business", SourceTable: "orders",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resource.MySQL == nil || resource.PostgreSQL != nil || resource.MySQL.ConnectorServerID != uint32(resource.ID) ||
		resource.MySQL.SchemaHistoryTopicName != captureSchemaHistoryTopicName(strings.ReplaceAll(task.ApplyIdentity, "-", ""), 1) || !resource.MySQL.SchemaHistoryTopicOwned {
		t.Fatalf("MySQL provider facts = %#v/%#v", resource.MySQL, resource.PostgreSQL)
	}
}

func TestCaptureRepositoryCreatesOracleProviderFacts(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	createCaptureRepositoryTestTables(t, db)
	task := createTaskRepositoryTestTask(t, db, 7, "oracle-cdc")
	resource, err := NewCaptureRepository(db).BeginGeneration(context.Background(), CaptureIdentity{
		TaskID: task.ID, TenantID: task.TenantID, ApplyIdentity: task.ApplyIdentity, DefinitionHash: captureTestDefinitionHash(t, task), SourceType: models.CaptureSourceOracle,
		SourceIdentity: "addp://engine/22/path/BUSINESS/CUSTOMERS?type=table", SourceConnectionFingerprint: "fingerprint",
		SourceEngineID: 22, SourceDatabase: "FREEPDB1", SourceSchema: "BUSINESS", SourceTable: "CUSTOMERS",
	})
	if err != nil {
		t.Fatal(err)
	}
	if resource.Oracle == nil || resource.PostgreSQL != nil || resource.MySQL != nil ||
		resource.Oracle.SchemaHistoryTopicName != captureSchemaHistoryTopicName(strings.ReplaceAll(task.ApplyIdentity, "-", ""), 1) || !resource.Oracle.SchemaHistoryTopicOwned {
		t.Fatalf("Oracle provider facts = %#v", resource.Oracle)
	}
}

func TestCaptureRepositoryCreatesOracleSpatialProviderFacts(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	createCaptureRepositoryTestTables(t, db)
	task := createTaskRepositoryTestTask(t, db, 7, "oracle-spatial-cdc")
	resource, err := NewCaptureRepository(db).BeginGeneration(context.Background(), CaptureIdentity{
		TaskID: task.ID, TenantID: task.TenantID, ApplyIdentity: task.ApplyIdentity, DefinitionHash: captureTestDefinitionHash(t, task), SourceType: models.CaptureSourceOracle,
		SourceIdentity: "addp://engine/22/path/BUSINESS/CUSTOMER_LOCATIONS?type=table", SourceConnectionFingerprint: "fingerprint",
		SourceEngineID: 22, SourceDatabase: "FREEPDB1", SourceSchema: "BUSINESS", SourceTable: "CUSTOMER_LOCATIONS",
		SourceSpatialInfo: models.JSONMap(datatype.SpatialInfoPayload(datatype.NewSingleGeometrySpatialInfo("SHAPE", "Point", 4326, 2))),
	})
	if err != nil {
		t.Fatal(err)
	}
	if resource.Oracle == nil || !resource.Oracle.SpatialArtifactsOwned || resource.Oracle.SpatialMirrorTableName == "" ||
		resource.Oracle.SpatialRowTriggerName == "" || resource.Oracle.SpatialDDLGuardName == "" ||
		len(resource.Oracle.SpatialMirrorTableName) > 30 || len(resource.Oracle.SpatialRowTriggerName) > 30 || len(resource.Oracle.SpatialDDLGuardName) > 30 {
		t.Fatalf("Oracle Spatial provider facts = %#v", resource.Oracle)
	}
}

func TestCaptureResourceNamesAreStableAndSeparated(t *testing.T) {
	if got := captureTopicName("global_identity", 4); got != "__addp_cdc.global_identity.4" {
		t.Fatalf("topic = %q", got)
	}
	if captureSlotName("global_identity", 4) == capturePublicationName("global_identity", 4) {
		t.Fatal("slot and publication names must differ")
	}
}

func TestCaptureNamesFollowGlobalApplyIdentityAndIdentifierLimits(t *testing.T) {
	first := "00112233445566778899aabbccddeeff"
	second := "10112233445566778899aabbccddeeff"
	names := []func(string, uint64) string{captureConnectorName, captureTopicName, captureSchemaHistoryTopicName, captureConsumerGroup, captureSlotName, capturePublicationName, oracleSpatialMirrorTableName, oracleSpatialRowTriggerName, oracleSpatialDDLGuardName}
	for _, name := range names {
		if name(first, 1) == name(second, 1) || name(first, 1) == name(first, 2) {
			t.Fatal("global identity or generation not separated")
		}
	}
	if len(capturePublicationName(first, ^uint64(0))) > 63 || len(oracleSpatialMirrorTableName(first, ^uint64(0))) > 30 {
		t.Fatal("provider identifier limit exceeded")
	}
	db := newTaskRepositoryTestDB(t)
	createCaptureRepositoryTestTables(t, db)
	task := createTaskRepositoryTestTask(t, db, 7, "global names")
	resource, err := NewCaptureRepository(db).BeginGeneration(context.Background(), CaptureIdentity{TaskID: task.ID, TenantID: task.TenantID, ApplyIdentity: task.ApplyIdentity, DefinitionHash: captureTestDefinitionHash(t, task), SourceType: models.CaptureSourcePostgreSQL})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resource.PostgreSQL.SlotName, strings.ReplaceAll(task.ApplyIdentity, "-", "")) {
		t.Fatal("names do not use frozen task identity")
	}
	if resource.PostgreSQL.SlotOwned || resource.PostgreSQL.PublicationOwned {
		t.Fatal("name registration claimed source ownership")
	}
	repo := NewCaptureRepository(db)
	if err = repo.ClaimPostgreSQLResources(context.Background(), resource); err != nil {
		t.Fatal(err)
	}
	if err = repo.ClaimPostgreSQLResources(context.Background(), resource); err == nil {
		t.Fatal("stale ownership CAS accepted")
	}
	current, err := repo.GetLatest(context.Background(), task.ID, task.TenantID)
	if err != nil || !current.PostgreSQL.SlotOwned || !current.PostgreSQL.PublicationOwned {
		t.Fatalf("reservation not persisted: %v", err)
	}
}

func captureTestDefinitionHash(t *testing.T, task models.TransferTask) string {
	t.Helper()
	digest, err := task.DefinitionAuthorizationHash()
	if err != nil {
		t.Fatal(err)
	}
	return digest
}

func TestCaptureRegistrationRejectsChangedTargetBeforeGeneration(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	createCaptureRepositoryTestTables(t, db)
	task := createTaskRepositoryTestTask(t, db, 7, "CDC target changed")
	frozen := CaptureIdentity{TaskID: task.ID, TenantID: task.TenantID, ApplyIdentity: task.ApplyIdentity, DefinitionHash: captureTestDefinitionHash(t, task), SourceType: models.CaptureSourcePostgreSQL}
	task.Config["target"] = map[string]interface{}{"name": "different"}
	if err := db.Model(&task).Update("config", task.Config).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := NewCaptureRepository(db).BeginGeneration(t.Context(), frozen); err == nil {
		t.Fatal("stale CDC definition admitted")
	}
	var count int64
	if err := db.Model(&models.CaptureResource{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("generations=%d err=%v", count, err)
	}
}

func TestFailedCaptureBufferLossFencesClaimAndRechecksCommittedPosition(t *testing.T) {
	db := newTaskRepositoryTestDB(t)
	createCaptureRepositoryTestTables(t, db)
	testFailedCaptureBufferLoss(t, db)
}

func testFailedCaptureBufferLoss(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := t.Context()
	config := targetOverrideTaskRepositoryConfig()
	config["runtime"] = map[string]any{"boundary": "continuous", "record_failure": map[string]any{"mode": "block"}}
	config["load"] = map[string]any{"mode": "incremental", "change_detection": map[string]any{"type": "cdc", "bootstrap": "initial_snapshot"}}
	target := config["target"].(map[string]any)
	delete(target, "override_policy")
	target["policy"] = map[string]any{"apply_mode": "upsert_delete", "keys": []any{"person_id"}}
	task := models.TransferTask{TenantID: 7, Name: "failed-capture-" + uuid.NewString(), TaskType: "sync", Config: config, Status: models.TaskStatusRunning, DesiredState: models.TaskDesiredStateRunning}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	item := claimTestExecution(task, uuid.NewString())
	item.Status = commonExecution.ExecutionStatusRunning
	item.Attempt = 1
	started := time.Now()
	item.StartedAt = &started
	proof := uuid.NewString()
	hash := RuntimeClaimProofHash(proof)
	lease := models.RuntimeLease{
		TaskID: task.ID, ExecutionID: item.ExecutionID, OwnerInstanceID: "test", FencingToken: 1,
		ClaimProofHash: &hash, LeaseUntil: started.Add(time.Minute), ClaimedAt: started, HeartbeatAt: started,
	}
	resource := models.CaptureResource{
		TenantID: task.TenantID, TaskID: task.ID, Generation: 1, ConnectorName: task.Name, TopicName: task.Name, ConsumerGroup: task.Name,
		SourceType: models.CaptureSourcePostgreSQL, SourceEngineID: 1, SourceIdentity: config["source"].(map[string]any)["locator"].(string),
		TopicCreated: true, ConnectorCreated: true, Status: models.CaptureStatusFailed,
	}
	for _, row := range []any{&item, &lease, &resource} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	claim := RuntimeLeaseClaim{Task: task, Execution: item, Lease: lease, CDCClaimProof: proof}
	repo := NewCaptureRepository(db)
	if next, err := repo.ClaimedBufferPosition(ctx, claim, &resource); err != nil || next != nil {
		t.Fatalf("initial position: %v %v", next, err)
	}
	state := models.SyncState{
		TaskID: task.ID, SourceIdentity: resource.SourceIdentity, Partition: "0", PositionType: "kafka_offset", PositionVersion: "v1",
		Position: models.JSONMap{"type": "kafka_offset", "version": "v1", "partition": "0", "values": map[string]string{"next_offset": "14"}},
	}
	if err := db.Create(&state).Error; err != nil {
		t.Fatal(err)
	}
	next, err := repo.ClaimedBufferPosition(ctx, claim, &resource)
	if err != nil || next == nil || *next != 14 {
		t.Fatalf("committed position: %v", err)
	}
	stale := claim
	stale.Lease.FencingToken++
	wrong := claim
	wrong.CDCClaimProof = uuid.NewString()
	other := resource
	other.Generation++
	for _, check := range []struct {
		claim    RuntimeLeaseClaim
		expected *models.CaptureResource
	}{{stale, &resource}, {wrong, &resource}, {claim, &other}} {
		if _, err := repo.ClaimedBufferPosition(ctx, check.claim, check.expected); !errors.Is(err, ErrRuntimeLeaseLost) {
			t.Fatalf("stale probe: %v", err)
		}
	}
	leases := NewRuntimeLeaseRepository(db, testContinuousRecoveryPolicy())
	loss := models.CDCBufferLoss{Generation: 1, Partition: "0", NextOffset: 0, EarliestOffset: 23}
	if err := leases.FinishBufferLoss(ctx, claim, loss); !errors.Is(err, ErrRuntimeLeaseLost) {
		t.Fatalf("stale initial offset: %v", err)
	}
	loss.NextOffset = *next
	if err := leases.FinishBufferLoss(ctx, claim, loss); err != nil {
		t.Fatal(err)
	}
	var stored models.TransferTask
	if err := db.First(&stored, task.ID).Error; err != nil || stored.Status != models.TaskStatusBlocked || stored.CDCBufferLoss == nil || *stored.CDCBufferLoss != loss {
		t.Fatalf("blocked status=%s err=%v", stored.Status, err)
	}
	if _, err := repo.ClaimedBufferPosition(ctx, claim, &resource); !errors.Is(err, ErrRuntimeLeaseLost) {
		t.Fatalf("released probe: %v", err)
	}
}
