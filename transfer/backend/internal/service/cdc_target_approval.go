package service

import (
	"context"
	"errors"
	"strconv"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/execution"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/planner"
	"github.com/addp/transfer/internal/repository"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type CDCTargetScopeReader interface {
	GetCDCTargetApprovalScope(context.Context, uint, string) (*authorization.CDCTargetApprovalScope, error)
}

func (s *TaskService) SetCDCTargetApprovalScope(reader CDCTargetScopeReader) {
	s.cdcApprovalScope = reader
}

func cdcTargetBinding(task *models.TransferTask) (models.CDCTargetBinding, error) {
	spec, err := planner.ParseDatabaseCDCTaskSpec(task.Config)
	if err != nil {
		return models.CDCTargetBinding{}, ErrInvalidTaskConfig
	}
	parent, err := spec.Target.ParentResourceLocator()
	if err != nil {
		return models.CDCTargetBinding{}, err
	}
	digest, err := task.DefinitionAuthorizationHash()
	if err != nil {
		return models.CDCTargetBinding{}, err
	}
	return models.CDCTargetBinding{TaskID: task.ID, TenantID: task.TenantID, ApplyIdentity: task.ApplyIdentity, DefinitionHash: digest, EngineID: parent.EngineID, ParentLocator: spec.Target.ParentLocator, TableName: spec.Target.Name}, nil
}

// ReviewCDCTarget derives the table from the persisted task. A decision is valid only
// for the revision the user reviewed, with System checking the present User token.
func (s *TaskService) ReviewCDCTarget(ctx context.Context, id, tenant uint, decision *models.CDCTargetDecision) (*models.CDCTargetReview, error) {
	facts, ok := ctx.Value(protectionAuthContextKey{}).(authorization.AuthContext)
	token, _ := ctx.Value(taskAuthorizationTokenKey{}).(string)
	if !ok || facts.Principal.Type != "user" || facts.Context.Type != "tenant" || facts.Context.TenantID == nil || *facts.Context.TenantID != strconv.FormatUint(uint64(tenant), 10) || facts.Context.TenantMembershipID == nil || !authorization.HasContextPermissions(facts, "transfer.cdc_target.approve") {
		return nil, commonapi.ErrForbidden
	}
	if s.cdcApprovalScope == nil {
		return nil, ErrTaskAuthorizationUnavailable
	}
	var task models.TransferTask
	db := s.db.WithContext(ctx)
	if err := db.Where("tenant_id = ? AND id = ?", tenant, id).First(&task).Error; err != nil {
		return nil, err
	}
	target, err := cdcTargetBinding(&task)
	if err != nil {
		return nil, err
	}
	scope, err := s.cdcApprovalScope.GetCDCTargetApprovalScope(ctx, target.EngineID, token)
	if err != nil {
		status, _ := client.SystemAPIStatusCode(err)
		switch status {
		case 401:
			return nil, commonapi.ErrUnauthorized
		case 403, 404:
			return nil, commonapi.ErrForbidden
		}
		return nil, ErrTaskAuthorizationUnavailable
	}
	if scope == nil || scope.EngineVersion <= 0 || scope.EngineID != int64(target.EngineID) || scope.TenantID != int64(tenant) || facts.Principal.ID != strconv.FormatInt(scope.Operator.PrincipalID, 10) || *facts.Context.TenantMembershipID != strconv.FormatInt(scope.Operator.MembershipID, 10) || facts.Authorization.AuthorizationVersion != strconv.FormatInt(scope.Operator.AuthorizationVersion, 10) {
		return nil, commonapi.ErrForbidden
	}
	target.EngineVersion = scope.EngineVersion
	review := models.CDCTargetReview{Target: target}
	err = db.Transaction(func(tx *gorm.DB) error {
		if decision != nil {
			var locked models.TransferTask
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", tenant, id).First(&locked).Error; err != nil {
				return err
			}
			current, err := cdcTargetBinding(&locked)
			if err != nil {
				return err
			}
			current.EngineVersion = scope.EngineVersion
			if current != target || decision.Target != target {
				return commonapi.ErrConflict
			}
		}
		var row models.CDCTargetApproval
		err := tx.Where("tenant_id = ? AND task_id = ?", tenant, id).Take(&row).Error
		exists := err == nil
		if !exists && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		matchesEngine := exists && row.EngineID == target.EngineID
		if matchesEngine {
			review.Approval = &row
		}
		if decision == nil {
			return nil
		}
		var reviewedRevision uint64
		if matchesEngine {
			reviewedRevision = row.Revision
		}
		if decision.ReviewedRevision != reviewedRevision {
			return commonapi.ErrConflict
		}
		now, err := execution.DatabaseNow(tx)
		if err != nil {
			return err
		}
		switch decision.Decision {
		case "approve":
			if decision.ExpiresAt == nil || !decision.ExpiresAt.After(now) {
				return commonapi.ErrBadRequest
			}
			if row.CDCTargetBinding != target {
				row.FirstStartedAt = nil
			}
			row.CDCTargetBinding = target
			row.ApproverID = scope.Operator.PrincipalID
			row.ApprovedAt = now.UTC().Truncate(time.Microsecond)
			row.ExpiresAt = decision.ExpiresAt.UTC().Truncate(time.Microsecond)
			row.RevokedAt = nil
		case "revoke":
			if !exists || row.CDCTargetBinding != target || decision.ExpiresAt != nil {
				return commonapi.ErrConflict
			}
			row.RevokedAt = &now
		default:
			return commonapi.ErrBadRequest
		}
		row.Revision++
		review.Approval = &row
		if !exists {
			return tx.Create(&row).Error
		}
		return tx.Save(&row).Error
	})
	return &review, err
}

