package repository

import (
	"context"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"github.com/addp/common/models"
	"github.com/addp/common/schema"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestIntegrationPostgresExecutionRuntimeMetrics(t *testing.T) {
	if os.Getenv("ADDP_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set ADDP_POSTGRES_INTEGRATION=1 to run PostgreSQL integration test")
	}
	db, err := gorm.Open(postgres.Open(runtimeMetricsIntegrationDSN()), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open PostgreSQL: %v", err)
	}
	if err := commonExecution.EnsureStore(db); err != nil {
		t.Fatalf("ensure common execution store: %v", err)
	}

	checkRuntimeMetrics(t, db)
}

func TestMonitorRuntimeMetricsAgainstMySQL(t *testing.T) {
	if os.Getenv("ADDP_TEST_MYSQL_MONITOR_METRICS") != "1" {
		t.Skip("requires a gate-owned Common database")
	}
	driver, err := platformmysql.Dialector(database.Config{
		Host: os.Getenv("ADDP_TEST_MYSQL_HOST"), Port: os.Getenv("ADDP_TEST_MYSQL_PORT"),
		User: os.Getenv("ADDP_TEST_MYSQL_USER"), Password: os.Getenv("ADDP_TEST_MYSQL_PASSWORD"), DBName: "common",
	})
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(driver, &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	if err := schema.InitializeCommon(db); err != nil {
		t.Fatal(err)
	}
	checkRuntimeMetrics(t, db)
}

func checkRuntimeMetrics(t *testing.T, db *gorm.DB) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Millisecond)
	tenantID := int(now.UnixNano()%50000000 + 940000000)
	t.Cleanup(func() {
		_ = db.Where("tenant_id = ?", tenantID).Delete(&commonExecution.TaskExecution{}).Error
	})

	startedAt := now.Add(-90 * time.Minute)
	completedAt := now.Add(-60 * time.Minute)
	retryOf := fmt.Sprintf("original-%d", tenantID)
	executionTimeMs := int64(30 * time.Minute / time.Millisecond)
	executions := []commonExecution.TaskExecution{
		{
			TenantID: tenantID, ExecutionID: fmt.Sprintf("metrics-success-%d", tenantID),
			Module: commonExecution.ModuleQuality, TaskType: commonExecution.TaskTypeQualityPlan,
			Source: commonExecution.ModuleQuality, Status: commonExecution.ExecutionStatusSuccess,
			ExecutionBoundary: commonExecution.ExecutionBoundaryBounded, RetryOfExecutionID: &retryOf,
			Attempt: 2, MaxAttempts: 3, TriggerType: "manual",
			Metadata:        models.JSONMap{"recovery_reason": "lease_expired"},
			ExecutionTimeMs: &executionTimeMs, StartedAt: &startedAt, CompletedAt: &completedAt,
			CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now,
		},
		{
			TenantID: tenantID, ExecutionID: fmt.Sprintf("metrics-pending-%d", tenantID),
			Module: commonExecution.ModuleQuality, TaskType: commonExecution.TaskTypeQualityPlan,
			Source: commonExecution.ModuleQuality, Status: commonExecution.ExecutionStatusPending,
			ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
			Attempt:           0, MaxAttempts: 3, TriggerType: "scheduled",
			CreatedAt: now.Add(-48 * time.Hour), UpdatedAt: now,
		},
	}
	if err := db.Create(&executions).Error; err != nil {
		t.Fatalf("create executions: %v", err)
	}

	rows, err := NewExecutionRuntimeMetricsRepository(db).List(
		context.Background(), tenantID, commonExecution.ModuleQuality, now.Add(-24*time.Hour), now,
	)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("len(rows) = %d, want 1: %#v", len(rows), rows)
	}
	row := rows[0]
	if row.CreatedCount != 1 || row.CompletedCount != 1 || row.SuccessCount != 1 {
		t.Fatalf("window counts = created %d completed %d success %d", row.CreatedCount, row.CompletedCount, row.SuccessCount)
	}
	if row.PendingCount != 1 || row.RunningCount != 0 {
		t.Fatalf("current backlog = pending %d running %d", row.PendingCount, row.RunningCount)
	}
	if row.AutomaticRetryCount != 1 || row.UserRetryCount != 1 || row.RecoveryCount != 1 {
		t.Fatalf("retry/recovery counts = %d/%d/%d", row.AutomaticRetryCount, row.UserRetryCount, row.RecoveryCount)
	}
	if row.AvgQueueDurationMs <= 0 || row.P95QueueDurationMs <= 0 || row.AvgExecutionDurationMs != float64(executionTimeMs) {
		t.Fatalf("duration metrics = queue %v/%v execution %v", row.AvgQueueDurationMs, row.P95QueueDurationMs, row.AvgExecutionDurationMs)
	}
	taskID := "deleted-task"
	if err := db.Model(&commonExecution.TaskExecution{}).Where("execution_id = ?", executions[0].ExecutionID).Update("source_task_id", taskID).Error; err != nil {
		t.Fatal(err)
	}
	scope := commonExecution.ReadScope{TenantID: tenantID, PrincipalID: 9, Module: "quality", Grants: []commonExecution.ReadGrant{{TaskType: "quality_plan", TaskHistory: true}}}
	ctx := commonExecution.WithReadScopes(context.Background(), []commonExecution.ReadScope{scope})
	rows, err = NewExecutionRuntimeMetricsRepository(db).List(ctx, tenantID, "quality", now.Add(-24*time.Hour), now)
	if err != nil || len(rows) != 1 || rows[0].CreatedCount != 1 || rows[0].PendingCount != 0 {
		t.Fatalf("scoped window/backlog=%#v err=%v", rows, err)
	}
	trend, err := commonExecution.NewTaskExecutionRepository(db).GetTrendData(ctx, tenantID, "quality", 7)
	if err != nil || len(trend) != 1 || trend[0].Total != 1 {
		t.Fatalf("scoped trend=%#v err=%v", trend, err)
	}
	ctx = commonExecution.WithReadScopes(context.Background(), []commonExecution.ReadScope{})
	rows, err = NewExecutionRuntimeMetricsRepository(db).List(ctx, tenantID, "", now.Add(-24*time.Hour), now)
	if err != nil || len(rows) != 0 {
		t.Fatalf("denied metrics=%#v err=%v", rows, err)
	}

	// A never-started execution contributes to queue time only. A separate group
	// with pending work entirely before the window must still appear in backlog.
	for i, queueMS := range []int{0, 100, 200, 0} {
		item := commonExecution.TaskExecution{TenantID: tenantID, ExecutionID: uuid.NewString(), Module: "meta",
			TaskType: "scan", Source: "meta", ExecutionBoundary: "bounded", Status: "pending", TriggerType: "manual",
			CreatedAt: now.Add(-time.Duration(queueMS) * time.Millisecond), UpdatedAt: now}
		switch i {
		case 0, 1:
			if i == 0 {
				item.Metadata = models.JSONMap{"recovery_reason": "   "}
			} else {
				item.Metadata = models.JSONMap{"recovery_reason": nil}
				item.ErrorDetails = models.JSONMap{"code": "worker_LEASE_EXPIRED"}
			}
			started := now.Add(-time.Second)
			length := int64(10 + 40*i)
			completed := started.Add(time.Duration(length) * time.Millisecond)
			item.CreatedAt = started.Add(-time.Duration(queueMS) * time.Millisecond)
			item.Status, item.StartedAt, item.CompletedAt, item.ExecutionTimeMs = "success", &started, &completed, &length
		case 3:
			item.TaskType, item.CreatedAt = "outside_window", now.Add(-48*time.Hour)
		}
		if err := db.Create(&item).Error; err != nil {
			t.Fatal(err)
		}
	}
	rows, err = NewExecutionRuntimeMetricsRepository(db).List(t.Context(), tenantID, "meta", now.Add(-time.Hour), now)
	if err != nil || len(rows) != 2 {
		t.Fatalf("mixed window rows=%+v err=%v", rows, err)
	}
	backlog, sample := rows[0], rows[1]
	if backlog.TaskType != "outside_window" || backlog.PendingCount != 1 || backlog.CreatedCount != 0 ||
		sample.TaskType != "scan" || sample.CreatedCount != 3 || sample.PendingCount != 1 || sample.RecoveryCount != 1 ||
		math.Abs(sample.P95QueueDurationMs-190) > 0.001 || math.Abs(sample.P95ExecutionDurationMs-48) > 0.001 {
		t.Fatalf("backlog or interpolated P95 differs: %+v", rows)
	}

}

