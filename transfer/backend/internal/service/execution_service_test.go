package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	commonAPI "github.com/addp/common/api"
	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	commonPlugin "github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/common/format"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resume"
	"github.com/addp/transfer/internal/executor"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/repository"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestRetryExecutionCreatesDurablePendingExecution(t *testing.T) {
	ctx := transferTestUserOrigin()
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	oldExecution := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusFailed)
	service := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))

	for _, invalid := range []context.Context{
		t.Context(),
		commonExecution.WithUserOrigin(t.Context(), authtest.NewTenantUserAuthContext("8", "9", nil)),
		commonExecution.WithUserOrigin(t.Context(), authtest.NewTenantUserAuthContext("7", "10", nil)),
	} {
		if _, err := service.RetryExecution(invalid, uint(oldExecution.ID), task.TenantID, 9); !errors.Is(err, commonAPI.ErrForbidden) {
			t.Fatalf("retry without matching user origin: %v", err)
		}
	}

	newExecution, err := service.RetryExecution(ctx, uint(oldExecution.ID), uint(task.TenantID), 9)
	if err != nil {
		t.Fatalf("RetryExecution failed: %v", err)
	}
	if newExecution == nil {
		t.Fatal("RetryExecution returned nil execution")
	}
	var updatedTask models.TransferTask
	if err := db.First(&updatedTask, task.ID).Error; err != nil {
		t.Fatalf("load updated task: %v", err)
	}
	if updatedTask.Status != models.TaskStatusRunning || updatedTask.Progress != 0 {
		t.Fatalf("task state = %s progress %.2f, want running progress 0", updatedTask.Status, updatedTask.Progress)
	}

	var storedExecution commonExecution.TaskExecution
	if err := db.First(&storedExecution, newExecution.ID).Error; err != nil {
		t.Fatalf("load new execution: %v", err)
	}
	if storedExecution.Status != commonExecution.ExecutionStatusPending || storedExecution.TriggerType != commonExecution.TriggerTypeManual {
		t.Fatalf("new execution status=%s trigger=%s, want pending manual", storedExecution.Status, storedExecution.TriggerType)
	}
	if storedExecution.ActorPrincipalID == nil || *storedExecution.ActorPrincipalID != 9 ||
		storedExecution.ActorTenantMembershipID == nil || storedExecution.IssuedAuthorizationVersion == nil {
		t.Fatal("retry did not capture the current user origin")
	}
	if storedExecution.StartedAt != nil {
		t.Fatalf("pending retry started_at = %v, want nil", storedExecution.StartedAt)
	}
	if len(storedExecution.ExecutionConfig) == 0 {
		t.Fatal("pending retry execution_config is empty")
	}
	if storedExecution.RetryOfExecutionID == nil || *storedExecution.RetryOfExecutionID != oldExecution.ExecutionID {
		t.Fatalf("retry_of_execution_id = %#v, want %s", storedExecution.RetryOfExecutionID, oldExecution.ExecutionID)
	}
}

func TestDispatchRequiresCommittedBoundedClaim(t *testing.T) {
	ctx := context.Background()
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	execution := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusPending)
	service := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))

	if err := service.ValidateClaim(ctx, uint(execution.ID)); err == nil {
		t.Fatal("unclaimed dispatch accepted")
	}
	var stored commonExecution.TaskExecution
	if err := db.First(&stored, execution.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != commonExecution.ExecutionStatusPending || stored.StartedAt != nil {
		t.Fatal("validation started an unclaimed execution")
	}
	claimed, lease, err := commonExecution.ClaimPending(ctx, db, commonExecution.PendingIdentity{ExecutionID: execution.ExecutionID, TenantID: execution.TenantID, Module: commonExecution.ModuleTransfer, TaskType: commonExecution.TaskTypeSync, Source: commonExecution.ModuleTransfer}, commonExecution.ClaimOptions{Module: commonExecution.ModuleTransfer, TaskTypes: []string{commonExecution.TaskTypeSync}, WorkerID: "test-worker", LeaseDuration: time.Minute}, nil)
	if err != nil || claimed == nil {
		t.Fatalf("claim: %v", err)
	}
	ctx = commonExecution.ContextWithLease(ctx, *lease)
	if err := service.ValidateClaim(ctx, uint(execution.ID)); err != nil {
		t.Fatal(err)
	}
}

func TestProgressEventsRequireCurrentLeaseAndDoNotStoreText(t *testing.T) {
	ctx := context.Background()
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	item := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
	service := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	counters := map[string]int64{"records_read": 100, "records_written": 100}
	if err := service.recordBatchProgress(ctx, uint(item.ID), map[string]interface{}{"version": "v1"}, counters); err == nil {
		t.Fatal("unleased append succeeded")
	}
	ctx = executionServiceTestContext(t, db, &item)
	if err := service.recordBatchProgress(ctx, uint(item.ID), map[string]interface{}{"version": "v1"}, counters); err != nil {
		t.Fatal(err)
	}
	var events []commonExecution.Event
	if err := db.Where("execution_id = ?", item.ExecutionID).Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Kind != "progress" {
		t.Fatalf("events=%#v", events)
	}
	var stored commonExecution.TaskExecution
	if err := db.First(&stored, item.ID).Error; err != nil {
		t.Fatal(err)
	}
	if len(stored.ErrorDetails) != 0 || stored.Metadata["execution_logs"] != nil {
		t.Fatalf("unexpected text evidence: %#v", stored)
	}
	ctx = t.Context()
	if err := service.recordBatchProgress(ctx, uint(item.ID), map[string]interface{}{"version": "v1"}, counters); err == nil {
		t.Fatal("released worker append succeeded")
	}
}

