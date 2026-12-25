package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/develop/backend/internal/models"
	"github.com/addp/develop/backend/internal/protection"
	"github.com/addp/develop/backend/internal/repository"
	"github.com/google/uuid"
)

type QueryExecutionService struct {
	executor *DevExecutor
	queries  *repository.ExecutionRepository
}

func NewQueryExecutionService(
	executor *DevExecutor,
	queries *repository.ExecutionRepository,
) (*QueryExecutionService, error) {
	if executor == nil || executor.sqlEngine == nil || executor.taskExecutionRepo == nil || queries == nil {
		return nil, fmt.Errorf("Develop Query Execution Service dependencies are required")
	}
	if executor.queryResults == nil {
		executor.queryResults = newQueryResultCache()
	}
	return &QueryExecutionService{executor: executor, queries: queries}, nil
}

func (s *QueryExecutionService) Execute(
	ctx context.Context,
	execution *commonExecution.TaskExecution,
	lease commonExecution.Lease,
) error {
	if execution == nil || execution.ExecutionID != lease.ExecutionID || execution.TenantID != lease.TenantID ||
		execution.Module != commonExecution.ModuleDevelop || execution.TaskType != commonExecution.TaskTypeQuery {
		return fmt.Errorf("claimed Develop query execution is invalid")
	}
	if execution.Source != commonExecution.ModuleDevelop && execution.Source != commonExecution.ModuleOrchestrator {
		return s.completeFailure(ctx, execution, lease, fmt.Errorf("unsupported query source %q", execution.Source), "develop.query.source_invalid")
	}
	devTask, err := devQueryTaskFromExecution(execution)
	if err != nil {
		if errors.Is(err, errFederatedBindingInvalid) {
			err = federatedBindingError(ctx)
		}
		return s.completeFailure(ctx, execution, lease, err, "develop.query.snapshot_invalid")
	}
	ctx = contextWithQuerySnapshot(ctx, devTask)
	executionID, err := uuid.Parse(execution.ExecutionID)
	if err != nil {
		return s.completeFailure(ctx, execution, lease, err, "develop.query.execution_invalid")
	}

	_, relationResult, err := relationParameterBindingsFromContent(devTask.Content)
	if err != nil {
		return s.completeFailure(ctx, execution, lease, err, "develop.query.relation_parameters_invalid")
	}
	choices, choiceErr := models.QueryProtectionChoices(devTask.Content)
	if choiceErr != nil || len(choices) > 0 && (s.executor.isFederatedQuery(ctx, devTask, uint(execution.TenantID)) || relationResult && execution.Source == commonExecution.ModuleOrchestrator) {
		return s.completeQueryError(ctx, execution, lease, nil, nil, fmt.Errorf("%w: %w", protection.ErrRequired, dataprotection.ErrRoleOptionUnavailable))
	}
	if relationResult && execution.Source == commonExecution.ModuleOrchestrator {
		if execution.ParentExecutionID == nil {
			return s.completeFailure(ctx, execution, lease, fmt.Errorf("orchestrator query has no parent execution"), "develop.query.parent_invalid")
		}
		parentExecutionID, parseErr := uuid.Parse(strings.TrimSpace(*execution.ParentExecutionID))
		if parseErr != nil {
			return s.completeFailure(ctx, execution, lease, parseErr, "develop.query.parent_invalid")
		}
		return s.executeExistingTableResult(ctx, execution, lease, devTask, parentExecutionID, executionID)
	}
	return s.executeOrdinary(ctx, execution, lease, devTask, executionID)
}

func (s *QueryExecutionService) executeOrdinary(
	ctx context.Context,
	execution *commonExecution.TaskExecution,
	lease commonExecution.Lease,
	devTask *models.DevTask,
	executionID uuid.UUID,
) error {
	authorization, attach, err := s.ordinaryAuthorization(ctx, execution, lease, devTask, executionID)
	if err != nil {
		return s.completeFailure(ctx, execution, lease, err, "develop.query.authorization_failed")
	}
	if attach {
		if err := s.attachAuthorization(ctx, execution, lease, authorization); err != nil {
			return err
		}
	}
	return s.executeAndComplete(ctx, execution, lease, devTask, authorization)
}

