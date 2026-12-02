package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	engineselection "github.com/addp/common/engine/selection"
	"github.com/addp/common/federatedquery"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/protection"
	"github.com/google/uuid"
)

type FederatedQueryService struct {
	systemClient   *commonClient.SystemServiceClient
	catalog        *federatedquery.Catalog
	executeQuery   func(context.Context, uint, uint, uuid.UUID, int64, string, int, []uint) (*FederatedQueryResult, error)
	protectionGate interface {
		BeginUnresolvedRead(context.Context, uint) (func(), error)
	}
}

type FederatedQueryResult struct {
	Columns         []string                 `json:"columns"`
	Fields          []datatype.FieldInfo     `json:"fields"`
	Rows            []map[string]interface{} `json:"rows"`
	RowCount        int                      `json:"row_count"`
	ExecutionTimeMs int64                    `json:"execution_time_ms"`
}

func (s *FederatedQueryService) SetProtectionGate(gate interface {
	BeginUnresolvedRead(context.Context, uint) (func(), error)
}) {
	s.protectionGate = gate
}

type DataSource = federatedquery.Source
type TableRef = federatedquery.TableRef

func NewFederatedQueryService(systemClient *commonClient.SystemServiceClient, metaClient *commonClient.MetaClient) *FederatedQueryService {
	return &FederatedQueryService{
		systemClient: systemClient,
		catalog:      federatedquery.NewCatalog(systemClient, metaClient),
	}
}

func (s *FederatedQueryService) runtime(
	ctx context.Context, tenantID, runtimeEngineID uint,
) (*federatedquery.ExecutionBinding, plugin.FederatedQueryRuntimeProvider, error) {
	if s == nil {
		return nil, nil, fmt.Errorf("联邦查询服务未正确初始化")
	}
	return resolveFederatedRuntime(ctx, s.systemClient, tenantID, runtimeEngineID)
}

func resolveFederatedRuntime(ctx context.Context, systemClient *commonClient.SystemServiceClient, tenantID, runtimeEngineID uint) (*federatedquery.ExecutionBinding, plugin.FederatedQueryRuntimeProvider, error) {
	if systemClient == nil || tenantID == 0 || runtimeEngineID == 0 {
		return nil, nil, fmt.Errorf("联邦查询服务未正确初始化")
	}
	descriptor, err := systemClient.WithTenantID(tenantID).GetEngineRuntimeDescriptor(ctx, runtimeEngineID)
	if err != nil {
		return nil, nil, fmt.Errorf("获取联邦查询 Runtime 失败: %w", err)
	}
	if !engineselection.IsAvailableForComputeEntrypoint(descriptor.AsEngine(), "query") {
		return nil, nil, fmt.Errorf("联邦查询 Runtime 不可用")
	}
	enginePlugin, err := plugin.Get(descriptor.EngineType)
	if err != nil {
		return nil, nil, err
	}
	provider, ok := enginePlugin.(plugin.FederatedQueryRuntimeProvider)
	if !ok {
		return nil, nil, fmt.Errorf("引擎 %s 不支持联邦查询", descriptor.EngineType)
	}
	var candidates []commonModels.EngineRuntimeDescriptor
	caps, err := engineselection.ParseCapabilities(descriptor.Capabilities)
	if err != nil || caps == nil || caps.Compute == nil || caps.Compute.Query == nil || caps.Compute.Query.Federation == nil {
		return nil, nil, fmt.Errorf("联邦查询目标能力无效")
	}
	if caps.Compute.Query.Federation.RuntimeEngineType != "" {
		candidates, err = systemClient.WithTenantID(tenantID).ListEngineRuntimeDescriptors(ctx)
		if err != nil {
			return nil, nil, err
		}
	}
	binding, err := federatedquery.ResolveExecutionBinding(descriptor, candidates)
	if err != nil {
		return nil, nil, err
	}
	return binding, provider, nil
}

func (s *FederatedQueryService) IsRuntime(ctx context.Context, tenantID, engineID uint) bool {
	_, _, err := s.runtime(ctx, tenantID, engineID)
	return err == nil
}

func (s *FederatedQueryService) ReferencedEngineIDs(
	ctx context.Context, tenantID, runtimeEngineID uint, query string,
) ([]uint, error) {
	_, provider, err := s.runtime(ctx, tenantID, runtimeEngineID)
	if err != nil {
		return nil, err
	}
	ids, _, err := s.referencedSources(ctx, tenantID, runtimeEngineID, query, provider)
	return ids, err
}

