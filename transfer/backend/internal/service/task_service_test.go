package service

import (
	"context"
	"errors"
	"github.com/addp/transfer/internal/repository"
	"net/http"
	"strings"
	"testing"
	"time"

	commonAPI "github.com/addp/common/api"
	"github.com/addp/common/authorization/authtest"
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/dataprotection"
	engineplugin "github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/common/format"
	_ "github.com/addp/common/format/plugins/csv"
	_ "github.com/addp/common/format/plugins/pdf"
	"github.com/addp/common/taskprovider"
	"github.com/addp/transfer/internal/enginetest"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/planner"
	"github.com/addp/transfer/internal/testpg"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestValidateNewTaskConfigAcceptsRawCopy(t *testing.T) {
	err := validateNewTaskConfig(map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "bounded"},
		"load":    map[string]interface{}{"mode": "snapshot"},
		"source": map[string]interface{}{
			"locator":        "addp://engine/1/path/docs/a.pdf?type=object",
			"data_type":      "document",
			"representation": "encoded",
			"format":         string(format.FormatPDF),
		},
		"target": map[string]interface{}{
			"parent_locator": "addp://engine/2/path/backup?type=prefix",
			"name":           "a.pdf",
			"representation": "encoded",
			"policy":         map[string]interface{}{"apply_mode": "replace"},
		},
	}, 1000)
	if err != nil {
		t.Fatalf("validateNewTaskConfig() error = %v", err)
	}
}

func TestValidateNewTaskConfigAcceptsEncodedRecordExport(t *testing.T) {
	err := validateNewTaskConfig(map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "bounded"},
		"load":    map[string]interface{}{"mode": "snapshot"},
		"source": map[string]interface{}{
			"locator": "addp://engine/11/path/Outdoor/Persons?type=collection", "data_type": "unknown", "representation": "native",
		},
		"target": map[string]interface{}{
			"parent_locator": "addp://engine/2/path/exports?type=prefix", "name": "Persons.ejsonl",
			"data_type": "unknown", "representation": "encoded", "format": "mongodb_extended_jsonl",
			"policy": map[string]interface{}{"apply_mode": "replace"},
		},
	}, 1000)
	if err != nil {
		t.Fatalf("validateNewTaskConfig() error = %v", err)
	}
}

func TestValidateNewTaskConfigStillAcceptsTableTransfer(t *testing.T) {
	err := validateNewTaskConfig(map[string]interface{}{
		"runtime":    map[string]interface{}{"boundary": "bounded"},
		"load":       map[string]interface{}{"mode": "snapshot"},
		"batch_size": 100,
		"source": map[string]interface{}{
			"locator":        "addp://engine/1/path/public/roads?type=table",
			"data_type":      "table",
			"representation": "native",
		},
		"target": map[string]interface{}{
			"parent_locator": "addp://engine/2/path/exports?type=prefix",
			"name":           "roads.csv",
			"data_type":      "table",
			"representation": "encoded",
			"format":         string(format.FormatCSV),
			"policy":         map[string]interface{}{"apply_mode": "replace"},
		},
	}, 1000)
	if err != nil {
		t.Fatalf("validateNewTaskConfig() error = %v", err)
	}
}

func TestValidateNewTaskConfigAcceptsQueryCSVExportWithIdentityProjection(t *testing.T) {
	err := validateNewTaskConfig(map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "bounded"},
		"load":    map[string]interface{}{"mode": "snapshot"},
		"source": map[string]interface{}{
			"locator": "addp://engine/1/path/public/orders?type=table", "data_type": "table", "representation": "native",
			"query": map[string]interface{}{"language": "sql", "statement": "SELECT id, total FROM public.orders"},
		},
		"target": map[string]interface{}{
			"parent_locator": "addp-infra://object/manager/tenant_7/export/develop/run-1?type=prefix", "name": "orders.csv",
			"data_type": "table", "representation": "encoded", "format": string(format.FormatCSV),
			"policy": map[string]interface{}{"apply_mode": "replace"},
		},
		"transforms": []interface{}{map[string]interface{}{
			"type": "field_mapping", "version": "v1", "mode": "project",
			"fields": []interface{}{
				map[string]interface{}{"source": "id", "target": "id", "target_type": "unknown", "nullable": true},
				map[string]interface{}{"source": "total", "target": "total", "target_type": "unknown", "nullable": true},
			},
		}},
	}, 1000)
	if err != nil {
		t.Fatalf("validateNewTaskConfig() error = %v", err)
	}
}

