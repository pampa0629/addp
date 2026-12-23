package execution

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// BusinessBatch is frozen by the root scheduler. It carries no user parameters
// or credentials. The execution and its release remain separate identities.
type BusinessBatch struct {
	ID        string    `json:"id,omitempty"`
	Period    string    `json:"period"`
	Timezone  string    `json:"timezone"`
	Date      string    `json:"business_date"`
	PlannedAt time.Time `json:"planned_at"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
}

// BusinessInterval returns the previous complete period at the planned
// instant, never at the worker's current wall clock.
func BusinessInterval(period, zone string, planned time.Time) (BusinessBatch, error) {
	if planned.IsZero() || zone == "" || zone == "Local" || planned.Second() != 0 || planned.Nanosecond() != 0 {
		return BusinessBatch{}, ErrReleaseUnavailable
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return BusinessBatch{}, ErrReleaseUnavailable
	}
	local := planned.In(loc)
	var start, end time.Time
	switch period {
	case "hour":
		end = local.Add(-time.Duration(local.Minute()) * time.Minute)
		start = end.Add(-time.Hour)
	case "day", "month":
		y, m, d := local.Date()
		if period == "month" {
			d = 1
		}
		end = time.Date(y, m, d, 0, 0, 0, 0, loc)
		if period == "day" {
			start = time.Date(y, m, d-1, 0, 0, 0, 0, loc)
		} else {
			start = time.Date(y, m-1, 1, 0, 0, 0, 0, loc)
		}
	default:
		return BusinessBatch{}, ErrReleaseUnavailable
	}
	if !start.Before(end) || end.After(planned) {
		return BusinessBatch{}, ErrReleaseUnavailable
	}
	return BusinessBatch{Period: period, Timezone: zone, Date: start.Format(time.DateOnly), PlannedAt: planned.UTC(), Start: start.UTC(), End: end.UTC()}, nil
}

func (b *BusinessBatch) Valid() bool {
	if b == nil {
		return true
	}
	id, err := uuid.Parse(b.ID)
	if err != nil || id == uuid.Nil {
		return false
	}
	want, err := BusinessInterval(b.Period, b.Timezone, b.PlannedAt)
	return err == nil && b.Start.Equal(want.Start) && b.End.Equal(want.End) && b.Date == want.Date
}

// VisibleBatchRuns uses the same tenant and execution history scope as release health.
func (r *TaskExecutionRepository) VisibleBatchRuns(ctx context.Context, tenant, task uint, ids []string) (map[string]string, error) {
	if _, ok := ReadScopesFromContext(ctx); !ok || tenant == 0 || task == 0 || len(ids) > 30 {
		return nil, ErrReleaseUnavailable
	}
	visible := map[string]string{}
	if len(ids) == 0 {
		return visible, nil
	}
	filter := TaskExecutionFilter{TenantID: int(tenant), Module: ModuleOrchestrator, TaskType: TaskTypeOrchestration, SourceTaskID: NewSourceTaskIDFromUint(task)}
	var rows []TaskExecution
	if err := r.buildFilterQuery(ctx, filter).Select("execution_id", "status").Where("execution_id IN ? AND parent_execution_id IS NULL AND trigger_type=?", ids, TriggerTypeScheduled).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		visible[row.ExecutionID] = row.Status
	}
	return visible, nil
}