func TestRetryExecutionDoesNotCarryCheckpointState(t *testing.T) {
	ctx := transferTestUserOrigin()
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	oldExecution := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusFailed)
	oldExecution.Metadata = commonModels.JSONMap{
		"checkpoint_offset": int64(8),
		"checkpoint_state": map[string]interface{}{
			"resume_marker": map[string]interface{}{"provider": "test.source"},
			"commit_marker": map[string]interface{}{"provider": "test.target"},
		},
	}
	if err := db.Save(&oldExecution).Error; err != nil {
		t.Fatalf("save old execution metadata: %v", err)
	}
	service := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))

	newExecution, err := service.RetryExecution(ctx, uint(oldExecution.ID), uint(task.TenantID), 9)
	if err != nil {
		t.Fatalf("RetryExecution failed: %v", err)
	}

	var storedExecution commonExecution.TaskExecution
	if err := db.First(&storedExecution, newExecution.ID).Error; err != nil {
		t.Fatalf("load new execution: %v", err)
	}
	if len(storedExecution.Metadata) != 0 {
		t.Fatalf("new retry metadata = %#v, want empty restart metadata", storedExecution.Metadata)
	}
}

func TestRetryExecutionRejectsAppendTask(t *testing.T) {
	ctx := context.Background()
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	task.Config = models.JSONMap{
		"runtime": map[string]interface{}{"boundary": "bounded"},
		"load":    map[string]interface{}{"mode": "snapshot"},
		"target":  map[string]interface{}{"policy": map[string]interface{}{"apply_mode": "append"}},
	}
	if err := db.Save(&task).Error; err != nil {
		t.Fatalf("update task config: %v", err)
	}
	oldExecution := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusFailed)
	service := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))

	_, err := service.RetryExecution(ctx, uint(oldExecution.ID), uint(task.TenantID), 9)
	if err == nil {
		t.Fatal("RetryExecution succeeded, want append rejection")
	}

	var executions []commonExecution.TaskExecution
	if err := db.Find(&executions).Error; err != nil {
		t.Fatalf("load executions: %v", err)
	}
	if len(executions) != 1 {
		t.Fatalf("execution count = %d, want no new retry execution", len(executions))
	}
}

func TestRetryExecutionRejectsSchemaBlockedCDC(t *testing.T) {
	ctx := context.Background()
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	task.Config = validPostgreSQLCDCTaskConfig()
	task.Status = models.TaskStatusBlocked
	task.DesiredState = models.TaskDesiredStateRunning
	if err := db.Save(&task).Error; err != nil {
		t.Fatal(err)
	}
	oldExecution := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusFailed)
	service := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	if _, err := service.RetryExecution(ctx, uint(oldExecution.ID), uint(task.TenantID), 9); !errors.Is(err, ErrCDCSchemaChangeBlocked) {
		t.Fatalf("RetryExecution() error = %v, want ErrCDCSchemaChangeBlocked", err)
	}
}

