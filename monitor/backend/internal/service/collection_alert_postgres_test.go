package service

import (
	"strings"
	"testing"
	"time"

	"github.com/addp/monitor/internal/models"
	"github.com/google/uuid"
)

func TestIntegrationPostgresCollectionAlertLifecycle(t *testing.T) {
	f := newLogRetryFixture(t, "email")
	tx := f.db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	alerts := NewPlatformAlertService(tx, nil, true, f.webhook, f.email, 3, 30*time.Second, time.Second, time.Second)
	dest, err := alerts.Save(t.Context(), 0, PlatformAlertDestinationInput{Name: uuid.NewString(), Channel: "email", Recipients: []string{"fixture@example.test"}, Categories: platformAlertCategories[:], EventTypes: []string{"opened", "resolved"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Second)
	var state collectionState
	var id uint
	for step := 0; step <= 17; step++ {
		p := pulseAt(step)
		if step < 11 {
			p.Online--
			p.Failed = 1
			p.TimedOut = 1
		}
		if step == 10 {
			state = collectionState{}
			continue
		}
		now := start.Add(time.Duration(step) * 15 * time.Second)
		for _, e := range state.observe(p, 1) {
			if err := reconcilePlatformAlert(tx, alerts, e, now); err != nil {
				t.Fatal(err)
			}
		}
		if step < 8 {
			continue
		}
		rows, err := alerts.Incidents(t.Context(), PlatformAlertFilter{Page: 1, PageSize: 5, Category: models.PlatformAlertCategoryCollection, Search: "抓取持续超时", Language: "zh-CN"}, "")
		if err != nil || len(rows.Data) != 1 {
			t.Fatalf("step %d rows %d: %v", step, len(rows.Data), err)
		}
		row := rows.Data[0]
		if step == 8 {
			id = row.ID
		}
		if row.ID != id || row.Name != "指标抓取持续超时" || (step < 14 && row.Status != "open") || (step >= 14 && row.Status != "resolved") {
			t.Fatalf("step %d: %+v", step, row)
		}
	}
	var deliveries []models.PlatformAlertDelivery
	if err := tx.Where("destination_id=?", dest.ID).Find(&deliveries).Error; err != nil || len(deliveries) != 2 {
		t.Fatalf("deliveries=%d: %v", len(deliveries), err)
	}
	for _, entry := range deliveries {
		if !strings.Contains(entry.Payload, "addp.platform-collection-alert/v1") || !strings.Contains(entry.Payload, "scrape_timeout") {
			t.Fatal("wrong payload")
		}
		if _, err := wecomPlatformAlertPayload(entry.Payload, entry.ID); err != nil {
			t.Fatal(err)
		}
		if err := alerts.send(t.Context(), entry, start); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.email.messages) != 2 || f.email.messages[0].Subject != "ADDP metrics collection health alert" {
		t.Fatal("wrong mail subject or count")
	}
}
