package repository

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/addp/common/execution"
	"github.com/addp/orchestrator/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var conflict = execution.ErrReleaseUnavailable

func versions(db *gorm.DB, o *models.Orchestration) *gorm.DB {
	return db.Where("tenant_id=? AND task_id=?", o.TenantID, o.ID)
}

func revision(db *gorm.DB, o *models.Orchestration, n int64) (models.VersionContent, string, error) {
	var v models.VersionContent
	var row models.Revision
	if err := versions(db, o).Where("number=?", n).Take(&row).Error; err != nil {
		return v, "", err
	}
	if fmt.Sprintf("%x", sha256.Sum256([]byte(row.Snapshot))) != row.Digest || json.Unmarshal([]byte(row.Snapshot), &v) != nil {
		return v, "", conflict
	}
	return v, row.Digest, nil
}

func (r *OrchestrationRepository) Version(ctx context.Context, o *models.Orchestration, n int64) (models.VersionContent, error) {
	v, _, err := revision(r.db.WithContext(ctx), o, n)
	return v, err
}

func draft(db *gorm.DB, o *models.Orchestration) (models.VersionContent, map[string]execution.ReleaseRef, error) {
	v := models.VersionContent{Definition: definition(o), Pins: map[string]execution.ReleaseRef{}}
	var base models.VersionContent
	if o.BaseRevision > 0 {
		var err error
		base, _, err = revision(db, o, o.BaseRevision)
		if err != nil {
			return v, nil, err
		}
	}
	var targets []execution.ReleaseRef
	for _, step := range o.Steps {
		if supportedStep(step) {
			targets = append(targets, execution.ReleaseRef{Module: step.Provider, TaskID: step.TaskID})
		}
	}
	heads, err := execution.InspectProduction(db, o.TenantID, targets)
	if err != nil {
		return v, nil, err
	}
	latest := map[string]execution.ReleaseRef{}
	for _, s := range o.Steps {
		if !supportedStep(s) {
			continue
		}
		h := heads[s.Provider][s.TaskID]
		if h.Latest.TaskType == s.TaskType && h.Accepts(h.Latest) {
			latest[s.ID] = h.Latest
		}
	}
	v.Pins = matchingPins(o.Steps, base.Pins)
	return v, latest, nil
}

func (r *OrchestrationRepository) History(ctx context.Context, o *models.Orchestration, before int64) (*models.VersionHistory, error) {
	db := r.db.WithContext(ctx)
	v, latest, err := draft(db, o)
	if err != nil {
		return nil, err
	}
	h := &models.VersionHistory{Task: *o, Draft: v, Latest: latest}
	if before == 0 && o.Online && !o.Enabled && o.Schedule != "" {
		_, live, err := released(db, o, o.ReleaseNumber)
		if err != nil {
			return nil, err
		}
		h.Resumable = live.Definition.Enabled
	}
	page := func() *gorm.DB {
		q := versions(db, o)
		if before > 0 {
			q = q.Where("number < ?", before)
		}
		return q.Order("number DESC").Limit(20)
	}
	if err = page().Omit("snapshot").Find(&h.Revisions).Error; err != nil {
		return nil, err
	}
	return h, page().Find(&h.Releases).Error
}

func (r *OrchestrationRepository) SaveVersion(ctx context.Context, o *models.Orchestration, actor uint, cmd models.VersionCommand) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked models.Orchestration
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND tenant_id=? AND version=?", o.ID, o.TenantID, cmd.Version).Take(&locked).Error; err != nil {
			return err
		}
		if actor == 0 {
			return conflict
		}
		if cmd.Action == "restore" {
			v, _, err := revision(tx, &locked, cmd.Number)
			if err != nil {
				return err
			}
			d := v.Definition
			locked.BusinessPeriod, locked.BusinessTimezone = d.BusinessPeriod, d.BusinessTimezone
			locked.Name, locked.Description, locked.Steps, locked.EditorLayout = d.Name, d.Description, d.Steps, d.EditorLayout
			locked.DraftEnabled, locked.DraftSchedule, locked.BaseRevision = d.Enabled, d.Schedule, cmd.Number
			return NewOrchestrationRepository(tx).UpdateForTenant(&locked)
		}
		if cmd.Action != "submit" || !validMessage(cmd.Message) {
			return conflict
		}
		v, latest, err := draft(tx, &locked)
		if err != nil {
			return err
		}
		for id, n := range cmd.Upgrade {
			ref, ok := latest[id]
			if !ok || ref.Number != n {
				return conflict
			}
			v.Pins[id] = ref
		}
		snapshot, digest, err := v.Encode()
		if err != nil {
			return err
		}
		row, err := nextRevision(tx, &locked, actor, cmd.Message, snapshot, digest)
		if err != nil {
			return err
		}
		if err = tx.Create(&row).Error; err != nil {
			return err
		}
		return tx.Model(&locked).Updates(map[string]any{"base_revision": row.Number, "version": locked.Version + 1}).Error
	})
}

