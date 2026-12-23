package service

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	execution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/schema"
	"github.com/addp/orchestrator/internal/models"
	"github.com/addp/orchestrator/internal/repository"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func postgresReliabilityDB(t *testing.T) *gorm.DB {
	t.Helper()
	if os.Getenv("ADDP_POSTGRES_INTEGRATION") != "1" {
		t.Skip("PostgreSQL integration gate is not enabled")
	}
	port, password := os.Getenv("ADDP_TEST_POSTGRES_PORT"), os.Getenv("ADDP_TEST_POSTGRES_PASSWORD")
	if port == "" || password == "" {
		t.Fatal("PostgreSQL gate requires verified port and password")
	}
	host, user, database := os.Getenv("ADDP_TEST_POSTGRES_HOST"), os.Getenv("ADDP_TEST_POSTGRES_USER"), os.Getenv("ADDP_TEST_POSTGRES_DATABASE")
	if host == "" {
		host = "localhost"
	}
	if user == "" {
		user = "addp"
	}
	if database == "" {
		database = "addp_test"
	}
	dsn := url.URL{Scheme: "postgres", Host: net.JoinHostPort(host, port), User: url.UserPassword(user, password), Path: database, RawQuery: "sslmode=disable"}
	db, err := gorm.Open(postgres.Open(dsn.String()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("open PostgreSQL failed")
	}
	connection, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	if err := execution.EnsureReleaseStore(db); err != nil {
		t.Fatal(err)
	}
	if err := execution.EnsureStore(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE SCHEMA IF NOT EXISTS orchestrator").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Orchestration{}, &models.Revision{}, &models.Release{}, &models.BusinessBatch{}, &repository.ReleaseDependency{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestIntegrationPostgresExecutionReliability(t *testing.T) {
	db := postgresReliabilityDB(t)
	checkOrchestratorExecutionReliability(t, db)
	t.Run("startup_migration_is_atomic_and_one_way", func(t *testing.T) {
		checkLegacyExecutionMigration(t, db)
	})
}

func checkOrchestratorExecutionReliability(t *testing.T, db *gorm.DB) {
	t.Helper()
	t.Run("version_lifecycle", func(t *testing.T) { checkVersionLifecycle(t, db) })
	t.Run("startup_backfill_preserves_newer_schedule", func(t *testing.T) {
		ctx := context.Background()
		ref, hash, authorized := uuid.New(), strings.Repeat("a", 64), time.Now().UTC()
		subject, principal, membership, version := int64(22), int64(9), int64(19), int64(1)
		task := models.Orchestration{
			TenantID: 999999, Name: "schedule-backfill-" + uuid.NewString(), Schedule: "0 3 * * *", Enabled: true,
			Steps: models.Steps{}, EditorLayout: commonModels.JSONMap{},
			AuthorizationRef: &ref, AuthorizationSubjectID: &subject, AuthorizationDefinitionHash: &hash,
			AuthorizationPrincipalID: &principal, AuthorizationMembershipID: &membership, AuthorizationVersion: &version, AuthorizedAt: &authorized,
		}
		if err := db.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Unscoped().Delete(&task).Error; err != nil {
				t.Error(err)
			}
		})
		due := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
		later := due.Add(time.Hour)
		// Both replicas read this version while its next run is still missing.
		replicaA, replicaB := repository.NewOrchestrationRepository(db).InitializeNextRunAt, repository.NewOrchestrationRepository(db).InitializeNextRunAt
		assertNext := func(want *time.Time) {
			t.Helper()
			var current models.Orchestration
			if err := db.First(&current, task.ID).Error; err != nil {
				t.Fatal(err)
			}
			got := current.NextRunAt
			if (want == nil && got != nil) || (want != nil && (got == nil || !got.Equal(*want))) {
				t.Fatalf("next_run_at = %v, want %v", got, want)
			}
		}
		update := func(values map[string]interface{}) {
			t.Helper()
			if err := db.Model(&models.Orchestration{}).Where("id = ?", task.ID).Updates(values).Error; err != nil {
				t.Fatal(err)
			}
		}
		if err := replicaA(ctx, task, due); err != nil {
			t.Fatal(err)
		}
		if err := replicaB(ctx, task, later); err != nil {
			t.Fatal(err)
		}
		assertNext(&due)

		// A late initializer must preserve a position already advanced by a claim.
		update(map[string]interface{}{"next_run_at": later})
		if err := replicaB(ctx, task, due); err != nil {
			t.Fatal(err)
		}
		assertNext(&later)

		update(map[string]interface{}{"enabled": false, "next_run_at": nil})
		if err := replicaB(ctx, task, due); err != nil {
			t.Fatal(err)
		}
		assertNext(nil)
		update(map[string]interface{}{"enabled": true, "schedule": "0 7 * * *", "next_run_at": nil})
		if err := replicaB(ctx, task, due); err != nil {
			t.Fatal(err)
		}
		assertNext(nil)
	})
	s := NewExecutionService(db)
	ctx := context.Background()
	actor := ExecutionActor{PrincipalID: 9, TenantMembershipID: 19, AuthorizationVersion: 3}
	definition := models.Orchestration{TenantID: 999999, Name: "execution-gate-" + uuid.NewString(), Steps: models.Steps{{ID: "first", Name: "Scan", Provider: "meta", TaskType: "scan", TaskID: 41}}, EditorLayout: commonModels.JSONMap{}}
	if err := db.Create(&definition).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		var ids []string
		_ = db.Model(&execution.TaskExecution{}).Where("module=? AND tenant_id=? AND source_task_id=?", "orchestrator", definition.TenantID, execution.NewSourceTaskIDFromUint(definition.ID)).Pluck("execution_id", &ids).Error
		if len(ids) > 0 {
			if err := db.Where("execution_id IN ?", ids).Delete(&execution.Event{}).Error; err != nil {
				t.Error(err)
			}
			if err := db.Where("execution_id IN ?", ids).Delete(&execution.TaskExecution{}).Error; err != nil {
				t.Error(err)
			}
		}
		if err := db.Unscoped().Delete(&definition).Error; err != nil {
			t.Error(err)
		}
		var remaining int64
		if err := db.Model(&execution.TaskExecution{}).Where("module=? AND tenant_id=? AND source_task_id=?", "orchestrator", definition.TenantID, execution.NewSourceTaskIDFromUint(definition.ID)).Count(&remaining).Error; err != nil || remaining != 0 {
			t.Errorf("cleanup remaining=%d err=%v", remaining, err)
		}
	})

	t.Run("single_claim_and_stale_writer_fencing", func(t *testing.T) {
		item, err := s.CreateExecutionWithContext(ctx, definition.ID, definition.TenantID, "manual", "orchestrator", nil, actor)
		if err != nil {
			t.Fatal(err)
		}
		var claims atomic.Int32
		var group sync.WaitGroup
		var claimed execution.Lease
		var mutex sync.Mutex
		for range 8 {
			group.Add(1)
			go func() {
				defer group.Done()
				row, lease, err := s.ClaimNext(ctx, "claim-"+uuid.NewString(), time.Minute)
				if err != nil {
					t.Error(err)
					return
				}
				if row != nil {
					claims.Add(1)
					mutex.Lock()
					claimed = *lease
					mutex.Unlock()
					if row.ExecutionID != item.ExecutionID {
						t.Error("claimed another fixture")
					}
				}
			}()
		}
		group.Wait()
		if claims.Load() != 1 {
			t.Fatalf("claims=%d", claims.Load())
		}
		stale := claimed
		stale.Token = uuid.NewString()
		if err := s.FinishExecution(ctx, stale, "success", ""); !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("stale finish=%v", err)
		}
		if err := s.UpdateStepResults(ctx, claimed, models.StepResults{"first": {Status: "running", Phase: "waiting", Result: map[string]interface{}{"execution_id": "child"}, StartedAt: time.Now()}}, "first"); err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&execution.TaskExecution{}).Where("id=?", item.ID).Update("lease_expires_at", time.Now().UTC().Add(-time.Second)).Error; err != nil {
			t.Fatal(err)
		}
		count, err := s.RecoverExpired(ctx, 100)
		if err != nil || count != 1 {
			t.Fatalf("recovery count=%d err=%v", count, err)
		}
		row, err := s.GetExecution(ctx, uint(item.ID), definition.TenantID)
		if err != nil {
			t.Fatal(err)
		}
		results, _ := readStepResults(row.Metadata)
		if row.Status != "failed" || row.ErrorDetails["code"] != "orchestrator.execution.lease_expired" || extractProviderExecutionID(results["first"].Result) != "child" {
			t.Fatalf("recovery row=%+v", row)
		}
		if err := s.UpdateStepResults(ctx, claimed, models.StepResults{}, "first"); !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("late progress=%v", err)
		}
	})

	// The online definition and its immutable records have one lifetime. The
	// migration can run with or without the schedule subtest.
	ownerTest := t
	t.Run("schedule_is_atomic_and_consumed_once", func(t *testing.T) {
		now := time.Date(2026, 3, 1, 1, 32, 0, 0, time.UTC)
		due := now.Truncate(time.Hour).Add(-3 * time.Hour)
		next := now.Truncate(time.Hour).Add(time.Hour)
		subject := int64(29)
		published := definition
		published.BusinessPeriod, published.BusinessTimezone = "hour", "Asia/Shanghai"
		pin, revision, release := scheduleReleaseFixture(t, published)
		release.FirstDueAt = &due
		ownerTest.Cleanup(func() {
			if err := db.Where("tenant_id=? AND task_id=?", definition.TenantID, definition.ID).Delete(&models.BusinessBatch{}).Error; err != nil {
				t.Error(err)
			}
		})
		for _, row := range []any{&revision, &release} {
			if err := db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
			ownerTest.Cleanup(func() {
				if err := db.Delete(row).Error; err != nil {
					t.Error(err)
				}
			})
		}
		ref := uuid.New()
		authorized := time.Now().UTC()
		if err := db.Model(&definition).Updates(map[string]interface{}{"online": true, "release_number": 1, "enabled": true, "schedule": "0 * * * *", "next_run_at": due, "authorization_subject_id": subject, "authorization_definition_hash": revision.Digest, "authorization_ref": ref, "authorization_principal_id": actor.PrincipalID, "authorization_membership_id": actor.TenantMembershipID, "authorization_version": actor.AuthorizationVersion, "authorized_at": authorized}).Error; err != nil {
			t.Fatal(err)
		}
		var expected models.Orchestration
		if err := db.First(&expected, definition.ID).Error; err != nil {
			t.Fatal(err)
		}
		// Force admission failure after the due row is locked; the due time must roll back.
		if _, err := s.CreateScheduled(ctx, &expected, now, ExecutionActor{}); err == nil {
			t.Fatal("empty actor admitted")
		}
		invalidActor := actor
		invalidActor.PrincipalID++
		if _, err := s.CreateScheduled(ctx, &expected, now, invalidActor); err == nil {
			t.Fatal("invalid actor admitted")
		}
		var unchanged models.Orchestration
		_ = db.First(&unchanged, definition.ID).Error
		if !unchanged.NextRunAt.Equal(*expected.NextRunAt) {
			t.Fatal("failed admission consumed schedule")
		}
		changed := expected
		wrongHash := strings.Repeat("b", 64)
		changed.AuthorizationDefinitionHash = &wrongHash
		if _, err := s.CreateScheduled(ctx, &changed, now, actor); err == nil {
			t.Fatal("changed authorization admitted")
		}
		admitted := make(chan string, 8)
		var group sync.WaitGroup
		for range 8 {
			group.Add(1)
			go func() {
				defer group.Done()
				item, err := s.CreateScheduled(ctx, &expected, now, actor)
				if err != nil {
					t.Error(err)
					return
				}
				if item != nil {
					admitted <- item.ExecutionID
					plan, err := readExecutionPlan(item.ExecutionConfig)
					if err != nil || plan.Production == nil || plan.Production.Batch == nil || !plan.Production.Batch.Valid() || !plan.Production.Batch.PlannedAt.Equal(due) || plan.Production.Batch.Timezone != "Asia/Shanghai" || plan.Production.Steps["first"] != pin || plan.Steps[0].Provider != "develop" || item.ExecutionConfig["schema_version"] != execution.ProductionSchema {
						t.Error("schedule missing snapshot")
					}
				}
			}()
		}
		group.Wait()
		close(admitted)
		if len(admitted) != 1 {
			t.Fatalf("scheduled admissions=%d", len(admitted))
		}
		executionID := <-admitted
		row, lease, err := s.ClaimNext(ctx, "scheduled-worker", time.Minute)
		if err != nil || row == nil || row.ExecutionID != executionID || lease == nil {
			t.Fatalf("scheduled claim: row=%v err=%v", row, err)
		}
		if err := s.FinishExecution(ctx, *lease, execution.ExecutionStatusSuccess, ""); err != nil {
			t.Fatal(err)
		}
		record, err := s.GetExecution(ctx, uint(row.ID), definition.TenantID)
		if err != nil || record.ExecutionID != executionID || record.Status != execution.ExecutionStatusSuccess {
			t.Fatalf("scheduled terminal record=%v err=%v", record, err)
		}
		events, err := s.taskExecutionRepo.ListEvents(ctx, executionID, int(definition.TenantID), 0, 10)
		if err != nil || len(events.Items) != 2 || events.Items[0].Kind != "started" || events.Items[1].Kind != "completed" {
			t.Fatalf("scheduled events=%v err=%v", events, err)
		}
		var stored models.Orchestration
		if err := db.First(&stored, definition.ID).Error; err != nil {
			t.Fatal(err)
		}
		if stored.NextRunAt == nil || stored.NextRunAt.Sub(next) > time.Millisecond || next.Sub(*stored.NextRunAt) > time.Millisecond {
			t.Fatal("schedule advancement not committed")
		}
		repo := repository.NewOrchestrationRepository(db)
		visible := execution.WithReadScopes(ctx, []execution.ReadScope{{Module: "orchestrator", TenantID: int(definition.TenantID), PrincipalID: 9, Grants: []execution.ReadGrant{{TaskType: "orchestration", TaskHistory: true}}}})
		page, err := repo.BatchHistory(visible, &stored, 1, nil, next)
		if err != nil || len(page.Items) != 5 || page.Items[0].Status != "due" || page.Items[4].Status != "success" || page.Items[4].ExecutionID != executionID || !page.Items[4].Valid() {
			t.Fatalf("batch history=%+v err=%v", page, err)
		}
		for _, slot := range page.Items[1:4] {
			if slot.Status != "missed" || slot.ID != "" {
				t.Fatal(slot)
			}
		}
		if _, err = repo.BatchHistory(ctx, &stored, 1, nil, next); err == nil {
			t.Fatal("missing execution scope accepted")
		}
		hidden, err := repo.BatchHistory(execution.WithReadScopes(ctx, nil), &stored, 1, nil, next)
		if err != nil || len(hidden.Items) != 5 || hidden.Items[4].Status != "unavailable" || hidden.Items[4].ID != "" || hidden.Items[4].ExecutionID != "" {
			t.Fatalf("hidden history=%+v err=%v", hidden, err)
		}
		// Re-presenting an already admitted interval must advance without creating a second run.
		if err := db.Model(&stored).Update("next_run_at", due).Error; err != nil {
			t.Fatal(err)
		}
		if duplicate, err := s.CreateScheduled(ctx, &expected, now, actor); err != nil || duplicate != nil {
			t.Fatalf("interval replay=%v err=%v", duplicate, err)
		}
		if err := db.First(&stored, definition.ID).Error; err != nil || !stored.NextRunAt.Equal(next) {
			t.Fatalf("duplicate stalled schedule %v", err)
		}
	})
}