func (s *QueryExecutionService) ordinaryAuthorization(
	ctx context.Context,
	execution *commonExecution.TaskExecution,
	lease commonExecution.Lease,
	devTask *models.DevTask,
	executionID uuid.UUID,
) (*IssuedSQLExecutionAuthorization, bool, error) {
	if execution.Source == commonExecution.ModuleDevelop {
		authorization, err := s.persistedAuthorization(ctx, execution, devTask)
		return authorization, false, err
	}
	if execution.ParentExecutionID == nil {
		return nil, false, fmt.Errorf("orchestrator query has no parent execution")
	}
	parentExecutionID, err := uuid.Parse(strings.TrimSpace(*execution.ParentExecutionID))
	if err != nil {
		return nil, false, fmt.Errorf("invalid parent execution: %w", err)
	}
	if s.executor.isFederatedQuery(ctx, devTask, uint(execution.TenantID)) {
		authorization, err := s.executor.sqlEngine.IssueFederatedReadExecutionAuthorizationFromExecution(
			ctx, uint(execution.TenantID), parentExecutionID, executionID, devTask.FederatedBinding,
			lease.Attempt, lease.Token, devTask.Timeout,
		)
		return authorization, true, err
	}
	engineID := devTask.GetEngineID()
	queryText, _ := devTask.Content["query"].(string)
	if engineID == nil || *engineID == 0 || strings.TrimSpace(queryText) == "" {
		return nil, false, fmt.Errorf("Develop query snapshot has no engine or query")
	}
	if devTask.GetQueryType() != "sql" {
		timeout := devTask.Timeout
		authorization, err := s.executor.sqlEngine.issueExecutionAuthorizationFromExecution(
			ctx, uint(execution.TenantID), parentExecutionID, executionID, lease.Attempt, lease.Token,
			[]uint{*engineID}, []SQLExecutionEffect{SQLExecutionEffectRead}, int64(timeout+30), commonExecution.AudienceDevelop,
		)
		return authorization, true, err
	}
	authorization, err := s.executor.sqlEngine.IssueSQLExecutionAuthorizationFromExecution(
		ctx, uint(execution.TenantID), parentExecutionID, executionID, *engineID,
		lease.Attempt, lease.Token, queryText, devTask.Timeout,
	)
	return authorization, true, err
}

func (s *QueryExecutionService) persistedAuthorization(
	ctx context.Context,
	execution *commonExecution.TaskExecution,
	devTask *models.DevTask,
) (*IssuedSQLExecutionAuthorization, error) {
	if execution.ExecutionAuthorizationID == nil || *execution.ExecutionAuthorizationID <= 0 ||
		execution.AuthorizationExpiresAt == nil || !execution.AuthorizationExpiresAt.After(time.Now().UTC()) ||
		execution.ActorPrincipalID == nil || *execution.ActorPrincipalID <= 0 ||
		execution.ActorTenantMembershipID == nil || *execution.ActorTenantMembershipID <= 0 ||
		execution.IssuedAuthorizationVersion == nil || *execution.IssuedAuthorizationVersion <= 0 {
		return nil, fmt.Errorf("persisted query execution authorization is incomplete or expired")
	}
	engineID := devTask.GetEngineID()
	if engineID == nil || *engineID == 0 {
		return nil, fmt.Errorf("Develop query snapshot has no engine")
	}
	engineIDs := []uint{*engineID}
	effects := []SQLExecutionEffect{SQLExecutionEffectRead}
	if s.executor.isFederatedQuery(ctx, devTask, uint(execution.TenantID)) {
		resolved, err := s.executor.federatedReadEngineIDs(ctx, devTask, uint(execution.TenantID))
		if err != nil {
			return nil, err
		}
		engineIDs = resolved
	} else if devTask.GetQueryType() == "sql" {
		queryText, _ := devTask.Content["query"].(string)
		effect, _, err := s.executor.sqlEngine.sqlExecutionAuthorizationRequest(queryText, devTask.Timeout)
		if err != nil {
			return nil, err
		}
		effects = []SQLExecutionEffect{effect}
	}
	return &IssuedSQLExecutionAuthorization{
		standaloneSQL:   devTask.GetQueryType() == "sql" && devTask.FederatedBinding == nil && execution.ParentExecutionID == nil,
		AuthorizationID: *execution.ExecutionAuthorizationID, Effects: effects, EngineIDs: engineIDs,
		ActorPrincipalID: *execution.ActorPrincipalID, ActorTenantMembershipID: *execution.ActorTenantMembershipID,
		IssuedAuthorizationVersion: *execution.IssuedAuthorizationVersion,
		ExpiresAt:                  execution.AuthorizationExpiresAt.UTC(),
	}, nil
}

