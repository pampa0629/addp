package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	trinoplugin "github.com/addp/common/engine/plugins/trino"
	"github.com/addp/common/engine/selection"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/logger"
	commonModels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/trino"
	"github.com/google/uuid"
)

func (s *FederatedQueryService) SetTrinoCoordinator(callback *trino.Callbacks, directory string) {
	s.trinoCallbacks, s.trinoDirectory = callback, directory
}

func (s *FederatedQueryService) openTrino(tenantID uint, target *commonModels.EngineRuntimeDescriptor) (*trino.Coordinator, error) {
	if !selection.IsAvailableForComputeEntrypoint(target.AsEngine(), "query") {
		return nil, fmt.Errorf("Trino coordinator is unavailable")
	}
	return s.approvedTrino(tenantID, target)
}

func (s *FederatedQueryService) approvedTrino(tenantID uint, target *commonModels.EngineRuntimeDescriptor) (*trino.Coordinator, error) {
	if s.trinoCallbacks == nil || target == nil || target.EngineType != trinoplugin.Type ||
		target.Version < 1 || target.ConnectionVersion > target.Version {
		return nil, fmt.Errorf("Trino coordinator is unavailable")
	}
	caps, err := selection.ParseCapabilities(target.Capabilities)
	if err != nil || caps == nil || caps.Compute == nil || caps.Compute.Query == nil || !caps.Compute.Query.ReadOnly ||
		caps.Compute.Query.Federation == nil || !caps.Compute.Query.Federation.Supported || caps.Compute.Query.Federation.RuntimeAPI != trinoplugin.RuntimeAPI ||
		caps.Compute.Query.Federation.ExecutionAudience != "trino" || caps.Compute.Query.Federation.RuntimeEngineType != "" {
		return nil, fmt.Errorf("Trino coordinator capabilities are unavailable")
	}
	registered, err := plugin.Get(target.EngineType)
	provider, ok := registered.(plugin.NativeFederatedQueryProvider)
	if err != nil || !ok {
		return nil, fmt.Errorf("Trino coordinator provider is unavailable")
	}
	endpoint, err := provider.NativeFederationEndpoint(plugin.ConnectionInfo(target.AsEngine().ConnectionInfo))
	if err != nil {
		return nil, err
	}
	// Deployment trust follows the connection. Queued queries still freeze the full registration version.
	return s.trinoCallbacks.OpenCoordinator(s.trinoDirectory, tenantID, target.ID, target.ConnectionVersion, endpoint)
}

// The freeze may run before an execution exists. Use its request trace,
// never an invented execution ID, to correlate that validation.
func trinoStatementLogger(log *slog.Logger, executionID uuid.UUID) func(context.Context, trino.StatementTiming) {
	return func(ctx context.Context, timing trino.StatementTiming) {
		phase := "execute"
		if timing.Validation {
			phase = "validate"
			if executionID == uuid.Nil {
				phase = "freeze"
			}
		}
		attrs := []slog.Attr{slog.String("phase", phase), slog.Int64("duration_ms", timing.Elapsed.Milliseconds()), slog.Bool("success", timing.Success)}
		if executionID != uuid.Nil {
			attrs = append(attrs, slog.String("execution_id", executionID.String()))
		}
		if timing.QueryID != "" {
			attrs = append(attrs, slog.String("trino_query_id", timing.QueryID))
		}
		log.LogAttrs(ctx, slog.LevelInfo, "trino.statement", attrs...)
	}
}

// Freeze only native source identities. No source credentials or result rows
// leave the coordinator during EXPLAIN (TYPE VALIDATE).
func (s *FederatedQueryService) freezeTrinoBinding(ctx context.Context, tenantID uint, target *commonModels.EngineRuntimeDescriptor, query string) (*models.FederatedQueryBinding, error) {
	coordinator, err := s.openTrino(tenantID, target)
	if err != nil {
		return nil, err
	}
	defer coordinator.Close()
	coordinator.OnStatement = trinoStatementLogger(logger.L(), uuid.Nil)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	plan, err := coordinator.Prepare(ctx, query, coordinator.Catalogs(nil), 0)
	if err != nil {
		return nil, err
	}
	sources := make(map[uint]struct{})
	for _, table := range plan.Tables() {
		sources[table.Source.EngineID] = struct{}{}
	}
	binding := &models.FederatedQueryBinding{
		SchemaVersion: federatedBindingSchema, SelectedEngineID: target.ID, RuntimeEngineID: target.ID,
		Audience: commonExecution.AudienceTrino, SourceEngineIDs: slices.Sorted(maps.Keys(sources)),
		Trino: &models.TrinoQueryBinding{EngineVersion: target.Version, ApprovalDigest: coordinator.ApprovalDigest()},
	}
	if err := validateFederatedBinding(binding, target.ID); err != nil {
		return nil, err
	}
	return binding, nil
}

