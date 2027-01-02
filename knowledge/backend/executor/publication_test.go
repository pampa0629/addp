package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/addp/common/models"
	"gorm.io/gorm"
)

func publicationFixture(t *testing.T, ttl time.Duration) (*gorm.DB, publicationSession, publication) {
	t.Helper()
	db := postgresDB(t)
	for _, name := range []string{"000003_security_protection_projection", "000008_index_delivery"} {
		raw, err := os.ReadFile("../migrations/" + name + ".sql")
		must(t, err)
		must(t, db.Exec(string(raw)).Error)
	}
	must(t, db.Exec("INSERT INTO library_directory(tenant,library,name) VALUES(7,1,'资料')").Error)
	a := startDocument(t, db, ttl, time.Minute)
	r, err := a.ReserveDocument(t.Context(), db, 910)
	must(t, err)
	uid := int64(0)
	digest := strings.Repeat("a", 64)
	binding := &protectionBinding{Fingerprint: models.GenerateItemFingerprint(4, "docs/a.txt"), Snapshot: "sha256:" + strings.Repeat("b", 64),
		Parser: "knowledge-text-parser/v1", Profile: "weknora-canonical-text/v1", Projection: "projection", Revision: "00000000000000000001"}
	frame := publication{UID: &uid, Endpoint: strings.Repeat("e", 64), Enqueued: "2027-01-02T01:02:03.000000001Z",
		Directory: []int64{1}, Prior: map[string]string{"910:" + digest: "building"}, State: "succeeded", Binding: binding,
		Parts: json.RawMessage(fmt.Sprintf(`[{"text":"protected","location":{"type":"text","line_start":1,"line_end":1,"source_hash":"%s"}}]`, digest))}
	must(t, db.Exec("INSERT INTO knowledge_index_delivery VALUES(?,'write',?,?,?)", r.Generation(), frame.Endpoint, uid, frame.Enqueued).Error)
	must(t, db.Exec(`INSERT INTO knowledge_protection_projection
        VALUES(7,?,?,?,'active',?,'{}',clock_timestamp()+interval '1 hour')`,
		binding.Fingerprint, binding.Projection, binding.Revision, binding.Snapshot).Error)
	return db, publicationSession{*r, true}, frame
}

func assertUnpublished(t *testing.T, db *gorm.DB) {
	t.Helper()
	var clean bool
	must(t, db.Raw(`SELECT EXISTS (SELECT 1 FROM knowledge_batch WHERE state='running'
        AND item_states->>(plan->'entries'->0->>'idempotency_key')='building')
        AND EXISTS (SELECT 1 FROM pdf_generation WHERE state='building' AND writer_open AND parts IS NULL)
        AND NOT EXISTS (SELECT FROM knowledge_generation_protection)
        AND NOT EXISTS (SELECT FROM library_document_directory)`).Row().Scan(&clean))
	if !clean {
		t.Fatal("publication escaped rollback")
	}
}

func TestAtomicPublication(t *testing.T) {
	db, s, m := publicationFixture(t, time.Minute)
	ctx := t.Context()
	for _, tc := range []struct{ name, change string }{
		{"canceled", "UPDATE knowledge_batch SET cancel_requested=true"},
		{"unresolved", "UPDATE knowledge_batch SET unknown_remote_writes=true"},
		{"demoted", "UPDATE library_member SET role='viewer'"},
		{"plan", "UPDATE knowledge_batch SET plan=jsonb_set(plan,'{entries,0,relative_path}',to_jsonb('new.txt'::text))"},
		{"wrong receipt", "UPDATE knowledge_index_delivery SET task_uid=1"},
		{"wrong endpoint", "UPDATE knowledge_index_delivery SET endpoint_hash=repeat('c',64)"},
		{"different enqueue time", "UPDATE knowledge_index_delivery SET enqueued_at='2027-01-02T01:02:03.000000002Z'"},
		{"ambiguous root", "INSERT INTO library_directory(tenant,library,name) VALUES(7,1,'资料')"},
		{"directory replaced", "UPDATE library_directory SET name='旧资料'"},
		{"protection released", "UPDATE knowledge_protection_projection SET state='released'"},
		{"protection changed", "UPDATE knowledge_protection_projection SET source_snapshot_hash='other'"},
		{"protection expired", "UPDATE knowledge_protection_projection SET expires_at=clock_timestamp()"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := db.Begin()
			defer tx.Rollback()
			must(t, tx.Exec(tc.change).Error)
			if tc.name == "directory replaced" {
				must(t, tx.Exec("INSERT INTO library_directory(tenant,library,name) VALUES(7,1,'资料')").Error)
			}
			if s.commit(ctx, tx, m) == nil {
				t.Fatal("invalid publication accepted")
			}
			assertUnpublished(t, tx)
		})
	}
	for _, modify := range []func(*publication){
		func(f *publication) { f.Binding = nil },
		func(f *publication) { f.UID = nil },
		func(f *publication) { f.Directory = nil },
		func(f *publication) { f.State = "running" },
		func(f *publication) {
			f.Prior = map[string]string{"910:" + strings.Repeat("a", 64): "building", "extra": "skipped"}
		},
		func(f *publication) {
			f.Parts = json.RawMessage(`[{"text":"invalid","location":{"type":"text","source_hash":"other"}}]`)
		},
	} {
		invalid := m
		modify(&invalid)
		if s.commit(ctx, db, invalid) == nil {
			t.Fatal("accepted substituted evidence")
		}
		assertUnpublished(t, db)
	}
	var reply bytes.Buffer
	if s.PublishDocument(ctx, db, true, time.Minute, bytes.NewReader(nil), &reply) == nil {
		t.Fatal("EOF accepted as publication")
	}
	assertUnpublished(t, db)
	must(t, s.commit(ctx, db, m))
	var complete bool
	must(t, db.Raw(`SELECT EXISTS (SELECT 1 FROM pdf_generation g JOIN knowledge_generation_protection b USING(generation)
        JOIN library_document_directory d USING(tenant,library,engine,item)
        WHERE g.generation=? AND g.state='active' AND NOT g.writer_open AND g.parts->0->>'text'='protected'
        AND b.text_snapshot_hash=? AND d.directory=1)
        AND EXISTS (SELECT FROM knowledge_batch WHERE state='succeeded'
        AND item_states->>(plan->'entries'->0->>'idempotency_key')='succeeded')`,
		s.Generation(), m.Binding.Snapshot).Row().Scan(&complete))
	if !complete || s.commit(ctx, db, m) == nil {
		t.Fatal("incomplete or replayable publication")
	}
}

func TestPublicationLeaseExpiresAtProjectionLock(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	db, s, m := publicationFixture(t, 3*time.Second)
	var until time.Time
	must(t, db.Raw("SELECT lease_expires_at FROM common.task_executions WHERE execution_id=?", s.attempt.Lease.ExecutionID).Row().Scan(&until))
	tx := db.WithContext(ctx).Begin()
	defer tx.Rollback()
	var pid int
	must(t, tx.Raw("SELECT pg_backend_pid() FROM knowledge_protection_projection FOR UPDATE").Row().Scan(&pid))
	done := make(chan error, 1)
	go func() { done <- s.commit(ctx, db, m) }()
	waitForBlock(t, tx, pid, done)
	assertUnpublished(t, tx)
	must(t, tx.Exec("SELECT pg_sleep_until(?)", until).Error)
	must(t, tx.Rollback().Error)
	if <-done == nil {
		t.Fatal("expired lease committed after projection wait")
	}
	assertUnpublished(t, db)
}
