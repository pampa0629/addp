package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/dbbridge"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/geoserver"
	"github.com/addp/common/engine/plugins/icebergrest"
	"github.com/addp/common/engine/plugins/mapserver"
	nativeserving "github.com/addp/common/engine/plugins/native_serving"
	iserver "github.com/addp/common/engine/plugins/supermap_iserver"
	supermapworkflow "github.com/addp/common/engine/plugins/supermap_workflow"
	trinoplugin "github.com/addp/common/engine/plugins/trino"
	engineselection "github.com/addp/common/engine/selection"
	"github.com/addp/common/events"
	"github.com/addp/common/format/external"
	"github.com/addp/common/logger"
	secretcipher "github.com/addp/common/secretcipher"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

var (
	ErrResourceNotFound            = errors.New("资源不存在")
	ErrResourceForbidden           = errors.New("没有权限访问该资源")
	ErrBuiltinResourceImmutable    = errors.New("内置资源不可删除或修改")
	ErrUnsupportedEngineType       = errors.New("不支持的系统引擎类型")
	ErrSpatialWorkspaceNotFound    = errors.New("未找到可启用的空间工作区")
	ErrEngineAddressConflict       = errors.New("连接地址已被其他引擎登记")
	ErrEngineRelocationUnconfirmed = errors.New("修改连接地址必须确认仍为同一实际引擎")
	ErrEngineDeleting              = errors.New("引擎正在删除，不能执行该操作")
	ErrEngineDeleted               = errors.New("引擎已删除，不能执行该操作")
	ErrEngineVersionConflict       = errors.New("引擎已被其他操作修改，请刷新后重试")
	ErrInvalidEngineLifecycle      = errors.New("无效的引擎生命周期状态")
	ErrInvalidArtifactPolicy       = errors.New("无效的外部产物处理策略")
	ErrEngineCleanupUnavailable    = errors.New("引擎删除所需的资源回收服务不可用")
	ErrDeletionAssessmentInvalid   = errors.New("引擎删除影响评估无效")
	ErrDeletionAssessmentPending   = errors.New("引擎删除影响评估尚未完成")
	ErrDeletionAssessmentExpired   = errors.New("引擎删除影响评估已过期")
	ErrDeletionImpactChanged       = errors.New("引擎删除影响已经变化，需要重新确认")
	ErrDeletionRunningExecutions   = errors.New("仍有运行任务正在使用该引擎")
	ErrDeletionConfirmation        = errors.New("删除确认文本与引擎名称不一致")
)

var disallowedSystemEngineTypes = map[string]struct{}{
	"sqlite":     {},
	"spatialite": {},
}

type EngineService struct {
	formatDiscovery func(context.Context, string) (*http.Response, error)
	repo            *repository.EngineRepository
	encryptionKey   []byte
	eventPublisher  *events.EngineEventPublisher
	cleanup         EngineCleanupOrchestrator
}

type EngineCleanupOrchestrator interface {
	CreateEngineDeletionAssessment(context.Context, string, uint, uint, uint, string) (string, error)
	BeginEngineCleanup(context.Context, *models.Engine, string, string) error
	GetTaskStatus(context.Context, string, CleanupReader) (*models.TaskStatusResponse, error)
	engineStatus(context.Context, string, uint, uint, uint) (*engineCleanupState, error)
	createEngineExecute(context.Context, uint, string) (string, error)
}

type EngineListFilter struct {
	EngineType       string
	CapabilityGroups []string
	EngineOrigins    []string
	IncludeBuiltin   bool
	LifecycleStates  []string
}

func NewEngineService(repo *repository.EngineRepository, encryptionKey []byte, redisClient *redis.Client) *EngineService {
	return &EngineService{
		repo:           repo,
		encryptionKey:  encryptionKey,
		eventPublisher: events.NewEngineEventPublisher(redisClient, nil),
	}
}

func (s *EngineService) WithCleanupOrchestrator(cleanup *CleanupOrchestratorService) *EngineService {
	s.cleanup = cleanup
	return s
}

func (s *EngineService) persistEngine(engine *models.Engine) error {
	if err := s.repo.Update(engine); err != nil {
		if errors.Is(err, repository.ErrEngineVersionConflict) {
			return ErrEngineVersionConflict
		}
		return err
	}
	return nil
}

func (s *EngineService) Create(req *models.EngineCreateRequest, createdBy, tenantID uint) (*models.Engine, bool, error) {
	if req == nil {
		return nil, false, errors.New("无效的请求数据")
	}
	if req.DorisReplica != nil || req.DorisReadOnly {
		return s.registerDoris(req, nil, 0, createdBy, tenantID)
	}
	return s.create(req, createdBy, tenantID, nil)
}

func (s *EngineService) create(req *models.EngineCreateRequest, createdBy, tenantID uint, source *uint) (*models.Engine, bool, error) {
	if isDorisReplica(req.EngineType, req.ConnectionInfo) {
		return nil, false, ErrDorisReplica
	}
	if strings.EqualFold(strings.TrimSpace(req.EngineType), nativeserving.Type) || strings.EqualFold(strings.TrimSpace(req.EngineType), external.RuntimeEngineType) {
		return nil, false, ErrResourceForbidden
	}
	switch kind := strings.ToLower(strings.TrimSpace(req.EngineType)); kind {
	case icebergrest.Type, iserver.Type, geoserver.Type, mapserver.Type, trinoplugin.Type:
		req.EngineType = kind
		if err := engineplugin.ValidateConnectionInfo(kind, engineplugin.ConnectionInfo(req.ConnectionInfo)); err != nil {
			return nil, false, err
		}
	}
	identityKey, err := buildConnectionIdentityKey(req.EngineType, req.ConnectionInfo)
	if err != nil {
		return nil, false, err
	}
	tenantPtr := &tenantID
	if existing, err := s.repo.FindByIdentityKey(req.EngineType, tenantPtr, identityKey); err == nil {
		if !matchesReplica(existing, source) {
			return nil, false, ErrDorisReplica
		}
		return s.resolveRequestedRegistration(existing, req)
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, err
	}
	if existing, err := s.repo.FindByNameAndTenant(req.Name, tenantID); err == nil && existing != nil {
		return nil, false, fmt.Errorf("资源名称 '%s' 已存在，请使用其他名称", req.Name)
	} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, err
	}

	// 加密敏感字段
	encryptedConnInfo, err := s.encryptConnectionInfoForStorage(req.EngineType, req.ConnectionInfo)
	if err != nil {
		return nil, false, fmt.Errorf("加密连接信息失败: %w", err)
	}

	engine := &models.Engine{
		Name:                   req.Name, // 显示名称
		EngineType:             req.EngineType,
		ConnectionInfo:         encryptedConnInfo,
		IdentityKey:            identityKey,
		Version:                1,
		Description:            req.Description,
		CreatedBy:              &createdBy,
		CreatedByMembershipID:  req.CreatedByMembershipID,
		TenantID:               &tenantID,
		LifecycleState:         models.EngineLifecycleActive,
		ExternalArtifactPolicy: models.ExternalArtifactPolicyDelete,
	}

	if source != nil {
		setReplicaSource(engine, *source)
	}
	// 设置引擎来源（如果提供）
	if req.EngineOrigin != "" {
		engine.EngineOrigin = req.EngineOrigin
	}

	// 保存能力声明（如果提供）
	if req.Capabilities != nil {
		engine.Capabilities = req.Capabilities
	}

	if err := s.prepareEngineCapabilities(engine); err != nil {
		return nil, false, err
	}

	if err := s.repo.Create(engine); err != nil {
		// 唯一索引解决并发注册竞争；输掉竞争的一方读取并返回永久实例。
		if existing, findErr := s.repo.FindByIdentityKey(req.EngineType, tenantPtr, identityKey); findErr == nil {
			if !matchesReplica(existing, source) {
				return nil, false, ErrDorisReplica
			}
			return s.resolveRequestedRegistration(existing, req)
		}
		return nil, false, err
	}

	// 发布资源创建事件
	if s.eventPublisher != nil {
		_ = s.eventPublisher.PublishEngineChange(context.Background(), engine.ID, events.ActionCreate)
	}

	return s.sanitizeResource(engine), true, nil
}

func (s *EngineService) resolveRequestedRegistration(existing *models.Engine, req *models.EngineCreateRequest) (*models.Engine, bool, error) {
	if req.EngineType == icebergrest.Type {
		bound, err := icebergrest.Binding(engineplugin.ConnectionInfo(existing.ConnectionInfo))
		if err != nil {
			return nil, false, err
		}
		requested, err := icebergrest.Binding(engineplugin.ConnectionInfo(req.ConnectionInfo))
		if err != nil {
			return nil, false, err
		}
		if requested != bound {
			return nil, false, ErrEngineAddressConflict
		}
	}
	return s.resolveIdempotentRegistration(existing)
}

func (s *EngineService) resolveIdempotentRegistration(existing *models.Engine) (*models.Engine, bool, error) {
	if existing == nil {
		return nil, false, ErrResourceNotFound
	}
	switch existing.LifecycleState {
	case models.EngineLifecycleActive, models.EngineLifecycleDisabled:
		return s.sanitizeResource(existing), false, nil
	case models.EngineLifecycleDeleting:
		return nil, false, ErrEngineDeleting
	default:
		return nil, false, fmt.Errorf("%w: %s", ErrInvalidEngineLifecycle, existing.LifecycleState)
	}
}

// CreateInternal 供内部服务调用创建资源
func (s *EngineService) CreateInternal(req *models.EngineCreateRequest, tenantID uint, createdBy *uint) (*models.Engine, error) {
	if req == nil {
		return nil, errors.New("无效的请求数据")
	}

	if req.DorisReplica != nil || req.DorisReadOnly || isDorisReplica(req.EngineType, req.ConnectionInfo) || strings.EqualFold(strings.TrimSpace(req.EngineType), icebergrest.Type) || strings.EqualFold(strings.TrimSpace(req.EngineType), nativeserving.Type) || projectMapPublisher(req.EngineType) {
		return nil, ErrResourceForbidden
	}
	identityKey, err := buildConnectionIdentityKey(req.EngineType, req.ConnectionInfo)
	if err != nil {
		return nil, err
	}
	var tenantPtr *uint
	if tenantID > 0 {
		tenantPtr = &tenantID
	}
	if existing, findErr := s.repo.FindByIdentityKey(req.EngineType, tenantPtr, identityKey); findErr == nil {
		engine, _, resolveErr := s.resolveIdempotentRegistration(existing)
		return engine, resolveErr
	} else if !errors.Is(findErr, gorm.ErrRecordNotFound) {
		return nil, findErr
	}

	encryptedConnInfo, err := s.encryptConnectionInfoForStorage(req.EngineType, req.ConnectionInfo)
	if err != nil {
		return nil, fmt.Errorf("加密连接信息失败: %w", err)
	}

	engine := &models.Engine{
		Name:                   req.Name, // 显示名称
		EngineType:             req.EngineType,
		ConnectionInfo:         encryptedConnInfo,
		IdentityKey:            identityKey,
		Version:                1,
		Description:            req.Description,
		TenantID:               tenantPtr,
		LifecycleState:         models.EngineLifecycleActive,
		ExternalArtifactPolicy: models.ExternalArtifactPolicyDelete,
		CreatedBy:              createdBy,
	}

	if req.Capabilities != nil {
		engine.Capabilities = req.Capabilities
	}

	if err := s.prepareEngineCapabilities(engine); err != nil {
		return nil, err
	}

	if err := s.repo.Create(engine); err != nil {
		if existing, findErr := s.repo.FindByIdentityKey(req.EngineType, tenantPtr, identityKey); findErr == nil {
			resolved, _, resolveErr := s.resolveIdempotentRegistration(existing)
			return resolved, resolveErr
		}
		return nil, err
	}

	// 发布资源创建事件
	if s.eventPublisher != nil {
		_ = s.eventPublisher.PublishEngineChange(context.Background(), engine.ID, events.ActionCreate)
	}

	return s.sanitizeResource(engine), nil
}

