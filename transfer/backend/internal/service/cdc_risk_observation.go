package service

import (
	"context"
	"strconv"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/execution"
	"github.com/addp/transfer/internal/models"
	"gorm.io/gorm"
)

// ReadCDCRisks publishes the current CDC inventory, independently of execution retention.
func (s *TaskService) ReadCDCRisks(ctx context.Context, afterID uint) (*commonClient.TransferCDCRisks, error) {
	var tasks []models.TransferTask
	filter := "config -> 'runtime' ->> 'boundary' = ? AND config -> 'load' -> 'change_detection' ->> 'type' = ?"
	if s.db.Dialector.Name() == "mysql" {
		filter = "config->>'$.runtime.boundary' = ? AND config->>'$.load.change_detection.type' = ?"
	}
	if err := s.db.WithContext(ctx).Where("id > ? AND "+filter, afterID, "continuous", "cdc").Order("id ASC").Limit(commonClient.TransferCDCRiskBatchSize + 1).Find(&tasks).Error; err != nil {
		return nil, err
	}
	more := len(tasks) > commonClient.TransferCDCRiskBatchSize
	if more {
		tasks = tasks[:commonClient.TransferCDCRiskBatchSize]
	}
	facts := readTargetWriteFacts(s.db.WithContext(ctx), tasks)
	now, err := execution.DatabaseNow(s.db.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	result := &commonClient.TransferCDCRisks{SchemaVersion: commonClient.TransferCDCRiskSchema, ObservedAt: now, Items: make([]commonClient.TransferCDCRiskItem, 0, len(tasks)), NextAfterID: afterID, HasMore: more}
	for i := range tasks {
		task := &tasks[i]
		var capture *models.CaptureResource
		if s.captureControl != nil {
			current, err := s.captureControl.Get(ctx, task.ID, task.TenantID)
			if err == nil && current != nil && current.TaskID == task.ID && current.TenantID == task.TenantID {
				capture = current
			}
		}
		row := cdcTaskRisks(task, capture, now)
		if row.State == "observing" && row.DesiredState == "running" {
			row.TargetWrite = facts.observe(task, capture, now)
		}
		result.Items = append(result.Items, row)
		result.NextAfterID = task.ID
	}
	return result, nil
}

func cdcTaskRisks(task *models.TransferTask, capture *models.CaptureResource, now time.Time) commonClient.TransferCDCRiskItem {
	unknown := commonClient.CDCRiskObservation{State: "unknown"}
	result := commonClient.TransferCDCRiskItem{TenantID: task.TenantID, TaskID: task.ID, State: "unknown", TaskName: task.Name, ConsumptionState: "unknown", DesiredState: "unknown", TargetWrite: commonClient.CDCTargetWriteObservation{State: "unknown"}, Source: unknown, Buffer: unknown, Capture: commonClient.CDCCaptureObservation{State: "unknown"}}
	switch task.DesiredState {
	case models.TaskDesiredStatePaused, models.TaskDesiredStateRunning, models.TaskDesiredStateStopped:
		result.DesiredState = string(task.DesiredState)
	}
	if capture == nil {
		return result
	}
	result.Generation, result.SourceType = capture.Generation, string(capture.SourceType)
	if capture.Status == models.CaptureStatusStopped {
		result.State = "closed"
		return result
	}
	if capture.Status != models.CaptureStatusRunning && capture.Status != models.CaptureStatusFailed || task.LastExecutionID == nil {
		return result
	}
	result.ExecutionID = *task.LastExecutionID
	result.State = "observing"
	result.ConsumptionState = result.DesiredState
	if task.Status == "blocked" {
		result.ConsumptionState = "blocked"
	}
	summary := models.NewCaptureSummary(capture)
	if b := summary.BufferObservation; b != nil && !b.SampledAt.After(now) && b.ExpiresAt.After(now) {
		result.InitialSnapshotCompleted = b.InitialSnapshotCompleted
	}
	if b := summary.BufferObservation; b != nil && b.Status == "available" && b.RecoveryState == "available" && b.CommittedOffset != nil && b.LagOffsets != nil && !b.SampledAt.After(now) && b.ExpiresAt.After(now) {
		result.BufferSample = &commonClient.CDCBufferSample{CommittedOffset: *b.CommittedOffset, LagOffsets: *b.LagOffsets, SampledAt: b.SampledAt, ExpiresAt: b.ExpiresAt}
	}
	if d := summary.DelayObservation; d != nil && d.Status == "available" && d.Connected != nil && *d.Connected && d.DelaySeconds != nil && d.EventCount != nil && d.LastEventAgeSeconds != nil && !d.SampledAt.After(now) && d.ExpiresAt.After(now) {
		result.DelaySample = &commonClient.CDCDelaySample{DelaySeconds: *d.DelaySeconds, EventCount: *d.EventCount, LastEventAgeSeconds: *d.LastEventAgeSeconds, SampledAt: d.SampledAt, ExpiresAt: d.ExpiresAt}
	}
	if value := summary.HealthObservation; value != nil && !value.SampledAt.IsZero() && !value.SampledAt.After(now) && value.ExpiresAt.After(now) && (value.State == "healthy" || value.State == "failed") {
		result.Capture = commonClient.CDCCaptureObservation{State: value.State, Reason: value.Reason, FailedSince: value.FailedSince, SampledAt: &value.SampledAt, ExpiresAt: &value.ExpiresAt}
	}

	if value := summary.PostgreSQLObservation; value != nil && !value.SampledAt.IsZero() && !value.SampledAt.After(now) && value.ExpiresAt.After(now) {
		risk := commonClient.CDCRiskObservation{State: "unknown", SampledAt: &value.SampledAt, ExpiresAt: &value.ExpiresAt}
		if value.Status == "missing" {
			risk.State = "active"
			risk.Reason = "slot_missing"
		}
		if value.Status == "available" {
			switch value.RiskState {
			case "lost":
				risk.State = "active"
				risk.Reason = "wal_lost"
			case "reserved", "extended", "unreserved":
				risk.State = "clear"
			}
		}
		result.Source = risk
	}
	if value := summary.BufferObservation; value != nil && value.Status == "available" && !value.SampledAt.IsZero() && !value.SampledAt.After(now) && value.ExpiresAt.After(now) {
		risk := commonClient.CDCRiskObservation{State: "unknown", SampledAt: &value.SampledAt, ExpiresAt: &value.ExpiresAt}
		switch value.RecoveryState {
		case "lost":
			risk.State = "active"
			risk.Reason = "buffer_position_lost"
		case "available":
			risk.State = "clear"
		}
		result.Buffer = risk
	}
	return result
}

// The current execution is usually already a pending retry when a failure
// becomes visible. Read at most one predecessor, in batches for the page.
type targetWriteFacts struct {
	approvals  map[uint]models.CDCTargetApproval
	executions map[string]execution.TaskExecution
}

func readTargetWriteFacts(db *gorm.DB, tasks []models.TransferTask) targetWriteFacts {
	var taskIDs []uint
	var ids []string
	for _, task := range tasks {
		if task.DesiredState == models.TaskDesiredStateRunning && task.LastExecutionID != nil {
			taskIDs = append(taskIDs, task.ID)
			ids = append(ids, *task.LastExecutionID)
		}
	}
	var facts targetWriteFacts
	if len(ids) == 0 {
		return facts
	}
	var approvals []models.CDCTargetApproval
	if err := db.Where("task_id IN ?", taskIDs).Find(&approvals).Error; err != nil {
		return facts
	}
	facts.approvals = make(map[uint]models.CDCTargetApproval, len(approvals))
	for _, a := range approvals {
		facts.approvals[a.TaskID] = a
	}
	facts.executions = make(map[string]execution.TaskExecution, len(ids))
	for depth := 0; depth < 2 && len(ids) > 0; depth++ {
		var rows []execution.TaskExecution
		err := db.Select("execution_id", "tenant_id", "source_task_id", "status", "retry_of_execution_id", "completed_at", "error_details", "metadata").
			Where("module = ? AND task_type = ? AND execution_boundary = ? AND execution_id IN ?", execution.ModuleTransfer, execution.TaskTypeSync, execution.ExecutionBoundaryContinuous, ids).Find(&rows).Error
		if err != nil {
			break
		}
		ids = nil
		for _, row := range rows {
			facts.executions[row.ExecutionID] = row
			if row.RetryOfExecutionID != nil && (row.Status == execution.ExecutionStatusPending || row.Status == execution.ExecutionStatusRunning) {
				ids = append(ids, *row.RetryOfExecutionID)
			}
		}
	}
	return facts
}

func (f targetWriteFacts) observe(task *models.TransferTask, capture *models.CaptureResource, now time.Time) commonClient.CDCTargetWriteObservation {
	until := now.Add(45 * time.Second)
	w := commonClient.CDCTargetWriteObservation{State: "unknown", Reason: "unverified", SampledAt: &now, ExpiresAt: &until}
	blocked := func(reason string, since *time.Time) commonClient.CDCTargetWriteObservation {
		w.State, w.Reason = "blocked", reason
		if since != nil && !since.IsZero() && !since.After(now) {
			w.Since = since
		}
		return w
	}
	if task.Status == models.TaskStatusBlocked {
		if task.CDCBufferLoss != nil {
			if task.CDCBufferLoss.Generation != capture.Generation {
				return w
			}
			return blocked("buffer_position_lost", nil)
		}
		return blocked("schema_change", nil)
	}
	if f.approvals == nil {
		return w
	}
	a, ok := f.approvals[task.ID]
	if !ok || a.TenantID != task.TenantID {
		return blocked("approval_missing", nil)
	}
	target, err := cdcTargetBinding(task)
	if err != nil {
		return w
	}
	target.EngineVersion = a.EngineVersion
	if target != a.CDCTargetBinding || a.EngineVersion <= 0 {
		return blocked("target_changed", nil)
	}
	if a.RevokedAt != nil {
		return blocked("approval_revoked", a.RevokedAt)
	}
	if !a.ExpiresAt.After(now) {
		return blocked("approval_expired", &a.ExpiresAt)
	}
	if a.FirstStartedAt == nil || a.ApproverID <= 0 {
		return blocked("approval_missing", nil)
	}
	if a.ExpiresAt.Before(until) {
		until = a.ExpiresAt
	}
	matches := func(e execution.TaskExecution) bool {
		return e.TenantID == int(task.TenantID) && e.SourceTaskID != nil && *e.SourceTaskID == strconv.FormatUint(uint64(task.ID), 10)
	}
	e := f.executions[*task.LastExecutionID]
	if !matches(e) {
		return w
	}
	meta, _ := e.Metadata["continuous"].(map[string]interface{})
	if e.Status == execution.ExecutionStatusRunning {
		lease, _ := meta["lease_until"].(string)
		deadline, err := time.Parse(time.RFC3339Nano, lease)
		if err != nil || !deadline.After(now) {
			return w
		}
		proof, _ := meta["target_write"].(map[string]interface{})
		at, _ := proof["committed_at"].(string)
		committed, err := time.Parse(time.RFC3339Nano, at)
		if err == nil && !committed.After(now) && !committed.Before(a.ApprovedAt) &&
			proof["revision"] == strconv.FormatUint(a.Revision, 10) && proof["generation"] == strconv.FormatUint(capture.Generation, 10) {
			w.State, w.Reason, w.LastCommittedAt = "ready", "", &committed
			if deadline.Before(until) {
				until = deadline
			}
			return w
		}
		// Diagnostics start after target preparation. Idle or skip-only progress
		// clears the previous connection failure but does not prove a write.
		if meta["diagnostics"] != nil {
			w.Reason = ""
			return w
		}
	}
	if e.Status == execution.ExecutionStatusPending || e.Status == execution.ExecutionStatusRunning {
		if e.RetryOfExecutionID == nil {
			w.Reason = ""
			return w
		}
		e = f.executions[*e.RetryOfExecutionID]
		if !matches(e) {
			return w
		}
	}
	if e.Status != execution.ExecutionStatusFailed || e.CompletedAt == nil || e.CompletedAt.After(now) || e.CompletedAt.Before(capture.CreatedAt) || e.CompletedAt.Before(a.ApprovedAt) {
		w.Reason = ""
		return w
	}
	switch e.ErrorDetails["code"] {
	case "cdc_target_connection_unavailable":
		return blocked("connection_unavailable", e.CompletedAt)
	case "cdc_target_changed":
		return blocked("target_changed", e.CompletedAt)
	case "cdc_target_unverified", "cdc_worker_authorization_unavailable", "cdc_worker_authorization_expired", "cdc_worker_authorization_denied":
		return w
	}
	w.Reason = ""
	return w
}
