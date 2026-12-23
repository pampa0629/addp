package service

import (
	"bytes"
	"encoding/json"
	"fmt"

	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/models"
	orchmodels "github.com/addp/orchestrator/internal/models"
	"github.com/addp/orchestrator/internal/repository"
)

const executionPlanVersion = "orchestrator.execution/v1"

type executionPlan struct {
	Production *commonExecution.ProductionPlan `json:"production,omitempty"`
	Version    string                          `json:"schema_version"`
	Steps      orchmodels.Steps                `json:"steps"`
}

// Task identity uses decimal text in the private snapshot because JSONMap and
// PostgreSQL JSON decoding otherwise round integers above 2^53 through float64.
type frozenStepFields orchmodels.Step
type frozenExecutionStep struct {
	frozenStepFields
	TaskID uint `json:"task_id,string"`
}
type frozenExecutionPlan struct {
	Production *commonExecution.ProductionPlan `json:"production,omitempty"`
	Version    string                          `json:"schema_version"`
	Steps      []frozenExecutionStep           `json:"steps"`
}

func freezeExecutionPlan(steps orchmodels.Steps) (models.JSONMap, error) {
	return freezePlan(steps, nil)
}
func freezePlan(steps orchmodels.Steps, production *commonExecution.ProductionPlan) (models.JSONMap, error) {
	if err := orchmodels.ValidateSteps(steps); err != nil {
		return nil, err
	}
	frozen := frozenExecutionPlan{Version: executionPlanVersion, Steps: make([]frozenExecutionStep, len(steps))}
	if production != nil {
		if !repository.ValidPins(steps, production.Steps) {
			return nil, commonExecution.ErrReleaseUnavailable
		}
		frozen.Version = commonExecution.ProductionSchema
		frozen.Production = production
	}
	for i, step := range steps {
		frozen.Steps[i] = frozenExecutionStep{frozenStepFields: frozenStepFields(step), TaskID: step.TaskID}
	}
	data, err := json.Marshal(frozen)
	if err != nil {
		return nil, err
	}
	var result models.JSONMap
	err = json.Unmarshal(data, &result)
	return result, err
}

func readExecutionPlan(value models.JSONMap) (*executionPlan, error) {
	if _, err := commonExecution.DisplayLanguage(&commonExecution.TaskExecution{ExecutionConfig: value}); err != nil {
		return nil, err
	}
	// Common snapshot facts are outside the private orchestration plan. Invalid
	// optional tracing cannot invalidate an otherwise valid execution plan.
	planConfig := make(models.JSONMap, len(value))
	for key, item := range value {
		if key != commonExecution.DisplayLanguageKey && key != commonExecution.ObservabilityKey {
			planConfig[key] = item
		}
	}
	data, err := json.Marshal(planConfig)
	if err != nil {
		return nil, err
	}
	var frozen frozenExecutionPlan
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&frozen); err != nil {
		return nil, err
	}
	plan := executionPlan{Version: frozen.Version, Steps: make(orchmodels.Steps, len(frozen.Steps))}
	for i, step := range frozen.Steps {
		plan.Steps[i] = orchmodels.Step(step.frozenStepFields)
		plan.Steps[i].TaskID = step.TaskID
	}
	if plan.Version == commonExecution.ProductionSchema {
		plan.Production = frozen.Production
		if frozen.Production == nil || !frozen.Production.Batch.Valid() || !repository.ValidPins(plan.Steps, frozen.Production.Steps) {
			return nil, commonExecution.ErrReleaseUnavailable
		}
	} else if _, ok := value["production"]; ok || plan.Version != executionPlanVersion {
		return nil, fmt.Errorf("execution plan version is invalid")
	}
	if err = orchmodels.ValidateSteps(plan.Steps); err != nil {
		return nil, err
	}
	return &plan, nil
}

func readStepResults(metadata models.JSONMap) (orchmodels.StepResults, error) {
	results := orchmodels.StepResults{}
	if metadata["step_results"] == nil {
		return results, nil
	}
	data, err := json.Marshal(metadata["step_results"])
	if err == nil {
		err = json.Unmarshal(data, &results)
	}
	return results, err
}

func planProgress(steps orchmodels.Steps, results orchmodels.StepResults) int {
	successful := 0
	for _, step := range steps {
		if results[step.ID].Status == "success" {
			successful++
		}
	}
	if len(steps) == 0 {
		return 0
	}
	return successful * 100 / len(steps)
}

func freezeStepResults(results orchmodels.StepResults) (map[string]interface{}, error) {
	data, err := json.Marshal(results)
	if err != nil {
		return nil, err
	}
	var result map[string]interface{}
	err = json.Unmarshal(data, &result)
	return result, err
}
