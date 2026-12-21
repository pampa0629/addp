package service

import (
	"context"
	"errors"
	"testing"
	"time"

	commonClient "github.com/addp/common/client"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	commonModels "github.com/addp/common/models"
	monitorModels "github.com/addp/monitor/internal/models"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestAlertRuleTargetsOnlyIncludeActiveTaskProviderTypes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:monitor-alert-rule-targets?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		executionID string
		taskType    string
		taskID      string
		name        string
	}{
		{executionID: "sync-43", taskType: commonExecution.TaskTypeSync, taskID: "43", name: "current sync"},
		{executionID: "legacy-17", taskType: "transfer", taskID: "17", name: "legacy transfer"},
	} {
		if err := db.Exec(`INSERT INTO common.task_executions
			(tenant_id, execution_id, module, task_type, source, source_task_id, source_task_name, status, trigger_type, created_at, updated_at)
			VALUES (7, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, row.executionID, commonExecution.ModuleTransfer,
			row.taskType, commonExecution.ModuleTransfer, row.taskID, row.name,
			commonExecution.ExecutionStatusSuccess, commonExecution.TriggerTypeManual).Error; err != nil {
			t.Fatal(err)
		}
	}
	capabilities := commonModels.JSONString(monitorTaskCapabilitiesForTest(
		monitorTaskCapabilityForTest(commonExecution.TaskTypeSync, false),
	))
	service := NewAlertRuleService(db, nil, fakeTaskProviderLister{providers: []*commonModels.TaskProvider{{
		ModuleName: commonExecution.ModuleTransfer, Enabled: true,
		TaskProviderDeclaration: commonModels.TaskProviderDeclaration{Capabilities: &capabilities},
	}}})

	targets, err := service.ListTargets(context.Background(), 7)
	if err != nil {
		t.Fatalf("ListTargets: %v", err)
	}
	if len(targets) != 1 || targets[0].TaskType != commonExecution.TaskTypeSync || targets[0].SourceTaskID != "43" {
		t.Fatalf("targets = %#v, want only transfer/sync/43", targets)
	}
	if err := service.validateAlertRuleTarget(db, 7, commonExecution.ModuleTransfer, "transfer", "17"); !errors.Is(err, ErrAlertRuleInvalid) {
		t.Fatalf("legacy target validation error = %v, want ErrAlertRuleInvalid", err)
	}
	if err := service.validateAlertRuleTarget(db, 7, commonExecution.ModuleTransfer, commonExecution.TaskTypeSync, "43"); err != nil {
		t.Fatalf("current target validation: %v", err)
	}
}

func TestActiveTaskTypesExcludeDisabledAndDeprecatedCapabilities(t *testing.T) {
	activeCapabilities := commonModels.JSONString(monitorTaskCapabilitiesForTest(
		monitorTaskCapabilityForTest(commonExecution.TaskTypeWorkflow, false),
		monitorTaskCapabilityForTest(commonExecution.TaskTypeScript, true),
	))
	disabledCapabilities := commonModels.JSONString(monitorTaskCapabilitiesForTest(
		monitorTaskCapabilityForTest(commonExecution.TaskTypeScan, false),
	))
	service := NewAlertRuleService(nil, nil, fakeTaskProviderLister{providers: []*commonModels.TaskProvider{
		{
			ModuleName: commonExecution.ModuleDevelop, Enabled: true,
			TaskProviderDeclaration: commonModels.TaskProviderDeclaration{Capabilities: &activeCapabilities},
		},
		{
			ModuleName: commonExecution.ModuleMeta, Enabled: false,
			TaskProviderDeclaration: commonModels.TaskProviderDeclaration{Capabilities: &disabledCapabilities},
		},
	}})

	taskTypes, err := service.activeTaskTypes()
	if err != nil {
		t.Fatalf("activeTaskTypes: %v", err)
	}
	if !taskTypes.Contains(commonExecution.ModuleDevelop, commonExecution.TaskTypeWorkflow) {
		t.Fatal("active workflow capability is missing")
	}
	if taskTypes.Contains(commonExecution.ModuleDevelop, commonExecution.TaskTypeScript) {
		t.Fatal("deprecated script capability was included")
	}
	if taskTypes.Contains(commonExecution.ModuleMeta, commonExecution.TaskTypeScan) {
		t.Fatal("disabled provider capability was included")
	}
}

func TestCDCRuleTargetsComeFromCurrentOwnerAndFilterTenantAndCapabilities(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:cdc-current-rule-targets?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err = executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}
	if err = db.Exec(`INSERT INTO common.task_executions (tenant_id,execution_id,module,task_type,source,source_task_id,source_task_name,status,trigger_type,created_at,updated_at) VALUES(7,'cdc-old-bounded','transfer','sync','transfer','71','old bounded','success','manual',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`).Error; err != nil {
		t.Fatal(err)
	}
	capabilities := commonModels.JSONString(monitorTaskCapabilitiesForTest(monitorTaskCapabilityForTest("sync", false)))
	alertService := NewAlertService(db, nil)
	service := NewAlertRuleService(db, alertService, fakeTaskProviderLister{providers: []*commonModels.TaskProvider{{ModuleName: "transfer", Enabled: true, TaskProviderDeclaration: commonModels.TaskProviderDeclaration{Capabilities: &capabilities}}}})
	page := &commonClient.TransferCDCRisks{Items: []commonClient.TransferCDCRiskItem{
		{TenantID: 7, TaskID: 71, TaskName: "current PG", Generation: 1, State: "observing", SourceType: "postgresql"},
		{TenantID: 7, TaskID: 72, TaskName: "current Oracle", Generation: 1, State: "observing", SourceType: "oracle"},
		{TenantID: 8, TaskID: 73, Generation: 1, State: "observing", SourceType: "postgresql"},
		{TenantID: 7, TaskID: 74, Generation: 1, State: "closed", SourceType: "postgresql"},
	}}
	reset := func() { alertService.SetCDCRiskReader(&riskPageReader{pages: []*commonClient.TransferCDCRisks{page}}) }
	reset()
	targets, err := service.ListTargets(context.Background(), 7)
	if err != nil || len(targets) != 2 || !targets[0].CDC || !targets[0].CaptureDelayAvailable || targets[1].CaptureDelayAvailable {
		t.Fatal("current source targets", targets, err)
	}
	reset()
	if err = service.validateTypedAlertRuleTarget(db.WithContext(context.Background()), 7, "transfer", "sync", "72", monitorModels.AlertRuleCDCDelayed); !errors.Is(err, ErrAlertRuleInvalid) {
		t.Fatal("unsupported capture delay admitted", err)
	}
	reset()
	if err = service.validateTypedAlertRuleTarget(db.WithContext(context.Background()), 7, "transfer", "sync", "72", monitorModels.AlertRuleCDCStalled); err != nil {
		t.Fatal("consumer rule refused", err)
	}
}

func TestLatestRootUsesCreationOrderAcrossNodes(t *testing.T) {
	db := alertEvaluationDB(t)
	ctx := t.Context()
	now := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	caps := commonModels.JSONString(monitorTaskCapabilitiesForTest(monitorTaskCapabilityForTest(commonExecution.TaskTypeSync, false)))
	rules := NewAlertRuleService(db, nil, fakeTaskProviderLister{providers: []*commonModels.TaskProvider{{
		ModuleName: commonExecution.ModuleTransfer, Enabled: true,
		TaskProviderDeclaration: commonModels.TaskProviderDeclaration{Capabilities: &caps},
	}}})
	alerts := alertEvaluationService(t, db)
	critical := commonModels.JSONMap{"continuous": map[string]interface{}{"diagnostics": map[string]interface{}{"health": "critical", "checkpoint_health": "healthy"}}}
	// Insert the newest root first so that the older execution has a greater ID.
	insertAlertExecution(t, db, 7, "continuous", "43", "running", critical, nil, now)
	insertAlertExecution(t, db, 7, "obsolete", "43", "failed", nil, nil, now.Add(-time.Minute))
	insertAlertExecution(t, db, 7, "child", "43", "failed", nil, stringPointer("continuous"), now.Add(time.Minute))
	insertAlertExecution(t, db, 8, "other", "43", "success", nil, nil, now.Add(time.Minute))
	insertAlertExecution(t, db, 7, "recovered", "44", "success", nil, nil, now)
	insertAlertExecution(t, db, 7, "old-failure", "44", "failed", nil, nil, now.Add(-time.Minute))
	for _, id := range []string{"43", "44"} {
		if err := db.Create(&monitorModels.AlertRule{
			RuleID: "rule-" + id, TenantID: 7, Name: "failure-" + id, Module: commonExecution.ModuleTransfer, TaskType: commonExecution.TaskTypeSync,
			SourceTaskID: id, RuleType: monitorModels.AlertRuleLastTerminalFailed, FailureThreshold: 1, Severity: monitorModels.AlertSeverityWarning, Enabled: true,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	targets, err := rules.ListTargets(ctx, 7)
	if err != nil || len(targets) != 1 || targets[0].SourceTaskID != "44" {
		t.Errorf("targets=%+v err=%v", targets, err)
	}
	if err := rules.validateAlertRuleTarget(db, 7, commonExecution.ModuleTransfer, commonExecution.TaskTypeSync, "43"); !errors.Is(err, ErrAlertRuleInvalid) {
		t.Errorf("accepted obsolete bounded mode: %v", err)
	}
	signals, err := alerts.evaluateContinuousSignals(ctx, now)
	if err != nil || len(signals) != 1 || signals[0].ExecutionID != "continuous" {
		t.Errorf("continuous=%+v err=%v", signals, err)
	}
	if got, err := alerts.evaluateRuleSignals(ctx); err != nil || len(got) != 0 {
		t.Errorf("obsolete failures=%+v err=%v", got, err)
	}
	// A present JSON null is a marker too. Never fall back to the older failure.
	insertAlertExecution(t, db, 7, "marker", "44", "failed", commonModels.JSONMap{"continuous": nil}, nil, now.Add(time.Minute))
	if err := rules.validateAlertRuleTarget(db, 7, commonExecution.ModuleTransfer, commonExecution.TaskTypeSync, "44"); !errors.Is(err, ErrAlertRuleInvalid) {
		t.Errorf("accepted continuous marker: %v", err)
	}
	// Same timestamp: the larger ID must win the tie.
	insertAlertExecution(t, db, 7, "tie", "43", "failed", nil, nil, now)
	if err := rules.validateAlertRuleTarget(db, 7, commonExecution.ModuleTransfer, commonExecution.TaskTypeSync, "43"); err != nil {
		t.Fatal(err)
	}
	if got, err := alerts.evaluateRuleSignals(ctx); err != nil || len(got) != 1 || got[0].ExecutionID != "tie" {
		t.Errorf("tie=%+v err=%v", got, err)
	}
}
