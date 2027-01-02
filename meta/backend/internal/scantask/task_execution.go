package scantask

import (
	"errors"
	"fmt"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	commonExecution "github.com/addp/common/execution"
	commonModels "github.com/addp/common/models"
	metaModels "github.com/addp/meta/internal/models"
	"github.com/addp/meta/internal/scanflow"
	"github.com/google/uuid"
)

func NewManualExecution(tenantID, userID uint, engineID uint, itemID uint, storageType string, targets []string, catalogPaths []string, refGroups []metaModels.ScanRefGroup, scanDepth string, force bool, source string, now time.Time) *commonExecution.TaskExecution {
	userIDInt := int(userID)
	source = strings.TrimSpace(source)
	if source == "" {
		source = commonExecution.ModuleMeta
	}
	return &commonExecution.TaskExecution{
		TenantID:          int(tenantID),
		ExecutionID:       uuid.New().String(),
		Module:            commonExecution.ModuleMeta,
		TaskType:          commonExecution.TaskTypeScan,
		ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
		Source:            source,
		Status:            commonExecution.ExecutionStatusPending,
		TriggerType:       commonExecution.TriggerTypeManual,
		TriggeredBy:       &userIDInt,
		ExecutionConfig: scanflow.ManualExecutionConfig(
			engineID,
			itemID,
			storageType,
			targets,
			catalogPaths,
			refGroups,
			scanDepth,
			force,
			source,
		),
		CreatedAt: now,
		UpdatedAt: now,
	}
}

func NewTaskManualExecution(task *metaModels.ScanTask, userID uint, storageType string, now time.Time) *commonExecution.TaskExecution {
	return NewTaskExecution(task, userID, storageType, commonExecution.TriggerTypeManual, commonExecution.ModuleMeta, nil, now)
}

func NewTaskExecution(task *metaModels.ScanTask, userID uint, storageType string, triggerType string, source string, parentExecutionID *string, now time.Time) *commonExecution.TaskExecution {
	userIDInt := int(userID)
	source = strings.TrimSpace(source)
	if source == "" {
		source = commonExecution.ModuleMeta
	}
	return &commonExecution.TaskExecution{
		TenantID:          int(task.TenantID),
		ExecutionID:       uuid.New().String(),
		Module:            commonExecution.ModuleMeta,
		TaskType:          commonExecution.TaskTypeScan,
		ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
		Source:            source,
		SourceTaskID:      commonExecution.NewSourceTaskIDFromUint(task.ID),
		SourceTaskName:    &task.Name,
		ParentExecutionID: parentExecutionID,
		Status:            commonExecution.ExecutionStatusPending,
		TriggerType:       triggerType,
		TriggeredBy:       &userIDInt,
		ExecutionConfig:   scanflow.TaskExecutionConfig(task.EngineID, storageType, task.Scope, task.Parameters, scanflow.ScanDepthDeep, source),
		CreatedAt:         now,
		UpdatedAt:         now,
	}
}

func NewScheduledExecution(task *metaModels.ScanTask, storageType string, targets scanflow.TargetSet, plannedRunAt time.Time, now time.Time) *commonExecution.TaskExecution {
	return &commonExecution.TaskExecution{
		TenantID:          int(task.TenantID),
		ExecutionID:       uuid.New().String(),
		Module:            commonExecution.ModuleMeta,
		TaskType:          commonExecution.TaskTypeScan,
		ExecutionBoundary: commonExecution.ExecutionBoundaryBounded,
		Source:            commonExecution.ModuleMeta,
		SourceTaskID:      commonExecution.NewSourceTaskIDFromUint(task.ID),
		SourceTaskName:    &task.Name,
		Status:            commonExecution.ExecutionStatusPending,
		TriggerType:       metaModels.TriggerTypeScheduled,
		ExecutionConfig:   scanflow.TargetExecutionConfig(task.EngineID, storageType, targets.CatalogPaths, targets.RefGroups, JSONMapString(task.Parameters, "scan_depth", scanflow.ScanDepthDeep), JSONMapBool(task.Parameters, "force", false), "meta", plannedRunAt.Format(time.RFC3339Nano)),
		CreatedAt:         now,
		UpdatedAt:         now,
	}
}