func TestCreateAdHocExecutionPersistsNoTransferTaskDefinition(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	executionRepository := commonExecution.NewTaskExecutionRepository(db)
	taskService := NewTaskService(db, nil, nil)
	taskService.SetExecutionService(NewExecutionService(db, executionRepository))

	result, err := taskService.CreateAdHocExecution(context.Background(), &models.CreateAdHocExecutionRequest{
		Name: "query export", BatchSize: 1000,
		Config: commonClient.TransferExecutionConfig{
			Runtime: commonClient.TransferExecutionRuntime{Boundary: commonExecution.ExecutionBoundaryBounded},
			Load:    commonClient.TransferExecutionLoad{Mode: "snapshot"},
			Source: commonClient.TransferExecutionEndpoint{
				Locator: "addp://engine/1/path/public/orders?type=table", DataType: "table", Representation: "native",
			},
			Target: commonClient.TransferExecutionEndpoint{
				ParentLocator: "addp://engine/2/path/exports?type=prefix", Name: "orders.csv",
				DataType: "table", Representation: "encoded", Format: "csv",
				Policy: map[string]interface{}{"apply_mode": "replace"},
			},
		},
	}, "asset", 7)
	if err != nil {
		t.Fatalf("CreateAdHocExecution() error = %v", err)
	}
	var taskCount int64
	if err := db.Model(&models.TransferTask{}).Count(&taskCount).Error; err != nil {
		t.Fatal(err)
	}
	if taskCount != 0 {
		t.Fatalf("transfer task definition count = %d, want 0", taskCount)
	}
	execution, err := executionRepository.GetByExecutionID(context.Background(), result.ExecutionID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if execution.SourceTaskID != nil || execution.Source != "asset" || execution.MaxAttempts != 1 || execution.TriggeredBy != nil {
		t.Fatalf("ad-hoc execution = %#v", execution)
	}
	claimed, lease, err := taskService.taskRepo.ClaimNextBoundedExecution(context.Background(), "transfer-test-worker", time.Minute, &repository.BoundedCursor{}, allowFixtureClaim)
	if err != nil || claimed == nil || lease == nil || claimed.ExecutionID != result.ExecutionID {
		t.Fatalf("claim = %#v lease = %#v error = %v", claimed, lease, err)
	}
}

func TestCreateAdHocFileGDBFreezesVerifiedActorAndWaitsForAuthorization(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	repo := commonExecution.NewTaskExecutionRepository(db)
	service := NewTaskService(db, nil, nil)
	service.SetExecutionService(NewExecutionService(db, repo))
	binding, err := authorizationfacts.NativeCandidateBinding(engineplugin.TabularItemPath(5, "database", "business", "roads"))
	if err != nil {
		t.Fatal(err)
	}
	req := &models.CreateAdHocExecutionRequest{
		Name: "FileGDB export", ExportSession: &commonClient.TransferExportSessionReference{SessionID: 9, ExecutionID: "9db937cf-ff91-45eb-b77e-cd436cf34c0d"},
		Config: commonClient.TransferExecutionConfig{
			FileGDBSource: &commonExecution.FileGDBExportSource{EngineVersion: "8", Binding: binding},
			Runtime:       commonClient.TransferExecutionRuntime{Boundary: "bounded"}, Load: commonClient.TransferExecutionLoad{Mode: "snapshot"},
			Source: commonClient.TransferExecutionEndpoint{Locator: "addp://engine/5/path/business/roads?type=table", DataType: "table", Representation: "native"},
			Target: commonClient.TransferExecutionEndpoint{ParentLocator: "addp-infra://object/manager/tenant_7/export/manager/session?type=prefix",
				Name: "roads.gdb.zip", DataType: "table", Representation: "encoded", Format: "filegdb", Policy: map[string]any{"apply_mode": "replace"}},
		},
	}
	service.SetExportExecutionSourceResolver(roleExportSourceResolverFunc(func(_ context.Context, owner string, tenant uint, ref commonClient.TransferExportSessionReference, digest string) (*commonClient.ExportExecutionSource, error) {
		wantDigest, err := commonClient.ExportRequestDigest(req)
		if err != nil || digest != wantDigest || owner != "manager" || tenant != 7 || ref != *req.ExportSession {
			t.Fatal("Transfer did not check the exact owner request")
		}
		return &commonClient.ExportExecutionSource{TenantID: tenant, UserID: 11}, nil
	}))
	if _, err := service.CreateAdHocExecution(t.Context(), req, "manager", 7); !errors.Is(err, commonAPI.ErrForbidden) {
		t.Fatalf("archive without frozen actor was accepted: %v", err)
	}
	req.FileGDBActor = &commonClient.FileGDBExportActor{PrincipalID: 11, TenantMembershipID: 12, AuthorizationVersion: 3}
	result, err := service.CreateAdHocExecution(t.Context(), req, "manager", 7)
	if err != nil {
		t.Fatal(err)
	}
	record, err := repo.GetByExecutionID(t.Context(), result.ExecutionID, 7)
	if err != nil {
		t.Fatal(err)
	}
	if record.ActorPrincipalID == nil || *record.ActorPrincipalID != 11 || record.ActorTenantMembershipID == nil ||
		*record.ActorTenantMembershipID != 12 || record.IssuedAuthorizationVersion == nil || *record.IssuedAuthorizationVersion != 3 ||
		record.ExecutionAuthorizationID != nil || record.Status != commonExecution.ExecutionStatusPending {
		t.Fatal("pending record did not retain exact actor and admission state")
	}
	if claimed, lease, err := service.taskRepo.ClaimNextBoundedExecution(t.Context(), "filegdb-worker", time.Minute, &repository.BoundedCursor{}, allowFixtureClaim); err != nil || claimed != nil || lease != nil {
		t.Fatalf("unbound FileGDB export reached the worker: %#v %#v %v", claimed, lease, err)
	}
}

func TestTargetOverridableTaskUsesDefaultWithoutExecutionInput(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	taskService := NewTaskService(db, nil, nil)
	task, err := taskService.CreateTask(context.Background(), &models.CreateTaskRequest{
		Name: "overridable-copy", TaskType: commonExecution.TaskTypeSync,
		Config: validOverridableTargetTransferTaskConfig(),
	}, 7, 9)
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	if !task.AutoScanMetadata {
		t.Fatalf("target-overridable task must retain its default metadata scan policy: %#v", task)
	}
	execution, err := taskService.StartTask(transferTestUserOrigin(), task.ID, 7, 9)
	if err != nil {
		t.Fatalf("StartTask() error = %v", err)
	}
	if execution.Status != commonExecution.ExecutionStatusPending {
		t.Fatalf("default-target execution = %#v", execution)
	}
	var persisted commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", execution.ExecutionID).First(&persisted).Error; err != nil {
		t.Fatalf("query default-target execution: %v", err)
	}
	if _, exists := persisted.Metadata["execution_inputs"]; exists {
		t.Fatalf("default-target execution unexpectedly persisted overrides: %#v", persisted.Metadata)
	}
}

func TestTargetOverrideRequiresOrchestratorParent(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	taskService := NewTaskService(db, nil, nil)
	task, err := taskService.CreateTask(context.Background(), &models.CreateTaskRequest{
		Name: "overridable-copy", TaskType: commonExecution.TaskTypeSync,
		Config: validOverridableTargetTransferTaskConfig(),
	}, 7, 9)
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	parameters := map[string]interface{}{"target_locator": "addp://engine/9/path/public/staging?type=table"}
	if _, err := taskService.StartTaskWithExecutionParameters(
		context.Background(), task.ID, 7, 9, commonExecution.TriggerTypeManual,
		commonExecution.ModuleTransfer, nil, "", parameters,
	); err == nil || !strings.Contains(err.Error(), "Orchestrator parent") {
		t.Fatalf("StartTaskWithExecutionParameters() error = %v, want Orchestrator parent rejection", err)
	}
	parentExecutionID := uuid.NewString()
	owner, token, until := "orchestrator-worker", uuid.NewString(), time.Now().Add(time.Minute)
	dispatch, err := commonExecution.NewTransferDispatch(commonExecution.Lease{TenantID: 7, ExecutionID: parentExecutionID, Attempt: 1}, "scheduled", "load", task.ID, parameters)
	if err != nil {
		t.Fatal(err)
	}
	actorPrincipalID, actorMembershipID, authorizationVersion := int64(91), int64(92), int64(3)
	if err := db.Create(&commonExecution.TaskExecution{
		CurrentStep: &dispatch.StepID, Metadata: executiontest.TransferStep(dispatch, "dispatching", ""), TenantID: 7, ExecutionID: parentExecutionID, Module: commonExecution.ModuleOrchestrator,
		TaskType: commonExecution.TaskTypeOrchestration, Source: commonExecution.ModuleOrchestrator,
		Status: commonExecution.ExecutionStatusRunning, ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
		TriggerType: commonExecution.TriggerTypeScheduled,
		Attempt:     1, LeaseOwner: &owner, LeaseToken: &token, LeaseExpiresAt: &until,
		TriggeredBy: func() *int { v := int(actorPrincipalID); return &v }(), ActorPrincipalID: &actorPrincipalID, ActorTenantMembershipID: &actorMembershipID,
		IssuedAuthorizationVersion: &authorizationVersion,
	}).Error; err != nil {
		t.Fatalf("create Orchestrator parent execution: %v", err)
	}
	for _, invalid := range []map[string]any{nil, {"target_locator": "addp://engine/9/path/public/wrong?type=table"}} {
		if run, err := taskService.StartTaskWithExecutionParameters(t.Context(), task.ID, 7, 9, "scheduled", "orchestrator", &parentExecutionID, dispatch.ID, invalid); run != nil || !errors.Is(err, commonAPI.ErrForbidden) {
			t.Fatalf("altered target admitted: %v", err)
		}
	}
	execution, err := taskService.StartTaskWithExecutionParameters(
		context.Background(), task.ID, 7, 9, commonExecution.TriggerTypeScheduled,
		commonExecution.ModuleOrchestrator, &parentExecutionID, dispatch.ID,
		parameters,
	)
	if err != nil {
		t.Fatalf("StartTaskWithContext() error = %v", err)
	}
	if execution.Status != commonExecution.ExecutionStatusPending {
		t.Fatalf("target-override execution = %#v", execution)
	}
	var persistedExecution commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", execution.ExecutionID).First(&persistedExecution).Error; err != nil {
		t.Fatalf("query managed execution parent: %v", err)
	}
	if persistedExecution.TriggerType != commonExecution.TriggerTypeScheduled {
		t.Fatal("scheduled dispatch lost parent trigger")
	}
	if persistedExecution.ParentExecutionID == nil || *persistedExecution.ParentExecutionID != parentExecutionID {
		t.Fatalf("parent_execution_id = %v, want %s", persistedExecution.ParentExecutionID, parentExecutionID)
	}
	if persistedExecution.TriggeredBy == nil || *persistedExecution.TriggeredBy != int(actorPrincipalID) || persistedExecution.ActorPrincipalID == nil || *persistedExecution.ActorPrincipalID != actorPrincipalID {
		t.Fatal("Orchestrator child lost the verified human initiator")
	}
	targetConfig := persistedExecution.ExecutionConfig["target"].(map[string]interface{})
	if targetConfig["parent_locator"] != "addp://engine/9/path/public?type=schema" || targetConfig["name"] != "staging" {
		t.Fatalf("frozen effective target = %#v", targetConfig)
	}
	if inputs := persistedExecution.Metadata["execution_inputs"].(map[string]interface{}); inputs["target_locator"] != parameters["target_locator"] {
		t.Fatalf("frozen execution inputs = %#v", inputs)
	}
}