func (s *EngineService) GetByID(id, tenantID uint) (*models.Engine, error) {
	engine, err := s.repo.GetByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResourceNotFound
		}
		return nil, err
	}

	if err := s.authorizeResourceAccess(engine, tenantID); err != nil {
		return nil, err
	}

	return s.sanitizeResource(engine), nil
}

func (s *EngineService) List(filter EngineListFilter, tenantID uint) ([]models.Engine, error) {
	lifecycleStates, err := normalizeLifecycleStateFilter(filter.LifecycleStates)
	if err != nil {
		return nil, err
	}
	engines, err := s.repo.ListVisibleByTenant(tenantID, filter.EngineType, lifecycleStates)

	if err != nil {
		return nil, err
	}

	filtered := filterEngines(engines, filter)
	sanitized := make([]models.Engine, 0, len(filtered))
	for i := range filtered {
		sanitized = append(sanitized, *s.sanitizeResource(&filtered[i]))
	}

	return sanitized, nil
}

func (s *EngineService) ListRuntimeDescriptors(
	page, pageSize int,
	filter EngineListFilter,
	tenantID uint,
) ([]models.EngineRuntimeDescriptor, int64, error) {
	lifecycleStates, err := normalizeLifecycleStateFilter(filter.LifecycleStates)
	if err != nil {
		return nil, 0, err
	}
	engines, err := s.repo.ListVisibleByTenant(tenantID, filter.EngineType, lifecycleStates)
	if err != nil {
		return nil, 0, err
	}
	filtered := filterEngines(engines, filter)
	total := int64(len(filtered))
	start := (page - 1) * pageSize
	if start > len(filtered) {
		start = len(filtered)
	}
	end := start + pageSize
	if end > len(filtered) {
		end = len(filtered)
	}
	descriptors := make([]models.EngineRuntimeDescriptor, 0, end-start)
	for index := start; index < end; index++ {
		descriptor, err := s.buildRuntimeDescriptor(&filtered[index])
		if err != nil {
			return nil, 0, err
		}
		descriptors = append(descriptors, *descriptor)
	}
	return descriptors, total, nil
}

// SemanticInferenceOrigin returns no catalog, credentials or unrelated engine metadata.
func (s *EngineService) SemanticInferenceOrigin(tenantID uint) (string, error) {
	engines, err := s.repo.ListVisibleByTenant(tenantID, "inference_runtime", []string{models.EngineLifecycleActive})
	if err != nil {
		return "", err
	}
	var selected *models.Engine
	for i := range engines {
		if !engineselection.IsInferenceRuntime(&engines[i]) {
			continue
		}
		if selected != nil {
			return "", errors.New("ambiguous inference runtime")
		}
		selected = &engines[i]
	}
	if selected == nil {
		return "", ErrResourceNotFound
	}
	desc, err := s.buildRuntimeDescriptor(selected)
	if err != nil {
		return "", err
	}
	return engineplugin.RuntimeBaseURL(engineplugin.ConnectionInfo(desc.AsEngine().ConnectionInfo))
}

func (s *EngineService) GetRuntimeDescriptor(id, tenantID uint) (*models.EngineRuntimeDescriptor, error) {
	engine, err := s.repo.GetByID(id)
	if err != nil {
		if errors.Is(err, commonapi.ErrNotFound) {
			return nil, ErrResourceNotFound
		}
		return nil, err
	}
	if isFormatRuntime(engine) {
		allowed, err := s.repo.HasActiveFormatRuntime(tenantID, id)
		if err != nil {
			return nil, err
		}
		if !allowed {
			return nil, ErrResourceForbidden
		}
	} else if err := s.authorizeResourceAccess(engine, tenantID); err != nil {
		return nil, err
	}
	descriptor, err := s.buildRuntimeDescriptor(engine)
	if err != nil {
		return nil, err
	}
	descriptor.Version = engine.Version
	descriptor.ConnectionVersion = engine.ConnectionVersion
	return descriptor, nil
}

func (s *EngineService) buildRuntimeDescriptor(engine *models.Engine) (*models.EngineRuntimeDescriptor, error) {
	if engine == nil {
		return nil, ErrResourceNotFound
	}
	descriptor := &models.EngineRuntimeDescriptor{
		ManagedModel3D: engine.TenantID == nil && engine.DeletedAt == nil && engine.IsBuiltin && engine.EngineType == "model3d_workflow" && engine.RuntimeRegistrar == "addp-model3d",
		ID:             engine.ID, Name: engine.Name, EngineType: engine.EngineType,
		EngineOrigin: engine.EngineOrigin, Description: engine.Description,
		LifecycleState: engine.LifecycleState, IsBuiltin: engine.IsBuiltin,
		Capabilities: engine.Capabilities, ConnectionStatus: engine.ConnectionStatus,
	}
	if isFormatRuntime(engine) {
		// Tenant bindings already carry the approved manifest. Do not expose
		// unpublished releases from the platform inventory.
		descriptor.Capabilities = nil
	}
	if !isFormatRuntime(engine) && !engineselection.SupportsComputeEntrypoint(engine, "workflow") &&
		!engineselection.SupportsComputeEntrypoint(engine, "script") &&
		!engineselection.SupportsComputeEntrypoint(engine, "inference") &&
		!supportsFederatedQueryRuntime(engine) {
		return descriptor, nil
	}
	connectionInfo, err := s.decryptStoredConnectionInfo(engine.EngineType, engine.ConnectionInfo)
	if err != nil {
		return nil, fmt.Errorf("解密运行时端点失败: %w", err)
	}
	protocol := strings.TrimSpace(engineplugin.GetString(engineplugin.ConnectionInfo(connectionInfo), "protocol"))
	if protocol == "" {
		protocol = "http"
	}
	host := strings.TrimSpace(engineplugin.GetString(engineplugin.ConnectionInfo(connectionInfo), "host"))
	port := engineplugin.GetInt(engineplugin.ConnectionInfo(connectionInfo), "port")
	if host == "" || port <= 0 {
		return nil, fmt.Errorf("运行时引擎 %d 缺少有效 host/port", engine.ID)
	}
	descriptor.RuntimeEndpoint = &models.EngineRuntimeEndpoint{Protocol: protocol, Host: host, Port: port}
	return descriptor, nil
}

func supportsFederatedQueryRuntime(engine *models.Engine) bool {
	if engine == nil || engine.Capabilities == nil {
		return false
	}
	capabilities, err := engineplugin.ParseEngineCapabilities(string(*engine.Capabilities))
	return err == nil && capabilities != nil && capabilities.Compute != nil &&
		capabilities.Compute.Query != nil && capabilities.Compute.Query.Supported &&
		capabilities.Compute.Query.Federation != nil && capabilities.Compute.Query.Federation.Supported &&
		capabilities.Compute.Query.Federation.RuntimeEngineType == ""
}

func filterEngines(engines []models.Engine, filter EngineListFilter) []models.Engine {
	capabilityGroups := stringSet(filter.CapabilityGroups)
	engineOrigins := stringSet(filter.EngineOrigins)
	filtered := make([]models.Engine, 0, len(engines))

	for _, engine := range engines {
		if !filter.IncludeBuiltin && engine.IsBuiltin {
			continue
		}
		if len(engineOrigins) > 0 {
			if _, ok := engineOrigins[engine.EngineOrigin]; !ok {
				continue
			}
		}
		if len(capabilityGroups) > 0 && !matchesCapabilityGroup(engine.Capabilities, capabilityGroups) {
			continue
		}
		filtered = append(filtered, engine)
	}

	return filtered
}

func matchesCapabilityGroup(capabilitiesJSON *models.JSONString, groups map[string]struct{}) bool {
	if capabilitiesJSON == nil || *capabilitiesJSON == "" {
		return false
	}
	capabilities, err := engineplugin.ParseEngineCapabilities(string(*capabilitiesJSON))
	if err != nil || capabilities == nil {
		return false
	}
	if _, ok := groups["storage"]; ok && capabilities.Storage != nil {
		return true
	}
	if _, ok := groups["serving"]; ok && capabilities.Serving != nil {
		return true
	}
	if _, ok := groups["compute"]; ok && capabilities.Compute != nil {
		return true
	}
	return false
}

func stringSet(values []string) map[string]struct{} {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			set[value] = struct{}{}
		}
	}
	return set
}

func normalizeLifecycleStateFilter(values []string) ([]string, error) {
	if len(values) == 0 {
		return []string{models.EngineLifecycleActive}, nil
	}
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		state := strings.TrimSpace(value)
		switch state {
		case models.EngineLifecycleActive, models.EngineLifecycleDisabled, models.EngineLifecycleDeleting, models.EngineLifecycleDeleted:
		default:
			return nil, fmt.Errorf("%w: %s", ErrInvalidEngineLifecycle, state)
		}
		if _, ok := seen[state]; ok {
			continue
		}
		seen[state] = struct{}{}
		result = append(result, state)
	}
	return result, nil
}

