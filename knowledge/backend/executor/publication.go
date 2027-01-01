package executor

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/addp/common/execution"
	"gorm.io/gorm"
)

// ErrPublicationAckLost means that the local commit succeeded. The caller
// must not retry the write or abandon the generation when the child exits.
var ErrPublicationAckLost = errors.New("document committed but acknowledgement lost")

// PublishDocument pairs with one trusted Knowledge child, never with a client.
// protected must come from deployment configuration, not from the child frame.
// Only the final frame after System verify can request a commit. Neither EOF
// nor a successful intermediate lease check can activate an index.
func (r ReservedDocument) PublishDocument(ctx context.Context, db *gorm.DB, protected bool, requests io.Reader, replies io.Writer) error {
	return r.attempt.guardDocument(ctx, db, r.item, r.generation, requests, replies, &publicationSession{r, protected})
}

type publicationSession struct {
	ReservedDocument
	protected bool
}

type protectionBinding struct {
	Fingerprint string `json:"fingerprint"`
	Snapshot    string `json:"text_snapshot_hash"`
	Parser      string `json:"parser_version"`
	Profile     string `json:"normalization_profile"`
	Projection  string `json:"projection_id"`
	Revision    string `json:"protection_revision"`
}

type publication struct {
	Endpoint  string             `json:"endpoint_hash"`
	UID       *int64             `json:"task_uid"`
	Enqueued  string             `json:"enqueued_at"`
	Directory []int64            `json:"directory"`
	Parts     json.RawMessage    `json:"parts"`
	Binding   *protectionBinding `json:"protection"`
	Prior     map[string]string  `json:"prior"`
	State     string             `json:"state"`
}

// A single length-delimited result on the private check pipe. Read it before
// taking locks. The frame can contain protected text, never include it in errors.
func (s publicationSession) receive(ctx context.Context, db *gorm.DB, in io.Reader, out io.Writer) error {
	var size uint32
	if binary.Read(in, binary.BigEndian, &size) != nil || size == 0 || size > 16<<20 {
		return ErrScope
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(in, raw); err != nil || !utf8.Valid(raw) || !json.Valid(raw) {
		return ErrScope
	}
	var m publication
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&m) != nil {
		return ErrScope
	}
	if err := s.commit(ctx, db, m); err != nil {
		return err
	}
	const ack = "published\n"
	if n, err := io.WriteString(out, ack); err != nil || n != len(ack) {
		return ErrPublicationAckLost
	}
	return nil
}

func (s publicationSession) commit(ctx context.Context, db *gorm.DB, m publication) error {
	a := s.attempt
	p := a.Grant.Pending
	if s.protected != (m.Binding != nil) || m.UID == nil || *m.UID < 0 || m.Enqueued == "" || len(m.Endpoint) != 64 {
		return ErrScope
	}
	var parts []struct {
		Text     string
		Location struct {
			Type   string
			Digest string `json:"source_hash"`
		}
	}
	if json.Unmarshal(m.Parts, &parts) != nil || len(parts) == 0 {
		return ErrScope
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		_, entry, err := a.lockDocument(ctx, tx, s.item)
		if err != nil {
			return err
		}
		for _, part := range parts {
			if strings.TrimSpace(part.Text) == "" || part.Location.Type != entry.Format || part.Location.Digest != entry.SourceDigest {
				return ErrScope
			}
		}
		if err := a.checkGeneration(tx, entry, s.generation); err != nil {
			return err
		}
		var ok bool
		if err := tx.Raw(`SELECT true FROM knowledge_index_delivery WHERE generation=? AND operation='write'
            AND endpoint_hash=? AND task_uid=? AND enqueued_at=? FOR SHARE`, s.generation, m.Endpoint, *m.UID, m.Enqueued).Row().Scan(&ok); err != nil {
			return err
		}
		if err := bindDirectory(tx, p, entry, m.Directory); err != nil {
			return err
		}
		// Avoid logging the body through GORM's SQL error logger.
		result, err := tx.Statement.ConnPool.ExecContext(ctx, `UPDATE pdf_generation SET state='active',
            writer_open=false,parts=$1::jsonb WHERE generation=$2 AND state='building' AND writer_open`, string(m.Parts), s.generation)
		if err != nil {
			return ErrScope
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return ErrScope
		}
		if err := m.advanceBatch(tx, p, fmt.Sprintf("%d:%s", s.item, entry.SourceDigest)); err != nil {
			return err
		}
		if b := m.Binding; b != nil {
			if b.Fingerprint != entry.Fingerprint || b.Parser == "" || b.Profile == "" || b.Projection == "" || b.Revision == "" || b.Snapshot == "" {
				return ErrScope
			}
			if err := tx.Exec(`INSERT INTO knowledge_generation_protection
                (generation,text_snapshot_hash,parser_version,normalization_profile,projection_id,protection_revision)
                VALUES(?,?,?,?,?,?)`, s.generation, b.Snapshot, b.Parser, b.Profile, b.Projection, b.Revision).Error; err != nil {
				return err
			}
			if err := tx.Raw(`SELECT true FROM knowledge_protection_projection WHERE tenant=? AND fingerprint=?
                AND projection_id=? AND revision=? AND source_snapshot_hash=? AND state='active' FOR SHARE`,
				p.Actor.Tenant, b.Fingerprint, b.Projection, b.Revision, b.Snapshot).Row().Scan(&ok); err != nil {
				return err
			}
		}
		if err := execution.UpdateWithLease(ctx, tx, a.Lease, nil); err != nil {
			return err
		}
		// Evaluate all expirations by database time after *all* lock waits.
		valid := execution.WithActiveLease(tx, a.Lease).Where("authorization_expires_at > clock_timestamp()")
		if b := m.Binding; b != nil {
			valid = valid.Where(`EXISTS (SELECT 1 FROM knowledge_protection_projection WHERE tenant=? AND fingerprint=?
                AND (expires_at IS NULL OR expires_at > clock_timestamp()))`, p.Actor.Tenant, b.Fingerprint)
		}
		var n int64
		if err := valid.Count(&n).Error; err != nil {
			return err
		}
		if n != 1 {
			return ErrScope
		}
		return nil
	})
}

