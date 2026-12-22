package engineaccess

import (
	"context"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/system/internal/iam"
)

const ManagerSearchPermission = "manager.search.execute"

func qualifyManagerSearchRead(current shared.AuthContext) error {
	if current.Token.Type != "delegated_access_token" {
		return qualifyOrdinarySourceUser(current, ManagerSearchPermission)
	}
	if current.Principal.Type != "user" || current.Context.Type != "tenant" ||
		!shared.HasContextPermissions(current, ManagerSearchPermission) ||
		len(current.Client.Audiences) != 1 || current.Client.Audiences[0] != "manager" ||
		current.Client.ScopeMode != "restricted" || len(current.Client.Scopes) != 1 || current.Client.Scopes[0] != "data.search" ||
		current.Delegation == nil || current.Client.ClientID == nil || current.Delegation.DelegatedByClientID != *current.Client.ClientID ||
		current.Delegation.AgentRunID == "" || current.Delegation.ToolCallID == "" {
		return commonapi.ErrForbidden
	}
	return nil
}

func (s *Service) checkManagerSearchTargets(ctx context.Context, credential string, tenant int64, request shared.SourceMetadataCheckRequest) (*shared.SourceSearchCheck, error) {
	result, err := s.checkSourceVisibilityTargets(ctx, credential, tenant, request, qualifyManagerSearchRead, true)
	if err != nil {
		return nil, err
	}
	return &shared.SourceSearchCheck{ObservedAt: result.ObservedAt, Targets: result.Targets}, nil
}

