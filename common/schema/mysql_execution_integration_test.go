package schema

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/addp/common/execution/executiontest"
	"github.com/addp/common/infra/database"
	platformmysql "github.com/addp/common/infra/database/mysql"
	"github.com/addp/common/models"
	"github.com/addp/common/runtimehealth"
	driver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestPlatformMySQLExecutionLifecycle(t *testing.T) {
	if os.Getenv("ADDP_TEST_MYSQL_COMMON_EXECUTION") != "1" {
		t.Skip("run the disposable platform-execution MySQL gate")
	}
	t.Setenv("TZ", "Asia/Tokyo")
	cfg := database.Config{
		Host: "127.0.0.1", Port: os.Getenv("ADDP_TEST_MYSQL_PORT"),
		User: os.Getenv("ADDP_TEST_MYSQL_USER"), Password: os.Getenv("ADDP_TEST_MYSQL_PASSWORD"),
		DBName: "common", ConnectTimeout: 5 * time.Second,
	}
	open := func(t *testing.T) *gorm.DB {
		t.Helper()
		dialector, err := platformmysql.Dialector(cfg)
		if err != nil {
			t.Fatal(err)
		}
		db, err := gorm.Open(dialector, &gorm.Config{TranslateError: true, Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatal(err)
		}
		pool, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Close() })
		return db
	}
	db := open(t)
	ctx := t.Context()
	var isolation string
	if err := db.Raw("SELECT @@SESSION.transaction_isolation").Scan(&isolation).Error; err != nil || isolation != "READ-COMMITTED" {
		t.Fatalf("execution connection isolation %q: %v", isolation, err)
	}
	for boot := 0; boot < 2; boot++ {
		if err := InitializeCommon(db); err != nil {
			t.Fatal(err)
		}
	}
	if err := RequireMySQL(db, "common", CommonVersion); err != nil {
		t.Fatal(err)
	}
	t.Run("storage_semantics", func(t *testing.T) {
		CheckExecutionStorage(t, db, db, "Asia/Tokyo")
	})

	t.Run("execution_references", func(t *testing.T) { CheckExecutionReferences(t, db, db) })
	t.Run("string_order", func(t *testing.T) {
		PrepareStringOrder(t, db)
		CheckStringOrder(t, db, db)
	})
	t.Run("sql_limits", func(t *testing.T) {
		PrepareSQLLimits(t, db)
		CheckSQLLimits(t, db, db)
	})
	t.Run("session_lifecycle", func(t *testing.T) { CheckPoolSession(t, db, "Asia/Tokyo", nil) })
	t.Run("worker_commit_recovery", func(t *testing.T) {
		CheckWorkerCommitRecovery(t, db, open(t))
	})
	repo := execution.NewTaskExecutionRepository(db)
	id := uuid.NewString()
	pending := execution.TaskExecution{
		ExecutionID: id, TenantID: 7, Module: execution.ModuleMeta, TaskType: execution.TaskTypeScan,
		Source: execution.ModuleMeta, Status: execution.ExecutionStatusPending, ExecutionBoundary: execution.ExecutionBoundaryBounded,
		TriggerType: execution.TriggerTypeManual, ExecutionConfig: models.JSONMap{"name": "冷启动"},
	}
	if err := execution.CreatePending(ctx, db, &pending); err != nil {
		t.Fatal(err)
	}
	CheckMySQLExecutionErrors(t, db, id)
	identity := execution.PendingIdentity{
		ExecutionID: id, TenantID: pending.TenantID, Module: pending.Module, TaskType: pending.TaskType, Source: pending.Source,
	}
	options := execution.ClaimOptions{
		Module: pending.Module, TaskType: pending.TaskType, Source: pending.Source, WorkerID: "mysql-worker-fixture", LeaseDuration: time.Minute,
	}
	aborted := errors.New("owner rollback")
	if err := db.Transaction(func(tx *gorm.DB) error {
		_, lease, err := execution.ClaimPending(ctx, tx, identity, options, nil)
		if err != nil {
			return err
		}
		if err := execution.AppendBoundedEvent(ctx, tx, *lease, execution.EventInput{Kind: "started"}); err != nil {
			return err
		}
		return aborted
	}); !errors.Is(err, aborted) {
		t.Fatalf("rollback of claim and started: %v", err)
	}
	page, err := repo.ListEvents(ctx, id, pending.TenantID, 0, 5)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("aborted attempt left events: %+v, %v", page, err)
	}

	var lease *execution.Lease
	if err := db.Transaction(func(tx *gorm.DB) error {
		item, claimed, err := execution.ClaimPending(ctx, tx, identity, options, nil)
		if err != nil {
			return err
		}
		if item.ExecutionID != id || item.Status != execution.ExecutionStatusRunning || claimed.Attempt != 1 ||
			item.ExecutionConfig["name"] != "冷启动" {
			t.Fatalf("unexpected claim: %+v", item)
		}
		lease = claimed
		return execution.AppendBoundedEvent(ctx, tx, *lease, execution.EventInput{Kind: "started"})
	}); err != nil {
		t.Fatal(err)
	}
	if second, _, err := execution.ClaimNext(ctx, db, options); err != nil || second != nil {
		t.Fatalf("same task was offered to a second claim: %+v, %v", second, err)
	}
	if err := execution.CompleteWithEvent(ctx, db, *lease, execution.ExecutionStatusSuccess, map[string]any{"progress": 100}); err != nil {
		t.Fatal(err)
	}
	terminal, err := repo.GetByExecutionID(ctx, id, pending.TenantID)
	if err != nil || terminal.Status != execution.ExecutionStatusSuccess || terminal.Attempt != 1 ||
		terminal.CompletedAt == nil || terminal.LeaseToken != nil || terminal.Progress != 100 {
		t.Fatalf("unexpected terminal state: %+v, %v", terminal, err)
	}
	if err := execution.RenewLease(ctx, db, *lease, time.Minute); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("terminal attempt retained its lease: %v", err)
	}
	page, err = repo.ListEvents(ctx, id, pending.TenantID, 0, 5)
	if err != nil || len(page.Items) != 2 || page.Items[0].Kind != "started" || page.Items[1].Kind != "completed" {
		t.Fatalf("unexpected event history: %+v, %v", page, err)
	}
	for _, event := range page.Items {
		if event.ExecutionID != id || event.Attempt != 1 {
			t.Fatalf("event identity changed: %+v", event)
		}
	}
	t.Run("read_consistency", func(t *testing.T) {
		// Hold one physical connection across the snapshot and the subsequent
		// default transaction. The peer uses another connection from the pool.
		if err := db.Connection(func(reader *gorm.DB) error {
			CheckExecutionReadConsistency(t, reader.Session(&gorm.Session{}), db)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	now := time.Now().UTC()
	health := runtimehealth.NewRepository(db)
	h := runtimehealth.Heartbeat{
		InstanceID: "fixture-" + id, Module: execution.ModuleMeta, Role: runtimehealth.RoleExecutionWorker,
		RuntimeName: execution.TaskTypeScan, Capacity: 1, StartedAt: now, HeartbeatAt: now, ExpiresAt: now.Add(time.Minute),
	}
	if err := health.Publish(ctx, &h); err != nil {
		t.Fatal(err)
	}
	if err := health.Stop(ctx, h.InstanceID, now); err != nil {
		t.Fatal(err)
	}
	t.Logf("execution_id=%s attempt=1 events=started,completed status=%s", id, terminal.Status)
	t.Run("execution_resources", func(t *testing.T) { CheckExecutionResources(t, db, nil) })
}

// CheckExecutionStorage uses installed columns and DML only. Match generated
// IDs by the caller's unique execution ID, without assuming a node-local
// sequence or a gap-free allocation across batches.
func CheckExecutionStorage(t *testing.T, writer, reader *gorm.DB, zone string) {
	t.Helper()
	if writer.Dialector.Name() != "mysql" || reader.Dialector.Name() != "mysql" {
		t.Fatal("expected platform MySQL dialect")
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	for _, db := range []*gorm.DB{writer, reader} {
		var tz, charset, isolation string
		err := db.Raw("SELECT @@SESSION.time_zone, @@SESSION.character_set_connection, @@SESSION.transaction_isolation").Row().Scan(&tz, &charset, &isolation)
		if err != nil || tz != zone || charset != "utf8mb4" || isolation != "READ-COMMITTED" {
			t.Fatalf("session zone=%s charset=%s isolation=%s: %v", tz, charset, isolation, err)
		}
	}
	// Inspect the installed columns, not the connection or database defaults.
	var columns, keys int
	err = reader.Raw(`SELECT
 (SELECT COUNT(*) FROM information_schema.columns WHERE table_schema='common'
  AND table_name IN ('task_executions','execution_events') AND column_name='execution_id'
  AND data_type='varchar' AND character_maximum_length=255 AND character_set_name='utf8mb4'
  AND collation_name='utf8mb4_0900_bin' AND is_nullable='NO'),
 (SELECT COUNT(*) FROM information_schema.statistics WHERE table_schema='common'
  AND table_name='task_executions' AND index_name='uq_task_execution_id'
  AND non_unique=0 AND column_name='execution_id' AND seq_in_index=1 AND sub_part IS NULL)`).Row().Scan(&columns, &keys)
	if err != nil || columns != 2 || keys != 1 {
		t.Fatalf("execution_id binary columns=%d full unique keys=%d: %v", columns, keys, err)
	}
	last := time.Date(2026, 12, 31, 23, 59, 59, 999999000, loc).UTC()
	ids := checkExecutionBatch(t, writer, reader, last)
	checkAuthorizationPrecision(t, writer, reader)
	// Binding the last nanosecond must not move the cursor across local midnight.
	end := last.Add(999 * time.Nanosecond)
	if err := writer.Exec("UPDATE common.task_executions SET updated_at=? WHERE execution_id=?", end, ids[0]).Error; err != nil {
		t.Fatal(err)
	}
	// Compare decimal text, never a float64 intermediary. Cover rating scale
	// and the signed BIGINT boundary used in authorization predicates.
	const amount = "-1234567890.1234567891"
	const beyond = "9223372036854775808"
	var decimal, integer, nullType, wall string
	var above, missing, sqlNull, sameTick, nextTick int
	var updated time.Time
	err = reader.Raw(`SELECT CAST(? AS DECIMAL(20,10)),CAST(? AS DECIMAL(20,0)),
 CAST(? AS DECIMAL(20,0))>9223372036854775807,
 updated_at,created_at=?,created_at < ?,
 JSON_TYPE(JSON_EXTRACT(execution_config,'$.optional')),
 JSON_EXTRACT(execution_config,'$.missing') IS NULL,metadata IS NULL,
 DATE_FORMAT(created_at,'%Y-%m-%d %H:%i:%s.%f')
 FROM common.task_executions WHERE execution_id=?`, amount, beyond, beyond, end, end.Add(time.Nanosecond), ids[0]).
		Row().Scan(&decimal, &integer, &above, &updated, &sameTick, &nextTick, &nullType, &missing, &sqlNull, &wall)
	if err != nil || !updated.Equal(last) || sameTick != 1 || nextTick != 1 {
		t.Fatalf("bound datetime=%v want %v same tick=%d next tick=%d: %v", updated, last, sameTick, nextTick, err)
	}
	wantWall := last.In(loc).Format("2006-01-02 15:04:05.000000")
	if decimal != amount || integer != beyond || above != 1 || nullType != "NULL" || missing != 1 || sqlNull != 1 || wall != wantWall {
		t.Fatalf("decimal=%s integer=%s above=%d JSON null=%q missing=%d SQL null=%d time=%s want=%s", decimal, integer, above, nullType, missing, sqlNull, wall, wantWall)
	}
	// Exercise the JSON-to-DECIMAL predicate used by version guards. Both
	// adjacent integers would become the same value through float64.
	var exact, aboveMax string
	var valid, overflow int
	err = reader.Raw(`SELECT v1,v2,v1 <= 9223372036854775807,v2 <= 9223372036854775807
 FROM (SELECT CAST(JSON_UNQUOTE(JSON_EXTRACT(execution_config,'$.version')) AS DECIMAL(20,0)) AS v1,
              CAST(JSON_UNQUOTE(JSON_EXTRACT(execution_config,'$.overflow')) AS DECIMAL(20,0)) AS v2
       FROM common.task_executions WHERE execution_id=?) AS versions`, ids[0]).Row().Scan(&exact, &aboveMax, &valid, &overflow)
	if err != nil || exact != "9223372036854775807" || aboveMax != beyond || valid != 1 || overflow != 0 {
		t.Fatalf("version=%q allowed=%d overflow=%q allowed=%d: %v", exact, valid, aboveMax, overflow, err)
	}
	t.Logf("storage zone=%s wall=%s rows=%d decimal=%s integer=%s version=%s midnight cursor OK", zone, wall, len(ids), decimal, integer, exact)
}

func checkAuthorizationPrecision(t *testing.T, writer, reader *gorm.DB) {
	t.Helper()
	ctx := t.Context()
	principal, membership, version := int64(11), int64(12), int64(math.MaxInt64)
	item := execution.TaskExecution{
		ExecutionID: uuid.NewString(), TenantID: 7, Module: execution.ModuleMeta, Source: execution.ModuleMeta,
		TaskType: execution.TaskTypeScan, Status: execution.ExecutionStatusPending,
		ExecutionBoundary: execution.ExecutionBoundaryBounded, TriggerType: execution.TriggerTypeManual,
		ActorPrincipalID: &principal, ActorTenantMembershipID: &membership, IssuedAuthorizationVersion: &version,
	}
	if err := execution.CreatePending(ctx, writer, &item); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := writer.Where("tenant_id=? AND execution_id=?", item.TenantID, item.ExecutionID).Delete(&execution.TaskExecution{}).Error; err != nil {
			t.Error(err)
		}
	})
	now, err := execution.DatabaseNow(writer)
	if err != nil {
		t.Fatal(err)
	}
	identity := execution.PendingIdentity{ExecutionID: item.ExecutionID, TenantID: item.TenantID, Module: item.Module, TaskType: item.TaskType, Source: item.Source}
	auth := execution.PendingAuthorization{ID: item.ID, ActorPrincipalID: principal, ActorTenantMembershipID: membership,
		IssuedAuthorizationVersion: version - 1, ExpiresAt: now.Add(time.Hour).Truncate(time.Second).Add(-time.Microsecond)}
	if err := execution.AttachPendingAuthorization(ctx, writer, identity, auth); !errors.Is(err, commonapi.ErrConflict) {
		t.Fatalf("adjacent stale authorization version: %v", err)
	}
	auth.IssuedAuthorizationVersion = version
	if err := execution.AttachPendingAuthorization(ctx, writer, identity, auth); err != nil {
		t.Fatal(err)
	}
	opts := execution.ClaimOptions{Module: item.Module, TaskType: item.TaskType, Source: item.Source,
		WorkerID: "precision-check", LeaseDuration: time.Minute + time.Microsecond + 999*time.Nanosecond}
	claimed, lease, err := execution.ClaimPending(ctx, writer, identity, opts, &auth.ExpiresAt)
	if err != nil || lease == nil || claimed == nil || claimed.StartedAt == nil {
		t.Fatalf("claim with exact authorization version: %v", err)
	}
	var got execution.TaskExecution
	if err := execution.WithActiveLease(reader, *lease).First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.IssuedAuthorizationVersion == nil || *got.IssuedAuthorizationVersion != version ||
		got.AuthorizationExpiresAt == nil || !got.AuthorizationExpiresAt.Equal(auth.ExpiresAt) ||
		claimed.LeaseExpiresAt == nil || got.LeaseExpiresAt == nil || !got.LeaseExpiresAt.Equal(*claimed.LeaseExpiresAt) ||
		!got.LeaseExpiresAt.Equal(claimed.StartedAt.Add(time.Minute+time.Microsecond)) {
		t.Fatalf("authorization version, expiry or lease precision changed for %s", item.ExecutionID)
	}
	t.Logf("stale version refused, version=%d auth expiry=%s lease requested=%s stored=%s", version, auth.ExpiresAt, opts.LeaseDuration, got.LeaseExpiresAt.Sub(*claimed.StartedAt))
}

func checkExecutionBatch(t *testing.T, writer, reader *gorm.DB, now time.Time) []string {
	t.Helper()
	prefix := uuid.NewString()
	// Synthetic storage keys only. The UUID prefix is ASCII. The last two
	// VARCHAR(255) values differ only in their final four-byte character.
	// The earliest row sorts last by ID so ordering only by ID must fail.
	long := prefix + strings.Repeat("🌐", 254-len(prefix))
	ids := []string{
		prefix + "🧭", prefix + "A", prefix + "a", prefix + "a ",
		prefix + "e", prefix + "e\u0301", prefix + "é",
		prefix + "数据🌐", prefix + "数据🌑", long + "🌐", long + "🌑",
	}
	rows := make([]execution.TaskExecution, len(ids))
	const counter = int64(9007199254740993)
	for i, id := range ids {
		n := counter + int64(i)
		at := now.Add(time.Duration(min(i, 1)) * time.Microsecond)
		rows[i] = execution.TaskExecution{
			ExecutionID: id, TenantID: 7, Module: execution.ModuleMeta,
			TaskType: execution.TaskTypeScan, Source: execution.ModuleMeta,
			Status: execution.ExecutionStatusSuccess, TriggerType: execution.TriggerTypeManual,
			ExecutionBoundary: execution.ExecutionBoundaryBounded,
			CreatedAt:         at, UpdatedAt: at, RecordsRead: &n,
			ExecutionConfig: models.JSONMap{"id": n, "name": id, "optional": nil, "array": []any{true, "字🌐"},
				"version": int64(math.MaxInt64), "overflow": "9223372036854775808"},
		}
	}
	// Reversing the write order prevents an insertion-order tie break from
	// accidentally satisfying the binary cursor order.
	slices.Reverse(rows)
	if err := writer.CreateInBatches(&rows, 2).Error; err != nil {
		t.Fatal(err)
	}
	slices.Reverse(rows)
	t.Cleanup(func() {
		if err := writer.Where("tenant_id=? AND execution_id IN ?", 7, ids).Delete(&execution.Event{}).Error; err != nil {
			t.Error(err)
		}
		if err := writer.Where("tenant_id IN ? AND execution_id IN ?", []int{7, 8}, ids).Delete(&execution.TaskExecution{}).Error; err != nil {
			t.Error(err)
		}
	})
	duplicate := rows[len(rows)-1]
	duplicate.ID, duplicate.TenantID = 0, 8
	err := execution.NewTaskExecutionRepository(writer).Create(t.Context(), &duplicate)
	var mysqlErr *driver.MySQLError
	if !errors.Is(err, gorm.ErrDuplicatedKey) && !(errors.As(err, &mysqlErr) && mysqlErr.Number == 1062) {
		t.Fatalf("expected global execution_id conflict across tenants, got %v", err)
	}
	repo := execution.NewTaskExecutionRepository(reader)
	if _, err := repo.GetByExecutionID(t.Context(), duplicate.ExecutionID, 8); !errors.Is(err, commonapi.ErrNotFound) {
		t.Fatalf("duplicate visible in another tenant: %v", err)
	}
	events := make([]execution.Event, len(rows))
	for i, row := range rows {
		events[i] = execution.Event{
			ExecutionID: row.ExecutionID, TenantID: row.TenantID, Module: row.Module, TaskType: row.TaskType,
			Attempt: 1, Kind: "completed", OccurredAt: time.Now().UTC(), Counters: models.JSONMap{},
		}
	}
	if err := writer.Create(&events).Error; err != nil {
		t.Fatal(err)
	}
	changed := writer.Exec("UPDATE common.task_executions SET metadata=NULL WHERE execution_id=?", ids[0])
	if changed.Error != nil || changed.RowsAffected != 1 {
		t.Fatalf("SQL NULL update affected %d: %v", changed.RowsAffected, changed.Error)
	}
	// A no-op must still match one row under CLIENT_FOUND_ROWS.
	matched := writer.Exec("UPDATE common.task_executions SET progress=progress WHERE execution_id=?", ids[0])
	if matched.Error != nil || matched.RowsAffected != 1 {
		t.Fatalf("no-op matched %d: %v", matched.RowsAffected, matched.Error)
	}
	// The second and third rows have the same timestamp across a page
	// boundary. Rebind the last timestamp in UTC, not in the session zone.
	var stored []execution.TaskExecution
	for len(stored) <= len(ids) {
		query := reader.Where("tenant_id=? AND execution_id IN ?", 7, ids)
		if len(stored) != 0 {
			last := stored[len(stored)-1]
			query = query.Where("created_at > ? OR (created_at = ? AND execution_id > ?)", last.CreatedAt.UTC(), last.CreatedAt.UTC(), last.ExecutionID)
		}
		var page []execution.TaskExecution
		if err := query.Order("created_at,execution_id").Limit(2).Find(&page).Error; err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		stored = append(stored, page...)
	}
	if len(stored) != len(rows) {
		t.Fatalf("cursor returned %d rows, want %d", len(stored), len(rows))
	}
	for i, got := range stored {
		expected := rows[i]
		wantTime := now.Add(time.Duration(min(i, 1)) * time.Microsecond)
		wantCount := counter + int64(i)
		if got.ExecutionID != ids[i] || got.ID <= 0 || got.ID != expected.ID || !got.CreatedAt.Equal(wantTime) || got.RecordsRead == nil || *got.RecordsRead != wantCount || got.CompletedAt != nil {
			t.Fatalf("row %d: key=%q id=%d assigned=%d created=%v count=%v completed=%v", i, got.ExecutionID, got.ID, expected.ID, got.CreatedAt, got.RecordsRead, got.CompletedAt)
		}
		page, err := repo.ListEvents(t.Context(), ids[i], 7, 0, 1)
		if err != nil || page.HasMore || len(page.Items) != 1 || page.Items[0].ExecutionID != ids[i] {
			t.Fatalf("row %d: expected only its own event, got %+v: %v", i, page, err)
		}
		cfg := got.ExecutionConfig
		n, ok := cfg.GetInt("id")
		version, exact := cfg.GetInt("version")
		if !exact || int64(version) != math.MaxInt64 || cfg["overflow"] != "9223372036854775808" {
			t.Fatalf("row %d changed stored version boundary", i)
		}
		val, hasNull := cfg["optional"]
		data, err := json.Marshal(cfg["array"])
		if err != nil || string(data) != `[true,"字🌐"]` || !ok || int64(n) != wantCount || cfg["name"] != ids[i] || !hasNull || val != nil {
			t.Fatalf("row %d changed JSON", i)
		}
	}
	t.Logf("execution keys=%d, page size=2, distinct case, trailing space, accents and 255th character, global duplicate rejected, events isolated", len(ids))
	return ids
}

func TestExecutionBatchStorageOffline(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{TranslateError: true, Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	if err := executiontest.EnsureSQLiteStore(db); err != nil {
		t.Fatal(err)
	}
	checkExecutionBatch(t, db, db, time.Date(2026, 12, 31, 23, 59, 59, 999999000, time.UTC))
	checkAuthorizationPrecision(t, db, db)
}
