package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/monitor/internal/models"
)

func writeRiskRow(at time.Time, reason string) client.TransferCDCRiskItem {
	expiry := at.Add(45 * time.Second)
	state := "blocked"
	if reason == "unverified" || reason == "" {
		state = "unknown"
	}
	completed := false
	return client.TransferCDCRiskItem{
		TenantID: 7, TaskID: 41, Generation: 3, ExecutionID: "f688698d-9a5e-4269-a5bd-6cb277deb76d", State: "observing",
		DesiredState: "running", ConsumptionState: "running", InitialSnapshotCompleted: &completed,
		Capture:     client.CDCCaptureObservation{State: "healthy", SampledAt: &at, ExpiresAt: &expiry},
		Source:      client.CDCRiskObservation{State: "clear", SampledAt: &at, ExpiresAt: &expiry},
		Buffer:      client.CDCRiskObservation{State: "clear", SampledAt: &at, ExpiresAt: &expiry},
		TargetWrite: client.CDCTargetWriteObservation{State: state, Reason: reason, SampledAt: &at, ExpiresAt: &expiry},
	}
}

func applyWriteSample(t *testing.T, s *AlertService, now time.Time, rows ...client.TransferCDCRiskItem) {
	t.Helper()
	s.SetCDCRiskReader(&riskPageReader{pages: []*client.TransferCDCRisks{{ObservedAt: now, Items: rows}}})
	if err := s.Evaluate(context.Background(), now); err != nil {
		t.Fatal(err)
	}
}

func TestCDCWriteBlockedRequiresNewCommitAndPreservesAcknowledgement(t *testing.T) {
	db := alertEvaluationDB(t)
	svc := alertEvaluationService(t, db)
	now := time.Now().UTC().Truncate(time.Second)
	row := writeRiskRow(now, "approval_revoked")
	row.DesiredState = "paused"
	applyWriteSample(t, svc, now, row)
	row.DesiredState = "running"
	row.Capture.State = "unknown"
	applyWriteSample(t, svc, now, row)
	applyWriteSample(t, svc, now, writeRiskRow(now, "schema_change"))
	assertAlertNotificationCount(t, db, "opened", 0)
	row.Capture.State = "healthy"
	applyWriteSample(t, svc, now, row)
	applyWriteSample(t, svc, now, row)
	assertAlertNotificationCount(t, db, "opened", 1)
	var first models.AlertIncident
	if err := db.First(&first).Error; err != nil || first.SignalCode != cdcWriteBlocked || safeAlertForRead(first).Details["reason"] != "approval_revoked" {
		t.Fatal(first, err)
	}
	if err := db.Model(&first).Update("status", "acknowledged").Error; err != nil {
		t.Fatal(err)
	}
	row = writeRiskRow(now.Add(time.Second), "")
	row.DesiredState = "paused"
	applyWriteSample(t, svc, now.Add(time.Second), row)
	row.DesiredState = "running"
	applyWriteSample(t, svc, now.Add(time.Second), row)
	row.TargetWrite.State = "ready"
	old := now.Add(-time.Second)
	row.TargetWrite.LastCommittedAt = &old
	applyWriteSample(t, svc, now.Add(time.Second), row)
	if err := db.First(&first, first.ID).Error; err != nil || first.Status != "acknowledged" || !first.LastObservedAt.Equal(now) {
		t.Fatal(first, err)
	}
	assertAlertNotificationCount(t, db, "resolved", 0)
	committed := now.Add(time.Second)
	row.TargetWrite.LastCommittedAt = &committed
	applyWriteSample(t, svc, committed, row)
	assertAlertNotificationCount(t, db, "resolved", 1)
}

func TestCDCWriteLossEscalatesSameIncidentAndOutbox(t *testing.T) {
	db := alertEvaluationDB(t)
	svc := alertEvaluationService(t, db)
	now := time.Now().UTC().Truncate(time.Second)
	row := writeRiskRow(now, "approval_expired")
	applyWriteSample(t, svc, now, row)
	var first models.AlertIncident
	if err := db.First(&first).Error; err != nil {
		t.Fatal(err)
	}
	until := now.Add(time.Hour)
	if err := db.Model(&first).Updates(map[string]any{"status": "acknowledged", "suppressed_until": until}).Error; err != nil {
		t.Fatal(err)
	}
	row.Buffer.State = "active"
	row.Buffer.Reason = "buffer_position_lost"
	row.TargetWrite.Reason = "buffer_position_lost"
	applyWriteSample(t, svc, now, row)
	applyWriteSample(t, svc, now, row)
	var incidents []models.AlertIncident
	if err := db.Find(&incidents).Error; err != nil || len(incidents) != 1 || incidents[0].ID != first.ID || incidents[0].Status != "acknowledged" || incidents[0].Severity != "critical" || incidents[0].SignalCode != "cdc_buffer_recovery_lost" {
		t.Fatal(incidents, err)
	}
	assertAlertNotificationCount(t, db, "opened", 1)
	assertAlertNotificationCount(t, db, "escalated", 1)
	var delivery models.WebhookDelivery
	if err := db.Where("event_type = ?", "escalated").First(&delivery).Error; err != nil || delivery.Status != models.WebhookDeliverySuppressed || delivery.NextAttemptAt != nil || incidents[0].SuppressedUntil == nil || !incidents[0].SuppressedUntil.Equal(until) {
		t.Fatalf("escalation bypassed suppression: status=%q, err=%v", delivery.Status, err)
	}
	assertAlertNotificationCount(t, db, "resolved", 0)
	row.State = "closed"
	applyWriteSample(t, svc, now, row)
	assertAlertNotificationCount(t, db, "resolved", 1)
}