func TestCreateTaskRejectsQueryLanguageOutsideSourceCapability(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	taskService := NewTaskService(db, nil, nil)
	taskService.SetEngineDescriptorLookup(enginetest.Descriptors(planner.StaticEngineResolver{
		1: {Type: "postgresql", EngineID: 1},
	}))

	_, err := taskService.CreateTask(context.Background(), &models.CreateTaskRequest{
		Name: "invalid-query-language", TaskType: commonExecution.TaskTypeSync,
		Config: func() map[string]interface{} {
			config := validOverridableTargetTransferTaskConfig()
			config["source"].(map[string]interface{})["query"] = map[string]interface{}{
				"language": "mql", "statement": `{"aggregate":"entries","pipeline":[]}`,
			}
			config["source"].(map[string]interface{})["locator"] = "addp://engine/1/path/public/entries?type=table"
			return config
		}(),
	}, 7, 9)
	if !errors.Is(err, ErrInvalidTaskConfig) || !strings.Contains(err.Error(), `does not support language "mql"`) {
		t.Fatalf("CreateTask() error = %v, want query capability rejection", err)
	}
}

func TestTransferTaskExecutionContractDeclaresStableOutputsForFixedTarget(t *testing.T) {
	contract := TransferTaskExecutionContract(validTableTransferTaskConfig())
	inputProperties, ok := contract.InputSchema["properties"].(map[string]interface{})
	if !ok || len(inputProperties) != 0 {
		t.Fatalf("fixed-target input properties = %#v, want closed empty object", contract.InputSchema["properties"])
	}
	if _, exists := contract.InputSchema["required"]; exists {
		t.Fatalf("fixed-target input schema unexpectedly requires parameters: %#v", contract.InputSchema)
	}
	assertTransferStableOutputContract(t, contract)
}

func TestTransferTaskExecutionContractDeclaresOptionalTargetOverrideWithDefault(t *testing.T) {
	contract := TransferTaskExecutionContract(validOverridableTargetTransferTaskConfig())
	inputProperties, ok := contract.InputSchema["properties"].(map[string]interface{})
	if !ok || inputProperties["target_locator"] == nil {
		t.Fatalf("target-override input properties = %#v, want target_locator", contract.InputSchema["properties"])
	}
	if _, required := contract.InputSchema["required"]; required {
		t.Fatalf("target override must be optional: %#v", contract.InputSchema)
	}
	if contract.InputDefaults["target_locator"] != "addp://engine/2/path/public/default_target?type=table" {
		t.Fatalf("target override default = %#v", contract.InputDefaults["target_locator"])
	}
	if contract.InputUISchema["target_locator"].(map[string]interface{})["order"] != 0 {
		t.Fatalf("target override UI schema = %#v", contract.InputUISchema)
	}
	assertTransferStableOutputContract(t, contract)
}

func assertTransferStableOutputContract(t *testing.T, contract taskprovider.ExecutionContract) {
	t.Helper()
	properties, ok := contract.OutputSchema["properties"].(map[string]interface{})
	if !ok {
		t.Fatalf("output properties = %#v, want object", contract.OutputSchema["properties"])
	}
	for _, name := range []string{"execution_id", "target_locator", "row_count"} {
		if properties[name] == nil {
			t.Fatalf("output properties missing %s: %#v", name, properties)
		}
	}
	required, ok := contract.OutputSchema["required"].([]interface{})
	if !ok || len(required) != 3 {
		t.Fatalf("output required = %#v, want three stable outputs", contract.OutputSchema["required"])
	}
}

func TestTargetOverridableTaskAcceptsTaskOwnedScheduleAndScan(t *testing.T) {
	taskService := NewTaskService(newTransferTaskServiceTestDB(t), nil, nil)
	taskService.SetTaskSubjectAuthorizer(scheduleAuthorizerFunc(validScheduleTestSubject))
	task, err := taskService.CreateTask(scheduleTestContext("9"), &models.CreateTaskRequest{
		Name: "scheduled-overridable", TaskType: commonExecution.TaskTypeSync,
		Config: validOverridableTargetTransferTaskConfig(), Schedule: "0 0 * * * *",
		Enabled: boolPtr(true), AutoScanMetadata: boolPtr(true),
	}, 7, 9)
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	if !task.Enabled || !task.AutoScanMetadata || task.Schedule == "" {
		t.Fatalf("scheduled target-overridable task = %#v", task)
	}
}

func TestValidateNewTaskConfigAcceptsPostgreSQLCDCAfterDataPlaneIsAvailable(t *testing.T) {
	if err := validateNewTaskConfig(validPostgreSQLCDCTaskConfig(), 1000); err != nil {
		t.Fatalf("PostgreSQL CDC task config rejected: %v", err)
	}
}

func TestBusinessRecoveryRechecksOriginalSubject(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	s := NewTaskService(db, nil, nil)
	config := validPostgreSQLCDCTaskConfig()
	config["source"].(map[string]interface{})["locator"] = "addp://engine/12/path/business/orders?type=table"
	task := models.TransferTask{ID: 4, TenantID: 7, Name: "existing", ApplyIdentity: "aa0bcdef-1234-1234-1234-123456789abc", TaskType: "sync", Config: config, DesiredState: models.TaskDesiredStatePaused}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	digest, err := task.DefinitionAuthorizationHash()
	if err != nil {
		t.Fatal(err)
	}
	r := models.CaptureResource{ID: 2, TenantID: 7, TaskID: 4, Generation: 3, SourceType: models.CaptureSourceMySQL, SourcePrincipalID: 6, SourceMembershipID: 8, SourceDefinitionHash: digest, SourceEngineID: 12}
	calls := 0
	s.SetCDCSourceAuthorizer(func(ctx context.Context, tenant, id uint, req commonClient.CDCCaptureSourceRequest) (*commonClient.CDCCaptureSourceConnection, error) {
		calls++
		if tenant != 7 || id != 4 || req.UserCredential != "" || req.Generation != 3 || req.CaptureID != 2 || req.ApplyIdentity != task.ApplyIdentity {
			t.Fatal("wrong source binding")
		}
		if calls == 2 {
			return nil, &commonClient.SystemAPIError{StatusCode: http.StatusForbidden}
		}
		return &commonClient.CDCCaptureSourceConnection{EngineID: 12, Provider: "mysql", Subject: commonClient.CDCCaptureSubject{PrincipalID: 6, MembershipID: 8, DefinitionHash: digest}}, nil
	})
	if _, err := s.AuthorizeBusinessRecovery(t.Context(), &r); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthorizeBusinessRecovery(t.Context(), &r); !errors.Is(err, commonAPI.ErrForbidden) {
		t.Fatal(err)
	}
	if err := db.Model(&task).Update("desired_state", "stopped").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.AuthorizeBusinessRecovery(t.Context(), &r); !errors.Is(err, commonAPI.ErrForbidden) || calls != 2 {
		t.Fatalf("stopped recovery %v %d", err, calls)
	}
}

