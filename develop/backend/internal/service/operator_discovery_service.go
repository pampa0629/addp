package service

import (
	"context"
	"fmt"
	"strings"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	engineselection "github.com/addp/common/engine/selection"
	"github.com/addp/common/engine/workflowaccess"
	commoni18n "github.com/addp/common/middleware/i18n"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/taskprovider"
)

// OperatorDiscoveryService 工作流算子发现服务
// 负责从所有注册的工作流运行时引擎获取算子列表并合并缓存。
type OperatorDiscoveryService struct {
	getRuntimeDescriptor  func(context.Context, uint, uint) (*commonModels.EngineRuntimeDescriptor, error)
	listWorkflowOperators func(context.Context, *commonModels.Engine) ([]commonModels.OperatorDescriptor, error)
}

type PublicOperatorDescriptor struct {
	commonModels.OperatorDescriptor
	PublicParameters []commonModels.ParameterDescriptor `json:"public_parameters"`
}

type WorkflowValidationIssue struct {
	Code    string `json:"code"`
	Path    string `json:"path"`
	Message string `json:"message"`
}

type WorkflowValidationResult struct {
	Valid            bool                      `json:"valid"`
	WorkflowEngineID uint                      `json:"workflow_engine_id"`
	Errors           []WorkflowValidationIssue `json:"errors"`
	Warnings         []WorkflowValidationIssue `json:"warnings"`
}

// NewOperatorDiscoveryService 创建算子发现服务
func NewOperatorDiscoveryService(systemClient *commonClient.SystemServiceClient) *OperatorDiscoveryService {
	return &OperatorDiscoveryService{
		getRuntimeDescriptor: func(ctx context.Context, tenantID, engineID uint) (*commonModels.EngineRuntimeDescriptor, error) {
			return systemClient.WithTenantID(tenantID).GetEngineRuntimeDescriptor(ctx, engineID)
		},
		listWorkflowOperators: dbbridge.ListWorkflowOperators,
	}
}

func (s *OperatorDiscoveryService) GetOperatorsByWorkflowEngineIDForTenant(
	ctx context.Context,
	workflowEngineID uint,
	tenantID uint,
) ([]PublicOperatorDescriptor, error) {
	return s.getOperatorsByWorkflowEngineID(ctx, workflowEngineID, tenantID)
}

func (s *OperatorDiscoveryService) getOperatorsByWorkflowEngineID(
	ctx context.Context,
	workflowEngineID uint,
	tenantID uint,
) ([]PublicOperatorDescriptor, error) {
	if workflowEngineID == 0 {
		return nil, fmt.Errorf("workflow_engine_id 必须大于 0")
	}

	descriptor, err := s.getRuntimeDescriptor(ctx, tenantID, workflowEngineID)
	if err != nil {
		return nil, fmt.Errorf("查询工作流引擎失败: %w", err)
	}
	engine := descriptor.AsEngine()
	if engine == nil {
		return nil, fmt.Errorf("工作流引擎不存在: %d", workflowEngineID)
	}
	if !engineselection.IsAvailableForComputeEntrypoint(engine, "workflow") {
		return nil, fmt.Errorf("工作流引擎当前不可用或不具备 compute.workflow 能力: %d", workflowEngineID)
	}

	operators, err := s.listWorkflowOperators(ctx, engine)
	if err != nil {
		return nil, fmt.Errorf("引擎 %s 获取算子失败: %w", engine.Name, err)
	}

	workflowOperators := workflowCapableOperators(operators)
	if err := validateWorkflowOperatorContracts(engine.EngineType, workflowOperators); err != nil {
		return nil, err
	}
	return publicWorkflowOperators(engine, workflowOperators), nil
}

func (s *OperatorDiscoveryService) ValidateWorkflowForTenant(
	ctx context.Context,
	workflowEngineID uint,
	workflowDefinition map[string]interface{},
	tenantID uint,
) (*WorkflowValidationResult, error) {
	return s.validateWorkflow(ctx, workflowEngineID, workflowDefinition, tenantID, nil)
}

