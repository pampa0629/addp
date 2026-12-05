package engineaccess

import (
	"context"
	"errors"
	"strings"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/iam"
)

const managerContentReadPermission = "manager.content.read"

func qualifyManagerParquetContent(current authorization.AuthContext) error {
	if current.Token.Type != "resource_access_ticket" {
		return qualifyOrdinarySourceUser(current, managerContentReadPermission)
	}
	if current.Principal.Type != "user" || current.Context.Type != "tenant" || current.Delegation != nil ||
		current.Client.ClientID == nil || *current.Client.ClientID != "addp-web" || current.Client.ScopeMode != "restricted" ||
		len(current.Client.Audiences) != 1 || current.Client.Audiences[0] != "manager" ||
		len(current.Client.Scopes) != 1 || current.Client.Scopes[0] != authorization.BrowserResourceAccessScope ||
		!authorization.HasContextPermissions(current, managerContentReadPermission) {
		return commonapi.ErrForbidden
	}
	return nil
}

func (s *Service) CheckManagerParquetRead(ctx context.Context, tenant int64, request client.ManagerParquetReadCheckRequest) (*SourceReadCheck, error) {
	if request.EngineVersion <= 0 {
		return nil, commonapi.ErrBadRequest
	}
	if _, err := plugin.RequireObjectLeafPath(request.Target); err != nil {
		return nil, commonapi.ErrBadRequest
	}
	if s == nil || s.repository == nil || s.repository.db == nil {
		return nil, errSourceReadRules
	}
	resolve := func(service *iam.AuthContextService) (*authorization.AuthContext, error) {
		if strings.HasPrefix(request.UserCredential, "addp_rat_") {
			return service.ResolveResourceAccessTicket(ctx, request.UserCredential)
		}
		return service.ResolveUserAccessToken(ctx, request.UserCredential)
	}
	userTenant, err := s.repository.resolveSourceCredentialTenant(ctx, resolve, qualifyManagerParquetContent)
	if err != nil {
		return nil, err
	}
	if userTenant != tenant {
		return nil, commonapi.ErrForbidden
	}
	targets := []plugin.EngineCatalogPath{request.Target}
	formats := make(map[string]string, 1)
	bindings, err := s.resolveReadBindingFacts(ctx, tenant, targets, formats, false)
	if errors.Is(err, ErrAuthorizationBoundaryChanged) {
		return nil, commonapi.ErrForbidden
	}
	if err != nil {
		return nil, err
	}
	if bindings[0].NativeTarget.EngineID == 0 || formats[bindings[0].ItemFingerprint] != "parquet" {
		return nil, commonapi.ErrForbidden
	}
	result, err := s.repository.observeSourceRules(ctx, request.UserCredential, authorization.SourceAccessRead, targets, bindings, formats, tenant,
		resolve, qualifyManagerParquetContent, &sourceReadEngineVersion{ID: request.Target.EngineID, Version: request.EngineVersion, Type: "minio"})
	if err != nil {
		return nil, err
	}
	if result == nil || result.ObservedAt.IsZero() {
		return nil, errSourceReadRules
	}
	if !result.Covered {
		return nil, commonapi.ErrForbidden
	}
	return &SourceReadCheck{ObservedAt: result.ObservedAt}, nil
}
