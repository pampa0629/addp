package schema_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/common/infra/bootstrap"
	"github.com/addp/common/infra/database"
	"github.com/addp/common/schema"
	mysql "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func runtimeCredentialsPresent() bool {
	return os.Getenv("ADDP_DATABASE_RUNTIME_USER") != "" || os.Getenv("ADDP_DATABASE_RUNTIME_PASSWORD") != ""
}

func commonHosts(t *testing.T) []string {
	t.Helper()
	hosts := strings.Split(os.Getenv("ADDP_TEST_OCEANBASE_COMMON_HOSTS"), ",")
	if len(hosts) != 3 || hosts[0] != os.Getenv("ADDP_MYSQL_HOST") || hosts[0] == "" || hosts[1] == "" || hosts[2] == "" ||
		hosts[0] == hosts[1] || hosts[0] == hosts[2] || hosts[1] == hosts[2] {
		t.Fatal("expected three distinct Common endpoints starting with the installation node")
	}
	return hosts
}

func TestOceanBaseCommonInstallation(t *testing.T) {
	phase := oceanBaseCommonPhase(t)
	if phase != "interrupt" && phase != "prepare" {
		t.Fatalf("unexpected deployment phase %q", phase)
	}
	if runtimeCredentialsPresent() {
		t.Fatal("Common deployment received runtime credentials")
	}
	db, err := bootstrap.OpenPlatformInstallation(database.Config{}, "common")
	db = checkOceanBaseCommonConnection(t, db, err)
	if phase == "prepare" {
		if err := schema.InitializeCommon(db); err != nil {
			t.Fatal(err)
		}
		schema.PrepareStringOrder(t, db)
		schema.PrepareSQLLimits(t, db)
		return
	}

	interruption := errors.New("fixture interrupted Common before executing the event table DDL")
	err = db.Callback().Raw().Before("gorm:raw").Register("fixture:interrupt-common-event-ddl", func(statement *gorm.DB) {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(statement.Statement.SQL.String())), "create table if not exists common.execution_events") {
			_ = statement.AddError(interruption)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.InitializeCommon(db); !errors.Is(err, interruption) {
		t.Fatalf("expected Common initialization to reach and stop before event DDL, got %v", err)
	}
	var taskTables, eventTables int
	if err := db.Raw(`SELECT COUNT(CASE WHEN table_name='task_executions' THEN 1 END),
		COUNT(CASE WHEN table_name='execution_events' THEN 1 END) FROM information_schema.tables
		WHERE table_schema='common'`).Row().Scan(&taskTables, &eventTables); err != nil || taskTables != 1 || eventTables != 0 {
		t.Fatalf("interrupted Common preparation left %d task tables and %d event tables: %v", taskTables, eventTables, err)
	}
}

func TestOceanBaseCommonRuntime(t *testing.T) {
	phase := oceanBaseCommonPhase(t)
	if phase != "pending" && phase != "ready" {
		t.Fatalf("unexpected runtime phase %q", phase)
	}
	if os.Getenv("ADDP_DATABASE_DEPLOY_USER") != "" || os.Getenv("ADDP_DATABASE_DEPLOY_PASSWORD") != "" {
		t.Fatal("Common runtime received deployment credentials")
	}
	var db *gorm.DB
	for _, host := range commonHosts(t) {
		t.Setenv("ADDP_MYSQL_HOST", host)
		t.Logf("runtime host=%s phase=%s", host, phase)
		db = checkCommonRevision(t, phase)
	}
	if phase == "pending" {
		return
	}
	var mysqlErr *mysql.MySQLError
	if err := db.Exec("CREATE TABLE common.fixture_runtime_ddl (id INT PRIMARY KEY)").Error; !errors.As(err, &mysqlErr) || mysqlErr.Number != 1142 {
		t.Fatalf("runtime CREATE TABLE must fail with MySQL error 1142: %v", err)
	}
	ctx := t.Context()
	item := execution.TaskExecution{
		ExecutionID: uuid.NewString(), TenantID: 7, Module: execution.ModuleMeta, TaskType: execution.TaskTypeScan,
		Source: execution.ModuleMeta, TriggerType: execution.TriggerTypeManual,
		Status: execution.ExecutionStatusPending, ExecutionBoundary: execution.ExecutionBoundaryBounded,
	}
	if err := execution.CreatePending(ctx, db, &item); err != nil {
		t.Fatal(err)
	}
	schema.CheckMySQLExecutionErrors(t, db, item.ExecutionID)
	_, lease, err := execution.ClaimNext(ctx, db, execution.ClaimOptions{
		Module: item.Module, TaskType: item.TaskType, Source: item.Source,
		WorkerID: "oceanbase-common-install", LeaseDuration: time.Minute,
	})
	if err != nil || lease == nil || lease.ExecutionID != item.ExecutionID {
		t.Fatalf("Common runtime did not claim its prepared execution: %v", err)
	}
	if err := execution.AppendBoundedEvent(ctx, db, *lease, execution.EventInput{Kind: "started"}); err != nil {
		t.Fatal(err)
	}
	var kind string
	var entries int
	if err := db.Raw(`SELECT JSON_TYPE(counters), JSON_LENGTH(counters) FROM common.execution_events
		WHERE execution_id=? AND tenant_id=? AND attempt=? AND kind='started'`, lease.ExecutionID, lease.TenantID, lease.Attempt).
		Row().Scan(&kind, &entries); err != nil || kind != "OBJECT" || entries != 0 {
		t.Fatalf("Common event counters = %s/%d, want empty object: %v", kind, entries, err)
	}
	err = db.Exec(`INSERT INTO common.execution_events
		(execution_id,tenant_id,module,task_type,attempt,occurred_at,kind,counters)
		VALUES (?,?,?,?,?,NOW(6),'progress',NULL)`, lease.ExecutionID, lease.TenantID, item.Module, item.TaskType, lease.Attempt).Error
	if !errors.As(err, &mysqlErr) || mysqlErr.Number != 1048 || !strings.Contains(mysqlErr.Message, "counters") {
		t.Fatalf("explicit SQL NULL counters must fail with MySQL error 1048: %v", err)
	}
	t.Log("runtime DDL denied (1142); omitted EventInput.Counters persisted an empty object; explicit SQL NULL refused (1048)")
	first, host := os.Getenv("ADDP_MYSQL_HOST"), os.Getenv("ADDP_TEST_OB_SECOND")
	if host == "" || host == first {
		t.Fatal("Common checks require a second OBServer")
	}
	t.Setenv("ADDP_MYSQL_HOST", host)
	reader := openCommonRuntime(t)
	t.Run("string_order", func(t *testing.T) { schema.CheckStringOrder(t, db, reader) })
	t.Run("session_lifecycle", func(t *testing.T) { schema.CheckPoolSession(t, db, "Asia/Shanghai", nil) })
	t.Run("named_locks", func(t *testing.T) {
		checkMigrationLock(t, db, reader)
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		winner, err := checkLockHandoff(ctx, db, reader, func(held *sql.Conn, probe trySuccessor) error {
			if err := disconnectHolder(ctx, held, reader); err != nil {
				return err
			}
			// Allow the server to notice the canceled socket.
			for {
				if taken, err := probe(); err != nil || taken {
					return err
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(100 * time.Millisecond):
				}
			}
		})
		if err != nil || winner != "successor" {
			t.Fatalf("disconnect winner=%q: %v", winner, err)
		}
		t.Logf("holder=%s successor=%s stale write refused, one committed marker", first, host)
	})
	t.Run("worker_commit_recovery", func(t *testing.T) { schema.CheckWorkerCommitRecovery(t, db, reader) })
	t.Run("read_consistency", func(t *testing.T) { schema.CheckExecutionReadConsistency(t, db, reader) })
	t.Run("storage_semantics", func(t *testing.T) { schema.CheckExecutionStorage(t, db, reader, "Asia/Shanghai") })
	t.Run("execution_references", func(t *testing.T) { schema.CheckExecutionReferences(t, db, reader) })
	t.Run("sql_limits", func(t *testing.T) { schema.CheckSQLLimits(t, db, reader) })
	t.Run("execution_resources", func(t *testing.T) { schema.CheckExecutionResources(t, db, nil) })
}

func checkCommonRevision(t *testing.T, phase string) *gorm.DB {
	t.Helper()
	db := openCommonRuntime(t)
	var version, pending int64
	if err := db.Raw("SELECT version,pending_version FROM common.startup_schema_revision WHERE owner='common'").
		Row().Scan(&version, &pending); err != nil {
		t.Fatal(err)
	}
	t.Logf("common startup schema version=%d pending=%d", version, pending)
	err := schema.Require(db, "common", schema.CommonVersion)
	if phase == "pending" {
		reason := fmt.Sprintf("schema common has unfinished MySQL migration to version %d", schema.CommonVersion)
		if version != 0 || pending != schema.CommonVersion || err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("Common runtime did not refuse the pending revision: %v", err)
		}
		if !db.Migrator().HasTable("task_executions") || db.Migrator().HasTable("execution_events") {
			t.Fatal("unexpected table visibility during interrupted installation")
		}
		return db
	}
	if err != nil || version != schema.CommonVersion || pending != 0 {
		t.Fatalf("Common runtime did not accept the completed revision: %v", err)
	}

	commonCatalog(t, db)
	return db
}

