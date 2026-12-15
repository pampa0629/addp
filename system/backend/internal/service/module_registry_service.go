package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	commonconfig "github.com/addp/common/config"
	commonconfiguration "github.com/addp/common/configuration"
	"github.com/addp/common/logger"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/taskprovider"
	"github.com/addp/system/internal/kubernetesdiscovery"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
)

var ErrInvalidModuleRegistration = errors.New("invalid module registration")
var ErrModuleDeclarationNotPublished = repository.ErrModuleDeclarationNotPublished
var ErrModuleDefinitionVersionConflict = errors.New("module definition version conflict")
var ErrBootstrapModuleImmutable = errors.New("platform bootstrap module enabled state is immutable")
var ErrInvalidModuleRuntimeInstanceQuery = errors.New("invalid module runtime instance query")

type ModuleRegistryService struct {
	watch             routingWatch
	discoveryBindings map[string]string

	repo                *repository.ModuleRegistryRepository
	leaseDuration       time.Duration
	deploymentDiscovery *DeploymentDiscoveryService
}

// StartKubernetesDiscovery configures every reader before serving requests. Only the
// replica holding the database session lock reads Kubernetes and publishes changes.
func (s *ModuleRegistryService) StartKubernetesDiscovery(ctx context.Context, sources map[string]*kubernetesdiscovery.Source) {
	s.discoveryBindings = make(map[string]string, len(sources))
	for module, source := range sources {
		binding := source.BindingID()
		s.discoveryBindings[module] = binding
		go func() {
			for ctx.Err() == nil {
				err := s.repo.WithDiscoveryWriter(ctx, module, binding, func(publish func([]commonmodels.ModuleRoutingEndpoint) error) error {
					observed, cancel := context.WithCancel(ctx)
					defer cancel()
					var failure error
					source.Run(observed, publish, func(err error) { failure = err; cancel() })
					return failure
				})
				if err != nil && ctx.Err() == nil {
					logger.L().Warn("Kubernetes discovery failed", "module", module, "error", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
			}
		}()
	}
}

func (s *ModuleRegistryService) routingSnapshot(ctx context.Context) (*commonmodels.ModuleRoutingSnapshot, error) {
	return s.repo.RoutingSnapshot(ctx, s.discoveryBindings, "")
}

func (s *ModuleRegistryService) ListModuleEndpoints(ctx context.Context, module string) ([]commonmodels.ModuleRoutingEndpoint, error) {
	if module == "" {
		return nil, ErrInvalidModuleRuntimeInstanceQuery
	}
	snapshot, err := s.repo.RoutingSnapshot(ctx, s.discoveryBindings, module)
	if err != nil {
		return nil, err
	}
	return snapshot.Endpoints, nil
}

const moduleRegistryWatchPollInterval = 250 * time.Millisecond

func NewModuleRegistryService(repo *repository.ModuleRegistryRepository) *ModuleRegistryService {
	return &ModuleRegistryService{repo: repo, leaseDuration: models.ModuleRuntimeLeaseDuration}
}

// ObservabilityIdentities is a read projection; it never renews leases or participates in Ready.
func (s *ModuleRegistryService) ObservabilityIdentities(ctx context.Context) (*commonmodels.ObservabilityIdentitySnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, commonmodels.ObservabilityIdentityTimeout)
	defer cancel()
	expectations, expectationDigest, expectationState := s.readServiceExpectations(ctx)
	result, err := s.repo.ObservabilityIdentities(ctx, expectations)
	if err == nil {
		if expectations == nil {
			state := "unavailable"
			if expectationState == "unconfigured" {
				state = "unconfigured"
			}
			result.ServiceGroups = &commonmodels.ServiceGroupSnapshot{State: state, Reason: expectationState, ObservedAt: result.ObservedAt, Groups: []commonmodels.ServiceGroupObservation{}}
		} else {
			raw, state := s.deploymentDiscovery.readDocument(ctx, "service-expectations.json")
			if state != "" || sha256.Sum256(raw) != expectationDigest {
				result.ServiceGroups = &commonmodels.ServiceGroupSnapshot{State: "unavailable", Reason: "source_changed", ObservedAt: result.ObservedAt, Groups: []commonmodels.ServiceGroupObservation{}}
			}
		}
		s.enrichEngineMetrics(ctx, result)
		s.enrichInfrastructureComponents(ctx, result)
		s.enrichContainerProofs(ctx, result)
		encoded, encodeErr := json.Marshal(result)
		if encodeErr != nil {
			return nil, encodeErr
		}
		if int64(len(encoded)) > commonmodels.ObservabilityIdentityResponseLimit {
			return nil, repository.ErrObservabilityIdentityBudget
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return result, err
}

func (s *ModuleRegistryService) GetDeclaration(name string) (*models.ModuleDefinition, error) {
	return s.repo.GetDeclaration(name)
}
func (s *ModuleRegistryService) PublishDeclaration(name string, version int64, fields models.ModuleDeclarationFields) (*models.ModuleDefinition, error) {
	if name == "" || fields.RoutePrefix == nil || len(*fields.RoutePrefix) > 50 || strings.TrimSpace(*fields.RoutePrefix) != *fields.RoutePrefix ||
		(name == "gateway" && (*fields.RoutePrefix != "" || fields.ConfigurationManagement != nil || fields.TaskProvider != nil)) || (name != "gateway" && !strings.HasPrefix(*fields.RoutePrefix, "/")) {
		return nil, ErrInvalidModuleRegistration
	}
	if err := commonconfiguration.ValidateManagementDeclaration(name, fields.ConfigurationManagement); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidModuleRegistration, err)
	}
	if fields.ConfigurationManagement != nil {
		keys := make(map[string]struct{}, len(fields.ConfigurationManagement.Entries)*2)
		for _, entry := range fields.ConfigurationManagement.Entries {
			keys[entry.ReadPermission] = struct{}{}
			keys[entry.UpdatePermission] = struct{}{}
		}
		permissionKeys := make([]string, 0, len(keys))
		for key := range keys {
			permissionKeys = append(permissionKeys, key)
		}
		owned, err := s.repo.AreActivePermissionsOwnedBy(name, permissionKeys)
		if err != nil {
			return nil, fmt.Errorf("validate configuration management permissions: %w", err)
		}
		if !owned {
			return nil, fmt.Errorf("%w: configuration management permissions must be active and owned by %q", ErrInvalidModuleRegistration, name)
		}
	}
	if err := taskprovider.ValidateDeclaration(fields.TaskProvider); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidModuleRegistration, err)
	}
	definition, err := s.repo.PublishDeclaration(name, version, fields)
	if errors.Is(err, repository.ErrModuleDefinitionVersionConflict) {
		return nil, ErrModuleDefinitionVersionConflict
	}
	return definition, err
}