func TestUpdateExecutionMergesMetadataAndDTOExposesIt(t *testing.T) {
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	execution := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
	execution.Metadata = commonModels.JSONMap{"existing": "kept"}
	if err := db.Save(&execution).Error; err != nil {
		t.Fatalf("save execution metadata: %v", err)
	}
	service := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	ctx := executionServiceTestContext(t, db, &execution)

	err := service.UpdateExecution(ctx, uint(execution.ID), map[string]interface{}{
		"metadata": map[string]interface{}{
			"target_refs": []map[string]interface{}{
				{
					"path":      "tenant_7/export/20260621/session/roads.shp",
					"role":      "main",
					"required":  true,
					"primary":   true,
					"extension": ".shp",
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("UpdateExecution() error = %v", err)
	}

	var stored commonExecution.TaskExecution
	if err := db.First(&stored, execution.ID).Error; err != nil {
		t.Fatalf("load execution: %v", err)
	}
	if stored.Metadata["existing"] != "kept" {
		t.Fatalf("stored metadata = %#v, want existing key preserved", stored.Metadata)
	}
	refs, ok := stored.Metadata["target_refs"].([]interface{})
	if !ok || len(refs) != 1 {
		t.Fatalf("stored target_refs = %#v, want one ref", stored.Metadata["target_refs"])
	}

	dto, err := service.GetExecutionByExecutionID(ctx, execution.ExecutionID, uint(task.TenantID))
	if err != nil {
		t.Fatalf("GetExecutionByExecutionID() error = %v", err)
	}
	if dto.Metadata["existing"] != "kept" {
		t.Fatalf("dto metadata = %#v, want existing key", dto.Metadata)
	}
	dtoRefs, ok := dto.Metadata["target_refs"].([]interface{})
	if !ok || len(dtoRefs) != 1 {
		t.Fatalf("dto target_refs = %#v, want one ref", dto.Metadata["target_refs"])
	}
}

func TestGetOwnedExecutionByExecutionIDRequiresMatchingAdHocSource(t *testing.T) {
	ctx := context.Background()
	db := newExecutionServiceTestDB(t)
	execution := commonExecution.TaskExecution{
		TenantID: 7, ExecutionID: "develop-export-execution", Module: commonExecution.ModuleTransfer,
		TaskType: commonExecution.TaskTypeSync, Source: commonExecution.ModuleDevelop,
		Status: commonExecution.ExecutionStatusSuccess, TriggerType: commonExecution.TriggerTypeManual,
		Metadata: commonModels.JSONMap{"target_refs": []interface{}{map[string]interface{}{"path": "tenant_7/export/develop/result.csv"}}},
	}
	if err := db.Create(&execution).Error; err != nil {
		t.Fatal(err)
	}
	service := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))

	result, err := service.GetOwnedExecutionByExecutionID(ctx, execution.ExecutionID, 7, commonExecution.ModuleDevelop)
	if err != nil || result.ExecutionID != execution.ExecutionID {
		t.Fatalf("matching source result=%#v error=%v", result, err)
	}
	if _, err := service.GetOwnedExecutionByExecutionID(ctx, execution.ExecutionID, 7, commonExecution.ModuleManager); err == nil {
		t.Fatal("different source read succeeded")
	}

	task := createExecutionServiceTestTask(t, db)
	linked := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusSuccess)
	linked.Source = commonExecution.ModuleDevelop
	if err := db.Save(&linked).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetOwnedExecutionByExecutionID(ctx, linked.ExecutionID, 7, commonExecution.ModuleDevelop); err == nil {
		t.Fatal("task-linked execution read succeeded through one-off result path")
	}
}

func TestFinishErrorDetailsClearsPriorMessageOnSuccess(t *testing.T) {
	details, changed := finishErrorDetails(commonModels.JSONMap{"message": "old error"}, models.ExecutionStatusSuccess, nil)
	if !changed || len(details) != 0 {
		t.Fatalf("details=%#v changed=%t", details, changed)
	}
}

func TestFinishErrorDetailsPreservesFailureCode(t *testing.T) {
	details, changed := finishErrorDetails(commonModels.JSONMap{"code": "TARGET_WRITE_FAILED"}, models.ExecutionStatusFailed, errors.New("failed to write target"))
	if !changed || details["code"] != "TARGET_WRITE_FAILED" || details["message"] != "failed to write target" {
		t.Fatalf("details=%#v changed=%t", details, changed)
	}
}

func TestWriteBoundedExecutionOutputsPersistsCreatedTargetContract(t *testing.T) {
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	execution := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
	executionService := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	ctx := executionServiceTestContext(t, db, &execution)
	engineService := &ExecutionEngineService{executionService: executionService}

	if err := engineService.writeBoundedExecutionOutputs(
		ctx,
		uint(execution.ID),
		"",
		"addp://engine/2/path/public?type=schema",
		"ods_outdoor_persons",
		2188,
	); err != nil {
		t.Fatalf("writeBoundedExecutionOutputs() error = %v", err)
	}

	var stored commonExecution.TaskExecution
	if err := db.First(&stored, execution.ID).Error; err != nil {
		t.Fatalf("load execution: %v", err)
	}
	outputs, ok := stored.Metadata["outputs"].(map[string]interface{})
	if !ok {
		t.Fatalf("metadata.outputs = %#v, want object", stored.Metadata["outputs"])
	}
	if outputs["execution_id"] != execution.ExecutionID {
		t.Fatalf("outputs.execution_id = %#v, want %q", outputs["execution_id"], execution.ExecutionID)
	}
	if outputs["target_locator"] != "addp://engine/2/path/public/ods_outdoor_persons?type=table" {
		t.Fatalf("outputs.target_locator = %#v", outputs["target_locator"])
	}
	if outputs["row_count"] != float64(2188) {
		t.Fatalf("outputs.row_count = %#v, want 2188", outputs["row_count"])
	}
}

func TestWriteBoundedExecutionOutputsPersistsInfraCreatedTargetContract(t *testing.T) {
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	execution := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
	executionService := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	ctx := executionServiceTestContext(t, db, &execution)
	engineService := &ExecutionEngineService{executionService: executionService}

	if err := engineService.writeBoundedExecutionOutputs(
		ctx,
		uint(execution.ID),
		"",
		"addp-infra://object/manager/tenant_1/export/20260902/session-id?type=prefix",
		"Persons.ejsonl",
		2188,
	); err != nil {
		t.Fatalf("writeBoundedExecutionOutputs() error = %v", err)
	}

	var stored commonExecution.TaskExecution
	if err := db.First(&stored, execution.ID).Error; err != nil {
		t.Fatalf("load execution: %v", err)
	}
	outputs, ok := stored.Metadata["outputs"].(map[string]interface{})
	if !ok {
		t.Fatalf("metadata.outputs = %#v, want object", stored.Metadata["outputs"])
	}
	if outputs["target_locator"] != "addp-infra://object/manager/tenant_1/export/20260902/session-id/Persons.ejsonl?type=object" {
		t.Fatalf("outputs.target_locator = %#v", outputs["target_locator"])
	}
	if outputs["row_count"] != float64(2188) {
		t.Fatalf("outputs.row_count = %#v, want 2188", outputs["row_count"])
	}
}

func TestTableProgressCallbackStoresResumeAndCommitMarkers(t *testing.T) {
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	execution := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
	executionService := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	ctx := executionServiceTestContext(t, db, &execution)
	bindProgressSummary(t, db, task, execution)
	engineService := &ExecutionEngineService{
		taskRepo:         repositoryForExecutionServiceTest(db),
		executionService: executionService,
	}

	callback := engineService.tableProgressCallback(&task, uint(execution.ID))
	// WriteBatch can succeed while the target COPY transaction is still open.
	if err := callback(ctx, executor.TableProgressEvent{BatchIndex: 1, BatchRows: 2, RecordsRead: 2, RecordsWritten: 2}); err != nil {
		t.Fatal(err)
	}
	var pending commonExecution.TaskExecution
	if err := db.First(&pending, execution.ID).Error; err != nil {
		t.Fatal(err)
	}
	batch, ok := pending.Metadata["checkpoint_state"].(map[string]any)
	if !ok || batch["target_committed"] != false || batch["final"] != nil || batch["commit_marker"] != nil || pending.Metadata["checkpoint_offset"] != float64(2) {
		t.Fatalf("unconfirmed batch checkpoint = %#v", batch)
	}

	err := callback(ctx, executor.TableProgressEvent{
		BatchIndex:     1,
		SourceOffset:   0,
		BatchRows:      2,
		RecordsRead:    2,
		RecordsWritten: 2,
		ResumeMarker: &resume.Marker{
			Version:      resume.MarkerVersionV1,
			Provider:     "test.source",
			PositionUnit: "row",
			ReadPosition: map[string]interface{}{"row_offset": int64(2)},
		},
		CommitMarker: &resume.Marker{
			Version:        resume.MarkerVersionV1,
			Provider:       "test.target",
			PositionUnit:   "session_commit",
			CommitPosition: map[string]interface{}{"rows_committed": int64(2)},
		},
		Final: true,
	})
	if err != nil {
		t.Fatalf("progress callback failed: %v", err)
	}

	var stored commonExecution.TaskExecution
	if err := db.First(&stored, execution.ID).Error; err != nil {
		t.Fatalf("load execution: %v", err)
	}
	state, ok := stored.Metadata["checkpoint_state"].(map[string]interface{})
	if !ok {
		t.Fatalf("checkpoint_state = %#v, want map", stored.Metadata["checkpoint_state"])
	}
	if state["final"] != true || state["target_committed"] != true {
		t.Fatalf("expected confirmed final checkpoint, got %#v", state)
	}
	resumeMarker, ok := state["resume_marker"].(map[string]interface{})
	if !ok || resumeMarker["provider"] != "test.source" {
		t.Fatalf("resume marker = %#v, want test.source marker", state["resume_marker"])
	}
	commitMarker, ok := state["commit_marker"].(map[string]interface{})
	if !ok || commitMarker["provider"] != "test.target" {
		t.Fatalf("commit marker = %#v, want test.target marker", state["commit_marker"])
	}
}

func TestRawCopyProgressCallbackStoresByteMetricsAndContentCheckpoint(t *testing.T) {
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	execution := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
	executionService := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	ctx := executionServiceTestContext(t, db, &execution)
	bindProgressSummary(t, db, task, execution)
	engineService := &ExecutionEngineService{
		taskRepo:         repositoryForExecutionServiceTest(db),
		executionService: executionService,
	}

	callback := engineService.rawCopyProgressCallback(&task, uint(execution.ID))
	err := callback(ctx, executor.RawCopyProgressEvent{
		RecordsRead:    1,
		RecordsWritten: 1,
		BytesRead:      9,
		BytesWritten:   9,
		Final:          true,
	})
	if err != nil {
		t.Fatalf("raw copy progress callback failed: %v", err)
	}

	var stored commonExecution.TaskExecution
	if err := db.First(&stored, execution.ID).Error; err != nil {
		t.Fatalf("load execution: %v", err)
	}
	if stored.RecordsRead == nil || *stored.RecordsRead != 1 {
		t.Fatalf("records_read = %#v, want 1", stored.RecordsRead)
	}
	if stored.RecordsWritten == nil || *stored.RecordsWritten != 1 {
		t.Fatalf("records_written = %#v, want 1", stored.RecordsWritten)
	}
	if stored.BytesRead == nil || *stored.BytesRead != 9 {
		t.Fatalf("bytes_read = %#v, want 9", stored.BytesRead)
	}
	if stored.BytesWritten == nil || *stored.BytesWritten != 9 {
		t.Fatalf("bytes_written = %#v, want 9", stored.BytesWritten)
	}
	if got := stored.Metadata["checkpoint_offset"]; got != float64(1) {
		t.Fatalf("checkpoint_offset = %#v, want 1", got)
	}
	state, ok := stored.Metadata["checkpoint_state"].(map[string]interface{})
	if !ok {
		t.Fatalf("checkpoint_state = %#v, want map", stored.Metadata["checkpoint_state"])
	}
	if state["final"] != true || state["target_committed"] != true {
		t.Fatalf("checkpoint state = %#v, want final target_committed", state)
	}
	if state["bytes_read"] != float64(9) || state["bytes_written"] != float64(9) {
		t.Fatalf("checkpoint bytes = %#v, want 9/9", state)
	}

	var storedTask models.TransferTask
	if err := db.First(&storedTask, task.ID).Error; err != nil {
		t.Fatalf("load task: %v", err)
	}
	if storedTask.Progress != 100 {
		t.Fatalf("task progress = %v, want 100", storedTask.Progress)
	}
}

func repositoryForExecutionServiceTest(db *gorm.DB) *repository.TaskRepository {
	return repository.NewTaskRepository(db)
}

func newExecutionServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS transfer").Error; err != nil {
		t.Fatalf("attach transfer schema: %v", err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatalf("ensure SQLite execution store: %v", err)
	}
	createExecutionServiceTestTables(t, db)
	return db
}