func nextRevision(db *gorm.DB, o *models.Orchestration, actor uint, message, snapshot, digest string) (models.Revision, error) {
	var last models.Revision
	if err := versions(db, o).Select("number", "digest").Order("number DESC").Limit(1).Find(&last).Error; err != nil {
		return models.Revision{}, err
	}
	if digest == last.Digest {
		return models.Revision{}, conflict
	}
	return models.Revision{TenantID: o.TenantID, TaskID: o.ID, Number: last.Number + 1, Snapshot: snapshot, Digest: digest, ActorID: actor, Message: strings.TrimSpace(message)}, nil
}

func validMessage(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= 500
}

func released(db *gorm.DB, o *models.Orchestration, n int64) (models.Release, models.VersionContent, error) {
	var row models.Release
	if err := versions(db, o).Where("number=?", n).Take(&row).Error; err != nil {
		return row, models.VersionContent{}, err
	}
	v, digest, err := revision(db, o, row.Revision)
	if err != nil {
		return row, v, err
	}
	if row.Action == "offline" || digest != row.Digest || !ValidPins(v.Definition.Steps, v.Pins) {
		return row, v, conflict
	}
	return row, v, nil
}

func ValidPins(steps models.Steps, pins map[string]execution.ReleaseRef) bool {
	if len(steps) == 0 || len(steps) != len(pins) {
		return false
	}
	for _, s := range steps {
		p := pins[s.ID]
		if p.Module != s.Provider || p.TaskType != s.TaskType || p.TaskID != s.TaskID || len(s.Parameters) != 0 || p.ManualOnly || p.Number < 1 || p.Revision < 1 || len(p.Digest) != 64 {
			return false
		}
		if !supportedStep(s) {
			return false
		}
	}
	return true
}

// Archived children use their parent's pinned number even if the online head advanced.
func LoadProduction(tx *gorm.DB, o *models.Orchestration, n int64, child *execution.ReleaseRef) error {
	if child == nil && (!o.Online || n != o.ReleaseNumber) {
		return conflict
	}
	row, v, err := released(tx, o, n)
	if err != nil {
		return err
	}
	if child != nil && *child != row.Ref() {
		return conflict
	}
	if child == nil && o.Enabled && (o.Schedule != v.Definition.Schedule || !v.Definition.Enabled) {
		return conflict
	}
	o.BusinessPeriod, o.BusinessTimezone = v.Definition.BusinessPeriod, v.Definition.BusinessTimezone
	o.Name, o.Steps = v.Definition.Name, v.Definition.Steps
	o.Production = &execution.ProductionPlan{Release: row.Ref(), Steps: v.Pins}
	return nil
}

