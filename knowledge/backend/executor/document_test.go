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
	finished    bool
}

func (r *checkObserver) Read(buf []byte) (int, error) {
	n, err := r.Reader.Read(buf)
	if !r.finished && bytes.IndexByte(buf[:n], ':') >= 0 {
		r.finished = true // The length-prefixed payload can contain newline bytes.
	}
	if !r.finished && bytes.IndexByte(buf[:n], '\n') >= 0 {
		r.count++
		if e := r.beforeCheck(r.count); e != nil {
			return 0, e
		}
	}
	return n, err
}

type dropAck struct{ io.Writer }

func (w dropAck) Write(b []byte) (int, error) {
	if string(b) == "published\n" {
		return 0, io.ErrClosedPipe
	}
	return w.Writer.Write(b)
}

// Exercise the Python BatchStore transitions against the same
// private schema. The Go lease is only sent through the child's stdin.
func TestDocumentHandoff(t *testing.T) {
	runHandoff(t, "")
}

func TestReservedHandoff(t *testing.T) {
	for _, phase := range []string{"stage", "stage-denied", "stage-lost", "stage-expired", "stage-publish", "stage-ack-lost", "stage-no-directory"} {
		t.Run(phase, func(t *testing.T) { runHandoff(t, phase) })
	}
}

