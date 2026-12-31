package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/big"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	commonClient "github.com/addp/common/client"
	"github.com/addp/common/dataitem"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/datatype"
	"github.com/addp/common/dbbridge"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/hdfs"
	engineselection "github.com/addp/common/engine/selection"
	"github.com/addp/common/engine/workflowaccess"
	"github.com/addp/common/execution"
	"github.com/addp/common/format"
	commoni18n "github.com/addp/common/middleware/i18n"
	commonModels "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	developi18n "github.com/addp/develop/backend/i18n"
	"github.com/addp/develop/backend/internal/models"
	"github.com/google/uuid"
)

// WorkflowEngineService 工作流执行引擎服务
// 通过 Common Engine 的 WorkflowRuntimeProvider 统一调用工作流运行时。
type WorkflowEngineService struct {
	semantic       *SemanticExecutions
	profiles       semanticProfileResolver
	systemService  *commonClient.SystemServiceClient
	metaClient     *commonClient.MetaClient
	protectionGate interface {
		BeginCatalogPath(context.Context, uint, plugin.EnginePlugin, plugin.EngineCatalogPath) (func(), error)
	}
}

func (s *WorkflowEngineService) SetMetaClient(client *commonClient.MetaClient) {
	s.metaClient = client
}

func (s *WorkflowEngineService) SetProtectionGate(gate interface {
	BeginCatalogPath(context.Context, uint, plugin.EnginePlugin, plugin.EngineCatalogPath) (func(), error)
}) {
	s.protectionGate = gate
}

var workflowRuntimeStatusPollInterval = 2 * time.Second

type workflowEngineAccessResolver struct {
	systemService *commonClient.SystemServiceClient
	tenantID      uint
	executionID   uuid.UUID
	authorization *IssuedWorkflowExecutionAuthorization
	engines       map[uint]*commonModels.Engine
	sourceReads   map[uint]*plugin.QueryReadSet
}

func newWorkflowEngineAccessResolver(
	systemService *commonClient.SystemServiceClient,
	tenantID uint,
	executionID uuid.UUID,
	authorization *IssuedWorkflowExecutionAuthorization,
) *workflowEngineAccessResolver {
	return &workflowEngineAccessResolver{
		systemService: systemService,
		tenantID:      tenantID,
		executionID:   executionID,
		authorization: authorization,
		engines:       make(map[uint]*commonModels.Engine),
	}
}

func (r *workflowEngineAccessResolver) addFileRead(id uint, name string) error {
	target := plugin.FileItemPath(id, name)
	if name != target.StringPath() || !authorizationfacts.IsExactWorkflowFile(target) {
		return commonClient.ErrDevelopQueryReadDenied
	}
	return r.addSourceRead(target)
}

func (r *workflowEngineAccessResolver) addSourceRead(target plugin.EngineCatalogPath) error {
	id := target.EngineID
	if r.sourceReads == nil {
		r.sourceReads = make(map[uint]*plugin.QueryReadSet)
	}
	var paths []plugin.EngineCatalogPath
	if current := r.sourceReads[id]; current != nil {
		paths = current.Paths
	}
	set, err := plugin.NewQueryReadSet(append(paths, target)...)
	if err != nil {
		return commonClient.ErrDevelopQueryReadDenied
	}
	r.sourceReads[id] = set
	return nil
}

// Only a denial at the System read check can establish this diagnostic.
var errWorkflowSourceDenied = fmt.Errorf("workflow source: %w", commonClient.ErrDevelopQueryReadDenied)

