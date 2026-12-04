package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/addp/monitor/internal/models"
	"github.com/addp/monitor/internal/resourcequery"
	"github.com/google/uuid"
)

type fixtureHighGoExpiries map[string]resourcequery.HighGoCredentialExpiry

func (s fixtureHighGoExpiries) HighGoCredentialExpiries(context.Context, time.Time) (map[string]resourcequery.HighGoCredentialExpiry, error) {
	return s, nil
}

func TestIntegrationPostgresHighGoCredentialExpiryLifecycle(t *testing.T) {
	f := newLogRetryFixture(t, "email")
	tx := f.db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	alerts := NewPlatformAlertService(tx, nil, true, f.webhook, f.email, 3, 30*time.Second, time.Second, time.Second)
	dest, err := alerts.Save(t.Context(), 0, PlatformAlertDestinationInput{
		Name: uuid.NewString(), Channel: "email", Recipients: []string{"fixture@example.test"},
		Categories: []string{models.PlatformAlertCategoryCredentialExpiry}, EventTypes: []string{"opened", "resolved"}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Second)
	businessExpiry := start.Add(48*time.Hour + time.Minute)
	sysssoExpiry := start.Add(48*time.Hour + 2*time.Minute)
	evaluator := HighGoCredentialExpiryEvaluator{alerts: alerts}
	incidents := func(status string) []models.PlatformAlertIncident {
		t.Helper()
		var out []models.PlatformAlertIncident
		if err := tx.Where("category=? AND status=?", models.PlatformAlertCategoryCredentialExpiry, status).Order("subject_id").Find(&out).Error; err != nil {
			t.Fatal(err)
		}
		return out
	}
	run := func(offset time.Duration, missing bool) {
		t.Helper()
		at := start.Add(offset)
		evaluator.source = fixtureHighGoExpiries{
			"business": {ExpiresAt: businessExpiry, ObservedAt: at},
			"syssso":   {ExpiresAt: sysssoExpiry, ObservedAt: at},
		}
		if missing {
			evaluator.source = fixtureHighGoExpiries{}
		}
		if err := evaluator.evaluate(t.Context(), at); err != nil {
			t.Fatal(err)
		}
	}
	run(0, false)
	if len(incidents("open")) != 0 {
		t.Fatal("warning opened above 48 hours")
	}
	run(time.Minute, false)
	first := incidents("open")
	if len(first) != 1 || first[0].SubjectID != "business" || first[0].CredentialExpiryEvidence == nil || !first[0].CredentialExpiryEvidence.ExpiresAt.Equal(businessExpiry) {
		t.Fatalf("business warning evidence %+v", first)
	}
	run(2*time.Minute, false)
	run(3*time.Minute, true)
	if got := incidents("open"); len(got) != 2 || got[0].ID != first[0].ID || got[1].SubjectID != "syssso" {
		t.Fatalf("missing samples closed or duplicated warnings: %+v", got)
	}
	businessExpiry, sysssoExpiry = start.Add(7*24*time.Hour), start.Add(7*24*time.Hour)
	run(4*time.Minute, false)
	closed := incidents("resolved")
	if len(closed) != 2 || closed[0].ID != first[0].ID || closed[1].SubjectID != "syssso" {
		t.Fatalf("renewed credentials did not close original events: %+v", closed)
	}
	var delivery []models.PlatformAlertDelivery
	if err := tx.Where("destination_id=?", dest.ID).Find(&delivery).Error; err != nil || len(delivery) != 4 {
		t.Fatalf("notification outbox got %d deliveries, %v", len(delivery), err)
	}
	for _, entry := range delivery {
		payload := entry.Payload
		if !strings.Contains(payload, "addp.platform-credential-expiry-alert/v1") || !strings.Contains(payload, "expires_at") {
			t.Fatalf("unexpected notification contract: %s", payload)
		}
		if _, err := wecomPlatformAlertPayload(payload, entry.ID); err != nil {
			t.Fatal(err)
		}
	}
}