func (s *ModuleRegistryService) Register(req *models.ModuleRegistrationRequest) error {
	if req != nil && req.NodeID != "" {
		if err := validateNodeID(req.NodeID); err != nil {
			return ErrInvalidModuleRegistration
		}
	}
	if req == nil {
		return fmt.Errorf("%w: request is required", ErrInvalidModuleRegistration)
	}
	if req.ProcessMetrics.Validate() != nil {
		return fmt.Errorf("%w: invalid process metrics declaration", ErrInvalidModuleRegistration)
	}
	req.ModuleName = strings.TrimSpace(req.ModuleName)
	req.InstanceID = strings.TrimSpace(req.InstanceID)
	req.HostNodeName = strings.TrimSpace(req.HostNodeName)
	req.RuntimeHostname = strings.TrimSpace(req.RuntimeHostname)
	addresses, err := commonconfig.NormalizeHostNodeIPs(req.HostNodeIPs)
	if err != nil {
		return fmt.Errorf("%w: invalid host node IP", ErrInvalidModuleRegistration)
	}
	req.HostNodeIPs = addresses
	if utf8.RuneCountInString(req.HostNodeName) > 255 || utf8.RuneCountInString(req.RuntimeHostname) > 255 {
		return fmt.Errorf("%w: node names must not exceed 255 characters", ErrInvalidModuleRegistration)
	}
	req.Role = strings.ToLower(strings.TrimSpace(req.Role))
	req.ModuleURL = strings.TrimRight(strings.TrimSpace(req.ModuleURL), "/")
	req.HealthCheckURL = strings.TrimRight(strings.TrimSpace(req.HealthCheckURL), "/")
	if req.ModuleName == "" || req.InstanceID == "" || req.Role == "" || req.ProcessStartedAt.IsZero() {
		return fmt.Errorf("%w: module_name, instance_id, role and process_started_at are required", ErrInvalidModuleRegistration)
	}
	switch req.Role {
	case models.ModuleRuntimeRoleBackend, models.ModuleRuntimeRoleWorker, models.ModuleRuntimeRoleScheduler, models.ModuleRuntimeRoleIngress:
	default:
		return fmt.Errorf("%w: invalid module runtime role", ErrInvalidModuleRegistration)
	}
	if req.Role == models.ModuleRuntimeRoleIngress {
		if req.ModuleName != "gateway" || req.ModuleURL == "" {
			return fmt.Errorf("%w: ingress must be gateway without a business route or module declarations", ErrInvalidModuleRegistration)
		}
	} else if req.ModuleName == "gateway" {
		return fmt.Errorf("%w: gateway may only register as ingress", ErrInvalidModuleRegistration)
	}
	if req.Role == models.ModuleRuntimeRoleBackend && req.ModuleURL == "" {
		return fmt.Errorf("%w: backend module_url is required", ErrInvalidModuleRegistration)
	}
	if _, err := s.repo.Register(req, s.leaseDuration); err != nil {
		if errors.Is(err, repository.ErrProcessMetricsDeclarationImmutable) {
			return fmt.Errorf("%w: process metrics identity is immutable", ErrInvalidModuleRegistration)
		}
		logger.L().Error("模块运行实例注册失败", "module", req.ModuleName, "instance_id", req.InstanceID, "error", err)
		return err
	}
	logger.L().Info("模块运行实例注册成功", "module", req.ModuleName, "instance_id", req.InstanceID, "role", req.Role)
	return nil
}