func TestTaskServiceAcceptsMySQLCDCThroughDatabaseCDCParser(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	taskSvc := NewTaskService(db, nil, nil)
	taskSvc.SetEngineDescriptorLookup(enginetest.Descriptors(planner.StaticEngineResolver{
		12: {Type: "mysql", EngineID: 12},
		20: {Type: "postgresql", EngineID: 20},
	}))
	config := validPostgreSQLCDCTaskConfig()
	config["source"].(map[string]interface{})["locator"] = "addp://engine/12/path/business/orders?type=table"
	task, err := taskSvc.CreateTask(context.Background(), &models.CreateTaskRequest{
		Name: "mysql-cdc", TaskType: commonExecution.TaskTypeSync, Config: config,
	}, 7, 9)
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	if task.ID == 0 || task.DesiredState != models.TaskDesiredStateStopped {
		t.Fatalf("created MySQL CDC task = %#v", task)
	}
}

func TestValidateNewTaskConfigRequiresExplicitRecordFailurePolicy(t *testing.T) {
	if err := validateNewTaskConfig(validContinuousTaskConfig(), 1000); err != nil {
		t.Fatalf("explicit block policy rejected: %v", err)
	}
	missing := validContinuousTaskConfig()
	delete(missing["runtime"].(map[string]interface{}), "record_failure")
	if err := validateNewTaskConfig(missing, 1000); err == nil {
		t.Fatal("missing record_failure policy was accepted")
	}
	deadLetter := validContinuousTaskConfig()
	deadLetter["runtime"].(map[string]interface{})["record_failure"] = map[string]interface{}{"mode": "dead_letter"}
	if err := validateNewTaskConfig(deadLetter, 1000); err != nil {
		t.Fatalf("explicit dead_letter policy rejected: %v", err)
	}
}

func TestReplayTaskCreatesIndependentExecutionWithoutChangingOwnerTask(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	lastExecutionID := "owner-continuous-execution"
	lastExecutionStatus := commonExecution.ExecutionStatusRunning
	task := &models.TransferTask{
		TenantID: 7, Name: "orders continuous", TaskType: commonExecution.TaskTypeSync,
		Config: validContinuousTaskConfig(), BatchSize: 1000, Status: models.TaskStatusRunning,
		DesiredState: models.TaskDesiredStateRunning, Progress: 42,
		LastExecutionID: &lastExecutionID, LastExecutionStatus: &lastExecutionStatus,
	}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	engine := &fakeReplayTaskExecutionEngine{}
	executionService := NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db))
	taskService := NewTaskService(db, engine, nil)
	taskService.SetExecutionService(executionService)

	allowed := false
	revokeOnPrepare := false
	taskService.SetTopicReadChecker(func(_ context.Context, _ string, target engineplugin.EngineCatalogPath) error {
		if !engineplugin.IsExactTopicPath(target) {
			t.Fatal("missing topic")
		}
		if !allowed || revokeOnPrepare && engine.applyIdentity != "" {
			return commonClient.ErrManagerPreviewReadDenied
		}
		return nil
	})
	request := models.ReplayTaskRequest{
		Ranges: []models.ReplayOffsetRangeRequest{{Partition: "0", StartOffset: 10, EndOffset: 20}},
		Target: models.ReplayTargetRequest{ParentLocator: "addp://engine/8/path/replay?type=schema&node_id=12", Name: "orders_replay"},
	}
	if got, err := taskService.ReplayTask(transferTestUserOrigin(), task.ID, task.TenantID, 9, request); got != nil || !errors.Is(err, commonAPI.ErrForbidden) || engine.applyIdentity != "" {
		t.Fatalf("denied replay reached retention preparation: %v %v", got, err)
	}
	allowed, revokeOnPrepare = true, true
	if got, err := taskService.ReplayTask(transferTestUserOrigin(), task.ID, task.TenantID, 9, request); got != nil || !errors.Is(err, commonAPI.ErrForbidden) || engine.applyIdentity == "" {
		t.Fatalf("replay accepted after loss during preparation: %v %v", got, err)
	}
	revokeOnPrepare = false
	execution, err := taskService.ReplayTask(transferTestUserOrigin(), task.ID, task.TenantID, 9, request)
	if err != nil {
		t.Fatalf("ReplayTask() error = %v", err)
	}
	if execution.Status != models.ExecutionStatusPending {
		t.Fatalf("execution=%#v", execution)
	}
	if engine.applyIdentity == "" || engine.applyIdentity == task.ApplyIdentity {
		t.Fatalf("replay apply identity = %q, owner = %q", engine.applyIdentity, task.ApplyIdentity)
	}

	var reloaded models.TransferTask
	if err := db.First(&reloaded, task.ID).Error; err != nil {
		t.Fatal(err)
	}
	if reloaded.Status != models.TaskStatusRunning || reloaded.DesiredState != models.TaskDesiredStateRunning ||
		reloaded.Progress != 42 || reloaded.LastExecutionID == nil || *reloaded.LastExecutionID != lastExecutionID ||
		reloaded.LastExecutionStatus == nil || *reloaded.LastExecutionStatus != lastExecutionStatus {
		t.Fatalf("owner task was changed by replay: %#v", reloaded)
	}
}

type fakeReplayTaskExecutionEngine struct {
	applyIdentity string
}

func (e *fakeReplayTaskExecutionEngine) ExecuteExecution(context.Context, uint) error { return nil }

func (e *fakeReplayTaskExecutionEngine) PrepareReplayExecution(_ context.Context, _ uint, taskConfig map[string]interface{}, request ReplayExecutionRequest, executionApplyIdentity string) (*ReplayExecutionPreparation, error) {
	e.applyIdentity = executionApplyIdentity
	return &ReplayExecutionPreparation{
		ExecutionConfig: models.JSONMap{
			"task_config": taskConfig,
			"replay": map[string]interface{}{
				"version": ReplayExecutionVersion, "ranges": request.Ranges,
				"target": request.Target, "apply_identity": executionApplyIdentity,
			},
		},
		Metadata: models.JSONMap{"replay": map[string]interface{}{"status": "pending"}},
	}, nil
}

func TestCreateTaskPersistsNextRunAtWhenEnabled(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	taskSvc := NewTaskService(db, nil, nil)
	taskSvc.SetTaskSubjectAuthorizer(scheduleAuthorizerFunc(validScheduleTestSubject))
	task, err := taskSvc.CreateTask(scheduleTestContext("9"), &models.CreateTaskRequest{
		Name:     "scheduled",
		TaskType: commonExecution.TaskTypeSync,
		Config:   validTableTransferTaskConfig(),
		Schedule: "0 */5 * * * *",
		Enabled:  boolPtr(true),
	}, 7, 9)
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	if !task.Enabled || task.NextRunAt == nil {
		t.Fatalf("task enabled/next_run_at = %v/%v, want true/non-nil", task.Enabled, task.NextRunAt)
	}
	if _, err := uuid.Parse(task.ApplyIdentity); err != nil {
		t.Fatalf("task apply_identity = %q, want generated UUID", task.ApplyIdentity)
	}
}

func TestCreateTaskKeepsScheduledTaskDisabledWithoutNextRunAt(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	taskSvc := NewTaskService(db, nil, nil)

	taskSvc.SetTaskSubjectAuthorizer(scheduleAuthorizerFunc(validScheduleTestSubject))
	task, err := taskSvc.CreateTask(scheduleTestContext("9"), &models.CreateTaskRequest{
		Name:     "scheduled-disabled",
		TaskType: commonExecution.TaskTypeSync,
		Config:   validTableTransferTaskConfig(),
		Schedule: "0 */5 * * * *",
		Enabled:  boolPtr(false),
	}, 7, 9)
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	if task.Enabled || task.NextRunAt != nil {
		t.Fatalf("task enabled/next_run_at = %v/%v, want false/nil", task.Enabled, task.NextRunAt)
	}
}