func (s *QueryExecutionService) executeExistingTableResult(
	ctx context.Context,
	execution *commonExecution.TaskExecution,
	lease commonExecution.Lease,
	devTask *models.DevTask,
	parentExecutionID, executionID uuid.UUID,
) error {
	relationLocators, targetLocator, err := relationRuntimeInputs(devTask.Content, devTask.ExecutionConfig)
	if err != nil {
		return s.completeFailure(ctx, execution, lease, err, "develop.query.runtime_inputs_invalid")
	}
	engineID := devTask.GetEngineID()
	if engineID == nil || *engineID == 0 {
		return s.completeFailure(ctx, execution, lease, fmt.Errorf("relation result query has no engine"), "develop.query.engine_invalid")
	}
	target, _ := resourcetree.ParseURI(targetLocator)
	if target == nil || target.EngineID != *engineID {
		return s.completeFailure(ctx, execution, lease, fmt.Errorf("target_locator engine does not match execution_config.engine_id"), "develop.query.engine_mismatch")
	}
	authorization, err := s.executor.sqlEngine.IssueExistingTableWriteAuthorizationFromExecution(
		ctx, uint(execution.TenantID), parentExecutionID, executionID, *engineID,
		lease.Attempt, lease.Token, devTask.Timeout,
	)
	if err != nil {
		return s.completeFailure(ctx, execution, lease, err, "develop.query.authorization_failed")
	}
	if err := s.attachAuthorization(ctx, execution, lease, authorization); err != nil {
		return err
	}
	if err := s.queries.UpdateProgressWithLease(ctx, lease, 30, "执行查询"); err != nil {
		return err
	}
	engine, err := s.executor.sqlEngine.executionEngine(ctx, uint(execution.TenantID), executionID, *engineID, authorization)
	if err != nil {
		return s.completeFailure(ctx, execution, lease, err, "develop.query.engine_access_failed")
	}
	compiled, err := compileExistingTableResultQuery(devTask, relationLocators, targetLocator, engine.EngineType)
	if err != nil {
		return s.completeFailure(ctx, execution, lease, err, "develop.query.relation_compile_failed")
	}
	rawInputs, _ := mapValue(devTask.ExecutionConfig["runtime_inputs"])
	mode, _ := rawInputs["write_mode"].(string)
	if mode != "append" && mode != "overwrite" {
		return s.completeFailure(ctx, execution, lease, fmt.Errorf("write_mode must be append or overwrite"), "develop.query.runtime_inputs_invalid")
	}
	if err := s.queries.RecordQueryDispatch(ctx, execution, lease); err != nil {
		return err
	}
	timeout := devTask.Timeout
	writeCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	statement, _ := compiled.Content["query"].(string)
	result, err := s.executor.sqlEngine.executeTableResult(writeCtx, uint(execution.TenantID), engine, target, statement, compiled.RuntimeParameters, mode)
	if err != nil {
		return s.completeFailure(ctx, execution, lease, err, "develop.query.write_failed")
	}
	rowsAffected := &result.RowsAffected
	metadata, err := tableResultExecutionMetadata(execution.ExecutionID, relationLocators, targetLocator, mode, result)
	if err != nil {
		return s.completeFailure(ctx, execution, lease, err, "develop.query.write_failed")
	}
	return s.completeSuccess(ctx, execution, lease, metadata, rowsAffected)
}