func createExecutionServiceTestTables(t *testing.T, db *gorm.DB) {
	t.Helper()
	statements := []string{
		`CREATE TABLE transfer.transfer_tasks (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			apply_identity TEXT NOT NULL UNIQUE,
			tenant_id INTEGER NOT NULL,
			name TEXT NOT NULL,
			description TEXT,
			task_type TEXT NOT NULL,
			config JSON,
			schedule TEXT,
			batch_size INTEGER,
			enabled BOOLEAN,
			auto_scan_metadata BOOLEAN,
			initial_metadata_scan_status TEXT NOT NULL DEFAULT '',
			initial_metadata_scan_claim_token TEXT NOT NULL DEFAULT '',
			initial_metadata_scan_lease_until DATETIME,
			initial_metadata_scan_attempt INTEGER NOT NULL DEFAULT 0,
			initial_metadata_scan_execution_id TEXT NOT NULL DEFAULT '',
			initial_metadata_scan_error TEXT NOT NULL DEFAULT '',
			cdc_buffer_loss JSON,
			status TEXT,
			desired_state TEXT NOT NULL DEFAULT 'stopped',
			progress REAL,
			authorization_subject_id INTEGER,
 authorization_definition_hash TEXT,
 authorization_principal_id INTEGER,
 authorization_membership_id INTEGER,
 authorization_version INTEGER,
 authorized_at DATETIME,
 created_by INTEGER,
			last_execution_id TEXT,
			last_execution_status TEXT,
			last_run_at DATETIME,
			next_run_at DATETIME,
			created_at DATETIME,
			updated_at DATETIME,
			deleted_at DATETIME
		)`,
	}
	for _, stmt := range statements {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatalf("create test table: %v", err)
		}
	}
}

func createExecutionServiceTestTask(t *testing.T, db *gorm.DB) models.TransferTask {
	t.Helper()
	task := models.TransferTask{
		TenantID:  7,
		Name:      "retry source",
		TaskType:  commonExecution.TaskTypeSync,
		Config:    models.JSONMap{"runtime": map[string]interface{}{"boundary": "bounded"}, "load": map[string]interface{}{"mode": "snapshot"}, "target": map[string]interface{}{"policy": map[string]interface{}{"apply_mode": "replace"}}},
		BatchSize: 100,
		Status:    models.TaskStatusIdle,
		Progress:  88,
	}
	if err := db.Create(&task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}
	return task
}

func createExecutionServiceTestExecution(t *testing.T, db *gorm.DB, task models.TransferTask, status string) commonExecution.TaskExecution {
	t.Helper()
	taskName := task.Name
	execution := commonExecution.TaskExecution{
		TenantID:       int(task.TenantID),
		ExecutionID:    fmt.Sprintf("execution-%s", status),
		Module:         commonExecution.ModuleTransfer,
		TaskType:       commonExecution.TaskTypeSync,
		Source:         commonExecution.ModuleTransfer,
		SourceTaskID:   commonExecution.NewSourceTaskIDFromUint(task.ID),
		SourceTaskName: &taskName,
		Status:         status,
		Progress:       100,
		TriggerType:    "manual",
	}
	if err := db.Create(&execution).Error; err != nil {
		t.Fatalf("create execution: %v", err)
	}
	return execution
}

