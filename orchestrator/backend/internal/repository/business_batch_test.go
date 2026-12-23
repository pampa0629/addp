package repository

import (
	"testing"
	"time"

	"github.com/addp/orchestrator/internal/models"
)

func TestBatchCalendarBoundsAndDST(t *testing.T) {
	d := models.OrchestrationDefinitionRequest{Enabled: true, BusinessPeriod: "hour", BusinessTimezone: "America/New_York", Schedule: "15 * * * *"}
	first := time.Date(2026, 11, 1, 4, 15, 0, 0, time.UTC)
	page, err := batchCalendar(d, first, first.Add(35*time.Hour))
	if err != nil || len(page.Items) != 30 || page.Before == nil || !page.Before.Equal(first.Add(5*time.Hour)) {
		t.Fatalf("page=%v err=%v", page, err)
	}
	page, err = batchCalendar(d, first, *page.Before)
	if err != nil || len(page.Items) != 5 || page.Before != nil || !page.Items[4].PlannedAt.Equal(first) || page.Items[2].Start.Equal(page.Items[3].Start) {
		t.Fatalf("older=%v err=%v", page, err)
	}
	d.BusinessPeriod, d.Schedule = "day", "15 1 * * *"
	page, err = batchCalendar(d, first, first.Add(24*time.Hour))
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("duplicate daily trigger: %v %v", page, err)
	}
	d.Schedule = "15 2 * * *"
	spring := time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC)
	page, err = batchCalendar(d, spring, spring.Add(23*time.Hour))
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("invented missing local instant: %v %v", page, err)
	}
}

func TestBusinessScheduleRejectsAmbiguousPeriods(t *testing.T) {
	for _, tc := range [][3]string{
		{"0 * * * *", "day", "UTC"}, {"@daily", "day", "UTC"}, {"0 2 * * *", "day", "Local"}, {"0 2 * * *", "", "UTC"}, {"0 2 * * *", "day", ""}, {"0 2 * * *", "day", "unknown"}, {"* * * * *", "hour", "UTC"}, {"61 * * * *", "hour", "UTC"}, {"0 2 2 * *", "month", "UTC"}, {"0 2 * * 1", "week", "UTC"},
	} {
		if _, err := models.BusinessLocation(tc[0], tc[1], tc[2]); err == nil {
			t.Fatal(tc)
		}
	}
}
