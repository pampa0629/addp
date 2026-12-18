package schema

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"
)

// CheckPoolSession runs only in the disposable platform gates. No business
// table participates. The order fixture has a committed row in partition p0.
func CheckPoolSession(t *testing.T, db *gorm.DB, zone string, switchLeader func()) {
	t.Helper()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	// Drain the test pool without changing the application's pool policy.
	drain := func() {
		pool.SetMaxIdleConns(0)
		if stats := pool.Stats(); stats.OpenConnections != 0 {
			t.Fatalf("pool not drained: %+v", stats)
		}
		pool.SetMaxIdleConns(1)
	}
	drain()
	defer pool.SetMaxIdleConns(2)
	const row = " FROM string_order_probe WHERE shard=0 AND seq=0 AND tenant_id=7"
	check := func(phase string) uint64 {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		var id uint64
		var name, tz, isolation, client, connection, results, collation, label string
		var auto, folded, padded int
		err := pool.QueryRowContext(ctx, `SELECT CONNECTION_ID(),DATABASE(),@@SESSION.time_zone,
            @@SESSION.transaction_isolation,@@SESSION.autocommit,@@character_set_client,
            @@character_set_connection,@@character_set_results,@@collation_connection,
            'A'='a','名'='名 ',label`+row).Scan(&id, &name, &tz, &isolation, &auto, &client, &connection, &results, &collation, &folded, &padded, &label)
		if err != nil {
			t.Fatalf("%s: %v", phase, err)
		}
		t.Logf("%s id=%d database=%s zone=%s isolation=%s autocommit=%d charset=%s/%s/%s collation=%s", phase, id, name, tz, isolation, auto, client, connection, results, collation)
		if id == 0 || name != "common" || tz != zone || isolation != "READ-COMMITTED" || auto != 1 ||
			client != "utf8mb4" || connection != "utf8mb4" || results != "utf8mb4" || collation != "utf8mb4_0900_bin" ||
			folded != 0 || padded != 0 || label != "重庆" {
			t.Fatalf("%s: session drift or partial write: case=%d padding=%d label=%q", phase, folded, padded, label)
		}
		return id
	}
	before := check("initial")
	if id := check("reused"); id != before {
		t.Fatal("no reuse observed before fault")
	}
	if switchLeader != nil {
		switchLeader()
		// Do not re-open the pool or retry the first post-election statement.
		after := check("after-election")
		t.Logf("proxy connection ID changed across election: %t", after != before)
	}
	// Exercise a transaction-scoped change, then reuse the same connection.
	owner := check("before-transaction")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	tx, err := pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE string_order_probe SET label='会话🧭' WHERE shard=0 AND seq=0 AND tenant_id=7"); err != nil {
		t.Fatal(err)
	}
	var inside uint64
	var value string
	if err := tx.QueryRowContext(ctx, "SELECT CONNECTION_ID(),label"+row).Scan(&inside, &value); err != nil || inside != owner || value != "会话🧭" {
		t.Fatalf("uncommitted owner=%d value=%q err=%v", inside, value, err)
	}
	// Acquire a second connection before starting the timeout. This separates
	// a blocked statement from waiting for a free pool slot.
	waiter, err := pool.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer waiter.Rollback()
	var blocked uint64
	if err := waiter.QueryRowContext(ctx, "SELECT CONNECTION_ID(),label"+row).Scan(&blocked, &value); err != nil || blocked == owner || value != "重庆" {
		t.Fatalf("independent reader=%d value=%q err=%v", blocked, value, err)
	}
	wait, stop := context.WithTimeout(ctx, 500*time.Millisecond)
	err = waiter.QueryRowContext(wait, "SELECT label"+row+" FOR UPDATE").Scan(&value)
	stop()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected blocked read deadline, got %v", err)
	}
	_ = waiter.Rollback()
	if stats := pool.Stats(); stats.InUse != 1 || stats.Idle != 0 {
		t.Fatalf("canceled waiter returned to pool: %+v", stats)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if id := check("after-rollback"); id != owner {
		t.Fatalf("expected connection %d after rollback", owner)
	}
	drain()
	if id := check("fresh"); id == owner || id == blocked {
		t.Fatal("expected new session after draining pool")
	}
}