func TestIntegrationPostgresExecutionRuntimeMetricsRetryAndRecovery(t *testing.T) {
	if os.Getenv("ADDP_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set ADDP_POSTGRES_INTEGRATION=1 to run PostgreSQL integration test")
	}
	db, err := gorm.Open(postgres.Open(runtimeMetricsIntegrationDSN()), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := commonExecution.EnsureStore(db); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	tenantID := int(now.UnixNano()%50000000 + 940000000)
	taskID := "retry-metrics-task"
	newExecution := func(boundary string, createdAt time.Time) commonExecution.TaskExecution {
		return commonExecution.TaskExecution{
			TenantID: tenantID, ExecutionID: uuid.NewString(), SourceTaskID: &taskID,
			Module: commonExecution.ModuleTransfer, TaskType: commonExecution.TaskTypeSync, Source: commonExecution.ModuleTransfer,
			ExecutionBoundary: boundary, Status: commonExecution.ExecutionStatusFailed, Attempt: 1,
			TriggerType: commonExecution.TriggerTypeManual, CreatedAt: createdAt, UpdatedAt: now, CompletedAt: &now,
		}
	}
	boundedOriginal := newExecution(commonExecution.ExecutionBoundaryBounded, now.Add(-2*time.Hour))
	continuousOriginal := newExecution(commonExecution.ExecutionBoundaryContinuous, now.Add(-2*time.Hour))
	userRetry := newExecution(commonExecution.ExecutionBoundaryBounded, now.Add(-30*time.Minute))
	userRetry.RetryOfExecutionID = &boundedOriginal.ExecutionID
	automaticRetry := newExecution(commonExecution.ExecutionBoundaryBounded, now.Add(-25*time.Minute))
	automaticRetry.Attempt, automaticRetry.MaxAttempts = 2, 3
	recovery := newExecution(commonExecution.ExecutionBoundaryContinuous, now.Add(-20*time.Minute))
	recovery.RetryOfExecutionID = &continuousOriginal.ExecutionID
	recovery.Metadata = models.JSONMap{"recovery_reason": "lease_expired"}

	items := []commonExecution.TaskExecution{boundedOriginal, continuousOriginal, userRetry, automaticRetry, recovery}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ExecutionID)
	}
	t.Cleanup(func() {
		if err := db.Where("tenant_id = ? AND execution_id IN ?", tenantID, ids).Delete(&commonExecution.TaskExecution{}).Error; err != nil {
			t.Error(err)
		}
	})
	if err := db.Create(&items).Error; err != nil {
		t.Fatal(err)
	}
	scope := commonExecution.ReadScope{TenantID: tenantID, PrincipalID: 9, Module: commonExecution.ModuleTransfer,
		Grants: []commonExecution.ReadGrant{{TaskType: commonExecution.TaskTypeSync, TaskHistory: true}}}
	ctx := commonExecution.WithReadScopes(t.Context(), []commonExecution.ReadScope{scope})
	rows, err := NewExecutionRuntimeMetricsRepository(db).List(ctx, tenantID, commonExecution.ModuleTransfer, now.Add(-time.Hour), now)
	if err != nil || len(rows) != 2 {
		t.Fatalf("runtime metric groups = %#v, err = %v", rows, err)
	}
	type counts struct{ created, automatic, user, recovery int64 }
	want := map[string]counts{
		commonExecution.ExecutionBoundaryBounded:    {created: 2, automatic: 1, user: 1},
		commonExecution.ExecutionBoundaryContinuous: {created: 1, recovery: 1},
	}
	for _, row := range rows {
		expected, ok := want[row.ExecutionBoundary]
		actual := counts{row.CreatedCount, row.AutomaticRetryCount, row.UserRetryCount, row.RecoveryCount}
		if !ok || actual != expected {
			t.Errorf("%s metrics: got %+v, want %+v", row.ExecutionBoundary, actual, expected)
		}
		delete(want, row.ExecutionBoundary)
	}
}