func (s *ModuleRegistryService) SendHeartbeat(moduleName, instanceID string) error {
	_, err := s.SendHeartbeatWithResult(moduleName, instanceID)
	return err
}

func (s *ModuleRegistryService) SendHeartbeatWithResult(moduleName, instanceID string) (repository.HeartbeatUpdateResult, error) {
	if strings.TrimSpace(moduleName) == "" || strings.TrimSpace(instanceID) == "" {
		return repository.HeartbeatUpdateResult{}, fmt.Errorf("module_name and instance_id are required")
	}
	result, err := s.repo.UpdateHeartbeatWithResult(moduleName, instanceID, s.leaseDuration)
	if err != nil {
		logger.L().Error("模块运行实例心跳更新失败", "module", moduleName, "instance_id", instanceID, "error", err)
		return repository.HeartbeatUpdateResult{}, err
	}
	return result, nil
}

func (s *ModuleRegistryService) GetModule(moduleName string) (*models.ModuleInfo, error) {
	definition, err := s.repo.GetModule(moduleName)
	if err != nil {
		return nil, err
	}
	return s.convertToModuleInfo(definition, false), nil
}

func (s *ModuleRegistryService) ListModules() ([]*models.ModuleInfo, error) {
	return s.listModules(false)
}

func (s *ModuleRegistryService) ListModuleRuntimeInstances(
	filter models.ModuleRuntimeInstanceFilter,
) ([]models.ModuleRuntimeInstanceRecord, int64, error) {
	if len(filter.IDs) > 100 {
		return nil, 0, ErrInvalidModuleRuntimeInstanceQuery
	}
	seenIDs := map[uint]bool{}
	if len(filter.InstanceIDs) > 0 {
		if _, err := commonmodels.ParseProcessInstanceIDs(strings.Join(filter.InstanceIDs, ",")); err != nil {
			return nil, 0, ErrInvalidModuleRuntimeInstanceQuery
		}
	}
	for _, id := range filter.IDs {
		if id == 0 || seenIDs[id] {
			return nil, 0, ErrInvalidModuleRuntimeInstanceQuery
		}
		seenIDs[id] = true
	}
	filter.ModuleName = strings.TrimSpace(filter.ModuleName)
	filter.RegisteredHost = strings.ToLower(strings.TrimSpace(filter.RegisteredHost))
	filter.NodeName = strings.ToLower(strings.TrimSpace(filter.NodeName))
	filter.NodeIP = strings.TrimSpace(filter.NodeIP)
	if filter.NodeIP != "" {
		addresses, err := commonconfig.NormalizeHostNodeIPs([]string{filter.NodeIP})
		if err != nil {
			return nil, 0, ErrInvalidModuleRuntimeInstanceQuery
		}
		filter.NodeIP = addresses[0]
	}
	filter.Role = strings.ToLower(strings.TrimSpace(filter.Role))
	filter.Status = strings.ToLower(strings.TrimSpace(filter.Status))
	filter.StopReason = strings.ToLower(strings.TrimSpace(filter.StopReason))
	filter.TimeBasis = strings.ToLower(strings.TrimSpace(filter.TimeBasis))
	if filter.TimeBasis == "" {
		filter.TimeBasis = models.ModuleRuntimeTimeRegistered
	}
	if filter.TimeBasis != models.ModuleRuntimeTimeRegistered && filter.TimeBasis != models.ModuleRuntimeTimeOffline {
		return nil, 0, ErrInvalidModuleRuntimeInstanceQuery
	}
	if filter.Page < 1 || filter.PageSize < 1 || filter.PageSize > 100 ||
		(!filter.TimeFrom.IsZero() && !filter.TimeTo.IsZero() && !filter.TimeFrom.Before(filter.TimeTo)) {
		return nil, 0, ErrInvalidModuleRuntimeInstanceQuery
	}
	switch filter.Role {
	case "", models.ModuleRuntimeRoleBackend, models.ModuleRuntimeRoleWorker, models.ModuleRuntimeRoleScheduler, models.ModuleRuntimeRoleIngress:
	default:
		return nil, 0, ErrInvalidModuleRuntimeInstanceQuery
	}
	switch filter.Status {
	case "", models.ModuleRuntimeStatusUp, models.ModuleRuntimeStatusDown:
	default:
		return nil, 0, ErrInvalidModuleRuntimeInstanceQuery
	}
	switch filter.StopReason {
	case "", models.ModuleRuntimeStopGraceful, models.ModuleRuntimeStopExpired:
	default:
		return nil, 0, ErrInvalidModuleRuntimeInstanceQuery
	}
	now := time.Now()
	instances, total, err := s.repo.ListModuleRuntimeInstances(filter, now)
	if err != nil {
		return nil, 0, err
	}
	result := make([]models.ModuleRuntimeInstanceRecord, 0, len(instances))
	for index := range instances {
		result = append(result, models.ModuleRuntimeInstanceRecord{
			ModuleName:                instances[index].ModuleName,
			ModuleRuntimeInstanceInfo: convertRuntimeInstanceInfo(&instances[index].ModuleRuntimeInstance, now),
		})
	}
	return result, total, nil
}

