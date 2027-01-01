package iam

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	"github.com/google/uuid"
)

type KnowledgeScope struct {
	ConfigDigest string                   `json:"config_digest"`
	Batch        execution.KnowledgeBatch `json:"knowledge_batch"`
	Versions     map[uint]int64           `json:"engine_versions"`
}

func (k *KnowledgeScope) clone() *KnowledgeScope {
	if k == nil {
		return nil
	}
	out := *k
	out.Batch.Entries = slices.Clone(k.Batch.Entries)
	out.Versions = maps.Clone(k.Versions)
	return &out
}

func (k *KnowledgeScope) validate() error {
	raw, err := json.Marshal(k.Batch)
	if err != nil {
		return err
	}
	b, digest, err := execution.ParseKnowledgeBatch(raw)
	if err != nil || digest != k.ConfigDigest {
		return ErrExecutionAuthorizationUnavailable
	}
	ids := map[uint]bool{}
	for _, d := range b.Entries {
		if k.Versions[d.EngineID] <= 0 {
			return ErrExecutionAuthorizationUnavailable
		}
		ids[d.EngineID] = true
	}
	if len(ids) != len(k.Versions) {
		return ErrExecutionAuthorizationUnavailable
	}
	return nil
}

func (k *KnowledgeScope) accesses() []ExecutionAuthorizationEngineAccess {
	var out []ExecutionAuthorizationEngineAccess
	for _, id := range slices.Sorted(maps.Keys(k.Versions)) {
		out = append(out, ExecutionAuthorizationEngineAccess{EngineID: int64(id), Effects: []string{"read"}})
	}
	return out
}

func (s *SourceReadScope) Knowledge() *KnowledgeScope {
	if s == nil || s.file != nil || s.profile != nil || s.fileGDB != nil || s.object != nil {
		return nil
	}
	return s.knowledge.clone()
}

