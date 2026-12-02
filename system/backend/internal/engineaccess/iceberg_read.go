package engineaccess

import (
	"context"
	"strconv"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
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
		observation, err := s.checkDevelopQueryRead(ctx, tenantID, proof, req.Target, req.TableUUID)
		if err != nil {
			return time.Time{}, err
		}
		return observation.ExpiresAt, nil
	}
	if owner != "addp-manager" || runtime != "addp-duckdb" || req.UserCredential == "" || req.Develop != nil {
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
	bindings, err := s.resolveReadBindings(ctx, tenantID, targets)
	if err != nil {
		return time.Time{}, err
	}
	if len(bindings) != 1 || bindings[0].TableUUID != req.TableUUID || !authorizationfacts.IsIcebergTarget(bindings[0].NativeTarget) {
		return time.Time{}, ErrAuthorizationBoundaryChanged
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
	return deadline, nil
}