func (s *EngineService) Update(id, tenantID uint, req *models.EngineUpdateRequest) (*models.Engine, error) {
	if req != nil && req.DorisReplica != nil {
		return nil, ErrDorisReplica
	}
	if req == nil || req.Version < 1 {
		return nil, ErrEngineVersionConflict
	}
	engine, err := s.repo.GetByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResourceNotFound
		}
		return nil, err
	}

	if err := s.authorizeResourceAccess(engine, tenantID); err != nil {
		return nil, err
	}
	if engine.EngineType == nativeserving.Type && engine.IsBuiltin {
		return nil, ErrResourceForbidden
	}
	if engine.LifecycleState == models.EngineLifecycleDeleting {
		return nil, ErrEngineDeleting
	}
	if engine.LifecycleState == models.EngineLifecycleDeleted {
		return nil, ErrEngineDeleted
	}
	if engine.Version != req.Version {
		return nil, ErrEngineVersionConflict
	}

	// 检查是否为内置资源（内置资源不允许修改核心配置）
	if engine.IsBuiltin {
		// 允许修改描述和显示名称，但不允许修改连接信息、名称等核心配置
		if req.Name != nil || req.ConnectionInfo != nil {
			return nil, ErrBuiltinResourceImmutable
		}
	}

	originalName, originalDescription, originalState := engine.Name, engine.Description, engine.LifecycleState
	originalCapabilities := engine.Capabilities
	poolChange := false
	addressChanged := false
	if req.Name != nil {
		engine.Name = *req.Name
	}
	if req.ConnectionInfo != nil {
		if isDorisReplica(engine.EngineType, *req.ConnectionInfo) {
			return nil, ErrDorisReplica
		}
		plainConnInfo, err := s.decryptStoredConnectionInfo(engine.EngineType, engine.ConnectionInfo)
		if err != nil {
			return nil, fmt.Errorf("解密连接信息失败: %w", err)
		}
		// 合并明文连接信息：如果新值是脱敏占位符，保留原值。
		mergedConnInfo := s.mergePlainConnectionInfo(engine.EngineType, plainConnInfo, *req.ConnectionInfo)
		if s.usesPluginCapabilities(engine.EngineType) {
			if err := engineplugin.ValidateConnectionInfo(engine.EngineType, engineplugin.ConnectionInfo(mergedConnInfo)); err != nil {
				return nil, err
			}
		}
		addressKey, err := buildConnectionIdentityKey(engine.EngineType, mergedConnInfo)
		if err != nil {
			return nil, err
		}
		if IsDorisReplica(engine) && (validateReplicaAccount(mergedConnInfo) != nil || mergedConnInfo["database"] != engine.ConnectionInfo["database"]) {
			return nil, ErrDorisReplica
		}
		sameAddress, err := sameConnectionIdentityKey(engine.IdentityKey, addressKey)
		if err != nil {
			return nil, err
		}
		if !sameAddress && !req.ConfirmSameEngine {
			return nil, ErrEngineRelocationUnconfirmed
		}
		if !sameAddress {
			if existing, findErr := s.repo.FindByIdentityKey(engine.EngineType, engine.TenantID, addressKey); findErr == nil && existing.ID != engine.ID {
				return nil, ErrEngineAddressConflict
			} else if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
				return nil, findErr
			}
		}

		poolChange = engineplugin.OnlySharedSQLPoolSettingsChanged(engineplugin.ConnectionInfo(plainConnInfo), engineplugin.ConnectionInfo(mergedConnInfo))
		// Compare before encryption. Re-encrypting the same credential must not invalidate approval.
		if !poolChange && !reflect.DeepEqual(plainConnInfo, mergedConnInfo) {
			engine.ConnectionVersion = engine.Version + 1
		}
		// 加密敏感字段
		encryptedConnInfo, err := s.encryptConnectionInfoForStorage(engine.EngineType, mergedConnInfo)
		if err != nil {
			return nil, fmt.Errorf("加密连接信息失败: %w", err)
		}
		engine.ConnectionInfo = encryptedConnInfo
		if !sameAddress {
			addressChanged = true
			engine.IdentityKey = addressKey
			engine.ConnectionStatus = models.EngineConnectionUnknown
			engine.LastCheckAt = nil
			engine.CheckMessage = ""
		}
	}
	if req.Description != nil {
		engine.Description = *req.Description
	}
	if req.LifecycleState != nil {
		state := strings.TrimSpace(*req.LifecycleState)
		if state != models.EngineLifecycleActive && state != models.EngineLifecycleDisabled {
			return nil, fmt.Errorf("%w: %s", ErrInvalidEngineLifecycle, state)
		}
		engine.LifecycleState = state
	}
	if req.Capabilities != nil {
		engine.Capabilities = req.Capabilities
	}
	if req.ConnectionInfo != nil || req.Capabilities != nil {
		if err := s.prepareEngineCapabilities(engine); err != nil {
			return nil, err
		}
	}

	sameCapabilities := originalCapabilities == engine.Capabilities ||
		originalCapabilities != nil && engine.Capabilities != nil && capabilitiesJSONEqual(string(*originalCapabilities), string(*engine.Capabilities))
	if poolChange && engine.Name == originalName && engine.Description == originalDescription && engine.LifecycleState == originalState && sameCapabilities {
		err = s.repo.UpdatePoolPolicy(engine)
		if errors.Is(err, repository.ErrEngineVersionConflict) {
			return nil, ErrEngineVersionConflict
		}
	} else {
		err = s.persistEngine(engine)
	}
	if err != nil {
		if addressChanged {
			if existing, findErr := s.repo.FindByIdentityKey(engine.EngineType, engine.TenantID, engine.IdentityKey); findErr == nil && existing.ID != engine.ID {
				return nil, ErrEngineAddressConflict
			}
		}
		return nil, err
	}

	// 发布资源更新事件
	if s.eventPublisher != nil {
		_ = s.eventPublisher.PublishEngineChange(context.Background(), engine.ID, events.ActionUpdate)
	}

	return s.sanitizeResource(engine), nil
}

func (s *EngineService) CreateDeletionAssessment(ctx context.Context, requestID string, id, tenantID, actorID uint, externalArtifactPolicy string) (string, error) {
	engine, err := s.repo.GetByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrResourceNotFound
		}
		return "", err
	}

	if err := s.authorizeResourceAccess(engine, tenantID); err != nil {
		return "", err
	}
	if engine.IsBuiltin {
		return "", ErrBuiltinResourceImmutable
	}
	if engine.LifecycleState == models.EngineLifecycleDeleting {
		return "", ErrEngineDeleting
	}
	if engine.LifecycleState == models.EngineLifecycleDeleted {
		return "", ErrEngineDeleted
	}
	if s.cleanup == nil {
		return "", ErrEngineCleanupUnavailable
	}
	policy, err := normalizeExternalArtifactPolicy(externalArtifactPolicy)
	if err != nil {
		return "", err
	}
	if engine.TenantID == nil {
		return "", errors.New("平台共享引擎不支持租户删除工作流")
	}
	return s.cleanup.CreateEngineDeletionAssessment(ctx, requestID, *engine.TenantID, actorID, id, policy)
}

func (s *EngineService) GetDeletionAssessment(ctx context.Context, id uint, assessmentID string, reader CleanupReader) (*models.TaskStatusResponse, error) {
	tenantID := reader.TenantID
	engine, err := s.repo.GetByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResourceNotFound
		}
		return nil, err
	}
	if err := s.authorizeResourceAccess(engine, tenantID); err != nil {
		return nil, err
	}
	if s.cleanup == nil {
		return nil, ErrEngineCleanupUnavailable
	}
	status, err := s.cleanup.GetTaskStatus(ctx, strings.TrimSpace(assessmentID), reader)
	if err != nil {
		return nil, err
	}
	if err := validateDeletionAssessmentIdentity(status, id, tenantID); err != nil {
		return nil, err
	}
	return status, nil
}

func (s *EngineService) BeginDeletion(ctx context.Context, id, tenantID, actorID uint, req *models.EngineDeleteRequest) (*models.Engine, error) {
	if req == nil || req.Version < 1 || strings.TrimSpace(req.AssessmentID) == "" {
		return nil, ErrDeletionAssessmentInvalid
	}
	engine, err := s.repo.GetByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResourceNotFound
		}
		return nil, err
	}
	if err := s.authorizeResourceAccess(engine, tenantID); err != nil {
		return nil, err
	}
	if engine.IsBuiltin {
		return nil, ErrBuiltinResourceImmutable
	}
	if engine.LifecycleState == models.EngineLifecycleDeleting {
		return nil, ErrEngineDeleting
	}
	if engine.LifecycleState == models.EngineLifecycleDeleted {
		return nil, ErrEngineDeleted
	}
	if engine.Version != req.Version {
		return nil, ErrEngineVersionConflict
	}
	if s.cleanup == nil {
		return nil, ErrEngineCleanupUnavailable
	}
	policy, err := normalizeExternalArtifactPolicy(req.ExternalArtifactPolicy)
	if err != nil {
		return nil, err
	}
	if engine.TenantID == nil {
		return nil, errors.New("平台共享引擎不支持租户删除工作流")
	}
	if strings.TrimSpace(req.ConfirmationToken) != engine.Name {
		return nil, ErrDeletionConfirmation
	}
	assessment, err := s.cleanup.engineStatus(ctx, req.AssessmentID, tenantID, actorID, id)
	if err != nil {
		return nil, err
	}
	confirmedDigest, err := validateDeletionAssessmentReady(assessment, policy, time.Now())
	if err != nil {
		return nil, err
	}

	now := time.Now()
	engine.LifecycleState = models.EngineLifecycleDeleting
	engine.ExternalArtifactPolicy = policy
	engine.DeletionRequestedAt = &now
	engine.DeletionRequestedBy = &actorID
	engine.DeletionScanTaskID = nil
	engine.DeletionExecuteTaskID = nil
	engine.DeletionError = ""
	if err := s.cleanup.BeginEngineCleanup(ctx, engine, req.AssessmentID, confirmedDigest); err != nil {
		return nil, err
	}
	return s.sanitizeResource(engine), nil
}

func normalizeExternalArtifactPolicy(value string) (string, error) {
	policy := strings.TrimSpace(value)
	if policy == "" {
		policy = models.ExternalArtifactPolicyDelete
	}
	switch policy {
	case models.ExternalArtifactPolicyDelete, models.ExternalArtifactPolicyAbandon:
		return policy, nil
	default:
		return "", fmt.Errorf("%w: %s", ErrInvalidArtifactPolicy, policy)
	}
}

func validateDeletionAssessmentIdentity(status *models.TaskStatusResponse, engineID, tenantID uint) error {
	if status == nil || status.Task.Action != events.CleanupActionScan || status.Task.CauseEvent != events.CleanupCauseEngineDeleting || status.Task.Context.EngineID != engineID {
		return ErrDeletionAssessmentInvalid
	}
	if status.Task.TenantID != tenantID {
		return ErrResourceForbidden
	}
	return nil
}
func validateDeletionAssessmentReady(status *engineCleanupState, policy string, now time.Time) (string, error) {
	if status == nil || status.Task.Status != "success" {
		return "", ErrDeletionAssessmentPending
	}
	if status.Confirmation.Phase != "preflight" || status.Confirmation.ExternalArtifactPolicy != policy {
		return "", ErrDeletionAssessmentInvalid
	}
	if status.Task.CreatedAt.IsZero() || now.Before(status.Task.CreatedAt) || now.Sub(status.Task.CreatedAt) > 10*time.Minute {
		return "", ErrDeletionAssessmentExpired
	}
	impact, digest, err := validatedDeletionImpact(status)
	if err != nil {
		return "", err
	}
	if impact.Running > 0 {
		return "", ErrDeletionRunningExecutions
	}
	return digest, nil
}
func validatedDeletionImpact(status *engineCleanupState) (events.CleanupImpactSummary, string, error) {
	if status == nil || status.Task.Status != "success" || status.Cutoff == nil || status.Cutoff.Status != "success" || len(status.Cutoff.Missing) != 0 || len(status.Task.ExpectedModules) == 0 || len(status.Cutoff.Receipts) != len(status.Task.ExpectedModules) {
		return events.CleanupImpactSummary{}, "", ErrDeletionAssessmentPending
	}
	expected := map[string]bool{}
	for _, m := range status.Task.ExpectedModules {
		expected[m] = true
	}
	for _, r := range status.Cutoff.Receipts {
		if !expected[r.Module] || r.Status != events.CleanupResultSuccess || !events.CleanupDigestValid(r.ImpactDigest) {
			return events.CleanupImpactSummary{}, "", ErrDeletionAssessmentInvalid
		}
		delete(expected, r.Module)
	}
	_, impact, digest, err := cleanupReceiptSummary(status.Cutoff.Receipts)
	return impact, digest, err
}

