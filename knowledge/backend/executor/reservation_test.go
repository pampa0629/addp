package executor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func startDocument(t *testing.T, db *gorm.DB, ttl, validity time.Duration) *Attempt {
	t.Helper()
	ctx := actor(t.Context(), "31")
	id, raw := seed(t, db, 910)
	p, err := Prepare(ctx, db, 7, raw)
	must(t, err)
	g := grant(p)
	now, err := execution.DatabaseNow(db)
	must(t, err)
	g.ExpiresAt = now.Add(validity)
	must(t, Bind(ctx, db, g, [][]int64{{1}}))
	a, err := ClaimNext(ctx, db, 7, "worker", ttl)
	must(t, err)
	if a == nil {
		t.Fatal("execution not claimed")
	}
	if r, err := a.ReserveDocument(ctx, db, 910); !errors.Is(err, ErrScope) || r != nil {
		t.Fatal("reserved before claiming item")
	}
	must(t, db.Exec(`UPDATE knowledge_batch SET item_states=jsonb_build_object(
		plan->'entries'->0->>'idempotency_key','building') WHERE batch=?`, id).Error)
	return a
}

func TestReserveDocument(t *testing.T) {
	db := postgresDB(t)
	ctx := t.Context()
	a := startDocument(t, db, time.Minute, time.Minute)
	if r, err := a.ReserveDocument(ctx, db, 911); !errors.Is(err, ErrScope) || r != nil {
		t.Fatal("unplanned item")
	}
	var wg sync.WaitGroup
	var result [2]*ReservedDocument
	var errs [2]error
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result[i], errs[i] = a.ReserveDocument(ctx, db, 910)
		}()
	}
	wg.Wait()
	var r *ReservedDocument
	for i, got := range result {
		if got == nil {
			if !errors.Is(errs[i], ErrScope) {
				t.Fatalf("duplicate: %v", errs[i])
			}
		} else {
			must(t, errs[i])
			if r != nil || got.Generation() == uuid.Nil {
				t.Fatal("unexpected generation")
			}
			r = got
		}
	}
	if r == nil {
		t.Fatal("missing reservation")
	}
	must(t, r.Check(ctx, db))
	if body, err := a.DocumentInput(ctx, db, 910); !errors.Is(err, ErrScope) || body != nil {
		t.Fatal("unreserved handoff accepted building document")
	}
	// Private pipe checks must use the reservation too, not only the first handoff.
	var out bytes.Buffer
	must(t, r.GuardDocument(ctx, db, bytes.NewReader(nil), &out))
	check := fmt.Sprintf("%x\n", sha256.Sum256(bytes.TrimSuffix(out.Bytes(), []byte{'\n'})))
	out.Reset()
	must(t, r.GuardDocument(ctx, db, strings.NewReader(check), &out))
	if !bytes.HasSuffix(out.Bytes(), []byte("\ntrue\n")) {
		t.Fatal("missing reservation check")
	}
	must(t, db.Exec("UPDATE library_member SET role='viewer'").Error)
	if err := r.Check(ctx, db); !errors.Is(err, ErrScope) {
		t.Fatal("permission revoked")
	}
	must(t, db.Exec("UPDATE library_member SET role='editor'").Error)
	must(t, db.Exec("UPDATE knowledge_batch SET plan=jsonb_set(plan,'{entries,0,relative_path}',to_jsonb('new.txt'::text))").Error)
	if err := r.Check(ctx, db); !errors.Is(err, ErrScope) {
		t.Fatal("plan changed")
	}
}

func TestReservedIdentity(t *testing.T) {
	db := postgresDB(t)
	ctx := t.Context()
	a := startDocument(t, db, time.Minute, time.Minute)
	// A retired or failed unknown writer is outside the partial unique
	// index. A conflict with it must still roll back the new insertion.
	must(t, db.Exec(`INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,state,profile)
		VALUES(7,1,4,910,?,?,'failed','')`, uuid.New(), strings.Repeat("a", 64)).Error)
	if r, err := a.ReserveDocument(ctx, db, 910); !errors.Is(err, ErrScope) || r != nil {
		t.Fatal("unresolved writer ignored")
	}
	must(t, db.Exec("UPDATE pdf_generation SET writer_open=false").Error)
	r, err := a.ReserveDocument(ctx, db, 910)
	must(t, err)
	must(t, r.Check(ctx, db))
	for _, mutation := range []string{
		"generation='" + uuid.NewString() + "'", "state='retired'", "state='active'", "writer_open=false",
		"source_format='markdown'", "digest='other'", "engine=5", "item=911", "profile='other'",
		"git_blob=repeat('a',40)", "model_version=1", "deployment='model'", "parts='[]'", "failure_code='failed'",
	} {
		tx := db.Begin()
		must(t, tx.Error)
		must(t, tx.Exec("UPDATE pdf_generation SET "+mutation+" WHERE generation=?", r.Generation()).Error)
		err := r.Check(ctx, tx)
		must(t, tx.Rollback().Error)
		if !errors.Is(err, ErrScope) {
			t.Fatalf("invalid generation %s: %v", mutation, err)
		}
	}
	must(t, db.Exec("UPDATE knowledge_batch SET cancel_requested=true").Error)
	if r.Check(ctx, db) == nil {
		t.Fatal("cancellation ignored")
	}
}

func TestReservationExpiresDuringInsert(t *testing.T) {
	for _, tc := range []struct {
		name          string
		ttl, validity time.Duration
	}{
		{"lease", 2 * time.Second, time.Minute},
		{"authorization", time.Minute, 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			db := postgresDB(t)
			a := startDocument(t, db, tc.ttl, tc.validity)
			var until time.Time
			must(t, db.Raw("SELECT least(lease_expires_at,authorization_expires_at) FROM common.task_executions WHERE execution_id=?", a.Lease.ExecutionID).Row().Scan(&until))
			tx := db.WithContext(ctx).Begin()
			must(t, tx.Error)
			defer tx.Rollback()
			var pid int
			must(t, tx.Raw(`INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,state,profile)
				VALUES(7,1,4,910,?,?,'building','') RETURNING pg_backend_pid()`, uuid.New(), strings.Repeat("a", 64)).Row().Scan(&pid))
			done := make(chan error, 1)
			go func() {
				r, err := a.ReserveDocument(ctx, db, 910)
				if r != nil {
					err = errors.New("unexpected reservation")
				}
				done <- err
			}()
			waitForBlock(t, tx, pid, done)
			must(t, tx.Exec("SELECT pg_sleep_until(?)", until).Error)
			must(t, tx.Rollback().Error)
			if err := <-done; !errors.Is(err, ErrScope) && !errors.Is(err, commonapi.ErrConflict) {
				t.Fatalf("reservation after expiry: %v", err)
			}
			var n int
			must(t, db.Raw("SELECT count(*) FROM pdf_generation").Row().Scan(&n))
			if n != 0 {
				t.Fatal("expired attempt left a generation")
			}
		})
	}
}