func (s *ModuleRegistryService) CreateModuleDefinition(req *models.ModuleDefinitionCreateRequest) (*models.ModuleInfo, error) {
	if req == nil || req.ModuleName != "catalog" || req.Enabled == nil {
		return nil, ErrInvalidModuleRegistration
	}
	definition, err := s.repo.CreateCatalogDefinition(*req.Enabled)
	if errors.Is(err, repository.ErrModuleDefinitionVersionConflict) {
		return nil, ErrModuleDefinitionVersionConflict
	}
	if err != nil {
		return nil, err
	}
	return s.convertToModuleInfo(definition, false), nil
}

func (s *ModuleRegistryService) UpdateModuleDefinition(moduleName string, req *models.ModuleDefinitionUpdateRequest) (*models.ModuleInfo, error) {
	moduleName = strings.TrimSpace(moduleName)
	if moduleName == "" || req == nil || req.Enabled == nil || req.Version < 1 {
		return nil, fmt.Errorf("%w: enabled and positive version are required", ErrInvalidModuleRegistration)
	}
	if moduleName == "system" || moduleName == "gateway" {
		return nil, ErrBootstrapModuleImmutable
	}
	definition, _, err := s.repo.UpdateEnabled(moduleName, *req.Enabled, req.Version)
	if errors.Is(err, repository.ErrModuleDefinitionVersionConflict) {
		return nil, ErrModuleDefinitionVersionConflict
	}
	if err != nil {
		return nil, err
	}
	return s.convertToModuleInfo(definition, false), nil
}

