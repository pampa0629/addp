package executor

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"testing"
	"time"

	"github.com/google/uuid"
)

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
	probe := func(phase string, input []byte) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "venv/bin/python", "-m", "tests.batch_document_probe", schema, id, phase)
		cmd.Dir = ".."
		cmd.Stdin = bytes.NewReader(input)
		// Do not include the payload or child exception in test failures.
		if err := cmd.Run(); err != nil {
			t.Fatalf("Python %s probe: %v", phase, err)
		}
	}
	probe("claim", nil)
	if body, err := a.DocumentInput(ctx, db, item-1); !errors.Is(err, ErrScope) || body != nil {
		t.Fatal("wrong item handed off")
	}
	stale := *a
	stale.Lease.Token = uuid.NewString()
	if body, err := stale.DocumentInput(ctx, db, item); err == nil || body != nil {
		t.Fatal("invalid lease handed off")
	}
	body, err := a.DocumentInput(ctx, db, item)
	must(t, err)
	probe("prepare", body)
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
}