func executionServiceTestContext(t *testing.T, db *gorm.DB, execution *commonExecution.TaskExecution) context.Context {
	t.Helper()
	owner := "transfer-test-worker"
	token := "00000000-0000-0000-0000-000000000001"
	expiresAt := time.Now().Add(time.Hour)
	execution.ExecutionBoundary = commonExecution.ExecutionBoundaryBounded
	execution.Attempt = 1
	execution.LeaseOwner = &owner
	execution.LeaseToken = &token
	execution.LeaseExpiresAt = &expiresAt
	if err := db.Save(execution).Error; err != nil {
		t.Fatalf("save execution lease: %v", err)
	}
	lease, err := commonExecution.LeaseFromExecution(*execution)
	if err != nil {
		t.Fatal(err)
	}
	return commonExecution.ContextWithLease(t.Context(), lease)
}

func TestWatermarkConfirmationAfterCancellation(t *testing.T) {
	for _, scenario := range []string{"committed", "replaced lease", "stale fence", "stale version", "checkpoint failure"} {
		t.Run(scenario, func(t *testing.T) {
			db := newExecutionServiceTestDB(t)
			if err := db.Exec(`CREATE TABLE transfer.sync_states (
				id INTEGER PRIMARY KEY, task_id INTEGER, position JSON, state_version INTEGER,
				fencing_token INTEGER, updated_execution_id TEXT, position_committed_at DATETIME, created_at DATETIME, updated_at DATETIME
			)`).Error; err != nil {
				t.Fatal(err)
			}
			task := createExecutionServiceTestTask(t, db)
			item := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
			state := models.SyncState{ID: 5, TaskID: task.ID, FencingToken: 3}
			if err := db.Select("ID", "TaskID", "FencingToken", "StateVersion").Create(&state).Error; err != nil {
				t.Fatal(err)
			}
			item.Metadata = models.JSONMap{"sync_state_id": state.ID, "fencing_token": state.FencingToken, "other": "kept"}
			service := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
			leaseCtx := executionServiceTestContext(t, db, &item)
			id := uint(item.ID)
			ctx, cancel := context.WithCancel(leaseCtx)
			defer cancel()
			confirm := func(n int64) error {
				return service.confirmWatermarkBatch(ctx, id, &state, &commonPlugin.WatermarkCursor{Values: []string{fmt.Sprint(n)}}, n, n)
			}
			if err := confirm(1); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "replaced lease":
				if err := db.Model(&item).Update("attempt", 2).Error; err != nil {
					t.Fatal(err)
				}
			case "stale fence":
				if err := db.Model(&models.SyncState{}).Where("id = ?", state.ID).Update("fencing_token", 4).Error; err != nil {
					t.Fatal(err)
				}
			case "stale version":
				state.StateVersion = 0
			case "checkpoint failure":
				if err := db.Exec(`CREATE TRIGGER common.reject_checkpoint BEFORE UPDATE OF metadata ON task_executions
					BEGIN SELECT RAISE(ABORT, 'checkpoint failure'); END`).Error; err != nil {
					t.Fatal(err)
				}
			}
			cancel()
			err := confirm(2)
			want := uint64(1)
			if scenario == "committed" {
				want = 2
			}
			if (err == nil) != (want == 2) {
				t.Fatalf("confirmation error = %v", err)
			}
			stored, err := repository.NewSyncStateRepository(db).GetByID(t.Context(), state.ID)
			if err != nil {
				t.Fatal(err)
			}
			cursor, err := watermarkCursorFromPosition(stored.Position)
			if err != nil || cursor == nil || len(cursor.Values) != 1 || cursor.Values[0] != fmt.Sprint(want) || stored.StateVersion != want || stored.UpdatedExecutionID != item.ExecutionID {
				t.Fatalf("unexpected sync state %+v, err=%v", stored, err)
			}
			var run commonExecution.TaskExecution
			if err := db.First(&run, item.ID).Error; err != nil {
				t.Fatal(err)
			}
			checkpoint, _ := run.Metadata["checkpoint_state"].(map[string]interface{})
			if run.Metadata["other"] != "kept" || metadataUint64(run.Metadata, "checkpoint_offset") != want ||
				metadataUint64(checkpoint, "state_version") != want || checkpoint["target_committed"] != true ||
				run.RecordsWritten == nil || *run.RecordsWritten != int64(want) {
				t.Fatalf("unexpected execution checkpoint %+v", run.Metadata)
			}
		})
	}
}

func TestFinishExecutionCommitsFactsOnlyWithCurrentLease(t *testing.T) {
	for _, leaseState := range []string{"current", "replaced", "unbound"} {
		t.Run(leaseState, func(t *testing.T) {
			loseLease := leaseState != "current"
			db := newExecutionServiceTestDB(t)
			task := createExecutionServiceTestTask(t, db)
			item := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
			item.Metadata = commonModels.JSONMap{"output_refs": "kept"}
			item.SourceTaskID = nil
			service := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
			ctx := executionServiceTestContext(t, db, &item)
			if leaseState == "unbound" {
				ctx = t.Context()
			}
			if leaseState == "replaced" {
				if err := db.Model(&item).Update("lease_token", "00000000-0000-0000-0000-000000000002").Error; err != nil {
					t.Fatal(err)
				}
			}
			err := service.FinishExecution(ctx, uint(item.ID), models.ExecutionStatusSuccess, nil, commonModels.JSONMap{"lineage_facts": map[string]interface{}{"schema_version": "v1"}})
			if (err != nil) != loseLease {
				t.Fatalf("finish error=%v loseLease=%v", err, loseLease)
			}
			var stored commonExecution.TaskExecution
			if err := db.First(&stored, item.ID).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Metadata["output_refs"] != "kept" {
				t.Fatal("completion discarded output metadata")
			}
			if loseLease {
				if stored.Status != commonExecution.ExecutionStatusRunning || stored.Metadata["lineage_facts"] != nil {
					t.Fatal("lost lease stored success or facts")
				}
			} else if stored.Status != commonExecution.ExecutionStatusSuccess || stored.Metadata["lineage_facts"] == nil {
				t.Fatal("completion did not atomically persist facts")
			}
		})
	}
}