// ListActiveModules 只返回已启用且至少有一个租约有效 Backend 实例的模块。
func (s *ModuleRegistryService) ListActiveModules() ([]*models.ModuleInfo, error) {
	return s.listModules(true)
}

// WatchRoutingSnapshot 在拓扑 revision 变化或等待超时后返回完整的新鲜路由快照。
// 超时返回同一 revision 的快照是协议的一部分，用于续新 Gateway 持有的租约投影。
func (s *ModuleRegistryService) WatchRoutingSnapshot(ctx context.Context, afterRevision int64, wait time.Duration) (*commonmodels.ModuleRoutingSnapshot, error) {
	if afterRevision < 0 || wait < 0 {
		return nil, fmt.Errorf("%w: revision and wait must not be negative", ErrInvalidModuleRegistration)
	}
	if wait == 0 {
		return s.routingSnapshot(ctx)
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	revision, err := s.repo.GetRegistryRevision(ctx)
	if err != nil {
		return nil, err
	}
	if revision == afterRevision {
		changed := s.watch.subscribe(revision, s.repo.GetRegistryRevision)
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-deadline.C:
		case err = <-changed:
		}
		s.watch.unsubscribe(changed)
		if err != nil {
			return nil, err
		}
	}
	return s.routingSnapshot(ctx)
}

func (s *ModuleRegistryService) Deregister(moduleName, instanceID string) error {
	moduleName = strings.TrimSpace(moduleName)
	instanceID = strings.TrimSpace(instanceID)
	if moduleName == "" || instanceID == "" {
		return fmt.Errorf("%w: module_name and instance_id are required", ErrInvalidModuleRegistration)
	}
	_, err := s.repo.Deregister(moduleName, instanceID)
	return err
}

func (s *ModuleRegistryService) listModules(activeOnly bool) ([]*models.ModuleInfo, error) {
	definitions, err := s.repo.ListModules()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	result := make([]*models.ModuleInfo, 0, len(definitions))
	for index := range definitions {
		info := s.convertToModuleInfo(&definitions[index], activeOnly)
		if activeOnly && (!info.Enabled || !hasRoutableBackend(info, now)) {
			continue
		}
		result = append(result, info)
	}
	return result, nil
}

func hasRoutableBackend(module *models.ModuleInfo, now time.Time) bool {
	if module == nil || !module.Enabled {
		return false
	}
	for _, instance := range module.Instances {
		if instance.Role == models.ModuleRuntimeRoleBackend && instance.Status == models.ModuleRuntimeStatusUp && instance.LeaseExpiresAt.After(now) && instance.ModuleURL != "" {
			return true
		}
	}
	return false
}

func (s *ModuleRegistryService) ListConfigurationManagementEntries(contextType string, permissions map[string]struct{}) ([]models.ConfigurationManagementEntryView, error) {
	modules, err := s.ListModules()
	if err != nil {
		return nil, err
	}
	entries := make([]models.ConfigurationManagementEntryView, 0)
	for _, module := range modules {
		if module.ConfigurationManagement == nil {
			continue
		}
		if err := commonconfiguration.ValidateManagementDeclaration(module.ModuleName, module.ConfigurationManagement); err != nil {
			return nil, err
		}
		available := hasRoutableBackend(module, time.Now())
		status := models.ModuleRuntimeStatusDown
		if available {
			status = models.ModuleRuntimeStatusUp
		}
		for _, entry := range module.ConfigurationManagement.Entries {
			if !commonconfiguration.EntryVisibleInContext(entry, contextType) {
				continue
			}
			if _, allowed := permissions[entry.ReadPermission]; !allowed {
				continue
			}
			entries = append(entries, models.ConfigurationManagementEntryView{
				ManagementEntry: entry, ModuleStatus: status, Available: available,
			})
		}
	}
	return entries, nil
}

