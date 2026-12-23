package repository

import (
	"context"
	"encoding/json"

	"github.com/addp/common/execution"
	"github.com/addp/orchestrator/internal/models"
	"gorm.io/gorm"
)

// Only the owning module stores reverse lookup details. The Common projection
// remains the transaction guard; the UI never determines withdrawal eligibility.
type ReleaseDependency struct {
	TenantID       uint   `gorm:"primaryKey;autoIncrement:false"`
	Module         string `gorm:"primaryKey;size:32"`
	TargetID       uint   `gorm:"primaryKey;autoIncrement:false"`
	OwnerID        uint   `gorm:"primaryKey;autoIncrement:false"`
	TargetNumber   int64  `gorm:"primaryKey;autoIncrement:false"`
	TargetRevision int64
}

func (ReleaseDependency) TableName() string { return "orchestrator.release_dependencies" }

func replaceDependencies(tx *gorm.DB, tenant, owner uint, refs []execution.ReleaseRef) error {
	if err := tx.Where("tenant_id=? AND owner_id=?", tenant, owner).Delete(&ReleaseDependency{}).Error; err != nil {
		return err
	}
	if len(refs) == 0 {
		return nil
	}
	rows := make([]ReleaseDependency, 0, len(refs))
	for _, ref := range refs {
		rows = append(rows, ReleaseDependency{TenantID: tenant, OwnerID: owner, Module: ref.Module, TargetID: ref.TaskID, TargetNumber: ref.Number, TargetRevision: ref.Revision})
	}
	return tx.CreateInBatches(&rows, 100).Error
}

func rebuildDependencies(db *gorm.DB) error {
	var roots []models.Orchestration
	if err := db.Select("id", "tenant_id", "release_number").Where("online=?", true).Find(&roots).Error; err != nil {
		return err
	}
	for _, o := range roots {
		_, v, err := released(db, &o, o.ReleaseNumber)
		if err != nil {
			return err
		}
		refs, err := dependencies(db, &o, v)
		if err != nil {
			return err
		}
		if err = db.Transaction(func(tx *gorm.DB) error { return replaceDependencies(tx, o.TenantID, o.ID, refs) }); err != nil {
			return err
		}
	}
	return nil
}

type Impact struct {
	Upgraded       bool   `json:"upgraded"`
	Version        int64  `json:"version"`
	ID             uint   `json:"id"`
	Name           string `json:"name"`
	ReleaseNumber  int64  `json:"release_number"`
	TargetNumber   int64  `json:"target_number"`
	TargetRevision int64  `json:"target_revision"`
	Enabled        bool   `json:"enabled"`
	Schedule       string `json:"schedule"`
}

func (r *OrchestrationRepository) Impacts(ctx context.Context, tenant uint, module string, id uint) ([]Impact, error) {
	rows := []Impact{}
	err := r.db.WithContext(ctx).Table("orchestrator.release_dependencies AS d").
		Joins("JOIN orchestrator.orchestrations o ON o.tenant_id=d.tenant_id AND o.id=d.owner_id").
		Joins("JOIN orchestrator.orchestration_releases h ON h.tenant_id=o.tenant_id AND h.task_id=o.id AND h.number=o.release_number").
		Select("o.id,o.version,o.name,o.release_number,d.target_number,d.target_revision,o.enabled,o.schedule, h.action='upgrade' AS upgraded").
		Where("d.tenant_id=? AND d.module=? AND d.target_id=? AND o.online=? AND o.deleted_at IS NULL", tenant, module, id, true).
		Order("o.id,d.target_number").Scan(&rows).Error
	return rows, err
}

func supportedStep(s models.Step) bool {
	return len(s.Parameters) == 0 && (s.Provider == "develop" && (s.TaskType == "query" || s.TaskType == "workflow") || s.Provider == "orchestrator" && s.TaskType == "orchestration")
}