func (s *OperatorDiscoveryService) validateWorkflow(
	ctx context.Context,
	workflowEngineID uint,
	workflowDefinition map[string]interface{},
	tenantID uint,
	savedInputs any,
) (*WorkflowValidationResult, error) {
	result := &WorkflowValidationResult{
		Valid:            false,
		WorkflowEngineID: workflowEngineID,
		Errors:           []WorkflowValidationIssue{},
		Warnings:         []WorkflowValidationIssue{},
	}
	if err := ValidateWorkflowDefinition(workflowDefinition); err != nil {
		result.Errors = append(result.Errors, WorkflowValidationIssue{
			Code:    "invalid_definition",
			Path:    "workflow_definition",
			Message: err.Error(),
		})
		return result, nil
	}

	operators, err := s.getOperatorsByWorkflowEngineID(ctx, workflowEngineID, tenantID)
	if err != nil {
		return nil, err
	}
	operatorByName := make(map[string]PublicOperatorDescriptor, len(operators)*2)
	for _, operator := range operators {
		operatorByName[operator.ID] = operator
		operatorByName[operator.Name] = operator
	}

	tasks, _ := workflowTasksFromInterface(workflowDefinition["tasks"])
	for index, task := range tasks {
		operatorName, _ := task["operator"].(string)
		operator, exists := operatorByName[operatorName]
		operatorPath := fmt.Sprintf("workflow_definition.tasks[%d].operator", index)
		if !exists {
			result.Errors = append(result.Errors, WorkflowValidationIssue{
				Code:    "operator_not_found",
				Path:    operatorPath,
				Message: fmt.Sprintf("目标工作流引擎不存在算子: %s", operatorName),
			})
			continue
		}

		params, _ := task["params"].(map[string]interface{})
		parameterByName := make(map[string]commonModels.ParameterDescriptor, len(operator.PublicParameters))
		for _, parameter := range operator.PublicParameters {
			if parameter.ParamType == "ui" {
				continue
			}
			parameterByName[parameter.Name] = parameter
			if parameter.Required {
				if _, ok := params[parameter.Name]; !ok {
					result.Errors = append(result.Errors, WorkflowValidationIssue{
						Code:    "required_parameter_missing",
						Path:    fmt.Sprintf("workflow_definition.tasks[%d].params.%s", index, parameter.Name),
						Message: fmt.Sprintf("算子 %s 缺少必填公开参数: %s", operatorName, parameter.Name),
					})
				}
			}
		}
		for name := range params {
			parameter, ok := parameterByName[name]
			if !ok {
				result.Errors = append(result.Errors, WorkflowValidationIssue{
					Code:    "parameter_not_public",
					Path:    fmt.Sprintf("workflow_definition.tasks[%d].params.%s", index, name),
					Message: fmt.Sprintf("算子 %s 未声明公开参数: %s", operatorName, name),
				})
				continue
			}
			if parameter.ParamType != "input" && parameter.ParamType != "resource" && !isWorkflowReference(params[name]) {
				if schema := workflowProvidedParameterTypeSchema(parameter); schema != nil {
					check := map[string]interface{}{"type": "object", "properties": map[string]interface{}{name: schema}, "additionalProperties": false}
					if err := taskprovider.ValidateExecutionParameters(check, map[string]interface{}{name: params[name]}, taskprovider.ParameterValidationOptions{}); err != nil {
						result.Errors = append(result.Errors, WorkflowValidationIssue{Code: "parameter_type_invalid", Path: fmt.Sprintf("workflow_definition.tasks[%d].params.%s", index, name), Message: fmt.Sprintf("parameter type differs from operator declaration: %s", name)})
					}
				}
			}
			validRasterReference := true
			switch {
			case parameter.Type == "raster" || parameter.Type == "raster_tiles":
				validRasterReference = isWorkflowReference(params[name])
			case parameter.Type == "array" && (parameter.ItemType == "raster" || parameter.ItemType == "raster_tiles"):
				references, ok := params[name].([]interface{})
				validRasterReference = ok && len(references) > 0
				for _, reference := range references {
					validRasterReference = validRasterReference && isWorkflowReference(reference)
				}
			}
			if !validRasterReference {
				result.Errors = append(result.Errors, WorkflowValidationIssue{
					Code:    "raster_reference_required",
					Path:    fmt.Sprintf("workflow_definition.tasks[%d].params.%s", index, name),
					Message: fmt.Sprintf("算子 %s 的栅格输入 %s 必须引用当前工作流的栅格端口", operatorName, name),
				})
			}
		}
	}

	// dbbridge validates every operator against the registered engine type.
	if len(result.Errors) == 0 && len(operators) > 0 && operators[0].EngineType == "ai_workflow" {
		inputs, ok := mapValue(savedInputs)
		if _, err := segmentationFromDAG(workflowDefinition); err != nil || (savedInputs != nil && (!ok || len(inputs) != 0)) {
			result.Errors = append(result.Errors, WorkflowValidationIssue{
				Code: "semantic_workflow_invalid", Path: "workflow_definition.tasks", Message: errSemanticBinding.Error(),
			})
		}
	}
	result.Valid = len(result.Errors) == 0
	return result, nil
}

