package executor

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"gorm.io/gorm"
)

func plannedFixture(t *testing.T, size int) (*gorm.DB, string, []byte, string) {
	t.Helper()
	db := postgresDB(t)
	raw, err := os.ReadFile("../migrations/000008_index_delivery.sql")
	must(t, err)
	must(t, db.Exec(string(raw)).Error)
	id, _ := seed(t, db, 910)
	config, _, _ := manifest(id, 910)
	config.Entries = nil
	var entries []map[string]any
	states := map[string]string{}
	for i := range size {
		item := int64(910 + i)
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("document %d", item))))
		name := fmt.Sprintf("%d.txt", item)
		entry := execution.KnowledgeDocument{EngineID: 4, ItemID: item, RelativePath: "资料/" + name, SourceDigest: digest,
			Format: "text", ItemType: "file", StorageRef: "docs/" + name, Fingerprint: models.GenerateItemFingerprint(4, "docs/"+name)}
		config.Entries = append(config.Entries, entry)
		key := fmt.Sprintf("%d:%s", item, digest)
		entries = append(entries, map[string]any{"item": item, "relative_path": entry.RelativePath, "source_digest": digest, "idempotency_key": key})
		states[key] = "pending"
	}
	body, err := json.Marshal(entries)
	must(t, err)
	progress, err := json.Marshal(states)
	must(t, err)
	must(t, db.Exec("UPDATE knowledge_batch SET plan=jsonb_set(plan,'{entries}',?::jsonb), item_states=?::jsonb WHERE batch=?", string(body), string(progress), id).Error)
	raw, err = json.Marshal(config)
	must(t, err)
	var schema string
	must(t, db.Raw("SELECT current_schema()").Row().Scan(&schema))
	return db, id, raw, schema
}

func runnerFixture(t *testing.T, size int) (*gorm.DB, Pending, string) {
	t.Helper()
	db, _, raw, schema := plannedFixture(t, size)
	ctx := actor(t.Context(), "31")
	p, err := Prepare(ctx, db, 7, raw)
	must(t, err)
	directories := make([][]int64, size)
	for i := range directories {
		directories[i] = []int64{1}
	}
	must(t, Bind(ctx, db, grant(p), directories))
	return db, p, schema
}

func runnerProbe(ctx context.Context, schema, phase string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "venv/bin/python", "-m", "tests.batch_runner_probe", schema, phase)
	cmd.Dir = ".."
	return cmd
}

