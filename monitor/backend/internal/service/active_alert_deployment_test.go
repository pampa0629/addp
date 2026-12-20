package service

import (
	"context"
	"database/sql/driver"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/addp/common/client"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/infra/bootstrap"
	commonModels "github.com/addp/common/models"
	"github.com/addp/monitor/internal/config"
	"github.com/addp/monitor/internal/metricsdiscovery"
	"github.com/addp/monitor/internal/models"
	"github.com/addp/monitor/internal/repository"
	"github.com/addp/monitor/internal/resourcequery"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestInstalledActiveAlertUniqueness(t *testing.T) {
	if os.Getenv("ADDP_TEST_MONITOR_DEPLOYMENT") != "1" {
		t.Skip("requires the exclusive deployment gate")
	}
	db, err := bootstrap.OpenPlatformRuntime(config.PlatformDatabase(), "monitor", &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Run("CDC write window survives takeover and escalates once", func(t *testing.T) {
		checkWriteWindowTakeover(t, db)
	})
	t.Run("tenant evaluation reuses the incident", func(t *testing.T) {
		now := time.Now().UTC()
		svc := &AlertService{notificationService: &NotificationService{}}
		signal := activeAlertSignal{TenantID: 1, Fingerprint: uuid.NewString(), Severity: models.AlertSeverityWarning}
		for _, severity := range []string{models.AlertSeverityWarning, models.AlertSeverityWarning, models.AlertSeverityCritical, models.AlertSeverityCritical} {
			signal.Severity = severity
			if err := db.Transaction(func(tx *gorm.DB) error {
				return svc.upsertActiveAlert(tx, signal, now)
			}); err != nil {
				t.Fatal(err)
			}
			now = now.Add(time.Second)
		}
		var incidents []models.AlertIncident
		if err := db.Where("fingerprint = ?", signal.Fingerprint).Find(&incidents).Error; err != nil || len(incidents) != 1 || incidents[0].Severity != models.AlertSeverityCritical {
			t.Fatalf("expected one critical incident, got %+v, err=%v", incidents, err)
		}
		var eventTypes []string
		if err := db.Model(&models.AlertEvent{}).Where("incident_id = ?", incidents[0].ID).Order("id").Pluck("event_type", &eventTypes).Error; err != nil ||
			len(eventTypes) != 2 || eventTypes[0] != models.AlertEventOpened || eventTypes[1] != models.AlertEventEscalated {
			t.Fatalf("expected one open and one escalation, got %v, err=%v", eventTypes, err)
		}
	})
	t.Run("ordinary rule stores an empty CDC window", func(t *testing.T) {
		taskID := uuid.NewString()
		tenantID := int(time.Now().UnixNano()%100000000) + 600000000
		createPostgresAlertExecution(t, db, tenantID, taskID, commonExecution.ExecutionStatusFailed, commonModels.JSONMap{}, time.Now().UTC())
		capabilities := commonModels.JSONString(monitorTaskCapabilitiesForTest(
			monitorTaskCapabilityForTest(commonExecution.TaskTypeWorkflow, false),
		))
		rules := NewAlertRuleService(db, nil, fakeTaskProviderLister{providers: []*commonModels.TaskProvider{{
			ModuleName: commonExecution.ModuleDevelop, Enabled: true,
			TaskProviderDeclaration: commonModels.TaskProviderDeclaration{Capabilities: &capabilities},
		}}})
		input := CreateAlertRuleInput{
			TenantID: tenantID, Name: "latest failure", Module: commonExecution.ModuleDevelop,
			TaskType: commonExecution.TaskTypeWorkflow, SourceTaskID: taskID,
			RuleType: models.AlertRuleLastTerminalFailed, Severity: models.AlertSeverityCritical, Enabled: true,
		}
		created, err := rules.Create(t.Context(), input)
		if err != nil || created.ID == 0 || created.CDCWindow.ResetAt != nil {
			t.Fatalf("create ordinary rule: %+v, err=%v", created, err)
		}
		if _, err := rules.Create(t.Context(), input); !errors.Is(err, ErrAlertRuleConflict) {
			t.Fatalf("duplicate ordinary rule: %v", err)
		}
	})
	t.Run("monitoring target writes and budget", func(t *testing.T) { checkMonitoringTargetWrites(t, db) })
	t.Run("duplicate notification destination", func(t *testing.T) {
		notifications := &PlatformAlertService{db: db}
		input := PlatformAlertDestinationInput{Name: uuid.NewString(), Channel: "email", Recipients: []string{"monitor@example.invalid"}, Categories: []string{models.PlatformAlertCategoryLog}, EventTypes: []string{"opened"}}
		created, err := notifications.Save(t.Context(), 0, input)
		if err != nil || created.ID == 0 {
			t.Fatalf("initial notification destination: id=%d err=%v", created.ID, err)
		}
		input.Recipients = []string{"other@example.invalid"}
		if _, err := notifications.Save(t.Context(), 0, input); !errors.Is(err, ErrLogConflict) {
			t.Fatalf("duplicate notification destination: got %v, want conflict", err)
		}
		var stored models.PlatformAlertDestination
		if err := db.First(&stored, created.ID).Error; err != nil || len(stored.Recipients) != 1 || stored.Recipients[0] != "monitor@example.invalid" || stored.Version != 1 {
			t.Fatalf("original destination: %+v, %v", stored, err)
		}
	})
	t.Run("platform notification and search", func(t *testing.T) { checkPlatformAlertNotificationAndSearch(t, db) })
	t.Run("filesystem rule lookup uses exact mount dimensions", func(t *testing.T) {
		node := uuid.NewString()
		dimensions := resourcequery.Dimensions{"device": "/dev/sdb", "mountpoint": "/data/资料", "fstype": "ext4"}
		rule := &models.ResourceAlertRule{
			ID: uuid.NewString(), Version: 1, Name: "filesystem fixture", NodeID: node, MetricKey: models.FilesystemCapacityMetric,
			Dimensions: dimensions, MountKey: models.ResourceMountKey(dimensions),
			ResourcePressurePolicy: defaultResourcePressurePolicy(models.FilesystemCapacityMetric),
		}
		if err := db.Create(rule).Error; err != nil {
			t.Fatal(err)
		}
		svc := &ResourceAlertRuleService{db: db}
		filter := ResourceAlertRuleFilter{NodeID: node, MetricKey: models.FilesystemCapacityMetric, Dimensions: dimensions}
		page, err := svc.List(t.Context(), 1, 10, filter)
		if err != nil || page.Total != 1 || len(page.Data) != 1 || page.Data[0].ID != rule.ID {
			t.Fatalf("exact mount lookup: count=%d err=%v", page.Total, err)
		}
		filter.Dimensions = resourcequery.Dimensions{"device": "/dev/sdb", "mountpoint": "/data/other", "fstype": "ext4"}
		page, err = svc.List(t.Context(), 1, 10, filter)
		if err != nil || page.Total != 0 || len(page.Data) != 0 {
			t.Fatalf("different mount lookup: count=%d err=%v", page.Total, err)
		}
	})
	t.Run("concurrent first evaluations", func(t *testing.T) { checkConcurrentPlatformAlertEvaluations(t, db) })
	t.Run("evaluation writer takeover", func(t *testing.T) {
		now := time.Now().UTC()
		row := models.PlatformAlertIncident{
			Category: models.PlatformAlertCategoryLog, SubjectKind: models.PlatformAlertSubjectLogObserver, SubjectID: uuid.NewString(),
			Signal: "test", Severity: "critical", Status: "open", OpenedAt: now, LastObservedAt: now,
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		exerciseEvaluationWriterTakeover(t, db, row.ID, func(_ context.Context, writer *evaluationWriter) error {
			writer.mu.Lock()
			defer writer.mu.Unlock()
			// A bad connection is discarded, closing only this fixture's session.
			err := writer.conn.Raw(func(any) error { return driver.ErrBadConn })
			if errors.Is(err, driver.ErrBadConn) {
				return nil
			}
			return err
		})
	})
	t.Run("configuration compare and swap", func(t *testing.T) {
		tx := db.Begin()
		if tx.Error != nil {
			t.Fatal(tx.Error)
		}
		t.Cleanup(func() { tx.Rollback() })
		ctx := t.Context()
		policies := repository.NewResourceQueryPolicyRepository(tx)
		current, err := policies.Get(ctx)
		if err != nil {
			t.Fatal(err)
		}
		next, err := policies.Save(ctx, current, current.Version)
		if err != nil || next.Version != current.Version+1 {
			t.Fatalf("policy version=%d err=%v", next.Version, err)
		}
		if _, err = policies.Save(ctx, current, current.Version); !errors.Is(err, resourcequery.ErrConflict) {
			t.Fatalf("stale policy: %v", err)
		}
		scope := metricsdiscovery.AutomaticScope{ID: "process:monitor:backend", Kind: "process", ModuleName: "monitor", Role: "backend"}
		scopes := repository.NewAutomaticCollectionRepository(tx)
		paused, err := scopes.Save(ctx, scope, false, 1)
		if err != nil || paused.Enabled || paused.Version != 2 {
			t.Fatalf("collection pause=%+v err=%v", paused, err)
		}
		if _, err = scopes.Save(ctx, scope, true, 1); !errors.Is(err, repository.ErrTargetConflict) {
			t.Fatalf("stale collection scope: %v", err)
		}
		for _, key := range []string{"monitor.resource-alert-rules", "monitor.http-alert-rules", "monitor.process-alert-rules", "monitor.service-availability-rules"} {
			if err := repository.LockAlertRuleSet(tx, key); err != nil {
				t.Fatalf("%s: %v", key, err)
			}
		}
	})
	key := uuid.NewString()
	now := time.Now().UTC()
	tests := []struct {
		name   string
		table  interface{}
		match  string
		record func(string, string) interface{}
	}{
		{"tenant", &models.AlertIncident{}, "fingerprint = ?", func(id, status string) interface{} {
			return &models.AlertIncident{TenantID: 1, Fingerprint: id, Status: status, Severity: "warning", Details: commonModels.JSONMap{}, OpenedAt: now, LastObservedAt: now}
		}},
		{"platform", &models.PlatformAlertIncident{}, "subject_id = ?", func(id, status string) interface{} {
			return &models.PlatformAlertIncident{Category: "resource", SubjectKind: "host_node", SubjectID: id, Signal: "test", Severity: "warning", Status: status, OpenedAt: now, LastObservedAt: now}
		}},
	}
	for _, probe := range tests {
		t.Run(probe.name, func(t *testing.T) {
			create := func(id, status string) error { return db.Create(probe.record(id, status)).Error }
			for _, status := range []string{"open", "acknowledged"} {
				if err := create(key, status); err != nil {
					t.Fatal(err)
				}
				for _, duplicate := range []string{"open", "acknowledged"} {
					if err := create(key, duplicate); !errors.Is(err, gorm.ErrDuplicatedKey) {
						t.Fatalf("%s alongside %s: expected unique violation, got %v", duplicate, status, err)
					}
				}
				changed := db.Model(probe.table).Where(probe.match, key).Where("status = ?", status).Update("status", "resolved")
				if changed.Error != nil || changed.RowsAffected != 1 {
					t.Fatalf("resolve: rows=%d err=%v", changed.RowsAffected, changed.Error)
				}
			}
			if err := create(key, "open"); err != nil {
				t.Fatal(err)
			}
			if err := create(uuid.NewString(), "open"); err != nil {
				t.Fatal(err)
			}
			for status, expected := range map[string]int64{"open": 1, "resolved": 2} {
				var count int64
				if err := db.Model(probe.table).Where(probe.match, key).Where("status = ?", status).Count(&count).Error; err != nil || count != expected {
					t.Fatalf("%s: rows=%d want=%d err=%v", status, count, expected, err)
				}
			}
		})
	}
}

func checkPlatformAlertNotificationAndSearch(t *testing.T, db *gorm.DB) {
	t.Helper()
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	t.Cleanup(func() { tx.Rollback() })
	create := func(v any) {
		t.Helper()
		if err := tx.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	id := uuid.NewString()
	incident := models.PlatformAlertIncident{Category: models.PlatformAlertCategoryLog, SubjectKind: models.PlatformAlertSubjectLogObserver, SubjectID: id, Signal: "delivery_probe", Severity: "warning", Status: "open", OpenedAt: now, LastObservedAt: now}
	create(&incident)
	event := models.PlatformAlertEvent{ID: uuid.NewString(), IncidentID: incident.ID, Type: "opened", Severity: "warning", OccurredAt: now}
	create(&event)
	var included uint
	for _, dest := range []struct {
		category string
		enabled  bool
	}{{incident.Category, true}, {models.PlatformAlertCategoryResource, true}, {incident.Category, false}} {
		d := models.PlatformAlertDestination{Name: uuid.NewString(), Channel: "email", Recipients: models.StringList{"platform@example.invalid"}, Categories: models.StringList{dest.category}, EventTypes: models.StringList{"opened"}, Enabled: dest.enabled}
		create(&d)
		if dest.category == incident.Category && dest.enabled {
			included = d.ID
		}
	}
	svc := &PlatformAlertService{db: tx}
	if err := svc.RecordTx(tx, event, incident, now); err != nil {
		t.Fatal(err)
	}
	var deliveries []models.PlatformAlertDelivery
	if err := tx.Where("event_id=?", event.ID).Find(&deliveries).Error; err != nil || len(deliveries) != 1 || deliveries[0].DestinationID != included || deliveries[0].Status != "pending" {
		t.Fatalf("deliveries=%v error=%v", deliveries, err)
	}
	logName := platformLogAlertName(incident.Signal, "en")
	if logName == "" {
		t.Fatal("missing log signal name")
	}
	filter := PlatformAlertFilter{Page: 1, PageSize: 5, Language: "en", SubjectID: id, Search: logName}
	page, err := svc.Incidents(t.Context(), filter, "")
	if err != nil || page.Total != 1 || len(page.Data) != 1 || page.Data[0].ID != incident.ID {
		t.Fatalf("log search=%+v error=%v", page, err)
	}
	resource := models.PlatformAlertIncident{Category: models.PlatformAlertCategoryResource, SubjectKind: models.PlatformAlertSubjectHostNode, SubjectID: id, Signal: "node.cpu.busy_percent", Severity: "warning", Status: "open", OpenedAt: now, LastObservedAt: now, ResourceEvidence: &models.ResourceAlertEvidence{RuleName: "Infra_%Rule"}}
	create(&resource)
	filter.Search = "RA_%r"
	page, err = svc.Incidents(t.Context(), filter, "")
	if err != nil || page.Total != 1 || len(page.Data) != 1 || page.Data[0].ID != resource.ID {
		t.Fatalf("literal rule search=%+v error=%v", page, err)
	}
	filter.Search = "ra__r"
	page, err = svc.Incidents(t.Context(), filter, "")
	if err != nil || page.Total != 0 {
		t.Fatalf("wildcard matched a literal: %+v error=%v", page, err)
	}
}

func checkConcurrentPlatformAlertEvaluations(t *testing.T, db *gorm.DB) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	ev := PlatformAlertEvaluation{Category: models.PlatformAlertCategoryLog, SubjectKind: models.PlatformAlertSubjectLogObserver,
		SubjectID: uuid.NewString(), Signal: "delivery_probe", Severity: "warning", Verdict: PlatformAlertRisk}
	rollback := errors.New("rollback first evaluation")
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := reconcilePlatformAlert(tx, nil, ev, now); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	// Both transactions are open on different pool connections before either observes the identity.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	ready := make(chan struct{}, 2)
	start := make(chan struct{})
	done := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			done <- db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				ready <- struct{}{}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-start:
				}
				return reconcilePlatformAlert(tx, nil, ev, now)
			})
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-ready:
		case err := <-done:
			t.Fatalf("begin: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	close(start)
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	var incidents []models.PlatformAlertIncident
	if err := db.Where("subject_id=?", ev.SubjectID).Find(&incidents).Error; err != nil || len(incidents) != 1 || incidents[0].Status != "open" || incidents[0].Version != 2 {
		t.Fatalf("incidents=%v error=%v", incidents, err)
	}
	var events []models.PlatformAlertEvent
	if err := db.Where("incident_id=?", incidents[0].ID).Find(&events).Error; err != nil || len(events) != 1 || events[0].Type != "opened" {
		t.Fatalf("events=%v error=%v", events, err)
	}
}

// Use the installed runtime role and a new evaluator on each tick. This
// exercises the composite key, timestamps and active incident index together.
func checkWriteWindowTakeover(t *testing.T, db *gorm.DB) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	tenant := uint(now.UnixNano()%100000003) + 700000000
	var row client.TransferCDCRiskItem
	tick := func() {
		t.Helper()
		svc := NewAlertService(db, &NotificationService{})
		svc.SetCDCRiskReader(&riskPageReader{pages: []*client.TransferCDCRisks{{ObservedAt: now, Items: []client.TransferCDCRiskItem{row}}}})
		signals, preserve, err := svc.evaluateCDCRisks(context.Background(), fixedAlertTime(now))
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.reconcileSignals(context.Background(), signals, preserve, now); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []int64{0, 0, 1} {
		now = now.Add(30 * time.Second)
		row = writeRiskRow(now, "connection_unavailable")
		row.TenantID = tenant
		tick()
		var count int64
		if err := db.Model(&models.AlertIncident{}).Where("tenant_id = ?", tenant).Count(&count).Error; err != nil || count != want {
			t.Fatalf("tick %d: incidents %d, err=%v", i, count, err)
		}
	}
	var warning models.AlertIncident
	if err := db.Where("tenant_id = ?", tenant).First(&warning).Error; err != nil || warning.SignalCode != cdcWriteBlocked {
		t.Fatal(warning, err)
	}
	row.Source.State, row.Source.Reason = "active", "wal_lost"
	tick()
	tick()
	if err := db.First(&warning, warning.ID).Error; err != nil || warning.SignalCode != "cdc_source_recovery_lost" || warning.Severity != "critical" {
		t.Fatal(warning, err)
	}
	var events []string
	if err := db.Model(&models.AlertEvent{}).Where("incident_id = ?", warning.ID).Order("id").Pluck("event_type", &events).Error; err != nil || len(events) != 2 || events[0] != "opened" || events[1] != "escalated" {
		t.Fatal(events, err)
	}
	var left int64
	if err := db.Model(&models.CDCTargetWriteWindow{}).Where("tenant_id = ?", tenant).Count(&left).Error; err != nil || left != 0 {
		t.Fatal(left, err)
	}
	row.State = "closed"
	tick()
}