// continueDeletion performs one bounded observation/transition, never waits
// for an Owner and never retries a terminal failure.
func (s *EngineService) continueDeletion(ctx context.Context, engineID uint, scanTaskID string) {
	engine, err := s.repo.GetByID(engineID)
	if err != nil || engine.TenantID == nil || engine.DeletionRequestedBy == nil || engine.LifecycleState != models.EngineLifecycleDeleting || engine.DeletionScanTaskID == nil || *engine.DeletionScanTaskID != scanTaskID || engine.DeletionError != "" {
		return
	}
	executeID := ""
	if engine.DeletionExecuteTaskID != nil {
		executeID = *engine.DeletionExecuteTaskID
	}
	if executeID == "" {
		scan, err := s.cleanup.engineStatus(ctx, scanTaskID, *engine.TenantID, *engine.DeletionRequestedBy, engineID)
		if err != nil {
			return
		}
		if scan.Task.Status == "pending" || scan.Task.Status == "running" {
			return
		}
		if _, _, err := validatedDeletionImpact(scan); err != nil {
			s.setDeletionError(engineID, scanTaskID, "cleanup_scan_incomplete_or_failed")
			return
		}
		executeID, err = s.cleanup.createEngineExecute(ctx, engineID, scanTaskID)
		if err != nil {
			s.setDeletionError(engineID, scanTaskID, "cleanup_execution_rejected")
			return
		}
	}
	result, err := s.cleanup.engineStatus(ctx, executeID, *engine.TenantID, *engine.DeletionRequestedBy, engineID)
	if err != nil {
		return
	}
	if result.Task.Status == "pending" || result.Task.Status == "running" {
		return
	}
	if _, _, err := validatedDeletionImpact(result); err != nil {
		s.setDeletionError(engineID, scanTaskID, "cleanup_execution_incomplete_or_failed")
		return
	}
	current, err := s.repo.GetByID(engineID)
	if err != nil || current.LifecycleState != models.EngineLifecycleDeleting || current.DeletionScanTaskID == nil || *current.DeletionScanTaskID != scanTaskID {
		return
	}
	now := time.Now()
	current.LifecycleState = models.EngineLifecycleDeleted
	current.ConnectionStatus = models.EngineConnectionUnknown
	current.LastCheckAt = nil
	current.CheckMessage = ""
	current.ConnectionInfo = s.scrubSensitiveConnectionInfo(current.EngineType, current.ConnectionInfo)
	current.DeletedAt = &now
	current.DeletedBy = current.DeletionRequestedBy
	current.DeletionError = ""
	if err := s.persistEngine(current); err != nil {
		s.setDeletionError(engineID, scanTaskID, "engine_deletion_finalize_failed")
		return
	}
	if s.eventPublisher != nil {
		_ = s.eventPublisher.PublishEngineChange(ctx, engineID, events.ActionDelete)
	}
}

func (s *EngineService) Restore(id, tenantID, actorID uint, req *models.EngineRestoreRequest) (*models.Engine, error) {
	if req == nil || req.Version < 1 {
		return nil, ErrEngineVersionConflict
	}
	engine, err := s.repo.GetByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResourceNotFound
		}
		return nil, err
	}
	if err := s.authorizeResourceAccess(engine, tenantID); err != nil {
		return nil, err
	}
	if engine.IsBuiltin {
		return nil, ErrBuiltinResourceImmutable
	}
	if isDorisReplica(engine.EngineType, req.ConnectionInfo) || (IsDorisReplica(engine) && req.ConnectionInfo == nil) {
		return nil, ErrDorisReplica
	}
	reqCopy := *req
	reqCopy.ConnectionInfo = maps.Clone(req.ConnectionInfo)
	preserveReplica(engine.EngineType, engine.ConnectionInfo, reqCopy.ConnectionInfo)
	req = &reqCopy
	if IsDorisReplica(engine) && (validateReplicaAccount(req.ConnectionInfo) != nil || req.ConnectionInfo["database"] != engine.ConnectionInfo["database"]) {
		return nil, ErrDorisReplica
	}
	if engine.LifecycleState != models.EngineLifecycleDeleted {
		return nil, fmt.Errorf("%w: 只有 deleted 引擎可以恢复", ErrInvalidEngineLifecycle)
	}
	if engine.Version != req.Version {
		return nil, ErrEngineVersionConflict
	}
	if s.usesPluginCapabilities(engine.EngineType) {
		if err := engineplugin.ValidateConnectionInfo(engine.EngineType, engineplugin.ConnectionInfo(req.ConnectionInfo)); err != nil {
			return nil, err
		}
	}
	identityKey, err := buildConnectionIdentityKey(engine.EngineType, req.ConnectionInfo)
	if err != nil {
		return nil, err
	}
	sameAddress, err := sameConnectionIdentityKey(engine.IdentityKey, identityKey)
	if err != nil {
		return nil, err
	}
	if !sameAddress && !req.ConfirmSameEngine {
		return nil, ErrEngineRelocationUnconfirmed
	}
	if existing, findErr := s.repo.FindByIdentityKey(engine.EngineType, engine.TenantID, identityKey); findErr == nil && existing.ID != engine.ID {
		return nil, ErrEngineAddressConflict
	} else if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
		return nil, findErr
	}
	encryptedConnInfo, err := s.encryptConnectionInfoForStorage(engine.EngineType, req.ConnectionInfo)
	if err != nil {
		return nil, fmt.Errorf("加密连接信息失败: %w", err)
	}
	engine.Name = strings.TrimSpace(req.Name)
	engine.Description = req.Description
	engine.ConnectionInfo = encryptedConnInfo
	engine.IdentityKey = identityKey
	engine.Capabilities = req.Capabilities
	if err := s.prepareEngineCapabilities(engine); err != nil {
		return nil, err
	}
	now := time.Now()
	engine.LifecycleState = models.EngineLifecycleActive
	engine.ConnectionStatus = models.EngineConnectionUnknown
	engine.LastCheckAt = nil
	engine.CheckMessage = ""
	engine.DeletionScanTaskID = nil
	engine.DeletionExecuteTaskID = nil
	engine.DeletionError = ""
	engine.ConnectionVersion = engine.Version + 1
	engine.RestoredAt = &now
	engine.RestoredBy = &actorID
	if err := s.persistEngine(engine); err != nil {
		if existing, findErr := s.repo.FindByIdentityKey(engine.EngineType, engine.TenantID, identityKey); findErr == nil && existing.ID != engine.ID {
			return nil, ErrEngineAddressConflict
		}
		return nil, err
	}
	if s.eventPublisher != nil {
		_ = s.eventPublisher.PublishEngineChange(context.Background(), engine.ID, events.ActionUpdate)
	}
	go s.CheckAndUpdateConnectionStatus(engine.ID)
	return s.sanitizeResource(engine), nil
}

func (s *EngineService) scrubSensitiveConnectionInfo(engineType string, connInfo models.ConnectionInfo) models.ConnectionInfo {
	if connInfo == nil {
		return models.ConnectionInfo{}
	}
	scrubbed := make(models.ConnectionInfo, len(connInfo))
	for field, value := range connInfo {
		if s.isSensitiveField(engineType, field) {
			continue
		}
		scrubbed[field] = value
	}
	return scrubbed
}

func (s *EngineService) setDeletionError(engineID uint, scanTaskID, message string) {
	engine, err := s.repo.GetByID(engineID)
	if err != nil || engine.DeletionScanTaskID == nil || *engine.DeletionScanTaskID != scanTaskID {
		return
	}
	engine.DeletionError = strings.TrimSpace(message)
	_ = s.persistEngine(engine)
}

func valueOrZero(value *uint) uint {
	if value == nil {
		return 0
	}
	return *value
}

// RunDeletionSupervisor resumes only durable scan/execute identities. Each
// tick is bounded and shutdown joins the current tick; no per-request goroutine.
func (s *EngineService) RunDeletionSupervisor(ctx context.Context) {
	var after uint
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		engines, err := s.repo.ListDeleting(ctx, after)
		if err == nil && len(engines) == 0 {
			after = 0
		}
		if err == nil {
			for _, e := range engines {
				after = e.ID
				if ctx.Err() != nil {
					return
				}
				if e.DeletionScanTaskID != nil {
					s.continueDeletion(ctx, e.ID, *e.DeletionScanTaskID)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// ListInternal 内部服务调用的资源列表查询（不做租户权限检查）
func (s *EngineService) ListInternal(engineType string, tenantID uint) ([]models.Engine, error) {
	var engines []models.Engine
	var err error

	if tenantID > 0 {
		// 按租户过滤
		engines, _, err = s.repo.ListByTenant(tenantID, 0, 9999, engineType)
	} else {
		// 返回所有资源
		engines, _, err = s.repo.List(0, 9999, engineType)
	}

	if err != nil {
		return nil, err
	}

	engines = slices.DeleteFunc(engines, func(e models.Engine) bool { return isDorisReplica(e.EngineType, e.ConnectionInfo) })
	// 解密所有资源的敏感字段
	for i := range engines {
		decryptedConnInfo, err := s.decryptStoredConnectionInfo(engines[i].EngineType, engines[i].ConnectionInfo)
		if err != nil {
			return nil, fmt.Errorf("解密资源 %d 连接信息失败: %w", engines[i].ID, err)
		}
		engines[i].ConnectionInfo = decryptedConnInfo
	}

	return engines, nil
}

// ListInternalWithCapability 按能力过滤资源（用于内部服务调用）
func (s *EngineService) ListInternalWithCapability(tenantID uint, filter engineselection.CapabilityFilter) ([]models.Engine, error) {
	// 1. 先获取所有资源（可以按租户过滤）
	allResources, err := s.ListInternal("", tenantID)
	if err != nil {
		return nil, err
	}

	// 2. 空过滤器返回所有资源
	if len(filter.StorageTypes) == 0 {
		return allResources, nil
	}

	// 3. 使用通用过滤器进行能力匹配
	return engineselection.FilterEnginesByCapability(allResources, filter), nil
}

// GetByIDInternal 内部服务直接访问资源详情（返回解密信息）
func (s *EngineService) GetByIDInternal(id uint) (*models.Engine, error) {
	engine, err := s.repo.GetByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResourceNotFound
		}
		return nil, err
	}

	if isDorisReplica(engine.EngineType, engine.ConnectionInfo) {
		return nil, ErrResourceForbidden
	}
	decryptedConnInfo, err := s.decryptStoredConnectionInfo(engine.EngineType, engine.ConnectionInfo)
	if err != nil {
		return nil, fmt.Errorf("解密连接信息失败: %w", err)
	}

	engineCopy := *engine
	engineCopy.ConnectionInfo = decryptedConnInfo
	return &engineCopy, nil
}

// GetForConnection excludes sealed replicas from ordinary credential consumers.
func (s *EngineService) GetForConnection(id, tenantID uint) (*models.Engine, error) {
	return s.connection(id, tenantID, false)
}

func (s *EngineService) connection(id, tenantID uint, probe bool) (*models.Engine, error) {
	engine, err := s.repo.GetByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResourceNotFound
		}
		return nil, err
	}

	if err := s.authorizeResourceAccess(engine, tenantID); err != nil {
		return nil, err
	}
	if engine.LifecycleState == models.EngineLifecycleDeleting {
		return nil, ErrEngineDeleting
	}
	if engine.LifecycleState == models.EngineLifecycleDeleted {
		return nil, ErrEngineDeleted
	}

	if !probe && IsDorisReplica(engine) {
		return nil, ErrResourceForbidden
	}
	decryptedConnInfo, err := s.decryptStoredConnectionInfo(engine.EngineType, engine.ConnectionInfo)
	if err != nil {
		return nil, fmt.Errorf("解密连接信息失败: %w", err)
	}

	engineCopy := *engine
	engineCopy.ConnectionInfo = decryptedConnInfo
	return &engineCopy, nil
}