// Called only after the relation contract is compiled and the write commits.
// Orchestration dependencies are deliberately not an input to resource lineage.
func tableResultExecutionMetadata(executionID string, inputs map[string]string, targetLocator, mode string, result *plugin.TableResult) (commonModels.JSONMap, error) {
	if result == nil {
		return nil, fmt.Errorf("table result evidence is missing")
	}
	names := make([]string, 0, len(inputs))
	for name := range inputs {
		names = append(names, name)
	}
	sort.Strings(names)
	refs := make([]commonExecution.LineageResourceRef, 0, len(result.Sources))
	ports := make([]string, 0, len(result.Sources))
	sourcePorts := make(map[string]string, len(result.Sources))
	for i, source := range result.Sources {
		segments := plugin.EngineCatalogPathWithoutRoot(source.Path).Segments
		if len(segments) != 2 {
			return nil, fmt.Errorf("table result source is not a schema table")
		}
		pathNames := []string{segments[0].Name, segments[1].Name}
		locator := (&resourcetree.ResourceLocator{EngineID: source.Path.EngineID, Path: pathNames, Type: resourcetree.ResourceType(segments[1].Kind)}).ToURI()
		port := fmt.Sprintf("read.%d", i)
		for _, name := range names {
			bound, err := resourcetree.ParseURI(inputs[name])
			if err == nil && bound.EngineID == source.Path.EngineID && len(bound.Path) == 2 && bound.Path[0] == pathNames[0] && bound.Path[1] == pathNames[1] {
				port = "input." + name
				break
			}
		}
		snapshot, err := commonExecution.NewLineageSchemaSnapshot(source.Fields)
		if err != nil {
			return nil, err
		}
		refs = append(refs, commonExecution.LineageResourceRef{Port: port, Locator: locator, SchemaSnapshot: snapshot})
		ports = append(ports, port)
		sourcePorts[tableResultSourceKey(source.Path)] = port
	}
	targetSnapshot, err := commonExecution.NewLineageSchemaSnapshot(result.TargetFields)
	if err != nil {
		return nil, err
	}
	operation := commonExecution.LineageOperation{Kind: "derive", Operator: "develop", InputPorts: ports, OutputPorts: []string{"target"}, FieldLineageStatus: "unavailable"}
	if result.FieldLineageComplete {
		operation.FieldLineageStatus = "complete"
		for _, mapping := range result.FieldMappings {
			inputPort := ""
			if mapping.Transformation != "generated" {
				var ok bool
				inputPort, ok = sourcePorts[tableResultSourceKey(mapping.SourcePath)]
				if !ok {
					return nil, fmt.Errorf("field mapping source is outside the table result")
				}
			}
			operation.FieldMappings = append(operation.FieldMappings, commonExecution.LineageFieldMapping{InputPort: inputPort, OutputPort: "target", SourceField: mapping.SourceField, TargetField: mapping.TargetField, Transformation: mapping.Transformation})
		}
	}
	writeMode := mode
	if mode == "overwrite" {
		writeMode = "replace"
	}
	return commonModels.JSONMap{
		"outputs":       commonModels.JSONMap{"execution_id": executionID, "target_locator": targetLocator, "row_count": result.RowsAffected},
		"lineage_facts": &commonExecution.LineageFacts{SchemaVersion: commonExecution.LineageFactsSchemaVersion, Inputs: refs, Outputs: []commonExecution.LineageResourceRef{{Port: "target", Locator: targetLocator, WriteMode: writeMode, SchemaSnapshot: targetSnapshot}}, Operations: []commonExecution.LineageOperation{operation}},
	}, nil
}

func tableResultSourceKey(path plugin.EngineCatalogPath) string {
	encoded, _ := json.Marshal(path)
	return string(encoded)
}