func openCommonRuntime(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := bootstrap.OpenPlatformRuntime(database.Config{}, "common", &gorm.Config{Logger: logger.Discard})
	return checkOceanBaseCommonConnection(t, db, err)
}

func oceanBaseCommonPhase(t *testing.T) string {
	t.Helper()
	if os.Getenv("ADDP_TEST_OCEANBASE_COMMON") != "1" {
		t.Skip("requires the disposable OceanBase Common installation gate")
	}
	return os.Getenv("ADDP_TEST_OCEANBASE_COMMON_PHASE")
}

func checkOceanBaseCommonConnection(t *testing.T, db *gorm.DB, err error) *gorm.DB {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	var version string
	if err := db.Raw("SELECT VERSION()").Row().Scan(&version); err != nil || !strings.Contains(version, "-OceanBase_CE-v4.4.2.") {
		t.Fatalf("expected OceanBase CE 4.4.2 LTS, got %q: %v", version, err)
	}
	var mode, consistency, isolation, zone string
	if err := db.Raw("SELECT @@ob_compatibility_mode, @@ob_read_consistency, @@transaction_isolation, @@time_zone").Row().Scan(&mode, &consistency, &isolation, &zone); err != nil ||
		mode != "MYSQL" || consistency != "STRONG" || isolation != "READ-COMMITTED" || zone != "Asia/Shanghai" {
		t.Fatalf("unexpected OceanBase session: %s %s %s %s: %v", mode, consistency, isolation, zone, err)
	}
	return db.WithContext(t.Context())
}

