package execution

import (
	"encoding/json"
	"gorm.io/gorm"
)

const ProductionSchema = "orchestrator.production/v1"

// ProductionStep reads only the authoritative parent's dispatch intent. A
// malformed production snapshot must never be treated as a development run.
func ProductionStep(parent *TaskExecution, module, kind string, id uint, trigger string) (*ReleaseRef, error) {
	raw, present := parent.ExecutionConfig["production"]
	if !present && parent.ExecutionConfig["schema_version"] != ProductionSchema {
		return nil, nil
	}
	if parent.ExecutionConfig["schema_version"] != ProductionSchema || parent.Module != ModuleOrchestrator || parent.TaskType != TaskTypeOrchestration || parent.Status != ExecutionStatusRunning || parent.TriggerType != trigger || parent.CurrentStep == nil || parent.LeaseToken == nil || parent.LeaseExpiresAt == nil {
		return nil, ErrReleaseUnavailable
	}
	source, err := ParseSourceTaskIDUint(parent.SourceTaskID)
	var plan ProductionPlan
	data, e := json.Marshal(raw)
	if err != nil || e != nil || json.Unmarshal(data, &plan) != nil || plan.Release.Module != ModuleOrchestrator || plan.Release.TaskType != TaskTypeOrchestration || plan.Release.TaskID != source || plan.Release.Number <= 0 || len(plan.Release.Digest) != 64 {
		return nil, ErrReleaseUnavailable
	}
	step := *parent.CurrentStep
	ref := plan.Steps[step]
	if step == "" || ref.Module != module || ref.TaskType != kind || ref.TaskID != id || ref.ManualOnly || ref.Number <= 0 || ref.Revision <= 0 || len(ref.Digest) != 64 {
		return nil, ErrReleaseUnavailable
	}
	results := map[string]struct {
		Phase  string `json:"phase"`
		Status string `json:"status"`
	}{}
	data, e = json.Marshal(parent.Metadata["step_results"])
	if e != nil || json.Unmarshal(data, &results) != nil || results[step].Phase != "dispatching" || results[step].Status != "running" || parent.Metadata["accepted_step"] == step {
		return nil, ErrReleaseUnavailable
	}
	return &ref, nil
}

// ConsumeProductionStep is called with the parent locked for update, in the
// child insert transaction. Only one dispatch can be in flight per parent.
func ConsumeProductionStep(tx *gorm.DB, parent *TaskExecution, module, kind string, id uint, trigger string) (*ReleaseRef, error) {
	ref, err := ProductionStep(parent, module, kind, id, trigger)
	if err != nil || ref == nil {
		return ref, err
	}
	now, err := DatabaseNow(tx)
	if err != nil {
		return nil, err
	}
	if !parent.LeaseExpiresAt.After(now) {
		return nil, ErrReleaseUnavailable
	}
	parent.Metadata["accepted_step"] = *parent.CurrentStep
	if err = tx.Model(parent).UpdateColumn("metadata", parent.Metadata).Error; err != nil {
		return nil, err
	}
	return ref, nil
}