func TestCDCWriteTimedWindowsUseFreshContinuousEvidence(t *testing.T) {
	for _, tc := range []struct {
		reason, code string
		seconds      int
	}{{"connection_unavailable", cdcWriteBlocked, 60}, {"unverified", cdcWriteUnverified, 300}} {
		t.Run(tc.reason, func(t *testing.T) {
			db := alertEvaluationDB(t)
			svc := alertEvaluationService(t, db)
			now := time.Now().UTC().Truncate(time.Second)
			tick := func(sec int) {
				at := now.Add(time.Duration(sec) * time.Second)
				applyWriteSample(t, svc, at, writeRiskRow(at, tc.reason))
			}
			tick(0)
			tick(30)
			tick(80) // 45-second lifetime exceeded
			tick(110)
			svc.SetCDCRiskReader(&riskPageReader{err: errors.New("page unavailable")})
			if err := svc.Evaluate(context.Background(), now.Add(120*time.Second)); err != nil {
				t.Fatal(err)
			}
			tick(140)
			for i := 30; i < tc.seconds; i += 30 {
				tick(140 + i)
			}
			tick(140 + tc.seconds - 1)
			tick(140 + tc.seconds - 1)
			assertAlertNotificationCount(t, db, "opened", 0)
			svc = NewAlertService(db, svc.notificationService) // elected successor
			tick(140 + tc.seconds)
			assertAlertNotificationCount(t, db, "opened", 1)
			var warning models.AlertIncident
			if err := db.First(&warning).Error; err != nil || warning.SignalCode != tc.code || safeAlertForRead(warning).Details["trigger_seconds"] != tc.seconds {
				t.Fatal(warning, err)
			}
			applyWriteSample(t, svc, now.Add(600*time.Second), writeRiskRow(now, tc.reason))
			assertAlertNotificationCount(t, db, "resolved", 0)
			applyWriteSample(t, svc, now.Add(601*time.Second))
			assertAlertNotificationCount(t, db, "resolved", 1)
		})
	}
}

func TestCDCWriteWindowTakeover(t *testing.T) {
	checkWriteWindowTakeover(t, alertEvaluationDB(t))
}

func TestCDCWriteInventoryUsesReceiptTime(t *testing.T) {
	db := alertEvaluationDB(t)
	svc := alertEvaluationService(t, db)
	start := time.Now().UTC().Truncate(time.Second)
	early := writeRiskRow(start.Add(time.Second), "approval_missing")
	expires := start.Add(2 * time.Second)
	early.TargetWrite.ExpiresAt = &expires
	late := writeRiskRow(start.Add(3*time.Second), "target_changed")
	late.TaskID++
	reader := &riskPageReader{pages: []*client.TransferCDCRisks{
		{ObservedAt: *early.TargetWrite.SampledAt, Items: []client.TransferCDCRiskItem{early}, HasMore: true, NextAfterID: early.TaskID},
		{ObservedAt: *late.TargetWrite.SampledAt, Items: []client.TransferCDCRiskItem{late}},
	}}
	svc.SetCDCRiskReader(reader)
	err := svc.evaluate(context.Background(), func() time.Time {
		return start.Add(time.Duration(len(reader.calls)) * 2 * time.Second)
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []models.AlertIncident
	if err := db.Find(&got).Error; err != nil || len(got) != 1 || got[0].SourceTaskID != "42" || got[0].Details["reason"] != "target_changed" || got[0].LastObservedAt.Before(*late.TargetWrite.SampledAt) {
		t.Fatalf("expected only the still-valid second page, got %#v: %v", got, err)
	}
}

func TestCDCWriteWindowScopeAndReset(t *testing.T) {
	db := alertEvaluationDB(t)
	svc := alertEvaluationService(t, db)
	start := time.Now().UTC().Truncate(time.Second)
	for i := 0; i <= 7; i++ {
		now := start.Add(time.Duration(i) * 30 * time.Second)
		row := writeRiskRow(now, "connection_unavailable")
		if i == 1 {
			row.DesiredState = "paused"
		}
		if i == 3 {
			row.TargetWrite.State, row.TargetWrite.Reason = "unknown", "unverified"
		}
		if i >= 5 {
			row.Generation++
		}
		other := writeRiskRow(now, "connection_unavailable")
		other.TenantID++
		applyWriteSample(t, svc, now, row, other)
		if i < 7 {
			var count int64
			if err := db.Model(&models.AlertEvent{}).Where("tenant_id = ?", row.TenantID).Count(&count).Error; err != nil || count != 0 {
				t.Fatalf("interrupted tenant opened at tick %d: %d %v", i, count, err)
			}
		}
	}
	var deliveries []models.WebhookDelivery
	if err := db.Find(&deliveries).Error; err != nil || len(deliveries) != 1 || deliveries[0].TenantID != 7 {
		t.Fatalf("expected only tenant 7's configured destination, got %d: %v", len(deliveries), err)
	}
	var got []models.AlertIncident
	if err := db.Order("tenant_id").Find(&got).Error; err != nil || len(got) != 2 || got[0].TenantID != 7 || got[0].Details["generation"] != "4" || got[1].TenantID != 8 || got[1].Details["generation"] != "3" || !got[1].OpenedAt.Equal(start.Add(time.Minute)) {
		t.Fatalf("write windows crossed tenant or generation: %#v: %v", got, err)
	}
}

func TestCDCWriteReadProjectionRejectsUnrelatedReasons(t *testing.T) {
	for _, reason := range []string{"unverified", "driver error detail"} {
		alert := models.AlertIncident{SignalCode: cdcWriteBlocked, Details: map[string]interface{}{"reason": reason, "trigger_seconds": 12, "raw_error": "driver detail"}}
		if details := safeAlertForRead(alert).Details; len(details) != 0 {
			t.Fatal(details)
		}
	}
}
