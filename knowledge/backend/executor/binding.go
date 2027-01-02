// Package executor owns bounded batch admission and local publication.
// Runner drives one execution via private per-document children. It does
// not schedule work or handle user login credentials.
package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const module = execution.AudienceKnowledge

func executions(tx *gorm.DB) *gorm.DB { return execution.ForOwner(tx, module) }

// Actor comes exclusively from the authenticated online request.
type Actor struct {
	Tenant                         int
	Principal, Membership, Version int64
}

// Pending is a reference to immutable owner facts, never a bearer credential.
type Pending struct {
	Actor             Actor
	ID, Batch, Digest string
	Library           int64
}

// Grant is supplied by the verified System response, not a browser request.
type Grant struct {
	Pending         Pending
	AuthorizationID int64
	ExpiresAt       time.Time
}

var ErrScope = errors.New("knowledge batch or execution is no longer eligible")

func (p Pending) identity() execution.PendingIdentity {
	return execution.PendingIdentity{ExecutionID: p.ID, TenantID: p.Actor.Tenant,
		Module: module, Source: module, TaskType: execution.TaskTypeKnowledgeBatchIndex}
}

// describe validates identities on every reload, including actual actor lineage
// and the raw scope approved by System. Never rebuild scope from a live catalog.
func describe(job *execution.TaskExecution) (Pending, *execution.KnowledgeBatch, error) {
	if job.Module != module || job.Source != module || job.TaskType != execution.TaskTypeKnowledgeBatchIndex ||
		job.TriggerType != execution.TriggerTypeManual || job.ParentExecutionID != nil ||
		job.ExecutionBoundary != execution.ExecutionBoundaryBounded || job.MaxAttempts != 1 ||
		job.TenantID <= 0 || job.SourceTaskID == nil {
		return Pending{}, nil, ErrScope
	}
	origin := execution.TaskExecution{TenantID: job.TenantID}
	if err := execution.CopyActorOrigin(&origin, job); err != nil {
		return Pending{}, nil, err
	}
	raw, err := json.Marshal(job.ExecutionConfig)
	if err != nil {
		return Pending{}, nil, ErrScope
	}
	config, digest, err := execution.ParseKnowledgeBatch(raw)
	if err != nil || config.BatchID != *job.SourceTaskID {
		return Pending{}, nil, ErrScope
	}
	actor := Actor{job.TenantID, *origin.ActorPrincipalID, *origin.ActorTenantMembershipID, *origin.IssuedAuthorizationVersion}
	return Pending{actor, job.ExecutionID, config.BatchID, digest, config.LibraryID}, config, nil
}

// Prepare runs after online source confirmation. Concurrent identical
// confirmations return the same pending execution; they never reset a run.
func Prepare(ctx context.Context, db *gorm.DB, tenant int, raw []byte) (Pending, error) {
	config, _, err := execution.ParseKnowledgeBatch(raw)
	if err != nil {
		return Pending{}, err
	}
	job := execution.TaskExecution{
		ExecutionID: uuid.NewString(), TenantID: tenant, Module: module, Source: module,
		TaskType: execution.TaskTypeKnowledgeBatchIndex, SourceTaskID: &config.BatchID,
		TriggerType: execution.TriggerTypeManual, MaxAttempts: 1,
		ExecutionBoundary: execution.ExecutionBoundaryBounded, Status: execution.ExecutionStatusPending,
		Metadata: models.JSONMap{reservationKey: map[string]bool{}},
		ExecutionConfig: models.JSONMap{"version": config.Version, "batch_id": config.BatchID,
			"library_id": config.LibraryID, "entries": config.Entries},
	}
	if err := execution.ApplyUserOrigin(ctx, &job); err != nil {
		return Pending{}, err
	}
	p, _, err := describe(&job)
	if err != nil {
		return Pending{}, err
	}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockReady(tx, p, config); err != nil {
			return err
		}
		// The batch row serializes creation. Do not take an execution lock
		// after it: binding, claim and cancellation lock execution first.
		var prior []execution.TaskExecution
		if err := executions(tx).Where("tenant_id=? AND module=? AND source=? AND task_type=? AND source_task_id=?",
			tenant, module, module, job.TaskType, p.Batch).Limit(2).Find(&prior).Error; err != nil {
			return err
		}
		if len(prior) == 0 {
			return execution.CreateOwnerPending(ctx, tx, module, &job)
		}
		if len(prior) != 1 || prior[0].Status != execution.ExecutionStatusPending || prior[0].Attempt != 0 ||
			prior[0].ExecutionAuthorizationID != nil || prior[0].AuthorizationExpiresAt != nil {
			return ErrScope
		}
		saved, _, err := describe(&prior[0])
		p.ID = prior[0].ExecutionID
		if err != nil || saved != p {
			return ErrScope
		}
		return nil
	})
	if err != nil {
		return Pending{}, err
	}
	return p, nil
}

