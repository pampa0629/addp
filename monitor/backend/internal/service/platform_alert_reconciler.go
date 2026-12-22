package service

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/logpipeline"
	"github.com/addp/monitor/internal/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type PlatformAlertVerdict string

const (
	PlatformAlertRisk    PlatformAlertVerdict = "risk"
	PlatformAlertNormal  PlatformAlertVerdict = "normal"
	PlatformAlertUnknown PlatformAlertVerdict = "unknown"
	PlatformAlertPaused  PlatformAlertVerdict = "paused"
)

// PlatformAlertEvaluation covers exactly one source-owned signal. Missing
// evaluations are never inferred to mean normal for any other source or subject.
type PlatformAlertEvaluation struct {
	CredentialExpiryEvidence                                       *models.CredentialExpiryEvidence
	AvailabilityEvidence                                           *models.ServiceAvailabilityEvidence
	ProcessEvidence                                                *models.ProcessAlertEvidence
	HTTPEvidence                                                   *models.HTTPAlertEvidence
	ResourceEvidence                                               *models.ResourceAlertEvidence
	Category, SubjectKind, SubjectID, Signal, InstanceID, Severity string
	Verdict                                                        PlatformAlertVerdict
}

func (e PlatformAlertEvaluation) valid() bool {
	if e.SubjectID == "" || len(e.SubjectID) > 100 || e.Signal == "" || len(e.Signal) > 160 {
		return false
	}
	switch e.Category {
	case models.PlatformAlertCategoryCollection:
		if e.SubjectKind != models.PlatformAlertSubjectCollection || e.SubjectID != collectionJob || e.InstanceID != "" || e.Severity != "warning" || !stringListContains(collectionSignals[:], e.Signal) {
			return false
		}
	case models.PlatformAlertCategoryLog:
		if e.SubjectKind != models.PlatformAlertSubjectLogObserver || !logpipeline.Identity.MatchString(e.SubjectID) {
			return false
		}
	case models.PlatformAlertCategoryResource:
		id, err := uuid.Parse(e.SubjectID)
		if e.SubjectKind != models.PlatformAlertSubjectHostNode || err != nil || id.String() != e.SubjectID || e.InstanceID != "" {
			return false
		}
		if strings.HasPrefix(e.Signal, models.FilesystemCapacityMetric+":") && (e.Verdict == PlatformAlertNormal || e.Verdict == PlatformAlertRisk) && !validFilesystemAlertEvidence(e.Signal, e.ResourceEvidence) {
			return false
		}
	case models.PlatformAlertCategoryProcess:
		id, err := strconv.ParseUint(e.SubjectID, 10, 64)
		if err != nil || id == 0 || strconv.FormatUint(id, 10) != e.SubjectID || e.SubjectKind != models.PlatformAlertSubjectInstance || !resourceRuleUUID(e.Signal) || e.InstanceID == "" || len(e.InstanceID) > 100 || strings.ContainsAny(e.InstanceID, "\r\n\x00") {
			return false
		}
	case models.PlatformAlertCategoryAvailability:
		if e.SubjectKind != models.PlatformAlertSubjectGroup || !availabilityCanonicalHash(e.SubjectID) || !resourceRuleUUID(e.Signal) || e.InstanceID != "" || ((e.Verdict == PlatformAlertRisk || e.Verdict == PlatformAlertNormal) && !validAvailabilityEvidence(e.AvailabilityEvidence, e.SubjectID, e.Signal)) {
			return false
		}
	case models.PlatformAlertCategoryCredentialExpiry:
		if e.SubjectKind != models.PlatformAlertSubjectHighGoRole || (e.SubjectID != "business" && e.SubjectID != "syssso") ||
			e.Signal != "password_expiry" || e.InstanceID != "" || e.Severity != "warning" {
			return false
		}
		facts := e.CredentialExpiryEvidence
		if (e.Verdict == PlatformAlertRisk || e.Verdict == PlatformAlertNormal) &&
			(facts == nil || facts.RuleName != "HighGo · "+e.SubjectID || facts.ExpiresAt.IsZero() || facts.SampledAt.IsZero() ||
				facts.WarningSeconds != int64(highGoExpiryWarning/time.Second)) {
			return false
		}
	case models.PlatformAlertCategoryHTTP:
		if e.SubjectKind != models.PlatformAlertSubjectModule || e.InstanceID != "" || len(e.SubjectID) > 50 || strings.TrimSpace(e.SubjectID) != e.SubjectID || strings.ContainsAny(e.SubjectID, "\r\n\x00") || !resourceRuleUUID(e.Signal) {
			return false
		}
	default:
		return false
	}
	switch e.Verdict {
	case PlatformAlertUnknown, PlatformAlertPaused, PlatformAlertNormal:
		return true
	case PlatformAlertRisk:
		return e.Severity == "warning" || e.Severity == "critical"
	default:
		return false
	}
}