func validateWorkflowOperatorContracts(engineType string, operators []commonModels.OperatorDescriptor) error {
	for _, operator := range operators {
		if len(operator.Effects) == 0 {
			return fmt.Errorf("workflow engine %s operator %s 的 Runtime Operator Spec 必须声明非空 effects", engineType, operator.ID)
		}
		seenEffects := make(map[string]struct{}, len(operator.Effects))
		for _, effect := range operator.Effects {
			switch effect {
			case "read", "write", "ddl", "external_effect":
			default:
				return fmt.Errorf("workflow engine %s operator %s 声明了不支持的 effect %s", engineType, operator.ID, effect)
			}
			if _, duplicated := seenEffects[effect]; duplicated {
				return fmt.Errorf("workflow engine %s operator %s 重复声明 effect %s", engineType, operator.ID, effect)
			}
			seenEffects[effect] = struct{}{}
		}
		parameterNames := make(map[string]struct{}, len(operator.Parameters))
		for _, parameter := range operator.Parameters {
			if _, duplicated := parameterNames[parameter.Name]; duplicated {
				return fmt.Errorf("workflow engine %s operator %s 的 Runtime Operator Spec 重复声明参数 %s", engineType, operator.ID, parameter.Name)
			}
			if parameter.UIType == "resource_tree_picker" || parameter.ParamType == "ui" {
				return fmt.Errorf("workflow engine %s operator %s 的 Runtime Operator Spec 不允许包含 UI 参数 %s", engineType, operator.ID, parameter.Name)
			}
			switch parameter.Name {
			case "locator", "target_parent_locator", "target_name":
				return fmt.Errorf("workflow engine %s operator %s 的 Runtime Operator Spec 不允许包含公开资源参数 %s", engineType, operator.ID, parameter.Name)
			}
			parameterNames[parameter.Name] = struct{}{}
		}

		adapterSpec, hasAdapterSpec := workflowOperatorAdapterSpecFor(engineType, operator.ID)
		if !hasAdapterSpec {
			continue
		}
		for runtimeParam := range workflowAdapterRuntimeParams(adapterSpec) {
			if runtimeParam == "engine_id" {
				continue
			}
			if _, ok := parameterNames[runtimeParam]; !ok {
				return fmt.Errorf("workflow engine %s operator %s 缺少 adapter spec 声明的运行时参数 %s", engineType, operator.ID, runtimeParam)
			}
		}
	}
	return nil
}

func publicWorkflowOperators(engine *commonModels.Engine, operators []commonModels.OperatorDescriptor) []PublicOperatorDescriptor {
	result := make([]PublicOperatorDescriptor, 0, len(operators))
	for _, operator := range operators {
		public := PublicOperatorDescriptor{
			OperatorDescriptor: operator,
			PublicParameters:   publicOperatorParameters(engine, operator),
		}
		public.LocalizeAdapterParameters(engine.EngineType, commoni18n.DefaultLang)
		result = append(result, public)
	}
	return result
}

// LocalizeAdapterParameters resolves owner message IDs without changing runtime metadata.
func (operator *PublicOperatorDescriptor) LocalizeAdapterParameters(engineType, language string) {
	spec, ok := workflowOperatorAdapterSpecFor(engineType, operator.ID)
	if !ok {
		return
	}
	for index := range operator.PublicParameters {
		parameter := &operator.PublicParameters[index]
		if presentation, exists := spec.ParameterPresentation[parameter.Name]; exists {
			parameter.DisplayName = commoni18n.ForLanguage(language, presentation.DisplayName)
			parameter.Description = commoni18n.ForLanguage(language, presentation.Description)
		}
	}
	for _, declared := range spec.PublicParameters {
		for index := range operator.PublicParameters {
			parameter := &operator.PublicParameters[index]
			if parameter.Name != declared.Name {
				continue
			}
			if strings.HasPrefix(declared.DisplayName, "develop.") {
				parameter.DisplayName = commoni18n.ForLanguage(language, declared.DisplayName)
			}
			if strings.HasPrefix(declared.Description, "develop.") {
				parameter.Description = commoni18n.ForLanguage(language, declared.Description)
			}
		}
	}
}

