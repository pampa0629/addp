package engineaccess

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/models"
)

// AuthorizeIcebergRead verifies the originating owner proof and the exact Meta binding.
// The caller receives only the time limit; connection material is opened in System.
func (s *Service) AuthorizeIcebergRead(ctx context.Context, tenantID int64, owner, runtime string, req client.IcebergReadIntent) (time.Time, error) {
	if owner == "addp-develop" {
		if req.UserCredential != "" || req.Develop == nil || req.Develop.ExecutionID != req.ExecutionID || req.Develop.NotebookSessionID != "" {
			return time.Time{}, commonapi.ErrForbidden
		}
		proof := *req.Develop
		source := strconv.FormatUint(uint64(req.Target.EngineID), 10)
		if proof.SourceVersions[source] != strconv.FormatInt(req.EngineVersion, 10) || (runtime == "addp-duckdb") != (proof.EngineID == "") {
			return time.Time{}, commonapi.ErrForbidden
		}
		observation, err := s.checkDevelopQueryRead(ctx, tenantID, proof, &req)
		if err != nil {
			return time.Time{}, err
		}
		return observation.ExpiresAt, nil
	}
	if req.Aggregate != nil || owner != "addp-manager" || runtime != "addp-duckdb" || req.UserCredential == "" || req.Develop != nil {
		return time.Time{}, commonapi.ErrForbidden
	}
	var deadline time.Time
	resolve := func(auth *iam.AuthContextService) (*authorization.AuthContext, error) {
		user, err := auth.ResolveUserAccessToken(ctx, req.UserCredential)
		if err == nil {
			deadline = user.Token.ExpiresAt
		}
		return user, err
	}
	qualify := func(current authorization.AuthContext) error {
		return qualifyOrdinarySourceUser(current, ManagerPreviewReadPermission)
	}
	currentTenant, err := s.repository.resolveSourceCredentialTenant(ctx, resolve, qualify)
	if err != nil {
		return time.Time{}, err
	}
	if currentTenant != tenantID {
		return time.Time{}, commonapi.ErrForbidden
	}
	targets := []plugin.EngineCatalogPath{req.Target}
	bindings, err := s.icebergReadBindings(ctx, tenantID, targets, req)
	if err != nil {
		return time.Time{}, err
	}
	var table *models.Engine
	observation, err := s.repository.observePreparedSourceRules(ctx, authorization.SourceAccessRead, targets, bindings, []sourceRuleTarget{{Binding: bindings[0], Action: authorization.SourceAccessRead}}, tenantID, resolve, qualify, &sourceReadEngineVersion{ID: req.Target.EngineID, Version: req.EngineVersion, captureTable: func(row *models.Engine) { table = row }})
	if err != nil {
		return time.Time{}, err
	}
	if !observation.Covered || table == nil || table.EngineType != "iceberg_rest" {
		return time.Time{}, commonapi.ErrForbidden
	}
	if observation.ExpiresAt != nil && observation.ExpiresAt.Before(deadline) {
		deadline = *observation.ExpiresAt
	}
	if expiry := req.Protection.ExpiresAt; expiry != nil && expiry.Before(deadline) {
		deadline = *expiry
	}
	return deadline, nil
}

// The authenticated owner holds its Security read barrier until delivery.
// Resolve the exact grant and the ordered schema from a single Meta observation.
// Check selected identities against the complete source, never against output aliases.
func (s *Service) icebergReadBindings(ctx context.Context, tenantID int64, paths []plugin.EngineCatalogPath, req client.IcebergReadIntent) ([]authorizationfacts.Binding, error) {
	if len(paths) != 1 || !reflect.DeepEqual(paths[0], req.Target) || !authorizationfacts.IsIcebergTarget(req.Target) {
		return nil, ErrAuthorizationBoundaryChanged
	}
	fp, err := authorizationfacts.PrimaryCandidateFingerprint(req.Target)
	if err != nil || req.Protection.ItemFingerprint != fp {
		return nil, ErrAuthorizationBoundaryChanged
	}
	if s == nil || s.authorizationFacts == nil || tenantID <= 0 {
		return nil, ErrAuthorizationFactsUnavailable
	}
	facts, err := s.readAuthorizationFact(ctx, uint(tenantID), fp)
	if errors.Is(err, commonapi.ErrNotFound) {
		return nil, ErrAuthorizationBoundaryChanged
	}
	if err != nil {
		return nil, err
	}
	binding, err := facts.ProvePrimaryTarget(req.Target)
	if err != nil || binding.TableUUID != req.TableUUID || facts.IcebergFieldDigest == "" || facts.IcebergFieldDigest != datatype.IcebergFieldDigest(req.TableUUID, req.SourceSchema()) {
		return nil, ErrAuthorizationBoundaryChanged
	}
	if !validIcebergProtection(req, time.Now()) {
		return nil, commonapi.ErrForbidden
	}
	return []authorizationfacts.Binding{binding}, nil
}

// Recompute Security's snapshot from the Meta-verified source identities.
// An active projection is admissible only for Manager's protected preview.
// Plaintext exceptions and masking remain local to that owner.
func validIcebergProtection(req client.IcebergReadIntent, now time.Time) bool {
	p := req.Protection
	switch p.State {
	case client.IcebergUnmanaged:
		return p.SourceSnapshotHash == "" && p.ExpiresAt == nil
	case dataprotection.ProjectionStateActive:
		if req.Develop != nil || p.SourceSnapshotHash == "" || (p.ExpiresAt != nil && !now.Before(*p.ExpiresAt)) {
			return false
		}
		fields := make([]datatype.FieldInfo, len(req.FieldSelection))
		for i, f := range req.FieldSelection {
			fields[i] = datatype.FieldInfo{Name: f.Name, Type: f.Type, Nullable: f.Nullable, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: f.TableUUID, FieldID: f.FieldID}}
		}
		hash, err := dataprotection.TableSchemaSnapshotHash(fields)
		return err == nil && hash == p.SourceSnapshotHash
	}
	return false
}