// Both fixed operations observe metadata/content rules in the same final
// snapshot. Only their required function and delegated scope differ.
func (s *Service) checkSourceVisibilityTargets(ctx context.Context, credential string, tenant int64, request shared.SourceMetadataCheckRequest, qualify func(shared.AuthContext) error, forSearch bool) (*shared.SourceObjectPreviewCheck, error) {
	if s == nil || s.repository == nil || s.repository.db == nil {
		return nil, errSourceReadRules
	}
	timing := managerSearchTiming(ctx)
	if timing != nil {
		timing.candidates = len(request.Targets)
	}
	resolve := func(auth *iam.AuthContextService) (*shared.AuthContext, error) {
		return resolveSearchCredential(ctx, auth, credential)
	}
	started := time.Now()
	if len(request.Targets) == 0 {
		currentTenant, err := s.repository.resolveSourceCredentialTenant(ctx, resolve, qualify)
		if err != nil {
			return nil, err
		}
		if currentTenant != tenant {
			return nil, commonapi.ErrForbidden
		}
		now, err := s.repository.wallClock(ctx)
		return &shared.SourceObjectPreviewCheck{ObservedAt: now, Targets: []shared.SourceVisibilityTargetCheck{}}, err
	}
	started = time.Now()
	var operationIDs []string
	if forSearch {
		operationIDs = make([]string, len(request.Targets))
	}
	formats := make(map[string]string)
	wholeReadHashes := make(map[string]string)
	singleReads := make(map[string]authorizationfacts.Binding)
	bindings, err := s.resolveMetadataBindingsWithIndexVersion(ctx, tenant, request.Targets, operationIDs, formats, wholeReadHashes, singleReads)
	if timing != nil {
		timing.metadataBinding = time.Since(started)
	}
	preview := metadataTiming(ctx)
	if preview != nil {
		preview.binding = time.Since(started)
	}
	if err != nil {
		return nil, err
	}
	started = time.Now()
	result := &shared.SourceObjectPreviewCheck{Targets: make([]shared.SourceVisibilityTargetCheck, len(bindings))}
	var paths []plugin.EngineCatalogPath
	var rules []sourceRuleTarget
	metadataPositions := make([]int, len(bindings))
	contentPositions := make([]int, len(bindings))
	for i, binding := range bindings {
		path := request.Targets[i]
		result.Targets[i].Target = path
		metadataPositions[i], contentPositions[i] = -1, -1
		if binding.ItemFingerprint == "" {
			continue
		}
		metadataPositions[i] = len(rules)
		paths = append(paths, path)
		rules = append(rules, sourceRuleTarget{Binding: binding, Action: shared.SourceAccessMetadataRead, WholeReadHash: wholeReadHashes[binding.ItemFingerprint]})
		if single, ok := singleReads[binding.ItemFingerprint]; ok {
			binding = single
		} else if binding.MetadataTarget != nil {
			continue
		}
		if binding.Scope != nil {
			if timing != nil {
				timing.wholeCandidates++
			}
			engine, err := s.repository.metadataBindingEngine(ctx, tenant, int64(path.EngineID))
			if err != nil {
				return nil, err
			}
			if engine.EngineType != "nfs" {
				continue
			}
		}
		contentPositions[i] = len(rules)
		paths = append(paths, path)
		rules = append(rules, sourceRuleTarget{Binding: binding, Action: shared.SourceAccessRead, NativeObjectFormat: formats[binding.ItemFingerprint]})
	}
	if preview != nil {
		preview.activeAuth = &preview.final
		observedAt := time.Now()
		defer func() { preview.observation = time.Since(observedAt) }()
	}
	if len(rules) == 0 {
		if timing != nil {
			timing.rulePreparation = time.Since(started)
		}
		started = time.Now()
		currentTenant, err := s.repository.resolveSourceCredentialTenant(ctx, resolve, qualify)
		if timing != nil {
			timing.observedCredential = time.Since(started)
		}
		if err != nil || tenant != currentTenant {
			if err == nil {
				err = commonapi.ErrForbidden
			}
			return nil, err
		}
		result.ObservedAt, err = s.repository.wallClock(ctx)
		if timing != nil {
			timing.ruleObservation = time.Since(started)
		}
		return result, err
	}
	if timing != nil {
		timing.rulePreparation = time.Since(started)
		timing.ruleItems = len(rules)
	}
	started = time.Now()
	observation, err := s.repository.observePreparedSourceRules(ctx, shared.SourceAccessMetadataRead, paths, nil, rules, tenant, resolve, qualify, nil)
	if timing != nil {
		timing.ruleObservation = time.Since(started)
	}
	if err != nil {
		return nil, err
	}
	result.ObservedAt = observation.ObservedAt
	for i := range result.Targets {
		metadata, content := metadataPositions[i], contentPositions[i]
		result.Targets[i].Visible = metadata >= 0 && observation.Targets[metadata].Covered
		result.Targets[i].ContentReadable = result.Targets[i].Visible && content >= 0 && observation.Targets[content].Covered
		if result.Targets[i].Visible {
			result.Targets[i].ItemFingerprint = bindings[i].ItemFingerprint
			if forSearch {
				result.Targets[i].AfterDeleteOperationID = operationIDs[i]
			}
		}
	}
	return result, nil
}

// CheckManagerObjectPreview is a fixed visibility observation, not source read
// authorization and not a Meta query or search capability.
func (s *Service) CheckManagerObjectPreview(ctx context.Context, credential string, request shared.SourceMetadataCheckRequest) (*shared.SourceObjectPreviewCheck, error) {
	if !request.ValidObjectPreview() {
		return nil, commonapi.ErrBadRequest
	}
	if s == nil || s.repository == nil || s.repository.db == nil {
		return nil, errSourceReadRules
	}
	resolve := func(auth *iam.AuthContextService) (*shared.AuthContext, error) {
		return resolveSearchCredential(ctx, auth, credential)
	}
	preview := metadataTiming(ctx)
	if preview != nil {
		preview.activeAuth = &preview.preMeta
	}
	tenant, err := s.repository.resolveSourceCredentialTenant(ctx, resolve, qualifyManagerPreviewRead)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	err = s.repository.checkSourceAccessAction(ctx, tenant, int64(request.Targets[0].EngineID), shared.SourceAccessMetadataRead)
	if preview != nil {
		preview.actionCheck = time.Since(started)
	}
	if err != nil {
		return nil, err
	}
	return s.checkSourceVisibilityTargets(ctx, credential, tenant, request, qualifyManagerPreviewRead, false)
}