func scheduleReleaseFixture(t *testing.T, definition models.Orchestration) (execution.ReleaseRef, models.Revision, models.Release) {
	t.Helper()
	pin := execution.ReleaseRef{Module: "develop", TaskType: "query", TaskID: 41, Number: 1, Revision: 1, Digest: strings.Repeat("b", 64)}
	content := models.VersionContent{Definition: models.OrchestrationDefinitionRequest{Name: "released", Enabled: true, Schedule: "0 * * * *", BusinessPeriod: definition.BusinessPeriod, BusinessTimezone: definition.BusinessTimezone, Steps: models.Steps{{ID: "first", Name: "frozen", Provider: "develop", TaskType: "query", TaskID: 41}}}, Pins: map[string]execution.ReleaseRef{"first": pin}}
	snapshot, hash, err := content.Encode()
	if err != nil {
		t.Fatal(err)
	}
	revision := models.Revision{TenantID: definition.TenantID, TaskID: definition.ID, Number: 1, Snapshot: snapshot, Digest: hash, ActorID: 9, Message: "publish"}
	release := models.Release{TenantID: definition.TenantID, TaskID: definition.ID, Number: 1, Revision: 1, Digest: hash, ActorID: 9, Action: "publish", Message: "publish"}
	return pin, revision, release
}

