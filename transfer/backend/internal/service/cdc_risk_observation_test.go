package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/repository"
	"github.com/google/uuid"
)

func TestCDCRisksUseCurrentTaskSamplesWhilePaused(t *testing.T) {
	now := time.Now().UTC()
	executionID := "bb706a62-4256-453e-b471-0dbdbb305c53"
	task := &models.TransferTask{ID: 7, TenantID: 2, DesiredState: models.TaskDesiredStatePaused, LastExecutionID: &executionID}
	at := now.Add(-time.Second).Format(time.RFC3339Nano)
	expires := now.Add(time.Minute).Format(time.RFC3339Nano)
	for _, tc := range []struct {
		status, risk, buffer, sourceWant, bufferWant string
		expired                                      bool
	}{
		{"available", "lost", "lost", "active", "active", false},
		{"missing", "", "available", "active", "clear", false},
		{"available", "reserved", "available", "clear", "clear", false},
		{"available", "extended", "available", "clear", "clear", false},
		{"available", "unreserved", "available", "clear", "clear", false},
		{"unavailable", "", "lost", "unknown", "active", false},
		{"available", "lost", "lost", "unknown", "unknown", true},
	} {
		t.Run(tc.status+tc.risk+tc.buffer+tc.sourceWant, func(t *testing.T) {
			until := expires
			if tc.expired {
				until = now.Add(-time.Millisecond).Format(time.RFC3339Nano)
			}
			resource := &models.CaptureResource{Generation: 3, Status: models.CaptureStatusRunning, SourceType: models.CaptureSourcePostgreSQL,
				ConnectorName: "private-connector", PostgreSQLObservation: models.JSONMap{"status": tc.status, "risk_state": tc.risk, "sampled_at": at, "expires_at": until, "slot_active": false, "slot_name": "private-slot"},
				BufferObservation: models.JSONMap{"status": "available", "recovery_state": tc.buffer, "sampled_at": at, "expires_at": until, "topic": "private-topic"}}
			row := cdcTaskRisks(task, resource, now)
			if row.State != "observing" || row.Source.State != tc.sourceWant || row.Buffer.State != tc.bufferWant || row.TenantID != 2 || row.Generation != 3 || row.ExecutionID != executionID {
				t.Fatalf("risk projection = %#v", row)
			}
			raw, _ := json.Marshal(row)
			if strings.Contains(string(raw), "private-") {
				t.Fatal("private capture fields escaped")
			}
			resource.Status = models.CaptureStatusCleaning
			if row := cdcTaskRisks(task, resource, now); row.State != "unknown" {
				t.Fatal("incomplete cleanup treated as recovery")
			}
			resource.Status = models.CaptureStatusStopped
			if row := cdcTaskRisks(task, resource, now); row.State != "closed" {
				t.Fatal("completed cleanup not closed")
			}
		})
	}
}

func TestCDCCaptureHealthProjectionRequiresFreshCurrentGeneration(t *testing.T) {
	now := time.Now().UTC()
	executionID := "bb706a62-4256-453e-b471-0dbdbb305c53"
	task := &models.TransferTask{ID: 7, TenantID: 2, DesiredState: models.TaskDesiredStatePaused, LastExecutionID: &executionID}
	since := now.Add(-time.Minute).Format(time.RFC3339Nano)
	for _, tc := range []struct {
		name, state, want string
		sample, expiry    time.Time
	}{
		{"failed", "failed", "failed", now, now.Add(time.Minute)},
		{"healthy", "healthy", "healthy", now, now.Add(time.Minute)},
		{"unknown", "unknown", "unknown", now, now.Add(time.Minute)},
		{"expired", "failed", "unknown", now.Add(-time.Minute), now},
		{"future", "failed", "unknown", now.Add(time.Second), now.Add(time.Minute)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value := models.JSONMap{"state": tc.state, "sampled_at": tc.sample.Format(time.RFC3339Nano), "expires_at": tc.expiry.Format(time.RFC3339Nano), "connector": "private-connector"}
			if tc.state == "failed" {
				value["reason"], value["failed_since"] = "task_not_running", since
			}
			resource := &models.CaptureResource{Generation: 3, Status: models.CaptureStatusFailed, HealthObservation: value}
			row := cdcTaskRisks(task, resource, now)
			if row.State != "observing" || row.Generation != 3 || row.Capture.State != tc.want {
				t.Fatalf("capture projection = %#v", row)
			}
			if tc.want == "failed" && (row.Capture.FailedSince == nil || row.Capture.FailedSince.Format(time.RFC3339Nano) != since) {
				t.Fatal("capture failure start lost")
			}
			raw, _ := json.Marshal(row)
			if strings.Contains(string(raw), "private-") {
				t.Fatal("private health fields escaped")
			}
		})
	}
}