func (s *FederatedQueryService) executeTrinoQuery(ctx context.Context, tenantID uint, frozen *models.FederatedQueryBinding, executionID uuid.UUID, authorizationID int64, query string, timeout, limit int, sampleCredential string) (*FederatedQueryResult, error) {
	if err := validateFederatedBinding(frozen, frozen.SelectedEngineID); err != nil {
		return nil, federatedBindingError(ctx)
	}
	target, err := s.systemClient.WithTenantID(tenantID).GetEngineRuntimeDescriptor(ctx, frozen.SelectedEngineID)
	if err != nil || target == nil || target.ID != frozen.SelectedEngineID || target.Version != frozen.Trino.EngineVersion {
		return nil, federatedBindingError(ctx)
	}
	coordinator, err := s.openTrino(tenantID, target)
	if err != nil || coordinator.ApprovalDigest() != frozen.Trino.ApprovalDigest {
		return nil, federatedBindingError(ctx)
	}
	defer coordinator.Close()
	coordinator.OnStatement = trinoStatementLogger(logger.L(), executionID)
	if timeout <= 0 {
		timeout = 30
	}
	timeoutCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	start := time.Now()
	request := plugin.FederatedQueryRequest{TargetEngineID: target.ID, ExecutionID: executionID.String(), ExecutionAuthorizationID: strconv.FormatInt(authorizationID, 10)}
	result, err := s.executePreparedFederation(timeoutCtx, tenantID, request, sampleCredential, func(ctx context.Context) (plugin.PreparedFederatedQuery, error) {
		plan, err := coordinator.Prepare(ctx, query, coordinator.Catalogs(frozen.SourceEngineIDs), max(1, limit))
		if err != nil {
			return nil, err
		}
		return newTrinoQuery(plan, target.ID, target.Version, frozen.SourceEngineIDs)
	}, target)
	if err != nil {
		return nil, err
	}
	return federatedResult(result, start), nil
}

type trinoQuery struct {
	plan           *trino.Prepared
	readSet        *plugin.QueryReadSet
	scope          *plugin.QueryEngineReadScope
	versions       map[uint]string
	models         map[uint]plugin.EngineCatalogModelSpec
	sourceBindings map[string]client.TrinoCatalogSource
}

func newTrinoQuery(plan *trino.Prepared, targetID uint, targetVersion int64, sourceIDs []uint) (*trinoQuery, error) {
	query, err := bindTrinoTables(plan.Tables(), targetID, targetVersion, sourceIDs)
	if err != nil {
		return nil, err
	}
	query.plan = plan
	return query, nil
}