// The caller supplies the transaction that owns the source evaluation state.
// Lock the identity even when there is no incident row yet. Both providers
// release this lock together with the caller's transaction.
func reconcilePlatformAlert(tx *gorm.DB, notifications *PlatformAlertService, e PlatformAlertEvaluation, now time.Time) error {
	if !e.valid() || now.IsZero() {
		return ErrLogInvalid
	}
	if e.Verdict == PlatformAlertUnknown || e.Verdict == PlatformAlertPaused {
		return nil
	}
	key := "monitor.platform-alert:" + e.Category + ":" + e.SubjectKind + ":" + e.SubjectID + ":" + e.Signal
	lockSQL := "SELECT pg_advisory_xact_lock(hashtextextended(?, 0))"
	if tx.Dialector.Name() == "mysql" {
		lockSQL = `INSERT INTO monitor.platform_alert_identity_locks (identity_key)
			VALUES (UNHEX(SHA2(?, 256))) ON DUPLICATE KEY UPDATE identity_key=identity_key`
	}
	if err := tx.Exec(lockSQL, key).Error; err != nil {
		return err
	}
	var incident models.PlatformAlertIncident
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(
		"category=? AND subject_kind=? AND subject_id=? AND platform_alert_incidents.signal=? AND status IN ?",
		e.Category, e.SubjectKind, e.SubjectID, e.Signal, []string{"open", "acknowledged"},
	).Take(&incident).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	eventType := ""
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if e.Verdict == PlatformAlertNormal {
			return nil
		}
		incident = models.PlatformAlertIncident{
			Version: 1, Category: e.Category, SubjectKind: e.SubjectKind, SubjectID: e.SubjectID,
			Signal: e.Signal, InstanceID: e.InstanceID, Severity: e.Severity,
			Status: "open", OpenedAt: now, LastObservedAt: now, ResourceEvidence: e.ResourceEvidence, HTTPEvidence: e.HTTPEvidence, ProcessEvidence: e.ProcessEvidence, AvailabilityEvidence: e.AvailabilityEvidence, CredentialExpiryEvidence: e.CredentialExpiryEvidence,
		}
		if err := tx.Create(&incident).Error; err != nil {
			return err
		}
		eventType = "opened"
	} else {
		if now.Before(incident.LastObservedAt) || (e.Severity != "" && e.Severity != incident.Severity) || e.InstanceID != incident.InstanceID {
			return ErrLogConflict
		}
		incident.Version++
		incident.LastObservedAt = now
		if e.Verdict == PlatformAlertNormal {
			incident.Status, incident.ResolvedAt = "resolved", &now
			eventType = "resolved"
		}
		if err := tx.Save(&incident).Error; err != nil {
			return err
		}
	}
	if eventType == "" {
		return nil
	}
	event := models.PlatformAlertEvent{ID: uuid.NewString(), IncidentID: incident.ID, Type: eventType, Severity: incident.Severity, OccurredAt: now, ResourceEvidence: e.ResourceEvidence, HTTPEvidence: e.HTTPEvidence, ProcessEvidence: e.ProcessEvidence, AvailabilityEvidence: e.AvailabilityEvidence, CredentialExpiryEvidence: e.CredentialExpiryEvidence}
	if err := tx.Create(&event).Error; err != nil {
		return err
	}
	if notifications != nil {
		return notifications.RecordTx(tx, event, incident, now)
	}
	return nil
}