func RunningExecutionFields() map[string]interface{} {
	return map[string]interface{}{
		"current_step": "任务开始执行",
	}
}

type IndexDeliveryError struct {
	MetadataDocuments, ContentDocuments int64
}

func (e *IndexDeliveryError) Error() string {
	return fmt.Sprintf("Manager index delivery unconfirmed (technical_metadata=%d, extracted_content=%d)", e.MetadataDocuments, e.ContentDocuments)
}

func FailedExecutionFields(resp *metaModels.ScanResponse, storageType string, scanErr error) map[string]interface{} {
	errorDetails := commonModels.JSONMap{
		"message": scanErr.Error(),
	}
	var delivery *IndexDeliveryError
	if errors.As(scanErr, &delivery) {
		errorDetails["code"] = "meta.scan.index_unconfirmed"
		errorDetails["diagnostic"] = commonExecution.NewFailureDiagnostic("result", "scan_index_unconfirmed")
		errorDetails["unconfirmed_metadata_documents"] = delivery.MetadataDocuments
		errorDetails["unconfirmed_content_documents"] = delivery.ContentDocuments
	}
	if errors.Is(scanErr, commonapi.ErrForbidden) {
		// Safe execution observations consume this existing machine code. Do not
		// infer denial from localized prose or turn dependency failures into it.
		errorDetails["code"] = "dispatch_denied"
	}
	if count, samples := scanflow.FailedTargetDetails(scanErr); count > 0 {
		errorDetails["failed_targets_count"] = count
		errorDetails["failed_target_samples"] = samples
	}
	return map[string]interface{}{
		"status":        commonExecution.ExecutionStatusFailed,
		"current_step":  boundedExecutionStep(fmt.Sprintf("执行失败: %v", scanErr)),
		"error_details": errorDetails,
		"metadata":      scanExecutionMetadata(resp, storageType),
	}
}

func boundedExecutionStep(value string) string {
	const maxRunes = 255
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes])
}

func SuccessfulExecutionFields(resp *metaModels.ScanResponse, storageType string) map[string]interface{} {
	metadata := scanExecutionMetadata(resp, storageType)
	return map[string]interface{}{
		"status":       commonExecution.ExecutionStatusSuccess,
		"progress":     100,
		"current_step": "执行完成",
		"metadata":     metadata,
	}
}

func scanExecutionMetadata(resp *metaModels.ScanResponse, storageType string) commonModels.JSONMap {
	metadata := commonModels.JSONMap{
		"storage_type": storageType,
	}
	if resp != nil {
		metadata["catalog_nodes_scanned"] = resp.CatalogNodesScanned
		metadata["items_scanned"] = resp.ItemsScanned
		metadata["fields_scanned"] = resp.FieldsScanned
		if resp.Extraction != nil {
			metadata["extraction"] = commonModels.JSONMap{
				"documents":    resp.Extraction.Documents,
				"extracted":    resp.Extraction.Extracted,
				"unsupported":  resp.Extraction.Unsupported,
				"failed":       resp.Extraction.Failed,
				"indexed":      resp.Extraction.Indexed,
				"index_failed": resp.Extraction.IndexFailed,
			}
		}
	}
	return metadata
}

func TaskStatusBackfillFields(executionID string, status string, completedAt time.Time) map[string]interface{} {
	return map[string]interface{}{
		"last_run_at":           completedAt,
		"last_execution_id":     executionID,
		"last_execution_status": status,
	}
}

func ScheduledTaskTriggerFields(lastRunAt time.Time, nextRunAt *time.Time) map[string]interface{} {
	fields := map[string]interface{}{
		"last_run_at": lastRunAt,
	}
	if nextRunAt != nil {
		fields["next_run_at"] = *nextRunAt
	}
	return fields
}
