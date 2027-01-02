package executor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization/authtest"
	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func manifest(batch string, item int64) (execution.KnowledgeBatch, []byte, []byte) {
	doc := execution.KnowledgeDocument{EngineID: 4, ItemID: item, RelativePath: "资料/a.txt",
		SourceDigest: strings.Repeat("a", 64), Format: "text", ItemType: "file", StorageRef: "docs/a.txt",
		Fingerprint: models.GenerateItemFingerprint(4, "docs/a.txt")}
	key := fmt.Sprintf("%d:%s", doc.ItemID, doc.SourceDigest)
	config := execution.KnowledgeBatch{Version: 1, BatchID: batch, LibraryID: 1, Entries: []execution.KnowledgeDocument{doc}}
	plan, _ := json.Marshal(map[string]any{"tenant": 7, "library": 1, "directory_paths": [][]string{{"资料"}},
		"entries": []map[string]any{{"item": doc.ItemID, "relative_path": doc.RelativePath,
			"source_digest": doc.SourceDigest, "idempotency_key": key}}})
	states, _ := json.Marshal(map[string]string{key: "pending"})
	return config, plan, states
}

func TestFrozenPlan(t *testing.T) {
	c, plan, states := manifest(uuid.NewString(), 9007199254740993)
	p := Pending{Actor: Actor{Tenant: 7}, Library: 1}
	must(t, matchPlan(p, &c, plan, states, "pending"))
	for _, bad := range []string{strings.Replace(string(plan), "资料/a.txt", "a.txt", 1),
		strings.Replace(string(plan), "9007199254740993", "9007199254740992", 1),
		strings.Replace(string(plan), `"tenant":7`, `"tenant":8`, 1)} {
		if matchPlan(p, &c, []byte(bad), states, "pending") == nil {
			t.Fatal("accepted changed plan")
		}
	}
	if matchPlan(p, &c, plan, []byte("{}"), "pending") == nil {
		t.Fatal("accepted missing item")
	}
}

func postgresDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("KNOWLEDGE_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated Knowledge test database")
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Port() == "" || u.RawQuery != "sslmode=disable" ||
		(u.Path != "/addp_test" && u.Path != "/addp_knowledge_disposable") ||
		(u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") {
		t.Fatal("expected an explicit local Knowledge PostgreSQL test URL")
	}
	schema := "kb_exec_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := gorm.Open(postgres.Open(u.String()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("test PostgreSQL connection failed")
	}
	pool, err := db.DB()
	must(t, err)
	t.Cleanup(func() { pool.Close() })
	must(t, db.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { must(t, db.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
	schemaSQL, err := os.ReadFile("../schema.sql")
	must(t, err)
	must(t, db.Exec(string(schemaSQL)).Error)
	must(t, execution.EnsureStore(db))
	must(t, db.Exec("INSERT INTO library(tenant,name,owner_membership) VALUES(7,'test',8)").Error)
	must(t, db.Exec("INSERT INTO library_member VALUES(7,1,1,'editor')").Error)
	must(t, db.Exec("INSERT INTO library_directory(tenant,library,name) VALUES(7,1,'资料')").Error)
	return db
}

func seed(t *testing.T, db *gorm.DB, item int64) (string, []byte) {
	t.Helper()
	id := uuid.NewString()
	c, plan, states := manifest(id, item)
	raw, err := json.Marshal(c)
	must(t, err)
	must(t, db.Exec("INSERT INTO knowledge_batch(batch,tenant,library,state,plan,item_states) VALUES(?,7,1,'planned',?::jsonb,?::jsonb)", id, string(plan), string(states)).Error)
	t.Cleanup(func() {
		match := "tenant_id=7 AND module='knowledge' AND source='knowledge' AND task_type=? AND source_task_id=?"
		must(t, db.Where(match, execution.TaskTypeKnowledgeBatchIndex, id).Delete(&execution.TaskExecution{}).Error)
		var n int64
		must(t, db.Model(&execution.TaskExecution{}).Where(match, execution.TaskTypeKnowledgeBatchIndex, id).Count(&n).Error)
		if n != 0 {
			t.Error("execution fixture leaked")
		}
	})
	return id, raw
}

func actor(ctx context.Context, principal string) context.Context {
	return execution.WithUserOrigin(ctx, authtest.NewTenantUserAuthContext("7", principal, nil))
}

func grant(p Pending) Grant {
	return Grant{p, 1 + rand.Int64N(1<<62), time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)}
}

func TestBatchTransactions(t *testing.T) {
	db := postgresDB(t)
	ctx := actor(t.Context(), "31")
	id, raw := seed(t, db, 9007199254740993)
	if _, err := Prepare(t.Context(), db, 7, raw); err == nil {
		t.Fatal("accepted missing user")
	}
	if _, err := Prepare(ctx, db, 8, raw); err == nil {
		t.Fatal("accepted other tenant")
	}
	var wg sync.WaitGroup
	var prepared [2]Pending
	var errs [2]error
	for i := range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); prepared[i], errs[i] = Prepare(ctx, db, 7, raw) }()
	}
	wg.Wait()
	for _, err := range errs {
		must(t, err)
	}
	p := prepared[0]
	if p.ID == "" || prepared[1] != p || p.Batch != id {
		t.Fatal("pending execution was not unique")
	}
	_, digest, err := execution.ParseKnowledgeBatch(raw)
	must(t, err)
	if digest != p.Digest {
		t.Fatal("canonical digest drift")
	}
	if a, err := ClaimNext(ctx, db, 7, "worker", time.Minute); err != nil || a != nil {
		t.Fatal("unbound claim", err)
	}
	g := grant(p)
	bad := g
	bad.Pending.Digest = strings.Repeat("0", 64)
	if Bind(ctx, db, bad, [][]int64{{1}}) == nil || Bind(actor(t.Context(), "32"), db, g, [][]int64{{1}}) == nil {
		t.Fatal("admitted wrong origin or scope")
	}
	bad = g
	bad.ExpiresAt = time.Now().Add(-time.Minute)
	if Bind(ctx, db, bad, [][]int64{{1}}) == nil {
		t.Fatal("admitted expired reference")
	}
	must(t, db.Exec("UPDATE library_member SET role='viewer'").Error)
	if !errors.Is(Bind(ctx, db, g, [][]int64{{1}}), ErrScope) {
		t.Fatal("admitted revoked editor")
	}
	must(t, db.Exec("UPDATE library_member SET role='editor'").Error)
	must(t, Bind(ctx, db, g, [][]int64{{1}}))
	if Bind(ctx, db, g, [][]int64{{1}}) == nil {
		t.Fatal("rebound grant")
	}
	if a, err := ClaimNext(ctx, db, 8, "worker", time.Minute); err != nil || a != nil {
		t.Fatal("cross-tenant claim", err)
	}

	var attempts [2]*Attempt
	for i := range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); attempts[i], errs[i] = ClaimNext(ctx, db, 7, "worker", time.Minute) }()
	}
	wg.Wait()
	for _, err := range errs {
		must(t, err)
	}
	if (attempts[0] == nil) == (attempts[1] == nil) {
		t.Fatal("expected exactly one claim")
	}
	a := attempts[0]
	if a == nil {
		a = attempts[1]
	}
	if a.Grant != g || a.Lease.Attempt != 1 || a.Lease.ExecutionID != p.ID || a.Lease.TenantID != p.Actor.Tenant || a.Lease.Token == "" || a.Lease.Owner != "worker" {
		t.Fatal("claimed lease or authorization does not match the bound execution")
	}
	var state string
	must(t, db.Raw("SELECT state FROM knowledge_batch WHERE batch=?", id).Row().Scan(&state))
	if state != "running" {
		t.Fatal(state)
	}
	allow := func(context.Context, Attempt) error { return nil }
	deny := func(context.Context, Attempt) error { return ErrScope }
	if a.Renew(ctx, db, time.Minute, deny) == nil {
		t.Fatal("external denial ignored")
	}
	must(t, a.Renew(ctx, db, time.Minute, allow))
	noCall := func(context.Context, Attempt) error {
		t.Fatal("invalid attempt reached external verification")
		return nil
	}
	stale := *a
	stale.Lease.Token = uuid.NewString()
	if stale.Renew(ctx, db, time.Minute, noCall) == nil {
		t.Fatal("stale lease")
	}
	stale = *a
	stale.Grant.AuthorizationID++
	if stale.Renew(ctx, db, time.Minute, noCall) == nil {
		t.Fatal("changed grant")
	}
	revoke := func(ctx context.Context, _ Attempt) error {
		return db.WithContext(ctx).Exec("UPDATE library_member SET role='viewer'").Error
	}
	if !errors.Is(a.Renew(ctx, db, time.Minute, revoke), ErrScope) ||
		!errors.Is(a.Renew(ctx, db, time.Minute, noCall), ErrScope) {
		t.Fatal("revoked renewal")
	}
	must(t, db.Exec("UPDATE library_member SET role='editor'").Error)
	cancel := func(ctx context.Context, _ Attempt) error {
		return db.WithContext(ctx).Exec("UPDATE knowledge_batch SET cancel_requested=true WHERE batch=?", id).Error
	}
	if !errors.Is(a.Renew(ctx, db, time.Minute, cancel), sql.ErrNoRows) ||
		a.Renew(ctx, db, time.Minute, noCall) == nil || CloseUnstarted(ctx, db, p) == nil {
		t.Fatal("unsafe running cancellation")
	}
}