func (k *KnowledgeScope) targets() ([]plugin.EngineCatalogPath, error) {
	out := make([]plugin.EngineCatalogPath, 0, len(k.Batch.Entries))
	for _, entry := range k.Batch.Entries {
		p, err := entry.Target()
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// Engine versions are never supplied by a client. Re-derive them from the
// original tenant both before resolving Meta facts and under the final locks.
func (r *Repository) currentSourceScope(ctx context.Context, auth *ExecutionAuthorization, p managerSourcePurpose, raw json.RawMessage) (*SourceReadScope, error) {
	if p != knowledgeBatchIndex {
		return p.scope(raw)
	}
	batch, digest, err := execution.ParseKnowledgeBatch(raw)
	if err != nil {
		return nil, ErrExecutionAuthorizationUnavailable
	}
	ids := map[uint]int64{}
	for _, entry := range batch.Entries {
		ids[entry.EngineID] = 0
	}
	var rows []struct {
		ID      uint
		Version int64
	}
	result := r.db.WithContext(ctx).Table("system.engines").Select("id, version").Where("tenant_id=? AND id IN ? AND deleted_at IS NULL AND lifecycle_state='active'", auth.TenantID, slices.Sorted(maps.Keys(ids))).Find(&rows)
	if result.Error != nil {
		return nil, wrapRepositoryError(result.Error)
	}
	if len(rows) != len(ids) {
		return nil, ErrExecutionAuthorizationUnavailable
	}
	for _, e := range rows {
		ids[e.ID] = e.Version
	}
	k := &KnowledgeScope{ConfigDigest: digest, Batch: *batch, Versions: ids}
	return &SourceReadScope{knowledge: k}, k.validate()
}

type KnowledgeAuthorizationService struct {
	repository *Repository
	prepare    func(context.Context, *ExecutionAuthorization, int64, bool) (ExecutionSourceReadVerifier, error)
}

func NewKnowledgeAuthorizationService(r *Repository, prepare func(context.Context, *ExecutionAuthorization, int64, bool) (ExecutionSourceReadVerifier, error)) *KnowledgeAuthorizationService {
	return &KnowledgeAuthorizationService{r, prepare}
}

func (s *KnowledgeAuthorizationService) kernel(itemID int64, open bool) *managerSourceAuthorizationService {
	return newManagerSourceAuthorizationService(s.repository, func(ctx context.Context, a *ExecutionAuthorization) (ExecutionSourceReadVerifier, error) {
		return s.prepare(ctx, a, itemID, open)
	}, knowledgeBatchIndex)
}

type IssueKnowledgeInput issueManagerSourceInput
type KnowledgeIssued struct {
	ID           int64     `json:"id,string" swaggertype:"string"`
	TenantID     int64     `json:"tenant_id,string" swaggertype:"string"`
	Audience     string    `json:"audience"`
	ExecutionID  string    `json:"execution_id"`
	ConfigDigest string    `json:"config_digest"`
	ExpiresAt    time.Time `json:"expires_at"`
}

func (s *KnowledgeAuthorizationService) Issue(ctx context.Context, in IssueKnowledgeInput) (*KnowledgeIssued, error) {
	row, err := s.kernel(0, false).issue(ctx, issueManagerSourceInput(in))
	if err != nil {
		return nil, err
	}
	return &KnowledgeIssued{ID: row.ID, TenantID: row.TenantID, Audience: execution.AudienceKnowledge, ExecutionID: row.ExecutionID.String(), ConfigDigest: row.SourceReadScope.knowledge.ConfigDigest, ExpiresAt: row.ExpiresAt}, nil
}

// Phase distinguishes a permission check from opening or releasing a document.
type KnowledgeAccess struct {
	Phase              string
	AuthorizationID    int64
	ExecutionID        uuid.UUID
	Attempt            int
	LeaseToken         uuid.UUID
	BatchID            string
	LibraryID          int64
	ItemID             int64
	SourceDigest       string
	ServicePrincipalID int64
	ServiceClientID    string
	TenantID           int64
	Audit              AuditMetadata
}

func (s *KnowledgeAuthorizationService) Authorize(ctx context.Context, in KnowledgeAccess) (*ExecutionSourceReadObservation, error) {
	if (in.Phase != "check" && in.Phase != "open" && in.Phase != "verify" && in.Phase != "deliver") || in.ServiceClientID != "addp-knowledge" || in.Attempt != 1 || in.ItemID <= 0 {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	row, err := s.repository.GetExecutionAuthorization(ctx, in.AuthorizationID)
	if err != nil || row.TenantID != in.TenantID || row.ExecutionID != in.ExecutionID || row.Audience != execution.AudienceKnowledge {
		return nil, ErrExecutionAuthorizationUnavailable
	}
	k := row.SourceReadScope.Knowledge()
	if k == nil || k.Batch.BatchID != in.BatchID || k.Batch.LibraryID != in.LibraryID {
		return nil, ErrExecutionAuthorizationPermissionDenied
	}
	for _, entry := range k.Batch.Entries {
		if entry.ItemID != in.ItemID || entry.SourceDigest != in.SourceDigest {
			continue
		}
		return s.kernel(in.ItemID, in.Phase == "open").authorize(ctx, authorizeManagerSourceInput{AuthorizationID: in.AuthorizationID, ExecutionID: in.ExecutionID, Attempt: in.Attempt, LeaseToken: in.LeaseToken, SourceReadScope: *row.SourceReadScope, ServicePrincipalID: in.ServicePrincipalID, ServiceClientID: in.ServiceClientID, TenantID: in.TenantID, Audit: in.Audit, KnowledgeItemID: in.ItemID, KnowledgePhase: in.Phase})
	}
	return nil, ErrExecutionAuthorizationPermissionDenied
}

func validKnowledgeAccesses(s *SourceReadScope, accesses []ExecutionAuthorizationEngineAccess) bool {
	k := s.Knowledge()
	return k != nil && k.validate() == nil && reflect.DeepEqual(k.accesses(), accesses)
}

func sourceAuditScope(scope *SourceReadScope, itemID int64, phase string) any {
	if k := scope.knowledge; k != nil {
		return map[string]any{"config_digest": k.ConfigDigest, "batch_id": k.Batch.BatchID, "library_id": k.Batch.LibraryID, "item_id": itemID, "phase": phase}
	}
	return scope
}