// TestOceanBaseODPSession keeps the same pool alive while the Gateway
// sampler and the shell gate stop the IAM leader and verify its successor.
func TestOceanBaseODPSession(t *testing.T) {
	if os.Getenv("ADDP_TEST_OB_ODP_SESSION") != "1" {
		t.Skip("requires the disposable ODP failover gate")
	}
	if os.Getenv("ADDP_MYSQL_PORT") != "2883" || os.Getenv("ADDP_DATABASE_RUNTIME_USER") != "addp_common_runtime@addp_platform#addp_disposable" ||
		os.Getenv("ADDP_DATABASE_DEPLOY_USER") != "" || os.Getenv("ADDP_DATABASE_DEPLOY_PASSWORD") != "" {
		t.Fatal("expected only the Common runtime identity through ODP")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(filepath.Dir(exe), "odp-recovered")
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("expected a new failover marker")
	}
	db := openCommonRuntime(t)
	switchLeader := func(t *testing.T, probe trySuccessor) {
		samples, gaps := 0, 0
		taken := false
		fmt.Println("ODP_SESSION_READY")
		deadline := time.NewTimer(4 * time.Minute)
		defer deadline.Stop()
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-deadline.C:
				t.Fatal("missing ODP recovery marker")
			case <-ticker.C:
				if _, err := os.Stat(marker); err == nil {
					if samples == 0 {
						t.Fatal("no in-window lock observations")
					}
					t.Logf("ODP lock observations=%d gaps=%d takeover before recovery marker=%t", samples, gaps, taken)
					return
				} else if !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				if !taken {
					var err error
					taken, err = probe()
					if errors.Is(err, errLockObservationDisconnected) {
						gaps++
						t.Logf("ODP lock gap %d after %d observations: %v", gaps, samples, err)
						continue
					}
					if err != nil {
						t.Fatalf("ODP lock observation %d: %v", samples+1, err)
					}
					samples++
				}
			}
		}
	}
	t.Run("named_locks", func(t *testing.T) {
		// Separate pools keep both writers out of the session reuse probe.
		holder, peer := openCommonRuntime(t), openCommonRuntime(t)
		ctx, cancel := context.WithTimeout(t.Context(), 270*time.Second)
		defer cancel()
		winner, err := checkLockHandoff(ctx, holder, peer, func(_ *sql.Conn, probe trySuccessor) error {
			schema.CheckExecutionResources(t, openCommonRuntime(t), func() { schema.CheckPoolSession(t, db, "Asia/Shanghai", func() { switchLeader(t, probe) }) })
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("ODP IAM election winner=%s one committed marker", winner)
	})
}