func (s *QueryExecutionService) executeAndComplete(
	ctx context.Context,
	execution *commonExecution.TaskExecution,
	lease commonExecution.Lease,
	devTask *models.DevTask,
	authorization *IssuedSQLExecutionAuthorization,
) error {
	if err := s.queries.UpdateProgressWithLease(ctx, lease, 30, "执行查询"); err != nil {
		return err
	}
	if authorization == nil || execution.ActorPrincipalID == nil || authorization.ActorPrincipalID != *execution.ActorPrincipalID || authorization.ActorPrincipalID <= 0 {
		return fmt.Errorf("query plaintext actor is unverified")
	}
	roles, roleErr := s.executor.sqlEngine.executionQueryRoles(ctx, execution, lease, authorization, devTask)
	if roleErr != nil {
		return s.completeQueryError(ctx, execution, lease, nil, nil, fmt.Errorf("%w: %w", protection.ErrRequired, roleErr))
	}
	if err := s.queries.RecordQueryDispatch(ctx, execution, lease); err != nil {
		return err
	}
	queryCtx, capture := protection.WithQueryCapture(ctx, dataprotection.SubjectReference{Type: "user", ID: strconv.FormatInt(authorization.ActorPrincipalID, 10)})
	capture.Roles = roles
	result, rowsAffected, queryErr := s.executor.executeQuery(
		queryCtx, devTask, execution.ExecutionID, execution.TenantID, authorization,
	)
	if queryErr != nil {
		return s.completeQueryError(ctx, execution, lease, result, rowsAffected, queryErr)
	}
	if capture.Roles != nil {
		current, err := s.executor.sqlEngine.executionQueryRoles(ctx, execution, lease, authorization, devTask)
		if err != nil {
			return s.completeQueryError(ctx, execution, lease, nil, nil, err)
		}
		capture.Roles = current
	}
	return s.completeQueryResult(ctx, execution, lease, result, rowsAffected, capture, devTask.QueryResultLimit)
}

func (s *QueryExecutionService) completeQueryResult(ctx context.Context, execution *commonExecution.TaskExecution, lease commonExecution.Lease, result commonModels.JSONMap, rowsAffected *int64, capture *protection.QueryCapture, limit int) error {
	if capture.Result != nil && len(capture.Result.RoleChoices) > 0 {
		if result == nil {
			return s.completeQueryError(ctx, execution, lease, nil, nil, protection.ErrResultRequired)
		}
		result["role_choice_delivery"] = true
	}
	metadata := queryExecutionMetadata(result)
	if content, ok := mapValue(execution.ExecutionConfig["content"]); ok {
		if window := businessWindowExecutionMetadata(execution, content); window != nil {
			metadata["business_window"] = window
		}
	}
	if capture.Result != nil {
		if limit > 0 && len(capture.Result.Result.Rows) > limit {
			capture.Result.Truncated = true
			capture.Result.Result.Rows = capture.Result.Result.Rows[:limit]
		}
		reader, ok := s.executor.sqlEngine.protectionGate.(queryResultReader)
		if !ok {
			return s.completeQueryError(ctx, execution, lease, result, rowsAffected, protection.ErrResultRequired)
		}
		current, err := reader.ReadQueryResult(ctx, int64(execution.TenantID), capture.Result, capture.Subject, capture.Roles)
		if err != nil {
			return s.completeQueryError(ctx, execution, lease, result, rowsAffected, fmt.Errorf("%w: %w", protection.ErrResultRequired, err))
		}
		if current.PlaintextExpiresAt != nil || len(capture.Result.RoleChoices) > 0 {
			retained := capture.Result
			if current.Retained != nil {
				retained = current.Retained
			}
			if err := s.executor.queryResults.put(execution.ExecutionID, lease.Attempt, lease.Token, retained, current.PlaintextExpiresAt); err != nil {
				return s.completeQueryError(ctx, execution, lease, result, rowsAffected, protection.ErrResultRequired)
			}
		}
	}
	err := s.completeSuccess(ctx, execution, lease, metadata, rowsAffected)
	if err != nil {
		if s.executor.queryResults != nil {
			s.executor.queryResults.remove(execution.ExecutionID, lease.Token)
		}
		// Never retry the failed result payload or the query. Persist only the
		// safe result-stage failure, still fenced by the original lease.
		if failureErr := s.completeFailure(ctx, execution, lease, err, "develop.query.result_invalid"); failureErr != nil {
			return errors.Join(err, failureErr)
		}
	}
	return nil
}