func matchingPins(steps models.Steps, base map[string]execution.ReleaseRef) map[string]execution.ReleaseRef {
	out := map[string]execution.ReleaseRef{}
	for _, s := range steps {
		p := base[s.ID]
		if supportedStep(s) && p.Module == s.Provider && p.TaskType == s.TaskType && p.TaskID == s.TaskID {
			out[s.ID] = p
		}
	}
	return out
}

func definition(o *models.Orchestration) models.OrchestrationDefinitionRequest {
	return models.OrchestrationDefinitionRequest{Name: o.Name, Description: o.Description, Steps: o.Steps, EditorLayout: o.EditorLayout, Enabled: o.DraftEnabled, Schedule: o.DraftSchedule, BusinessPeriod: o.BusinessPeriod, BusinessTimezone: o.BusinessTimezone}
}

// Read only the online head and the inherited pins, in a single batch. Draft
// equality is independent of schedule pauses, release numbers and update time.
func (r *OrchestrationRepository) ProductionList(ctx context.Context, tenant uint) ([]models.Orchestration, error) {
	var rows []struct {
		models.Orchestration
		HeadRevision int64
		HeadDigest   string
		BaseSnapshot string
	}
	err := r.db.WithContext(ctx).Table("orchestrator.orchestrations AS o").
		Joins("LEFT JOIN orchestrator.orchestration_releases h ON h.tenant_id=o.tenant_id AND h.task_id=o.id AND h.number=o.release_number AND o.online=?", true).
		Joins("LEFT JOIN orchestrator.orchestration_revisions b ON b.tenant_id=o.tenant_id AND b.task_id=o.id AND b.number=o.base_revision AND o.online=?", true).
		Select("o.*,h.revision AS head_revision,h.digest AS head_digest,b.snapshot AS base_snapshot").
		Where("o.tenant_id=? AND o.deleted_at IS NULL", tenant).Order("o.created_at DESC").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]models.Orchestration, 0, len(rows))
	for _, row := range rows {
		o := row.Orchestration
		if o.Online {
			var base models.VersionContent
			if row.HeadRevision <= 0 || json.Unmarshal([]byte(row.BaseSnapshot), &base) != nil {
				return nil, conflict
			}
			current := models.VersionContent{Definition: definition(&o), Pins: matchingPins(o.Steps, base.Pins)}
			_, digest, err := current.Encode()
			if err != nil {
				return nil, err
			}
			o.ProductionRevision = row.HeadRevision
			o.DraftChanged = digest != row.HeadDigest
		}
		out = append(out, o)
	}
	return out, nil
}

type VersionInspection struct {
	models.VersionContent
	Checks map[string]string `json:"checks"`
}

// Check archived pins including nested plans. Never substitute a newer release.
func (r *OrchestrationRepository) InspectVersion(ctx context.Context, o *models.Orchestration, n int64) (VersionInspection, error) {
	db := r.db.WithContext(ctx)
	v, _, err := revision(db, o, n)
	result := VersionInspection{VersionContent: v, Checks: map[string]string{}}
	if err != nil {
		return result, err
	}
	var refs []execution.ReleaseRef
	byStep := map[string][]execution.ReleaseRef{}
	for _, step := range v.Definition.Steps {
		pin, ok := v.Pins[step.ID]
		switch {
		case len(step.Parameters) > 0:
			result.Checks[step.ID] = "parameters"
		case !supportedStep(step):
			result.Checks[step.ID] = "unsupported"
		case !ok:
			result.Checks[step.ID] = "missing"
		default:
			nested, err := dependencies(db, o, models.VersionContent{Pins: map[string]execution.ReleaseRef{step.ID: pin}})
			if err != nil {
				return result, err
			}
			byStep[step.ID] = nested
			refs = append(refs, nested...)
		}
	}
	heads, err := execution.InspectProduction(db, o.TenantID, refs)
	if err != nil {
		return result, err
	}
	for id, targets := range byStep {
		state := "pinned"
		for _, p := range targets {
			h := heads[p.Module][p.TaskID]
			if !h.Accepts(p) {
				state = "withdrawn"
				break
			}
			if p.Number < h.Latest.Number {
				state = "newer"
			}
		}
		result.Checks[id] = state
	}
	return result, nil
}
