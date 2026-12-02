package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/mysql/mysqlcdctest"
	pluginshared "github.com/addp/common/engine/plugins/shared"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
)

// Exercise the exact privileges assigned to the worker and the independent schema approver.
func TestIntegrationMySQLCDCExactTargetCreation(t *testing.T) {
	db, provider, conn, database := openMySQLUpsertIntegration(t)
	defer db.Close()
	defer dropMySQLIntegrationDatabase(db, database)
	ctx := context.Background()
	if err := ensureMySQLTransferApplyLedger(ctx, db, database); err != nil {
		t.Fatal(err)
	}
	if err := provider.CheckCDCTarget(ctx, conn, database, "orders", true); err == nil {
		t.Fatal("accepted a CDC target without preinstalled routines")
	}
	const spatialName = "地块-é"
	cleanup := mysqlcdctest.Install(t, db, ".", database, "orders", spatialName)
	defer cleanup()
	user := "addp_t2_" + strings.TrimPrefix(database, "addp_common_mysql_it_")
	account := "'" + user + "'@'%'"
	password := uuid.NewString()
	if _, err := db.ExecContext(ctx, "CREATE USER "+account+" IDENTIFIED BY '"+password+"'"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.ExecContext(ctx, "DROP USER "+account); err != nil {
			t.Error(err)
		}
	}()
	ledger := mysqlDialect().QualifiedTable(database, mysqlTransferApplyLedgerTable)
	target := mysqlDialect().QualifiedTable(database, "orders")
	spatialTarget := mysqlDialect().QualifiedTable(database, spatialName)
	// MySQL permits granting DML on an absent table only together with CREATE.
	// Revoke CREATE before connecting the worker.
	for _, grant := range []string{"SELECT,INSERT,UPDATE ON " + ledger, "CREATE,SELECT,INSERT,UPDATE,DELETE ON " + target, "CREATE,SELECT ON " + spatialTarget,
		"EXECUTE ON PROCEDURE " + mysqlDialect().QualifiedTable(database, "_addp_transfer_cdc_prepare"), "EXECUTE ON PROCEDURE " + mysqlDialect().QualifiedTable(database, "_addp_transfer_cdc_check")} {
		if _, err := db.ExecContext(ctx, "GRANT "+grant+" TO "+account); err != nil {
			t.Fatal(err)
		}
	}
	for _, ref := range []string{target, spatialTarget} {
		if _, err := db.ExecContext(ctx, "REVOKE CREATE ON "+ref+" FROM "+account); err != nil {
			t.Fatal(err)
		}
	}
	conn["user"], conn["password"] = user, password
	opts := mysqlPartitionedApplyOptions()
	opts.RequireExistingLedger = true
	register := func(id, name string) {
		t.Helper()
		_, err := db.ExecContext(ctx, "INSERT INTO "+mysqlDialect().QualifiedTable(database, "_addp_transfer_cdc_approvals")+
			" (apply_identity,tenant_id,task_id,engine_id,target_name,server_uuid,engine_version,definition_hash,revision,expires_at) VALUES (?,3,7,17,?,@@server_uuid,2,REPEAT('a',64),1,UTC_TIMESTAMP(6)+INTERVAL 1 HOUR)", id, name)
		if err != nil {
			t.Fatal(err)
		}
	}
	register(opts.ApplyIdentity, "orders")
	path := mysqlIntegrationTablePath(database, "orders")
	if err := provider.CheckCDCTarget(ctx, conn, database, "orders", true); err != nil {
		t.Fatalf("approved initial preflight: %v", err)
	}
	if err := provider.PreparePartitionedTableChangeApply(ctx, conn, path, opts); err != nil {
		t.Fatalf("prepare approved table with exact privileges: %v", err)
	}
	if err := provider.PreparePartitionedTableChangeApply(ctx, conn, path, opts); err != nil {
		t.Fatalf("resume before first position: %v", err)
	}
	if _, err := provider.ApplyPartitionedTableChanges(ctx, conn, path, mysqlPartitionedApplyBatch("0", 0, 1, mysqlPositionedChange(1, 1, "approved")), opts); err != nil {
		t.Fatal(err)
	}
	assertMySQLPartitionedApplyRow(t, ctx, db, database, "orders", 1, "approved")
	spatialOpts := opts
	spatialOpts.ApplyIdentity = uuid.NewString()
	register(spatialOpts.ApplyIdentity, spatialName)
	spatialOpts.Fields = append(append([]datatype.FieldInfo(nil), opts.Fields...), datatype.FieldInfo{Name: "shape", Type: datatype.FieldTypeGeometry})
	spatialOpts.SpatialInfo = datatype.NewSingleGeometrySpatialInfo("shape", "Polygon", 4326, 2)
	if err := provider.PreparePartitionedTableChangeApply(ctx, conn, mysqlIntegrationTablePath(database, spatialName), spatialOpts); err != nil {
		t.Fatalf("prepare spatial table with exact privileges: %v", err)
	}
	approverName, secret, dropApprover := mysqlcdctest.SchemaApprover(t, db, database, "orders")
	defer dropApprover()
	dir := t.TempDir()
	credentials, _ := json.Marshal(map[string]string{"user": approverName, "password": secret})
	if err := os.WriteFile(filepath.Join(dir, "3-17-2.json"), credentials, 0600); err != nil {
		t.Fatal(err)
	}
	approver, err := OpenCDCIdentity(dir, 3, 17, 2, database, conn)
	if err != nil {
		t.Fatal(err)
	}
	defer approver.Close()
	schema := opts
	schema.Fields = append(append([]datatype.FieldInfo(nil), opts.Fields...), datatype.FieldInfo{Name: "approved_note", Type: datatype.FieldTypeString, Nullable: true})
	t.Run("rename cannot pass an in-flight schema approval", func(t *testing.T) {
		lockCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		blocker, err := db.Conn(lockCtx)
		if err != nil {
			t.Fatal(err)
		}
		defer blocker.Close()
		if _, err = blocker.ExecContext(lockCtx, "LOCK TABLES "+mysqlDialect().QualifiedTable(database, "_addp_transfer_cdc_approvals")+" WRITE"); err != nil {
			t.Fatal(err)
		}
		defer blocker.ExecContext(ctx, "UNLOCK TABLES")
		done := make(chan error, 1)
		go func() {
			done <- ApplyApprovedCDCColumns(lockCtx, approver, path, schema, map[string]bool{"approved_note": true})
		}()
		// Wait for the production DDL session to own the target lock, while
		// its independent verifier is blocked on the registration record.
		for {
			var held int
			if err := db.QueryRowContext(lockCtx, `SELECT COUNT(*) FROM performance_schema.metadata_locks l
              JOIN performance_schema.threads t ON t.thread_id=l.owner_thread_id
              WHERE l.object_schema=? AND l.object_name='orders' AND l.lock_status='GRANTED'
                AND t.processlist_user=?`, database, approverName).Scan(&held); err != nil {
				t.Fatal(err)
			}
			if held > 0 {
				break
			}
			select {
			case err := <-done:
				t.Fatalf("approval finished before lock: %v", err)
			case <-time.After(10 * time.Millisecond):
			}
		}
		mover, err := db.Conn(lockCtx)
		if err != nil {
			t.Fatal(err)
		}
		defer mover.Close()
		if _, err = mover.ExecContext(lockCtx, "SET SESSION lock_wait_timeout=1"); err != nil {
			t.Fatal(err)
		}
		_, err = mover.ExecContext(lockCtx, "RENAME TABLE "+target+" TO "+mysqlDialect().QualifiedTable(database, "unexpected_rename"))
		var native *mysqldriver.MySQLError
		if !errors.As(err, &native) || native.Number != 1205 {
			t.Fatalf("concurrent rename should time out: %v", err)
		}
		if _, err = blocker.ExecContext(lockCtx, "UNLOCK TABLES"); err != nil {
			t.Fatal(err)
		}
		if err = <-done; err != nil {
			t.Fatalf("approved DDL with scoped account: %v", err)
		}
	})

	if err := ApplyApprovedCDCColumns(ctx, approver, path, schema, map[string]bool{"approved_note": true}); err != nil {
		t.Fatalf("repeat approved columns: %v", err)
	}
	if err := provider.PreparePartitionedTableChangeApply(ctx, conn, path, schema); err != nil {
		t.Fatalf("worker verify extended original: %v", err)
	}
	opts.RequireTargetAbsent = true
	if err := provider.PreparePartitionedTableChangeApply(ctx, conn, path, opts); err == nil {
		t.Fatal("existing target accepted for strict creation")
	}
	if err := provider.PreparePartitionedTableChangeApply(ctx, conn, mysqlIntegrationTablePath(database, "other"), opts); err == nil {
		t.Fatal("created a table outside the approved scope")
	}
	opts.RequireTargetAbsent = false
	if _, err := db.ExecContext(ctx, "RENAME TABLE "+target+" TO "+mysqlDialect().QualifiedTable(database, "saved_orders")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE "+target+" LIKE "+mysqlDialect().QualifiedTable(database, "saved_orders")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO "+target+" (id,name) VALUES(1,'replacement')"); err != nil {
		t.Fatal(err)
	}
	if err := provider.PreparePartitionedTableChangeApply(ctx, conn, path, opts); err == nil {
		t.Fatal("resumed on replacement table")
	}
	if _, err := provider.ApplyPartitionedTableChanges(ctx, conn, path, mysqlPartitionedApplyBatch("0", 1, 2, mysqlPositionedChange(2, 1, "wrong")), opts); err == nil {
		t.Fatal("applied to replacement")
	}
	schema.Fields = append(schema.Fields, datatype.FieldInfo{Name: "forbidden_note", Type: datatype.FieldTypeString, Nullable: true})
	if err := ApplyApprovedCDCColumns(ctx, approver, path, schema, map[string]bool{"forbidden_note": true}); err == nil {
		t.Fatal("approved DDL on replacement")
	}
	var added int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=? AND table_name='orders' AND column_name='forbidden_note'", database).Scan(&added); err != nil || added != 0 {
		t.Fatalf("replacement column count %d: %v", added, err)
	}
	assertMySQLPartitionedApplyRow(t, ctx, db, database, "orders", 1, "replacement")
	var offset int
	if err := db.QueryRowContext(ctx, "SELECT next_offset FROM "+ledger+" WHERE apply_identity=?", opts.ApplyIdentity).Scan(&offset); err != nil || offset != 1 {
		t.Fatalf("replacement advanced offset: %d, %v", offset, err)
	}

}