func publicOperatorParameters(engine *commonModels.Engine, operator commonModels.OperatorDescriptor) []commonModels.ParameterDescriptor {
	adapterSpec, _ := workflowOperatorAdapterSpecFor(engine.EngineType, operator.ID)
	runtimeParams := workflowAdapterRuntimeParams(adapterSpec)
	result := make([]commonModels.ParameterDescriptor, 0, len(operator.Parameters)+len(adapterSpec.PublicParameters))
	for _, parameter := range operator.Parameters {
		if _, internal := runtimeParams[parameter.Name]; internal {
			continue
		}
		result = append(result, parameter)
	}
	for _, parameter := range adapterSpec.PublicParameters {
		if parameter.UIType == "resource_tree_picker" {
			// Adapter maps operations; the runtime instance alone supplies connector facts.
			config := make(map[string]interface{}, len(parameter.UIConfig)+2)
			for key, value := range parameter.UIConfig {
				config[key] = value
			}
			binding, _ := config["resource_binding"].(map[string]interface{})
			operation := "read"
			if binding["mode"] == "target" {
				operation = "write"
				if engine.EngineType == "geopython_workflow" {
					switch operator.ID {
					case "save":
						config["create_directory_params"] = map[string]string{"mode": "fail"}
					case "raster_save":
						config["create_directory_params"] = map[string]string{"profile": "cog", "write_mode": "create"}
					}
				}
			}
			if adapterSpec.AccessPlan == nil {
				config["engine_types"] = workflowStorageAccess(engine).EngineTypes(operation)
			} else {
				methods := []string{workflowaccess.MethodMountedPath, workflowaccess.MethodObjectStore}
				if operation == "read" && adapterSpec.AccessPlan.SourceAccessMethods != nil {
					methods = adapterSpec.AccessPlan.SourceAccessMethods
				}
				if operation == "write" && adapterSpec.AccessPlan.TargetAccessMethods != nil {
					methods = adapterSpec.AccessPlan.TargetAccessMethods
				}
				config["engine_types"] = workflowaccess.EngineTypesForAccessMethods(methods)
			}
			config["storage_operation"] = operation
			parameter.UIConfig = config
		}
		result = append(result, parameter)
	}
	return result
}

func workflowCapableOperators(operators []commonModels.OperatorDescriptor) []commonModels.OperatorDescriptor {
	result := make([]commonModels.OperatorDescriptor, 0, len(operators))
	for _, operator := range operators {
		if operatorSupportsExecutionMode(operator, "workflow") {
			result = append(result, operator)
		}
	}
	return result
}

func operatorSupportsExecutionMode(operator commonModels.OperatorDescriptor, mode string) bool {
	for _, item := range operator.ExecutionModes {
		if item == mode {
			return true
		}
	}
	return false
}

func workflowStorageAccess(engine *commonModels.Engine) *plugin.WorkflowStorageAccessCapability {
	if engine == nil {
		return nil
	}
	caps, err := engineselection.ParseCapabilities(engine.Capabilities)
	if err != nil || caps == nil || caps.Compute == nil || caps.Compute.Workflow == nil {
		return nil
	}
	return caps.Compute.Workflow.StorageAccess
}

// Validate only declared JSON value types; Runtime retains domain validation.
func workflowProvidedParameterTypeSchema(parameter commonModels.ParameterDescriptor) map[string]interface{} {
	switch parameter.Type {
	case "string", "integer", "int", "float", "double", "number", "boolean", "array", "object":
		schema := map[string]interface{}{"type": normalizeWorkflowParameterType(parameter.Type)}
		if parameter.Type == "array" && parameter.ItemType != "" {
			if items := workflowProvidedParameterTypeSchema(commonModels.ParameterDescriptor{Type: parameter.ItemType}); items != nil {
				schema["items"] = items
			}
		}
		if parameter.Type == "object" && len(parameter.Properties) > 0 {
			properties := map[string]interface{}{}
			for name, property := range parameter.Properties {
				if value := workflowProvidedParameterTypeSchema(property); value != nil {
					properties[name] = value
				}
			}
			schema["properties"] = properties
		}
		return schema
	default:
		return nil // runtime data handles are validated by their existing binding rules
	}
}