func TestUpdateTaskClearsNextRunAtWhenScheduleRemoved(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	taskSvc := NewTaskService(db, nil, nil)

	taskSvc.SetTaskSubjectAuthorizer(scheduleAuthorizerFunc(validScheduleTestSubject))
	task, err := taskSvc.CreateTask(scheduleTestContext("9"), &models.CreateTaskRequest{
		Name:     "scheduled",
		TaskType: commonExecution.TaskTypeSync,
		Config:   validTableTransferTaskConfig(),
		Schedule: "0 */5 * * * *",
		Enabled:  boolPtr(true),
	}, 7, 9)
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}

	updated, err := taskSvc.UpdateTask(context.Background(), task.ID, 7, &models.UpdateTaskRequest{
		Schedule: strPtr(""),
	})
	if err != nil {
		t.Fatalf("UpdateTask() error = %v", err)
	}
	if updated.Enabled || updated.NextRunAt != nil {
		t.Fatalf("updated enabled/next_run_at = %v/%v, want false/nil", updated.Enabled, updated.NextRunAt)
	}
}

func TestCreateTaskRejectsMissingTaskType(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	taskSvc := NewTaskService(db, nil, nil)

	_, err := taskSvc.CreateTask(context.Background(), &models.CreateTaskRequest{
		Name:   "missing-task-type",
		Config: validTableTransferTaskConfig(),
	}, 7, 9)
	if err == nil {
		t.Fatal("CreateTask() error = nil, want unsupported task_type")
	}
	if !errors.Is(err, ErrUnsupportedTaskType) {
		t.Fatalf("CreateTask() error = %v, want ErrUnsupportedTaskType", err)
	}
}

func TestStartTaskRejectsPersistedNonSyncTaskType(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	taskSvc := NewTaskService(db, nil, nil)

	task := models.TransferTask{
		TenantID:  7,
		Name:      "legacy",
		TaskType:  "import",
		Config:    validTableTransferTaskConfig(),
		BatchSize: 100,
		Status:    models.TaskStatusIdle,
	}
	if err := db.Create(&task).Error; err != nil {
		t.Fatalf("create legacy task: %v", err)
	}

	_, err := taskSvc.StartTask(transferTestUserOrigin(), task.ID, 7, 9)
	if err == nil {
		t.Fatal("StartTask() error = nil, want unsupported task_type")
	}
	if !errors.Is(err, ErrUnsupportedTaskType) {
		t.Fatalf("StartTask() error = %v, want ErrUnsupportedTaskType", err)
	}
}

func checkContinuousInitialization(t *testing.T, taskSvc *TaskService, db *gorm.DB, ctx context.Context, id uint) {
	t.Helper()
	initialized, waits := false, 0
	taskSvc.SetInitialProtectionSync(func(_ context.Context, tenant int64) (bool, error) {
		if tenant != 7 {
			t.Fatalf("unexpected tenant %d", tenant)
		}
		return initialized, nil
	}, func(context.Context, int64) error {
		waits++
		return nil
	})
	if got, err := taskSvc.StartTask(ctx, id, 7, 9); got != nil || !errors.Is(err, dataprotection.ErrNotReady) || waits != 1 {
		t.Fatalf("uninitialized start: %v %v waits=%d", got, err, waits)
	}
	var pending int64
	if err := db.Model(&commonExecution.TaskExecution{}).Count(&pending).Error; err != nil || pending != 0 {
		t.Fatalf("premature execution: %d %v", pending, err)
	}
	initialized = true
}

func TestContinuousTaskLifecycleIsAtomicWithoutAsynqQueue(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	taskSvc := NewTaskService(db, nil, nil)
	taskSvc.SetExecutionService(NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db)))
	task, err := taskSvc.CreateTask(context.Background(), &models.CreateTaskRequest{
		Name: "continuous", TaskType: commonExecution.TaskTypeSync, Config: validContinuousTaskConfig(),
	}, 7, 9)
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	if task.DesiredState != models.TaskDesiredStateStopped {
		t.Fatalf("initial desired_state = %q", task.DesiredState)
	}
	allowed := false
	taskSvc.SetTopicReadChecker(func(_ context.Context, _ string, target engineplugin.EngineCatalogPath) error {
		if !engineplugin.IsExactTopicPath(target) {
			t.Fatalf("wrong topic: %v", target)
		}
		if !allowed {
			return commonClient.ErrManagerPreviewReadDenied
		}
		return nil
	})
	if got, err := taskSvc.StartTask(transferTestUserOrigin(), task.ID, 7, 9); got != nil || !errors.Is(err, commonAPI.ErrForbidden) {
		t.Fatalf("unauthorized start: %v %v", got, err)
	}
	allowed = true
	checkContinuousInitialization(t, taskSvc, db, transferTestUserOrigin(), task.ID)
	first, err := taskSvc.StartTask(transferTestUserOrigin(), task.ID, 7, 9)
	if err != nil {
		t.Fatalf("StartTask() error = %v", err)
	}
	if first.Status != models.ExecutionStatusPending {
		t.Fatalf("start execution status = %q", first.Status)
	}
	if err := taskSvc.PauseTask(context.Background(), task.ID, 7); err != nil {
		t.Fatalf("PauseTask() error = %v", err)
	}
	var cancelled commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", first.ExecutionID).First(&cancelled).Error; err != nil {
		t.Fatalf("load cancelled execution: %v", err)
	}
	if cancelled.Status != commonExecution.ExecutionStatusCancelled || cancelled.Metadata["stop_reason"] != "paused" {
		t.Fatalf("cancelled execution = status=%q metadata=%#v", cancelled.Status, cancelled.Metadata)
	}
	resumer := commonExecution.WithUserOrigin(context.Background(), authtest.NewTenantUserAuthContext("7", "10", nil))
	allowed = false
	if got, err := taskSvc.ResumeTask(resumer, task.ID, 7, 10); got != nil || !errors.Is(err, commonAPI.ErrForbidden) {
		t.Fatalf("unauthorized resume: %v %v", got, err)
	}
	allowed = true
	second, err := taskSvc.ResumeTask(resumer, task.ID, 7, 10)
	if err != nil {
		t.Fatalf("ResumeTask() error = %v", err)
	}
	if second == nil || second.ExecutionID == first.ExecutionID {
		t.Fatalf("resume execution = %#v, first=%s", second, first.ExecutionID)
	}
	if err := taskSvc.StopTask(context.Background(), task.ID, 7, models.StopTaskRequest{}); err != nil {
		t.Fatalf("StopTask() error = %v", err)
	}
	stored, err := taskSvc.GetTask(context.Background(), task.ID, 7)
	if err != nil {
		t.Fatalf("GetTask() error = %v", err)
	}
	if stored.DesiredState != models.TaskDesiredStateStopped {
		t.Fatalf("final desired_state = %q", stored.DesiredState)
	}
}

