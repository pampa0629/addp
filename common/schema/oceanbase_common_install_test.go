package schema_test

import (
	"errors"
	"fmt"
	"os"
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
	t.Run("worker_commit_recovery", func(t *testing.T) {
		host := os.Getenv("ADDP_TEST_OB_SECOND")
		if host == "" || host == os.Getenv("ADDP_MYSQL_HOST") {
			t.Fatal("commit recovery requires a different OBServer")
		}
		t.Setenv("ADDP_MYSQL_HOST", host)
		reader, err := bootstrap.OpenPlatformRuntime(database.Config{}, "common", &gorm.Config{Logger: logger.Discard})
		reader = checkOceanBaseCommonConnection(t, reader, err)
		schema.CheckWorkerCommitRecovery(t, db, reader)
	})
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
	t.Run("read_consistency", func(t *testing.T) {
		peer := os.Getenv("ADDP_TEST_OB_SECOND")
		if peer == "" || peer == os.Getenv("ADDP_MYSQL_HOST") {
			t.Fatal("read consistency requires a different OBServer")
		}
		t.Setenv("ADDP_MYSQL_HOST", peer)
		writer, err := bootstrap.OpenPlatformRuntime(database.Config{}, "common", &gorm.Config{Logger: logger.Discard})
		writer = checkOceanBaseCommonConnection(t, writer, err)
		schema.CheckExecutionReadConsistency(t, db, writer)
	})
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
}

func checkCommonRevision(t *testing.T, phase string) *gorm.DB {
	t.Helper()
	db, err := bootstrap.OpenPlatformRuntime(database.Config{}, "common", &gorm.Config{Logger: logger.Discard})
	db = checkOceanBaseCommonConnection(t, db, err)
	var version, pending int64
	if err := db.Raw("SELECT version,pending_version FROM common.startup_schema_revision WHERE owner='common'").
		Row().Scan(&version, &pending); err != nil {
		t.Fatal(err)
	}
	t.Logf("common startup schema version=%d pending=%d", version, pending)
	err = schema.Require(db, "common", schema.CommonVersion)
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
	return db.WithContext(t.Context())
}