func (s *QueryExecutionService) attachAuthorization(
	ctx context.Context,
	execution *commonExecution.TaskExecution,
	lease commonExecution.Lease,
	authorization *IssuedSQLExecutionAuthorization,
) error {
	if authorization == nil || execution.ActorPrincipalID == nil || execution.ActorTenantMembershipID == nil ||
		execution.IssuedAuthorizationVersion == nil || authorization.ActorPrincipalID != *execution.ActorPrincipalID ||
		authorization.ActorTenantMembershipID != *execution.ActorTenantMembershipID ||
		authorization.IssuedAuthorizationVersion != *execution.IssuedAuthorizationVersion {
		return fmt.Errorf("Develop query authorization lineage does not match the parent execution")
	}
	expiresAt := authorization.ExpiresAt.UTC()
	if err := s.queries.AttachAuthorizationWithLease(ctx, lease, authorization.AuthorizationID, expiresAt); err != nil {
		return err
	}
	execution.ExecutionAuthorizationID = &authorization.AuthorizationID
	execution.AuthorizationExpiresAt = &expiresAt
	return nil
}

func (s *QueryExecutionService) completeQueryError(
	ctx context.Context,
	execution *commonExecution.TaskExecution,
	lease commonExecution.Lease,
	result commonModels.JSONMap,
	rowsAffected *int64,
	cause error,
) error {
	errorCode, message := queryErrorCode(cause), cause.Error()
	status := executionStatusForError(message)
	if errorCode == "timeout" {
		status = commonExecution.ExecutionStatusTimeout
		message = context.DeadlineExceeded.Error()
	}
	if errorCode == "cancelled" {
		status = commonExecution.ExecutionStatusCancelled
	}
	metadata := queryExecutionMetadata(result)
	if content, ok := mapValue(execution.ExecutionConfig["content"]); ok {
		if window := businessWindowExecutionMetadata(execution, content); window != nil {
			metadata["business_window"] = window
		}
	}
	fields := terminalQueryFields(metadata, rowsAffected)
	if errorCode == "" {
		errorCode = "develop.query.execution_failed"
	}
	fields["error_details"] = commonModels.JSONMap{"message": message, "code": errorCode, "diagnostic": queryExecutionFailureDiagnostic(execution, errorCode, cause)}
	return s.queries.CompleteWithLease(ctx, execution, lease, status, time.Now().UTC(), fields)
}

func (s *QueryExecutionService) completeFailure(
	ctx context.Context,
	execution *commonExecution.TaskExecution,
	lease commonExecution.Lease,
	cause error,
	code string,
) error {
	fields := terminalQueryFields(nil, nil)
	fields["error_details"] = commonModels.JSONMap{"code": code, "message": cause.Error(), "diagnostic": queryExecutionFailureDiagnostic(execution, code, cause)}
	if err := s.queries.CompleteWithLease(ctx, execution, lease, commonExecution.ExecutionStatusFailed, time.Now().UTC(), fields); err != nil {
		return fmt.Errorf("%v; complete Develop query failure: %w", cause, err)
	}
	return nil
}

func (s *QueryExecutionService) completeSuccess(
	ctx context.Context,
	execution *commonExecution.TaskExecution,
	lease commonExecution.Lease,
	metadata commonModels.JSONMap,
	rowsAffected *int64,
) error {
	if err := s.queries.CompleteWithLease(
		ctx, execution, lease, commonExecution.ExecutionStatusSuccess, time.Now().UTC(),
		terminalQueryFields(metadata, rowsAffected),
	); err != nil {
		return err
	}
	if metadata["lineage_facts"] != nil {
		s.executor.notifyExecutionLineage(ctx, uint(execution.TenantID), execution.ExecutionID)
	}
	return nil
}

