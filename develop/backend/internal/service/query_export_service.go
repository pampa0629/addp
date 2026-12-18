package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	commonAPI "github.com/addp/common/api"
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
	"github.com/addp/common/exportartifact"
	"github.com/addp/common/format"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/develop/backend/internal/models"
	"strconv"
)

var (
	ErrQueryExportUnsupported = errors.New("query export unsupported")
	ErrQueryExportInvalid     = errors.New("invalid query export")
	ErrQueryExportNotFound    = errors.New("query execution not found")
	ErrQueryExportUnavailable = errors.New("query export unavailable")
)

type QueryExportService struct {
	executor   *DevExecutor
	artifacts  *exportartifact.Service
	descriptor func(context.Context, uint, uint) (*commonModels.EngineRuntimeDescriptor, error)
}

func NewQueryExportService(executor *DevExecutor, artifacts *exportartifact.Service) *QueryExportService {
	s := &QueryExportService{executor: executor, artifacts: artifacts}
	if executor != nil && executor.sqlEngine != nil && executor.sqlEngine.systemService != nil {
		s.descriptor = func(ctx context.Context, tenant, engine uint) (*commonModels.EngineRuntimeDescriptor, error) {
			return executor.sqlEngine.systemService.WithTenantID(tenant).GetEngineRuntimeDescriptor(ctx, engine)
		}
	}
	return s
}