func TestBoundedCompletionRetainsTypedLineageFailureWithoutPrivateText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		code  string
	}{
		{"typed", commonPlugin.ErrQueryOutputLineageUnresolved, "query_output_lineage_unresolved"},
		{"wrapped", fmt.Errorf("prepare query source protection: %w", commonPlugin.ErrQueryOutputLineageUnresolved), "query_output_lineage_unresolved"},
		{"same text is not evidence", errors.New(commonPlugin.ErrQueryOutputLineageUnresolved.Error()), ""},
		{"connection failure", errors.New("private-sentinel password=credential"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newExecutionServiceTestDB(t)
			task := createExecutionServiceTestTask(t, db)
			item := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
			item.SourceTaskID = nil
			svc := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
			ctx := executionServiceTestContext(t, db, &item)
			if err := svc.FinishIfRunning(ctx, uint(item.ID), tc.cause); err != nil {
				t.Fatal(err)
			}
			var stored commonExecution.TaskExecution
			if err := db.First(&stored, item.ID).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Status != commonExecution.ExecutionStatusFailed || stored.ErrorDetails["message"] != tc.cause.Error() {
				t.Fatalf("missing private completion facts: %#v", stored.ErrorDetails)
			}
			observed := commonExecution.Observe(&stored)
			if got, _ := observed.ErrorDetails["code"].(string); got != tc.code {
				t.Fatalf("diagnostic code=%q want %q", got, tc.code)
			}
			if _, exists := observed.ErrorDetails["message"]; exists {
				t.Fatal("private text leaked")
			}
		})
	}
}

func TestBoundedHeaderFailureRetainsTypedColumnsWithoutPrivateText(t *testing.T) {
	for _, tc := range []struct {
		name, reason, jsonContext string
		err                       error
	}{
		{"empty", "delimited_header_empty", `"delimited_header":{"column":2}`, &format.DelimitedHeaderError{Column: 2}},
		{"duplicate", "delimited_header_duplicate", `"delimited_header":{"column":3,"first_column":1}`, &format.DelimitedHeaderError{Column: 3, FirstColumn: 1}},
		{"untyped", "", "", errors.New("empty table header at column 2")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newExecutionServiceTestDB(t)
			task := createExecutionServiceTestTask(t, db)
			item := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
			item.SourceTaskID = nil
			svc := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
			ctx := executionServiceTestContext(t, db, &item)
			if err := svc.FinishIfRunning(ctx, uint(item.ID), fmt.Errorf("private-sentinel: %w", tc.err)); err != nil {
				t.Fatal(err)
			}
			var stored commonExecution.TaskExecution
			if err := db.First(&stored, item.ID).Error; err != nil {
				t.Fatal(err)
			}
			observed := commonExecution.Observe(&stored)
			payload, err := json.Marshal(observed.ErrorDetails)
			if err != nil || stored.Status != commonExecution.ExecutionStatusFailed || strings.Contains(string(payload), "private-sentinel") {
				t.Fatalf("unexpected failure observation: %s, %v", payload, err)
			}
			if tc.reason == "" {
				if observed.ErrorDetails["code"] != nil || observed.ErrorDetails["diagnostic"] != nil {
					t.Fatalf("untyped failure was promoted: %s", payload)
				}
				return
			}
			if observed.ErrorDetails["code"] != "delimited_header_invalid" || observed.ErrorDetails["category"] != "invalid_input" ||
				!strings.Contains(string(payload), tc.jsonContext) || !strings.Contains(string(payload), `"reason":"`+tc.reason+`"`) ||
				strings.Contains(string(payload), "target_change_possible") {
				t.Fatalf("wrong header observation: %s", payload)
			}
		})
	}
}

func TestBoundedWriteFailurePersistsSafeDiagnosticAndTargetRisk(t *testing.T) {
	for _, code := range []commonPlugin.TableWriteErrorCode{commonPlugin.TableWriteJSONInvalid, commonPlugin.TableWriteFailed} {
		t.Run(string(code), func(t *testing.T) {
			db := newExecutionServiceTestDB(t)
			task := createExecutionServiceTestTask(t, db)
			item := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
			if err := db.Model(&task).Updates(map[string]interface{}{"last_execution_id": item.ExecutionID, "last_execution_status": commonExecution.ExecutionStatusRunning}).Error; err != nil {
				t.Fatal(err)
			}
			svc := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
			ctx := executionServiceTestContext(t, db, &item)
			cause := errors.New("private driver value SELECT password=credential")
			err := commonPlugin.NewTableWriteError(code, cause)
			err = commonPlugin.WithTableWriteField(err, 3, datatype.FieldTypeJSON)
			err = fmt.Errorf("execute: %w", errors.Join(err, executor.ErrTargetMayHaveChanged))
			if err := svc.FinishIfRunning(ctx, uint(item.ID), err); err != nil {
				t.Fatal(err)
			}
			var stored commonExecution.TaskExecution
			if err := db.First(&stored, item.ID).Error; err != nil {
				t.Fatal(err)
			}
			observed := commonExecution.Observe(&stored)
			diagnostic, ok := observed.ErrorDetails["diagnostic"].(*commonExecution.FailureDiagnostic)
			if !ok || diagnostic.Reason != string(code) || diagnostic.TargetChangePossible == nil || !*diagnostic.TargetChangePossible {
				t.Fatalf("lost write facts: %#v", observed.ErrorDetails)
			}
			if code == commonPlugin.TableWriteJSONInvalid && (diagnostic.Write == nil || diagnostic.Write.ColumnIndex != 3) {
				t.Fatal("lost write field")
			}
			if code == commonPlugin.TableWriteFailed && diagnostic.Write != nil {
				t.Fatal("guessed native failure column")
			}
			encoded, _ := json.Marshal(observed.ErrorDetails)
			if strings.Contains(string(encoded), "private") || strings.Contains(string(encoded), "password") {
				t.Fatalf("leaked private evidence: %s", encoded)
			}
		})
	}
}

