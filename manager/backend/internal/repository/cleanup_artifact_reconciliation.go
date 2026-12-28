package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/execution"
	"github.com/addp/manager/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UnknownGenerationReconciliation is deliberately narrower than a generic
// unknown-effect retry. It can only close a generation writer whose terminal
// execution records that the operator was unavailable before dispatch.
type UnknownGenerationReconciliation struct {
	TenantID    uint
	ExecutionID string
	Reason      string
}

// ReconcileUnknownGeneration settles a bounded, pre-dispatch unknown writer.
// It retains the original failed execution and operation row, fences any late
// writer by advancing every target generation, and records the resolution
// reason on the operation. Unknown effects with any other evidence remain
// held and must be handled by their Owner.
func ReconcileUnknownGeneration(ctx context.Context, db *gorm.DB, evidence UnknownGenerationReconciliation) error {
	if db == nil || evidence.TenantID == 0 || strings.TrimSpace(evidence.ExecutionID) == "" || evidence.Reason != ReconciliationReasonOperatorUnavailableBeforeDispatch {
		return commonapi.ErrConflict
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var op models.CleanupArtifactOperation
		if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND tenant_id = ?", evidence.ExecutionID, evidence.TenantID).First(&op).Error; err != nil {
			return err
		}
		if op.Origin != "generation" || op.ExecutionID != evidence.ExecutionID || op.Action != "write" || op.State != "unknown" || ArtifactOperationBinding(op) != op.BindingDigest {
			return commonapi.ErrConflict
		}

		var item execution.TaskExecution
		if err := tx.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("execution_id = ? AND tenant_id = ? AND module = ?", evidence.ExecutionID, evidence.TenantID, execution.ModuleManager).First(&item).Error; err != nil {
			return err
		}
		if item.TaskType != execution.TaskTypeRasterCOGGeneration || item.Status != execution.ExecutionStatusFailed || item.LeaseToken != nil || item.LeaseOwner != nil || item.LeaseExpiresAt != nil {
			return commonapi.ErrConflict
		}
		message, _ := item.ErrorDetails["message"].(string)
		if !strings.Contains(message, "direct workflow operator raster_to_cog is unavailable for raster COG generation:") {
			return commonapi.ErrConflict
		}
		if item.SourceTaskID == nil || strings.TrimSpace(*item.SourceTaskID) == "" {
			return commonapi.ErrConflict
		}
		var active int64
		if err := tx.WithContext(ctx).Model(&execution.TaskExecution{}).Where(
			"tenant_id = ? AND module = ? AND task_type = ? AND source_task_id = ? AND status IN ?",
			int(evidence.TenantID), execution.ModuleManager, item.TaskType, *item.SourceTaskID,
			[]string{execution.ExecutionStatusPending, execution.ExecutionStatusRunning},
		).Count(&active).Error; err != nil {
			return err
		}
		if active != 0 {
			return commonapi.ErrConflict
		}

		var tokens []CleanupTargetToken
		if err := json.Unmarshal([]byte(op.TargetKeys), &tokens); err != nil || len(tokens) < 2 {
			return commonapi.ErrConflict
		}
		for _, token := range tokens {
			if token.Key.TenantID != evidence.TenantID {
				return commonapi.ErrConflict
			}
		}
		// advance=true fences a late writer that retained generation zero.
		if err := FinishCleanupTargets(ctx, tx, tokens, op.ID, true); err != nil {
			return err
		}
		now := time.Now().UTC()
		result := tx.WithContext(ctx).Model(&op).Where("id = ? AND state = ? AND binding_digest = ?", op.ID, "unknown", op.BindingDigest).Updates(map[string]interface{}{
			"state":        "reconciled",
			"resolution":   evidence.Reason,
			"finalized_at": now,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("%w: cleanup reconciliation was superseded", commonapi.ErrConflict)
		}
		return nil
	})
}
