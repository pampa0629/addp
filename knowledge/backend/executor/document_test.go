package executor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
		guardErr := a.GuardDocument(childCtx, db, item, observer, input)
		input.Close()
		must(t, cmd.Wait())
		if stopAt == 0 {
			must(t, guardErr)
			if observer.count != 6 {
				t.Fatalf("expected 6 checks, got %d", observer.count)
			}
		} else if !errors.Is(guardErr, commonapi.ErrConflict) || observer.count != stopAt {
			t.Fatal("closed lease did not stop child")
		}
	}
	probe("claim", 0)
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
