package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	engineselection "github.com/addp/common/engine/selection"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/federatedquery"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/query"
	"github.com/addp/common/resourcetree"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/trino"
	"github.com/google/uuid"
)

type FederatedQueryService struct {
	systemClient   *commonClient.SystemServiceClient
	catalog        *federatedquery.Catalog
	executeQuery   func(context.Context, uint, uint, uuid.UUID, int64, string, int, []uint) (*FederatedQueryResult, error)
	trinoCallbacks *trino.Callbacks
	trinoDirectory string
	warmedTrino    sync.Map // approval digest only, never user or source visibility
	protectionGate interface {
		BeginUnresolvedRead(context.Context, uint) (func(), error)
	}
}

type FederatedQueryResult struct {
	receipt         *icebergAggregateReceipt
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
	if s == nil || s.systemClient == nil || tenantID == 0 || runtimeEngineID == 0 {
		return nil, nil, fmt.Errorf("联邦查询服务未正确初始化")
	}
	descriptor, err := s.systemClient.WithTenantID(tenantID).GetEngineRuntimeDescriptor(ctx, runtimeEngineID)
	if err != nil {
		return nil, nil, fmt.Errorf("获取联邦查询 Runtime 失败: %w", err)
	}
	if descriptor.EngineType == commonExecution.AudienceTrino {
		coordinator, err := s.openTrino(tenantID, descriptor)
		if err != nil {
			return nil, nil, err
		}
		coordinator.Close()
		return &federatedquery.ExecutionBinding{Target: descriptor, Runtime: descriptor, Audience: commonExecution.AudienceTrino, TargetEngineID: descriptor.ID}, nil, nil
	}
	return bindFederatedRuntime(ctx, s.systemClient, tenantID, descriptor)
}

func bindFederatedRuntime(ctx context.Context, systemClient *commonClient.SystemServiceClient, tenantID uint, descriptor *commonModels.EngineRuntimeDescriptor) (*federatedquery.ExecutionBinding, plugin.FederatedQueryRuntimeProvider, error) {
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
	binding, err := s.FreezeBinding(ctx, tenantID, runtimeEngineID, query)
	if err != nil {
		return nil, err
	}
	return binding.SourceEngineIDs, nil
}