func TestTargetRiskDoesNotInventWriteColumnOrEraseProtectionBoundary(t *testing.T) {
	for _, tc := range []struct {
		cause         error
		stage, reason string
	}{
		{errors.New("private json_invalid column 3 permission denied"), "execution", "execution_failed"},
		{executor.ErrProtectionResult, "result", "data_protection_required"},
	} {
		details, changed := finishErrorDetails(nil, models.ExecutionStatusFailed, errors.Join(tc.cause, executor.ErrTargetMayHaveChanged))
		observed := commonExecution.Observe(&commonExecution.TaskExecution{Status: "failed", ErrorDetails: details})
		diagnostic, ok := observed.ErrorDetails["diagnostic"].(*commonExecution.FailureDiagnostic)
		if !changed || !ok || diagnostic.Stage != tc.stage || diagnostic.Reason != tc.reason || diagnostic.Write != nil || diagnostic.TargetChangePossible == nil || !*diagnostic.TargetChangePossible {
			t.Fatalf("wrong boundary or guessed column: %#v", diagnostic)
		}
	}
}

func TestBoundedProtectionFailureRetainsBoundaryWithoutPrivateText(t *testing.T) {
	for _, tc := range []struct {
		name                string
		cause               error
		code, stage, reason string
	}{
		{"preparation", fmt.Errorf("%w: private-sentinel: %w", executor.ErrProtectionPreparation, errors.New("projection expired")), "data_protection_required", "preparation", "data_protection_required"},
		{"result", fmt.Errorf("%w: private-sentinel", executor.ErrProtectionResult), "data_protection_required", "result", "data_protection_required"},
		{"lineage", fmt.Errorf("%w: %w", executor.ErrProtectionPreparation, commonPlugin.ErrQueryOutputLineageUnresolved), "query_output_lineage_unresolved", "preparation", "protection_lineage_unverified"},
		{"computed", fmt.Errorf("%w: %w", executor.ErrProtectionPreparation, dataprotection.ErrComputedOutputUnsupported), "data_protection_required", "preparation", "protection_computed_output_unsupported"},
		{"expired", fmt.Errorf("%w: %w", executor.ErrProtectionResult, dataprotection.ErrExpired), "data_protection_required", "result", "protection_expired"},
		{"schema", fmt.Errorf("%w: %w", executor.ErrProtectionPreparation, dataprotection.ErrSchemaMismatch), "data_protection_required", "preparation", "protection_schema_mismatch"},
		{"unrelated", errors.New(executor.ErrProtectionPreparation.Error()), "", "", ""},
		{"provider table error", fmt.Errorf("%w: %w", executor.ErrProtectionPreparation, commonPlugin.NewQueryError(commonPlugin.QueryErrorCodeTableNotFound, errors.New("private-sentinel"))), "", "", ""},
		{"provider SQLSTATE", fmt.Errorf("%w: %w", executor.ErrProtectionPreparation, &pgconn.PgError{Code: "42P01", Message: "private-sentinel"}), "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newExecutionServiceTestDB(t)
			task := createExecutionServiceTestTask(t, db)
			item := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
			item.SourceTaskID = nil
			svc := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
			ctx := executionServiceTestContext(t, db, &item)
			if err := svc.FinishIfRunning(ctx, uint(item.ID), tc.cause); err != nil {
				t.Fatal(err)
			}
			var stored commonExecution.TaskExecution
			if err := db.First(&stored, item.ID).Error; err != nil {
				t.Fatal(err)
			}
			observed := commonExecution.Observe(&stored)
			code, _ := observed.ErrorDetails["code"].(string)
			if code != tc.code {
				t.Fatalf("code=%q want %q", code, tc.code)
			}
			if tc.stage == "" {
				if observed.ErrorDetails["diagnostic"] != nil {
					t.Fatal("ordinary error has protection diagnostic")
				}
				return
			}
			payload, err := json.Marshal(observed.ErrorDetails)
			if err != nil {
				t.Fatal(err)
			}
			var details struct {
				Diagnostic commonExecution.FailureDiagnostic `json:"diagnostic"`
			}
			if err := json.Unmarshal(payload, &details); err != nil {
				t.Fatal(err)
			}
			if details.Diagnostic.Stage != tc.stage || details.Diagnostic.Reason != tc.reason || details.Diagnostic.SchemaVersion != commonExecution.FailureDiagnosticSchemaVersion {
				t.Fatalf("diagnostic=%+v", details.Diagnostic)
			}
			if strings.Contains(string(payload), "private-sentinel") || strings.Contains(string(payload), "projection expired") {
				t.Fatal("private text leaked")
			}
		})
	}
}

func TestBatchProgressRollsBackOnEventFailure(t *testing.T) {
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	item := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
	item.Metadata = commonModels.JSONMap{"output_refs": "kept"}
	service := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	ctx := executionServiceTestContext(t, db, &item)
	engine := &ExecutionEngineService{executionService: service}
	progress := engine.tableProgressCallback(nil, uint(item.ID))
	if err := progress(ctx, executor.TableProgressEvent{BatchIndex: 1, BatchRows: 2, RecordsRead: 2, RecordsWritten: 2}); err != nil {
		t.Fatal(err)
	}
	rejected := errors.New("event store unavailable")
	if err := db.Callback().Create().Before("gorm:create").Register("test:reject-event", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*commonExecution.Event); ok {
			tx.AddError(rejected)
		}
	}); err != nil {
		t.Fatal(err)
	}
	err := progress(ctx, executor.TableProgressEvent{BatchIndex: 2, BatchRows: 3, RecordsRead: 5, RecordsWritten: 5})
	if !errors.Is(err, rejected) {
		t.Fatalf("event failure = %v", err)
	}
	var stored commonExecution.TaskExecution
	if err := db.First(&stored, item.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.RecordsRead == nil || *stored.RecordsRead != 2 || stored.RecordsWritten == nil || *stored.RecordsWritten != 2 ||
		stored.Metadata["checkpoint_offset"] != float64(2) || stored.Metadata["output_refs"] != "kept" {
		t.Fatal("failed event moved counters or checkpoint, or lost existing metadata")
	}
}

func bindProgressSummary(t *testing.T, db *gorm.DB, task models.TransferTask, item commonExecution.TaskExecution) {
	t.Helper()
	if err := db.Model(&task).Updates(map[string]any{
		"status": models.TaskStatusRunning, "last_execution_id": item.ExecutionID, "last_execution_status": commonExecution.ExecutionStatusRunning,
	}).Error; err != nil {
		t.Fatal(err)
	}
}

