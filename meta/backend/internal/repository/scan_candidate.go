package repository

import (
	"context"

	"github.com/addp/common/execution"
	"gorm.io/gorm"
)

// NextScanCandidate applies Meta's dependency rules in the caller's transaction.
func NextScanCandidate(ctx context.Context, tx *gorm.DB) (*execution.PendingIdentity, error) {
	basicExecutionID := "task_executions.execution_config->>'production_basic_execution_id'"
	if tx.Dialector.Name() == "mysql" {
		basicExecutionID = "JSON_VALUE(task_executions.execution_config, '$.production_basic_execution_id') COLLATE utf8mb4_0900_bin"
	}
	eligible := tx.Where(`NOT EXISTS (SELECT 1 FROM common.task_executions AS basic
 WHERE basic.execution_id = ` + basicExecutionID + `
 AND basic.tenant_id = task_executions.tenant_id AND basic.module = 'meta' AND basic.task_type = 'scan'
 AND basic.status IN ('pending','running'))`)
	return execution.LockNextPending(ctx, eligible, execution.ModuleMeta, execution.TaskTypeScan)
}