func TestPostgreSQLCDCTaskStartsCaptureBeforeRuntimeAndResumesGeneration(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	control := &fakeCaptureControl{}
	taskSvc := NewTaskService(db, nil, nil)
	taskSvc.SetEngineDescriptorLookup(enginetest.Descriptors(planner.StaticEngineResolver{
		12: {Type: "postgresql", EngineID: 12},
		20: {Type: "postgresql", EngineID: 20, EngineVersion: 1},
	}))
	taskSvc.SetCaptureControl(control)
	taskSvc.SetExecutionService(NewExecutionService(db, commonExecution.NewTaskExecutionRepository(db)))
	task, err := taskSvc.CreateTask(context.Background(), &models.CreateTaskRequest{
		Name: "cdc", TaskType: commonExecution.TaskTypeSync, Config: validPostgreSQLCDCTaskConfig(), BatchSize: 100,
	}, 7, 9)
	if err != nil {
		t.Fatalf("CreateTask() error = %v", err)
	}
	starter := authtest.NewTenantUserAuthContext("7", "9", []string{"transfer.task.execute"})
	startCtx := WithTaskAuthorizationToken(WithProtectionAuthContext(commonExecution.WithUserOrigin(context.Background(), starter), starter), "addp_at_origin")
	revoked := false
	taskSvc.SetCDCSourceAuthorizer(func(_ context.Context, tenant, id uint, req commonClient.CDCCaptureSourceRequest) (*commonClient.CDCCaptureSourceConnection, error) {
		if tenant != 7 || id != task.ID || req.ApplyIdentity != task.ApplyIdentity {
			t.Fatal("source check was not tied to the saved task")
		}
		if control.startCalls == 0 {
			if req.UserCredential != "addp_at_origin" || req.CaptureID != 0 || req.Generation != 0 {
				t.Fatal("initial source check did not use the starter credential")
			}
		} else if req.UserCredential != "" || req.CaptureID != control.resource.ID || req.Generation != control.resource.Generation {
			t.Fatal("resume did not use the stored capture binding")
		}
		if revoked {
			return nil, &commonClient.SystemAPIError{StatusCode: http.StatusForbidden}
		}
		return &commonClient.CDCCaptureSourceConnection{EngineID: 12, Provider: "postgresql",
			Subject: commonClient.CDCCaptureSubject{PrincipalID: 9, MembershipID: 90, DefinitionHash: req.DefinitionHash}}, nil
	})
	if err := db.AutoMigrate(&models.CDCTargetApproval{}); err != nil {
		t.Fatal(err)
	}
	target, err := cdcTargetBinding(task)
	if err != nil {
		t.Fatal(err)
	}
	target.EngineVersion = 1
	denied := func(label string) {
		t.Helper()
		if _, err := taskSvc.StartTask(startCtx, task.ID, 7, 9); !errors.Is(err, commonAPI.ErrForbidden) || control.startCalls != 0 || control.resumeCalls != 0 {
			t.Fatalf("%s start error=%v control=%+v", label, err, control)
		}
	}
	denied("missing approval")
	approval := models.CDCTargetApproval{CDCTargetBinding: target, ApproverID: 9, ApprovedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Hour)}
	if err := db.Create(&approval).Error; err != nil {
		t.Fatal(err)
	}
	denied("same principal")
	approval.ApproverID = 10
	approval.EngineVersion = 2
	if err := db.Save(&approval).Error; err != nil {
		t.Fatal(err)
	}
	denied("engine revision changed")
	approval.EngineVersion = 1
	approval.DefinitionHash = "changed"
	if err := db.Save(&approval).Error; err != nil {
		t.Fatal(err)
	}
	denied("definition changed")
	approval.DefinitionHash = target.DefinitionHash
	now := time.Now().UTC()
	approval.RevokedAt = &now
	if err := db.Save(&approval).Error; err != nil {
		t.Fatal(err)
	}
	denied("revoked")
	approval.RevokedAt = nil
	approval.ExpiresAt = now
	if err := db.Save(&approval).Error; err != nil {
		t.Fatal(err)
	}
	denied("expired")
	approval.ExpiresAt = now.Add(time.Hour)
	if err := db.Save(&approval).Error; err != nil {
		t.Fatal(err)
	}
	checkContinuousInitialization(t, taskSvc, db, startCtx, task.ID)
	if control.startCalls != 0 {
		t.Fatal("uninitialized task started capture")
	}
	first, err := taskSvc.StartTask(startCtx, task.ID, 7, 9)
	if err != nil {
		t.Fatalf("StartTask() error = %v", err)
	}
	if first == nil || control.startCalls != 1 || control.resumeCalls != 0 {
		t.Fatalf("first start execution=%#v capture=%+v", first, control)
	}
	if err := taskSvc.PauseTask(context.Background(), task.ID, 7); err != nil {
		t.Fatalf("PauseTask() error = %v", err)
	}
	operator := authtest.NewTenantUserAuthContext("7", "10", []string{"transfer.task.execute"})
	resumeCtx := WithTaskAuthorizationToken(WithProtectionAuthContext(commonExecution.WithUserOrigin(context.Background(), operator), operator), "addp_at_operator")
	revoked = true
	if execution, err := taskSvc.ResumeTask(resumeCtx, task.ID, 7, 10); !errors.Is(err, commonAPI.ErrForbidden) || execution != nil || control.resumeCalls != 0 {
		t.Fatalf("revoked origin must fail before any capture resume: execution=%v error=%v calls=%d", execution, err, control.resumeCalls)
	}
	revoked = false
	second, err := taskSvc.ResumeTask(resumeCtx, task.ID, 7, 10)
	if err != nil {
		t.Fatalf("ResumeTask() error = %v", err)
	}
	if second == nil || control.startCalls != 1 || control.resumeCalls != 1 {
		t.Fatalf("resume execution=%#v capture=%+v", second, control)
	}
	var resumed commonExecution.TaskExecution
	if err := db.Where("execution_id = ?", second.ExecutionID).First(&resumed).Error; err != nil {
		t.Fatal(err)
	}
	if resumed.TriggeredBy == nil || *resumed.TriggeredBy != 10 || resumed.ActorPrincipalID == nil || *resumed.ActorPrincipalID != 10 {
		t.Fatal("manual resume reused the original initiator")
	}
}

func TestPostgreSQLCDCSchemaBlockedTaskCannotStartOrResume(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	control := &fakeCaptureControl{resource: &models.CaptureResource{Status: models.CaptureStatusRunning}}
	task := &models.TransferTask{
		TenantID: 7, Name: "blocked cdc", TaskType: commonExecution.TaskTypeSync,
		Config: validPostgreSQLCDCTaskConfig(), BatchSize: 100,
		Status: models.TaskStatusBlocked, DesiredState: models.TaskDesiredStateRunning,
	}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	taskSvc := NewTaskService(db, nil, nil)
	taskSvc.SetCaptureControl(control)
	for name, start := range map[string]func() error{
		"start": func() error {
			_, err := taskSvc.StartTask(transferTestUserOrigin(), task.ID, 7, 9)
			return err
		},
		"resume": func() error {
			_, err := taskSvc.ResumeTask(transferTestUserOrigin(), task.ID, 7, 9)
			return err
		},
		"pause": func() error {
			return taskSvc.PauseTask(context.Background(), task.ID, 7)
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := start(); !errors.Is(err, ErrCDCSchemaChangeBlocked) {
				t.Fatalf("error = %v, want ErrCDCSchemaChangeBlocked", err)
			}
		})
	}
	if control.startCalls != 0 || control.resumeCalls != 0 {
		t.Fatalf("blocked task touched capture control: start=%d resume=%d", control.startCalls, control.resumeCalls)
	}
}

func TestPostgreSQLCDCConfigIsImmutableAfterCaptureGenerationCreation(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	task := &models.TransferTask{
		TenantID: 7, Name: "cdc", TaskType: commonExecution.TaskTypeSync,
		Config: validPostgreSQLCDCTaskConfig(), BatchSize: 100, Status: models.TaskStatusIdle,
	}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	control := &fakeCaptureControl{resource: &models.CaptureResource{TaskID: task.ID, TenantID: 7, Status: models.CaptureStatusRunning}}
	taskSvc := NewTaskService(db, nil, nil)
	taskSvc.SetCaptureControl(control)
	config := validPostgreSQLCDCTaskConfig()
	config["target"].(map[string]interface{})["name"] = "other_target"
	if _, err := taskSvc.UpdateTask(context.Background(), task.ID, 7, &models.UpdateTaskRequest{Config: config}); err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("UpdateTask() error = %v, want immutable CDC config", err)
	}
}

