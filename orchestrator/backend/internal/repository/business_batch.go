package repository

import (
	"context"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/common/scheduler"
	"github.com/addp/orchestrator/internal/models"
)

const batchPageSize = 30

// Calculate only a bounded tail of the calendar, including one extra slot
// for pagination. A repeated local trigger can map to the same natural day.
func batchCalendar(d models.OrchestrationDefinitionRequest, first, until time.Time) (*models.BatchPage, error) {
	page := &models.BatchPage{Items: []models.BatchSlot{}}
	loc, err := models.BusinessLocation(d.Schedule, d.BusinessPeriod, d.BusinessTimezone)
	if err != nil || loc == nil || !d.Enabled {
		return nil, conflict
	}
	cursor := until.In(loc)
	const lookback = batchPageSize + 5
	switch d.BusinessPeriod {
	case "hour":
		cursor = cursor.Add(-lookback * time.Hour)
	case "day":
		cursor = cursor.AddDate(0, 0, -lookback)
	case "month":
		cursor = time.Date(cursor.Year(), cursor.Month()-lookback, 1, 0, 0, 0, 0, loc)
	}
	if cursor.Before(first) {
		cursor = first.Add(-time.Second).In(loc)
	}
	builder := scheduler.NewExpressionBuilder()
	for cursor.Before(until) {
		due, err := builder.NextRunTime(d.Schedule, cursor)
		if err != nil || !due.After(cursor) {
			return nil, conflict
		}
		if !due.Before(until) {
			break
		}
		cursor = due
		b, err := execution.BusinessInterval(d.BusinessPeriod, d.BusinessTimezone, due)
		if err != nil {
			return nil, err
		}
		if n := len(page.Items); n > 0 && page.Items[n-1].Start.Equal(b.Start) {
			continue
		}
		page.Items = append(page.Items, models.BatchSlot{BusinessBatch: b, Status: "missed"})
	}
	if n := len(page.Items); n > batchPageSize {
		page.Items = page.Items[n-batchPageSize:]
		oldest := page.Items[0].PlannedAt
		page.Before = &oldest
	}
	for i, j := 0, len(page.Items)-1; i < j; i, j = i+1, j-1 {
		page.Items[i], page.Items[j] = page.Items[j], page.Items[i]
	}
	return page, nil
}

func (r *OrchestrationRepository) BatchHistory(ctx context.Context, o *models.Orchestration, number int64, before *time.Time, now time.Time) (*models.BatchPage, error) {
	if _, ok := execution.ReadScopesFromContext(ctx); !ok || number <= 0 || number > o.ReleaseNumber {
		return nil, conflict
	}
	db := r.db.WithContext(ctx)
	row, v, err := released(db, o, number)
	if err != nil {
		return nil, err
	}
	if row.FirstDueAt == nil {
		return nil, conflict
	}
	until := now.Add(time.Nanosecond)
	if number < o.ReleaseNumber {
		var next models.Release
		if err := versions(db, o).Where("number=?", number+1).Take(&next).Error; err != nil {
			return nil, err
		}
		if next.CreatedAt.Before(until) {
			until = next.CreatedAt
		}
	}
	if before != nil && before.Before(until) {
		until = *before
	}
	page, err := batchCalendar(v.Definition, *row.FirstDueAt, until)
	if err != nil || len(page.Items) == 0 {
		return page, err
	}
	starts := make([]int64, len(page.Items))
	for i, slot := range page.Items {
		starts[i] = slot.Start.Unix()
	}
	var records []models.BusinessBatch
	if err := db.Where("tenant_id=? AND task_id=? AND period=? AND start_unix IN ?", o.TenantID, o.ID, v.Definition.BusinessPeriod, starts).Find(&records).Error; err != nil {
		return nil, err
	}
	indexed := map[[2]int64]models.BusinessBatch{}
	ids := make([]string, 0, len(records))
	for _, b := range records {
		indexed[[2]int64{b.StartUnix, b.EndUnix}] = b
		ids = append(ids, b.ExecutionID)
	}
	visible, err := execution.NewTaskExecutionRepository(db).VisibleBatchRuns(ctx, o.TenantID, o.ID, ids)
	if err != nil {
		return nil, err
	}
	for i := range page.Items {
		slot := &page.Items[i]
		if b, ok := indexed[[2]int64{slot.Start.Unix(), slot.End.Unix()}]; ok {
			slot.Status = "unavailable"
			if status, allowed := visible[b.ExecutionID]; allowed {
				slot.ID, slot.ExecutionID, slot.ReleaseNumber, slot.Status = b.BatchID, b.ExecutionID, b.ReleaseNumber, status
			}
		} else if number == o.ReleaseNumber && o.Online && o.Enabled && o.NextRunAt != nil && slot.PlannedAt.Equal(*o.NextRunAt) {
			slot.Status = "due"
		}
	}
	return page, nil
}