func devQueryTaskFromExecution(execution *commonExecution.TaskExecution) (*models.DevTask, error) {
	if execution == nil || execution.ExecutionConfig == nil {
		return nil, &querySnapshotError{"configuration_missing", fmt.Errorf("Develop query execution snapshot is missing")}
	}
	content, ok := mapValue(execution.ExecutionConfig["content"])
	if !ok {
		return nil, &querySnapshotError{"configuration_missing", fmt.Errorf("Develop query execution content snapshot is missing")}
	}
	timeout, ok := positiveInt(execution.ExecutionConfig["timeout"])
	if !ok {
		return nil, &querySnapshotError{"timeout_invalid", fmt.Errorf("Develop query execution timeout snapshot is invalid")}
	}
	resultLimit, ok := positiveInt(execution.ExecutionConfig["query_result_limit"])
	if !ok {
		return nil, &querySnapshotError{"result_limit_invalid", fmt.Errorf("Develop query result limit snapshot is invalid")}
	}
	runtimeParameters, _ := mapValue(execution.ExecutionConfig["runtime_parameters"])
	if _, configured := content[businessWindowContentKey]; configured {
		if batchValue, exists := execution.ExecutionConfig["business_batch"]; exists {
			if runtimeParameters == nil {
				runtimeParameters = map[string]interface{}{}
			}
			if err := restoreBusinessWindowParameters(content, runtimeParameters, batchValue); err != nil {
				return nil, &querySnapshotError{"business_window_invalid", err}
			}
		} else if execution.Source == commonExecution.ModuleOrchestrator && execution.TriggerType == commonExecution.TriggerTypeScheduled {
			return nil, &querySnapshotError{"business_window_missing", fmt.Errorf("定时生产查询缺少业务批次快照")}
		}
	}
	config := models.DevTaskContent{"engine_id": execution.ExecutionConfig["engine_id"]}
	task := &models.DevTask{
		DevType: commonExecution.TaskTypeQuery, Content: models.DevTaskContent(content),
		ExecutionConfig: config, Timeout: timeout, TenantID: uint(execution.TenantID),
		RuntimeParameters: runtimeParameters, QueryResultLimit: resultLimit,
	}
	if task.GetEngineID() == nil {
		return nil, &querySnapshotError{"configuration_invalid", fmt.Errorf("Develop query execution engine snapshot is invalid")}
	}
	if err := validateDevTaskContent(task.DevType, task.Content); err != nil {
		return nil, &querySnapshotError{"query_template_invalid", err}
	}
	if err := validateDevTaskExecutionConfig(task.DevType, task.Content, task.ExecutionConfig); err != nil {
		return nil, &querySnapshotError{"query_template_invalid", err}
	}
	if err := restoreFederatedExecution(execution, task); err != nil {
		return nil, &querySnapshotError{"federated_binding_invalid", err}
	}
	if runtimeInputs, exists := execution.ExecutionConfig["runtime_inputs"]; exists {
		task.ExecutionConfig["runtime_inputs"] = runtimeInputs
	}
	return task, nil
}

func terminalQueryFields(metadata commonModels.JSONMap, rowsAffected *int64) map[string]interface{} {
	fields := map[string]interface{}{
		"progress": 100, "current_step": nil,
		"rows_affected": rowsAffected,
	}
	if metadata != nil {
		fields["metadata"] = metadata
	}
	return fields
}

func queryExecutionMetadata(result commonModels.JSONMap) commonModels.JSONMap {
	metadata := commonModels.JSONMap{}
	if result == nil {
		return metadata
	}
	if receipt, ok := result["iceberg_receipt"].(*icebergAggregateReceipt); ok {
		metadata["iceberg_receipt"] = receipt
		delete(result, "iceberg_receipt")
	}
	metadata["result"] = result
	if payload, err := json.Marshal(result); err == nil {
		metadata["result_size_bytes"] = int64(len(payload))
	}
	return metadata
}

