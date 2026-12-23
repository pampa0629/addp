package service

import (
	"context"
	"maps"
	"slices"
	"strconv"

	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/federatedquery"
	"github.com/addp/common/taskprovider"
	developauthorization "github.com/addp/develop/backend/internal/authorization"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/protection"
)

type executionAuthContextKey struct{}
type exportResourceReadKey struct{}

// WithExportResourceRead is installed only after the route-bound Resource Ticket guard.
func WithExportResourceRead(ctx context.Context) context.Context {
	return context.WithValue(ctx, exportResourceReadKey{}, true)
}

// WithExecutionAuthContext carries detached, verified identity facts in the
// current request only. No bearer credential is retained in this context.
func WithExecutionAuthContext(ctx context.Context, facts authorization.AuthContext) context.Context {
	if authorization.ValidateAuthContext(facts) != nil {
		return ctx
	}
	return context.WithValue(ctx, executionAuthContextKey{}, authorization.CloneAuthContext(facts))
}

func executionUserFacts(ctx context.Context) (authorization.AuthContext, bool) {
	facts, ok := ctx.Value(executionAuthContextKey{}).(authorization.AuthContext)
	if !ok || facts.Principal.Type != "user" || facts.Context.Type != "tenant" {
		return facts, false
	}
	switch facts.Token.Type {
	case "resource_access_ticket":
		allowed, _ := ctx.Value(exportResourceReadKey{}).(bool)
		return facts, allowed
	case "first_party_access_token", "oauth_access_token", "delegated_access_token":
		return facts, true
	default:
		return facts, false
	}
}

func executionActorIDs(facts authorization.AuthContext) (int, int64, int64, int64) {
	if facts.Context.TenantID == nil || facts.Context.TenantMembershipID == nil {
		return 0, 0, 0, 0
	}
	tenant, _ := strconv.Atoi(*facts.Context.TenantID)
	principal, _ := strconv.ParseInt(facts.Principal.ID, 10, 64)
	membership, _ := strconv.ParseInt(*facts.Context.TenantMembershipID, 10, 64)
	version, _ := strconv.ParseInt(facts.Authorization.AuthorizationVersion, 10, 64)
	return tenant, principal, membership, version
}

func (e *DevExecutor) professionalExecutionRepository(ctx context.Context, tenantID uint) (*commonExecution.TaskExecutionRepository, context.Context) {
	facts, ok := executionUserFacts(ctx)
	tenant, principal, membership, version := executionActorIDs(facts)
	if !ok || tenant != int(tenantID) {
		tenant, principal, membership, version = 0, 0, 0, 0
	}
	scope := commonExecution.ReadScope{Module: commonExecution.ModuleDevelop, TenantID: tenant, PrincipalID: principal, Grants: []commonExecution.ReadGrant{}}
	if ok && authorization.HasContextPermissions(facts, developauthorization.PermissionDevelopTaskRead) {
		if authorization.HasContextPermissions(facts, developauthorization.PermissionDevelopDataReadExecute) {
			for _, taskType := range []string{commonExecution.TaskTypeQuery, commonExecution.TaskTypeWorkflow} {
				scope.Grants = append(scope.Grants, commonExecution.ReadGrant{TaskType: taskType, TaskHistory: true, OwnAdHoc: true})
			}
		}
		if authorization.HasContextPermissions(facts, developauthorization.PermissionDevelopNotebookRead) {
			scope.Grants = append(scope.Grants, commonExecution.ReadGrant{TaskType: commonExecution.TaskTypeScript, TaskHistory: true, OwnAdHoc: true})
		}
	}
	return e.taskExecutionRepo.ForCurrentActor(tenant, principal, membership, version), commonExecution.WithReadScopes(ctx, []commonExecution.ReadScope{scope})
}

// Script does not create a data-engine Execution Authorization at admission;
// persist its origin from the same verified User request instead.
func applyScriptExecutionActor(ctx context.Context, execution *commonExecution.TaskExecution) {
	if execution.TaskType != commonExecution.TaskTypeScript {
		return
	}
	facts, ok := executionUserFacts(ctx)
	tenant, principal, membership, version := executionActorIDs(facts)
	if !ok || tenant != execution.TenantID || principal <= 0 || membership <= 0 || version <= 0 || execution.TriggeredBy == nil || int64(*execution.TriggeredBy) != principal {
		return
	}
	execution.ActorPrincipalID = &principal
	execution.ActorTenantMembershipID = &membership
	execution.IssuedAuthorizationVersion = &version
}

func professionalExecutionResponse(execution *commonExecution.TaskExecution) *models.ExecutionWithDevTask {
	return executionResponse(execution, nil)
}

func executionResponse(execution *commonExecution.TaskExecution, beginRead func(*models.IcebergQueryTable) (func(), error)) *models.ExecutionWithDevTask {
	config := maps.Clone(execution.ExecutionConfig)
	delete(config, commonExecution.ObservabilityKey)
	if inputs, ok := mapValue(config["inputs"]); ok {
		inputs = maps.Clone(inputs)
		delete(inputs, "query_source_digest")
		config["inputs"] = inputs
	}
	response := &models.ExecutionWithDevTask{Observation: commonExecution.Observe(execution), ExecutionConfig: config, Outputs: taskprovider.ExecutionOutputs(execution.Metadata)}
	if result, ok := execution.Metadata["result"]; ok {
		table, err := frozenResultTable(execution)
		if err != nil || table != nil && beginRead == nil {
			return response
		}
		if table != nil {
			finish, err := beginRead(table)
			if err != nil {
				return response
			}
			defer finish()
		}
		if response.Metadata == nil {
			response.Metadata = map[string]interface{}{}
		}
		response.Metadata["result"] = result
	}
	return response
}

