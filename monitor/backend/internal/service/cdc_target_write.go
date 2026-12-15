package service

import (
	"strconv"
	"time"

	"github.com/addp/common/client"
	commonModels "github.com/addp/common/models"
	"github.com/addp/monitor/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	cdcWriteBlocked    = "cdc_target_write_blocked"
	cdcWriteUnverified = "cdc_target_write_unverified"
)

func writeTrigger(reason string) (string, int) {
	switch reason {
	case "approval_revoked", "approval_expired", "approval_missing", "target_changed":
		return cdcWriteBlocked, 0
	case "connection_unavailable":
		return cdcWriteBlocked, 60
	case "unverified":
		return cdcWriteUnverified, 300
	}
	return "", 0
}

func currentCDCSample(at, expiry *time.Time, now time.Time) bool {
	return at != nil && !at.IsZero() && !at.After(now) && expiry != nil && expiry.After(now)
}

// Since describes a business event. Only successive, overlapping Owner
// observations prove continuous failure, including across evaluator takeovers.
func nextWriteWindow(old models.CDCTargetWriteWindow, row client.TransferCDCRiskItem) models.CDCTargetWriteWindow {
	w := row.TargetWrite
	at := w.SampledAt.UTC().Truncate(time.Microsecond)
	if old.Generation == row.Generation && old.Reason == w.Reason && !at.Before(old.SampledAt) && !at.After(old.ExpiresAt) {
		if at.Equal(old.SampledAt) {
			return old
		}
		old.SampledAt, old.ExpiresAt = at, w.ExpiresAt.UTC()
		return old
	}
	return models.CDCTargetWriteWindow{
		TenantID: row.TenantID, TaskID: row.TaskID, Generation: row.Generation,
		Reason: w.Reason, StartedAt: at, SampledAt: at, ExpiresAt: w.ExpiresAt.UTC(),
	}
}

type writeTask struct{ tenant, task uint }

// An explicit recovery loss takes precedence over an earlier write warning.
// Carry the same incident through the normal escalation transaction, so a loss
// cannot emit a spurious recovery followed by a second opening.
func writeLoss(row client.TransferCDCRiskItem, active map[string]models.AlertIncident, losses map[string]*activeAlertSignal, now time.Time) bool {
	for i, risk := range []client.CDCRiskObservation{row.Source, row.Buffer} {
		fingerprint := cdcRiskFingerprint(row, cdcRiskCodes[i])
		loss := losses[fingerprint]
		if loss == nil {
			if _, open := active[fingerprint]; open && !(risk.State == "clear" && currentCDCSample(risk.SampledAt, risk.ExpiresAt, now)) {
				return true
			}
			continue
		}
		if _, open := active[fingerprint]; !open {
			warning := cdcRiskFingerprint(row, cdcWriteBlocked)
			if _, open := active[warning]; open {
				loss.escalateFrom = warning
			}
		}
		return true
	}
	return false
}

// A new approval or an idle target is not proof that delivery has resumed.
func writeRecovered(incident models.AlertIncident, w client.CDCTargetWriteObservation) bool {
	if w.State != "ready" || w.LastCommittedAt == nil || w.LastCommittedAt.After(*w.SampledAt) {
		return false
	}
	if incident.SignalCode == cdcWriteUnverified {
		return true
	}
	sample, _ := incident.Details["sampled_at"].(string)
	at, err := time.Parse(time.RFC3339Nano, sample)
	return err == nil && w.LastCommittedAt.After(at)
}

func writeWarning(row client.TransferCDCRiskItem, code string, seconds int) activeAlertSignal {
	return activeAlertSignal{
		TenantID: int(row.TenantID), Module: "transfer", TaskType: "sync",
		SourceTaskID: strconv.FormatUint(uint64(row.TaskID), 10), ExecutionID: row.ExecutionID,
		Code: code, Severity: models.AlertSeverityWarning, Fingerprint: cdcRiskFingerprint(row, code),
		Details: commonModels.JSONMap{
			"generation": strconv.FormatUint(row.Generation, 10), "reason": row.TargetWrite.Reason,
			"sampled_at": row.TargetWrite.SampledAt.UTC().Format(time.RFC3339Nano), "trigger_seconds": seconds,
		},
	}
}

func evaluateCDCWrites(tx *gorm.DB, rows []client.TransferCDCRiskItem, existing []models.AlertIncident, risks []activeAlertSignal, now time.Time) ([]activeAlertSignal, []string, error) {
	var stored []models.CDCTargetWriteWindow
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Find(&stored).Error; err != nil {
		return nil, nil, err
	}
	windows := make(map[writeTask]models.CDCTargetWriteWindow, len(stored))
	for _, w := range stored {
		windows[writeTask{w.TenantID, w.TaskID}] = w
	}
	active := make(map[string]models.AlertIncident, len(existing))
	pending := map[writeTask][]models.AlertIncident{}
	for _, incident := range existing {
		active[incident.Fingerprint] = incident
		if incident.SignalCode == cdcWriteBlocked || incident.SignalCode == cdcWriteUnverified {
			id, _ := strconv.ParseUint(incident.SourceTaskID, 10, 64)
			key := writeTask{uint(incident.TenantID), uint(id)}
			pending[key] = append(pending[key], incident)
		}
	}
	losses := map[string]*activeAlertSignal{}
	for i := range risks {
		losses[risks[i].Fingerprint] = &risks[i]
	}
	var signals []activeAlertSignal
	var preserve []string
	for _, row := range rows {
		if row.State == "closed" {
			continue
		}
		key := writeTask{row.TenantID, row.TaskID}
		w := row.TargetWrite
		fresh := row.State == "observing" && row.DesiredState == "running" && row.ConsumptionState == "running" &&
			currentCDCSample(w.SampledAt, w.ExpiresAt, now)
		lost := row.State == "observing" && writeLoss(row, active, losses, now)
		code, seconds := writeTrigger(w.Reason)
		healthy := row.Capture.State == "healthy" && currentCDCSample(row.Capture.SampledAt, row.Capture.ExpiresAt, now)
		blocked := fresh && healthy && w.State == "blocked" && code == cdcWriteBlocked
		unverified := fresh && w.State == "unknown" && code == cdcWriteUnverified
		for _, incident := range pending[key] {
			if lost && incident.SignalCode == cdcWriteBlocked {
				continue
			}
			if fresh && writeRecovered(incident, w) {
				continue
			}
			if blocked && incident.SignalCode == cdcWriteUnverified {
				continue
			}
			if (blocked || unverified) && incident.SignalCode == code && incident.Fingerprint != cdcRiskFingerprint(row, code) {
				// A confirmed new generation owns a distinct incident.
				continue
			}
			preserve = append(preserve, incident.Fingerprint)
		}
		if lost || (!blocked && !unverified) {
			continue
		}
		if seconds > 0 {
			old := windows[key]
			next := nextWriteWindow(old, row)
			delete(windows, key)
			if old != next {
				if err := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "task_id"}},
					DoUpdates: clause.AssignmentColumns([]string{"generation", "reason", "started_at", "sampled_at", "expires_at"}),
				}).Create(&next).Error; err != nil {
					return nil, nil, err
				}
			}
			if next.SampledAt.Sub(next.StartedAt) < time.Duration(seconds)*time.Second {
				continue
			}
		}
		signals = append(signals, writeWarning(row, code, seconds))
	}
	// A missing page breaks continuity but must never close an incident.
	for _, w := range windows {
		if err := tx.Delete(&w).Error; err != nil {
			return nil, nil, err
		}
	}
	return signals, preserve, nil
}
