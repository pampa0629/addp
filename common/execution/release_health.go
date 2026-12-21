package execution

import (
	"context"
	"strconv"
	"time"

	"gorm.io/gorm"
)

// ReleaseRun deliberately excludes configs, raw failures and child results.
type ReleaseRun struct {
	ExecutionID     string    `json:"execution_id"`
	CreatedAt       time.Time `json:"created_at"`
	Status          string    `json:"status"`
	DurationMS      *int64    `json:"duration_ms,omitempty"`
	FailureCategory string    `json:"failure_category,omitempty"`
	ErrorCode       string    `json:"error_code,omitempty"`
}

type ReleaseSample struct {
	Number   int64        `json:"number"`
	Revision int64        `json:"revision"`
	First    *ReleaseRun  `json:"first,omitempty"`
	Recent   []ReleaseRun `json:"recent"`
}

type ReleaseHealth struct {
	Current  *ReleaseSample `json:"current"`
	Previous *ReleaseSample `json:"previous,omitempty"`
}

func releaseRun(item *TaskExecution) ReleaseRun {
	observation := Observe(item)
	category, _ := observation.ErrorDetails["category"].(string)
	code, _ := observation.ErrorDetails["code"].(string)
	if code == "" {
		code, _ = observation.ErrorDetails["error_code"].(string)
	}
	duration := item.ExecutionTimeMs
	if duration == nil && item.CompletedAt != nil && item.StartedAt != nil && !item.CompletedAt.Before(*item.StartedAt) {
		ms := item.CompletedAt.Sub(*item.StartedAt).Milliseconds()
		duration = &ms
	}
	return ReleaseRun{ExecutionID: item.ExecutionID, CreatedAt: item.CreatedAt, Status: item.Status, DurationMS: duration, FailureCategory: category, ErrorCode: code}
}

// SampleRelease uses the Owner's execution history scope. Both releases and
// their digests come from the Owner's immutable history, never the client.
func (r *TaskExecutionRepository) SampleRelease(ctx context.Context, tenant uint, ref ReleaseRef) (*ReleaseSample, error) {
	if _, ok := ReadScopesFromContext(ctx); !ok || tenant == 0 || ref.TaskID == 0 || ref.TaskType == "" || ref.Number < 1 || ref.Revision < 1 || len(ref.Digest) != 64 {
		return nil, ErrReleaseUnavailable
	}
	filter := TaskExecutionFilter{TenantID: int(tenant), Module: ref.Module, TaskType: ref.TaskType, SourceTaskID: NewSourceTaskIDFromUint(ref.TaskID)}
	q := r.buildFilterQuery(ctx, filter).Select("id", "execution_id", "created_at", "status", "started_at", "completed_at", "execution_time_ms", "error_details")
	match := func(path, value string) { q = WithConfigString(q, path, value) }
	switch ref.Module {
	case ModuleDevelop:
		const origin = "inputs.task_origin."
		match(origin+"environment", "production")
		match(origin+"plan_hash", ref.Digest)
		for _, field := range []struct {
			key   string
			value int64
		}{{"release_number", ref.Number}, {"revision_number", ref.Revision}} {
			if q.Dialector.Name() == "sqlite" {
				// SQLite json_extract returns numbers as integers, unlike #>> / JSON_UNQUOTE.
				q = q.Where("json_extract(execution_config, ?) = ?", "$."+origin+field.key, field.value)
			} else {
				match(origin+field.key, strconv.FormatInt(field.value, 10))
			}
		}
	case ModuleOrchestrator:
		const origin = "production.release."
		match("schema_version", ProductionSchema)
		match(origin+"module", ref.Module)
		match(origin+"task_id", strconv.FormatUint(uint64(ref.TaskID), 10))
		match(origin+"task_type", ref.TaskType)
		match(origin+"number", strconv.FormatInt(ref.Number, 10))
		match(origin+"revision", strconv.FormatInt(ref.Revision, 10))
		match(origin+"digest", ref.Digest)
	default:
		return nil, ErrReleaseUnavailable
	}
	const limit = 20
	var items []TaskExecution
	if err := q.Session(&gorm.Session{}).Order("created_at DESC, id DESC").Limit(limit).Find(&items).Error; err != nil {
		return nil, err
	}
	out := &ReleaseSample{Number: ref.Number, Revision: ref.Revision, Recent: make([]ReleaseRun, len(items))}
	for i := range items {
		out.Recent[i] = releaseRun(&items[i])
	}
	if len(items) == limit {
		var first TaskExecution
		if err := q.Order("created_at ASC, id ASC").Take(&first).Error; err != nil {
			return nil, err
		}
		run := releaseRun(&first)
		out.First = &run
	} else if len(items) > 0 {
		out.First = &out.Recent[len(items)-1]
	}
	return out, nil
}

// A nil reference marks a withdrawal. Never bridge a withdrawal when comparing.
func (r *TaskExecutionRepository) ReleaseHistoryHealth(ctx context.Context, tenant uint, number int64, lookup func(int64) (*ReleaseRef, error)) (*ReleaseHealth, error) {
	if number <= 0 {
		return nil, ErrReleaseUnavailable
	}
	result := &ReleaseHealth{}
	for n := number; n > 0 && n >= number-1; n-- {
		ref, err := lookup(n)
		if err != nil {
			return nil, err
		}
		if ref == nil {
			if n == number {
				return nil, ErrReleaseUnavailable
			}
			break
		}
		sample, err := r.SampleRelease(ctx, tenant, *ref)
		if err != nil {
			return nil, err
		}
		if n == number {
			result.Current = sample
		} else {
			result.Previous = sample
		}
	}
	return result, nil
}