// ReadApprovedCDCTarget checks the saved definition under the same task lock used by reviewers.
func (s *TaskService) ReadApprovedCDCTarget(ctx context.Context, tenant, id uint) (*client.ApprovedCDCTarget, error) {
	return s.readApprovedCDCTarget(ctx, tenant, id, nil)
}

func (s *TaskService) ReadClaimedCDCTarget(ctx context.Context, tenant, id uint, claim client.CDCApplyClaim) (*client.ApprovedCDCTarget, error) {
	return s.readApprovedCDCTarget(ctx, tenant, id, &claim)
}

func (s *TaskService) readApprovedCDCTarget(ctx context.Context, tenant, id uint, claim *client.CDCApplyClaim) (*client.ApprovedCDCTarget, error) {
	var result client.ApprovedCDCTarget
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var task models.TransferTask
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("tenant_id = ? AND id = ?", tenant, id).First(&task).Error; err != nil {
			return err
		}
		expected, err := cdcTargetBinding(&task)
		if err != nil {
			return err
		}
		var lease models.RuntimeLease
		if claim != nil {
			lease, err = readCDCApplyClaim(tx, &task, *claim)
			if err != nil {
				return err
			}
		}
		var row models.CDCTargetApproval
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("tenant_id = ? AND task_id = ?", tenant, id).Take(&row).Error; err != nil {
			return err
		}
		now, err := execution.DatabaseNow(tx)
		if err != nil {
			return err
		}
		expected.EngineVersion = row.EngineVersion
		if row.CDCTargetBinding != expected || row.EngineVersion <= 0 || row.ApproverID <= 0 || row.RevokedAt != nil || !row.ExpiresAt.After(now) {
			return commonapi.ErrForbidden
		}
		if claim != nil && (row.FirstStartedAt == nil || !lease.LeaseUntil.After(now)) {
			return commonapi.ErrForbidden
		}
		spec, err := planner.ParseDatabaseCDCTaskSpec(task.Config)
		if err != nil {
			return err
		}
		parent, err := spec.Target.ParentResourceLocator()
		if err != nil {
			return err
		}
		source, err := readCDCSourceBinding(tx, &task, spec)
		if err != nil {
			return err
		}
		result = client.ApprovedCDCTarget{Source: source, HasCapture: source.CaptureID != 0, TenantID: tenant, TaskID: id, DefinitionHash: expected.DefinitionHash, ApplyIdentity: expected.ApplyIdentity, EngineID: expected.EngineID, EngineVersion: row.EngineVersion, Namespace: parent.Path[0], Table: expected.TableName, Revision: row.Revision, ExpiresAt: row.ExpiresAt}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func readCDCApplyClaim(tx *gorm.DB, task *models.TransferTask, claim client.CDCApplyClaim) (models.RuntimeLease, error) {
	var lease models.RuntimeLease
	if task.DesiredState != models.TaskDesiredStateRunning || claim.ExecutionID == "" || claim.ClaimProof == "" {
		return lease, commonapi.ErrForbidden
	}
	var item execution.TaskExecution
	err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
		Where("execution_id = ? AND tenant_id = ? AND module = ? AND task_type = ? AND execution_boundary = ? AND source_task_id = ? AND status = ?",
			claim.ExecutionID, task.TenantID, execution.ModuleTransfer, execution.TaskTypeSync,
			execution.ExecutionBoundaryContinuous, strconv.FormatUint(uint64(task.ID), 10), execution.ExecutionStatusRunning).Take(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return lease, commonapi.ErrForbidden
	}
	if err != nil {
		return lease, err
	}
	err = tx.Clauses(clause.Locking{Strength: "SHARE"}).
		Where("task_id = ? AND execution_id = ? AND claim_proof_hash = ? AND owner_instance_id <> '' AND fencing_token > 0",
			task.ID, item.ExecutionID, repository.RuntimeClaimProofHash(claim.ClaimProof)).Take(&lease).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return lease, commonapi.ErrForbidden
	}
	return lease, err
}