func projectMapPublisher(kind string) bool {
	kind = strings.ToLower(strings.TrimSpace(kind))
	return kind == iserver.Type || kind == geoserver.Type || kind == mapserver.Type
}

// GetForServiceDetail limits publishing and catalog credentials to their consuming module.
func (s *EngineService) GetForServiceDetail(ctx context.Context, id, tenant uint, clientID string) (*models.Engine, error) {
	engine, err := s.GetForConnection(id, tenant)
	if err != nil {
		return nil, err
	}
	if (engine.EngineType == icebergrest.Type && clientID != "addp-meta") || (projectMapPublisher(engine.EngineType) && clientID != "addp-service") {
		return s.sanitizeResource(engine), nil
	}
	if clientID == "addp-meta" {
		if err := s.repo.PopulateCatalogWarehouses(ctx, engine); err != nil {
			return nil, err
		}
	}
	return engine, nil
}

// GetForExecution returns decrypted connection information only for an active,
// currently online engine inside the already-authorized execution tenant boundary.
func (s *EngineService) GetForExecution(id, tenantID uint) (*models.Engine, error) {
	engine, err := s.GetForConnection(id, tenantID)
	if err != nil {
		return nil, err
	}
	if engine.EngineType == icebergrest.Type || projectMapPublisher(engine.EngineType) || !engineselection.IsAvailable(engine) {
		return nil, ErrResourceForbidden
	}
	return engine, nil
}

// BuildConnectionTestEngine 返回带解密连接信息的资源副本，并用可选的当前表单配置覆盖。
// 用于编辑弹窗测试未保存的配置，同时复用已有资源的权限、类型与状态更新链路。
func (s *EngineService) BuildConnectionTestEngine(id, tenantID uint, override *models.ConnectionInfo) (*models.Engine, error) {
	engine, err := s.connection(id, tenantID, true)
	if err != nil {
		return nil, err
	}

	if override != nil {
		mergedConnInfo := s.mergePlainConnectionInfo(engine.EngineType, engine.ConnectionInfo, *override)
		if IsDorisReplica(engine) {
			if validateReplicaAccount(mergedConnInfo) != nil {
				return nil, ErrDorisReplica
			}
			before, _ := buildConnectionIdentityKey(engine.EngineType, engine.ConnectionInfo)
			after, err := buildConnectionIdentityKey(engine.EngineType, mergedConnInfo)
			same, compareErr := sameConnectionIdentityKey(before, after)
			if err != nil || compareErr != nil || !same {
				return nil, ErrDorisReplica
			}
		}
		engine.ConnectionInfo = s.stripConnectionInfoMetaFields(mergedConnInfo)
	}

	return engine, nil
}

// mergePlainConnectionInfo 合并两份明文连接信息，识别前端掩码占位并保留原始敏感值。
// 调用方必须先把数据库中的连接信息解密，避免在合并阶段混用密文和明文。
func (s *EngineService) mergePlainConnectionInfo(engineType string, original, updated models.ConnectionInfo) models.ConnectionInfo {
	merged := make(models.ConnectionInfo)

	// 只继承当前连接契约仍声明的字段；显式提交的非法字段留给插件拒绝。
	for k, v := range s.projectDeclaredConnectionInfo(engineType, original) {
		if s.isConnectionInfoMetaField(k) {
			continue
		}
		merged[k] = v
	}

	preserveReplica(engineType, original, merged)
	// 再合并更新字段，对于敏感字段，需要判断是否仍为掩码占位
	for k, v := range updated {
		if s.isConnectionInfoMetaField(k) {
			continue
		}

		if !s.isSensitiveField(engineType, k) {
			merged[k] = v
			continue
		}

		strVal, ok := v.(string)
		if !ok {
			merged[k] = v
			continue
		}

		currentPlain, _ := merged[k].(string)
		if s.isMaskedPlaceholder(strVal, currentPlain) {
			// 输入仍为掩码，占位符情况下保持原始明文
			continue
		}

		merged[k] = strVal
	}

	// A saved GIS publisher account belongs to its endpoint. A connection test or
	// instance move to another endpoint requires a newly supplied password.
	if projectMapPublisher(engineType) {
		before := engineplugin.NormalizeConnectionIdentityValue("base_url", engineplugin.ConnectionInfo(original), nil)
		after := engineplugin.NormalizeConnectionIdentityValue("base_url", engineplugin.ConnectionInfo(merged), nil)
		password, _ := updated["password"].(string)
		saved, _ := original["password"].(string)
		if before != after && (password == "" || s.isMaskedPlaceholder(password, saved)) {
			delete(merged, "password")
		}
	}

	return merged
}

// sameConnectionIdentityKey compares the persisted JSONB object, independent of
// PostgreSQL's text formatting and key order. Invalid stored identities fail closed.
func sameConnectionIdentityKey(left, right models.JSONString) (bool, error) {
	var before, after map[string]string
	if err := json.Unmarshal([]byte(left), &before); err != nil || len(before) == 0 {
		return false, errors.New("invalid stored engine connection identity")
	}
	if err := json.Unmarshal([]byte(right), &after); err != nil || len(after) == 0 {
		return false, errors.New("invalid proposed engine connection identity")
	}
	return maps.Equal(before, after), nil
}

func buildConnectionIdentityKey(engineType string, connInfo models.ConnectionInfo) (models.JSONString, error) {
	if err := engineplugin.ValidateSharedSQLPoolSettings(engineType, engineplugin.ConnectionInfo(connInfo)); err != nil {
		return "", err
	}
	identityKey, err := engineplugin.BuildConnectionIdentityKey(engineType, engineplugin.ConnectionInfo(connInfo))
	if err != nil {
		return "", err
	}
	return models.JSONString(identityKey), nil
}

func (s *EngineService) stripConnectionInfoMetaFields(connInfo models.ConnectionInfo) models.ConnectionInfo {
	cleaned := make(models.ConnectionInfo)
	for k, v := range connInfo {
		if s.isConnectionInfoMetaField(k) {
			continue
		}
		cleaned[k] = v
	}
	return cleaned
}

func (s *EngineService) isConnectionInfoMetaField(field string) bool {
	return strings.HasPrefix(field, "_")
}

// isMaskedPlaceholder 判断用户输入是否为掩码占位，而非真实敏感值
func (s *EngineService) isMaskedPlaceholder(value string, originalPlain string) bool {
	if value == "" {
		return false
	}

	if value == "******" || value == "****" || isAllAsterisks(value) {
		return true
	}

	if strings.Count(value, "*") >= 4 {
		masked := maskWithAsterisks(originalPlain)
		if masked == value && masked != originalPlain {
			return true
		}
	}

	return false
}

func isAllAsterisks(value string) bool {
	if value == "" {
		return false
	}
	for _, ch := range value {
		if ch != '*' {
			return false
		}
	}
	return true
}

func maskWithAsterisks(plain string) string {
	if plain == "" {
		return ""
	}
	if len(plain) <= 4 {
		return "****"
	}
	return plain[:4] + "****" + plain[len(plain)-4:]
}

// encryptConnectionInfoForStorage 加密即将持久化的明文连接信息中的敏感字段。
func (s *EngineService) encryptConnectionInfoForStorage(engineType string, connInfo models.ConnectionInfo) (models.ConnectionInfo, error) {
	encrypted := make(models.ConnectionInfo)
	for k, v := range connInfo {
		encrypted[k] = v
	}

	for field := range s.sensitiveFieldsForEngine(engineType) {
		if val, exists := connInfo[field]; exists {
			if strVal, ok := val.(string); ok && strVal != "" {
				encryptedVal, err := secretcipher.Encrypt(strVal, s.encryptionKey)
				if err != nil {
					return nil, fmt.Errorf("加密字段 %s 失败: %w", field, err)
				}
				encrypted[field] = encryptedVal
			}
		}
	}

	return encrypted, nil
}

// decryptStoredConnectionInfo 解密从数据库读取的连接信息中的敏感字段。
func (s *EngineService) decryptStoredConnectionInfo(engineType string, connInfo models.ConnectionInfo) (models.ConnectionInfo, error) {
	decrypted := make(models.ConnectionInfo)
	for k, v := range connInfo {
		decrypted[k] = v
	}

	for field := range s.sensitiveFieldsForEngine(engineType) {
		if val, exists := connInfo[field]; exists {
			if strVal, ok := val.(string); ok && strVal != "" {
				decryptedVal, err := secretcipher.Decrypt(strVal, s.encryptionKey)
				if err != nil {
					return nil, fmt.Errorf("解密字段 %s 失败: %w", field, err)
				}
				decrypted[field] = decryptedVal
			}
		}
	}

	return decrypted, nil
}

// projectDeclaredConnectionInfo is the user-facing counterpart of the shared
// ConnectionSpec form. It does not mutate stored configuration or service access.
func (s *EngineService) projectDeclaredConnectionInfo(engineType string, info models.ConnectionInfo) models.ConnectionInfo {
	provider, err := engineplugin.Get(strings.TrimSpace(engineType))
	if err != nil {
		return info
	}
	declared, ok := provider.(engineplugin.ConnectionSpecProvider)
	if !ok {
		return info
	} // Extension runtime protocols own their connection contract.
	projected := make(models.ConnectionInfo)
	for _, field := range declared.ConnectionSpec().Fields {
		if value, exists := info[field.Key]; exists {
			projected[field.Key] = value
		}
	}
	return projected
}

func (s *EngineService) maskSensitiveFields(engineType string, connInfo models.ConnectionInfo) models.ConnectionInfo {
	if connInfo == nil {
		return nil
	}

	masked := make(models.ConnectionInfo)
	for k, v := range s.projectDeclaredConnectionInfo(engineType, connInfo) {
		if s.isSensitiveField(engineType, k) && v != nil {
			masked[k] = "******"
			continue
		}
		masked[k] = v
	}
	return masked
}

func (s *EngineService) sanitizeResource(engine *models.Engine) *models.Engine {
	if engine == nil {
		return nil
	}

	copyResource := *engine
	copyResource.ConnectionInfo = s.maskSensitiveFields(engine.EngineType, engine.ConnectionInfo)
	preserveReplica(engine.EngineType, engine.ConnectionInfo, copyResource.ConnectionInfo)
	return &copyResource
}

func (s *EngineService) authorizeResourceAccess(engine *models.Engine, tenantID uint) error {
	// 内置引擎对所有租户可见和可用
	if engine.IsBuiltin {
		return nil
	}

	// 检查用户和资源是否都有租户ID
	if tenantID == 0 || engine.TenantID == nil {
		return ErrResourceForbidden
	}

	// 比较租户ID
	if tenantID != *engine.TenantID {
		return ErrResourceForbidden
	}

	return nil
}

