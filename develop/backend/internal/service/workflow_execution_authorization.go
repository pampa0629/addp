package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	commonClient "github.com/addp/common/client"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/resourcetree"
	"github.com/addp/develop/backend/internal/models"
	"github.com/google/uuid"
)

type IssuedWorkflowExecutionAuthorization struct {
	AuthorizationID            int64
	EngineEffects              map[uint][]string
	Effects                    []string
	ActorPrincipalID           int64
	ActorTenantMembershipID    int64
	IssuedAuthorizationVersion int64
	ExpiresAt                  time.Time
}

type workflowExecutionAuthorizationPlan struct {
	writes        []workflowWriteStep
	semantic      bool
	engineEffects map[uint][]string
	accesses      []commonClient.ExecutionEngineAccessScope
	expiresIn     int64
	fileSources   []commonExecution.DevelopFileSourceIntent
}

func (e *DevExecutor) prepareWorkflowExecutionAuthorization(
	ctx context.Context,
	devTask *models.DevTask,
	tenantID uint,
	userAccessToken string,
	executionID string,
	privateSources *[]commonExecution.DevelopFileSourceIntent,
) (*IssuedWorkflowExecutionAuthorization, error) {
	if devTask == nil || devTask.DevType != commonExecution.TaskTypeWorkflow {
		return nil, nil
	}
	if e.operatorDiscovery == nil || e.sqlEngine == nil || e.sqlEngine.executionAuthorizations == nil {
		return nil, fmt.Errorf("工作流执行授权服务不可用")
	}
	if strings.TrimSpace(userAccessToken) == "" {
		return nil, fmt.Errorf("异步工作流执行必须由当前 User Access Token 派生 Execution Authorization")
	}
	plan, err := e.buildWorkflowExecutionAuthorizationPlan(ctx, devTask, tenantID)
	if err != nil {
		return nil, err
	}
	if len(plan.fileSources) != 0 {
		if privateSources == nil {
			return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		*privateSources = plan.fileSources
		return nil, nil
	}
	parsedExecutionID, err := uuid.Parse(executionID)
	if err != nil {
		return nil, fmt.Errorf("执行 ID 无效: %w", err)
	}
	issued, err := e.sqlEngine.executionAuthorizations.Issue(ctx, userAccessToken, commonClient.IssueExecutionAuthorizationRequest{
		Audience: "develop", ExecutionID: parsedExecutionID.String(), Accesses: plan.accesses,
		ExpiresIn: plan.expiresIn,
	})
	if err != nil {
		return nil, fmt.Errorf("签发工作流执行授权失败: %w", err)
	}
	return issuedWorkflowExecutionAuthorization(issued, tenantID, plan)
}

func (e *DevExecutor) prepareWorkflowExecutionAuthorizationFromExecution(
	ctx context.Context,
	devTask *models.DevTask,
	tenantID uint,
	parentExecutionID uuid.UUID,
	executionID uuid.UUID,
	lease commonExecution.Lease,
) (*IssuedWorkflowExecutionAuthorization, error) {
	if devTask == nil || devTask.DevType != commonExecution.TaskTypeWorkflow {
		return nil, nil
	}
	if e.operatorDiscovery == nil || e.sqlEngine == nil || e.sqlEngine.systemService == nil ||
		parentExecutionID == uuid.Nil || executionID == uuid.Nil || lease.ExecutionID != executionID.String() || lease.TenantID != int(tenantID) || lease.Attempt <= 0 || lease.Token == "" {
		return nil, fmt.Errorf("工作流执行授权服务不可用")
	}
	plan, err := e.buildWorkflowExecutionAuthorizationPlan(ctx, devTask, tenantID)
	if err != nil {
		return nil, err
	}
	if len(plan.fileSources) != 0 {
		return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
	}
	issued, err := e.sqlEngine.systemService.WithTenantID(tenantID).IssueExecutionAuthorizationFromExecution(
		ctx,
		commonClient.IssueExecutionAuthorizationFromExecutionRequest{
			ParentExecutionID: parentExecutionID.String(), Audience: "develop",
			ExecutionID: executionID.String(), Accesses: plan.accesses,
			Attempt: lease.Attempt, LeaseToken: lease.Token,
			ExpiresIn: plan.expiresIn,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("从父执行签发工作流执行授权失败: %w", err)
	}
	return issuedWorkflowExecutionAuthorization(issued, tenantID, plan)
}

func (e *DevExecutor) buildWorkflowExecutionAuthorizationPlan(
	ctx context.Context,
	devTask *models.DevTask,
	tenantID uint,
) (*workflowExecutionAuthorizationPlan, error) {
	workflowDefinition, ok := devTask.Content["workflow_definition"].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("工作流定义无效")
	}
	workflowEngineID := workflowEngineIDFromExecutionConfig(devTask.ExecutionConfig)
	if workflowEngineID == 0 {
		return nil, fmt.Errorf("工作流执行必须提供 execution_config.engine_id")
	}
	operators, err := e.operatorDiscovery.GetOperatorsByWorkflowEngineIDForTenant(ctx, workflowEngineID, tenantID)
	if err != nil {
		return nil, err
	}
	operatorByName := make(map[string]PublicOperatorDescriptor, len(operators)*2)
	for _, operator := range operators {
		operatorByName[operator.ID] = operator
		operatorByName[operator.Name] = operator
	}
	tasks, ok := workflowTasksFromInterface(workflowDefinition["tasks"])
	if !ok || len(tasks) == 0 {
		return nil, fmt.Errorf("工作流定义缺少有效 tasks")
	}

	engineEffects := make(map[uint]map[string]struct{})
	allEffects := make(map[string]struct{})
	var writes []workflowWriteStep
	var fileSources []commonExecution.DevelopFileSourceIntent
	var rasterSources []map[string]interface{}
	var fileSaves []map[string]interface{}
	resourceOperators := 0
	semantic := false
	fileEffectsAllowed := true
	for index, task := range tasks {
		operatorName := strings.TrimSpace(stringParam(task, "operator"))
		operator, exists := operatorByName[operatorName]
		if !exists {
			return nil, fmt.Errorf("任务 %d 的算子不存在或不支持 workflow: %s", index, operatorName)
		}
		if operator.EngineType == "ai_workflow" && !semantic {
			if _, err := segmentationFromDAG(workflowDefinition); err != nil {
				return nil, &ExecutionParametersError{Cause: err}
			}
			semantic = true
		}
		for _, effect := range operator.Effects {
			allEffects[effect] = struct{}{}
			if effect == "write" {
				writes = append(writes, workflowWriteStep{node: stringParam(task, "id"), runtime: operator.EngineType, operator: operator.ID})
			}
			if effect != "read" && !(operator.EngineType == "geopython_workflow" && (operator.ID == "save" || operator.ID == "raster_save") && effect == "write") {
				fileEffectsAllowed = false
			}
		}
		params, _ := task["params"].(map[string]interface{})
		if operator.EngineType == "geopython_workflow" && operator.ID == "load" {
			source, err := e.privateFileSource(ctx, tenantID, stringParam(task, "id"), stringParam(params, "locator"))
			if err != nil {
				return nil, err
			}
			if source != nil {
				fileSources = append(fileSources, *source)
			}
		}
		if operator.EngineType == "geopython_workflow" && operator.ID == "raster_load" {
			rasterSources = append(rasterSources, task)
		}
		if operator.EngineType == "geopython_workflow" && (operator.ID == "save" || operator.ID == "raster_save") {
			fileSaves = append(fileSaves, task)
		}
		adapter, hasAdapter := workflowOperatorAdapterSpecFor(operator.EngineType, operator.ID)
		if !hasAdapter {
			continue
		}
		if adapter.AccessPlan != nil || len(adapter.ResourceInputs) != 0 || len(adapter.ResourceOutputs) != 0 {
			resourceOperators++
		}
		for _, input := range adapter.ResourceInputs {
			if err := addLocatorEngineEffect(engineEffects, params, input.PublicParam, "read"); err != nil {
				return nil, fmt.Errorf("任务 %d 输入资源无效: %w", index, err)
			}
		}
		if adapter.AccessPlan != nil {
			if adapter.AccessPlan.SourceKind != "" {
				if err := addLocatorEngineEffect(engineEffects, params, "locator", "read"); err != nil {
					return nil, fmt.Errorf("任务 %d 源资源无效: %w", index, err)
				}
			}
			if adapter.AccessPlan.TargetKind != "" {
				if err := addLocatorEngineEffect(engineEffects, params, "target_parent_locator", "write"); err != nil {
					return nil, fmt.Errorf("任务 %d 目标资源无效: %w", index, err)
				}
				if adapter.AccessPlan.BatchOutput {
					if err := addLocatorEngineEffect(engineEffects, params, "target_parent_locator", "read"); err != nil {
						return nil, err
					}
				}
			}
			continue
		}
		for _, output := range adapter.ResourceOutputs {
			if err := addLocatorEngineEffect(engineEffects, params, output.ParentParam, "write"); err != nil {
				return nil, fmt.Errorf("任务 %d 输出资源无效: %w", index, err)
			}
			if operator.EngineType == "spark_workflow" && operator.ID == "save" {
				if locator, err := resourcetree.ParseURI(stringParam(params, output.ParentParam)); err == nil && (locator.Type == resourcetree.TypeBucket || locator.Type == resourcetree.TypePrefix) {
					addEngineEffect(engineEffects, locator.EngineID, "read")
				}
			}
			for _, effect := range operator.Effects {
				if effect != "ddl" {
					continue
				}
				value := strings.TrimSpace(stringParam(params, output.ParentParam))
				if value == "" {
					continue
				}
				locator, err := resourcetree.ParseURI(value)
				if err != nil {
					return nil, fmt.Errorf("任务 %d 输出资源无效: %w", index, err)
				}
				if locator.Type == resourcetree.TypeSchema || locator.Type == resourcetree.TypeDatabase {
					addEngineEffect(engineEffects, locator.EngineID, "ddl")
				}
			}
		}
	}
	if len(allEffects) == 0 {
		return nil, fmt.Errorf("工作流未声明任何执行效果")
	}
	if len(fileSources) == 0 && len(rasterSources) != 0 && len(fileSaves) != 0 {
		var err error
		fileSources, err = e.privateTIFFSaveSources(ctx, tenantID, rasterSources, fileSaves, resourceOperators)
		if err != nil {
			return nil, err
		}
	} else if len(fileSources) != 0 {
		for _, task := range rasterSources {
			params, _ := task["params"].(map[string]interface{})
			source, err := e.privateTIFFSource(ctx, tenantID, stringParam(task, "id"), stringParam(params, "locator"))
			if err != nil {
				return nil, err
			}
			if source == nil {
				return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
			}
			fileSources = append(fileSources, *source)
		}
	}
	if len(fileSources) != 0 {
		if !fileEffectsAllowed {
			return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		if _, hasRead := allEffects["read"]; !hasRead {
			return nil, &ExecutionParametersError{Cause: errFileWorkflowInputs}
		}
		return &workflowExecutionAuthorizationPlan{fileSources: fileSources}, nil
	}
	effects := orderedWorkflowEffects(allEffects)
	for _, effect := range effects {
		addEngineEffect(engineEffects, workflowEngineID, effect)
	}
	var executionConfig models.WorkflowExecutionConfig
	encodedConfig, err := json.Marshal(devTask.ExecutionConfig)
	if err != nil {
		return nil, fmt.Errorf("序列化工作流执行配置失败: %w", err)
	}
	if err := json.Unmarshal(encodedConfig, &executionConfig); err != nil {
		return nil, fmt.Errorf("解析工作流执行配置失败: %w", err)
	}
	if rawID, configured := executionConfig.EngineSpecific["spark_cluster_id"]; configured {
		engineID, err := positiveUintFromInterface(rawID)
		if err != nil {
			return nil, fmt.Errorf("spark_cluster_id 无效: %w", err)
		}
		addEngineEffect(engineEffects, engineID, "read")
		allEffects["read"] = struct{}{}
		effects = orderedWorkflowEffects(allEffects)
	}

	engineIDs := make([]uint, 0, len(engineEffects))
	for engineID := range engineEffects {
		engineIDs = append(engineIDs, engineID)
	}
	sort.Slice(engineIDs, func(i, j int) bool { return engineIDs[i] < engineIDs[j] })
	timeout := devTask.Timeout
	if timeout <= 0 {
		timeout = 300
	}
	expiresIn := timeout + 60
	if expiresIn > 3600 {
		expiresIn = 3600
	}
	normalizedEngineEffects := make(map[uint][]string, len(engineEffects))
	for engineID, values := range engineEffects {
		normalizedEngineEffects[engineID] = orderedWorkflowEffects(values)
	}
	accesses := make([]commonClient.ExecutionEngineAccessScope, 0, len(engineIDs))
	for _, engineID := range engineIDs {
		accesses = append(accesses, commonClient.ExecutionEngineAccessScope{
			EngineID: strconv.FormatUint(uint64(engineID), 10),
			Effects:  append([]string(nil), normalizedEngineEffects[engineID]...),
		})
	}
	return &workflowExecutionAuthorizationPlan{
		semantic:      semantic,
		writes:        writes,
		engineEffects: normalizedEngineEffects,
		accesses:      accesses,
		expiresIn:     int64(expiresIn),
	}, nil
}

func issuedWorkflowExecutionAuthorization(
	issued *commonClient.IssuedExecutionAuthorization,
	tenantID uint,
	plan *workflowExecutionAuthorizationPlan,
) (*IssuedWorkflowExecutionAuthorization, error) {
	if issued == nil || plan == nil || issued.TenantID != strconv.FormatUint(uint64(tenantID), 10) {
		return nil, fmt.Errorf("工作流执行授权租户与当前上下文不一致")
	}
	authorizationID, err := parseIssuedAuthorizationID(issued.ID)
	if err != nil {
		return nil, err
	}
	actorPrincipalID, err := parseIssuedAuthorizationID(issued.ActorPrincipalID)
	if err != nil {
		return nil, err
	}
	membershipID, err := parseIssuedAuthorizationID(issued.TenantMembershipID)
	if err != nil {
		return nil, err
	}
	authorizationVersion, err := parseIssuedAuthorizationID(issued.IssuedAuthorizationVersion)
	if err != nil {
		return nil, err
	}
	return &IssuedWorkflowExecutionAuthorization{
		AuthorizationID: authorizationID, EngineEffects: plan.engineEffects,
		Effects:          append([]string(nil), workflowEffectUnion(plan.engineEffects)...),
		ActorPrincipalID: actorPrincipalID, ActorTenantMembershipID: membershipID,
		IssuedAuthorizationVersion: authorizationVersion, ExpiresAt: issued.ExpiresAt.UTC(),
	}, nil
}

func workflowEffectUnion(engineEffects map[uint][]string) []string {
	values := make(map[string]struct{})
	for _, effects := range engineEffects {
		for _, effect := range effects {
			values[effect] = struct{}{}
		}
	}
	return orderedWorkflowEffects(values)
}

func addLocatorEngineEffect(engineEffects map[uint]map[string]struct{}, params map[string]interface{}, name, effect string) error {
	value := strings.TrimSpace(stringParam(params, name))
	if value == "" {
		return nil
	}
	locator, err := resourcetree.ParseURI(value)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	addEngineEffect(engineEffects, locator.EngineID, effect)
	return nil
}

func addEngineEffect(engineEffects map[uint]map[string]struct{}, engineID uint, effect string) {
	if engineID == 0 || effect == "" {
		return
	}
	if engineEffects[engineID] == nil {
		engineEffects[engineID] = make(map[string]struct{})
	}
	engineEffects[engineID][effect] = struct{}{}
}

func orderedWorkflowEffects(values map[string]struct{}) []string {
	order := []string{"read", "write", "ddl", "external_effect"}
	result := make([]string, 0, len(values))
	for _, effect := range order {
		if _, exists := values[effect]; exists {
			result = append(result, effect)
		}
	}
	return result
}