func TestCDCPerformanceProjectionKeepsActivityWhenBrokerUnavailable(t *testing.T) {
	now := time.Now().UTC()
	id := "bb706a62-4256-453e-b471-0dbdbb305c53"
	task := &models.TransferTask{ID: 7, TenantID: 2, Status: models.TaskStatusBlocked, DesiredState: models.TaskDesiredStatePaused, LastExecutionID: &id}
	sample := now.Format(time.RFC3339Nano)
	expiry := now.Add(time.Minute).Format(time.RFC3339Nano)
	resource := &models.CaptureResource{Generation: 3, Status: models.CaptureStatusRunning, SourceType: models.CaptureSourcePostgreSQL, BufferObservation: models.JSONMap{"status": "unavailable", "initial_snapshot_completed": true, "sampled_at": sample, "expires_at": expiry}, DelayObservation: models.JSONMap{"status": "available", "connected": true, "delay_seconds": 80, "event_count": "9007199254740993", "last_event_age_seconds": 1, "sampled_at": sample, "expires_at": expiry}}
	row := cdcTaskRisks(task, resource, now)
	if row.ConsumptionState != "blocked" || row.BufferSample != nil || row.InitialSnapshotCompleted == nil || !*row.InitialSnapshotCompleted || row.DelaySample == nil || row.DelaySample.EventCount != "9007199254740993" {
		t.Fatalf("independent projection=%#v", row)
	}
	row = cdcTaskRisks(task, resource, now.Add(2*time.Minute))
	if row.InitialSnapshotCompleted != nil || row.DelaySample != nil {
		t.Fatal("expired activity published")
	}
}