func dependencies(tx *gorm.DB, o *models.Orchestration, v models.VersionContent) ([]execution.ReleaseRef, error) {
	var out []execution.ReleaseRef
	seen := map[execution.ReleaseRef]bool{}
	add := func(content models.VersionContent) {
		for _, p := range content.Pins {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	add(v)
	for i := 0; i < len(out); i++ {
		p := out[i]
		if p.Module != execution.ModuleOrchestrator {
			continue
		}
		if p.TaskID == o.ID {
			return nil, conflict
		}
		row, nested, err := released(tx, &models.Orchestration{ID: p.TaskID, TenantID: o.TenantID}, p.Number)
		if err != nil || row.Ref() != p {
			return nil, conflict
		}
		add(nested)
	}
	return out, nil
}

// Prepare outside the transaction so System authorization never holds database locks.
func (r *OrchestrationRepository) PrepareRelease(ctx context.Context, o *models.Orchestration, actor uint, cmd models.VersionCommand) (models.Release, error) {
	row := models.Release{TenantID: o.TenantID, TaskID: o.ID, Number: o.ReleaseNumber + 1, ActorID: actor, Action: cmd.Action, Message: strings.TrimSpace(cmd.Message)}
	if actor == 0 || !validMessage(cmd.Message) || cmd.Version != o.Version {
		return row, conflict
	}
	db := r.db.WithContext(ctx)
	var v models.VersionContent
	var err error
	switch cmd.Action {
	case "publish":
		row.Revision = cmd.Number
		v, row.Digest, err = revision(db, o, cmd.Number)
	case "rollback", "offline", "pause", "resume":
		n := o.ReleaseNumber
		if cmd.Action == "rollback" {
			if cmd.Number >= n {
				return row, conflict
			}
			n = cmd.Number
			row.RollbackFrom = n
		} else if !o.Online || cmd.Number != n || cmd.Action == "pause" && !o.Enabled || cmd.Action == "resume" && o.Enabled {
			return row, conflict
		}
		var prev models.Release
		prev, v, err = released(db, o, n)
		row.Revision, row.Digest = prev.Revision, prev.Digest
	default:
		return row, conflict
	}
	if err != nil || !ValidPins(v.Definition.Steps, v.Pins) || cmd.Digest != row.Digest {
		return row, conflict
	}
	o.BusinessPeriod, o.BusinessTimezone = v.Definition.BusinessPeriod, v.Definition.BusinessTimezone
	o.Enabled, o.Schedule = v.Definition.Enabled, v.Definition.Schedule
	if cmd.Action == "resume" && (!o.Enabled || o.Schedule == "") {
		return row, conflict
	}
	if cmd.Action == "offline" || cmd.Action == "pause" {
		o.Enabled = false
	}
	if cmd.Action == "offline" {
		o.Schedule = ""
	}
	if o.Schedule == "" {
		o.Enabled = false
	}
	clearScheduleAuthorization(o)
	return row, nil
}

func clearScheduleAuthorization(o *models.Orchestration) {
	o.AuthorizationRef = nil
	o.AuthorizationSubjectID = nil
	o.AuthorizationDefinitionHash = nil
	o.AuthorizationPrincipalID = nil
	o.AuthorizationMembershipID = nil
	o.AuthorizationVersion = nil
	o.AuthorizedAt = nil
	o.NextRunAt = nil
}

func (r *OrchestrationRepository) Activate(ctx context.Context, o *models.Orchestration, row models.Release) error {
	return r.activate(ctx, o, row, nil)
}

func (r *OrchestrationRepository) activate(ctx context.Context, o *models.Orchestration, row models.Release, upgrade *UpgradePlan) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked models.Orchestration
		if err := tx.Omit("steps", "editor_layout").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND tenant_id=? AND version=?", row.TaskID, row.TenantID, o.Version).Take(&locked).Error; err != nil {
			return err
		}
		fields := []string{"version", "online", "release_number", "enabled", "schedule", "next_run_at", "authorization_ref", "authorization_subject_id", "authorization_definition_hash", "authorization_principal_id", "authorization_membership_id", "authorization_version", "authorized_at", "updated_at"}
		if upgrade != nil {
			if !locked.Online || locked.ReleaseNumber+1 != row.Number || locked.Version != upgrade.Version {
				return conflict
			}
			if row.Action == "upgrade" {
				if err := tx.Create(&upgrade.revision).Error; err != nil {
					return err
				}
				o.BaseRevision = row.Revision
				fields = append(fields, "base_revision")
			}
		}
		var previous, current []execution.ReleaseRef
		if locked.Online {
			_, v, err := released(tx, &locked, locked.ReleaseNumber)
			if err != nil {
				return err
			}
			previous, err = dependencies(tx, &locked, v)
			if err != nil {
				return err
			}
		}
		offline := row.Action == "offline"
		if !offline {
			v, digest, err := revision(tx, &locked, row.Revision)
			if err != nil || digest != row.Digest || !ValidPins(v.Definition.Steps, v.Pins) {
				return conflict
			}
			current, err = dependencies(tx, &locked, v)
			if err != nil {
				return err
			}
		}
		if err := execution.ChangeProduction(tx, row.TenantID, row.Ref(), offline, previous, current); err != nil {
			return err
		}
		if upgrade != nil {
			// ChangeProduction locks dependencies in key order but accepts older pins.
			// Read the locked head again, bypassing MySQL's consistent-read snapshot.
			pin := upgrade.pin
			heads, err := execution.InspectProduction(tx.Clauses(clause.Locking{Strength: "UPDATE"}), row.TenantID, []execution.ReleaseRef{pin})
			if err != nil {
				return err
			}
			if heads[pin.Module][pin.TaskID].Latest != pin {
				return conflict
			}
		}
		if o.Enabled && o.BusinessPeriod != "" && !offline {
			if o.NextRunAt == nil {
				return conflict
			}
			row.FirstDueAt = o.NextRunAt
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		if err := replaceDependencies(tx, row.TenantID, row.TaskID, current); err != nil {
			return err
		}
		o.Online = !offline
		o.ReleaseNumber = row.Number
		o.Version++
		return tx.Model(&locked).Select(fields).Updates(o).Error
	})
}

func (r *OrchestrationRepository) ReleaseHealth(ctx context.Context, o *models.Orchestration, n int64) (*execution.ReleaseHealth, error) {
	db := r.db.WithContext(ctx)
	repo := execution.NewTaskExecutionRepository(db)
	return repo.ReleaseHistoryHealth(ctx, o.TenantID, n, func(number int64) (*execution.ReleaseRef, error) {
		var row models.Release
		if err := versions(db, o).Where("number=?", number).Take(&row).Error; err != nil {
			return nil, err
		}
		if row.Action == "offline" {
			return nil, nil
		}
		ref := row.Ref()
		return &ref, nil
	})
}