func runHandoff(t *testing.T, stage string) {
	publishing := stage == "stage-publish" || stage == "stage-ack-lost" || stage == "stage-no-directory"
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
		if phase == "claim" || phase == "recover" || phase == "settle-recovered" {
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
		} else if phase == "stage-ack-lost" {
			guardErr = reservation.PublishDocument(childCtx, db, false, time.Minute, observer, dropAck{input})
		} else if publishing {
			guardErr = reservation.PublishDocument(childCtx, db, false, time.Minute, observer, input)
		} else {
			guardErr = reservation.GuardDocument(childCtx, db, observer, input)
		}
		input.Close()
		must(t, cmd.Wait())
		if phase == "stage-no-directory" {
			if !errors.Is(guardErr, io.EOF) || observer.count != 1 {
				t.Fatal("read continued after missing directory")
			}
			return
		}
		if phase == "stage-ack-lost" {
			if !errors.Is(guardErr, ErrPublicationAckLost) || observer.count != 12 {
				t.Fatal("lost acknowledgement confused with failed commit")
			}
			return
		}
		if stopAt == 0 {
			must(t, guardErr)
			want := 6
			switch phase {
			case "stage-publish":
				want = 12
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
		if publishing && stage != "stage-no-directory" {
			must(t, db.Exec("INSERT INTO library_directory(tenant,library,name) VALUES(7,1,'资料')").Error)
		}
		probe(stage, stopAt)
		if stage == "stage-no-directory" {
			var untouched bool
			must(t, db.Raw("SELECT NOT EXISTS (SELECT FROM knowledge_index_delivery)").Row().Scan(&untouched))
			if !untouched || reservation.Check(ctx, db) != nil {
				t.Fatal("unexpected side effect for missing directory")
			}
			must(t, reservation.Interrupt(ctx, db))
			expectInterrupted(t, db, "failed", "failed", "failed", "publication_failed", false, false)
			must(t, a.CloseSettled(ctx, db))
			return
		}
		var state, code string
		var open, hidden, received bool
		must(t, db.Raw(`SELECT state,COALESCE(failure_code,''),writer_open,parts IS NULL,
            task_uid=0 AND enqueued_at='2027-01-01T00:00:00.123456789Z'
            FROM pdf_generation JOIN knowledge_index_delivery USING(generation)
            WHERE generation=? AND operation='write'`, reservation.Generation()).Row().Scan(&state, &code, &open, &hidden, &received))
		if publishing {
			if open || hidden || !received || state != "active" || code != "" {
				t.Fatal("publication incomplete")
			}
			var linked int
			must(t, db.Raw(`SELECT count(*) FROM pdf_generation g JOIN library_document_directory d USING(tenant,library,engine,item)
                WHERE g.generation=? AND d.directory=1 AND g.parts->0->>'text'='synthetic text'`, reservation.Generation()).Row().Scan(&linked))
			if linked != 1 || reservation.Check(ctx, db) == nil {
				t.Fatal("incorrect binding or reusable reservation")
			}
			must(t, a.CloseSettled(ctx, db))
			return
		}
		if !open || !hidden || !received {
			t.Fatal("missing writer fence or receipt, or premature delivery")
		}
		if stage == "stage" {
			if state != "building" || code != "" {
				t.Fatal("unexpected publication")
			}
			must(t, reservation.Check(ctx, db))
			// The parser returned after writing, but the parent died before
			// publication. Recovery gets no in-memory reservation or grant.
			expireJob(t, db, *a)
			expired, err := RecoverNextExpired(ctx, db, 7)
			must(t, err)
			if expired != a.Lease.ExecutionID {
				t.Fatal("did not recover the expired attempt")
			}
			expectInterrupted(t, db, "running", "building", "failed", "index_write_unknown", true, true)
			if !errors.Is(ReconcileExpired(ctx, db, 7, expired, nil), ErrScope) {
				t.Fatal("unverified external write was released")
			}
			// A different attempt for the same item also needs cleanup.
			// Its task must not even be polled while recovering this one.
			other := uuid.New()
			must(t, db.Exec(`INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,state,profile,failure_code)
				VALUES(7,1,4,?,?,?,'failed','','index_write_unknown')`, item, other, digest).Error)
			must(t, db.Exec(`INSERT INTO knowledge_index_delivery SELECT ?,'write',endpoint_hash,9,enqueued_at
				FROM knowledge_index_delivery WHERE generation=? AND operation='write'`, other, reservation.Generation()).Error)
			cleanup := func(ctx context.Context, target CleanupTarget) error {
				childCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				data, err := json.Marshal(target)
				must(t, err)
				cmd := exec.CommandContext(childCtx, "venv/bin/python", "-m", "tests.batch_document_probe", schema, id, "expired-cleanup")
				cmd.Dir, cmd.Stdin = "..", bytes.NewReader(data)
				return cmd.Run()
			}
			must(t, ReconcileExpired(ctx, db, 7, expired, cleanup))
			var untouched bool
			must(t, db.Raw(`SELECT writer_open AND failure_code='index_write_unknown'
				AND NOT EXISTS(SELECT FROM knowledge_index_delivery WHERE generation=? AND operation='cleanup')
				FROM pdf_generation WHERE generation=?`, other, other).Row().Scan(&untouched))
			if !untouched {
				t.Fatal("recovery affected another version")
			}
			expectInterrupted(t, db, "failed", "failed", "failed", "index_write_reconciled", false, false)
			expectExpired(t, db, *a)
		} else if state != "failed" || code != "index_write_unknown" {
			t.Fatal("unconfirmed cleanup did not retain the barrier")
		}
		if stage == "stage-lost" {
			must(t, reservation.Interrupt(ctx, db))
			expectInterrupted(t, db, "running", "building", "failed", "index_write_unknown", true, true)
			probe("recover", 0)
			must(t, reservation.Interrupt(ctx, db))
			expectInterrupted(t, db, "running", "failed", "failed", "index_write_reconciled", false, true)
			probe("settle-recovered", 0)
			must(t, a.CloseSettled(ctx, db))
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

// No ordinary check, early publication, or duplicate read confirmation can
// be used to renew a lease. The authenticated read boundary can renew once.
func TestReadConfirmationRenewal(t *testing.T) {
	db, s, _ := publicationFixture(t, 30*time.Second)
	ctx := t.Context()
	lease := s.attempt.Lease
	body, err := s.attempt.documentInput(ctx, db, s.item, s.generation, &s)
	must(t, err)
	prefix := fmt.Sprintf("%x", sha256.Sum256(body))
	expiry := func() time.Time {
		var deadline time.Time
		must(t, db.Raw("SELECT lease_expires_at FROM common.task_executions WHERE execution_id=?", lease.ExecutionID).Row().Scan(&deadline))
		return deadline
	}
	original := expiry()
	for _, frame := range []string{prefix + "\n", prefix + ":", string(bytes.Repeat([]byte{'x'}, 64)) + "+"} {
		if s.PublishDocument(ctx, db, true, time.Minute, bytes.NewBufferString(frame), io.Discard) == nil || !expiry().Equal(original) {
			t.Fatal("lease extended without read confirmation")
		}
	}
	var reply bytes.Buffer
	frames := bytes.NewBufferString(prefix + "+" + prefix + "+")
	err = s.PublishDocument(ctx, db, true, time.Minute, frames, &reply)
	if !errors.Is(err, ErrScope) || !expiry().After(original) || bytes.Count(reply.Bytes(), []byte("true\n")) != 1 {
		t.Fatal("expected one renewal with duplicate rejected")
	}
	assertUnpublished(t, db)
}
