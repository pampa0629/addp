package repository

import (
	"context"
	"errors"

	"github.com/addp/common/execution"
	"github.com/addp/orchestrator/internal/models"
)

var (
	ErrDraftChanged    = errors.New("draft differs from online version")
	ErrNoDirectUpgrade = errors.New("no older direct references")
	ErrTargetChanged   = errors.New("target unavailable or no longer current")
)

type UpgradeStep struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Number   int64  `json:"number"`
	Revision int64  `json:"revision"`
}

type UpgradePreview struct {
	Version int64         `json:"version"`
	Digest  string        `json:"digest"`
	Changes []UpgradeStep `json:"changes"`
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
	if actor == 0 || !o.Online || o.Version != cmd.Version || o.ReleaseNumber != cmd.ReleaseNumber || (cmd.Action != "check" && cmd.Action != "apply") {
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
	for _, s := range v.Definition.Steps {
		old := v.Pins[s.ID]
		if old.Module != cmd.Module || old.TaskID != cmd.TaskID {
			continue
		}
		pin, ok := latest[s.ID]
		if !ok || pin.Number != cmd.Number || pin.Revision != cmd.Revision || pin.Number < old.Number {
			return nil, ErrTargetChanged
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
	if cmd.Action == "apply" && (!validMessage(cmd.Message) || cmd.Digest != digest) {
		return nil, conflict
	}
	plan.Digest = digest
	plan.revision, err = nextRevision(db, o, actor, cmd.Message, snapshot, digest)
	if err != nil {
		return nil, err
	}
	if cmd.Action == "apply" {
		clearScheduleAuthorization(o)
		plan.release = models.Release{TenantID: o.TenantID, TaskID: o.ID, ActorID: actor, Number: o.ReleaseNumber + 1, Revision: plan.revision.Number, Digest: digest, Action: "publish", Message: plan.revision.Message}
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
