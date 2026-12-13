package models

import (
	"database/sql/driver"
	"encoding/json"
	"time"

	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
)

// ExecutionResult 执行结果（支持任意 JSON 结构）
type ExecutionResult map[string]interface{}

// Value 实现 driver.Valuer 接口
func (r ExecutionResult) Value() (driver.Value, error) {
	if r == nil {
		return nil, nil
	}
	return json.Marshal(r)
}

// Scan 实现 sql.Scanner 接口
func (r *ExecutionResult) Scan(value interface{}) error {
	if value == nil {
		*r = nil
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		return nil
	}
	return json.Unmarshal(bytes, r)
}

// CreateExecutionRequest 创建执行请求
type CreateExecutionRequest struct {
	DevType                string                 `json:"dev_type" binding:"omitempty,oneof=query workflow script"`
	TriggerType            string                 `json:"trigger_type" binding:"omitempty,oneof=manual scheduled"`
	Content                map[string]interface{} `json:"content"` // 执行内容（对于临时执行）
	ExecutionConfig        map[string]interface{} `json:"execution_config"`
	Parameters             map[string]interface{} `json:"parameters,omitempty"`
	Timeout                int                    `json:"timeout"`
	QueryConfirmationToken string                 `json:"query_confirmation_token,omitempty"`
	ApprovalID             string                 `json:"approval_id,omitempty" binding:"omitempty,uuid"`
	RequestFingerprint     string                 `json:"request_fingerprint,omitempty" binding:"omitempty,len=64,hexadecimal"`
}

type CreateQueryExportRequest struct {
	Format   string `json:"format" binding:"omitempty,oneof=csv"`
	FileName string `json:"file_name" binding:"required"`
}

type CreateQueryExportResponse struct {
	RequiresCurrentUser bool   `json:"requires_current_user,omitempty"`
	ID                  uint   `json:"id"`
	Format              string `json:"format"`
	FileName            string `json:"file_name"`
	TransferExecutionID string `json:"transfer_execution_id"`
	Status              string `json:"status"`
	ErrorMessage        string `json:"error_message,omitempty"`
	DownloadURL         string `json:"download_url,omitempty"`
	CreatedAt           string `json:"created_at,omitempty"`
	UpdatedAt           string `json:"updated_at,omitempty"`
}

// UpdateExecutionRequest 更新执行状态请求
type UpdateExecutionRequest struct {
	Status          string                 `json:"status" binding:"omitempty,oneof=pending running success failed timeout cancelled"`
	Progress        int                    `json:"progress" binding:"min=0,max=100"`
	CurrentStep     string                 `json:"current_step"`
	Result          map[string]interface{} `json:"result"`
	ErrorMessage    string                 `json:"error_message"`
	ExecutionTimeMs *int64                 `json:"execution_time_ms"`
	RowsAffected    *int64                 `json:"rows_affected"`
	ResultSizeBytes *int64                 `json:"result_size_bytes"`
}

// ListExecutionsRequest 查询执行列表请求
type ListExecutionsRequest struct {
	Page         int    `form:"page" binding:"min=1"`
	PageSize     int    `form:"page_size" binding:"min=1,max=100"`
	SourceTaskID string `form:"source_task_id"`
	DevType      string `form:"dev_type" binding:"omitempty,oneof=query workflow script"`
	Status       string `form:"status" binding:"omitempty,oneof=pending running success failed timeout cancelled"`
	TriggerType  string `form:"trigger_type" binding:"omitempty,oneof=manual scheduled"`
	StartDate    string `form:"start_date"` // YYYY-MM-DD
	EndDate      string `form:"end_date"`   // YYYY-MM-DD
}

// ExecutionWithDevTask 执行记录和开发任务关联
type ExecutionWithDevTask struct {
	*commonExecution.Observation
	ExecutionConfig     commonModels.JSONMap `json:"execution_config,omitempty"`
	DevTask             *DevTask             `json:"dev_task,omitempty"`
	Outputs             commonModels.JSONMap `json:"outputs,omitempty"`
	WorkflowProcess     *WorkflowProcess     `json:"workflow_process,omitempty"`
	FileApprovalPending *FileApprovalPending `json:"file_approval_pending,omitempty"`
}

// FileApprovalPending is the original actor's view of a current pending observation.
type FileApprovalPending struct {
	ApprovedCount    int                         `json:"approved_count"`
	PendingTargets   []FileApprovalPendingTarget `json:"pending_targets"`
	ApprovalDeadline time.Time                   `json:"approval_deadline"`
}

type FileApprovalPendingTarget struct {
	TargetIndex int    `json:"target_index"`
	NodeID      string `json:"node_id"`
}

// WorkflowProcess separates frozen data references from observed node status.
type WorkflowProcess struct {
	Nodes           []WorkflowProcessNode `json:"nodes"`
	DefinitionLinks []WorkflowProcessLink `json:"definition_links"`
}

type WorkflowProcessNode struct {
	ID       string `json:"id"`
	Operator string `json:"operator"`
	Status   string `json:"status" enums:"unknown,observed,succeeded,failed"`
}

type WorkflowProcessLink struct {
	FromNode       string `json:"from_node"`
	OutputPort     string `json:"output_port,omitempty"`
	ToNode         string `json:"to_node"`
	InputParameter string `json:"input_parameter"`
}

// ListExecutionsResponse 执行列表响应
type ListExecutionsResponse struct {
	Executions []ExecutionWithDevTask `json:"executions"`
	Total      int64                  `json:"total"`
	Page       int                    `json:"page"`
	PageSize   int                    `json:"page_size"`
}

// ExecutionStatistics 执行统计
type ExecutionStatistics struct {
	TotalExecutions   int64   `json:"total_executions"`
	SuccessCount      int64   `json:"success_count"`
	FailedCount       int64   `json:"failed_count"`
	RunningCount      int64   `json:"running_count"`
	SuccessRate       float64 `json:"success_rate"`
	AvgExecutionTime  float64 `json:"avg_execution_time_ms"`
	TotalRowsAffected int64   `json:"total_rows_affected"`
}