func (m publication) advanceBatch(tx *gorm.DB, p Pending, key string) error {
	if m.Prior[key] != "building" {
		return ErrScope
	}
	prior, err := json.Marshal(m.Prior)
	if err != nil {
		return ErrScope
	}
	if err := validateSuccess(m.Prior, key, m.State); err != nil {
		return err
	}
	// The child computes the aggregate with complete_item. Do not overwrite
	// other items if a different child has progressed in the meantime.
	change := tx.Exec(`UPDATE knowledge_batch SET state=?, item_states=item_states||jsonb_build_object(?::text,'succeeded'),
            updated_at=clock_timestamp() WHERE tenant=? AND library=? AND batch=? AND item_states=?::jsonb
            AND state='running' AND NOT cancel_requested AND NOT unknown_remote_writes`,
		m.State, key, p.Actor.Tenant, p.Library, p.Batch, string(prior))
	if change.Error != nil {
		return change.Error
	}
	if change.RowsAffected != 1 {
		return ErrScope
	}
	return nil
}

func validateSuccess(prior map[string]string, key, state string) error {
	expected := "succeeded"
	for k, v := range prior {
		if k == key {
			continue
		}
		switch v {
		case "pending", "building":
			expected = "running"
		case "failed":
			if expected != "running" {
				expected = "partial_failed"
			}
		case "skipped", "succeeded":
		default:
			return ErrScope
		}
	}
	if state != expected {
		return ErrScope
	}
	return nil
}

// Lock and compare each original directory, including its parent. Never bind
// by name alone, create a missing directory or replace an existing binding.
func bindDirectory(tx *gorm.DB, p Pending, entry *execution.KnowledgeDocument, ids []int64) error {
	path := strings.Split(entry.RelativePath, "/")
	if len(ids) != len(path)-1 {
		return ErrScope
	}
	var exists bool
	if err := tx.Raw(`SELECT EXISTS (SELECT 1 FROM library_document_directory
       WHERE tenant=? AND library=? AND engine=? AND item=?)`, p.Actor.Tenant, p.Library, entry.EngineID, entry.ItemID).Row().Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrScope
	}
	if len(ids) == 0 {
		return nil
	}
	var parent *int64
	for i, id := range ids {
		if id <= 0 {
			return ErrScope
		}
		var ok bool
		if err := tx.Raw(`SELECT count(*)=1 AND min(id)=? FROM (
            SELECT id FROM library_directory WHERE tenant=? AND library=?
              AND parent IS NOT DISTINCT FROM ?::bigint AND name=? FOR SHARE
        ) AS candidates`, id, p.Actor.Tenant, p.Library, parent, path[i]).Row().Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrScope
		}
		parent = &ids[i]
	}
	return tx.Exec(`INSERT INTO library_document_directory(tenant,library,engine,item,directory) VALUES(?,?,?,?,?)`,
		p.Actor.Tenant, p.Library, entry.EngineID, entry.ItemID, *parent).Error
}