func (s *FederatedQueryService) referencedSources(ctx context.Context, tenantID, runtimeEngineID uint, query string, provider plugin.FederatedQueryRuntimeProvider) ([]uint, *commonModels.EngineRuntimeDescriptor, error) {
	descriptors, err := s.systemClient.WithTenantID(tenantID).ListEngineRuntimeDescriptors(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("获取源引擎列表失败: %w", err)
	}
	candidates := make([]plugin.FederatedQuerySource, 0, len(descriptors))
	for _, descriptor := range descriptors {
		if descriptor.ID == runtimeEngineID || !engineselection.IsAvailableStorageEngine(descriptor.AsEngine()) {
			continue
		}
		candidates = append(candidates, plugin.FederatedQuerySource{
			ID: descriptor.ID, Name: descriptor.Name, EngineType: descriptor.EngineType,
			LifecycleState: descriptor.LifecycleState,
		})
	}
	ids := provider.ResolveSourceEngineIDs(query, candidates)
	if len(ids) == 0 {
		return nil, nil, fmt.Errorf("联邦查询必须引用至少一个当前可用的源引擎")
	}
	for i := range descriptors {
		if descriptors[i].EngineType == "iceberg_rest" && slices.Contains(ids, descriptors[i].ID) {
			if len(ids) != 1 {
				return nil, nil, plugin.ErrQueryReadSetUnresolved
			}
			return ids, &descriptors[i], nil
		}
	}
	return ids, nil, nil
}

// FreezeBinding resolves identities before enqueueing, without storing connections.
func (s *FederatedQueryService) FreezeBinding(ctx context.Context, tenantID, selectedID uint, query string) (*models.FederatedQueryBinding, error) {
	binding, provider, err := s.runtime(ctx, tenantID, selectedID)
	if err != nil {
		return nil, err
	}
	sources, native, err := s.referencedSources(ctx, tenantID, selectedID, query, provider)
	if err != nil {
		return nil, err
	}
	frozen := &models.FederatedQueryBinding{SchemaVersion: federatedBindingSchema, SelectedEngineID: selectedID, RuntimeEngineID: binding.Runtime.ID, Audience: binding.Audience, SourceEngineIDs: append([]uint(nil), sources...)}
	if native != nil {
		names, _, err := icebergQueryParts(query, binding.Audience)
		if err != nil || names[0] != federatedquery.SanitizeIdentifier(native.Name) {
			return nil, plugin.ErrQueryReadSetUnresolved
		}
		descriptor, err := s.systemClient.WithTenantID(tenantID).GetEngineRuntimeDescriptor(ctx, native.ID)
		if err != nil {
			return nil, err
		}
		if descriptor.Version <= 0 || descriptor.ID != native.ID || descriptor.EngineType != "iceberg_rest" || descriptor.Name != native.Name {
			return nil, plugin.ErrQueryReadSetUnresolved
		}
		table, err := s.catalog.IcebergTable(ctx, tenantID, descriptor, names[1:])
		if err != nil {
			return nil, err
		}
		frozen.Iceberg = &models.IcebergQueryTable{Target: table.NativeTarget, TableUUID: table.TableUUID, EngineVersion: descriptor.Version, Alias: names[0]}
	}
	if err := validateFederatedBinding(frozen, selectedID); err != nil {
		return nil, federatedBindingError(ctx)
	}
	return frozen, nil
}

// Revalidate only the frozen target and actor; never discover a replacement.
func (s *FederatedQueryService) frozenRuntime(ctx context.Context, tenantID uint, frozen *models.FederatedQueryBinding) (*federatedquery.ExecutionBinding, plugin.FederatedQueryRuntimeProvider, error) {
	if s == nil || s.systemClient == nil || tenantID == 0 {
		return nil, nil, federatedBindingError(ctx)
	}
	if frozen == nil {
		return nil, nil, federatedBindingError(ctx)
	}
	if err := validateFederatedBinding(frozen, frozen.SelectedEngineID); err != nil {
		return nil, nil, federatedBindingError(ctx)
	}
	target, err := s.systemClient.WithTenantID(tenantID).GetEngineRuntimeDescriptor(ctx, frozen.SelectedEngineID)
	if err != nil {
		return nil, nil, err
	}
	if target.ID != frozen.SelectedEngineID {
		return nil, nil, federatedBindingError(ctx)
	}
	var candidates []commonModels.EngineRuntimeDescriptor
	if frozen.RuntimeEngineID != frozen.SelectedEngineID {
		actor, err := s.systemClient.WithTenantID(tenantID).GetEngineRuntimeDescriptor(ctx, frozen.RuntimeEngineID)
		if err != nil {
			return nil, nil, err
		}
		if actor.ID != frozen.RuntimeEngineID {
			return nil, nil, federatedBindingError(ctx)
		}
		candidates = append(candidates, *actor)
	}
	binding, err := federatedquery.ResolveExecutionBinding(target, candidates)
	if err != nil {
		return nil, nil, err
	}
	if binding.Runtime.ID != frozen.RuntimeEngineID || binding.Audience != frozen.Audience {
		return nil, nil, federatedBindingError(ctx)
	}
	enginePlugin, err := plugin.Get(target.EngineType)
	if err != nil {
		return nil, nil, err
	}
	provider, ok := enginePlugin.(plugin.FederatedQueryRuntimeProvider)
	if !ok {
		return nil, nil, federatedBindingError(ctx)
	}
	return binding, provider, nil
}