func TestIntegrationMySQLPartitionedTableChangeApplyIsMonotonic(t *testing.T) {
	db, mysqlPlugin, connInfo, database := openMySQLUpsertIntegration(t)
	defer db.Close()
	defer dropMySQLIntegrationDatabase(db, database)
	ctx := context.Background()
	path := mysqlIntegrationTablePath(database, "orders")
	opts := mysqlPartitionedApplyOptions()
	if err := mysqlPlugin.PreparePartitionedTableChangeApply(ctx, connInfo, path, opts); err != nil {
		t.Fatalf("PreparePartitionedTableChangeApply failed: %v", err)
	}

	first := mysqlPartitionedApplyBatch("0", 0, 3,
		mysqlPositionedChange(1, 1, "first"),
		mysqlPositionedChange(2, 1, "latest-in-batch"),
		mysqlPositionedChange(3, 2, "second-key"),
	)
	result, err := mysqlPlugin.ApplyPartitionedTableChanges(ctx, connInfo, path, first, opts)
	if err != nil {
		t.Fatalf("first ApplyPartitionedTableChanges failed: %v", err)
	}
	if result.AppliedRecords != 2 || result.SkippedRecords != 1 {
		t.Fatalf("first result=%#v, want applied=2 skipped=1", result)
	}
	assertMySQLPartitionedApplyRow(t, ctx, db, database, "orders", 1, "latest-in-batch")

	stale := mysqlPartitionedApplyBatch("0", 0, 2,
		mysqlPositionedChange(1, 1, "stale-one"),
		mysqlPositionedChange(2, 2, "stale-two"),
	)
	result, err = mysqlPlugin.ApplyPartitionedTableChanges(ctx, connInfo, path, stale, opts)
	if err != nil {
		t.Fatalf("stale ApplyPartitionedTableChanges failed: %v", err)
	}
	if result.AppliedRecords != 0 || result.SkippedRecords != 2 {
		t.Fatalf("stale result=%#v, want applied=0 skipped=2", result)
	}
	assertMySQLPartitionedApplyRow(t, ctx, db, database, "orders", 1, "latest-in-batch")

	next := mysqlPartitionedApplyBatch("0", 3, 4, mysqlPositionedChange(4, 1, "new-session"))
	if _, err := mysqlPlugin.ApplyPartitionedTableChanges(ctx, connInfo, path, next, opts); err != nil {
		t.Fatalf("next ApplyPartitionedTableChanges failed: %v", err)
	}
	if _, err := mysqlPlugin.ApplyPartitionedTableChanges(ctx, connInfo, path, first, opts); err != nil {
		t.Fatalf("late old-worker ApplyPartitionedTableChanges failed: %v", err)
	}
	assertMySQLPartitionedApplyRow(t, ctx, db, database, "orders", 1, "new-session")

	gap := mysqlPartitionedApplyBatch("0", 5, 6, mysqlPositionedChange(6, 3, "gap"))
	if _, err := mysqlPlugin.ApplyPartitionedTableChanges(ctx, connInfo, path, gap, opts); err == nil || !strings.Contains(err.Error(), "ledger gap") {
		t.Fatalf("gap error=%v, want ledger gap", err)
	}
	drift := opts
	drift.SourceIdentity = "addp://engine/30/path/other.events?type=topic"
	if _, err := mysqlPlugin.ApplyPartitionedTableChanges(ctx, connInfo, path, next, drift); err == nil || !strings.Contains(err.Error(), "identity drift") {
		t.Fatalf("identity drift error=%v, want identity drift", err)
	}
}

