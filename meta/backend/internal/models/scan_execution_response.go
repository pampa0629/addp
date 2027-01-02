package models

import (
	"encoding/json"

	"github.com/addp/common/authorization"
	"github.com/addp/common/engine/plugin"
	commonExecution "github.com/addp/common/execution"
)

// ScanExecutionResponse exposes immutable observations, never the execution model.
type ScanExecutionResponse struct {
	*commonExecution.Observation
	TenantID     int                  `json:"tenant_id"`
	ScanContext  ScanExecutionContext `json:"scan_context"`
	ScanProgress *ScanProgress        `json:"scan_progress,omitempty"`
}

type ScanExecutionContext struct {
	NodeRefresh           bool   `json:"node_refresh,omitempty"`
	CancellationRequested bool   `json:"cancellation_requested,omitempty"`
	EngineID              uint   `json:"engine_id"`
	ScanDepth             string `json:"scan_depth,omitempty"`
}

func NewScanExecutionResponse(item *commonExecution.TaskExecution) *ScanExecutionResponse {
	if item == nil {
		return nil
	}
	context := ScanExecutionContext{}
	if data, err := json.Marshal(item.ExecutionConfig); err == nil {
		var parsed ScanExecutionContext
		if json.Unmarshal(data, &parsed) == nil {
			context.EngineID = parsed.EngineID
			if parsed.ScanDepth == "basic" || parsed.ScanDepth == "deep" {
				context.ScanDepth = parsed.ScanDepth
			}
		}
	}
	context.NodeRefresh = NodeRefreshScope(item) != nil
	_, context.CancellationRequested = item.Metadata[ScanCancellationKey]
	progress := ObserveScanProgress(item.Metadata)
	// A final progress report can precede a cancellation or a failed completion.
	if progress != nil && item.Status != commonExecution.ExecutionStatusSuccess {
		progress.GitChanges = nil
	}
	return &ScanExecutionResponse{Observation: commonExecution.Observe(item), TenantID: item.TenantID, ScanContext: context, ScanProgress: progress}
}

func NewScanExecutionResponses(items []*commonExecution.TaskExecution) []*ScanExecutionResponse {
	result := make([]*ScanExecutionResponse, 0, len(items))
	for _, item := range items {
		result = append(result, NewScanExecutionResponse(item))
	}
	return result
}

// ScanExecutionListResponse uses the same safe projection as the detail.
type ScanExecutionListResponse struct {
	Items      []*ScanExecutionResponse `json:"items"`
	Total      int64                    `json:"total"`
	Page       int                      `json:"page"`
	PageSize   int                      `json:"page_size"`
	TotalPages int64                    `json:"total_pages"`
}

const ScanCancellationKey = "scan_cancellation"

// NodeRefreshScope describes an interactive directory execution, never a task,
// a production child, an item refresh or an engine-wide scan.
func NodeRefreshScope(run *commonExecution.TaskExecution) *authorization.MetadataRefreshScope {
	if run == nil || run.SourceTaskID != nil || run.ParentExecutionID != nil || run.TriggerType != commonExecution.TriggerTypeManual ||
		(run.ExecutionConfig["scan_depth"] != "basic" && run.ExecutionConfig["scan_depth"] != "deep") || run.ExecutionConfig["engine_type"] != "nfs" || run.ActorPrincipalID == nil || run.ActorTenantMembershipID == nil {
		return nil
	}
	raw, err := json.Marshal(run.ExecutionConfig["refresh_scope"])
	var scope authorization.MetadataRefreshScope
	if err != nil || json.Unmarshal(raw, &scope) != nil || scope.Query.Kind != "node" || scope.Validate() != nil ||
		scope.Query.Target.Segments[len(scope.Query.Target.Segments)-1].Term != plugin.EngineCatalogTermDirectory ||
		run.IssuedAuthorizationVersion == nil || scope.Operator.AuthorizationVersion != *run.IssuedAuthorizationVersion ||
		scope.TenantID != int64(run.TenantID) || scope.EngineVersion != run.ExecutionConfig["engine_version"] ||
		scope.Operator.PrincipalID != *run.ActorPrincipalID || scope.Operator.MembershipID != *run.ActorTenantMembershipID {
		return nil
	}
	return &scope
}