func (s *EngineService) sensitiveFieldsForEngine(engineType string) map[string]struct{} {
	provider, err := engineplugin.Get(strings.TrimSpace(engineType))
	if err != nil {
		return nil
	}
	connectionProvider, ok := provider.(engineplugin.ConnectionSpecProvider)
	if !ok {
		return nil
	}
	sensitiveFields := connectionProvider.ConnectionSpec().SensitiveFields()
	fields := make(map[string]struct{}, len(sensitiveFields))
	for _, field := range sensitiveFields {
		field = strings.TrimSpace(field)
		if field != "" {
			fields[field] = struct{}{}
		}
	}
	return fields
}

func (s *EngineService) isSensitiveField(engineType, field string) bool {
	_, ok := s.sensitiveFieldsForEngine(engineType)[field]
	return ok
}

// validateCapabilities 验证引擎能力声明的有效性
func (s *EngineService) validateCapabilities(capabilitiesPtr *models.JSONString) error {
	_, err := s.parseCapabilities(capabilitiesPtr)
	return err
}

func (s *EngineService) validateCapabilitiesForEngine(engineType string, capabilitiesPtr *models.JSONString) error {
	structured, err := s.parseCapabilities(capabilitiesPtr)
	if err != nil {
		return err
	}
	engineTypeLower := strings.ToLower(strings.TrimSpace(engineType))
	if structured.EngineType != engineTypeLower {
		return fmt.Errorf("结构化能力声明 engine_type 必须为 %s", engineTypeLower)
	}
	return nil
}

func (s *EngineService) parseCapabilities(capabilitiesPtr *models.JSONString) (*engineplugin.EngineCapabilities, error) {
	if capabilitiesPtr == nil || *capabilitiesPtr == "" {
		return nil, nil // 空能力声明是允许的
	}

	structured, err := engineplugin.ParseEngineCapabilities(string(*capabilitiesPtr))
	if err != nil {
		return nil, fmt.Errorf("能力声明 JSON 格式错误: %w", err)
	}
	if structured == nil {
		return nil, fmt.Errorf("能力声明不能为空")
	}
	if structured.SchemaVersion != engineplugin.CapabilitiesSchemaVersion {
		return nil, fmt.Errorf("结构化能力声明 schema_version 必须为 %s", engineplugin.CapabilitiesSchemaVersion)
	}
	if structured.EngineType == "" {
		return nil, fmt.Errorf("结构化能力声明必须包含 engine_type")
	}

	return structured, nil
}

func toJSONStringPtr(value string) *models.JSONString {
	jsonValue := models.JSONString(value)
	return &jsonValue
}

// pluginCapabilities 返回内置插件声明的标准 capabilities。
func (s *EngineService) pluginCapabilities(engineType string) (string, error) {
	capabilities, err := dbbridge.GenerateCapabilities(engineType)
	if err == nil {
		return capabilities, nil
	}
	return "", err
}

func (s *EngineService) validateSystemEngineType(engineType string, capabilities *models.JSONString) error {
	engineTypeLower := strings.ToLower(strings.TrimSpace(engineType))
	if _, disallowed := disallowedSystemEngineTypes[engineTypeLower]; disallowed {
		return fmt.Errorf("%w: %s 是 Transfer 本地文件连接器，不能注册到 System 统一引擎表", ErrUnsupportedEngineType, engineTypeLower)
	}

	if capabilities != nil && *capabilities != "" {
		return s.validateCapabilitiesForEngine(engineTypeLower, capabilities)
	}

	generatedCapabilities, err := s.pluginCapabilities(engineTypeLower)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrUnsupportedEngineType, engineTypeLower)
	}
	if err := s.validateCapabilitiesForEngine(engineTypeLower, toJSONStringPtr(generatedCapabilities)); err != nil {
		return fmt.Errorf("引擎类型 %s 能力声明无效: %w", engineTypeLower, err)
	}
	return nil
}

func (s *EngineService) ValidateSystemEngineType(engineType string) error {
	return s.validateSystemEngineType(engineType, nil)
}

func (s *EngineService) ValidateSystemEngineRegistration(engineType string, capabilities *models.JSONString) error {
	if engineType != AIWorkflowType {
		return s.validateSystemEngineType(engineType, capabilities)
	}
	caps, err := s.parseCapabilities(capabilities)
	if err != nil {
		return err
	}
	if caps == nil || caps.EngineType != engineType || caps.EngineFamily != "workflow" || caps.Storage != nil || caps.Serving != nil ||
		caps.Compute == nil || caps.Compute.Query != nil || caps.Compute.Script != nil || caps.Compute.Inference != nil {
		return ErrUnsupportedEngineType
	}
	workflow := caps.Compute.Workflow
	if workflow == nil || !workflow.Supported || !workflow.DynamicOperators || workflow.RuntimeAPI != engineplugin.WorkflowRuntimeAPIAddpV1 {
		return ErrUnsupportedEngineType
	}
	return nil
}

func (s *EngineService) shouldRefreshCapabilities(capabilities *models.JSONString) bool {
	if capabilities == nil || *capabilities == "" {
		return true
	}
	return s.validateCapabilities(capabilities) != nil
}

// CheckAndUpdateConnectionStatus 检测并更新资源连接状态（同步）
// 返回true表示在线，false表示离线
// 用于启动时的健康检查和用户手动测试连接
func (s *EngineService) CheckAndUpdateConnectionStatus(engineID uint) bool {
	online, runtimeOnline := s.probeAndRecordConnection(engineID, true)
	if runtimeOnline {
		if err := s.reconcileSpatialWorkspaceRuntimeBindings(context.Background()); err != nil {
			logger.L().Error("协调空间工作区绑定失败", "error", err)
		}
	}
	return online
}

// Only an accepted observation of a workflow runtime can trigger reconciliation.
func (s *EngineService) probeAndRecordConnection(engineID uint, forceCapabilityRefresh bool) (online, runtimeOnline bool) {
	// 1. 获取资源
	engine, err := s.repo.GetByID(engineID)
	if err != nil {
		fmt.Printf("[ConnectionCheck] ❌ 获取资源失败: %v\n", err)
		s.updateConnectionStatus(engineID, "unknown", fmt.Sprintf("获取资源失败: %v", err))
		return false, false
	}

	// A scheduled engine may have been disabled or deleted since the ID snapshot.
	if !forceCapabilityRefresh && engine.LifecycleState != models.EngineLifecycleActive {
		return false, false
	}

	if engine.EngineType == external.RuntimeEngineType {
		return s.checkFormatRuntime(engine), false
	}
	// 2. 跳过模块 API 类型资源（api.xxx）的连接检测。
	// 这类记录不属于外部数据/计算引擎，不能通过 EnginePlugin 做连接检测。
	if strings.HasPrefix(engine.EngineType, "api.") {
		s.updateConnectionStatusForAddress(engineID, &engine.IdentityKey, "unknown", "API类型资源不支持自动连接检测", "")
		return false, false
	}

	// 3. 解密连接信息
	decryptedConnInfo, err := s.decryptStoredConnectionInfo(engine.EngineType, engine.ConnectionInfo)
	if err != nil {
		fmt.Printf("[ConnectionCheck] ❌ 解密连接信息失败: %v\n", err)
		s.updateConnectionStatusForAddress(engineID, &engine.IdentityKey, "unknown", fmt.Sprintf("解密连接信息失败: %v", err), "")
		return false, false
	}
	engine.ConnectionInfo = decryptedConnInfo

	// 4. 测试连接
	probe, err := probeStorageEngineConnection(engine)

	// 5. 更新状态
	if err != nil {
		fmt.Printf("[ConnectionCheck] ❌ 连接测试失败: %v\n", err)
		s.updateConnectionStatusForAddress(engineID, &engine.IdentityKey, "offline", err.Error(), "")
		return false, false
	}

	checkMessage := s.successfulProbeMessage(engine, forceCapabilityRefresh || engine.ConnectionStatus != models.EngineConnectionOnline)
	runtimeOnline, err = s.recordConnectionObservation(engineID, &engine.IdentityKey, models.EngineConnectionOnline, checkMessage, probe.ServerVersion)
	if err != nil {
		logger.L().Error("记录引擎连接观测失败", "engine_id", engineID, "error", err)
	}
	return true, runtimeOnline
}

// Static general plugins can change while an engine is already online. Comparing
// their declaration needs neither another database read nor a second native probe.
func (s *EngineService) successfulProbeMessage(engine *models.Engine, fullRefresh bool) string {
	if err := s.refreshEngineCapabilities(engine, fullRefresh); err != nil {
		logger.L().Warn("能力刷新失败，保留最后一次成功结果", "engine_id", engine.ID, "error", err)
		return fmt.Sprintf("连接正常；能力刷新失败: %v", err)
	}
	return "连接正常"
}

// The probe carries the original version and decrypted connection. Persist only
// capabilities under that version so a concurrent edit wins and secrets stay out.
func (s *EngineService) refreshEngineCapabilities(engine *models.Engine, fullRefresh bool) error {
	if engine.LifecycleState != models.EngineLifecycleActive {
		return nil
	}
	if !engineplugin.Has(engine.EngineType) {
		if fullRefresh && s.shouldRefreshCapabilities(engine.Capabilities) {
			_, err := s.ensureCapabilitiesForEngine(engine.EngineType, engine.Capabilities)
			return err
		}
		return nil
	}
	if !fullRefresh {
		provider, err := engineplugin.Get(engine.EngineType)
		if err != nil {
			return err
		}
		if _, dynamic := provider.(engineplugin.InstanceCapabilitiesResolver); (dynamic && engine.EngineType != "doris") || provider.EngineOrigin() != "general" {
			return nil
		}
	}
	capabilities, err := s.resolveProbeCapabilities(engine)
	if err != nil {
		return err
	}
	candidate := *engine
	candidate.Capabilities = toJSONStringPtr(capabilities)
	if err := s.validateCapabilitiesForEngine(engine.EngineType, candidate.Capabilities); err != nil {
		return fmt.Errorf("能力声明验证失败: %w", err)
	}
	if engine.Capabilities != nil && capabilitiesJSONEqual(string(*engine.Capabilities), capabilities) {
		return nil
	}
	return s.persistCapabilities(&candidate)
}

// RecordSuccessfulConnectionTest applies the same lightweight check to a saved
// connection only. Test overrides never update registration or health.
func (s *EngineService) RecordSuccessfulConnectionTest(engine *models.Engine, serverVersion string) error {
	message := s.successfulProbeMessage(engine, false)
	return s.RecordConnectionStatusForAddress(engine.ID, engine.IdentityKey, models.EngineConnectionOnline, message, serverVersion)
}

// AsyncCheckConnection 异步检测资源连接状态（用于被动触发）
// 立即返回，不阻塞调用方
// 用于其他模块在连接失败时通知System刷新状态
func (s *EngineService) AsyncCheckConnection(engineID uint) error {
	// 验证资源存在
	if _, err := s.repo.GetByID(engineID); err != nil {
		return fmt.Errorf("资源不存在: %w", err)
	}

	// 后台异步检测
	go func() {
		s.CheckAndUpdateConnectionStatus(engineID)
	}()

	return nil
}

// updateConnectionStatus 内部方法：更新连接状态
func (s *EngineService) updateConnectionStatus(engineID uint, status, message string) error {
	return s.updateConnectionStatusForAddress(engineID, nil, status, message, "")
}