// Exercise the persisted claim/recovery facts through the unchanged SQL formulas.
func TestIntegrationPostgresExecutionRuntimeMetricsRecoveredAttemptTimes(t *testing.T) {
	if os.Getenv("ADDP_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set ADDP_POSTGRES_INTEGRATION=1 to run PostgreSQL integration test")
	}
	db, err := gorm.Open(postgres.Open(runtimeMetricsIntegrationDSN()), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := commonExecution.EnsureStore(db); err != nil {
		t.Fatal(err)
	}
	for _, outcome := range []string{"reclaim", "fail_pending"} {
		t.Run(outcome, func(t *testing.T) {
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Microsecond)
			tenantID := int(now.UnixNano()%50000000 + 940000000)
			item := commonExecution.TaskExecution{
				TenantID: tenantID, ExecutionID: fmt.Sprintf("metrics-recovery-%s-%d", outcome, tenantID),
				Module: commonExecution.ModuleQuality, TaskType: commonExecution.TaskTypeQualityPlan, Source: commonExecution.ModuleQuality,
				Status: commonExecution.ExecutionStatusPending, ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
				TriggerType: commonExecution.TriggerTypeManual, MaxAttempts: 3, CreatedAt: now.Add(-10 * time.Minute), UpdatedAt: now,
			}
			if err := db.Create(&item).Error; err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := db.Where("execution_id = ?", item.ExecutionID).Delete(&commonExecution.TaskExecution{}).Error; err != nil {
					t.Error(err)
				}
			})
			assertMetrics := func(queue, runtime time.Duration, pending, running, completed int64) {
				t.Helper()
				rows, err := NewExecutionRuntimeMetricsRepository(db).List(ctx, tenantID, commonExecution.ModuleQuality, now.Add(-time.Hour), now)
				if err != nil || len(rows) != 1 {
					t.Fatalf("List = %#v, %v", rows, err)
				}
				row := rows[0]
				if math.Abs(row.AvgQueueDurationMs-float64(queue)/float64(time.Millisecond)) > 0.001 || math.Abs(row.P95QueueDurationMs-float64(queue)/float64(time.Millisecond)) > 0.001 || math.Abs(row.AvgExecutionDurationMs-float64(runtime)/float64(time.Millisecond)) > 0.001 || math.Abs(row.P95ExecutionDurationMs-float64(runtime)/float64(time.Millisecond)) > 0.001 || row.PendingCount != pending || row.RunningCount != running || row.CompletedCount != completed {
					t.Fatalf("attempt time projection = %#v, want queue=%v runtime=%v states=%d/%d/%d", row, queue, runtime, pending, running, completed)
				}
			}
			options := commonExecution.ClaimOptions{Module: item.Module, TaskType: item.TaskType, WorkerID: "metrics-worker", LeaseDuration: time.Minute}
			var firstLease *commonExecution.Lease
			if err := db.Transaction(func(tx *gorm.DB) error {
				_, firstLease, err = commonExecution.ClaimNext(ctx, tx, options)
				return err
			}); err != nil || firstLease == nil {
				t.Fatalf("first claim = %#v, %v", firstLease, err)
			}
			if err := db.Model(&item).Update("lease_expires_at", gorm.Expr("clock_timestamp() - interval '1 second'")).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Transaction(func(tx *gorm.DB) error {
				return commonExecution.RetryExpired(ctx, tx, *firstLease, "worker lease expired; retry pending")
			}); err != nil {
				t.Fatal(err)
			}
			now, err = commonExecution.DatabaseNow(db)
			if err != nil {
				t.Fatal(err)
			}
			assertMetrics(now.Sub(item.CreatedAt), 0, 1, 0, 0)
			readCurrent := func() commonExecution.TaskExecution {
				var current commonExecution.TaskExecution
				if err := db.Where("execution_id = ?", item.ExecutionID).First(&current).Error; err != nil {
					t.Fatal(err)
				}
				return current
			}
			if outcome == "fail_pending" {
				id := commonExecution.PendingIdentity{ExecutionID: item.ExecutionID, TenantID: item.TenantID, Module: item.Module, TaskType: item.TaskType, Source: item.Source}
				if err := commonExecution.FailPending(ctx, db, id, map[string]interface{}{"error_details": models.JSONMap{"code": "quality.execution.authorization_failed"}}); err != nil {
					t.Fatal(err)
				}
				current := readCurrent()
				assertMetrics(current.CompletedAt.Sub(item.CreatedAt), 0, 0, 0, 1)
				return
			}
			options.LeaseDuration = time.Hour
			var secondLease *commonExecution.Lease
			if err := db.Transaction(func(tx *gorm.DB) error {
				_, secondLease, err = commonExecution.ClaimNext(ctx, tx, options)
				return err
			}); err != nil || secondLease == nil || secondLease.Attempt != 2 || secondLease.Token == firstLease.Token {
				t.Fatalf("second claim = %#v, %v", secondLease, err)
			}
			current := readCurrent()
			now, err = commonExecution.DatabaseNow(db)
			if err != nil {
				t.Fatal(err)
			}
			assertMetrics(current.StartedAt.Sub(item.CreatedAt), now.Sub(*current.StartedAt), 0, 1, 0)
			if err := commonExecution.CompleteWithLease(ctx, db, *secondLease, commonExecution.ExecutionStatusSuccess, nil); err != nil {
				t.Fatal(err)
			}
			current = readCurrent()
			assertMetrics(current.StartedAt.Sub(item.CreatedAt), time.Duration(*current.ExecutionTimeMs)*time.Millisecond, 0, 0, 1)
		})
	}
}

func runtimeMetricsIntegrationDSN() string {
	return fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		runtimeMetricsIntegrationEnv("ADDP_TEST_POSTGRES_HOST", "localhost"),
		runtimeMetricsIntegrationEnv("ADDP_TEST_POSTGRES_PORT", "15432"),
		runtimeMetricsIntegrationEnv("ADDP_TEST_POSTGRES_USER", "addp"),
		runtimeMetricsIntegrationEnv("ADDP_TEST_POSTGRES_PASSWORD", "addp_password"),
		runtimeMetricsIntegrationEnv("ADDP_TEST_POSTGRES_DATABASE", "addp_test"),
		runtimeMetricsIntegrationEnv("ADDP_TEST_POSTGRES_SSLMODE", "disable"),
	)
}

func runtimeMetricsIntegrationEnv(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
