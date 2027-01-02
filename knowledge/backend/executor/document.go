package executor

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/addp/common/execution"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// documentInput is private to the executor and the Knowledge parser. The
// lease token must only cross a private pipe, never an API, argv or logs.
type documentInput struct {
	PublishProtected *bool                     `json:"publish_protected,omitempty"`
	Execution        string                    `json:"execution_id"`
	Attempt          int                       `json:"attempt"`
	Token            string                    `json:"lease_token"`
	Tenant           int                       `json:"tenant_id"`
	Membership       int64                     `json:"membership_id"`
	Authorization    int64                     `json:"authorization_id"`
	ExpiresAt        time.Time                 `json:"expires_at"`
	Digest           string                    `json:"config_digest"`
	Item             int64                     `json:"item_id"`
	Generation       string                    `json:"generation,omitempty"`
	Config           *execution.KnowledgeBatch `json:"config"`
}

// DocumentInput uses the persisted configuration of a live attempt. A
// successful return never replaces System's per-operation authorization.
func (a Attempt) DocumentInput(ctx context.Context, db *gorm.DB, item int64) ([]byte, error) {
	return a.documentInput(ctx, db, item, uuid.Nil, nil)
}

func (a Attempt) documentInput(ctx context.Context, db *gorm.DB, item int64, reserved uuid.UUID, publication *publicationSession) ([]byte, error) {
	input, err := a.documentScope(ctx, db, item, reserved)
	if err != nil {
		return nil, err
	}
	if publication != nil {
		input.PublishProtected = &publication.protected
	}
	return json.Marshal(input)
}

func (a Attempt) documentScope(ctx context.Context, db *gorm.DB, item int64, reserved uuid.UUID) (*documentInput, error) {
	var input documentInput
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		config, entry, err := a.lockDocument(ctx, tx, item)
		if err != nil {
			return err
		}
		if err := a.checkGeneration(tx, entry, reserved); err != nil {
			return err
		}
		p := a.Grant.Pending
		input = documentInput{Execution: p.ID, Attempt: a.Lease.Attempt, Token: a.Lease.Token,
			Tenant: p.Actor.Tenant, Membership: p.Actor.Membership, Authorization: a.Grant.AuthorizationID,
			ExpiresAt: a.Grant.ExpiresAt.UTC(), Digest: p.Digest, Item: item, Config: config}
		if reserved != uuid.Nil {
			input.Generation = reserved.String()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &input, nil
}

// GuardDocument serves a single private, paired pipe for one document. The
// caller owns both ends and must close them on return or cancellation. EOF
// ends the conversation, never confirming publication or successful parsing.
func (a Attempt) GuardDocument(ctx context.Context, db *gorm.DB, item int64, requests io.Reader, replies io.Writer) error {
	return a.guardDocument(ctx, db, item, uuid.Nil, requests, replies, nil, 0)
}

func (a Attempt) guardDocument(ctx context.Context, db *gorm.DB, item int64, reserved uuid.UUID, requests io.Reader, replies io.Writer, publication *publicationSession, ttl time.Duration) error {
	raw, err := a.documentInput(ctx, db, item, reserved, publication)
	if err != nil {
		return err
	}
	if _, err := replies.Write(append(raw, '\n')); err != nil {
		return err
	}
	// Bind each request to this exact handoff without echoing the lease.
	expected := fmt.Sprintf("%x\n", sha256.Sum256(raw))
	if publication != nil {
		// The trusted child signals '+' only after the System read, digest
		// and protection checks. Ordinary checks never extend a lease.
		err := a.Renew(ctx, db, ttl, func(ctx context.Context, _ Attempt) error {
			return a.serveChecks(ctx, db, item, reserved, requests, replies, expected, '+')
		})
		if err != nil {
			return err
		}
		if _, err := io.WriteString(replies, "true\n"); err != nil {
			return err
		}
		if err := a.serveChecks(ctx, db, item, reserved, requests, replies, expected, ':'); err != nil {
			return err
		}
		return publication.receive(ctx, db, requests, replies)
	}
	return a.serveChecks(ctx, db, item, reserved, requests, replies, expected, 0)
}

func (a Attempt) serveChecks(ctx context.Context, db *gorm.DB, item int64, reserved uuid.UUID, requests io.Reader, replies io.Writer, expected string, end byte) error {
	var request [sha256.Size*2 + 1]byte
	for {
		if _, err := io.ReadFull(requests, request[:]); err != nil {
			if err == io.EOF && end == 0 {
				return nil
			}
			return err
		}
		if end != 0 && string(request[:64]) == expected[:64] && request[64] == end {
			return nil
		}
		if string(request[:]) != expected {
			return ErrScope
		}
		if _, err := a.documentScope(ctx, db, item, reserved); err != nil {
			return err
		}
		if _, err := io.WriteString(replies, "true\n"); err != nil {
			return err
		}
	}
}