func (s *EngineService) updateConnectionStatusForAddress(engineID uint, addressKey *models.JSONString, status, message, serverVersion string) error {
	runtimeOnline, err := s.recordConnectionObservation(engineID, addressKey, status, message, serverVersion)
	if err != nil || !runtimeOnline {
		return err
	}
	return s.reconcileSpatialWorkspaceRuntimeBindings(context.Background())
}

func (s *EngineService) recordConnectionObservation(engineID uint, addressKey *models.JSONString, status, message, serverVersion string) (bool, error) {
	_, engine, err := s.repo.UpdateConnectionObservation(engineID, status, time.Now(), message, addressKey, serverVersion)
	if err != nil || engine == nil {
		return false, err
	}
	if _, err := s.workflowRuntimeProbeEngine(engine); err != nil {
		return false, nil
	}
	return true, nil
}

// reconcileSpatialWorkspaceRuntimeBindings 在 Workflow Runtime 可用后重算依赖它的空间工作区绑定。
// 它只基于已持久化的实例能力做协调，不重新连接所有存储引擎做实例能力探测。
func (s *EngineService) reconcileSpatialWorkspaceRuntimeBindings(ctx context.Context) error {
	if s.repo == nil {
		return nil
	}

	engines, err := s.repo.ListAll()
	if err != nil {
		return fmt.Errorf("列出引擎实例失败: %w", err)
	}
	for i := range engines {
		engine := &engines[i]
		if engine.LifecycleState != models.EngineLifecycleActive || engine.Capabilities == nil || strings.TrimSpace(string(*engine.Capabilities)) == "" {
			continue
		}

		current := string(*engine.Capabilities)
		enriched, err := s.enrichInstanceCapabilities(engine, current)
		if err != nil {
			return fmt.Errorf("协调引擎 %d 空间工作区绑定失败: %w", engine.ID, err)
		}
		if capabilitiesJSONEqual(current, enriched) {
			continue
		}

		capabilitiesJSON := toJSONStringPtr(enriched)
		if err := s.validateCapabilitiesForEngine(engine.EngineType, capabilitiesJSON); err != nil {
			return fmt.Errorf("协调引擎 %d 能力声明失败: %w", engine.ID, err)
		}
		engine.Capabilities = capabilitiesJSON
		if err := s.persistEngine(engine); err != nil {
			return fmt.Errorf("保存引擎 %d 空间工作区绑定失败: %w", engine.ID, err)
		}
		if s.eventPublisher != nil {
			_ = s.eventPublisher.PublishEngineChange(ctx, engine.ID, events.ActionUpdate)
		}
	}
	return nil
}

func capabilitiesJSONEqual(left, right string) bool {
	if left == right {
		return true
	}
	leftCapabilities, leftErr := engineplugin.ParseEngineCapabilities(left)
	rightCapabilities, rightErr := engineplugin.ParseEngineCapabilities(right)
	if leftErr != nil || rightErr != nil || leftCapabilities == nil || rightCapabilities == nil {
		return false
	}
	leftCanonical, leftErr := engineplugin.MarshalEngineCapabilities(*leftCapabilities)
	rightCanonical, rightErr := engineplugin.MarshalEngineCapabilities(*rightCapabilities)
	return leftErr == nil && rightErr == nil && leftCanonical == rightCanonical
}

// RecordConnectionStatus 记录 System 自身连接检测得到的资源连接状态。
func (s *EngineService) RecordConnectionStatus(engineID uint, status string, message string) error {
	return s.updateConnectionStatus(engineID, status, message)
}

// RecordConnectionStatusForAddress discards a probe result after the address changes.
func (s *EngineService) RecordConnectionStatusForAddress(engineID uint, addressKey models.JSONString, status, message, serverVersion string) error {
	return s.updateConnectionStatusForAddress(engineID, &addressKey, status, message, serverVersion)
}

// CreateEngine 创建引擎

func (s *EngineService) CreateEngine(engine *models.Engine) (*models.Engine, bool, error) {
	if engine == nil {
		return nil, false, errors.New("无效的引擎数据")
	}
	if strings.EqualFold(strings.TrimSpace(engine.EngineType), external.RuntimeEngineType) {
		return nil, false, ErrResourceForbidden
	}
	if isDorisReplica(engine.EngineType, engine.ConnectionInfo) || strings.EqualFold(strings.TrimSpace(engine.EngineType), icebergrest.Type) || projectMapPublisher(engine.EngineType) {
		return nil, false, ErrResourceForbidden
	}
	if strings.TrimSpace(engine.LifecycleState) == "" {
		engine.LifecycleState = models.EngineLifecycleActive
	}
	if strings.TrimSpace(engine.ExternalArtifactPolicy) == "" {
		engine.ExternalArtifactPolicy = models.ExternalArtifactPolicyDelete
	}
	identityKey, err := buildConnectionIdentityKey(engine.EngineType, engine.ConnectionInfo)
	if err != nil {
		return nil, false, err
	}
	if existing, findErr := s.repo.FindByIdentityKey(engine.EngineType, engine.TenantID, identityKey); findErr == nil {
		return s.refreshRuntimeRegistration(existing, engine)
	} else if !errors.Is(findErr, gorm.ErrRecordNotFound) {
		return nil, false, findErr
	}
	encryptedConnInfo, err := s.encryptConnectionInfoForStorage(engine.EngineType, engine.ConnectionInfo)
	if err != nil {
		return nil, false, err
	}
	engine.ConnectionInfo = encryptedConnInfo
	engine.IdentityKey = identityKey
	engine.Version = 1
	if err := s.prepareEngineCapabilities(engine); err != nil {
		return nil, false, err
	}
	if err := s.repo.Create(engine); err != nil {
		if existing, findErr := s.repo.FindByIdentityKey(engine.EngineType, engine.TenantID, identityKey); findErr == nil {
			return s.refreshRuntimeRegistration(existing, engine)
		}
		return nil, false, err
	}
	return engine, true, nil
}

const (
	AIWorkflowRegistrar = "addp-ai-workflow"
	AIWorkflowType      = "ai_workflow"
)

// WorkflowRegistrar identifies the platform client trusted to register a built-in workflow runtime.
func WorkflowRegistrar(engineType string) string {
	switch engineType {
	case AIWorkflowType:
		return AIWorkflowRegistrar
	case "spark_workflow":
		return "addp-spark"
	case "model3d_workflow":
		return "addp-model3d"
	case "geopython_workflow":
		return "addp-geopython"
	}
	return ""
}

// refreshRuntimeRegistration updates the runtime-owned declaration, not administrator-owned settings.
func (s *EngineService) refreshRuntimeRegistration(existing, submitted *models.Engine) (*models.Engine, bool, error) {
	if _, _, err := s.resolveIdempotentRegistration(existing); err != nil {
		return nil, false, err
	}
	candidate := *existing
	registrar := WorkflowRegistrar(existing.EngineType)
	if registrar != "" && (existing.IsBuiltin || submitted.IsBuiltin) {
		if !existing.IsBuiltin || !submitted.IsBuiltin || submitted.RuntimeRegistrar != registrar {
			return nil, false, ErrResourceForbidden
		}
		stored, err := engineplugin.RuntimeBaseURL(engineplugin.ConnectionInfo(existing.ConnectionInfo))
		offered, submittedErr := engineplugin.RuntimeBaseURL(engineplugin.ConnectionInfo(submitted.ConnectionInfo))
		if err != nil || submittedErr != nil || stored != offered {
			return nil, false, ErrEngineVersionConflict
		}
		candidate.RuntimeRegistrar = submitted.RuntimeRegistrar
	}
	candidate.Capabilities = submitted.Capabilities
	if err := s.prepareEngineCapabilities(&candidate); err != nil {
		return nil, false, err
	}
	current := ""
	if existing.Capabilities != nil {
		current = string(*existing.Capabilities)
	}
	if existing.RuntimeRegistrar == candidate.RuntimeRegistrar && capabilitiesJSONEqual(current, string(*candidate.Capabilities)) {
		return s.sanitizeResource(existing), false, nil
	}
	if err := s.persistCapabilities(&candidate); err != nil {
		return nil, false, err
	}
	return s.sanitizeResource(&candidate), false, nil
}

func (s *EngineService) persistCapabilities(engine *models.Engine) error {
	if err := s.repo.UpdateCapabilities(engine); err != nil {
		if errors.Is(err, repository.ErrEngineVersionConflict) {
			return ErrEngineVersionConflict
		}
		return err
	}
	if s.eventPublisher != nil {
		_ = s.eventPublisher.PublishEngineChange(context.Background(), engine.ID, events.ActionUpdate)
	}
	return nil
}

func (s *EngineService) prepareEngineCapabilities(engine *models.Engine) error {
	if engine == nil {
		return errors.New("无效的引擎数据")
	}
	capabilities, err := s.resolveCapabilitiesForEngine(engine)
	if err != nil {
		return err
	}
	engine.Capabilities = toJSONStringPtr(capabilities)
	if err := s.validateCapabilitiesForEngine(engine.EngineType, engine.Capabilities); err != nil {
		return fmt.Errorf("能力声明验证失败: %w", err)
	}
	return nil
}

func (s *EngineService) resolveCapabilitiesForEngine(engine *models.Engine) (string, error) {
	if engine == nil {
		return "", errors.New("无效的引擎数据")
	}
	engineTypeLower := strings.ToLower(strings.TrimSpace(engine.EngineType))
	if _, disallowed := disallowedSystemEngineTypes[engineTypeLower]; disallowed {
		return "", fmt.Errorf("%w: %s 是 Transfer 本地文件连接器，不能注册到 System 统一引擎表", ErrUnsupportedEngineType, engineTypeLower)
	}

	if s.usesPluginCapabilities(engineTypeLower) {
		probeEngine := *engine
		decryptedConnInfo, err := s.decryptStoredConnectionInfo(engine.EngineType, engine.ConnectionInfo)
		if err != nil {
			return "", fmt.Errorf("解密连接信息失败: %w", err)
		}
		probeEngine.EngineType = engineTypeLower
		probeEngine.ConnectionInfo = decryptedConnInfo
		return s.resolveProbeCapabilities(&probeEngine)
	}
	return s.ensureCapabilitiesForEngine(engineTypeLower, engine.Capabilities)
}

func (s *EngineService) resolveProbeCapabilities(engine *models.Engine) (string, error) {
	capabilities, err := dbbridge.GenerateResolvedCapabilities(context.Background(), engine)
	if err != nil {
		return "", err
	}
	return s.enrichInstanceCapabilities(engine, capabilities)
}

func (s *EngineService) ensureCapabilitiesForEngine(engineType string, submitted *models.JSONString) (string, error) {
	engineTypeLower := strings.ToLower(strings.TrimSpace(engineType))
	if _, disallowed := disallowedSystemEngineTypes[engineTypeLower]; disallowed {
		return "", fmt.Errorf("%w: %s 是 Transfer 本地文件连接器，不能注册到 System 统一引擎表", ErrUnsupportedEngineType, engineTypeLower)
	}

	if capabilities, err := s.pluginCapabilities(engineTypeLower); err == nil {
		return capabilities, nil
	}

	if submitted == nil || *submitted == "" {
		return "", fmt.Errorf("%w: %s", ErrUnsupportedEngineType, engineTypeLower)
	}
	if err := s.validateCapabilitiesForEngine(engineTypeLower, submitted); err != nil {
		return "", fmt.Errorf("能力声明验证失败: %w", err)
	}
	return string(*submitted), nil
}

