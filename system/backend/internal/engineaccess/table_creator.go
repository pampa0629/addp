package engineaccess

import (
	"context"
	"errors"

	shared "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/iam"
	"github.com/google/uuid"
)

const creatorMode = "table_creator"

type createdTableVerifier interface {
	VerifyCreatedTable(context.Context, int64, plugin.EngineCatalogPath, string, string) (int64, string, error)
}

// A successful logical result alone is sufficient only for the existing read flow.
// Never look up a name to backfill missing commit evidence. No IAM locks across IO.
func (s *Service) verifyCreatorTable(ctx context.Context, p *preparedProduction) (string, error) {
	r := p.receipt
	// Only PostgreSQL IAM has the immutable origin relation. Do not send a
	// creator grant to the MySQL procedure or block its existing read flow.
	if s.repository.db.Dialector.Name() != "postgres" || r.Reference.Owner != "transfer" || p.engineType != "postgresql" {
		return "", nil
	}
	if len(r.Objects) != 1 || !r.Objects[0].Created || r.Objects[0].CreatedTableDigest == "" || !validTableWriteGrant(r.Primary, nil, "insert", "user") {
		return "", nil
	}
	v, ok := s.independentTarget.(createdTableVerifier)
	if !ok {
		return "", ErrIndependentGrantSourceUnavailable
	}
	version, digest, err := v.VerifyCreatedTable(ctx, r.TenantID, r.Primary, p.binding.BoundaryHash, r.Objects[0].CreatedTableDigest)
	if errors.Is(err, ErrAuthorizationBoundaryChanged) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if version != p.engineVersion || !authorizationfacts.ValidItemFingerprint(digest) || digest == p.binding.BoundaryHash {
		return "", ErrIndependentGrantSourceUnavailable
	}
	return digest, nil
}

// The creation, actor, result and issuer are immutable on origin. A replay
// resolves the outcome first, so withdrawal is final even after redelivery.
func (r *Repository) issueCreatorGrants(ctx context.Context, actor ProductionRuntimeActor, origin *sourceGrant, boundary string) error {
	grants := make(map[string]string, 6)
	for _, action := range []string{"insert", "update", "delete", "overwrite", "alter_schema", "drop"} {
		g := &sourceGrant{RequestID: uuid.NewSHA1(origin.RequestID, []byte(action)), ApprovalMode: creatorMode, CreatorOriginID: &origin.RequestID,
			TenantID: origin.TenantID, EngineID: origin.EngineID, CatalogPath: origin.CatalogPath, ItemFingerprint: origin.ItemFingerprint, BoundaryHash: boundary,
			RecipientType: "user", RecipientID: origin.RecipientID, Action: action, ExpiryMode: shared.SharingExpiryUntilRevoked,
			OperatorPrincipalID: origin.OperatorPrincipalID, OperatorMembershipID: origin.OperatorMembershipID, OperatorAuthorizationVersion: origin.OperatorAuthorizationVersion}
		if err := r.insertSourceGrant(ctx, g); err != nil {
			return err
		}
		grants[action] = g.RequestID.String()
	}
	p, c := iam.PrincipalTypeServicePrincipal, iam.ContextTypeTenant
	return iam.NewAuditWriter(r.identity()).Write(ctx, iam.AuditEvent{
		Metadata:  iam.AuditMetadata{PrincipalID: &actor.PrincipalID, PrincipalType: &p, TenantID: &actor.TenantID, ContextType: &c},
		EventName: "system.engine_access_grant.table_creator", Result: iam.AuditResultSucceeded, RiskLevel: iam.AuditRiskHigh, ModuleName: "system",
		EntityType: "engine_access_initial_grant", EntityID: origin.RequestID.String(), Details: map[string]any{
			"producer_owner": *origin.ProducerOwner, "execution_id": *origin.ProductionExecutionID, "result_id": *origin.ProductionResultID,
			"engine_id": origin.EngineID, "item_fingerprint": origin.ItemFingerprint, "recipient_id": origin.RecipientID, "grant_requests": grants}})
}