func (r *workflowEngineAccessResolver) checkSourceReads(ctx context.Context) error {
	if len(r.sourceReads) == 0 {
		return nil
	}
	lease, ok := execution.LeaseFromContext(ctx)
	if !ok || lease.ExecutionID != r.executionID.String() || lease.TenantID != int(r.tenantID) || r.authorization == nil || r.systemService == nil {
		return commonClient.ErrDevelopQueryReadDenied
	}
	for id, set := range r.sourceReads {
		engine := r.engines[id]
		if engine == nil || engine.ID != id || (engine.EngineType != "hdfs" && engine.EngineType != "elasticsearch") {
			return commonClient.ErrDevelopQueryReadDenied
		}
		request := commonClient.DevelopQueryReadRequest{
			AuthorizationID: strconv.FormatInt(r.authorization.AuthorizationID, 10), ExecutionID: lease.ExecutionID,
			EngineID: strconv.FormatUint(uint64(id), 10), EngineVersion: strconv.FormatInt(engine.Version, 10),
			Attempt: lease.Attempt, LeaseToken: lease.Token, ReadSet: set,
		}
		if request.Validate() != nil {
			return commonClient.ErrDevelopQueryReadDenied
		}
		_, err := r.systemService.WithTenantID(r.tenantID).CheckDevelopQueryRead(ctx, request)
		if err == commonClient.ErrDevelopQueryReadDenied {
			return errWorkflowSourceDenied
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *workflowEngineAccessResolver) engine(ctx context.Context, engineID uint) (*commonModels.Engine, error) {
	if r == nil || r.authorization == nil || engineID == 0 {
		return nil, fmt.Errorf("工作流执行期引擎访问上下文无效")
	}
	if engine := r.engines[engineID]; engine != nil {
		return engine, nil
	}
	if r.systemService == nil {
		return nil, fmt.Errorf("工作流执行期引擎访问上下文无效")
	}
	requiredEffects := r.authorization.EngineEffects[engineID]
	if len(requiredEffects) == 0 {
		return nil, fmt.Errorf("引擎 %d 不在本次工作流 Execution Authorization 中", engineID)
	}
	engineIDText := strconv.FormatUint(uint64(engineID), 10)
	access, err := r.systemService.WithTenantID(r.tenantID).GetExecutionEngineAccess(
		ctx,
		strconv.FormatInt(r.authorization.AuthorizationID, 10),
		commonClient.ExecutionEngineAccessRequest{
			ExecutionID: r.executionID.String(), EngineID: engineIDText,
			RequiredEffects: append([]string(nil), requiredEffects...),
		},
	)
	if err != nil {
		return nil, fmt.Errorf("获取工作流执行期引擎 %d 访问失败: %w", engineID, err)
	}
	if access.Engine == nil {
		return nil, fmt.Errorf("System 未返回工作流执行期引擎 %d", engineID)
	}
	access.Engine.RuntimeRegistrar = access.RuntimeRegistrar
	r.engines[engineID] = access.Engine
	return access.Engine, nil
}

// NewWorkflowEngineService 创建工作流引擎服务
func NewWorkflowEngineService(systemService *commonClient.SystemServiceClient) *WorkflowEngineService {
	return &WorkflowEngineService{
		systemService: systemService,
	}
}

// WorkflowResponse 工作流执行响应
type WorkflowResponse struct {
	Status          string                        `json:"status"`
	ExecutionID     string                        `json:"execution_id"`
	FinalResult     string                        `json:"final_result,omitempty"` // GeoJSON 字符串
	AllResults      map[string]string             `json:"all_results,omitempty"`  // 所有中间结果
	ProducedTargets []WorkflowProducedTarget      `json:"produced_targets,omitempty"`
	Error           string                        `json:"error,omitempty"`
	Logs            []plugin.WorkflowExecutionLog `json:"logs,omitempty"`      // 执行日志
	Traceback       string                        `json:"traceback,omitempty"` // 详细堆栈信息
	ExecutionTimeMs *float64                      `json:"execution_time_ms,omitempty"`
	RuntimeStatus   map[string]interface{}        `json:"runtime_status,omitempty"`
}

type WorkflowProducedTarget struct {
	TileKey       string   `json:"tile_key,omitempty"`
	BatchScope    bool     `json:"-"`
	TaskID        string   `json:"task_id"`
	EngineID      uint     `json:"engine_id"`
	Type          string   `json:"type"`
	Path          []string `json:"path"`
	Locator       string   `json:"locator"`
	WriteMode     string   `json:"write_mode,omitempty"`
	Layout        string   `json:"layout,omitempty"`
	PreviewPolicy string   `json:"preview_policy,omitempty"`
}

// ExecuteWorkflow 执行工作流（支持 JSONB 配置）
func (s *WorkflowEngineService) ExecuteWorkflow(
	ctx context.Context,
	tenantID uint,
	executionID uuid.UUID,
	workflowDef map[string]interface{},
	inputData map[string]interface{},
	executionConfig string,
	authorization *IssuedWorkflowExecutionAuthorization,
) (*WorkflowResponse, error) {
	if s == nil || s.systemService == nil || tenantID == 0 || executionID == uuid.Nil ||
		authorization == nil || authorization.AuthorizationID <= 0 ||
		!authorization.ExpiresAt.After(time.Now().UTC()) {
		return nil, fmt.Errorf("工作流执行授权无效或已过期")
	}
	resolver := newWorkflowEngineAccessResolver(s.systemService, tenantID, executionID, authorization)
	return s.executeWorkflowWithResolver(
		ctx, tenantID, executionID, workflowDef, inputData, executionConfig, authorization, resolver,
	)
}

func (s *WorkflowEngineService) executeWorkflowWithResolver(
	ctx context.Context,
	tenantID uint,
	executionID uuid.UUID,
	workflowDef map[string]interface{},
	inputData map[string]interface{},
	executionConfig string,
	authorization *IssuedWorkflowExecutionAuthorization,
	resolver *workflowEngineAccessResolver,
) (*WorkflowResponse, error) {
	if resolver == nil {
		return nil, fmt.Errorf("工作流执行期引擎访问解析器不可用")
	}
	// 1. 解析执行配置
	var config models.WorkflowExecutionConfig
	if err := json.Unmarshal([]byte(executionConfig), &config); err != nil {
		return nil, fmt.Errorf("解析执行配置失败: %w", err)
	}

	// 2. 查询工作流引擎
	engine, err := resolver.engine(ctx, config.EngineID)
	if err != nil {
		return nil, fmt.Errorf("查询工作流引擎失败: %w", err)
	}
	if !engineselection.IsAvailable(engine) {
		return nil, fmt.Errorf("工作流引擎当前不可用")
	}
	if engine.TenantID != nil && *engine.TenantID != tenantID {
		return nil, fmt.Errorf("工作流引擎不属于当前租户")
	}

	var segment segmentationRequest
	if engine.EngineType == "ai_workflow" {
		if !trustedSemanticEngine(engine) || len(inputData) != 0 || s.semantic == nil || s.profiles == nil {
			return nil, errSemanticBinding
		}
		segment, err = segmentationFromDAG(workflowDef)
		if err != nil {
			return nil, err
		}
	}

	// 3. 预处理数据源参数：将 locator / target_parent_locator 派生为 connection_info 和运行时路径。
	// Spark Workflow 的顶层 engine_id 与嵌套 runtime 授权上下文分别组装。
	preprocessedWorkflowDef, producedTargets, err := s.preprocessWorkflowParamsWithTargets(
		ctx, tenantID, engine, workflowDef, resolver,
	)
	if err != nil {
		return nil, fmt.Errorf("预处理工作流参数失败: %w", err)
	}

	runtimeEngineID, err := s.workflowRuntimeEngineID(ctx, tenantID, engine.EngineType, config, resolver)
	if err != nil {
		return nil, err
	}
	runtimeContext := &plugin.WorkflowRuntimeContext{
		TenantID: tenantID,
		ExecutionAuthorization: plugin.WorkflowExecutionAuthorization{
			ID:      authorization.AuthorizationID,
			Effects: append([]string(nil), authorization.Effects...),
		},
	}

	// 4. 通过 Common Engine 的 WorkflowRuntimeProvider 执行工作流
	workflowReq := plugin.WorkflowExecuteRequest{
		DisplayLanguage: commoni18n.Language(ctx),
		WorkflowDef:     preprocessedWorkflowDef,
		InputData:       inputData,
		EngineID:        runtimeEngineID,
		Runtime:         runtimeContext,
	}
	if engine.EngineType == "ai_workflow" {
		bound, err := s.bindSemantic(ctx, resolver, engine, segment, preprocessedWorkflowDef)
		if err != nil {
			return nil, err
		}
		runtimeContext.SemanticExecution = bound
		workflowReq.ServiceCredential = func(ctx context.Context) (string, error) {
			return s.systemService.TenantServiceAccessToken(ctx, tenantID)
		}
	}
	if runtimeEngineID != 0 {
		if !engine.IsBuiltin || engine.TenantID != nil || engine.EngineType != "spark_workflow" || engine.RuntimeRegistrar != "addp-spark" {
			return nil, fmt.Errorf("Spark 工作流运行端点未经平台服务登记确认")
		}
		cluster, err := resolver.engine(ctx, runtimeEngineID)
		if err != nil {
			return nil, err
		}
		conn := plugin.ConnectionInfo(cluster.ConnectionInfo)
		host, port := plugin.GetString(conn, "host"), plugin.GetInt(conn, "port")
		if host == "" || port < 1 || port > 65535 {
			return nil, fmt.Errorf("Spark 集群缺少有效 Master 地址")
		}
		runtimeContext.SparkCluster = &plugin.SparkClusterDispatch{
			ExecutionID: executionID.String(), ExpiresAt: authorization.ExpiresAt.UTC(), Host: host, Port: port,
		}
		workflowReq.ServiceCredential = func(ctx context.Context) (string, error) {
			return s.systemService.TenantServiceAccessToken(ctx, tenantID)
		}
	}
	if err := resolver.checkSourceReads(ctx); err != nil {
		return nil, err
	}
	result, err := dbbridge.ExecuteWorkflow(ctx, engine, workflowReq)
	// Spark synchronously reports this classified failure with a persisted Runtime receipt.
	// Confirm the same terminal receipt before treating the failure as a domain result.
	sparkRelationFailure := err != nil && engine.EngineType == "spark_workflow" && result != nil &&
		result.Status == "failed" && result.ErrorCode == sparkSQLRelationNotFound
	if err != nil && !sparkRelationFailure {
		return nil, fmt.Errorf("调用工作流引擎 %s 失败: %w", engine.Name, err)
	}

	resp := toWorkflowResponse(result)
	if strings.TrimSpace(resp.ExecutionID) == "" {
		return nil, fmt.Errorf("工作流运行时未返回 execution_id")
	}
	if sparkRelationFailure {
		id, parseErr := uuid.Parse(resp.ExecutionID)
		if parseErr != nil || id == uuid.Nil || id.String() != resp.ExecutionID {
			return nil, fmt.Errorf("Spark 工作流失败响应的执行 ID 无效")
		}
	}
	if record, ok := ctx.Value(workflowReceiptKey{}).(workflowReceiptRecorder); ok {
		if err := record(ctx, resp.ExecutionID); err != nil {
			return nil, fmt.Errorf("persist workflow runtime receipt: %w", err)
		}
	}
	pollCtx := ctx
	if runtimeContext.SemanticExecution != nil {
		pollCtx = plugin.WithWorkflowStatusCredential(ctx, workflowReq.ServiceCredential)
	}
	runtimeStatus, err := s.waitWorkflowRuntimeTerminalStatus(pollCtx, engine, resp.ExecutionID)
	if runtimeContext.SemanticExecution != nil && runtimeStatus != nil && runtimeStatus.ExecutionID != resp.ExecutionID {
		return nil, errSemanticBinding
	}
	if runtimeStatus == nil {
		return nil, err
	}
	if sparkRelationFailure || runtimeStatus.ErrorCode == sparkSQLRelationNotFound {
		if !sparkRelationFailure || runtimeStatus.ExecutionID != resp.ExecutionID ||
			runtimeStatus.Status != "failed" || runtimeStatus.ErrorCode != sparkSQLRelationNotFound {
			return nil, fmt.Errorf("Spark 工作流失败响应与运行时终态不一致")
		}
		resp = &WorkflowResponse{ExecutionID: resp.ExecutionID}
		runtimeStatus = &plugin.WorkflowExecutionStatus{Status: "failed", ExecutionID: resp.ExecutionID,
			ErrorCode: sparkSQLRelationNotFound, Progress: runtimeStatus.Progress, ExecutionTimeMs: runtimeStatus.ExecutionTimeMs}
		err = fmt.Errorf("Spark 工作流执行失败")
	}
	if err == nil {
		if checkErr := resolver.checkSourceReads(ctx); checkErr != nil {
			return nil, checkErr
		}
	}
	applyWorkflowRuntimeStatus(resp, runtimeStatus)
	actualTargets, targetErr := resolveWorkflowRasterTileTargets(producedTargets, resp)
	resp.ProducedTargets = actualTargets
	if targetErr != nil {
		return resp, targetErr
	}
	return resp, err
}

func (s *WorkflowEngineService) waitWorkflowRuntimeTerminalStatus(
	ctx context.Context,
	engine *commonModels.Engine,
	runtimeExecutionID string,
) (*plugin.WorkflowExecutionStatus, error) {
	for {
		runtimeStatus, err := dbbridge.GetWorkflowExecutionStatus(ctx, engine, runtimeExecutionID)
		if err != nil {
			return nil, fmt.Errorf("查询工作流运行时执行状态失败: %w", err)
		}
		if runtimeStatus == nil {
			return nil, fmt.Errorf("工作流运行时未返回执行状态")
		}

		switch normalizeWorkflowRuntimeStatus(runtimeStatus.Status) {
		case "success":
			return runtimeStatus, nil
		case "failed", "error":
			return runtimeStatus, fmt.Errorf("工作流运行时执行失败: %s", workflowRuntimeStatusErrorMessage(runtimeStatus))
		case "cancelled", "canceled":
			return runtimeStatus, fmt.Errorf("工作流运行时执行已取消")
		case "running", "pending":
		default:
			return runtimeStatus, fmt.Errorf("工作流运行时返回未知状态: %s", runtimeStatus.Status)
		}

		timer := time.NewTimer(workflowRuntimeStatusPollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return runtimeStatus, fmt.Errorf("等待工作流运行时执行完成超时: %w", ctx.Err())
		case <-timer.C:
		}
	}
}

func (s *WorkflowEngineService) workflowRuntimeEngineID(
	ctx context.Context,
	tenantID uint,
	engineType string,
	config models.WorkflowExecutionConfig,
	resolver *workflowEngineAccessResolver,
) (uint, error) {
	sparkClusterID, hasSparkClusterID := config.EngineSpecific["spark_cluster_id"]
	if engineType != "spark_workflow" {
		if hasSparkClusterID {
			return 0, fmt.Errorf("只有 spark_workflow 可以配置 spark_cluster_id")
		}
		return 0, nil
	}

	if !hasSparkClusterID {
		return 0, fmt.Errorf("spark_workflow 执行必须配置 spark_cluster_id")
	}

	engineID, err := positiveUintFromInterface(sparkClusterID)
	if err != nil {
		return 0, fmt.Errorf("spark_cluster_id 必须是有效的 Spark 通用引擎资源 ID: %w", err)
	}

	sparkEngine, err := resolver.engine(ctx, engineID)
	if err != nil {
		return 0, fmt.Errorf("查询 Spark 通用引擎资源失败: %w", err)
	}
	if sparkEngine.EngineType != "spark" {
		return 0, fmt.Errorf("spark_cluster_id 必须指向 engine_type=spark 的通用引擎资源")
	}
	if !engineselection.IsAvailable(sparkEngine) {
		return 0, fmt.Errorf("spark_cluster_id 指向的 Spark 通用引擎资源当前不可用")
	}
	if err := requireTenantBusinessEngine(sparkEngine, tenantID, "Spark 通用引擎资源"); err != nil {
		return 0, err
	}

	return engineID, nil
}

func positiveUintFromInterface(value interface{}) (uint, error) {
	switch v := value.(type) {
	case uint:
		if v == 0 {
			return 0, fmt.Errorf("值必须大于 0")
		}
		return v, nil
	case int:
		if v <= 0 {
			return 0, fmt.Errorf("值必须大于 0")
		}
		return uint(v), nil
	case float64:
		if v <= 0 || v != float64(uint(v)) {
			return 0, fmt.Errorf("值必须是正整数")
		}
		return uint(v), nil
	case string:
		parsed, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		if err != nil || parsed == 0 {
			return 0, fmt.Errorf("值必须是正整数")
		}
		return uint(parsed), nil
	default:
		return 0, fmt.Errorf("不支持的类型 %T", value)
	}
}

func toWorkflowResponse(result *plugin.WorkflowExecuteResult) *WorkflowResponse {
	if result == nil {
		return &WorkflowResponse{}
	}

	resp := &WorkflowResponse{
		Status:          result.Status,
		ExecutionID:     result.ExecutionID,
		Error:           result.Error,
		ExecutionTimeMs: result.ExecutionTimeMs,
	}
	if result.Result == nil {
		return resp
	}

	if finalResult, ok := result.Result["final_result"].(string); ok {
		resp.FinalResult = finalResult
	} else if finalResult, ok := result.Result["result"].(string); ok {
		resp.FinalResult = finalResult
	} else if finalResult, ok := result.Result["final_result"]; ok {
		if encoded, err := json.Marshal(finalResult); err == nil {
			resp.FinalResult = string(encoded)
		}
	}

	if rawResults, ok := result.Result["all_results"].(map[string]string); ok {
		resp.AllResults = rawResults
	} else if rawResults, ok := result.Result["all_results"].(map[string]interface{}); ok {
		resp.AllResults = make(map[string]string, len(rawResults))
		for key, value := range rawResults {
			switch v := value.(type) {
			case string:
				resp.AllResults[key] = v
			default:
				if encoded, err := json.Marshal(v); err == nil {
					resp.AllResults[key] = string(encoded)
				}
			}
		}
	}

	if traceback, ok := result.Result["traceback"].(string); ok {
		resp.Traceback = traceback
	}
	return resp
}

func applyWorkflowRuntimeStatus(resp *WorkflowResponse, status *plugin.WorkflowExecutionStatus) {
	if resp == nil || status == nil {
		return
	}
	if normalized := normalizeWorkflowRuntimeStatus(status.Status); normalized != "" {
		resp.Status = normalized
	}
	if status.ExecutionTimeMs != nil {
		resp.ExecutionTimeMs = status.ExecutionTimeMs
	}
	if status.Result != nil {
		resp.FinalResult = workflowRuntimeValueString(status.Result)
	}
	if len(status.AllResults) > 0 {
		resp.AllResults = workflowRuntimeResultMap(status.AllResults)
	}
	resp.Logs = status.Logs
	resp.RuntimeStatus = workflowRuntimeStatusSummary(status)
}

func workflowRuntimeStatusSummary(status *plugin.WorkflowExecutionStatus) map[string]interface{} {
	if status == nil {
		return nil
	}
	summary := map[string]interface{}{
		"status":               status.Status,
		"runtime_execution_id": status.ExecutionID,
		"progress":             status.Progress,
	}
	if status.Message != "" {
		summary["message"] = status.Message
	}
	if status.Error != "" {
		summary["error"] = status.Error
	}
	if status.ErrorCode != "" {
		summary["error_code"] = status.ErrorCode
	}
	if status.Diagnostic != nil {
		summary["diagnostic"] = status.Diagnostic
	}
	if status.Details != "" {
		summary["details"] = status.Details
	}
	if status.StartedAt != "" {
		summary["started_at"] = status.StartedAt
	}
	if status.ExecutionTimeMs != nil {
		summary["execution_time_ms"] = *status.ExecutionTimeMs
	}
	if len(status.TaskOrder) > 0 {
		summary["task_order"] = status.TaskOrder
	}
	return summary
}

func normalizeWorkflowRuntimeStatus(status string) string {
	return strings.ToLower(strings.TrimSpace(status))
}

func workflowRuntimeStatusErrorMessage(status *plugin.WorkflowExecutionStatus) string {
	if status == nil {
		return "未知错误"
	}
	parts := make([]string, 0, 3)
	if status.ErrorCode != "" {
		parts = append(parts, status.ErrorCode)
	}
	if status.Error != "" {
		parts = append(parts, status.Error)
	}
	if status.Details != "" {
		parts = append(parts, status.Details)
	}
	if len(parts) == 0 {
		return "未知错误"
	}
	return strings.Join(parts, ": ")
}

func workflowRuntimeValueString(value interface{}) string {
	if text, ok := value.(string); ok {
		return text
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func workflowRuntimeResultMap(values map[string]interface{}) map[string]string {
	result := make(map[string]string, len(values))
	for key, value := range values {
		result[key] = workflowRuntimeValueString(value)
	}
	return result
}

// preprocessWorkflowParams 预处理工作流参数。
// 表/文件资源以 locator / target_parent_locator + target_name 作为存储契约。
// 执行前在 Develop 边界派生数据源 connection_info、schema/table 或 path。
// Spark Workflow 的 Spark 通用引擎资源绑定走请求顶层 engine_id，不与这里的数据源连接混用。
func (s *WorkflowEngineService) preprocessWorkflowParams(
	ctx context.Context,
	tenantID uint,
	workflowEngine *commonModels.Engine,
	workflowDef map[string]interface{},
	resolver *workflowEngineAccessResolver,
) (map[string]interface{}, error) {
	result, _, err := s.preprocessWorkflowParamsWithTargets(ctx, tenantID, workflowEngine, workflowDef, resolver)
	return result, err
}

func (s *WorkflowEngineService) preprocessWorkflowParamsWithTargets(
	ctx context.Context,
	tenantID uint,
	workflowEngine *commonModels.Engine,
	workflowDef map[string]interface{},
	resolver *workflowEngineAccessResolver,
) (map[string]interface{}, []WorkflowProducedTarget, error) {
	if resolver == nil {
		return nil, nil, fmt.Errorf("工作流执行期引擎访问解析器不可用")
	}
	if workflowEngine == nil {
		return nil, nil, fmt.Errorf("工作流引擎实例不可用")
	}
	workflowEngineType := workflowEngine.EngineType
	// 深拷贝 workflowDef，避免派生运行时参数时修改已保存的公开工作流定义。
	encodedWorkflow, err := json.Marshal(workflowDef)
	if err != nil {
		return nil, nil, fmt.Errorf("序列化工作流定义失败: %w", err)
	}
	result := make(map[string]interface{})
	if err := json.Unmarshal(encodedWorkflow, &result); err != nil {
		return nil, nil, fmt.Errorf("复制工作流定义失败: %w", err)
	}

	// 获取 tasks 数组
	tasksInterface, ok := result["tasks"]
	if !ok {
		return nil, nil, fmt.Errorf("工作流定义缺少 tasks 字段")
	}

	tasks, ok := tasksInterface.([]interface{})
	if !ok || len(tasks) == 0 {
		return nil, nil, fmt.Errorf("tasks 字段必须是非空数组")
	}

	producedTargets := make([]WorkflowProducedTarget, 0)
	// 遍历所有任务，预处理参数
	for i, taskInterface := range tasks {
		task, ok := taskInterface.(map[string]interface{})
		if !ok {
			return nil, nil, fmt.Errorf("任务 %d 必须是对象", i)
		}
		operatorID := strings.TrimSpace(stringParam(task, "operator"))
		if operatorID == "" {
			return nil, nil, fmt.Errorf("任务 %d 缺少 operator", i)
		}
		taskID := strings.TrimSpace(stringParam(task, "id"))
		if taskID == "" {
			return nil, nil, fmt.Errorf("任务 %d 缺少 id", i)
		}

		paramsInterface, ok := task["params"]
		if !ok {
			continue
		}

		params, ok := paramsInterface.(map[string]interface{})
		if !ok {
			return nil, nil, fmt.Errorf("任务 %d params 必须是对象", i)
		}
		adapterSpec, hasAdapterSpec := workflowOperatorAdapterSpecFor(workflowEngineType, operatorID)
		if err := rejectDirectWorkflowRuntimeParams(params, adapterSpec); err != nil {
			return nil, nil, fmt.Errorf("任务 %d 运行时参数校验失败: %w", i, err)
		}
		if !hasAdapterSpec {
			if err := rejectUndeclaredWorkflowResourceParams(workflowEngineType, operatorID, params); err != nil {
				return nil, nil, fmt.Errorf("任务 %d 资源参数校验失败: %w", i, err)
			}
			continue
		}
		if err := s.requireWorkflowResourceInputs(ctx, tenantID, params, adapterSpec, resolver); err != nil {
			return nil, nil, fmt.Errorf("任务 %d 数据保护门禁失败: %w", i, err)
		}
		if adapterSpec.AccessPlan != nil {
			targets, err := s.deriveWorkflowAccessPlan(ctx, tenantID, params, adapterSpec, resolver)
			if err != nil {
				return nil, nil, fmt.Errorf("任务 %d 工作流访问计划派生失败: %w", i, err)
			}
			producedTargets = append(producedTargets, workflowTargetsForTask(taskID, targets)...)
			continue
		}
		hasResourceInput := false
		for _, input := range adapterSpec.ResourceInputs {
			if stringParam(params, input.PublicParam) != "" {
				hasResourceInput = true
			}
		}
		targets, err := deriveWorkflowResourceParams(params, adapterSpec)
		if err != nil {
			return nil, nil, fmt.Errorf("任务 %d 资源参数派生失败: %w", i, err)
		}
		derivedResource, _ := params["__workflow_resource_derived"].(bool)

		// 检查是否有 engine_id 参数
		engineIDInterface, hasEngineID := params["engine_id"]
		if !hasEngineID {
			continue
		}
		if !derivedResource {
			return nil, nil, fmt.Errorf("任务 %d 不允许直接提交 engine_id，请使用 locator 或 target_parent_locator + target_name", i)
		}

		// 转换 engine_id 为 uint
		var engineID uint
		switch v := engineIDInterface.(type) {
		case float64:
			engineID = uint(v)
		case int:
			engineID = uint(v)
		case uint:
			engineID = v
		case string:
			// 支持字符串类型的 engine_id（如 "8"）
			id64, err := strconv.ParseUint(v, 10, 32)
			if err != nil {
				log.Printf("⚠️  任务 %d 的 engine_id 字符串转换失败: %v", i, err)
				continue
			}
			engineID = uint(id64)
		default:
			log.Printf("⚠️  任务 %d 的 engine_id 类型错误: %T", i, engineIDInterface)
			continue
		}

		// 从 System API 获取引擎信息（包含解密后的 connection_info）
		engine, err := resolver.engine(ctx, engineID)
		if err != nil {
			return nil, nil, fmt.Errorf("获取引擎 %d 信息失败: %w", engineID, err)
		}
		if err := requireTenantBusinessEngine(engine, tenantID, "工作流资源引擎"); err != nil {
			return nil, nil, fmt.Errorf("任务 %d 资源访问失败: %w", i, err)
		}
		for _, access := range []struct {
			operation string
			required  bool
		}{{"read", hasResourceInput}, {"write", len(targets) > 0}} {
			if !access.required {
				continue
			}
			if !workflowStorageAccess(workflowEngine).Supports(engine.EngineType, access.operation) {
				return nil, nil, fmt.Errorf("%s: %s (%s)", commoni18n.ForLanguage("", developi18n.MsgWorkflowStorageAccessUnsupported), engine.EngineType, access.operation)
			}
			if err := requireWorkflowStorageOperation(engine, access.operation); err != nil {
				return nil, nil, err
			}
		}
		registered, lookupErr := plugin.Get(engine.EngineType)
		if lookupErr != nil {
			return nil, nil, lookupErr
		}
		catalog, hasCatalog := registered.(plugin.EngineCatalogModelProvider)
		if !hasCatalog {
			return nil, nil, fmt.Errorf("%s", commoni18n.ForLanguage("", developi18n.MsgWorkflowTargetLocatorInvalid))
		}
		for _, target := range targets {
			locator, err := resourcetree.ParseURI(target.Locator)
			if err == nil {
				_, err = resourcetree.EngineCatalogPathFromLocator(catalog.EngineCatalogModel(), locator)
			}
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", commoni18n.ForLanguage("", developi18n.MsgWorkflowTargetLocatorInvalid), err)
			}
		}

		if workflowEngineType == "spark_workflow" {
			if hasResourceInput && engine.EngineType == "elasticsearch" {
				target := plugin.IndexItemPath(engineID, stringParam(params, "index"))
				if stringParam(params, "__workflow_resource_kind") != "index" || !plugin.IsExactIndexPath(target) {
					return nil, nil, commonClient.ErrDevelopQueryReadDenied
				}
				if err := resolver.addSourceRead(target); err != nil {
					return nil, nil, err
				}
			}
			if hasResourceInput && engine.EngineType == "hdfs" && stringParam(params, "__workflow_resource_kind") != "file" {
				return nil, nil, commonClient.ErrDevelopQueryReadDenied
			}
			if len(adapterSpec.ResourceInputs) > 0 && (stringParam(params, "__workflow_resource_kind") == "file" || stringParam(params, "__workflow_resource_kind") == "object") {
				if err := s.deriveSparkFileFacts(ctx, tenantID, engineID, params, resolver); err != nil {
					return nil, nil, err
				}
			}
			if len(adapterSpec.ResourceOutputs) > 0 && isObjectStorageEngine(engine.EngineType) {
				if engine.EngineType != "minio" || (stringParam(params, "format") != "" && stringParam(params, "format") != "parquet") || (stringParam(params, "mode") != "" && stringParam(params, "mode") != "create") {
					return nil, nil, fmt.Errorf("%s", commoni18n.ForLanguage("", developi18n.MsgSparkObjectResultPolicy))
				}
				if len(targets) != 1 || resolver.executionID == uuid.Nil {
					return nil, nil, fmt.Errorf("%s", commoni18n.ForLanguage("", developi18n.MsgSparkObjectResultIdentity))
				}
				resultPath := strings.Split(stringParam(params, "path"), "/")
				for _, part := range resultPath {
					if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "*?[]{}\\\x00") {
						return nil, nil, fmt.Errorf("%s", commoni18n.ForLanguage("", developi18n.MsgSparkResultLiteralPath))
					}
				}
				executionCode := new(big.Int).SetBytes(resolver.executionID[:]).Text(62)
				leaf := fmt.Sprintf("%s__%022s__n%02d", lastPathSegment(resultPath), executionCode, i+1)
				resultPath = append(resultPath, leaf)
				// The generated prefix must leave space for the mandatory commit marker in a MinIO object key.
				if len(strings.Join(resultPath[1:], "/"))+len("/_SUCCESS") > 1024 {
					return nil, nil, fmt.Errorf("%s", commoni18n.ForLanguage("", developi18n.MsgWorkflowTargetLocatorInvalid))
				}
				params["path"] = strings.Join(resultPath, "/")
				params["format"], params["mode"] = "parquet", "create"
				targets[0] = workflowProducedTarget(engineID, resourcetree.TypeObject, resultPath)
				targets[0].Layout, targets[0].WriteMode = "whole", "create"
			}
		}
		producedTargets = append(producedTargets, workflowTargetsForTask(taskID, targets)...)

		if err := normalizeDerivedWorkflowPath(params, engine.EngineType, plugin.ConnectionInfo(engine.ConnectionInfo)); err != nil {
			return nil, nil, fmt.Errorf("任务 %d 资源路径规范化失败: %w", i, err)
		}

		// 构建完整的 connection_info（包含 engine_type）
		// 注意：将 Engine.EngineType 添加到 connection_info 中，方便算子使用
		enrichedConnInfo := make(map[string]interface{})
		for k, v := range engine.ConnectionInfo {
			enrichedConnInfo[k] = v
		}
		enrichedConnInfo["engine_type"] = engine.EngineType

		// 替换 engine_id 为 connection_info
		delete(params, "engine_id")
		delete(params, "__workflow_resource_derived")
		delete(params, "__workflow_resource_kind")
		params["connection_info"] = enrichedConnInfo

		log.Printf("✅ 任务 %d: 已将 engine_id=%d 转换为 connection_info (engine_type=%s)",
			i, engineID, engine.EngineType)
	}

	if err := rejectWorkflowBatchTargetOverlap(producedTargets); err != nil {
		return nil, nil, err
	}
	return result, producedTargets, nil
}

func (s *WorkflowEngineService) deriveSparkFileFacts(ctx context.Context, tenantID, engineID uint, params map[string]interface{}, resolver *workflowEngineAccessResolver) error {
	if s.metaClient == nil {
		return fmt.Errorf("%s", commoni18n.ForLanguage("", developi18n.MsgSparkFileFactsRequired))
	}
	catalogPath := stringParam(params, "path")
	item, err := s.metaClient.WithTenantID(tenantID).GetItemByCatalogPath(ctx, engineID, catalogPath)
	if err != nil {
		return fmt.Errorf("%s: %w", commoni18n.ForLanguage("", developi18n.MsgSparkFileFactsReadFailed), err)
	}
	if item == nil || item.EngineID != engineID || item.TenantID != tenantID || item.FullName != catalogPath {
		return fmt.Errorf("%s", commoni18n.ForLanguage("", developi18n.MsgSparkFileFactsMismatch))
	}
	descriptor := dataitem.DescriptorFromAttributes(item.Attributes)
	if descriptor.DataType != datatype.Table || descriptor.Format == "" || descriptor.Format == "unknown" || (descriptor.Layout != format.LayoutSingle && descriptor.Layout != format.LayoutMulti && descriptor.Layout != format.LayoutWhole) {
		return fmt.Errorf("%s", commoni18n.ForLanguage("", developi18n.MsgSparkTableItemRequired))
	}
	if resolver.engines[engineID].EngineType == "hdfs" {
		if descriptor.Layout != format.LayoutSingle {
			return commonClient.ErrDevelopQueryReadDenied
		}
		if err := resolver.addFileRead(engineID, catalogPath); err != nil {
			return err
		}
	}
	params["format"] = descriptor.Format
	return nil
}

func (s *WorkflowEngineService) requireWorkflowResourceInputs(
	ctx context.Context,
	tenantID uint,
	params map[string]interface{},
	spec workflowOperatorAdapterSpec,
	resolver *workflowEngineAccessResolver,
) error {
	if s.protectionGate == nil {
		return fmt.Errorf("Develop 工作流保护门禁未配置")
	}
	inputs := spec.ResourceInputs
	if spec.AccessPlan != nil && spec.AccessPlan.SourceKind != "" {
		inputs = append(append([]workflowResourceInputSpec{}, inputs...), workflowResourceInputSpec{PublicParam: "locator"})
	}
	for _, input := range inputs {
		locatorText := strings.TrimSpace(stringParam(params, input.PublicParam))
		if locatorText == "" {
			continue
		}
		locator, err := resourcetree.ParseURI(locatorText)
		if err != nil || locator.EngineID == 0 {
			return fmt.Errorf("invalid %s", input.PublicParam)
		}
		engine, err := resolver.engine(ctx, locator.EngineID)
		if err != nil {
			return err
		}
		enginePlugin, err := plugin.Get(engine.EngineType)
		if err != nil {
			return err
		}
		modelProvider, ok := enginePlugin.(plugin.EngineCatalogModelProvider)
		if !ok {
			return fmt.Errorf("workflow source provider has no catalog model")
		}
		path, err := resourcetree.EngineCatalogPathFromLocator(modelProvider.EngineCatalogModel(), locator)
		if err != nil {
			return err
		}
		endProtection, err := s.protectionGate.BeginCatalogPath(ctx, tenantID, enginePlugin, path)
		if err != nil {
			return err
		}
		endProtection()
	}
	return nil
}

func workflowTargetsForTask(taskID string, targets []WorkflowProducedTarget) []WorkflowProducedTarget {
	for index := range targets {
		targets[index].TaskID = taskID
	}
	return targets
}

func (s *WorkflowEngineService) resolveWorkflowSource(
	ctx context.Context, tenantID uint, params map[string]interface{}, operatorID, param string,
	spec *workflowAccessPlanSpec, resolver *workflowEngineAccessResolver,
) (workflowaccess.Source, error) {
	sourceURI := strings.TrimSpace(stringParam(params, param))
	if sourceURI == "" {
		return workflowaccess.Source{}, fmt.Errorf("%s is required", param)
	}
	locator, err := resourcetree.ParseURI(sourceURI)
	if err != nil {
		return workflowaccess.Source{}, fmt.Errorf("invalid %s: %w", param, err)
	}
	engine, err := resolver.engine(ctx, locator.EngineID)
	if err != nil {
		return workflowaccess.Source{}, err
	}
	if !engineselection.IsAvailable(engine) {
		return workflowaccess.Source{}, fmt.Errorf("source engine is unavailable")
	}
	if err := requireTenantBusinessEngine(engine, tenantID, "source engine"); err != nil {
		return workflowaccess.Source{}, err
	}
	if err := requireWorkflowStorageOperation(engine, "read"); err != nil {
		return workflowaccess.Source{}, err
	}
	resolved := locator.Clone()
	entrypoint := ""
	if spec.SourceScope == "parent" {
		if len(resolved.Path) < 2 {
			return workflowaccess.Source{}, fmt.Errorf("source locator must include a parent directory")
		}
		entrypoint = resolved.Path[len(resolved.Path)-1]
		resolved.Path = append([]string{}, resolved.Path[:len(resolved.Path)-1]...)
		resolved.Type = resourcetree.TypeDirectory
		if isObjectStorageEngine(engine.EngineType) {
			resolved.Type = resourcetree.TypePrefix
		}
	}
	sourceFormat := spec.SourceFormat
	if operatorID == "vector_to_pmtiles" {
		var tile commonModels.JSONMap
		sourceFormat, tile, err = s.workflowVectorTileFacts(ctx, tenantID, locator, params)
		if err != nil {
			return workflowaccess.Source{}, err
		}
		params["tile"] = tile
	} else if len(spec.SourceFormats) > 0 {
		sourceFormat = string(format.DetectFormat(lastPathSegment(locator.Path), nil))
		supported := false
		for _, candidate := range spec.SourceFormats {
			if candidate == sourceFormat {
				supported = true
			}
		}
		if !supported {
			return workflowaccess.Source{}, fmt.Errorf("unsupported source format: %s", sourceFormat)
		}
	}
	if operatorID == "gaussian_splat_to_ksplat" && strings.HasSuffix(strings.ToLower(lastPathSegment(locator.Path)), ".splat") {
		sourceFormat = "splat"
	}
	source, err := workflowaccess.ResolveSource(workflowaccess.ResourceSpec{
		Engine: engine, Locator: resolved, Kind: spec.SourceKind, Format: sourceFormat, Entrypoint: entrypoint,
		Metadata: commonModels.JSONMap{"locator": sourceURI, "engine_id": locator.EngineID},
	})
	if err != nil {
		return workflowaccess.Source{}, fmt.Errorf("resolve source: %w", err)
	}
	if sourceFormat == "tiff" {
		if s.metaClient == nil {
			return workflowaccess.Source{}, fmt.Errorf("TIFF source metadata client is unavailable")
		}
		item, err := s.metaClient.WithTenantID(tenantID).GetItemByCatalogPath(ctx, locator.EngineID, locator.FullName())
		if err != nil {
			return workflowaccess.Source{}, err
		}
		if item == nil || item.TenantID != tenantID {
			return workflowaccess.Source{}, fmt.Errorf("TIFF source metadata does not match its tenant")
		}
		source, err = dataitem.WithTIFFComponents(source, locator, item)
		if err != nil {
			return workflowaccess.Source{}, err
		}
	}
	if spec.SingleFile && len(source.RelatedFiles) != 0 {
		return workflowaccess.Source{}, fmt.Errorf("%s requires a single source file", operatorID)
	}
	if spec.SourceAccessMethods != nil && !slices.Contains(spec.SourceAccessMethods, source.Access.Method) {
		return workflowaccess.Source{}, fmt.Errorf("source access method %s is not supported by this operation", source.Access.Method)
	}
	return source, nil
}

func (s *WorkflowEngineService) deriveWorkflowAccessPlan(
	ctx context.Context,
	tenantID uint,
	params map[string]interface{},
	adapter workflowOperatorAdapterSpec,
	resolver *workflowEngineAccessResolver,
) ([]WorkflowProducedTarget, error) {
	spec := adapter.AccessPlan
	if spec == nil {
		return nil, fmt.Errorf("access plan spec is required")
	}
	var source workflowaccess.Source
	var target workflowaccess.Target
	var targetLocator *resourcetree.ResourceLocator
	if spec.SourceKind != "" {
		var err error
		source, err = s.resolveWorkflowSource(ctx, tenantID, params, adapter.OperatorID, "locator", spec, resolver)
		if err != nil {
			return nil, err
		}
	}
	if input, ok := modelLayerInputs[adapter.OperatorID]; ok {
		locator := input.port + "_locator"
		secondary, err := s.resolveWorkflowSource(ctx, tenantID, params, adapter.OperatorID, locator,
			&workflowAccessPlanSpec{SourceKind: "file", SingleFile: true, SourceFormats: []string{input.format}}, resolver)
		if err != nil {
			return nil, err
		}
		readPlan, err := workflowaccess.NewSourcePlan(secondary)
		if err != nil {
			return nil, err
		}
		params[input.port+"_access_plan"] = readPlan.JSONMap()
		delete(params, locator)
	}
	if spec.TargetKind != "" {
		targetFormat, contentType := spec.TargetFormat, spec.TargetContentType
		if len(spec.TargetFormatValues) > 0 {
			if option := stringParam(params, spec.TargetFormatOption); option != "" {
				var ok bool
				targetFormat, ok = spec.TargetFormatValues[option]
				if !ok {
					return nil, fmt.Errorf("%s", commoni18n.ForLanguage(commoni18n.Language(ctx), developi18n.MsgRasterSaveTargetInvalid))
				}
			}
			contentType = format.FormatToMIME(format.FormatType(targetFormat))
		}
		parentURI, name := strings.TrimSpace(stringParam(params, "target_parent_locator")), strings.TrimSpace(stringParam(params, "target_name"))
		if parentURI == "" || name == "" {
			return nil, fmt.Errorf("target_parent_locator and target_name are required")
		}
		if spec.TargetExtension != "" && !strings.HasSuffix(strings.ToLower(name), strings.ToLower(spec.TargetExtension)) {
			return nil, fmt.Errorf("target_name must end with %s", spec.TargetExtension)
		}
		if len(spec.TargetFormatValues) > 0 && string(format.DetectFormat(name, nil)) != targetFormat {
			return nil, fmt.Errorf("%s", commoni18n.ForLanguage(commoni18n.Language(ctx), developi18n.MsgRasterSaveTargetInvalid))
		}
		if targetFormat == "tiff" && spec.TargetKind == "file" && format.DetectFormat(name, nil) != format.FormatTIFF {
			return nil, fmt.Errorf("target_name must be a TIFF file")
		}
		if spec.BatchOutput && (name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00")) {
			return nil, fmt.Errorf("%s", commoni18n.ForLanguage("", developi18n.MsgRasterTileTargetNameInvalid))
		}
		parent, err := resourcetree.ParseURI(parentURI)
		if err != nil {
			return nil, fmt.Errorf("invalid target_parent_locator: %w", err)
		}
		engine, err := resolver.engine(ctx, parent.EngineID)
		if err != nil {
			return nil, err
		}
		if !engineselection.IsAvailable(engine) {
			return nil, fmt.Errorf("target engine is unavailable")
		}
		if err := requireTenantBusinessEngine(engine, tenantID, "target engine"); err != nil {
			return nil, err
		}
		if err := requireWorkflowStorageOperation(engine, "write"); err != nil {
			return nil, err
		}
		requestedWriteMode, err := normalizeWorkflowRequestedWriteMode(stringParam(params, "write_mode"))
		if err != nil {
			return nil, fmt.Errorf("resolve target: %w", err)
		}
		target, targetLocator, err = workflowaccess.ResolveTarget(workflowaccess.ResourceSpec{
			Engine: engine, Locator: parent, Kind: spec.TargetKind, Format: targetFormat, Name: name,
			RequestedWriteMode: requestedWriteMode, ContentType: contentType,
			Metadata: commonModels.JSONMap{"parent_locator": parentURI, "engine_id": parent.EngineID},
		})
		if err != nil {
			return nil, fmt.Errorf("resolve target: %w", err)
		}
		if (spec.CreateOnly && target.WriteMode != workflowaccess.WriteModeCreate) || (spec.TargetAccessMethods != nil && !slices.Contains(spec.TargetAccessMethods, target.Access.Method)) {
			return nil, fmt.Errorf("unsupported target access or write mode for %s", adapter.OperatorID)
		}
	}
	var plan commonModels.JSONMap
	switch {
	case spec.SourceKind != "" && spec.TargetKind != "":
		value, err := workflowaccess.New(source, target)
		if err != nil {
			return nil, err
		}
		plan = value.JSONMap()
	case spec.SourceKind != "":
		value, err := workflowaccess.NewSourcePlan(source)
		if err != nil {
			return nil, err
		}
		plan = value.JSONMap()
	case spec.TargetKind != "":
		value, err := workflowaccess.NewTargetPlan(target)
		if err != nil {
			return nil, err
		}
		plan = value.JSONMap()
	default:
		return nil, fmt.Errorf("access plan must declare a source or target")
	}
	options := commonModels.JSONMap{}
	for _, name := range spec.OptionParams {
		if value, ok := params[name]; ok && value != nil {
			options[name] = value
		}
		delete(params, name)
	}
	for _, name := range []string{"locator", "target_parent_locator", "target_name", "write_mode"} {
		delete(params, name)
	}
	params["access_plan"] = plan
	if len(options) > 0 {
		if adapter.OperatorID == "vector_to_pmtiles" {
			delete(options, "min_zoom")
			delete(options, "max_zoom")
		}
		params["options"] = options
	}
	if targetLocator == nil {
		return nil, nil
	}
	produced := workflowProducedTarget(targetLocator.EngineID, targetLocator.Type, targetLocator.Path)
	if adapter.OperatorID == "glb_to_html" {
		produced.PreviewPolicy = format.OfflineModel3DPreviewPolicy
	}
	produced.WriteMode = target.WriteMode
	produced.BatchScope = spec.BatchOutput
	if spec.BatchOutput && target.Access.Method == workflowaccess.MethodObjectStore {
		produced.Type = string(resourcetree.TypePrefix)
		produced.Locator = (&resourcetree.ResourceLocator{EngineID: produced.EngineID, Type: resourcetree.TypePrefix, Path: produced.Path}).ToURI()
	}
	return []WorkflowProducedTarget{produced}, nil
}

// normalizeWorkflowRequestedWriteMode accepts the public workflow contract
// while keeping existing saved definitions that used the provider action
// "replace" executable. The conversion is deliberately kept at the Develop
// boundary so providers only ever receive the physical create/replace mode.
func normalizeWorkflowRequestedWriteMode(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", workflowaccess.UserWriteModeCreate:
		return workflowaccess.UserWriteModeCreate, nil
	case workflowaccess.UserWriteModeOverwrite, workflowaccess.WriteModeReplace:
		return workflowaccess.UserWriteModeOverwrite, nil
	default:
		return "", fmt.Errorf("write_mode must be create or overwrite")
	}
}

func requireTenantBusinessEngine(engine *commonModels.Engine, tenantID uint, label string) error {
	if engine == nil {
		return fmt.Errorf("%s is required", label)
	}
	if engine.TenantID == nil {
		return fmt.Errorf("%s must be a tenant business engine", label)
	}
	if *engine.TenantID != tenantID {
		return fmt.Errorf("%s does not belong to current tenant", label)
	}
	return nil
}

func deriveWorkflowResourceParams(params map[string]interface{}, spec workflowOperatorAdapterSpec) ([]WorkflowProducedTarget, error) {
	activeBindings := 0
	for _, input := range spec.ResourceInputs {
		if strings.TrimSpace(stringParam(params, input.PublicParam)) != "" {
			activeBindings++
		}
	}
	for _, output := range spec.ResourceOutputs {
		if strings.TrimSpace(stringParam(params, output.ParentParam)) != "" {
			activeBindings++
		}
	}
	if activeBindings > 1 {
		return nil, fmt.Errorf("%s", commoni18n.ForLanguage("", developi18n.MsgWorkflowResourceBindingConflict))
	}
	producedTargets := make([]WorkflowProducedTarget, 0)
	for _, inputSpec := range spec.ResourceInputs {
		locator := stringParam(params, inputSpec.PublicParam)
		if locator == "" {
			continue
		}
		loc, err := resourcetree.ParseURI(locator)
		if err != nil {
			return nil, fmt.Errorf("invalid %s: %w", inputSpec.PublicParam, err)
		}
		if loc.Type == resourcetree.TypeIndex {
			if _, supported := workflowAdapterRuntimeParams(spec)["index"]; !supported {
				return nil, fmt.Errorf("operator %s does not support index resources", spec.OperatorID)
			}
		}
		if err := deriveWorkflowSourceParams(params, loc); err != nil {
			return nil, err
		}
		if _, declared := workflowAdapterRuntimeParams(spec)["format"]; declared && (loc.Type == resourcetree.TypeFile || loc.Type == resourcetree.TypeObject) {
			params["format"] = string(format.DetectFormat(lastPathSegment(loc.Path), nil))
		}
		delete(params, inputSpec.PublicParam)
	}

	for _, outputSpec := range spec.ResourceOutputs {
		parentLocator := stringParam(params, outputSpec.ParentParam)
		if parentLocator == "" {
			continue
		}
		loc, err := resourcetree.ParseURI(parentLocator)
		if err != nil {
			return nil, fmt.Errorf("invalid %s: %w", outputSpec.ParentParam, err)
		}
		targetName := strings.TrimSpace(stringParam(params, outputSpec.NameParam))
		if targetName == "" {
			return nil, fmt.Errorf("%s is required when %s is provided", outputSpec.NameParam, outputSpec.ParentParam)
		}
		target, err := deriveWorkflowTargetParams(params, loc, targetName)
		if err != nil {
			return nil, err
		}
		target.WriteMode = workflowLineageWriteMode(params, target.Type)
		producedTargets = append(producedTargets, target)
		delete(params, outputSpec.ParentParam)
		delete(params, outputSpec.NameParam)
	}

	return producedTargets, nil
}

func workflowLineageWriteMode(params map[string]interface{}, targetType string) string {
	raw := strings.ToLower(strings.TrimSpace(stringParam(params, "write_mode")))
	if raw == "" {
		raw = strings.ToLower(strings.TrimSpace(stringParam(params, "mode")))
	}
	switch raw {
	case "overwrite":
		return "replace"
	case "create", "replace", "append", "upsert":
		return raw
	case "fail":
		if targetType == string(resourcetree.TypeFile) {
			return "create"
		}
	case "":
		if overwrite, ok := params["overwrite"].(bool); ok {
			if overwrite {
				return "replace"
			}
			return "create"
		}
	}
	return ""
}

func deriveWorkflowSourceParams(params map[string]interface{}, loc *resourcetree.ResourceLocator) error {
	switch loc.Type {
	case resourcetree.TypeIndex:
		if len(loc.Path) != 1 || loc.Path[0] == "" {
			return fmt.Errorf("index locator must contain one concrete index name")
		}
		params["engine_id"] = loc.EngineID
		params["source_type"] = "index"
		params["index"] = loc.Path[0]
		params["__workflow_resource_derived"] = true
		params["__workflow_resource_kind"] = "index"
	case resourcetree.TypeTable, resourcetree.TypeCollection:
		schema, table := schemaTableFromPath(loc.Path)
		if table == "" {
			return fmt.Errorf("locator path must include table name")
		}
		params["engine_id"] = loc.EngineID
		params["schema"] = schema
		params["table"] = table
		params["__workflow_resource_derived"] = true
	case resourcetree.TypeFile:
		filePath := slashPath(loc.Path)
		if filePath == "" {
			return fmt.Errorf("file locator path must include file name")
		}
		params["engine_id"] = loc.EngineID
		params["path"] = filePath
		params["__workflow_resource_derived"] = true
		params["__workflow_resource_kind"] = "file"
	case resourcetree.TypeObject:
		objectPath, err := objectContentPath(loc.Path)
		if err != nil {
			return err
		}
		params["engine_id"] = loc.EngineID
		params["path"] = objectPath
		params["__workflow_resource_derived"] = true
		params["__workflow_resource_kind"] = "object"
	default:
		return fmt.Errorf("locator must point to table, collection, index, file or object, got %s", loc.Type)
	}
	return nil
}

func deriveWorkflowTargetParams(params map[string]interface{}, loc *resourcetree.ResourceLocator, targetName string) (WorkflowProducedTarget, error) {
	switch loc.Type {
	case resourcetree.TypeDatabase, resourcetree.TypeSchema:
		schema := lastPathSegment(loc.Path)
		if schema == "" {
			return WorkflowProducedTarget{}, fmt.Errorf("target_parent_locator path must include schema or database name")
		}
		params["engine_id"] = loc.EngineID
		params["schema"] = schema
		params["table"] = targetName
		params["__workflow_resource_derived"] = true
		return workflowProducedTarget(loc.EngineID, resourcetree.TypeTable, appendPath(loc.Path, targetName)), nil
	case resourcetree.TypeRoot:
		params["engine_id"] = loc.EngineID
		params["path"] = targetName
		params["__workflow_resource_derived"] = true
		params["__workflow_resource_kind"] = "file"
		return workflowProducedTarget(loc.EngineID, resourcetree.TypeFile, []string{targetName}), nil
	case resourcetree.TypeDirectory, resourcetree.TypeDir:
		parentPath := slashPath(loc.Path)
		if parentPath == "" {
			return WorkflowProducedTarget{}, fmt.Errorf("target_parent_locator path must include directory path")
		}
		params["engine_id"] = loc.EngineID
		params["path"] = joinResourcePath(parentPath, targetName)
		params["__workflow_resource_derived"] = true
		params["__workflow_resource_kind"] = "directory"
		return workflowProducedTarget(loc.EngineID, resourcetree.TypeFile, appendPath(loc.Path, targetName)), nil
	case resourcetree.TypeBucket, resourcetree.TypePrefix:
		objectPath, err := objectContentPath(appendPath(loc.Path, targetName))
		if err != nil {
			return WorkflowProducedTarget{}, err
		}
		params["engine_id"] = loc.EngineID
		params["path"] = objectPath
		params["__workflow_resource_derived"] = true
		params["__workflow_resource_kind"] = "object"
		return workflowProducedTarget(loc.EngineID, resourcetree.TypeObject, appendPath(loc.Path, targetName)), nil
	default:
		return WorkflowProducedTarget{}, fmt.Errorf("target_parent_locator must point to database, schema, root, directory, bucket or prefix, got %s", loc.Type)
	}
}

func workflowProducedTarget(engineID uint, resourceType resourcetree.ResourceType, resourcePath []string) WorkflowProducedTarget {
	locator := &resourcetree.ResourceLocator{
		EngineID: engineID,
		Type:     resourceType,
		Path:     resourcePath,
	}
	return WorkflowProducedTarget{
		EngineID: engineID,
		Type:     string(resourceType),
		Path:     resourcePath,
		Locator:  locator.ToURI(),
	}
}

func schemaTableFromPath(path []string) (string, string) {
	if len(path) == 0 {
		return "", ""
	}
	table := path[len(path)-1]
	if len(path) == 1 {
		return "", table
	}
	return path[len(path)-2], table
}

func lastPathSegment(path []string) string {
	if len(path) == 0 {
		return ""
	}
	return path[len(path)-1]
}

func slashPath(segments []string) string {
	cleaned := make([]string, 0, len(segments))
	for _, segment := range segments {
		if segment = strings.Trim(segment, "/ "); segment != "" {
			cleaned = append(cleaned, segment)
		}
	}
	return strings.Join(cleaned, "/")
}

func objectContentPath(segments []string) (string, error) {
	if len(segments) < 2 {
		return "", fmt.Errorf("object storage locator path must include bucket and object key")
	}
	bucket := strings.Trim(segments[0], "/ ")
	key := slashPath(segments[1:])
	if bucket == "" || key == "" {
		return "", fmt.Errorf("object storage locator path must include bucket and object key")
	}
	return bucket + "/" + key, nil
}

func joinResourcePath(parentPath, targetName string) string {
	return path.Join(parentPath, targetName)
}

func appendPath(segments []string, targetName string) []string {
	next := make([]string, 0, len(segments)+1)
	next = append(next, segments...)
	next = append(next, targetName)
	return next
}

func normalizeDerivedWorkflowPath(
	params map[string]interface{},
	engineType string,
	connectionInfo plugin.ConnectionInfo,
) error {
	resourceKind := strings.TrimSpace(stringParam(params, "__workflow_resource_kind"))
	if resourceKind == "index" {
		if engineType != "elasticsearch" {
			return fmt.Errorf("index loading requires an Elasticsearch engine")
		}
		return nil
	}
	if resourceKind == "" {
		return nil
	}
	pathValue := stringParam(params, "path")
	if engineType == "hdfs" {
		config, err := hdfs.ParseConnectionInfo(connectionInfo)
		if err != nil {
			return err
		}
		relative, _ := params["path"].(string)
		if relative == "" {
			return fmt.Errorf("derived HDFS resource path is empty")
		}
		params["path"], err = config.NativeURI(relative)
		return err
	}
	if pathValue == "" {
		return fmt.Errorf("derived resource path is empty")
	}

	if resourceKind == "object" || (resourceKind == "directory" && isObjectStorageEngine(engineType)) {
		if strings.HasPrefix(pathValue, "s3://") || strings.HasPrefix(pathValue, "s3a://") {
			return nil
		}
		parts := strings.SplitN(pathValue, "/", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return fmt.Errorf("object storage path must include bucket and object key")
		}
		params["path"] = (&url.URL{Scheme: "s3a", Host: parts[0], Path: "/" + parts[1]}).String()
		return nil
	}
	return nil
}

func isObjectStorageEngine(engineType string) bool {
	registered, err := plugin.Get(strings.ToLower(strings.TrimSpace(engineType)))
	return err == nil && registered.Capabilities().EngineFamily == "object"
}

func stringParam(params map[string]interface{}, key string) string {
	switch value := params[key].(type) {
	case string:
		return strings.TrimSpace(value)
	default:
		return ""
	}
}

func requireWorkflowStorageOperation(engine *commonModels.Engine, operation string) error {
	if engine == nil {
		return fmt.Errorf("存储引擎实例不可用")
	}
	caps, err := engineselection.ParseCapabilities(engine.Capabilities)
	if err != nil || !caps.SupportsStorageOperation(operation) {
		return fmt.Errorf("%s: %s", commoni18n.ForLanguage("", developi18n.MsgWorkflowStorageOperationUnsupported), operation)
	}
	return nil
}