func bindTrinoTables(tables []trino.BoundTable, targetID uint, targetVersion int64, sourceIDs []uint) (*trinoQuery, error) {
	query := &trinoQuery{
		versions: map[uint]string{targetID: strconv.FormatInt(targetVersion, 10)},
		models:   make(map[uint]plugin.EngineCatalogModelSpec), sourceBindings: make(map[string]client.TrinoCatalogSource),
	}
	var paths []plugin.EngineCatalogPath
	var engines []uint
	for _, item := range tables {
		source := item.Source
		if !slices.Contains(sourceIDs, source.EngineID) {
			return nil, plugin.ErrQueryReadSetUnresolved
		}
		term := "schema"
		if source.EngineType == "mysql" || source.EngineType == "clickhouse" || source.EngineType == "starrocks" || source.EngineType == "doris" {
			term = "database"
		}
		paths = append(paths, plugin.TabularItemPath(source.EngineID, term, item.Table.Schema, item.Table.Name))
		if _, ok := query.models[source.EngineID]; ok {
			continue
		}
		engines = append(engines, source.EngineID)
		query.versions[source.EngineID] = strconv.FormatInt(source.Version, 10)
		query.models[source.EngineID] = plugin.TabularCatalogModel(term)
		binding := client.TrinoCatalogSource{
			Catalog: source.Catalog, EngineType: source.EngineType, Host: source.Host, Port: source.Port, Database: source.Database, User: source.User,
		}
		if r := source.Replica; r != nil {
			binding.Replica = &client.TrinoDorisReplica{EngineID: strconv.FormatUint(uint64(r.EngineID), 10), Version: strconv.FormatInt(r.Version, 10), Host: r.Host, Port: r.Port, User: r.User}
		}
		query.sourceBindings[strconv.FormatUint(uint64(source.EngineID), 10)] = binding
	}
	if len(engines) != len(sourceIDs) {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	var err error
	query.readSet, err = plugin.NewQueryReadSet(paths...)
	if err != nil {
		return nil, err
	}
	query.scope, err = plugin.NewQueryEngineReadScope(engines...)
	if err != nil {
		return nil, err
	}
	return query, nil
}

func (q *trinoQuery) Analysis(context.Context) (*plugin.QueryAnalysis, error) {
	return plugin.NewQueryAnalysis("sql", plugin.QuerySchemaCoverageUnknown)
}
func (q *trinoQuery) EngineReadScope(context.Context) (*plugin.QueryEngineReadScope, error) {
	return q.scope.Clone(), nil
}
func (q *trinoQuery) ReadSet(context.Context) (*plugin.QueryReadSet, error) {
	return q.readSet.Clone(), nil
}
func (q *trinoQuery) EngineVersions() map[uint]string                             { return q.versions }
func (q *trinoQuery) SourceCatalogModels() map[uint]plugin.EngineCatalogModelSpec { return q.models }
func (q *trinoQuery) Close(context.Context) error                                 { return nil }

func (q *trinoQuery) Execute(ctx context.Context) (*plugin.QueryResult, error) {
	data, err := q.plan.Execute(ctx)
	if err != nil {
		return nil, err
	}
	result := &plugin.QueryResult{}
	seen := make(map[string]bool, len(data.Columns))
	for index, column := range data.Columns {
		if column.Name == "" || seen[column.Name] {
			return nil, fmt.Errorf("invalid Trino result columns")
		}
		seen[column.Name] = true
		field := datatype.FieldInfo{Name: column.Name, NativeType: column.Type, OrdinalPosition: index + 1, Nullable: true}
		kind, params, _ := strings.Cut(column.Type, "(")
		field.Type = datatype.ParseFieldType(kind)
		switch kind {
		case "integer", "smallint", "tinyint":
			field.Type = datatype.FieldTypeInt
		case "real":
			field.Type = datatype.FieldTypeFloat
		case "boolean":
			field.Type = datatype.FieldTypeBool
		case "varchar", "char":
			field.Type = datatype.FieldTypeString
		case "varbinary":
			field.Type = datatype.FieldTypeBytes
		case "decimal":
			a, b, ok := strings.Cut(strings.TrimSuffix(params, ")"), ",")
			precision, pErr := strconv.Atoi(strings.TrimSpace(a))
			scale, sErr := strconv.Atoi(strings.TrimSpace(b))
			if !ok || pErr != nil || sErr != nil || precision < 1 || precision > 38 || scale < 0 || scale > precision {
				return nil, fmt.Errorf("invalid Trino decimal result declaration")
			}
			field.Precision, field.Scale = precision, scale
		}
		result.Columns = append(result.Columns, column.Name)
		result.Fields = append(result.Fields, field)
	}
	for _, row := range data.Rows {
		entry := make(map[string]interface{}, len(row))
		for i, raw := range row {
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.UseNumber()
			var value interface{}
			if err := decoder.Decode(&value); err != nil {
				return nil, err
			}
			entry[result.Columns[i]] = value
		}
		result.Rows = append(result.Rows, entry)
	}
	return result, nil
}