func (s *FederatedQueryService) ExecuteQuery(
	ctx context.Context,
	tenantID uint,
	frozen *models.FederatedQueryBinding,
	executionID uuid.UUID,
	authorizationID int64,
	query string,
	timeout int,
	limit int,
	sampleCredential string,
) (*FederatedQueryResult, error) {
	binding, provider, err := s.frozenRuntime(ctx, tenantID, frozen)
	if err != nil {
		return nil, err
	}
	if executionID == uuid.Nil || authorizationID <= 0 {
		return nil, fmt.Errorf("联邦查询 Execution Authorization 无效")
	}
	for _, sourceID := range frozen.SourceEngineIDs {
		if binding.TargetEngineID != 0 && sourceID == binding.TargetEngineID {
			return nil, fmt.Errorf("计算目标不能作为联邦数据源")
		}
	}
	if s.protectionGate == nil {
		return nil, fmt.Errorf("Develop 联邦查询保护门禁未配置")
	}
	if timeout <= 0 {
		timeout = 30
	}
	if limit <= 0 {
		limit = 1
	}
	if frozen.Iceberg != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
		defer cancel()
	}
	callerToken, err := s.systemClient.TenantServiceAccessToken(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("获取 Develop Runtime 凭据失败: %w", err)
	}
	start := time.Now()
	req := plugin.FederatedQueryRequest{
		TargetEngineID: binding.TargetEngineID,
		ExecutionID:    executionID.String(), ExecutionAuthorizationID: fmt.Sprintf("%d", authorizationID),
		SourceEngineIDs: append([]uint(nil), frozen.SourceEngineIDs...), Query: query, Language: "sql",
		Options:           plugin.QueryOptions{Limit: limit, Timeout: time.Duration(timeout) * time.Second, ReadOnly: true},
		CallerAccessToken: callerToken,
	}
	var result *plugin.QueryResult
	if preparer, ok := provider.(plugin.PreparedFederatedQueryProvider); ok || frozen.Iceberg != nil {
		gate, ok := s.protectionGate.(interface {
			BeginFederatedQuery(context.Context, uint, func(context.Context) (plugin.PreparedFederatedQuery, error)) (plugin.PreparedFederatedQuery, func(), error)
		})
		if !ok {
			return nil, fmt.Errorf("%w: prepared federation gate unavailable", protection.ErrRequired)
		}
		prepared, finish, prepareErr := gate.BeginFederatedQuery(ctx, tenantID, func(ctx context.Context) (plugin.PreparedFederatedQuery, error) {
			if frozen.Iceberg != nil {
				return prepareIcebergQuery(query, limit, frozen, binding)
			}
			return preparer.PrepareFederatedQuery(ctx, plugin.ConnectionInfo(binding.Runtime.AsEngine().ConnectionInfo), req)
		})
		if prepareErr != nil {
			return nil, prepareErr
		}
		defer finish()
		readSet, err := prepared.ReadSet(ctx)
		if err != nil || readSet == nil || len(readSet.Paths) == 0 {
			return nil, plugin.ErrQueryReadSetUnresolved
		}
		versions := prepared.EngineVersions()
		observation := commonClient.DevelopQueryReadRequest{
			AuthorizationID: req.ExecutionAuthorizationID, ExecutionID: req.ExecutionID,

			SourceVersions: make(map[string]string), ReadSet: readSet, SampleCredential: sampleCredential,
		}
		if req.TargetEngineID != 0 {
			observation.EngineID = strconv.FormatUint(uint64(req.TargetEngineID), 10)
			observation.EngineVersion = versions[req.TargetEngineID]
		}
		for _, path := range readSet.Paths {
			observation.SourceVersions[strconv.FormatUint(uint64(path.EngineID), 10)] = versions[path.EngineID]
		}
		observe := func() (*commonClient.DevelopQueryReadObservation, error) {
			decision, checkErr := observeSQLSourceRead(ctx, s.systemClient, tenantID, observation)
			if errors.Is(checkErr, commonClient.ErrDevelopQueryReadDenied) {
				checkErr = plugin.NewQueryError("develop.query.source_read_denied", checkErr)
			}
			return decision, checkErr
		}
		decision, err := observe()
		if err != nil {
			return nil, err
		}
		executeCtx, cancel := context.WithDeadline(ctx, decision.ExpiresAt)
		if native, ok := prepared.(*icebergQuery); ok {
			proof, proofErr := sqlSourceReadProof(ctx, tenantID, observation)
			if proofErr != nil {
				cancel()
				return nil, proofErr
			}
			native.read = func(ctx context.Context, version *plugin.IcebergReadVersion, offset, size int) (*commonClient.IcebergPage, error) {
				system := s.systemClient.WithTenantID(tenantID)
				ref, err := system.IssueIcebergRead(ctx, tenantID, commonClient.IcebergReadIntent{ExecutionID: req.ExecutionID, RuntimeEngineID: binding.Runtime.ID, EngineVersion: frozen.Iceberg.EngineVersion, Target: frozen.Iceberg.Target, TableUUID: frozen.Iceberg.TableUUID, Version: version, Develop: &proof})
				if err != nil {
					return nil, err
				}
				return system.FetchIcebergPage(ctx, tenantID, binding.Runtime, commonClient.IcebergPageRequest{IcebergReadReference: *ref, Offset: offset, Limit: size})
			}
		}
		result, err = prepared.Execute(executeCtx)
		cancel()
		if errors.Is(err, commonClient.ErrManagerPreviewReadDenied) {
			err = plugin.NewQueryError("develop.query.source_read_denied", err)
		}
		if err != nil {
			return nil, err
		}
		if _, err := observe(); err != nil {
			return nil, err
		}
	} else {
		finish, gateErr := s.protectionGate.BeginUnresolvedRead(ctx, tenantID)
		if gateErr != nil {
			return nil, gateErr
		}
		defer finish()
		result, err = provider.ExecuteFederatedQuery(ctx, plugin.ConnectionInfo(binding.Runtime.AsEngine().ConnectionInfo), req)
	}
	if err != nil {
		return nil, err
	}
	rows := result.Rows
	if rows == nil {
		rows = []map[string]interface{}{}
	}
	return &FederatedQueryResult{
		Columns: result.Columns, Fields: result.Fields, Rows: rows, RowCount: len(rows), ExecutionTimeMs: time.Since(start).Milliseconds(),
	}, nil
}