func (s *QueryExportService) Create(ctx context.Context, executionID string, req models.CreateQueryExportRequest, tenantID, userID uint) (*models.CreateQueryExportResponse, error) {
	if s == nil || s.executor == nil || s.executor.taskExecutionRepo == nil || s.artifacts == nil {
		return nil, fmt.Errorf("%w: service is not configured", ErrQueryExportUnavailable)
	}
	facts, validUser := executionUserFacts(ctx)
	_, principal, _, _ := executionActorIDs(facts)
	if !validUser || principal != int64(userID) {
		return nil, ErrQueryExportNotFound
	}
	repo, readCtx := s.executor.professionalExecutionRepository(ctx, tenantID)
	execution, err := repo.GetByExecutionID(readCtx, strings.TrimSpace(executionID), int(tenantID))
	if err != nil || execution.Module != commonExecution.ModuleDevelop {
		return nil, ErrQueryExportNotFound
	}
	if execution.TaskType == commonExecution.TaskTypeWorkflow {
		return s.createWorkflowExport(ctx, execution.ExecutionID, req, tenantID, userID)
	}
	if execution.TaskType != commonExecution.TaskTypeQuery {
		return nil, ErrQueryExportNotFound
	}
	if execution.Status != commonExecution.ExecutionStatusSuccess {
		return nil, fmt.Errorf("%w: only successful query executions can be exported", ErrQueryExportInvalid)
	}
	result, ok := mapValue(execution.Metadata["result"])
	if !ok || strings.TrimSpace(interfaceString(result["result_kind"])) != "table" {
		return nil, fmt.Errorf("%w: only tabular query results can be exported", ErrQueryExportInvalid)
	}
	columns := stringSliceValue(result["columns"])
	if len(columns) == 0 {
		return nil, fmt.Errorf("%w: query result has no columns", ErrQueryExportInvalid)
	}
	content, ok := mapValue(execution.ExecutionConfig["content"])
	if !ok {
		return nil, fmt.Errorf("%w: query execution content is unavailable", ErrQueryExportInvalid)
	}
	choices, choiceErr := models.QueryExportProtectionChoices(content)
	if choiceErr != nil {
		return nil, choiceErr
	}

	query := strings.TrimSpace(interfaceString(content["query"]))
	language := strings.ToLower(strings.TrimSpace(interfaceString(content["query_type"])))
	if query == "" || language == "" {
		return nil, fmt.Errorf("%w: query execution snapshot is incomplete", ErrQueryExportInvalid)
	}
	inputs, _ := mapValue(execution.ExecutionConfig["inputs"])
	effectiveParameters, _ := mapValue(inputs["effective_parameters"])
	effectiveInputs, _ := mapValue(inputs["effective_inputs"])
	// All preview executions freeze the already compiled query. Export consumes
	// that query and its frozen bindings without recompiling a task template.
	queryInputs := queryExportInputs(effectiveInputs)
	sourceLocator := queryExportSourceLocator(content, queryInputs)
	if sourceLocator == "" {
		return nil, fmt.Errorf("%w: query execution source locator is unavailable", ErrQueryExportInvalid)
	}
	queryEngineID, ok := positiveInt(execution.ExecutionConfig["engine_id"])
	parsedSource, parseErr := resourcetree.ParseURI(sourceLocator)
	if !ok || parseErr != nil || parsedSource.EngineID != uint(queryEngineID) {
		return nil, fmt.Errorf("%w: federated or unresolved query engine", ErrQueryExportInvalid)
	}
	if err := s.validateExportCapability(ctx, tenantID, uint(queryEngineID), language); err != nil {
		return nil, err
	}
	formatType := format.FormatType(strings.ToLower(strings.TrimSpace(req.Format)))
	if formatType == "" {
		formatType = format.FormatCSV
	}
	if formatType != format.FormatCSV {
		return nil, fmt.Errorf("%w: unsupported query export format", ErrQueryExportInvalid)
	}
	var authorize func(context.Context, string, commonClient.TransferExecutionConfig) (*commonClient.IssuedExecutionAuthorization, error)
	if len(choices) > 0 {
		if err := s.validateProtection(ctx, &commonClient.TransferSourceProtectionSelection{SourceLocator: sourceLocator, Choices: choices}); err != nil {
			return nil, err
		}
		authorize = func(issueCtx context.Context, id string, config commonClient.TransferExecutionConfig) (*commonClient.IssuedExecutionAuthorization, error) {
			engine := s.executor.sqlEngine
			if engine == nil || engine.executionAuthorizations == nil {
				return nil, dataprotection.ErrRoleOptionIneligible
			}
			bearer, _ := ctx.Value(exportUserTokenKey{}).(string)
			issued, err := engine.executionAuthorizations.Issue(issueCtx, bearer, commonClient.IssueExecutionAuthorizationRequest{Audience: "transfer", ExecutionID: id, ExpiresIn: 3600, Accesses: []commonClient.ExecutionEngineAccessScope{{EngineID: strconv.FormatUint(uint64(parsedSource.EngineID), 10), Effects: []string{"read"}}}})
			if status, ok := commonClient.SystemAPIStatusCode(err); err != nil && ok && status == 403 {
				return nil, commonAPI.ErrForbidden
			} else if err != nil && ok && status == 401 {
				return nil, commonAPI.ErrUnauthorized
			}
			if err != nil || issued == nil || facts.Context.TenantMembershipID == nil || issued.TenantMembershipID != *facts.Context.TenantMembershipID || issued.IssuedAuthorizationVersion != facts.Authorization.AuthorizationVersion {
				return nil, dataprotection.ErrRoleOptionIneligible
			}
			return issued, nil
		}
	}
	created, err := s.artifacts.Create(ctx, exportartifact.CreateRequest{
		AuthorizeExecution: authorize, TenantID: tenantID, UserID: userID, SourceRef: execution.ExecutionID, Format: formatType,
		FileName: strings.TrimSpace(req.FileName), ExecutionName: "develop_query_export_" + execution.ExecutionID,
		ExecutionConfig: commonClient.TransferExecutionConfig{
			Runtime: commonClient.TransferExecutionRuntime{Boundary: commonExecution.ExecutionBoundaryBounded},
			Load:    commonClient.TransferExecutionLoad{Mode: "snapshot"},
			Source: commonClient.TransferExecutionEndpoint{
				Locator: sourceLocator, DataType: "table", Representation: "native", ProtectionChoices: choices,
				Query: &commonClient.TransferExecutionQuery{Language: language, Statement: query, Parameters: effectiveParameters, Inputs: queryInputs},
			},
			Target:     commonClient.TransferExecutionEndpoint{DataType: "table", Representation: "encoded", Format: string(formatType), Policy: map[string]interface{}{"apply_mode": "replace"}},
			Transforms: queryExportIdentityProjection(columns),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrQueryExportUnavailable, err)
	}
	return queryExportResponse(created), nil
}

// Check the frozen execution's engine before issuing authority or creating a session.
func (s *QueryExportService) validateExportCapability(ctx context.Context, tenantID, engineID uint, language string) error {
	if s.descriptor == nil {
		return ErrQueryExportUnavailable
	}
	descriptor, err := s.descriptor(ctx, tenantID, engineID)
	if err != nil || descriptor == nil || descriptor.ID != engineID {
		return ErrQueryExportUnavailable
	}
	if descriptor.Capabilities == nil {
		return ErrQueryExportUnsupported
	}
	caps, err := plugin.ParseEngineCapabilities(string(*descriptor.Capabilities))
	if err != nil {
		return ErrQueryExportUnavailable
	}
	if caps.Compute == nil || caps.Compute.Query == nil || !caps.Compute.Query.Supported || !caps.Compute.Query.ReadSession {
		return ErrQueryExportUnsupported
	}
	for _, supported := range caps.Compute.Query.Languages {
		if strings.EqualFold(strings.TrimSpace(supported), language) {
			return nil
		}
	}
	return ErrQueryExportUnsupported
}

func queryExportIdentityProjection(columns []string) []commonClient.TransferExecutionTransform {
	fields := make([]commonClient.TransferExecutionFieldMapping, 0, len(columns))
	for _, column := range columns {
		name := strings.TrimSpace(column)
		fields = append(fields, commonClient.TransferExecutionFieldMapping{
			Source: name, Target: name, TargetType: "unknown", Nullable: true,
		})
	}
	return []commonClient.TransferExecutionTransform{{
		Type: "field_mapping", Version: "v1", Mode: "project", Fields: fields,
	}}
}

func (s *QueryExportService) Get(ctx context.Context, id, tenantID, userID uint) (*models.CreateQueryExportResponse, error) {
	response, _, err := s.currentExportSession(ctx, id, tenantID, userID)
	if err != nil {
		return nil, err
	}
	return queryExportResponse(response), nil
}
func (s *QueryExportService) currentExportSession(ctx context.Context, id, tenantID, userID uint) (*exportartifact.SessionResponse, *models.ExecutionWithDevTask, error) {
	response, err := s.artifacts.Get(ctx, id, tenantID, userID, s.validateProtection)
	if err != nil {
		return nil, nil, err
	}
	original, err := s.executor.GetExecution(ctx, response.SourceRef, tenantID, "")
	if err != nil {
		return nil, nil, exportartifact.ErrSessionNotFound
	}
	if original.TaskType == commonExecution.TaskTypeWorkflow {
		bearer, _ := ctx.Value(exportUserTokenKey{}).(string)
		if _, err := s.executor.workflowResultResponse(ctx, original, tenantID, bearer); err != nil {
			return nil, nil, exportartifact.ErrSessionNotFound
		}
	}
	return response, original, nil
}

func (s *QueryExportService) ResolveExecutionSource(ctx context.Context, id, tenantID uint, request commonClient.ExportExecutionSourceRequest) (*commonClient.ExportExecutionSource, error) {
	return s.artifacts.ResolveExecutionSource(ctx, id, tenantID, request)
}

func (s *QueryExportService) Open(ctx context.Context, id, tenantID, userID uint) (*exportartifact.File, error) {
	response, original, err := s.currentExportSession(ctx, id, tenantID, userID)
	if err != nil {
		return nil, err
	}
	file, err := s.artifacts.Open(ctx, id, tenantID, userID, s.validateProtection)
	if err != nil {
		return nil, err
	}
	if original.TaskType == commonExecution.TaskTypeWorkflow {
		facts, _ := executionUserFacts(ctx)
		_, actor, _, _ := executionActorIDs(facts)
		entry := s.executor.workflowResults.get(response.SourceRef, original.Attempt, tenantID, actor)
		if entry == nil {
			file.Reader.Close()
			return nil, exportartifact.ErrSessionNotFound
		}
		file.Reader = workflowExportDeadlineReader{ReadCloser: file.Reader, expires: entry.expires}
	}
	return file, nil
}

func queryExportResponse(response *exportartifact.SessionResponse) *models.CreateQueryExportResponse {
	if response == nil {
		return nil
	}
	return &models.CreateQueryExportResponse{
		RequiresCurrentUser: response.RequiresCurrentUser, ID: response.ID, Format: response.Format, FileName: response.FileName,
		TransferExecutionID: response.TransferExecutionID, Status: response.Status,
		ErrorMessage: response.ErrorMessage, DownloadURL: response.DownloadURL,
		CreatedAt: response.CreatedAt, UpdatedAt: response.UpdatedAt,
	}
}

func queryExportInputs(effectiveInputs map[string]interface{}) []commonClient.TransferExecutionQueryInput {
	inputs := make([]commonClient.TransferExecutionQueryInput, 0, len(effectiveInputs))
	for name := range effectiveInputs {
		relation, ok := mapValue(effectiveInputs[name])
		if !ok {
			continue
		}
		locator := strings.TrimSpace(interfaceString(relation["locator"]))
		if locator == "" {
			continue
		}
		inputs = append(inputs, commonClient.TransferExecutionQueryInput{Name: strings.TrimSpace(name), Locator: locator})
	}
	sort.Slice(inputs, func(i, j int) bool {
		if inputs[i].Name == inputs[j].Name {
			return inputs[i].Locator < inputs[j].Locator
		}
		return inputs[i].Name < inputs[j].Name
	})
	return inputs
}

func queryExportSourceLocator(content map[string]interface{}, inputs []commonClient.TransferExecutionQueryInput) string {
	if locator := strings.TrimSpace(interfaceString(content["target_locator"])); locator != "" {
		return locator
	}
	if len(inputs) > 0 {
		return inputs[0].Locator
	}
	return ""
}

func stringSliceValue(value interface{}) []string {
	switch items := value.(type) {
	case []string:
		return append([]string(nil), items...)
	case []interface{}:
		result := make([]string, 0, len(items))
		for _, item := range items {
			if text := strings.TrimSpace(interfaceString(item)); text != "" {
				result = append(result, text)
			}
		}
		return result
	default:
		return nil
	}
}

func interfaceString(value interface{}) string {
	text, _ := value.(string)
	return text
}