// The list and audit-only readers must never copy an Iceberg preview from
// storage. Only a single execution can reattach it with the current User.
func frozenResultTable(item *commonExecution.TaskExecution) (*models.IcebergQueryTable, error) {
	raw, exists := item.ExecutionConfig["federated_query_binding"]
	if !exists || item.TaskType != commonExecution.TaskTypeQuery {
		return nil, nil
	}
	selected, ok := positiveInt(item.ExecutionConfig["engine_id"])
	if !ok {
		return nil, errFederatedBindingInvalid
	}
	binding, err := decodeFederatedBinding(raw, uint(selected))
	if err != nil {
		return nil, err
	}
	if table := binding.Iceberg; table != nil {
		content, _ := mapValue(item.ExecutionConfig["content"])
		query, _ := content["query"].(string)
		if table.Aggregate != nil && !validStoredAggregate(table, item.Metadata["iceberg_receipt"], item.Metadata["result"]) {
			return nil, client.ErrIcebergReadChanged
		}
		if _, err := validateIcebergRead(query, binding.Audience, table); err != nil {
			return nil, err
		}
	}
	return binding.Iceberg, nil
}

func (e *DevExecutor) beginIcebergResult(ctx context.Context, tenant uint, bearer string, table *models.IcebergQueryTable) (func(), error) {
	if bearer == "" || e.sqlEngine == nil || e.sqlEngine.systemService == nil || e.metaClient == nil || e.sqlEngine.protectionGate == nil {
		return nil, protection.ErrResultRequired
	}
	system := e.sqlEngine.systemService
	target := table.Target
	if _, err := currentIcebergSelection(ctx, tenant, system, federatedquery.NewCatalog(system, e.metaClient), table); err != nil {
		return nil, protection.ErrResultRequired
	}
	provider, err := plugin.Get("iceberg_rest")
	if err != nil {
		return nil, protection.ErrResultRequired
	}
	end, err := e.sqlEngine.protectionGate.BeginCatalogPath(ctx, tenant, provider, target)
	if err != nil {
		return nil, protection.ErrResultRequired
	}
	// Use the same synchronous User read check as Develop workflow results.
	// No execution lease, runtime credentials or new query are needed.
	if err := system.CheckDevelopWorkflowResultRead(ctx, bearer, []plugin.EngineCatalogPath{target}); err != nil {
		end()
		return nil, protection.ErrResultRequired
	}
	return end, nil
}

// Resolve against the same Meta identity for execution and subsequent delivery.
// Unselected fields are sent to System only as proof of the complete schema.
func currentIcebergSelection(ctx context.Context, tenant uint, system *client.SystemServiceClient, catalog *federatedquery.Catalog, table *models.IcebergQueryTable) (*client.IcebergReadIntent, error) {
	target := table.Target
	source, err := system.WithTenantID(tenant).GetEngineRuntimeDescriptor(ctx, target.EngineID)
	if err != nil || source.ID != target.EngineID || source.EngineType != "iceberg_rest" || source.Version != table.EngineVersion {
		return nil, client.ErrIcebergReadChanged
	}
	names := make([]string, 0, len(target.Segments)-1)
	for _, segment := range target.Segments[1:] {
		names = append(names, segment.Name)
	}
	current, err := catalog.IcebergTable(ctx, tenant, source, names)
	if err != nil || current.TableUUID != table.TableUUID || !slices.Equal(current.NativeTarget.Segments, target.Segments) {
		return nil, client.ErrIcebergReadChanged
	}

	if len(table.Fields) == 0 && !table.ExplicitProjection && table.Aggregate == nil {
		// A historical wildcard has no binding from which to prove p and s.
		if slices.ContainsFunc(current.IcebergFields, func(f datatype.FieldInfo) bool { return f.Type == datatype.FieldTypeDecimal }) {
			return nil, client.ErrIcebergReadChanged
		}
		return nil, nil
	}
	fields, ok := datatype.FreezeIcebergFields(table.TableUUID, current.IcebergFields)
	if !ok {
		return nil, client.ErrIcebergReadChanged
	}
	var filter *client.IcebergFilter
	if table.Filter != nil {
		filter, ok = table.Filter.Resolve(table.TableUUID, fields)
		if !ok {
			return nil, client.ErrIcebergReadChanged
		}
	}
	intent := &client.IcebergReadIntent{Filter: filter, TableUUID: table.TableUUID, EngineVersion: table.EngineVersion, Target: table.Target}
	if table.Aggregate != nil {
		hasDecimal := func(f datatype.IcebergReadField) bool { return f.Type == datatype.FieldTypeDecimal }
		if (table.Aggregate.Keys != nil || slices.ContainsFunc(table.SourceFields, hasDecimal) || slices.ContainsFunc(fields, hasDecimal)) && !slices.Equal(fields, table.SourceFields) {
			return nil, client.ErrIcebergReadChanged
		}
		intent.Aggregate, ok = table.Aggregate.Resolve(table.TableUUID, fields)
		if !ok {
			return nil, client.ErrIcebergReadChanged
		}
		intent.SourceFields = fields
		return intent, nil
	}
	if !table.ExplicitProjection {
		if !slices.Equal(fields, table.Fields) {
			return nil, client.ErrIcebergReadChanged
		}
		intent.FieldSelection = table.Fields
		return intent, nil
	}
	selected, ok := datatype.ResolveIcebergSelection(table.TableUUID, fields, table.Fields, true)
	if !ok {
		return nil, client.ErrIcebergReadChanged
	}
	for i, f := range table.Fields {
		if f.Alias == "" && f.Name != selected[i].Name {
			selected[i].Alias = f.Name
		}
	}
	intent.SourceFields, intent.FieldSelection, intent.ExplicitProjection = fields, selected, true
	return intent, nil
}