func TestListTasksCanRestrictProviderDiscoveryToBounded(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	taskSvc := NewTaskService(db, nil, nil)
	for _, req := range []*models.CreateTaskRequest{
		{Name: "bounded", TaskType: commonExecution.TaskTypeSync, Config: validTableTransferTaskConfig()},
		{Name: "continuous", TaskType: commonExecution.TaskTypeSync, Config: validContinuousTaskConfig()},
	} {
		if _, err := taskSvc.CreateTask(context.Background(), req, 7, 9); err != nil {
			t.Fatalf("CreateTask(%s) error = %v", req.Name, err)
		}
	}
	tasks, total, err := taskSvc.ListTasks(context.Background(), 7, &models.ListTasksRequest{
		RuntimeBoundary: "bounded", Page: 1, PageSize: 100,
	})
	if err != nil {
		t.Fatalf("ListTasks() error = %v", err)
	}
	if total != 1 || len(tasks) != 1 || tasks[0].Name != "bounded" {
		t.Fatalf("bounded tasks total=%d items=%#v", total, tasks)
	}
}

func TestStopPostgreSQLCDCRequiresExactTaskNameAndCleansCapture(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	task := &models.TransferTask{
		TenantID: 7, Name: "订单数据库变更同步", TaskType: commonExecution.TaskTypeSync,
		Config: validPostgreSQLCDCTaskConfig(), Status: models.TaskStatusIdle, DesiredState: models.TaskDesiredStatePaused,
	}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	control := &fakeCaptureControl{}
	taskSvc := NewTaskService(db, nil, nil)
	taskSvc.SetCaptureControl(control)
	if err := taskSvc.StopTask(context.Background(), task.ID, 7, models.StopTaskRequest{Confirmed: true, ConfirmationText: "错误名称"}); !errors.Is(err, ErrCDCStopConfirmationRequired) {
		t.Fatalf("StopTask() error = %v", err)
	}
	if control.stopCalls != 0 {
		t.Fatalf("capture cleanup called before confirmation: %d", control.stopCalls)
	}
	if err := taskSvc.StopTask(context.Background(), task.ID, 7, models.StopTaskRequest{Confirmed: true, ConfirmationText: task.Name}); err != nil {
		t.Fatal(err)
	}
	if control.stopCalls != 1 {
		t.Fatalf("capture cleanup calls = %d", control.stopCalls)
	}
}

func TestCDCBufferLossStaysBlockedUntilCaptureStops(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	task := models.TransferTask{TenantID: 7, Name: "blocked", TaskType: commonExecution.TaskTypeSync, Config: validPostgreSQLCDCTaskConfig(),
		Status: models.TaskStatusBlocked, DesiredState: models.TaskDesiredStateRunning,
		CDCBufferLoss: &models.CDCBufferLoss{Generation: 1, Partition: "0", EarliestOffset: 2}}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	control := &fakeCaptureControl{stopErr: errors.New("cleanup unavailable")}
	svc := NewTaskService(db, nil, nil)
	svc.SetCaptureControl(control)
	req := models.StopTaskRequest{Confirmed: true, ConfirmationText: task.Name}
	if err := svc.StopTask(t.Context(), task.ID, 7, req); !errors.Is(err, control.stopErr) {
		t.Fatalf("cleanup failure: %v", err)
	}
	if _, err := svc.ResumeTask(transferTestUserOrigin(), task.ID, 7, 9); !errors.Is(err, repository.ErrCDCBufferPositionLost) {
		t.Fatalf("during cleanup: %v", err)
	}
	control.stopErr = nil
	if err := svc.StopTask(t.Context(), task.ID, 7, req); err != nil {
		t.Fatal(err)
	}
	control.terminal = true
	stored, err := svc.GetTask(t.Context(), task.ID, 7)
	if err != nil || stored.Status != models.TaskStatusIdle || stored.CDCBufferLoss != nil {
		t.Fatalf("current block after cleanup: %+v %v", stored, err)
	}
	if _, err := svc.ResumeTask(transferTestUserOrigin(), task.ID, 7, 9); !errors.Is(err, repository.ErrCaptureTerminal) {
		t.Fatalf("after cleanup: %v", err)
	}
	if control.startCalls != 0 || control.resumeCalls != 0 || control.stopCalls != 2 {
		t.Fatal("unexpected capture calls")
	}
}

func newTransferTaskServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:?cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.Exec("ATTACH DATABASE ':memory:' AS transfer").Error; err != nil {
		t.Fatalf("attach transfer schema: %v", err)
	}
	testpg.EnsureCleanupSQLite(t, db)
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatalf("ensure SQLite execution store: %v", err)
	}
	if err := db.Exec(`
		CREATE TABLE transfer.transfer_tasks (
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
		)
	`).Error; err != nil {
		t.Fatalf("create transfer_tasks table: %v", err)
	}
	if err := db.Exec(`
			CREATE TABLE transfer.schema_change_requests (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				task_id INTEGER NOT NULL,
				tenant_id INTEGER NOT NULL,
				status TEXT NOT NULL,
				detected_at DATETIME NOT NULL
			)
	`).Error; err != nil {
		t.Fatalf("create schema_change_requests table: %v", err)
	}
	if err := db.Exec(`
			CREATE TABLE transfer.runtime_leases (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				task_id INTEGER NOT NULL,
				execution_id TEXT NOT NULL,
				owner_instance_id TEXT NOT NULL DEFAULT '',
				lease_until DATETIME NOT NULL,
				heartbeat_at DATETIME,
				claimed_at DATETIME,
				fencing_token INTEGER NOT NULL DEFAULT 0,
				claim_proof_hash TEXT,
				created_at DATETIME,
				updated_at DATETIME
			)
	`).Error; err != nil {
		t.Fatalf("create runtime_leases table: %v", err)
	}
	return db
}

func boolPtr(v bool) *bool { return &v }

func strPtr(v string) *string { return &v }

func validTableTransferTaskConfig() map[string]interface{} {
	return map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "bounded"},
		"load":    map[string]interface{}{"mode": "snapshot"},
		"source": map[string]interface{}{
			"locator":        "addp://engine/1/path/public/roads?type=table",
			"data_type":      "table",
			"representation": "native",
		},
		"target": map[string]interface{}{
			"parent_locator": "addp://engine/2/path/exports?type=prefix",
			"name":           "roads.csv",
			"data_type":      "table",
			"representation": "encoded",
			"format":         string(format.FormatCSV),
			"policy":         map[string]interface{}{"apply_mode": "replace"},
		},
	}
}

func validOverridableTargetTransferTaskConfig() map[string]interface{} {
	return map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "bounded"},
		"load":    map[string]interface{}{"mode": "snapshot"},
		"source": map[string]interface{}{
			"locator": "addp://engine/1/path/public/source_table?type=table", "data_type": "table", "representation": "native",
		},
		"target": map[string]interface{}{
			"parent_locator": "addp://engine/2/path/public?type=schema", "name": "default_target",
			"data_type": "table", "representation": "native", "override_policy": "existing_table_append",
			"policy": map[string]interface{}{"apply_mode": "append"},
		},
		"transforms": []interface{}{map[string]interface{}{
			"type": "field_mapping", "version": "v1", "mode": "project",
			"fields": []interface{}{map[string]interface{}{
				"source": "person_id", "target": "person_id", "target_type": "string", "nullable": false,
			}},
		}},
	}
}

func validContinuousTaskConfig() map[string]interface{} {
	return map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "continuous", "record_failure": map[string]interface{}{"mode": "block"}},
		"load":    map[string]interface{}{"mode": "incremental", "change_detection": map[string]interface{}{"type": "kafka"}},
		"source": map[string]interface{}{
			"locator": "addp://engine/30/path/orders.events?type=topic", "representation": "native",
			"change_stream": map[string]interface{}{
				"envelope": "record", "encoding": "json", "key": map[string]interface{}{"source": "value", "fields": []interface{}{"id"}},
				"start": map[string]interface{}{"mode": "committed", "initial": "earliest"}, "poll_batch_size": 1000,
			},
		},
		"target": map[string]interface{}{
			"parent_locator": "addp://engine/8/path/public?type=schema", "name": "orders", "data_type": "table", "representation": "native",
			"policy": map[string]interface{}{"apply_mode": "upsert", "keys": []interface{}{"id"}},
		},
		"transforms": []interface{}{map[string]interface{}{
			"type": "field_mapping", "version": "v1", "mode": "project",
			"fields": []interface{}{map[string]interface{}{
				"source": "id", "target": "id", "target_type": "int", "nullable": false,
			}},
		}},
	}
}