func readCDCSourceBinding(tx *gorm.DB, task *models.TransferTask, spec planner.DatabaseCDCTaskSpec) (client.CDCCaptureSource, error) {
	var capture models.CaptureResource
	err := tx.Where("tenant_id = ? AND task_id = ?", task.TenantID, task.ID).Order("generation DESC").Take(&capture).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return client.CDCCaptureSource{}, err
	}
	source := client.CDCCaptureSource{Locator: spec.Source.Locator}
	if capture.ID != 0 {
		ref, err := spec.Source.EngineRef()
		if err != nil || capture.SourceEngineID != ref.ID || capture.SourceIdentity != spec.Source.Locator {
			return client.CDCCaptureSource{}, commonapi.ErrForbidden
		}
		source.CaptureID, source.Generation = capture.ID, capture.Generation
		source.Provider, source.Database, source.Fingerprint = string(capture.SourceType), capture.SourceDatabase, capture.SourceConnectionFingerprint
		if capture.Status == models.CaptureStatusRunning || capture.Status == models.CaptureStatusProvisioning || capture.Status == models.CaptureStatusFailed {
			source.Subject = client.CDCCaptureSubject{PrincipalID: capture.SourcePrincipalID, MembershipID: capture.SourceMembershipID, DefinitionHash: capture.SourceDefinitionHash}
		}
	}
	return source, nil
}

func (s *TaskService) ReadRunningCDCSource(ctx context.Context, tenant, id uint) (*client.CDCSourceBinding, error) {
	var result client.CDCSourceBinding
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var task models.TransferTask
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("tenant_id = ? AND id = ?", tenant, id).Take(&task).Error; err != nil {
			return err
		}
		spec, err := planner.ParseDatabaseCDCTaskSpec(task.Config)
		if err != nil {
			return commonapi.ErrForbidden
		}
		digest, err := task.DefinitionAuthorizationHash()
		if err != nil {
			return err
		}
		source, err := readCDCSourceBinding(tx, &task, spec)
		if err != nil {
			return err
		}
		if source.Subject.PrincipalID <= 0 || source.Subject.MembershipID <= 0 || source.Subject.DefinitionHash != digest {
			return commonapi.ErrForbidden
		}
		result = client.CDCSourceBinding{TenantID: tenant, TaskID: id, ApplyIdentity: task.ApplyIdentity, DefinitionHash: digest, Source: source}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}