func (s *EngineService) enrichInstanceCapabilities(engine *models.Engine, capabilitiesJSON string) (string, error) {
	if s.repo == nil || engine == nil || strings.TrimSpace(capabilitiesJSON) == "" {
		return capabilitiesJSON, nil
	}

	caps, err := engineplugin.ParseEngineCapabilities(capabilitiesJSON)
	if err != nil || caps == nil || caps.Extensions == nil {
		return capabilitiesJSON, nil
	}

	workspaces, err := engineplugin.SpatialWorkspacesFromExtensions(caps.Extensions)
	if err != nil || len(workspaces) == 0 {
		return capabilitiesJSON, nil
	}

	changed := false
	for i := range workspaces {
		ws := &workspaces[i]
		if strings.ToLower(strings.TrimSpace(ws.Ecosystem)) != "supermap" {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(ws.Kind))
		if kind != engineplugin.SpatialWorkspaceSuperMapSDXPostGIS &&
			kind != engineplugin.SpatialWorkspaceSuperMapSDXPostgreSQL {
			continue
		}
		ws.BoundRuntimeEngineID = nil
		if ws.State == engineplugin.SpatialWorkspaceStateDetected {
			ws.CanEnable = false
			if kind == engineplugin.SpatialWorkspaceSuperMapSDXPostgreSQL {
				if runtimeEngine, ok := s.firstAvailableDirectWorkflowRuntime(context.Background(), engine.TenantID, supermapworkflow.RequiredTableOperators()...); ok {
					ws.BoundRuntimeEngineID = &runtimeEngine.ID
					if caps.Storage != nil && caps.Storage.Store != nil {
						caps.Storage.Store.TableSpatialEncoding = &engineplugin.NativeTableSpatialEncodingCapability{
							GeometryReadEncodings:  []string{"ewkb"},
							GeometryWriteEncodings: []string{"ewkb"},
						}
					}
				}
			}
		} else {
			operatorName, ok := spatialWorkspaceEnableOperator(kind)
			if !ok {
				continue
			}
			runtimeEngine, hasRuntime := s.firstAvailableDirectWorkflowRuntime(context.Background(), engine.TenantID, operatorName)
			ws.CanEnable = ws.CanEnable && hasRuntime
			// SDX+ for PostGIS reuses PostgreSQL/PostGIS table access. Its
			// workflow runtime is only needed for the explicit enable action,
			// so do not persist a runtime binding. SDX+ for PostgreSQL owns a
			// private geometry encoding and must retain the exact runtime used
			// by Meta and Transfer table sessions.
			if hasRuntime && kind == engineplugin.SpatialWorkspaceSuperMapSDXPostgreSQL {
				ws.BoundRuntimeEngineID = &runtimeEngine.ID
			}
		}
		changed = true
	}

	if !changed {
		return capabilitiesJSON, nil
	}

	engineplugin.SetSpatialWorkspacesExtension(caps, workspaces)
	return engineplugin.MarshalEngineCapabilities(*caps)
}

func (s *EngineService) EnableSpatialWorkspace(ctx context.Context, id uint, ecosystem, kind string, tenantID uint) (*models.Engine, error) {
	engine, err := s.repo.GetByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrResourceNotFound
		}
		return nil, err
	}

	if err := s.authorizeResourceAccess(engine, tenantID); err != nil {
		return nil, err
	}

	caps, err := s.parseCapabilities(engine.Capabilities)
	if err != nil || caps == nil {
		return nil, ErrSpatialWorkspaceNotFound
	}

	workspaces, err := engineplugin.SpatialWorkspacesFromExtensions(caps.Extensions)
	if err != nil || len(workspaces) == 0 {
		return nil, ErrSpatialWorkspaceNotFound
	}

	targetIndex := -1
	for i := range workspaces {
		ws := workspaces[i]
		if !spatialWorkspaceMatches(ws, ecosystem, kind) {
			continue
		}
		targetIndex = i
		break
	}
	if targetIndex == -1 {
		return nil, ErrSpatialWorkspaceNotFound
	}

	target := workspaces[targetIndex]
	if !target.CanEnable || strings.EqualFold(strings.TrimSpace(target.State), engineplugin.SpatialWorkspaceStateDetected) {
		return nil, errors.New("当前空间工作区暂不可启用")
	}
	operatorName, ok := spatialWorkspaceEnableOperator(target.Kind)
	if !ok {
		return nil, ErrSpatialWorkspaceNotFound
	}

	var runtimeEngine *models.Engine
	if target.BoundRuntimeEngineID != nil && *target.BoundRuntimeEngineID > 0 {
		runtimeEngine, err = s.workflowRuntimeByIDForTenant(*target.BoundRuntimeEngineID, tenantID)
		if err != nil {
			return nil, err
		}
	} else if discovered, found := s.firstAvailableDirectWorkflowRuntime(ctx, engine.TenantID, operatorName); found {
		runtimeEngine = discovered
	} else {
		return nil, fmt.Errorf("没有提供 direct 算子 %s 的可用工作流运行时", operatorName)
	}

	decryptedConnInfo, err := s.decryptStoredConnectionInfo(engine.EngineType, engine.ConnectionInfo)
	if err != nil {
		return nil, fmt.Errorf("解密连接信息失败: %w", err)
	}

	invokeResult, err := dbbridge.InvokeOperator(ctx, runtimeEngine, operatorName, engineplugin.OperatorInvokeRequest{
		Params: map[string]interface{}{
			"connection_info": decryptedConnInfo,
			"alias":           engine.Name,
		},
	})
	if err != nil {
		return nil, err
	}
	if invokeResult != nil && invokeResult.Status != "" && invokeResult.Status != "success" {
		return nil, fmt.Errorf("SuperMap 空间工作区启用失败: %s", invokeResult.Error)
	}

	if err := s.prepareEngineCapabilities(engine); err != nil {
		return nil, err
	}
	if err := s.persistEngine(engine); err != nil {
		return nil, err
	}

	if s.eventPublisher != nil {
		_ = s.eventPublisher.PublishEngineChange(ctx, engine.ID, events.ActionUpdate)
	}

	return s.sanitizeResource(engine), nil
}

func spatialWorkspaceMatches(workspace engineplugin.SpatialWorkspaceFact, ecosystem, kind string) bool {
	return strings.EqualFold(strings.TrimSpace(workspace.Ecosystem), ecosystem) &&
		strings.EqualFold(strings.TrimSpace(workspace.Kind), kind)
}

func spatialWorkspaceEnableOperator(kind string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case engineplugin.SpatialWorkspaceSuperMapSDXPostGIS:
		return "datasource.enable_postgis", true
	case engineplugin.SpatialWorkspaceSuperMapSDXPostgreSQL:
		return "datasource.enable_postgresql", true
	default:
		return "", false
	}
}

func (s *EngineService) firstAvailableDirectWorkflowRuntime(ctx context.Context, tenantID *uint, operatorNames ...string) (*models.Engine, bool) {
	if s.repo == nil {
		return nil, false
	}

	var (
		engines []models.Engine
		err     error
	)
	if tenantID != nil {
		engines, _, err = s.repo.ListByTenant(*tenantID, 0, 1000, "")
	} else {
		engines, _, err = s.repo.List(0, 1000, "")
	}
	if err != nil || len(engines) == 0 {
		return nil, false
	}
	sort.SliceStable(engines, func(i, j int) bool {
		if engines[i].IsBuiltin != engines[j].IsBuiltin {
			return !engines[i].IsBuiltin
		}
		return engines[i].ID < engines[j].ID
	})
	for i := range engines {
		candidate, err := s.workflowRuntimeProbeEngine(&engines[i])
		if err != nil {
			continue
		}
		if err := dbbridge.RequireDirectWorkflowOperators(ctx, candidate, operatorNames...); err == nil {
			return candidate, true
		}
	}
	return nil, false
}

func (s *EngineService) workflowRuntimeByIDForTenant(id, tenantID uint) (*models.Engine, error) {
	runtimeEngine, err := s.repo.GetByID(id)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("绑定的工作流运行时不存在")
		}
		return nil, err
	}
	if runtimeEngine.LifecycleState != models.EngineLifecycleActive {
		return nil, errors.New("绑定的工作流运行时未启用")
	}
	if err := s.authorizeResourceAccess(runtimeEngine, tenantID); err != nil {
		return nil, errors.New("绑定的工作流运行时对当前租户不可见")
	}
	probeEngine, err := s.workflowRuntimeProbeEngine(runtimeEngine)
	if err != nil {
		return nil, fmt.Errorf("绑定的引擎不是有效的 addp.workflow/v1 运行时: %w", err)
	}
	return probeEngine, nil
}

func (s *EngineService) workflowRuntimeProbeEngine(engine *models.Engine) (*models.Engine, error) {
	if engine == nil || engine.Capabilities == nil || strings.TrimSpace(string(*engine.Capabilities)) == "" {
		return nil, errors.New("缺少工作流能力声明")
	}
	capabilities, err := engineplugin.ParseEngineCapabilities(string(*engine.Capabilities))
	if err != nil {
		return nil, err
	}
	if capabilities.Compute == nil || capabilities.Compute.Workflow == nil ||
		!capabilities.Compute.Workflow.Supported ||
		capabilities.Compute.Workflow.RuntimeAPI != engineplugin.WorkflowRuntimeAPIAddpV1 {
		return nil, errors.New("未声明 addp.workflow/v1 工作流能力")
	}
	probeEngine := *engine
	probeEngine.ConnectionInfo, err = s.decryptStoredConnectionInfo(engine.EngineType, engine.ConnectionInfo)
	if err != nil {
		return nil, fmt.Errorf("解密运行时连接信息失败: %w", err)
	}
	if _, err := dbbridge.WorkflowRuntimeProviderForEngine(&probeEngine); err != nil {
		return nil, err
	}
	return &probeEngine, nil
}

func (s *EngineService) usesPluginCapabilities(engineType string) bool {
	_, err := s.pluginCapabilities(strings.ToLower(strings.TrimSpace(engineType)))
	return err == nil
}

// GetForCleanupConnection is called only inside the independent System cleanup
// connection decision after IAM/P/C authorization. It is not a general Engine
// getter and is never registered as an Engine detail route.
func (s *EngineService) GetForCleanupConnection(ctx context.Context, tx *gorm.DB, id, tenantID uint) (*models.Engine, error) {
	if tx == nil || id == 0 || tenantID == 0 {
		return nil, commonapi.ErrBadRequest
	}
	item, err := repository.NewEngineRepository(tx).GetForCleanupConnection(ctx, id)
	if err != nil {
		return nil, err
	}
	if item.TenantID == nil || *item.TenantID != tenantID || item.IsBuiltin || isDorisReplica(item.EngineType, item.ConnectionInfo) || projectMapPublisher(item.EngineType) {
		return nil, commonapi.ErrForbidden
	}
	if item.LifecycleState != models.EngineLifecycleDeleting || item.ExternalArtifactPolicy != models.ExternalArtifactPolicyDelete {
		return nil, commonapi.ErrConflict
	}
	connection, err := s.decryptStoredConnectionInfo(item.EngineType, item.ConnectionInfo)
	if err != nil {
		return nil, commonapi.ErrInternalServerError
	}
	copy := *item
	copy.ConnectionInfo = connection
	return &copy, nil
}