func (s *ModuleRegistryService) StartCleanupTask(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if _, err := s.repo.MarkStaleModules(now); err != nil {
				logger.L().Error("标记超时模块运行实例失败", "error", err)
			}
		}
	}
}

func (s *ModuleRegistryService) convertToModuleInfo(definition *models.ModuleDefinition, activeInstancesOnly bool) *models.ModuleInfo {
	var configuration *commonconfiguration.ManagementDeclaration
	if len(definition.ConfigurationManagement) > 0 {
		var declaration *commonconfiguration.ManagementDeclaration
		if json.Unmarshal(definition.ConfigurationManagement, &declaration) == nil {
			configuration = declaration
		}
	}
	var provider *commonmodels.TaskProviderDeclaration
	if len(definition.TaskProvider) > 0 {
		var declaration *commonmodels.TaskProviderDeclaration
		if json.Unmarshal(definition.TaskProvider, &declaration) == nil {
			provider = declaration
		}
	}
	now := time.Now()
	instances := make([]models.ModuleRuntimeInstanceInfo, 0, len(definition.RuntimeInstances))
	for _, instance := range definition.RuntimeInstances {
		status := instance.Status
		if !instance.LeaseExpiresAt.After(now) {
			status = models.ModuleRuntimeStatusDown
		}
		if activeInstancesOnly && status != models.ModuleRuntimeStatusUp {
			continue
		}
		instances = append(instances, convertRuntimeInstanceInfo(&instance, now))
	}
	return &models.ModuleInfo{
		ID: definition.ID, ModuleName: definition.ModuleName, RoutePrefix: definition.RoutePrefix,
		Enabled: definition.Enabled, Version: definition.Version,
		Instances: instances, ConfigurationManagement: configuration,
		TaskProvider: provider,
		CreatedAt:    definition.CreatedAt, UpdatedAt: definition.UpdatedAt,
	}
}

func convertRuntimeInstanceInfo(instance *models.ModuleRuntimeInstance, now time.Time) models.ModuleRuntimeInstanceInfo {
	status := instance.Status
	if !instance.LeaseExpiresAt.After(now) {
		status = models.ModuleRuntimeStatusDown
	}
	info := convertRuntimeInstanceInfoWithStatus(instance, status)
	if instance.Status == models.ModuleRuntimeStatusUp && status == models.ModuleRuntimeStatusDown {
		info.StopReason = models.ModuleRuntimeStopExpired
		info.StoppedAt = &instance.LeaseExpiresAt
	}
	return info
}

func convertRuntimeInstanceInfoWithStatus(instance *models.ModuleRuntimeInstance, status string) models.ModuleRuntimeInstanceInfo {
	var metadata map[string]interface{}
	if len(instance.Metadata) > 0 {
		_ = json.Unmarshal(instance.Metadata, &metadata)
	}
	return models.ModuleRuntimeInstanceInfo{
		ProcessMetricsDeclared: instance.ProcessMetrics != nil,
		ID:                     instance.ID, InstanceID: instance.InstanceID, Role: instance.Role,
		DeclaredNodeID: instance.DeclaredNodeID, NodeID: instance.NodeID,
		NodeBindingState: instance.NodeBindingState, NodeBindingReason: instance.NodeBindingReason,
		ModuleURL: instance.ModuleURL, HealthCheckURL: instance.HealthCheckURL, RegisteredHost: instance.RegisteredHost,
		HostNodeName: instance.HostNodeName, RuntimeHostname: instance.RuntimeHostname,
		HostNodeIPs: append([]string{}, instance.HostNodeIPs...),
		Status:      status, LastHeartbeat: instance.LastHeartbeat, LeaseExpiresAt: instance.LeaseExpiresAt,
		ProcessStartedAt: instance.ProcessStartedAt, StoppedAt: instance.StoppedAt, StopReason: instance.StopReason,
		Metadata: metadata, RegisteredAt: instance.RegisteredAt, UpdatedAt: instance.UpdatedAt,
	}
}
