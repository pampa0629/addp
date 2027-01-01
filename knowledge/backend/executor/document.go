package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/addp/common/execution"
	"gorm.io/gorm"
)

// documentInput is private to the executor and the Knowledge parser. The
// lease token must only cross a private pipe, never an API, argv or logs.
type documentInput struct {
	Execution     string                    `json:"execution_id"`
	Attempt       int                       `json:"attempt"`
	Token         string                    `json:"lease_token"`
	Tenant        int                       `json:"tenant_id"`
	Membership    int64                     `json:"membership_id"`
	Authorization int64                     `json:"authorization_id"`
	ExpiresAt     time.Time                 `json:"expires_at"`
	Digest        string                    `json:"config_digest"`
	Item          int64                     `json:"item_id"`
	Config        *execution.KnowledgeBatch `json:"config"`
}

// DocumentInput uses the persisted configuration of a live attempt. A
// successful return never replaces System's per-operation authorization.
func (a Attempt) DocumentInput(ctx context.Context, db *gorm.DB, item int64) ([]byte, error) {
	var input documentInput
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		config, err := a.lockRunning(ctx, tx)
		if err != nil {
			return err
		}
		p := a.Grant.Pending
		for _, entry := range config.Entries {
			if entry.ItemID != item {
				continue
			}
			key := fmt.Sprintf("%d:%s", item, entry.SourceDigest)
			var ok bool
			if err := tx.Raw(`SELECT ((item_states->>?)='building') IS TRUE AND NOT EXISTS (
				SELECT FROM pdf_generation g WHERE g.tenant=b.tenant AND g.library=b.library
				AND g.engine=? AND g.item=? AND g.state IN ('building','active'))
				FROM knowledge_batch b WHERE tenant=? AND library=? AND batch=?`,
				key, entry.EngineID, item, p.Actor.Tenant, p.Library, p.Batch).Row().Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return ErrScope
			}
			input = documentInput{Execution: p.ID, Attempt: a.Lease.Attempt, Token: a.Lease.Token,
				Tenant: p.Actor.Tenant, Membership: p.Actor.Membership, Authorization: a.Grant.AuthorizationID,
				ExpiresAt: a.Grant.ExpiresAt.UTC(), Digest: p.Digest, Item: item, Config: config}
			return nil
		}
		return ErrScope
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(input)
}