func lockedPending(tx *gorm.DB, id execution.PendingIdentity) (*execution.TaskExecution, error) {
	var job execution.TaskExecution
	err := executions(tx).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("execution_id=? AND tenant_id=? AND module=? AND source=? AND task_type=? AND status=? AND attempt=0",
			id.ExecutionID, id.TenantID, module, module, execution.TaskTypeKnowledgeBatchIndex, execution.ExecutionStatusPending).
		First(&job).Error
	return &job, err
}

// Bind runs after issuance, outside the System request. Recheck the same
// authenticated origin and immutable scope before opening the claim gate.
func Bind(ctx context.Context, db *gorm.DB, grant Grant, directories [][]int64) error {
	p := grant.Pending
	origin := execution.TaskExecution{TenantID: p.Actor.Tenant}
	if err := execution.ApplyUserOrigin(ctx, &origin); err != nil {
		return err
	}
	if *origin.ActorPrincipalID != p.Actor.Principal || *origin.ActorTenantMembershipID != p.Actor.Membership ||
		*origin.IssuedAuthorizationVersion != p.Actor.Version {
		return ErrScope
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		job, err := lockedPending(tx, p.identity())
		if err != nil {
			return err
		}
		saved, config, err := describe(job)
		if err != nil || saved != p {
			return ErrScope
		}
		if err := lockReady(tx, p, config); err != nil {
			return err
		}
		if err := lockDirectories(tx, p, config.Entries, directories); err != nil {
			return err
		}
		return execution.AttachPendingAuthorization(ctx, executions(tx), p.identity(), execution.PendingAuthorization{
			ID: grant.AuthorizationID, ExpiresAt: grant.ExpiresAt, ActorPrincipalID: p.Actor.Principal,
			ActorTenantMembershipID: p.Actor.Membership, IssuedAuthorizationVersion: p.Actor.Version,
		})
	})
}

// Only the Knowledge private schema is on search_path. Public execution
// records are always addressed by Common using the restricted relation.
func lockEditor(tx *gorm.DB, p Pending) error {
	var allowed bool
	err := tx.Raw(`SELECT (l.owner_membership=? OR EXISTS (
        SELECT 1 FROM library_member m WHERE m.tenant=l.tenant AND m.library=l.id
          AND m.membership=? AND m.role='editor' FOR SHARE))
        FROM library l WHERE l.tenant=? AND l.id=? FOR SHARE`,
		p.Actor.Membership, p.Actor.Membership, p.Actor.Tenant, p.Library).Row().Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrScope
	}
	return nil
}

func lockReady(tx *gorm.DB, p Pending, config *execution.KnowledgeBatch) error {
	var plan, states []byte
	err := tx.Raw(`SELECT plan,item_states FROM knowledge_batch
        WHERE tenant=? AND library=? AND batch=? AND state='planned'
        AND NOT cancel_requested AND NOT unknown_remote_writes FOR UPDATE`,
		p.Actor.Tenant, p.Library, p.Batch).Row().Scan(&plan, &states)
	if err != nil {
		return err
	}
	if err := matchPlan(p, config, plan, states, "pending"); err != nil {
		return err
	}
	if err := lockEditor(tx, p); err != nil {
		return err
	}
	entries, err := json.Marshal(config.Entries)
	if err != nil {
		return err
	}
	var existing bool
	err = tx.Raw(`SELECT EXISTS (SELECT 1 FROM pdf_generation g
        JOIN jsonb_to_recordset(?::jsonb) d(engine_id bigint,item_id bigint)
          ON g.engine=d.engine_id AND g.item=d.item_id
        WHERE g.tenant=? AND g.library=? AND g.state IN ('building','active'))`,
		string(entries), p.Actor.Tenant, p.Library).Row().Scan(&existing)
	if err != nil {
		return err
	}
	if existing {
		return ErrScope
	}
	return nil
}