func TestIntegrationMySQLPartitionedTableChangeApplyCommitsDeleteAndSkip(t *testing.T) {
	db, mysqlPlugin, connInfo, database := openMySQLUpsertIntegration(t)
	defer db.Close()
	defer dropMySQLIntegrationDatabase(db, database)
	ctx := context.Background()
	path := mysqlIntegrationTablePath(database, "orders")
	opts := mysqlPartitionedApplyOptions()
	if err := mysqlPlugin.PreparePartitionedTableChangeApply(ctx, connInfo, path, opts); err != nil {
		t.Fatalf("PreparePartitionedTableChangeApply failed: %v", err)
	}
	if _, err := mysqlPlugin.ApplyPartitionedTableChanges(ctx, connInfo, path, mysqlPartitionedApplyBatch("0", 0, 1, mysqlPositionedChange(1, 1, "created")), opts); err != nil {
		t.Fatalf("initial upsert failed: %v", err)
	}
	skip := plugin.PartitionedTableChange{Operation: plugin.TableChangeOperationSkip, Position: pluginshared.KafkaOffsetPosition("0", 2)}
	result, err := mysqlPlugin.ApplyPartitionedTableChanges(ctx, connInfo, path, mysqlPartitionedApplyBatch("0", 1, 2, skip), opts)
	if err != nil {
		t.Fatalf("skip apply failed: %v", err)
	}
	if result.AppliedRecords != 0 || result.SkippedRecords != 1 {
		t.Fatalf("skip result=%#v, want applied=0 skipped=1", result)
	}
	assertMySQLPartitionedApplyRow(t, ctx, db, database, "orders", 1, "created")

	deleted := plugin.PartitionedTableChange{
		Operation: plugin.TableChangeOperationDelete,
		Position:  pluginshared.KafkaOffsetPosition("0", 3),
		Row:       map[string]interface{}{"id": int64(1)},
	}
	if _, err := mysqlPlugin.ApplyPartitionedTableChanges(ctx, connInfo, path, mysqlPartitionedApplyBatch("0", 2, 3, deleted), opts); err != nil {
		t.Fatalf("delete apply failed: %v", err)
	}
	var rowCount int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+mysqlDialect().QualifiedTable(database, "orders")+" WHERE id = ?", 1).Scan(&rowCount); err != nil {
		t.Fatal(err)
	}
	if rowCount != 0 {
		t.Fatalf("deleted row count=%d, want 0", rowCount)
	}
	var nextOffset int64
	if err := db.QueryRowContext(ctx, "SELECT next_offset FROM "+mysqlDialect().QualifiedTable(database, mysqlTransferApplyLedgerTable)+" WHERE apply_identity = ? AND partition_key = ?", opts.ApplyIdentity, "0").Scan(&nextOffset); err != nil {
		t.Fatal(err)
	}
	if nextOffset != 3 {
		t.Fatalf("ledger next_offset=%d, want 3", nextOffset)
	}
}

