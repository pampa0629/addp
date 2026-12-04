package service

import (
	"context"
	"log"
	"time"

	"github.com/addp/monitor/internal/models"
	"github.com/addp/monitor/internal/resourcequery"
	"gorm.io/gorm"
)

const highGoExpiryWarning = 48 * time.Hour

var highGoExpiryRoles = [...]string{"business", "syssso"}

type highGoCredentialExpirySource interface {
	HighGoCredentialExpiries(context.Context, time.Time) (map[string]resourcequery.HighGoCredentialExpiry, error)
}

type HighGoCredentialExpiryEvaluator struct {
	alerts *PlatformAlertService
	source highGoCredentialExpirySource
	writer *evaluationWriter
}

func NewHighGoCredentialExpiryEvaluator(alerts *PlatformAlertService, source *resourcequery.Client) HighGoCredentialExpiryEvaluator {
	if source == nil {
		return HighGoCredentialExpiryEvaluator{}
	}
	return HighGoCredentialExpiryEvaluator{alerts: alerts, source: source}
}

func (e HighGoCredentialExpiryEvaluator) Run(ctx context.Context) {
	if e.source == nil {
		return
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := e.evaluate(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
			log.Printf("HighGo credential expiry evaluation unavailable: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (e HighGoCredentialExpiryEvaluator) evaluate(ctx context.Context, now time.Time) error {
	samples, err := e.source.HighGoCredentialExpiries(ctx, now)
	if err != nil || len(samples) == 0 {
		return err
	}
	return e.writer.transaction(ctx, e.alerts.db, func(tx *gorm.DB) error {
		for _, role := range highGoExpiryRoles {
			sample := samples[role]
			verdict := PlatformAlertNormal
			if sample.ExpiresAt.Sub(now) <= highGoExpiryWarning {
				verdict = PlatformAlertRisk
			}
			if err := reconcilePlatformAlert(tx, e.alerts, PlatformAlertEvaluation{
				Category: models.PlatformAlertCategoryCredentialExpiry, SubjectKind: models.PlatformAlertSubjectHighGoRole,
				SubjectID: role, Signal: "password_expiry", Severity: "warning", Verdict: verdict,
				CredentialExpiryEvidence: &models.CredentialExpiryEvidence{
					RuleName: "HighGo · " + role, ExpiresAt: sample.ExpiresAt, SampledAt: sample.ObservedAt,
					WarningSeconds: int64(highGoExpiryWarning / time.Second),
				},
			}, now); err != nil {
				return err
			}
		}
		return nil
	})
}