// Pin the batch while a second connection selects and locks the execution.
// Observe a real wait on this transaction; a goroutine start isn't a lock.
func blockedClaim(t *testing.T, db *gorm.DB, p Pending, beforeRelease func(*gorm.DB)) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	tx := db.WithContext(ctx).Begin()
	must(t, tx.Error)
	defer tx.Rollback()
	var pid int
	must(t, tx.Raw("SELECT pg_backend_pid() FROM knowledge_batch WHERE batch=? FOR UPDATE", p.Batch).Row().Scan(&pid))
	done := make(chan error, 1)
	go func() {
		a, err := ClaimNext(ctx, db, p.Actor.Tenant, "worker", time.Minute)
		if a != nil {
			err = errors.New("unexpected successful claim")
		}
		done <- err
	}()
	waitForBlock(t, tx, pid, done)
	beforeRelease(tx)
	must(t, tx.Commit().Error)
	return <-done
}

func waitForBlock(t *testing.T, tx *gorm.DB, pid int, done <-chan error) {
	t.Helper()
	for {
		var waiting bool
		must(t, tx.Raw("SELECT EXISTS (SELECT FROM pg_locks WHERE NOT granted AND ?=ANY(pg_blocking_pids(pid)))", pid).Row().Scan(&waiting))
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("expected lock wait, got %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestCancellationAndExpiry(t *testing.T) {
	db := postgresDB(t)
	ctx := actor(t.Context(), "31")
	create := func(t *testing.T) Pending {
		_, raw := seed(t, db, 9007199254740993)
		p, err := Prepare(ctx, db, 7, raw)
		must(t, err)
		return p
	}
	check := func(t *testing.T, p Pending, status, state string) {
		t.Helper()
		var job execution.TaskExecution
		must(t, db.Where("execution_id=?", p.ID).First(&job).Error)
		var actual string
		must(t, db.Raw("SELECT state FROM knowledge_batch WHERE batch=?", p.Batch).Row().Scan(&actual))
		if actual != state || job.Status != status || job.Attempt != 0 || job.LeaseToken != nil || job.StartedAt != nil {
			t.Fatal("unexpected execution or batch transition", job.Status, actual)
		}
	}
	t.Run("cancel during claim", func(t *testing.T) {
		p := create(t)
		must(t, Bind(ctx, db, grant(p), [][]int64{{1}}))
		if CloseUnstarted(ctx, db, p) == nil {
			t.Fatal("closed without cancellation")
		}
		err := blockedClaim(t, db, p, func(tx *gorm.DB) {
			must(t, tx.Exec(`UPDATE knowledge_batch SET state='canceled',cancel_requested=true,
				item_states=jsonb_build_object(plan->'entries'->0->>'idempotency_key','canceled')
				WHERE batch=?`, p.Batch).Error)
		})
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("claim after cancellation: %v", err)
		}
		check(t, p, execution.ExecutionStatusPending, "canceled")
		must(t, CloseUnstarted(ctx, db, p))
		check(t, p, execution.ExecutionStatusCancelled, "canceled")
	})
	t.Run("incomplete cancellation", func(t *testing.T) {
		p := create(t)
		must(t, db.Exec("UPDATE knowledge_batch SET state='canceled',cancel_requested=true,item_states='{}' WHERE batch=?", p.Batch).Error)
		if !errors.Is(CloseUnstarted(ctx, db, p), ErrScope) {
			t.Fatal("closed without all canceled items")
		}
		check(t, p, execution.ExecutionStatusPending, "canceled")
	})
	t.Run("authorization expires while blocked", func(t *testing.T) {
		p := create(t)
		g := grant(p)
		now, err := execution.DatabaseNow(db)
		must(t, err)
		g.ExpiresAt = now.Add(2 * time.Second)
		must(t, Bind(ctx, db, g, [][]int64{{1}}))
		err = blockedClaim(t, db, p, func(tx *gorm.DB) {
			must(t, tx.Exec("SELECT pg_sleep_until(?)", g.ExpiresAt).Error)
		})
		if !errors.Is(err, commonapi.ErrConflict) {
			t.Fatalf("claim after expiry: %v", err)
		}
		check(t, p, execution.ExecutionStatusPending, "planned")
	})
}

func TestQueueIgnoresNewlyLinkedDocument(t *testing.T) {
	db := postgresDB(t)
	ctx := actor(t.Context(), "31")
	var last Pending
	for _, item := range []int64{910, 911} {
		_, raw := seed(t, db, item)
		p, err := Prepare(ctx, db, 7, raw)
		must(t, err)
		must(t, Bind(ctx, db, grant(p), [][]int64{{1}}))
		last = p
	}
	// A separate online request started linking the first document after binding.
	must(t, db.Exec(`INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,state,profile)
		VALUES(7,1,4,910,?,?,'building','test')`, uuid.NewString(), strings.Repeat("a", 64)).Error)
	a, err := ClaimNext(ctx, db, 7, "worker", time.Minute)
	must(t, err)
	if a == nil || a.Grant.Pending != last {
		t.Fatal("unrelated batch was blocked")
	}
	for _, state := range []string{"building", "active"} {
		must(t, db.Exec("UPDATE pdf_generation SET state=?", state).Error)
		if next, err := ClaimNext(ctx, db, 7, "worker", time.Minute); err != nil || next != nil {
			t.Fatal("claimed an existing document", err)
		}
	}
}

func TestConfirmedDirectoryChains(t *testing.T) {
	db := postgresDB(t)
	p := Pending{Actor: Actor{Tenant: 7}, Library: 1}
	must(t, db.Exec(`INSERT INTO library_directory(tenant,library,parent,name)
		VALUES (7,1,1,'子目录'),(7,1,NULL,'其他')`).Error)
	docs := []execution.KnowledgeDocument{
		{RelativePath: "a.txt"}, {RelativePath: "资料/b.txt"},
		{RelativePath: "资料/子目录/c.txt"}, {RelativePath: "资料/子目录/d.txt"},
	}
	chains := [][]int64{{}, {1}, {1, 2}, {1, 2}}
	tx := db.Begin()
	must(t, tx.Error)
	defer tx.Rollback()
	must(t, lockDirectories(tx, p, docs, chains))
	// A concurrent rename or replacement must wait for binding to finish.
	for _, id := range []int{1, 2} {
		err := db.Exec("SELECT id FROM library_directory WHERE id=? FOR UPDATE NOWAIT", id).Error
		var pg interface{ SQLState() string }
		if !errors.As(err, &pg) || pg.SQLState() != "55P03" {
			t.Fatal("confirmation did not lock a directory", id, err)
		}
	}
	must(t, tx.Rollback().Error)
	for _, wrong := range [][][]int64{
		chains[1:], {{1}, {1}, {1, 2}, {1, 2}}, {{}, {1}, {1, 2}, {1, 3}}, {{}, {1}, {1, 2}, {1, 1}},
	} {
		if !errors.Is(lockDirectories(db, p, docs, wrong), ErrScope) {
			t.Fatal("accepted inconsistent directory evidence")
		}
	}
	must(t, db.Exec("UPDATE library_directory SET parent=3 WHERE id=2").Error)
	if !errors.Is(lockDirectories(db, p, docs, chains), ErrScope) {
		t.Fatal("accepted a moved child directory")
	}
}