func TestIntegrationMySQLPartitionedTableChangeApplyRollsBackLedgerWithBusinessWrite(t *testing.T) {
	db, mysqlPlugin, connInfo, database := openMySQLUpsertIntegration(t)
	defer db.Close()
	defer dropMySQLIntegrationDatabase(db, database)
	ctx := context.Background()
	path := mysqlIntegrationTablePath(database, "orders")
	opts := mysqlPartitionedApplyOptions()
	if err := mysqlPlugin.PreparePartitionedTableChangeApply(ctx, connInfo, path, opts); err != nil {
		t.Fatalf("PreparePartitionedTableChangeApply failed: %v", err)
	}
	invalid := plugin.PartitionedTableChange{
		Operation: plugin.TableChangeOperationUpsert,
		Position:  pluginshared.KafkaOffsetPosition("0", 1),
		Row:       map[string]interface{}{"id": int64(1), "name": nil},
	}
	if _, err := mysqlPlugin.ApplyPartitionedTableChanges(ctx, connInfo, path, mysqlPartitionedApplyBatch("0", 0, 1, invalid), opts); err == nil {
		t.Fatal("ApplyPartitionedTableChanges accepted a NULL value for a NOT NULL business column")
	}
	var ledgerCount int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+mysqlDialect().QualifiedTable(database, mysqlTransferApplyLedgerTable)+" WHERE apply_identity = ?", opts.ApplyIdentity).Scan(&ledgerCount); err != nil {
		t.Fatal(err)
	}
	if ledgerCount != 0 {
		t.Fatalf("ledger rows after rolled-back business write=%d, want 0", ledgerCount)
	}
}