func checkLegacyExecutionMigration(t *testing.T, db *gorm.DB) {
	t.Helper()
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	// Test the actual module startup revision and SQL migrations inside a rollback fixture.
	if err := tx.Exec("DROP TABLE IF EXISTS orchestrator.startup_schema_revision").Error; err != nil {
		t.Fatal(err)
	}
	sub, principal, membership, ver := int64(71), int64(93), int64(94), int64(1)
	authorized, ref, hash := time.Now().UTC(), uuid.New(), strings.Repeat("c", 64)
	legacy := models.Orchestration{TenantID: 999998, Name: "legacy-schedule", Steps: models.Steps{{ID: "read", Name: "read", Provider: "develop", TaskType: "query", TaskID: 501}}, Schedule: "0 3 * * *", Enabled: true, NextRunAt: &authorized, AuthorizationRef: &ref, AuthorizationSubjectID: &sub, AuthorizationDefinitionHash: &hash, AuthorizationPrincipalID: &principal, AuthorizationMembershipID: &membership, AuthorizationVersion: &ver, AuthorizedAt: &authorized}
	if err := tx.Create(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.Model(&legacy).Update("draft_schedule", nil).Error; err != nil {
		t.Fatal(err)
	}
	// Own the pre-migration online fixture, even when run as a single subtest.
	active := models.Orchestration{TenantID: legacy.TenantID, Name: "online-schedule", Online: true, ReleaseNumber: 1, BaseRevision: 1, Steps: legacy.Steps}
	if err := tx.Create(&active).Error; err != nil {
		t.Fatal(err)
	}
	pin, revision, release := scheduleReleaseFixture(t, active)
	for _, row := range []any{&revision, &release} {
		if err := tx.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	legacyPending := execution.TaskExecution{TenantID: 999998, ExecutionID: uuid.NewString(), Module: "orchestrator", TaskType: "orchestration", Source: "orchestrator", Status: "pending", TriggerType: "manual", ExecutionBoundary: "bounded", ExecutionConfig: commonModels.JSONMap{}}
	legacyRunning := legacyPending
	legacyRunning.ExecutionID = uuid.NewString()
	legacyRunning.Status = "running"
	legacyRunning.Metadata = commonModels.JSONMap{"step_results": map[string]interface{}{"old": map[string]interface{}{"status": "success", "result": map[string]interface{}{"execution_id": "old-child"}}}}
	complete := legacyPending
	complete.ExecutionID = uuid.NewString()
	complete.Status = "success"
	frozen := legacyPending
	frozen.ExecutionID = uuid.NewString()
	frozen.ExecutionConfig, _ = freezeExecutionPlan(testSteps())
	if err := execution.FreezeDisplayLanguage(&frozen, "zh-cn"); err != nil {
		t.Fatal(err)
	}
	for _, item := range []*execution.TaskExecution{&legacyPending, &legacyRunning, &complete, &frozen} {
		if err := tx.Create(item).Error; err != nil {
			t.Fatal(err)
		}
	}
	apply := func(bound *gorm.DB) error {
		if err := bound.AutoMigrate(&models.Orchestration{}); err != nil {
			return err
		}
		if err := ReconcileLegacyExecutions(bound); err != nil {
			return err
		}
		if err := repository.ApplySQLMigrations(bound); err != nil {
			return err
		}
		return repository.PrepareVersions(bound)
	}
	forced := errors.New("forced migration failure")
	if err := schema.Migrate(tx, "orchestrator", repository.StartupSchemaVersion, func(bound *gorm.DB) error {
		if err := apply(bound); err != nil {
			return err
		}
		return forced
	}); !errors.Is(err, forced) {
		t.Fatalf("migration rollback=%v", err)
	}
	var preserved models.Orchestration
	if err := tx.First(&preserved, legacy.ID).Error; err != nil || !preserved.Enabled || preserved.AuthorizationRef == nil {
		t.Fatal("legacy schedule lost on rollback", err)
	}
	var before execution.TaskExecution
	if err := tx.First(&before, legacyPending.ID).Error; err != nil {
		t.Fatal(err)
	}
	if before.Status != "pending" {
		t.Fatal("SQL migration committed through outer transaction")
	}
	if err := schema.Migrate(tx, "orchestrator", repository.StartupSchemaVersion, apply); err != nil {
		t.Fatal(err)
	}
	if err := schema.Migrate(tx, "orchestrator", repository.StartupSchemaVersion, func(*gorm.DB) error { t.Error("one-way migration ran again"); return nil }); err != nil {
		t.Fatal(err)
	}
	impacts, err := repository.NewOrchestrationRepository(tx).Impacts(t.Context(), active.TenantID, pin.Module, pin.TaskID)
	if err != nil || len(impacts) != 1 || impacts[0].ID != active.ID || impacts[0].TargetNumber != pin.Number || impacts[0].ReleaseNumber != 1 {
		t.Fatalf("online dependency backfill %v %v", impacts, err)
	}
	var migrated models.Orchestration
	if err := tx.First(&migrated, legacy.ID).Error; err != nil || migrated.Enabled || migrated.DraftEnabled || migrated.Online || migrated.NextRunAt != nil || migrated.AuthorizationRef != nil || migrated.DraftSchedule != legacy.Schedule || migrated.ReleaseNumber != 0 {
		t.Fatal("unsafe schedule migration", err)
	}
	for _, check := range []struct {
		item         execution.TaskExecution
		status, code string
	}{{legacyPending, "failed", "orchestrator.execution.plan_missing"}, {legacyRunning, "failed", "orchestrator.execution.lease_missing"}, {complete, "success", ""}, {frozen, "pending", ""}} {
		var stored execution.TaskExecution
		if err := tx.First(&stored, check.item.ID).Error; err != nil {
			t.Fatal(err)
		}
		if stored.Status != check.status || (check.code != "" && stored.ErrorDetails["code"] != check.code) {
			t.Fatalf("migration %s -> %s error=%v", check.item.Status, stored.Status, stored.ErrorDetails)
		}
		if check.item.ID == legacyRunning.ID {
			results, _ := readStepResults(stored.Metadata)
			if extractProviderExecutionID(results["old"].Result) != "old-child" {
				t.Fatal("migration erased child facts")
			}
		}
	}
}
