package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	commonClient "github.com/addp/common/client"
	commonModels "github.com/addp/common/models"
	monitorModels "github.com/addp/monitor/internal/models"
	"log/slog"
	"strconv"
	"time"
)

const cdcCaptureTriggerSeconds = 60

var cdcRiskCodes = []string{"cdc_source_recovery_lost", "cdc_buffer_recovery_lost", "cdc_capture_failed", "cdc_consumer_stalled", "cdc_capture_delayed", "cdc_backlog_high", cdcWriteBlocked, cdcWriteUnverified}

func cdcRiskFingerprint(row commonClient.TransferCDCRiskItem, code string) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("cdc-risk|%d|%d|%d|%s", row.TenantID, row.TaskID, row.Generation, code)))
	return hex.EncodeToString(digest[:])
}

type cdcRiskReader interface {
	ReadCDCRisks(context.Context, uint) (*commonClient.TransferCDCRisks, error)
}

func (s *AlertService) SetCDCRiskReader(reader cdcRiskReader) { s.cdcRiskReader = reader }

// evaluateCDCRisks never treats an unavailable or incomplete Owner inventory as recovery.
func (s *AlertService) evaluateCDCRisks(ctx context.Context, clock func() time.Time) ([]activeAlertSignal, []string, error) {
	var existing []monitorModels.AlertIncident
	if err := s.db.WithContext(ctx).Where("signal_code IN ? AND status IN ?", cdcRiskCodes, []string{monitorModels.AlertStatusOpen, monitorModels.AlertStatusAcknowledged}).Find(&existing).Error; err != nil {
		return nil, nil, err
	}
	all := make([]string, 0, len(existing))
	for _, incident := range existing {
		all = append(all, incident.Fingerprint)
	}
	if s.cdcRiskReader == nil {
		_, _, err := s.evaluateCDCWindows(ctx, nil, false, nil, nil, clock())
		return nil, all, err
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	rows := []commonClient.TransferCDCRiskItem{}
	var after uint
	for {
		page, err := s.cdcRiskReader.ReadCDCRisks(probe, after)
		if err != nil {
			slog.Warn("CDC task risk inventory unavailable; existing incidents retained")
			_, _, err := s.evaluateCDCWindows(ctx, nil, false, nil, nil, clock())
			return nil, all, err
		}
		rows = append(rows, page.Items...)
		if !page.HasMore {
			break
		}
		after = page.NextAfterID
	}
	// Transfer samples target writes while serving each page. Check the entire
	// inventory at receipt, including early pages whose evidence may have expired.
	now := clock()
	signals := make([]activeAlertSignal, 0)
	preserve := []string{}
	for _, row := range rows {
		if row.State == "closed" {
			continue
		}
		risks := []commonClient.CDCRiskObservation{row.Source, row.Buffer}
		for i, risk := range risks {
			code := cdcRiskCodes[i]
			known := row.State == "observing" && risk.State != "unknown" && currentCDCSample(risk.SampledAt, risk.ExpiresAt, now)
			if !known {
				for _, incident := range existing {
					if incident.TenantID == int(row.TenantID) && incident.SourceTaskID == strconv.FormatUint(uint64(row.TaskID), 10) && incident.SignalCode == code {
						preserve = append(preserve, incident.Fingerprint)
					}
				}
				continue
			}
			if risk.State != "active" {
				continue
			}
			signals = append(signals, activeAlertSignal{TenantID: int(row.TenantID), Module: "transfer", TaskType: "sync", SourceTaskID: strconv.FormatUint(uint64(row.TaskID), 10), ExecutionID: row.ExecutionID, Code: code, Severity: monitorModels.AlertSeverityCritical, Fingerprint: cdcRiskFingerprint(row, code), Details: commonModels.JSONMap{"generation": strconv.FormatUint(row.Generation, 10), "reason": risk.Reason, "sampled_at": risk.SampledAt.UTC().Format(time.RFC3339Nano)}})
		}

		capture := row.Capture
		known := row.State == "observing" && (capture.State == "healthy" || capture.State == "failed") && currentCDCSample(capture.SampledAt, capture.ExpiresAt, now)
		if !known {
			for _, incident := range existing {
				if incident.TenantID == int(row.TenantID) && incident.SourceTaskID == strconv.FormatUint(uint64(row.TaskID), 10) && incident.SignalCode == cdcRiskCodes[2] {
					preserve = append(preserve, incident.Fingerprint)
				}
			}
			continue
		}
		if capture.State == "failed" {
			fingerprint := cdcRiskFingerprint(row, cdcRiskCodes[2])
			opened := false
			for _, incident := range existing {
				if incident.Fingerprint == fingerprint {
					opened = true
					break
				}
			}
			if capture.FailedSince == nil || capture.SampledAt.Sub(*capture.FailedSince) < time.Duration(cdcCaptureTriggerSeconds)*time.Second && !opened {
				continue
			}
			signals = append(signals, activeAlertSignal{TenantID: int(row.TenantID), Module: "transfer", TaskType: "sync", SourceTaskID: strconv.FormatUint(uint64(row.TaskID), 10), ExecutionID: row.ExecutionID, Code: cdcRiskCodes[2], Severity: monitorModels.AlertSeverityWarning, Fingerprint: fingerprint, Details: commonModels.JSONMap{"generation": strconv.FormatUint(row.Generation, 10), "reason": capture.Reason, "sampled_at": capture.SampledAt.UTC().Format(time.RFC3339Nano), "failed_since": capture.FailedSince.UTC().Format(time.RFC3339Nano), "trigger_seconds": cdcCaptureTriggerSeconds}})
		}
	}
	more, keep, err := s.evaluateCDCWindows(ctx, rows, true, existing, signals, now)
	return append(signals, more...), append(preserve, keep...), err
}