func TestIntegrationMySQLPartitionedTableChangeApplyRejectsMalformedLedger(t *testing.T) {
	db, mysqlPlugin, connInfo, database := openMySQLUpsertIntegration(t)
	defer db.Close()
	defer dropMySQLIntegrationDatabase(db, database)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, "CREATE TABLE "+mysqlDialect().QualifiedTable(database, mysqlTransferApplyLedgerTable)+" (id BIGINT PRIMARY KEY) ENGINE=InnoDB"); err != nil {
		t.Fatalf("create malformed ledger: %v", err)
	}
	err := mysqlPlugin.PreparePartitionedTableChangeApply(ctx, connInfo, mysqlIntegrationTablePath(database, "orders"), mysqlPartitionedApplyOptions())
	if err == nil || !strings.Contains(err.Error(), "transfer apply ledger") {
		t.Fatalf("malformed ledger error=%v, want explicit ledger rejection", err)
	}
	exists, err := mysqlBaseTableExists(ctx, db, database, "orders")
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("malformed ledger rejection created the business target table")
	}
}

func TestIntegrationMySQLPartitionedTableChangeApplyCancelsWhileLedgerLocked(t *testing.T) {
	db, mysqlPlugin, connInfo, database := openMySQLUpsertIntegration(t)
	defer db.Close()
	defer dropMySQLIntegrationDatabase(db, database)
	ctx := context.Background()
	path := mysqlIntegrationTablePath(database, "orders")
	opts := mysqlPartitionedApplyOptions()
	if err := mysqlPlugin.PreparePartitionedTableChangeApply(ctx, connInfo, path, opts); err != nil {
		t.Fatalf("PreparePartitionedTableChangeApply failed: %v", err)
	}
	if _, err := mysqlPlugin.ApplyPartitionedTableChanges(ctx, connInfo, path, mysqlPartitionedApplyBatch("0", 0, 1, mysqlPositionedChange(1, 1, "created")), opts); err != nil {
		t.Fatalf("initial apply failed: %v", err)
	}

	lockTx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	qualifiedLedger := mysqlDialect().QualifiedTable(database, mysqlTransferApplyLedgerTable)
	var lockedOffset int64
	if err := lockTx.QueryRowContext(ctx, "SELECT next_offset FROM "+qualifiedLedger+" WHERE apply_identity = ? AND partition_key = ? FOR UPDATE", opts.ApplyIdentity, "0").Scan(&lockedOffset); err != nil {
		_ = lockTx.Rollback()
		t.Fatalf("lock apply ledger: %v", err)
	}

	applyCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	started := time.Now()
	_, applyErr := mysqlPlugin.ApplyPartitionedTableChanges(applyCtx, connInfo, path, mysqlPartitionedApplyBatch("0", 1, 2, mysqlPositionedChange(2, 2, "blocked")), opts)
	cancel()
	if applyErr == nil {
		_ = lockTx.Rollback()
		t.Fatal("ApplyPartitionedTableChanges succeeded while ledger row remained locked")
	}
	if time.Since(started) > 2*time.Second {
		_ = lockTx.Rollback()
		t.Fatalf("locked ledger cancellation took too long: %s", time.Since(started))
	}
	if err := lockTx.Rollback(); err != nil {
		t.Fatalf("release ledger lock: %v", err)
	}

	var nextOffset int64
	if err := db.QueryRowContext(ctx, "SELECT next_offset FROM "+qualifiedLedger+" WHERE apply_identity = ? AND partition_key = ?", opts.ApplyIdentity, "0").Scan(&nextOffset); err != nil {
		t.Fatal(err)
	}
	if nextOffset != 1 {
		t.Fatalf("ledger next_offset after cancellation=%d, want 1", nextOffset)
	}
	var blockedRows int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+mysqlDialect().QualifiedTable(database, "orders")+" WHERE id = ?", 2).Scan(&blockedRows); err != nil {
		t.Fatal(err)
	}
	if blockedRows != 0 {
		t.Fatalf("business rows after cancellation=%d, want 0", blockedRows)
	}
	if _, err := mysqlPlugin.ApplyPartitionedTableChanges(ctx, connInfo, path, mysqlPartitionedApplyBatch("0", 1, 2, mysqlPositionedChange(2, 2, "recovered")), opts); err != nil {
		t.Fatalf("apply after releasing ledger lock: %v", err)
	}
	assertMySQLPartitionedApplyRow(t, ctx, db, database, "orders", 2, "recovered")
}