func TestTaskProgressRequiresCurrentSummaryAndAttempt(t *testing.T) {
	for _, tc := range []struct {
		name      string
		task, run map[string]any
	}{
		{"successor", map[string]any{"last_execution_id": "next"}, nil},
		{"other tenant", map[string]any{"tenant_id": 8}, nil},
		{"settled", map[string]any{"last_execution_status": commonExecution.ExecutionStatusFailed}, nil},
		{"idle", map[string]any{"status": models.TaskStatusIdle}, nil},
		{"lease replaced", nil, map[string]any{"lease_token": "00000000-0000-0000-0000-000000000002"}},
		{"lease expired", nil, map[string]any{"lease_expires_at": time.Now().UTC().Add(-time.Hour)}},
		{"other attempt", nil, map[string]any{"attempt": 2}},
		{"other task", nil, map[string]any{"source_task_id": "999"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newExecutionServiceTestDB(t)
			task := createExecutionServiceTestTask(t, db)
			item := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
			ctx := executionServiceTestContext(t, db, &item)
			bindProgressSummary(t, db, task, item)
			repo := repositoryForExecutionServiceTest(db)
			if err := repo.UpdateProgress(ctx, task.ID, 17); err != nil {
				t.Fatal(err)
			}
			// A previous batch was recorded before the summary or lease changed.
			if tc.task != nil {
				if err := db.Model(&task).Updates(tc.task).Error; err != nil {
					t.Fatal(err)
				}
			} else if err := db.Model(&item).Updates(tc.run).Error; err != nil {
				t.Fatal(err)
			}
			if err := repo.UpdateProgress(ctx, task.ID, 71); err != nil {
				t.Fatal(err)
			}
			var stored models.TransferTask
			if err := db.First(&stored, task.ID).Error; err != nil || stored.Progress != 17 {
				t.Fatalf("late progress = %v, err=%v", stored.Progress, err)
			}
		})
	}
}

func TestTableProgressWritesOnlyChangedTaskPercent(t *testing.T) {
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	item := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
	service := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	ctx := executionServiceTestContext(t, db, &item)
	bindProgressSummary(t, db, task, item)
	engine := &ExecutionEngineService{executionService: service, taskRepo: repositoryForExecutionServiceTest(db)}
	updates := 0
	if err := db.Callback().Update().After("gorm:update").Register("test:task-updates", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Model.(*models.TransferTask); ok {
			updates++
		}
	}); err != nil {
		t.Fatal(err)
	}
	progress := engine.tableProgressCallback(&task, uint(item.ID))
	for i := int64(1); i <= 120; i++ {
		if err := progress(ctx, executor.TableProgressEvent{BatchIndex: i, BatchRows: 1, RecordsRead: i, RecordsWritten: i}); err != nil {
			t.Fatal(err)
		}
	}
	if err := progress(ctx, executor.TableProgressEvent{BatchIndex: 120, Final: true, RecordsRead: 120, RecordsWritten: 120}); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&commonExecution.Event{}).Where("execution_id = ?", item.ExecutionID).Count(&count).Error; err != nil || count != 121 {
		t.Fatalf("progress events=%d err=%v", count, err)
	}
	if err := db.First(&task, task.ID).Error; err != nil || task.Progress != 99 || updates != 99 {
		t.Fatalf("task progress=%v updates=%d err=%v", task.Progress, updates, err)
	}
}
func TestBatchProgressReadsExecutionOnceAndHonorsScope(t *testing.T) {
	db := newExecutionServiceTestDB(t)
	task := createExecutionServiceTestTask(t, db)
	item := createExecutionServiceTestExecution(t, db, task, commonExecution.ExecutionStatusRunning)
	service := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	ctx := executionServiceTestContext(t, db, &item)
	lease, err := commonExecution.LeaseFromExecution(item)
	if err != nil {
		t.Fatal(err)
	}
	id := uint(item.ID)
	write := func(ctx context.Context, target uint) error {
		return service.recordBatchProgress(ctx, target, map[string]any{"version": "v1"}, map[string]int64{"records_read": 12})
	}
	if write(commonExecution.WithReadScopes(ctx, nil), id) == nil || write(ctx, id+1) == nil {
		t.Fatal("progress accepted an inaccessible execution")
	}
	stale := lease
	stale.Attempt++
	if write(commonExecution.ContextWithLease(t.Context(), stale), id) == nil {
		t.Fatal("progress accepted a stale context lease")
	}
	if err := db.Model(&item).Update("module", commonExecution.ModuleMeta).Error; err != nil {
		t.Fatal(err)
	}
	if write(ctx, id) == nil {
		t.Fatal("progress accepted another module")
	}
	if err := db.Model(&item).Update("module", commonExecution.ModuleTransfer).Error; err != nil {
		t.Fatal(err)
	}
	var reads int
	if err := db.Callback().Query().After("gorm:query").Register("test:count-execution-reads", func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*commonExecution.TaskExecution); ok {
			reads++
		}
	}); err != nil {
		t.Fatal(err)
	}
	scoped := commonExecution.WithReadScopes(ctx, []commonExecution.ReadScope{{
		Module: commonExecution.ModuleTransfer, TenantID: item.TenantID, PrincipalID: 9,
		Grants: []commonExecution.ReadGrant{{TaskType: item.TaskType, TaskHistory: true}},
	}})
	if err := write(scoped, id); err != nil {
		t.Fatal(err)
	}
	if reads != 1 {
		t.Errorf("execution reads per batch = %d, want 1", reads)
	}
	var count int64
	if err := db.Model(&commonExecution.Event{}).Where("execution_id = ?", item.ExecutionID).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("progress events = %d, err = %v", count, err)
	}
}

func TestExecutionCheckpointOffsetAfterSQLScan(t *testing.T) {
	for _, want := range []int64{42, 9007199254740993, 9223372036854775807} {
		var item commonExecution.TaskExecution
		if err := item.Metadata.Scan(fmt.Sprintf(`{"checkpoint_offset":%d}`, want)); err != nil {
			t.Fatal(err)
		}
		got := (&ExecutionService{}).convertToTransferExecution(&item)
		if got.CheckpointOffset != want {
			t.Errorf("checkpoint_offset=%d, want %d", got.CheckpointOffset, want)
		}
	}
}
