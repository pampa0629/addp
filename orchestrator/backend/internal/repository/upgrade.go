package repository

import (
	"context"
	"errors"
	"strings"

	"github.com/addp/common/execution"
	"github.com/addp/orchestrator/internal/models"
)

var (
	ErrRollbackUnavailable = errors.New("cannot prove direct upgrade")
	ErrDraftChanged        = errors.New("draft differs from online version")
	ErrNoDirectUpgrade     = errors.New("no older direct references")
	ErrTargetChanged       = errors.New("target unavailable or no longer current")
)

type UpgradeStep struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Number   int64  `json:"number"`
	Revision int64  `json:"revision"`
}

type UpgradePreview struct {
	RestoreNumber   int64         `json:"restore_number,omitempty"`
	RestoreRevision int64         `json:"restore_revision,omitempty"`
	Version         int64         `json:"version"`
	Digest          string        `json:"digest"`
	Changes         []UpgradeStep `json:"changes"`
}

type UpgradePlan struct {
	UpgradePreview
	revision models.Revision
	pin      execution.ReleaseRef
	release  models.Release
}

// Rebuild from the tenant's immutable releases on both check and apply. The
// caller supplies identities only, never pins, resource bindings or a snapshot.
func (r *OrchestrationRepository) PrepareUpgrade(ctx context.Context, o *models.Orchestration, actor uint, cmd models.UpgradeCommand) (*UpgradePlan, error) {
	if actor == 0 || !o.Online || o.Version != cmd.Version || o.ReleaseNumber != cmd.ReleaseNumber || (cmd.Action != "check" && cmd.Action != "apply" && !cmd.RollingBack()) {
		return nil, conflict
	}
	db := r.db.WithContext(ctx)
	live, v, err := released(db, o, o.ReleaseNumber)
	if err != nil {
		return nil, err
	}
	saved, latest, err := draft(db, o)
	if err != nil {
		return nil, err
	}
	_, digest, err := saved.Encode()
	if err != nil {
		return nil, err
	}
	if digest != live.Digest {
		return nil, ErrDraftChanged
	}
	plan := &UpgradePlan{}
	plan.Version = o.Version
	// Reconstruct the exact upgrade from its predecessor. A digest match
	// proves that no unrelated step, parameter, resource or schedule changed.
	var previous models.Release
	var original models.VersionContent
	if cmd.RollingBack() {
		if live.Action != "upgrade" || live.Number <= 1 {
			return nil, ErrRollbackUnavailable
		}
		previous, original, err = released(db, o, live.Number-1)
		if err != nil {
			return nil, err
		}
		plan.RestoreNumber, plan.RestoreRevision = previous.Number, previous.Revision
	}
	for _, s := range v.Definition.Steps {
		old := v.Pins[s.ID]
		if old.Module != cmd.Module || old.TaskID != cmd.TaskID {
			continue
		}
		pin, ok := latest[s.ID]
		if !ok || pin.Number != cmd.Number || pin.Revision != cmd.Revision || pin.Number < old.Number {
			return nil, ErrTargetChanged
		}
		if cmd.RollingBack() {
			if old != pin {
				return nil, ErrRollbackUnavailable
			}
			before := original.Pins[s.ID]
			if before == old {
				continue
			}
			if before.Module != old.Module || before.TaskID != old.TaskID || before.TaskType != old.TaskType || before.Number >= old.Number {
				return nil, ErrRollbackUnavailable
			}
			plan.Changes = append(plan.Changes, UpgradeStep{ID: s.ID, Name: s.Name, Number: before.Number, Revision: before.Revision})
			plan.pin = pin
			v.Pins[s.ID] = before
			continue
		}
		if old == pin {
			continue
		}
		plan.Changes = append(plan.Changes, UpgradeStep{ID: s.ID, Name: s.Name, Number: old.Number, Revision: old.Revision})
		plan.pin = pin
		v.Pins[s.ID] = pin
	}
	if len(plan.Changes) == 0 {
		return nil, ErrNoDirectUpgrade
	}
	if models.ValidateSteps(v.Definition.Steps) != nil || !ValidPins(v.Definition.Steps, v.Pins) {
		return nil, conflict
	}
	refs, err := dependencies(db, o, v)
	if err != nil {
		return nil, err
	}
	heads, err := execution.InspectProduction(db, o.TenantID, refs)
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		if !heads[ref.Module][ref.TaskID].Accepts(ref) {
			return nil, conflict
		}
	}
	if heads[cmd.Module][cmd.TaskID].Latest != plan.pin {
		return nil, ErrTargetChanged
	}
	snapshot, digest, err := v.Encode()
	if err != nil {
		return nil, err
	}
	if cmd.Applying() && (!validMessage(cmd.Message) || cmd.Digest != digest) {
		return nil, conflict
	}
	plan.Digest = digest
	o.BusinessPeriod, o.BusinessTimezone = v.Definition.BusinessPeriod, v.Definition.BusinessTimezone
	if cmd.RollingBack() {
		if digest != previous.Digest {
			return nil, ErrRollbackUnavailable
		}
		if cmd.Applying() {
			clearScheduleAuthorization(o)
			plan.release = models.Release{TenantID: o.TenantID, TaskID: o.ID, ActorID: actor, Number: o.ReleaseNumber + 1, Revision: previous.Revision, Digest: digest, Action: "rollback", RollbackFrom: previous.Number, Message: strings.TrimSpace(cmd.Message)}
		}
		return plan, nil
	}
	plan.revision, err = nextRevision(db, o, actor, cmd.Message, snapshot, digest)
	if err != nil {
		return nil, err
	}
	if cmd.Action == "apply" {
		clearScheduleAuthorization(o)
		plan.release = models.Release{TenantID: o.TenantID, TaskID: o.ID, ActorID: actor, Number: o.ReleaseNumber + 1, Revision: plan.revision.Number, Digest: digest, Action: "upgrade", Message: plan.revision.Message}
	}
	return plan, nil
}

func (r *OrchestrationRepository) ApplyUpgrade(ctx context.Context, o *models.Orchestration, plan *UpgradePlan) (models.Release, error) {
	row := plan.release
	if row.TaskID != o.ID || row.TenantID != o.TenantID || row.Number == 0 {
		return row, conflict
	}
	return row, r.activate(ctx, o, row, plan)
}