func (s *FederatedQueryService) CandidateQueries(ctx context.Context, tenantID, targetID uint, sources []DataSource) ([]federatedquery.Candidate, error) {
	binding, _, err := s.runtime(ctx, tenantID, targetID)
	if err != nil {
		return nil, err
	}
	caps, err := engineselection.ParseCapabilities(binding.Target.Capabilities)
	if err != nil || caps == nil || caps.Compute == nil || caps.Compute.Query == nil {
		return nil, federatedBindingError(ctx)
	}
	return federatedquery.Candidates(sources, 10, caps.Compute.Query.IdentifierQuotes["sql"])
}

func (s *FederatedQueryService) GetSources(ctx context.Context, tenantID, runtimeEngineID uint) ([]DataSource, error) {
	_, provider, err := s.runtime(ctx, tenantID, runtimeEngineID)
	if err != nil {
		return nil, err
	}
	return s.catalog.Sources(ctx, tenantID, runtimeEngineID, provider)
}

func (s *FederatedQueryService) GetSourceForItem(ctx context.Context, tenantID, targetID uint, locator *resourcetree.ResourceLocator) ([]DataSource, error) {
	_, provider, err := s.runtime(ctx, tenantID, targetID)
	if err != nil {
		return nil, err
	}
	sources, err := s.catalog.SourceForItem(ctx, tenantID, targetID, provider, locator)
	if errors.Is(err, federatedquery.ErrSourceItemInvalid) {
		return nil, ErrSampleQueryResourceInvalid
	}
	return sources, err
}