func relationRuntimeInputs(content, config models.DevTaskContent) (map[string]string, string, error) {
	raw, ok := mapValue(config["runtime_inputs"])
	if !ok {
		return nil, "", fmt.Errorf("runtime_inputs are required")
	}
	bindings, hasRelationParameters, err := relationParameterBindingsFromContent(content)
	if err != nil || !hasRelationParameters {
		if err == nil {
			err = fmt.Errorf("relation query parameters are required")
		}
		return nil, "", err
	}
	relationLocators := make(map[string]string, len(bindings))
	for _, binding := range bindings {
		value, exists := mapValue(raw[binding.Name])
		locatorText, valueOK := value["locator"].(string)
		locator, parseErr := resourcetree.ParseURI(strings.TrimSpace(locatorText))
		if !exists || !valueOK || parseErr != nil || locator.Type != resourcetree.TypeTable {
			return nil, "", fmt.Errorf("query parameter %s must bind a table ResourceLocator", binding.Name)
		}
		relationLocators[binding.Name] = locator.ToURI()
	}
	targetText, ok := raw["target_locator"].(string)
	target, parseErr := resourcetree.ParseURI(strings.TrimSpace(targetText))
	if !ok || parseErr != nil || target.Type != resourcetree.TypeTable {
		return nil, "", fmt.Errorf("target_locator must identify a table")
	}
	return relationLocators, target.ToURI(), nil
}

func mapValue(value interface{}) (map[string]interface{}, bool) {
	switch typed := value.(type) {
	case map[string]interface{}:
		return typed, true
	case commonModels.JSONMap:
		return map[string]interface{}(typed), true
	case models.DevTaskContent:
		return map[string]interface{}(typed), true
	default:
		return nil, false
	}
}

func positiveInt(value interface{}) (int, bool) {
	parsed, ok := positiveInt64(value)
	return int(parsed), ok && int64(int(parsed)) == parsed
}

// Only standalone SQL has a sealed engine EA before claim. Parent-derived
// queries bind their EA later, and federated queries have their own scope.
func (s *QueryExecutionService) admitQuery(ctx context.Context, item *commonExecution.TaskExecution) (*time.Time, error) {
	task, err := devQueryTaskFromExecution(item)
	if err != nil {
		return nil, client.ErrDevelopQueryDenied
	}
	if task.GetQueryType() != "sql" || task.FederatedBinding != nil {
		return nil, nil
	}
	raw, _ := task.Content["query"].(string)
	effect, err := ClassifySQLExecutionEffect(raw)
	if err != nil {
		return nil, client.ErrDevelopQueryDenied
	}
	if effect != SQLExecutionEffectRead && effect != SQLExecutionEffectWrite {
		return nil, nil
	}
	if item.ExecutionAuthorizationID == nil || *item.ExecutionAuthorizationID <= 0 || item.TenantID <= 0 || item.AuthorizationExpiresAt == nil || !item.AuthorizationExpiresAt.After(time.Now()) {
		return nil, client.ErrDevelopQueryDenied
	}
	system := s.executor.sqlEngine.systemService
	if system == nil {
		return nil, fmt.Errorf("System admission unavailable")
	}
	proof := &client.DevelopQueryAdmission{Attempt: item.Attempt}
	if item.LeaseToken != nil {
		proof.LeaseToken = *item.LeaseToken
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return system.WithTenantID(uint(item.TenantID)).CheckDevelopQueryAdmission(ctx, strconv.FormatInt(*item.ExecutionAuthorizationID, 10), client.ExecutionEngineAccessRequest{
		ExecutionID: item.ExecutionID, EngineID: strconv.FormatUint(uint64(*task.GetEngineID()), 10), RequiredEffects: []string{string(effect)}, DevelopAdmission: proof,
	})
}