// Require the exact frozen plan and all item keys, including on completion.
func planProgress(p Pending, config *execution.KnowledgeBatch, plan, states []byte) (map[string]string, error) {
	var saved struct {
		Tenant  int
		Library int64
		Entries []struct {
			Item   int64
			Path   string `json:"relative_path"`
			Digest string `json:"source_digest"`
			Key    string `json:"idempotency_key"`
		}
	}
	var progress map[string]string
	if json.Unmarshal(plan, &saved) != nil || json.Unmarshal(states, &progress) != nil ||
		saved.Tenant != p.Actor.Tenant || saved.Library != p.Library ||
		len(saved.Entries) != len(config.Entries) || len(progress) != len(config.Entries) {
		return nil, ErrScope
	}
	for i, doc := range config.Entries {
		entry := saved.Entries[i]
		if entry.Item != doc.ItemID || entry.Path != doc.RelativePath || entry.Digest != doc.SourceDigest ||
			entry.Key != fmt.Sprintf("%d:%s", doc.ItemID, doc.SourceDigest) {
			return nil, ErrScope
		}
		if progress[entry.Key] == "" {
			return nil, ErrScope
		}
	}
	return progress, nil
}

func matchPlan(p Pending, config *execution.KnowledgeBatch, plan, states []byte, required string, prior ...string) error {
	progress, err := planProgress(p, config, plan, states)
	if err != nil {
		return err
	}
	found := false
	for _, state := range progress {
		if state == required {
			found = true
		} else if !slices.Contains(prior, state) {
			return ErrScope
		}
	}
	if !found {
		return ErrScope
	}
	return nil
}

// Compare the confirmed IDs against the frozen paths in the same transaction
// as binding or publishing. Lock each shared parent only once across the batch.
func lockDirectories(tx *gorm.DB, p Pending, entries []execution.KnowledgeDocument, chains [][]int64) error {
	if len(chains) != len(entries) {
		return ErrScope
	}
	type directory struct {
		ID     int64  `json:"id"`
		Parent int64  `json:"parent"`
		Name   string `json:"name"`
	}
	seen := make(map[int64]directory)
	var expected []directory
	for i, entry := range entries {
		parts := strings.Split(entry.RelativePath, "/")
		if len(chains[i]) != len(parts)-1 {
			return ErrScope
		}
		var parent int64
		for j, id := range chains[i] {
			d := directory{id, parent, parts[j]}
			prior, ok := seen[id]
			if id <= 0 || (ok && prior != d) {
				return ErrScope
			}
			if !ok {
				expected = append(expected, d)
				seen[id] = d
			}
			parent = id
		}
	}
	if len(expected) == 0 {
		return nil
	}
	raw, err := json.Marshal(expected)
	if err != nil {
		return err
	}
	// Duplicate roots are possible because their parent is NULL. Match by
	// name and parent, then require exactly one row with the original ID.
	var valid bool
	err = tx.Raw(`SELECT count(*)=? AND bool_and(matched) FROM (
        SELECT d.id=e.id AS matched FROM library_directory d
        JOIN jsonb_to_recordset(?::jsonb) e(id bigint,parent bigint,name text)
          ON d.name=e.name AND coalesce(d.parent,0)=e.parent
        WHERE d.tenant=? AND d.library=? ORDER BY d.id FOR SHARE OF d
    ) locked`, len(expected), string(raw), p.Actor.Tenant, p.Library).Row().Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return ErrScope
	}
	return nil
}