func referencedSources(ctx context.Context, system *commonClient.SystemServiceClient, tenantID, runtimeEngineID uint, query string, provider plugin.FederatedQueryRuntimeProvider) ([]uint, *commonModels.EngineRuntimeDescriptor, error) {
	descriptors, err := system.WithTenantID(tenantID).ListEngineRuntimeDescriptors(ctx)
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
		return nil, nil, plugin.NewQueryError(plugin.QueryErrorCodeSourceReferenceUnavailable, nil)
	}
	for i := range descriptors {
		if descriptors[i].EngineType == "iceberg_rest" && slices.Contains(ids, descriptors[i].ID) {
			if len(ids) != 1 {
				return nil, nil, errIcebergQueryUnsupported
			}
			// Discovery folds case, but Iceberg requires the exact quoted catalog.
			alias := federatedquery.SanitizeIdentifier(descriptors[i].Name)
			for _, parts := range federatedquery.QualifiedReferences(query) {
				if parts[0] == alias {
					return ids, &descriptors[i], nil
				}
			}
			return nil, nil, plugin.NewQueryError(plugin.QueryErrorCodeSourceReferenceUnavailable, nil)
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
	if binding.Audience == commonExecution.AudienceTrino {
		return s.freezeTrinoBinding(ctx, tenantID, binding.Target, query)
	}
	sources, native, err := referencedSources(ctx, s.systemClient, tenantID, selectedID, query, provider)
	if err != nil {
		return nil, err
	}
	frozen := &models.FederatedQueryBinding{SchemaVersion: federatedBindingSchema, SelectedEngineID: selectedID, RuntimeEngineID: binding.Runtime.ID, Audience: binding.Audience, SourceEngineIDs: append([]uint(nil), sources...)}
	if native != nil {
		stmt, err := parseIcebergStatement(query, binding.Audience)
		if err != nil {
			return nil, err
		}
		names := stmt.names
		if names[0] != federatedquery.SanitizeIdentifier(native.Name) {
			return nil, plugin.NewQueryError(plugin.QueryErrorCodeSourceReferenceUnavailable, nil)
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
		frozen.Iceberg, err = stmt.freeze(table, descriptor.Version)
		if err != nil {
			return nil, err
		}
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
	if executionID == uuid.Nil || authorizationID <= 0 {
		return nil, fmt.Errorf("联邦查询 Execution Authorization 无效")
	}
	if frozen != nil && frozen.Audience == commonExecution.AudienceTrino {
		return s.executeTrinoQuery(ctx, tenantID, frozen, executionID, authorizationID, query, timeout, limit, sampleCredential)
	}
	binding, provider, err := s.frozenRuntime(ctx, tenantID, frozen)
	if err != nil {
		return nil, err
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
	var native *icebergQuery
	if preparer, ok := provider.(plugin.PreparedFederatedQueryProvider); ok || frozen.Iceberg != nil {
		result, err = s.executePreparedFederation(ctx, tenantID, req, sampleCredential, func(ctx context.Context) (plugin.PreparedFederatedQuery, error) {
			if frozen.Iceberg != nil {
				var err error
				native, err = prepareIcebergQuery(query, limit, frozen, binding)
				if err != nil {
					return nil, err
				}
				return native, nil
			}
			return preparer.PrepareFederatedQuery(ctx, plugin.ConnectionInfo(binding.Runtime.AsEngine().ConnectionInfo), req)
		}, binding.Runtime)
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
	out := federatedResult(result, start)
	if native != nil {
		out.receipt = native.receipt
	}
	return out, nil
}

func federatedResult(result *plugin.QueryResult, start time.Time) *FederatedQueryResult {
	rows := result.Rows
	if rows == nil {
		rows = []map[string]interface{}{}
	}
	return &FederatedQueryResult{
		Columns: result.Columns, Fields: result.Fields, Rows: rows, RowCount: len(rows), ExecutionTimeMs: time.Since(start).Milliseconds(),
	}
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

// IsApprovedQueryTarget adds deployment approval to ordinary capability discovery.
func (s *FederatedQueryService) IsApprovedQueryTarget(ctx context.Context, tenantID uint, descriptor *commonModels.EngineRuntimeDescriptor) bool {
	if descriptor.EngineType != commonExecution.AudienceTrino {
		return true
	}
	if s == nil || s.trinoCallbacks == nil {
		return false
	}
	target, err := s.systemClient.WithTenantID(tenantID).GetEngineRuntimeDescriptor(ctx, descriptor.ID)
	if err != nil || target.ID != descriptor.ID {
		return false
	}
	coordinator, err := s.approvedTrino(tenantID, target)
	if err != nil {
		return false
	}
	coordinator.Close()
	return true
}

func (s *FederatedQueryService) SourceSelector(ctx context.Context, tenantID, targetID uint) (federatedquery.SourceSelector, func(), error) {
	return s.sourceSelector(ctx, tenantID, targetID, false, nil)
}

func (s *FederatedQueryService) sourceSelector(ctx context.Context, tenantID, targetID uint, trinoOnly bool, published map[uint]trino.Source) (federatedquery.SourceSelector, func(), error) {
	if s == nil || s.systemClient == nil {
		return nil, nil, plugin.ErrQueryReadSetUnresolved
	}
	system := s.systemClient.WithTenantID(tenantID)
	target, err := system.GetEngineRuntimeDescriptor(ctx, targetID)
	if err != nil || target.ID != targetID || !engineselection.IsAvailableForComputeEntrypoint(target.AsEngine(), "query") {
		return nil, nil, plugin.ErrQueryReadSetUnresolved
	}
	if trinoOnly && target.EngineType != commonExecution.AudienceTrino {
		return nil, nil, ErrSampleQueryResourceInvalid
	}
	caps, err := engineselection.ParseCapabilities(target.Capabilities)
	if err != nil || caps == nil || caps.Compute == nil || caps.Compute.Query == nil ||
		caps.Compute.Query.Federation == nil || !caps.Compute.Query.Federation.Supported {
		return nil, nil, plugin.ErrQueryReadSetUnresolved
	}
	supported := caps.Compute.Query.Federation.SourceEngineTypes
	var warm func()
	var approved map[uint]trino.Source
	if target.EngineType == commonExecution.AudienceTrino {
		coordinator, err := s.approvedTrino(tenantID, target)
		if err != nil {
			return nil, nil, plugin.ErrQueryReadSetUnresolved
		}
		approved = coordinator.ApprovedSources()
		if published != nil {
			for id, source := range approved {
				if source.Replica != nil {
					published[id] = source
				}
			}
		}
		warm = func() {
			if _, loaded := s.warmedTrino.LoadOrStore(coordinator.ApprovalDigest(), struct{}{}); loaded {
				return
			}
			go func() {
				defer coordinator.Close()
				start := time.Now()
				err := coordinator.WarmValidation(context.Background())
				slog.Info("Trino validation warmup", "target_engine_id", targetID, "elapsed_ms", time.Since(start).Milliseconds(), "success", err == nil)
			}()
		}
	}
	return func(source *commonModels.EngineRuntimeDescriptor) (string, bool) {
		if source.ID == target.ID || !engineselection.IsAvailableStorageEngine(source.AsEngine()) ||
			!slices.Contains(supported, source.EngineType) {
			return "", false
		}
		if approved == nil {
			return federatedquery.SanitizeIdentifier(source.Name), true
		}
		expected, ok := approved[source.ID]
		if !ok || expected.EngineType != source.EngineType {
			return "", false
		}
		if source.ConnectionVersion == 0 {
			current, err := system.GetEngineRuntimeDescriptor(ctx, source.ID)
			if err != nil || current.ID != source.ID || current.EngineType != expected.EngineType ||
				!engineselection.IsAvailableStorageEngine(current.AsEngine()) {
				return "", false
			}
			source = current
		}
		if r := expected.Replica; r != nil {
			replica, err := system.GetEngineRuntimeDescriptor(ctx, r.EngineID)
			if err != nil || replica.ID != r.EngineID || replica.EngineType != expected.EngineType ||
				replica.ConnectionVersion != r.Version || !engineselection.IsAvailableStorageEngine(replica.AsEngine()) {
				return "", false
			}
		}
		return expected.Catalog, source.ConnectionVersion == expected.Version
	}, warm, nil
}

type TrinoSampleJoin struct {
	Right                   *resourcetree.ResourceLocator
	Kind                    string
	LeftField, RightField   string
	LeftResult, RightResult string
	Distance                float64
}

func (s *FederatedQueryService) SampleQuery(ctx context.Context, tenantID, targetID uint, locator *resourcetree.ResourceLocator, join *TrinoSampleJoin) (string, error) {
	published := make(map[uint]trino.Source)
	selectSource, _, err := s.sourceSelector(ctx, tenantID, targetID, join != nil, published)
	if err != nil {
		return "", err
	}
	resolve := func(item *resourcetree.ResourceLocator) ([]DataSource, error) {
		sources, err := s.catalog.SourceForItem(ctx, tenantID, targetID, selectSource, item)
		if err == nil {
			if source, ok := published[item.EngineID]; ok && (source.Database != sources[0].Tables[0].Schema || source.Replica.Table != sources[0].Tables[0].Table) {
				return nil, ErrSampleQueryResourceInvalid
			}
		}
		if errors.Is(err, federatedquery.ErrSourceItemInvalid) {
			return nil, ErrSampleQueryResourceInvalid
		}
		return sources, err
	}
	left, err := resolve(locator)
	if err != nil {
		return "", err
	}
	// SourceForItem resolves exactly one table using Meta facts and the approved catalog.
	if join != nil {
		right, err := resolve(join.Right)
		if err != nil {
			return "", err
		}
		return join.sql(left[0], right[0]), nil
	}
	candidates, err := s.CandidateQueries(ctx, tenantID, targetID, left)
	if err != nil {
		return "", err
	}
	return candidates[0].Query, nil
}

func (j TrinoSampleJoin) sql(left, right DataSource) string {
	dialect := query.ForDialect(commonExecution.AudienceTrino)
	quote := dialect.QuoteIdentifier
	relation := func(source DataSource) string {
		table := source.Tables[0]
		return quote(source.CatalogName) + "." + dialect.QualifiedTable(table.Schema, table.Table)
	}
	a, b := "a."+quote(j.LeftField), "b."+quote(j.RightField)
	var condition string
	switch j.Kind {
	case "equal":
		condition = a + " = " + b
	case "intersects":
		condition = fmt.Sprintf("ST_Intersects(%s, %s)", a, b)
	case "contains":
		condition = fmt.Sprintf("ST_Contains(%s, %s)", a, b)
	case "distance":
		condition = fmt.Sprintf("ST_Distance(%s, %s) <= %g", a, b, j.Distance)
	}
	return fmt.Sprintf("SELECT a.%s AS left_value, b.%s AS right_value\nFROM %s AS a\nJOIN %s AS b\n  ON %s\nLIMIT 100", quote(j.LeftResult), quote(j.RightResult), relation(left), relation(right), condition)
}