func validPostgreSQLCDCTaskConfig() map[string]interface{} {
	return map[string]interface{}{
		"runtime": map[string]interface{}{"boundary": "continuous", "record_failure": map[string]interface{}{"mode": "block"}},
		"load": map[string]interface{}{
			"mode": "incremental", "change_detection": map[string]interface{}{"type": "cdc", "bootstrap": "initial_snapshot"},
		},
		"source": map[string]interface{}{
			"locator": "addp://engine/12/path/public/orders?type=table", "data_type": "table", "representation": "native",
		},
		"target": map[string]interface{}{
			"parent_locator": "addp://engine/20/path/public?type=schema", "name": "orders_cdc", "data_type": "table", "representation": "native",
			"policy": map[string]interface{}{"apply_mode": "upsert_delete", "keys": []interface{}{"id"}},
		},
		"transforms": []interface{}{map[string]interface{}{
			"type": "field_mapping", "version": "v1", "mode": "project",
			"fields": []interface{}{map[string]interface{}{"source": "id", "target": "id", "target_type": "bigint", "nullable": false}},
		}},
	}
}

type fakeCaptureControl struct {
	startCalls  int
	resumeCalls int
	pauseCalls  int
	stopCalls   int
	stopErr     error
	terminal    bool
	resource    *models.CaptureResource
}

func (f *fakeCaptureControl) Start(ctx context.Context, task *models.TransferTask) (*models.CaptureResource, error) {
	f.startCalls++
	f.resource = &models.CaptureResource{ID: 11, Generation: 1, TaskID: task.ID, TenantID: task.TenantID, Status: models.CaptureStatusRunning}
	if admission, ok := repository.CDCSourceAdmissionFromContext(ctx); ok {
		f.resource.SourceEngineID = admission.Connection.EngineID
		f.resource.SourceType = models.CaptureSourceType(admission.Connection.Provider)
		f.resource.SourcePrincipalID = admission.Connection.Subject.PrincipalID
		f.resource.SourceMembershipID = admission.Connection.Subject.MembershipID
		f.resource.SourceDefinitionHash = admission.Connection.Subject.DefinitionHash
	}
	return f.resource, nil
}
func (f *fakeCaptureControl) Pause(context.Context, *models.TransferTask) error {
	f.pauseCalls++
	return nil
}
func (f *fakeCaptureControl) Resume(context.Context, *models.TransferTask) error {
	f.resumeCalls++
	return nil
}
func (f *fakeCaptureControl) Stop(context.Context, *models.TransferTask) error {
	f.stopCalls++
	return f.stopErr
}
func (f *fakeCaptureControl) Get(context.Context, uint, uint) (*models.CaptureResource, error) {
	if f.resource == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return f.resource, nil
}
func (f *fakeCaptureControl) HasStopInitiatedGeneration(context.Context, uint, uint) (bool, error) {
	return f.terminal, nil
}

func transferTestUserOrigin() context.Context {
	return commonExecution.WithUserOrigin(context.Background(), authtest.NewTenantUserAuthContext("7", "9", nil))
}

func TestStartRejectsUnverifiedOriginBeforeCaptureOrExecutionWrite(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	control := &fakeCaptureControl{resource: &models.CaptureResource{Status: models.CaptureStatusRunning}}
	task := &models.TransferTask{TenantID: 7, Name: "origin", TaskType: commonExecution.TaskTypeSync, Config: validPostgreSQLCDCTaskConfig(), BatchSize: 100, Status: models.TaskStatusIdle}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewTaskService(db, nil, nil)
	svc.SetEngineDescriptorLookup(enginetest.Descriptors(planner.StaticEngineResolver{12: {Type: "postgresql", EngineID: 12}, 20: {Type: "postgresql", EngineID: 20}}))
	svc.SetCaptureControl(control)
	for _, userID := range []uint{0, 9} {
		if _, err := svc.StartTask(context.Background(), task.ID, 7, userID); !errors.Is(err, commonAPI.ErrForbidden) {
			t.Fatalf("unverified user accepted: %v", err)
		}
	}
	if _, err := svc.StartTask(transferTestUserOrigin(), task.ID, 7, 10); !errors.Is(err, commonAPI.ErrForbidden) {
		t.Fatalf("conflicting initiator accepted: %v", err)
	}
	if control.startCalls != 0 || control.resumeCalls != 0 {
		t.Fatal("invalid source reached capture control")
	}
	var count int64
	if err := db.Model(&commonExecution.TaskExecution{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("invalid source created executions: %d %v", count, err)
	}
}

func TestBoundedFirstRunWaitsBeforeClaim(t *testing.T) {
	for _, tc := range []struct {
		name             string
		initial, after   bool
		readErr, waitErr error
		wait, ok         bool
	}{
		{name: "already ready", initial: true, ok: true},
		{name: "first sync", after: true, wait: true, ok: true},
		{name: "completed but not initialized", wait: true},
		{name: "deadline", waitErr: context.DeadlineExceeded, wait: true},
		{name: "checkpoint unavailable", readErr: errors.New("read failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTransferTaskServiceTestDB(t)
			s := NewTaskService(db, nil, nil)
			task, err := s.CreateTask(context.Background(), &models.CreateTaskRequest{
				Name: "first", TaskType: commonExecution.TaskTypeSync, Config: validOverridableTargetTransferTaskConfig(),
			}, 7, 9)
			if err != nil {
				t.Fatal(err)
			}
			reads, waits := 0, 0
			s.SetInitialProtectionSync(func(ctx context.Context, tenant int64) (bool, error) {
				if tenant != 7 {
					t.Fatal(tenant)
				}
				reads++
				if reads == 1 {
					return tc.initial, tc.readErr
				}
				return tc.after, nil
			}, func(ctx context.Context, tenant int64) error {
				waits++
				deadline, ok := ctx.Deadline()
				if tenant != 7 || !ok || time.Until(deadline) > 3*time.Second {
					t.Fatal("missing tenant or deadline")
				}
				var count int64
				if err := db.Model(&commonExecution.TaskExecution{}).Count(&count).Error; err != nil || count != 0 {
					t.Fatalf("execution before sync: %v %d", err, count)
				}
				return tc.waitErr
			})
			ex, err := s.StartTask(transferTestUserOrigin(), task.ID, 7, 9)
			if tc.ok && (err != nil || ex == nil) || !tc.ok && (!errors.Is(err, dataprotection.ErrNotReady) || ex != nil) {
				t.Fatalf("execution %v error %v", ex, err)
			}
			wantReads := 1
			if tc.wait && tc.waitErr == nil {
				wantReads++
			}
			if reads != wantReads || (waits == 1) != tc.wait || waits > 1 {
				t.Fatalf("reads %d waits %d", reads, waits)
			}
			var count int64
			if err := db.Model(&commonExecution.TaskExecution{}).Count(&count).Error; err != nil || count > 1 || (count == 1) != tc.ok {
				t.Fatalf("persisted %d err %v", count, err)
			}
		})
	}
}

func allowFixtureClaim(context.Context, *commonExecution.TaskExecution) (*time.Time, error) {
	return nil, nil
}

func (e *fakeReplayTaskExecutionEngine) CheckBoundedClaim(context.Context, *commonExecution.TaskExecution) (*time.Time, error) {
	return nil, nil
}