func TestCDCTargetWriteFactsDuringSnapshotAndRecovery(t *testing.T) {
	db := newTransferTaskServiceTestDB(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.AutoMigrate(&models.CDCTargetApproval{}))
	now := time.Now().UTC()
	before, failed, expires := now.Add(-time.Minute), now.Add(-time.Second), now.Add(time.Hour)
	id := uuid.NewString()
	task := models.TransferTask{ApplyIdentity: uuid.NewString(), TenantID: 7, Name: "cdc", TaskType: execution.TaskTypeSync, Config: validPostgreSQLCDCTaskConfig(), DesiredState: models.TaskDesiredStateRunning, LastExecutionID: &id}
	must(db.Create(&task).Error)
	must(db.First(&task, task.ID).Error)
	capture := &models.CaptureResource{TenantID: 7, TaskID: task.ID, Generation: 2, Status: models.CaptureStatusRunning, SourceType: models.CaptureSourcePostgreSQL, CreatedAt: before}
	svc := NewTaskService(db, nil, nil)
	svc.SetCaptureControl(&fakeCaptureControl{resource: capture})
	check := func(state, reason string) {
		t.Helper()
		page, err := svc.ReadCDCRisks(t.Context(), 0)
		must(err)
		if len(page.Items) != 1 {
			t.Fatalf("inventory: %+v", page)
		}
		r := page.Items[0]
		w := r.TargetWrite
		if r.DesiredState != string(task.DesiredState) || w.State != state || w.Reason != reason || (state == "ready") != (w.LastCommittedAt != nil) {
			t.Fatalf("want %s/%s, got %+v", state, reason, r)
		}
		if task.DesiredState == models.TaskDesiredStateRunning {
			if w.SampledAt == nil || !w.SampledAt.Equal(page.ObservedAt) || w.ExpiresAt == nil || !w.ExpiresAt.After(*w.SampledAt) || w.ExpiresAt.Sub(*w.SampledAt) > 45*time.Second {
				t.Fatalf("invalid target times: %+v", w)
			}
		} else if w.SampledAt != nil {
			t.Fatal("paused task sampled")
		}
		raw, _ := json.Marshal(page)
		if strings.Contains(string(raw), "private-") {
			t.Fatal("private execution details exposed")
		}
	}
	check("blocked", "approval_missing")
	target, err := cdcTargetBinding(&task)
	must(err)
	target.EngineVersion = 1
	a := models.CDCTargetApproval{CDCTargetBinding: target, ApproverID: 4, Revision: 5, ApprovedAt: before, ExpiresAt: expires, FirstStartedAt: &before}
	must(db.Create(&a).Error)
	check("unknown", "unverified")
	prev := execution.TaskExecution{ExecutionID: uuid.NewString(), TenantID: 7, Module: execution.ModuleTransfer, TaskType: execution.TaskTypeSync, ExecutionBoundary: execution.ExecutionBoundaryContinuous, SourceTaskID: execution.NewSourceTaskIDFromUint(task.ID), Status: execution.ExecutionStatusFailed, TriggerType: execution.TriggerTypeManual, CompletedAt: &failed, ErrorDetails: commonModels.JSONMap{"code": "cdc_target_connection_unavailable", "message": "private-conn"}}
	cur := prev
	cur.ExecutionID, cur.RetryOfExecutionID, cur.Status, cur.CompletedAt, cur.ErrorDetails = id, &prev.ExecutionID, execution.ExecutionStatusPending, nil, nil
	must(db.Create(&prev).Error)
	must(db.Create(&cur).Error)
	check("blocked", "connection_unavailable")
	must(db.Model(&prev).Update("tenant_id", 8).Error)
	check("unknown", "unverified")
	must(db.Model(&prev).Update("tenant_id", 7).Error)
	meta := map[string]interface{}{"lease_until": expires, "diagnostics": map[string]interface{}{}, "last_committed_at": now}
	cur.Metadata = commonModels.JSONMap{"continuous": meta}
	cur.Status, cur.Attempt, cur.StartedAt = execution.ExecutionStatusRunning, 1, &now
	must(db.Save(&cur).Error)
	check("unknown", "")
	lease := models.RuntimeLease{TaskID: task.ID, ExecutionID: id, OwnerInstanceID: "worker", FencingToken: 1, LeaseUntil: expires, ClaimedAt: now, HeartbeatAt: now}
	must(db.Create(&lease).Error)
	claim := repository.RuntimeLeaseClaim{Task: task, Execution: cur, Lease: lease}
	leases := repository.NewRuntimeLeaseRepository(db, repository.ContinuousRecoveryPolicy{})
	record := func() {
		t.Helper()
		var revision uint64
		must(repository.NewTaskRepository(db).WithCDCTargetWrite(t.Context(), &task, target.EngineID, func(ctx context.Context, version int64) error {
			revision = repository.CDCWriteRevision(ctx)
			return nil
		}))
		if revision != a.Revision {
			t.Fatalf("locked revision=%d want %d", revision, a.Revision)
		}
		must(leases.RecordProgress(t.Context(), claim, repository.ContinuousProgress{TargetWriteGeneration: capture.Generation, TargetWriteRevision: revision, RecordsRead: 1, RecordsWritten: 1, Partition: "0", CommittedAt: time.Now().UTC()}))
	}
	record()
	check("ready", "")
	capture.Generation++
	check("unknown", "")
	capture.Generation--
	a.RevokedAt = &now
	must(db.Save(&a).Error)
	check("blocked", "approval_revoked")
	a.RevokedAt = nil
	a.ExpiresAt = failed
	must(db.Save(&a).Error)
	check("blocked", "approval_expired")
	a.Revision++
	a.ExpiresAt = expires
	must(db.Save(&a).Error)
	check("unknown", "")
	must(leases.RecordProgress(t.Context(), claim, repository.ContinuousProgress{Partition: "0", CommittedAt: time.Now().UTC()}))
	check("unknown", "")
	record()
	check("ready", "")
	meta["lease_until"] = failed
	must(db.Save(&cur).Error)
	check("unknown", "unverified")
	a.CDCTargetBinding.TableName = "private-changed"
	must(db.Save(&a).Error)
	check("blocked", "target_changed")
	task.Status = models.TaskStatusBlocked
	must(db.Save(&task).Error)
	check("blocked", "schema_change")
	task.CDCBufferLoss = &models.CDCBufferLoss{Generation: 2}
	must(db.Save(&task).Error)
	check("blocked", "buffer_position_lost")
	task.DesiredState = models.TaskDesiredStatePaused
	must(db.Save(&task).Error)
	check("unknown", "")
}
