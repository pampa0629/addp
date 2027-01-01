package executor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/google/uuid"
)

// Count complete requests even when a pipe splits a frame across reads.
type checkObserver struct {
	io.Reader
	count       int
	beforeCheck func(int) error
}

func (r *checkObserver) Read(buf []byte) (int, error) {
	n, err := r.Reader.Read(buf)
	if bytes.IndexByte(buf[:n], '\n') >= 0 {
		r.count++
		if e := r.beforeCheck(r.count); e != nil {
			return 0, e
		}
	}
	return n, err
}

// Python owns item transitions. Use its real BatchStore against the same
// private schema. The Go lease is only sent through the child's stdin.
func TestDocumentHandoff(t *testing.T) {
	runHandoff(t, "")
}

func TestReservedHandoff(t *testing.T) {
	for _, phase := range []string{"stage", "stage-denied", "stage-lost", "stage-expired"} {
		t.Run(phase, func(t *testing.T) { runHandoff(t, phase) })
	}
}

func runHandoff(t *testing.T, stage string) {
	db := postgresDB(t)
	ctx := actor(t.Context(), "31")
	const item = 9007199254740993
	id, _ := seed(t, db, item)
	c, _, _ := manifest(id, item)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("synthetic text")))
	c.Entries[0].SourceDigest = digest
	key := fmt.Sprintf("%d:%s", item, digest)
	raw, err := json.Marshal(c)
	must(t, err)
	must(t, db.Exec(`UPDATE knowledge_batch SET
		plan=jsonb_set(jsonb_set(plan,'{entries,0,source_digest}',to_jsonb(?::text)),
			'{entries,0,idempotency_key}',to_jsonb(?::text)),
		item_states=jsonb_build_object(?::text,'pending') WHERE batch=?`, digest, key, key, id).Error)
	p, err := Prepare(ctx, db, 7, raw)
	must(t, err)
	must(t, Bind(ctx, db, grant(p)))
	a, err := ClaimNext(ctx, db, 7, "test", time.Minute)
	must(t, err)
	if a == nil {
		t.Fatal("execution not claimed")
	}
	if body, err := a.DocumentInput(ctx, db, item); !errors.Is(err, ErrScope) || body != nil {
		t.Fatal("unclaimed item handed off")
	}
	var schema string
	must(t, db.Raw("SELECT current_schema()").Row().Scan(&schema))
	var reservation *ReservedDocument
	probe := func(phase string, stopAt int) {
		t.Helper()
		childCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(childCtx, "venv/bin/python", "-m", "tests.batch_document_probe", schema, id, phase)
		cmd.Dir = ".."
		// Do not include the payload or child exception in test failures.
		if phase == "claim" {
			must(t, cmd.Run())
			return
		}
		input, err := cmd.StdinPipe()
		must(t, err)
		output, err := cmd.StdoutPipe()
		must(t, err)
		must(t, cmd.Start())
		observer := &checkObserver{Reader: output, beforeCheck: func(n int) error {
			if n == stopAt {
				// System's response has arrived, but the owner closed this
				// execution before the child can accept it.
				return execution.CompleteWithLease(ctx, db, a.Lease, execution.ExecutionStatusFailed, nil)
			}
			return nil
		}}
		var guardErr error
		if reservation == nil {
			guardErr = a.GuardDocument(childCtx, db, item, observer, input)
		} else {
			guardErr = reservation.GuardDocument(childCtx, db, observer, input)
		}
		input.Close()
		must(t, cmd.Wait())
		if stopAt == 0 {
			must(t, guardErr)
			want := 6
			switch phase {
			case "stage":
				want = 11
			case "stage-denied":
				want = 10
			case "stage-lost":
				want = 9
			}
			if observer.count != want {
				t.Fatalf("expected %d checks, got %d", want, observer.count)
			}
		} else if !errors.Is(guardErr, commonapi.ErrConflict) || observer.count != stopAt {
			t.Fatal("closed lease did not stop child")
		}
	}
	probe("claim", 0)
	if stage != "" {
		migration, err := os.ReadFile("../migrations/000008_index_delivery.sql")
		must(t, err)
		must(t, db.Exec(string(migration)).Error)
		reservation, err = a.ReserveDocument(ctx, db, item)
		must(t, err)
		stopAt := 0
		if stage == "stage-expired" {
			stopAt = 10 // first lease check after the external write
		}
		probe(stage, stopAt)
		var state, code string
		var open, hidden, received bool
		must(t, db.Raw(`SELECT state,COALESCE(failure_code,''),writer_open,parts IS NULL,
            task_uid=0 AND enqueued_at='2027-01-01T00:00:00.123456789Z'
            FROM pdf_generation JOIN knowledge_index_delivery USING(generation)
            WHERE generation=? AND operation='write'`, reservation.Generation()).Row().Scan(&state, &code, &open, &hidden, &received))
		if !open || !hidden || !received {
			t.Fatal("missing writer fence or receipt, or premature delivery")
		}
		if stage == "stage" {
			if state != "building" || code != "" {
				t.Fatal("unexpected publication")
			}
			must(t, reservation.Check(ctx, db))
		} else if state != "failed" || code != "index_write_unknown" {
			t.Fatal("unconfirmed cleanup did not retain the barrier")
		}
		return
	}
	if body, err := a.DocumentInput(ctx, db, item-1); !errors.Is(err, ErrScope) || body != nil {
		t.Fatal("wrong item handed off")
	}
	stale := *a
	stale.Lease.Token = uuid.NewString()
	if body, err := stale.DocumentInput(ctx, db, item); err == nil || body != nil {
		t.Fatal("invalid lease handed off")
	}
	for _, bad := range [][]byte{[]byte("short"), bytes.Repeat([]byte{'x'}, 65)} {
		var replies bytes.Buffer
		if err := a.GuardDocument(ctx, db, item, bytes.NewReader(bad), &replies); err == nil || bytes.Count(replies.Bytes(), []byte("\n")) != 1 {
			t.Fatal("malformed request received approval")
		}
	}
	probe("prepare", 0)
	must(t, db.Exec("UPDATE knowledge_batch SET item_states='{}' WHERE batch=?", id).Error)
	if body, err := a.DocumentInput(ctx, db, item); !errors.Is(err, ErrScope) || body != nil {
		t.Fatal("missing item state")
	}
	must(t, db.Exec("UPDATE knowledge_batch SET item_states=jsonb_build_object(?::text,'building') WHERE batch=?", key, id).Error)
	must(t, db.Exec(`INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,state,profile)
        VALUES(7,1,4,?,?,?,'active','test')`, item, uuid.NewString(), digest).Error)
	if body, err := a.DocumentInput(ctx, db, item); !errors.Is(err, ErrScope) || body != nil {
		t.Fatal("document linked online after claim")
	}
	must(t, db.Exec("UPDATE pdf_generation SET state='retired' WHERE item=?", item).Error)
	if body, err := a.DocumentInput(ctx, db, item); !errors.Is(err, ErrScope) || body != nil {
		t.Fatal("retired document with unsettled write")
	}
	must(t, db.Exec("UPDATE pdf_generation SET writer_open=false WHERE item=?", item).Error)
	_, err = a.DocumentInput(ctx, db, item)
	must(t, err)
	must(t, db.Exec("UPDATE library_member SET role='viewer'").Error)
	if body, err := a.DocumentInput(ctx, db, item); !errors.Is(err, ErrScope) || body != nil {
		t.Fatal("revoked editor")
	}
	must(t, db.Exec("UPDATE library_member SET role='editor'").Error)
	must(t, db.Exec("UPDATE knowledge_batch SET cancel_requested=true WHERE batch=?", id).Error)
	if body, err := a.DocumentInput(ctx, db, item); err == nil || body != nil {
		t.Fatal("canceled batch")
	}
	must(t, db.Exec("UPDATE knowledge_batch SET cancel_requested=false WHERE batch=?", id).Error)
	probe("stop-after-read", 2)
}