func TestRunNextBatch(t *testing.T) {
	for _, tc := range []struct {
		phase                       string
		size, calls, active, writes int
		batch, job                  string
		unknown                     bool
	}{
		{"success", 2, 2, 2, 2, "succeeded", execution.ExecutionStatusSuccess, false},
		{"after-commit", 2, 2, 2, 2, "succeeded", execution.ExecutionStatusSuccess, false},
		{"cancel", 2, 1, 0, 0, "canceled", execution.ExecutionStatusCancelled, false},
		{"deny", 1, 1, 0, 0, "failed", execution.ExecutionStatusFailed, false},
		{"deny-first", 2, 1, 0, 0, "running", execution.ExecutionStatusRunning, false},
		{"deny-second", 2, 2, 1, 1, "partial_failed", execution.ExecutionStatusFailed, false},
		{"lost", 2, 1, 0, 1, "running", execution.ExecutionStatusRunning, true},
	} {
		t.Run(tc.phase, func(t *testing.T) {
			db, p, schema := runnerFixture(t, tc.size)
			r := Runner{Worker: "test", LeaseDuration: 20 * time.Second}
			calls := 0
			child := func(ctx context.Context) *exec.Cmd {
				calls++
				return runnerProbe(ctx, schema, tc.phase)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			if id, err := r.runNext(ctx, db, 8, child); err != nil || id != "" || calls != 0 {
				t.Fatal("cross-tenant dispatch")
			}
			id, err := r.runNext(ctx, db, 7, child)
			if id != p.ID || calls != tc.calls || (err == nil) != (tc.job == execution.ExecutionStatusSuccess) {
				t.Fatalf("unexpected dispatch: %d, %v", calls, err)
			}
			var ok bool
			must(t, db.Raw(`SELECT state=? AND unknown_remote_writes=?
				AND (SELECT count(*) FROM pdf_generation WHERE state='active' AND NOT writer_open AND parts IS NOT NULL)=?
				AND (SELECT count(*) FROM library_document_directory)=?
				AND (SELECT count(*) FROM knowledge_index_delivery WHERE operation='write')=?
				FROM knowledge_batch WHERE batch=?`, tc.batch, tc.unknown, tc.active, tc.active, tc.writes, p.Batch).Row().Scan(&ok))
			if !ok {
				t.Fatal("unexpected batch or publication state")
			}
			if tc.phase == "deny-second" {
				must(t, db.Raw(`SELECT count(*)=1 FROM pdf_generation WHERE item=910 AND state='active'
					AND parts->0->>'text'='document 910'`).Row().Scan(&ok))
				if !ok {
					t.Fatal("first document lost after the second was denied")
				}
			}
			var job execution.TaskExecution
			must(t, db.Where("execution_id=?", id).First(&job).Error)
			if job.Status != tc.job || job.Attempt != 1 || (job.LeaseToken != nil) != (tc.job == execution.ExecutionStatusRunning) {
				t.Fatal("unexpected lease outcome", job.Status)
			}
			if tc.phase == "deny-first" {
				lease, err := execution.LeaseFromExecution(job)
				must(t, err)
				expireJob(t, db, Attempt{Lease: lease})
				got, err := RecoverNextExpired(ctx, db, 7)
				must(t, err)
				must(t, db.Raw(`SELECT state='failed' AND NOT unknown_remote_writes
					AND (SELECT count(*) FROM jsonb_each_text(item_states) WHERE value='failed')=2
					FROM knowledge_batch WHERE batch=?`, p.Batch).Row().Scan(&ok))
				if got != id || !ok {
					t.Fatal("unfinished items did not settle on expiry")
				}
			}
			if id, err := r.runNext(ctx, db, 7, child); err != nil || id != "" || calls != tc.calls {
				t.Fatal("replayed execution")
			}
		})
	}
}

func TestRunnerReservationRollback(t *testing.T) {
	db, p, _ := runnerFixture(t, 2)
	ctx := t.Context()
	r := Runner{Worker: "test", LeaseDuration: time.Minute, BackendDir: ".."}
	if _, err := r.RunNext(ctx, db, 7); !errors.Is(err, ErrScope) {
		t.Fatal("accepted relative backend")
	}
	r.BackendDir = t.TempDir()
	if id, err := r.RunNext(ctx, db, 7); err == nil || id != "" {
		t.Fatal("consumed a one-shot execution without a Python interpreter")
	}
	tx := db.Begin()
	if _, err := r.runNext(ctx, tx, 7, nil); !errors.Is(err, ErrScope) {
		t.Fatal("permitted nested transaction")
	}
	must(t, tx.Rollback().Error)
	a, err := ClaimNext(ctx, db, 7, "test", time.Minute)
	must(t, err)
	must(t, db.Exec("UPDATE library_member SET role='viewer'").Error)
	if doc, err := a.advance(ctx, db, true); err == nil || doc != nil {
		t.Fatal("claimed after loss of editor role")
	}
	var ok bool
	must(t, db.Raw(`SELECT NOT EXISTS (SELECT FROM pdf_generation)
		AND (SELECT count(*) FROM jsonb_each_text(item_states) WHERE value='pending')=2
		FROM knowledge_batch WHERE batch=?`, p.Batch).Row().Scan(&ok))
	if !ok {
		t.Fatal("claim survived failed reservation")
	}
}