func mysqlPartitionedApplyOptions() plugin.PartitionedTableChangeApplyOptions {
	return plugin.PartitionedTableChangeApplyOptions{
		ApplyIdentity:  uuid.NewString(),
		SourceIdentity: "addp://engine/30/path/orders.events?type=topic",
		Fields: []datatype.FieldInfo{
			{Name: "id", Type: datatype.FieldTypeBigInt, Nullable: false},
			{Name: "name", Type: datatype.FieldTypeString, Nullable: false},
		},
		Keys: []string{"id"},
	}
}

func mysqlPartitionedApplyBatch(partition string, start, end int64, changes ...plugin.PartitionedTableChange) *plugin.PartitionedTableChangeBatch {
	return &plugin.PartitionedTableChangeBatch{
		Partition:     partition,
		StartPosition: pluginshared.KafkaOffsetPosition(partition, start),
		EndPosition:   pluginshared.KafkaOffsetPosition(partition, end),
		Changes:       changes,
	}
}

func mysqlPositionedChange(nextOffset, id int64, name string) plugin.PartitionedTableChange {
	return plugin.PartitionedTableChange{
		Operation: plugin.TableChangeOperationUpsert,
		Position:  pluginshared.KafkaOffsetPosition("0", nextOffset),
		Row:       map[string]interface{}{"id": id, "name": name},
	}
}

func assertMySQLPartitionedApplyRow(t *testing.T, ctx context.Context, db *sql.DB, database, table string, id int64, wantName string) {
	t.Helper()
	var name string
	if err := db.QueryRowContext(ctx, "SELECT name FROM "+mysqlDialect().QualifiedTable(database, table)+" WHERE id = ?", id).Scan(&name); err != nil {
		t.Fatalf("query target id=%d: %v", id, err)
	}
	if name != wantName {
		t.Fatalf("target id=%d name=%q, want %q", id, name, wantName)
	}
}
