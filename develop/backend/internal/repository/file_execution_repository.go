package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"time"

	commonapi "github.com/addp/common/api"
	commonclient "github.com/addp/common/client"
	"github.com/addp/common/events"
	commonexecution "github.com/addp/common/execution"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/develop/backend/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type FileExecutionRepository struct{ db *gorm.DB }

func NewFileExecutionRepository(db *gorm.DB) *FileExecutionRepository {
	return &FileExecutionRepository{db}
}

// CreatePending freezes the actual stored JSON in the same Owner transaction.
// The caller has already resolved DAG source coverage and verified User origin.
// No System/Meta/network operation takes place while this transaction is open.
func (r *FileExecutionRepository) CreatePending(ctx context.Context, item *commonexecution.TaskExecution, sources []commonexecution.DevelopFileSourceIntent, targets []commonexecution.DevelopFileTargetIntent) (*commonclient.DevelopFileExecutionFacts, error) {
	return r.CreateBoundPending(ctx, item, sources, targets, nil)
}

func (r *FileExecutionRepository) CreateBoundPending(ctx context.Context, item *commonexecution.TaskExecution, sources []commonexecution.DevelopFileSourceIntent, targets []commonexecution.DevelopFileTargetIntent, release *models.TaskRelease) (*commonclient.DevelopFileExecutionFacts, error) {
	if item == nil || item.Module != commonexecution.ModuleDevelop || (item.Source != commonexecution.ModuleDevelop && item.Source != commonexecution.ModuleOrchestrator) ||
		item.TaskType != commonexecution.TaskTypeWorkflow || (item.TriggerType != commonexecution.TriggerTypeManual && (item.Source != commonexecution.ModuleOrchestrator || item.TriggerType != commonexecution.TriggerTypeScheduled)) || item.MaxAttempts != 1 ||
		item.ExecutionBoundary != commonexecution.ExecutionBoundaryBounded || item.RetryOfExecutionID != nil ||
		item.ExecutionAuthorizationID != nil || item.AuthorizationExpiresAt != nil || item.ActorPrincipalID == nil || item.ActorTenantMembershipID == nil || item.IssuedAuthorizationVersion == nil ||
		item.TriggeredBy == nil || int64(*item.TriggeredBy) != *item.ActorPrincipalID {
		return nil, errors.New("invalid private file pending origin")
	}
	var result *commonclient.DevelopFileExecutionFacts
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if item.ExecutionConfig["production_step"] != nil {
			if err := consumeParentStep(tx, item); err != nil {
				return err
			}
		}
		if err := requireOnline(tx, release); err != nil {
			return err
		}
		if err := commonexecution.CreatePending(ctx, tx, item); err != nil {
			return err
		}
		raw, err := fileExecutionRawConfig(ctx, tx, item.ExecutionID, uint(item.TenantID))
		if err != nil {
			return err
		}
		var fields map[string]json.RawMessage
		var timeout int
		if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(fields["timeout"], &timeout) != nil {
			return errors.New("file execution requires frozen integer timeout")
		}
		var parent *commonexecution.DevelopFileParent
		if item.Source == commonexecution.ModuleOrchestrator {
			if item.ParentExecutionID == nil || len(targets) != 0 {
				return errors.New("invalid private file parent")
			}
			var authoritative commonexecution.TaskExecution
			if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("execution_id=? AND tenant_id=? AND module='orchestrator' AND task_type='orchestration' AND status='running' AND trigger_type=? AND actor_principal_id=? AND actor_tenant_membership_id=? AND issued_authorization_version=? AND triggered_by=actor_principal_id", *item.ParentExecutionID, item.TenantID, item.TriggerType, *item.ActorPrincipalID, *item.ActorTenantMembershipID, *item.IssuedAuthorizationVersion).Take(&authoritative).Error; err != nil {
				return err
			}
			now, err := commonexecution.DatabaseNow(tx)
			if err != nil {
				return err
			}
			if authoritative.LeaseExpiresAt == nil || !authoritative.LeaseExpiresAt.After(now) {
				return gorm.ErrRecordNotFound
			}
			if authoritative.LeaseToken == nil {
				return errors.New("parent lease unavailable")
			}
			parent, err = commonexecution.NewDevelopFileParent(authoritative.ExecutionID, authoritative.Attempt, *authoritative.LeaseToken)
			if err != nil {
				return err
			}
		} else if item.ParentExecutionID != nil {
			return errors.New("unexpected private file parent")
		}
		intent, err := commonexecution.NewDevelopFileIntent(raw, item.Attempt+1, timeout, sources, targets, parent)
		if err != nil {
			return err
		}
		result = &commonclient.DevelopFileExecutionFacts{SchemaVersion: commonclient.DevelopFileExecutionSchema,
			ExecutionID: item.ExecutionID, TenantID: strconv.Itoa(item.TenantID), ConfigJSON: bytes.Clone(raw), Intent: *intent,
			Actor: commonclient.DevelopFileExecutionActor{PrincipalID: strconv.FormatInt(*item.ActorPrincipalID, 10),
				TenantMembershipID: strconv.FormatInt(*item.ActorTenantMembershipID, 10), AuthorizationVersion: strconv.FormatInt(*item.IssuedAuthorizationVersion, 10)},
			AdmissionState: "pending"}
		if err := result.Validate(); err != nil {
			return err
		}
		encoded, err := json.Marshal(intent)
		if err != nil {
			return err
		}
		row := models.FileExecution{ExecutionID: item.ExecutionID, TenantID: uint(item.TenantID), ActorPrincipalID: *item.ActorPrincipalID,
			ActorMembershipID: *item.ActorTenantMembershipID, AuthorizationVersion: *item.IssuedAuthorizationVersion,
			ConfigJSON: raw, IntentJSON: encoded, AdmissionState: "pending", Version: 1}
		return tx.Create(&row).Error
	})
	if err != nil {
		return nil, err
	}
	return result.Clone(), nil
}

func fileExecutionRawConfig(ctx context.Context, db *gorm.DB, executionID string, tenant uint) (json.RawMessage, error) {
	var raw []byte
	err := db.WithContext(ctx).Model(&commonexecution.TaskExecution{}).Select("execution_config").
		Where("execution_id = ? AND tenant_id = ? AND module = ? AND task_type = ? AND source IN ?",
			executionID, tenant, commonexecution.ModuleDevelop, commonexecution.TaskTypeWorkflow, []string{commonexecution.ModuleDevelop, commonexecution.ModuleOrchestrator}).
		Row().Scan(&raw)
	return json.RawMessage(raw), err
}

func privateFileFacts(row *models.FileExecution) (*commonclient.DevelopFileExecutionFacts, error) {
	value, _, err := privateFileFactsAndPublication(row)
	return value, err
}

func privateFileFactsAndPublication(row *models.FileExecution) (*commonclient.DevelopFileExecutionFacts, privatePublications, error) {
	var publications privatePublications
	value := &commonclient.DevelopFileExecutionFacts{SchemaVersion: commonclient.DevelopFileExecutionSchema,
		ExecutionID: row.ExecutionID, TenantID: strconv.FormatUint(uint64(row.TenantID), 10), ConfigJSON: bytes.Clone(row.ConfigJSON),
		AdmissionState: row.AdmissionState, Actor: commonclient.DevelopFileExecutionActor{
			PrincipalID: strconv.FormatInt(row.ActorPrincipalID, 10), TenantMembershipID: strconv.FormatInt(row.ActorMembershipID, 10),
			AuthorizationVersion: strconv.FormatInt(row.AuthorizationVersion, 10)}}
	if err := json.Unmarshal(row.IntentJSON, &value.Intent); err != nil {
		return nil, nil, err
	}
	if len(row.IssuedAuthorizationJSON) != 0 {
		var issued commonclient.IssuedDevelopFileAuthorization
		if err := json.Unmarshal(row.IssuedAuthorizationJSON, &issued); err != nil {
			return nil, nil, err
		}
		value.AuthorizationID = issued.Authorization.ID
		value.BoundScope, value.ScopeDigest = issued.Scope.Clone(), issued.ScopeDigest
	}
	if len(row.PublicationJSON) != 0 {
		records, err := privateFilePublications(row)
		if err != nil {
			return nil, nil, err
		}
		publications = records
		for _, record := range records {
			value.Publications = append(value.Publications, record.Facts)
		}
	}
	return value, publications, value.Validate()
}

func (r *FileExecutionRepository) Read(ctx context.Context, tenant uint, executionID string) (*commonclient.DevelopFileExecutionFacts, error) {
	var row models.FileExecution
	if err := r.db.WithContext(ctx).Where("execution_id = ? AND tenant_id = ?", executionID, tenant).First(&row).Error; err != nil {
		return nil, err
	}
	return privateFileFacts(&row)
}

// RejectUnissued closes only a known rejected issuance. The caller must not
// use an HTTP timeout, lost reply or dependency outage as a rejection proof.
func (r *FileExecutionRepository) RejectUnissued(ctx context.Context, tenant uint, executionID string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row models.FileExecution
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("execution_id = ? AND tenant_id = ?", executionID, tenant).First(&row).Error; err != nil {
			return err
		}
		if row.AdmissionState != "pending" || len(row.IssuedAuthorizationJSON) != 0 {
			return commonapi.ErrConflict
		}
		var item commonexecution.TaskExecution
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(
			"execution_id = ? AND tenant_id = ? AND module = ? AND source IN ? AND task_type = ? AND status = ? AND attempt = 0 AND execution_authorization_id IS NULL AND authorization_expires_at IS NULL AND lease_token IS NULL AND started_at IS NULL",
			executionID, tenant, commonexecution.ModuleDevelop, []string{commonexecution.ModuleDevelop, commonexecution.ModuleOrchestrator}, commonexecution.TaskTypeWorkflow, commonexecution.ExecutionStatusPending).First(&item).Error; err != nil {
			return err
		}
		if err := commonexecution.RejectUnstarted(ctx, tx, commonexecution.PendingIdentity{ExecutionID: executionID,
			TenantID: int(tenant), Module: commonexecution.ModuleDevelop, TaskType: commonexecution.TaskTypeWorkflow, Source: item.Source},
			map[string]interface{}{"error_details": commonmodels.JSONMap{"code": "develop.workflow.file_authorization_rejected"}}); err != nil {
			return err
		}
		return tx.Model(&row).Updates(map[string]any{"admission_state": "rejected", "version": row.Version + 1}).Error
	})
}

func (r *FileExecutionRepository) BindAuthorization(ctx context.Context, tenant uint, executionID string, issued commonclient.IssuedDevelopFileAuthorization) error {
	issued = *issued.Clone()
	if err := issued.Validate(); err != nil {
		return err
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row models.FileExecution
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("execution_id = ? AND tenant_id = ?", executionID, tenant).First(&row).Error; err != nil {
			return err
		}
		facts, err := privateFileFacts(&row)
		if err != nil {
			return err
		}
		if row.AdmissionState != "pending" || len(row.IssuedAuthorizationJSON) != 0 || issued.Authorization.ExecutionID != executionID || issued.Authorization.TenantID != facts.TenantID ||
			issued.Authorization.ActorPrincipalID != facts.Actor.PrincipalID || issued.Authorization.TenantMembershipID != facts.Actor.TenantMembershipID ||
			issued.Authorization.IssuedAuthorizationVersion != facts.Actor.AuthorizationVersion || issued.Scope.ValidateAgainstIntent(facts.Intent) != nil {
			return commonapi.ErrConflict
		}
		encoded, err := json.Marshal(issued)
		if err != nil {
			return err
		}
		authorizationID, _ := strconv.ParseInt(issued.Authorization.ID, 10, 64)
		// Normalize only SQL clock columns; original receipt JSON is unchanged.
		changed := tx.Model(&commonexecution.TaskExecution{}).Where(
			"execution_id = ? AND tenant_id = ? AND module = ? AND source IN ? AND task_type = ? AND status = ? AND attempt = 0 AND execution_authorization_id IS NULL AND lease_token IS NULL AND started_at IS NULL",
			executionID, tenant, commonexecution.ModuleDevelop, []string{commonexecution.ModuleDevelop, commonexecution.ModuleOrchestrator}, commonexecution.TaskTypeWorkflow, commonexecution.ExecutionStatusPending).
			Where("actor_principal_id = ? AND actor_tenant_membership_id = ? AND issued_authorization_version = ?", row.ActorPrincipalID, row.ActorMembershipID, row.AuthorizationVersion).
			Updates(map[string]any{"execution_authorization_id": authorizationID, "authorization_expires_at": issued.Authorization.ExpiresAt.UTC()})
		if changed.Error != nil {
			return changed.Error
		}
		if changed.RowsAffected != 1 {
			return commonapi.ErrConflict
		}
		raw, err := fileExecutionRawConfig(ctx, tx, executionID, tenant)
		if err != nil {
			return err
		}
		current, err := commonexecution.NewDevelopFileIntent(raw, facts.Intent.ExpectedAttempt, facts.Intent.TimeoutSeconds, facts.Intent.Sources, facts.Intent.Targets, facts.Intent.Parent)
		if err != nil || !reflect.DeepEqual(current, &facts.Intent) {
			return commonapi.ErrConflict
		}
		return tx.Model(&row).Updates(map[string]any{"issued_authorization_json": encoded, "version": row.Version + 1}).Error
	})
}

func (r *FileExecutionRepository) ApplyAdmission(ctx context.Context, tenant uint, executionID string, observation commonclient.DevelopFileAdmissionObservation) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row models.FileExecution
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("execution_id = ? AND tenant_id = ?", executionID, tenant).First(&row).Error; err != nil {
			return err
		}
		facts, err := privateFileFacts(&row)
		if err != nil {
			return err
		}
		if facts.AuthorizationID == "" || observation.AuthorizationID != facts.AuthorizationID || observation.ExecutionID != executionID ||
			observation.ExpectedAttempt != facts.Intent.ExpectedAttempt || observation.ScopeDigest != facts.ScopeDigest || (row.AdmissionState != "pending" && row.AdmissionState != "ready") ||
			!observation.ExpiresAt.After(time.Now()) || observation.ObservedAt.After(time.Now()) {
			return commonapi.ErrConflict
		}
		var item commonexecution.TaskExecution
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(
			"execution_id = ? AND tenant_id = ? AND module = ? AND source IN ? AND task_type = ? AND status = ? AND attempt = 0 AND lease_token IS NULL AND started_at IS NULL",
			executionID, tenant, commonexecution.ModuleDevelop, []string{commonexecution.ModuleDevelop, commonexecution.ModuleOrchestrator}, commonexecution.TaskTypeWorkflow, commonexecution.ExecutionStatusPending).First(&item).Error; err != nil {
			return err
		}
		if item.ExecutionAuthorizationID == nil || strconv.FormatInt(*item.ExecutionAuthorizationID, 10) != facts.AuthorizationID ||
			item.AuthorizationExpiresAt == nil || !item.AuthorizationExpiresAt.After(time.Now()) || observation.ExpiresAt.After(*item.AuthorizationExpiresAt) {
			return commonapi.ErrConflict
		}
		raw, err := fileExecutionRawConfig(ctx, tx, executionID, tenant)
		if err != nil {
			return err
		}
		current, err := commonexecution.NewDevelopFileIntent(raw, facts.Intent.ExpectedAttempt, facts.Intent.TimeoutSeconds, facts.Intent.Sources, facts.Intent.Targets, facts.Intent.Parent)
		if err != nil || !reflect.DeepEqual(current, &facts.Intent) {
			return commonapi.ErrConflict
		}
		if !observation.ValidApprovals(len(facts.Intent.Targets)) {
			return commonapi.ErrConflict
		}
		if len(row.AdmissionJSON) != 0 {
			var previous commonclient.DevelopFileAdmissionObservation
			if err := json.Unmarshal(row.AdmissionJSON, &previous); err != nil {
				return err
			}
			if observation.ObservedAt.Before(previous.ObservedAt) {
				return commonapi.ErrConflict
			}
		}
		state := observation.State
		switch state {
		case "awaiting_approval":
			// This observation is visible to the original actor, but the row
			// remains in the original non-claimable pending state.
			state = "pending"
		case "ready", "rejected":
		default:
			return commonapi.ErrConflict
		}
		encoded, err := json.Marshal(observation)
		if err != nil {
			return err
		}
		if state == "rejected" {
			if err := commonexecution.RejectUnstarted(ctx, tx, commonexecution.PendingIdentity{ExecutionID: executionID,
				TenantID: int(tenant), Module: commonexecution.ModuleDevelop, TaskType: commonexecution.TaskTypeWorkflow, Source: item.Source},
				map[string]interface{}{"error_details": commonmodels.JSONMap{"code": "develop.workflow.file_admission_rejected"}}); err != nil {
				return err
			}
		}
		return tx.Model(&row).Updates(map[string]any{"admission_state": state, "admission_json": encoded,
			"admission_expires_at": observation.ExpiresAt.UTC(), "version": row.Version + 1}).Error
	})
}

// PendingApproval reads the latest current observation alongside the still
// pending public execution. The caller already checked current user access.
func (r *FileExecutionRepository) PendingApproval(ctx context.Context, execution *commonexecution.TaskExecution) (*models.FileApprovalPending, error) {
	if execution.Status != commonexecution.ExecutionStatusPending || execution.TaskType != commonexecution.TaskTypeWorkflow ||
		execution.ExecutionAuthorizationID == nil || execution.ActorPrincipalID == nil ||
		execution.ActorTenantMembershipID == nil || execution.IssuedAuthorizationVersion == nil {
		return nil, nil
	}
	db := r.db.WithContext(ctx)
	clock := fileAdmissionClock(db)
	unstarted := db.Model(&commonexecution.TaskExecution{}).Select("1").Where(
		"execution_id = ? AND tenant_id = ? AND module = ? AND status = ? AND attempt = 0 AND started_at IS NULL AND lease_token IS NULL AND authorization_expires_at > "+clock,
		execution.ExecutionID, execution.TenantID, commonexecution.ModuleDevelop, commonexecution.ExecutionStatusPending)
	var row models.FileExecution
	err := db.Where("execution_id = ? AND tenant_id = ? AND actor_principal_id = ? AND actor_membership_id = ? AND authorization_version = ? "+
		"AND admission_state = 'pending' AND admission_expires_at > "+clock,
		execution.ExecutionID, execution.TenantID, *execution.ActorPrincipalID, *execution.ActorTenantMembershipID, *execution.IssuedAuthorizationVersion).
		Where("EXISTS (?)", unstarted).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	facts, err := privateFileFacts(&row)
	if err != nil {
		return nil, err
	}
	var observation commonclient.DevelopFileAdmissionObservation
	if err := json.Unmarshal(row.AdmissionJSON, &observation); err != nil {
		return nil, err
	}
	if observation.State != "awaiting_approval" || observation.AuthorizationID != facts.AuthorizationID ||
		observation.ExecutionID != facts.ExecutionID || observation.ExpectedAttempt != facts.Intent.ExpectedAttempt ||
		observation.ScopeDigest != facts.ScopeDigest || !observation.ValidApprovals(len(facts.Intent.Targets)) {
		return nil, nil
	}
	pending := &models.FileApprovalPending{
		ApprovedCount:    *observation.ApprovedCount,
		ApprovalDeadline: observation.ApprovalDeadline,
		PendingTargets:   make([]models.FileApprovalPendingTarget, 0, len(observation.PendingTargetIndices)),
	}
	for _, index := range observation.PendingTargetIndices {
		pending.PendingTargets = append(pending.PendingTargets, models.FileApprovalPendingTarget{
			TargetIndex: index, NodeID: facts.Intent.Targets[index].NodeID,
		})
	}
	return pending, nil
}

// PendingAdmissions contains only original, bound, still-unstarted executions.
// An observation is not content access and cannot create a new execution or EA.
type PendingFileAdmission struct {
	Facts  *commonclient.DevelopFileExecutionFacts
	Issued commonclient.IssuedDevelopFileAuthorization
}

func fileAdmissionClock(db *gorm.DB) string {
	if db.Dialector.Name() == "mysql" {
		return "CURRENT_TIMESTAMP(6)"
	}
	return "CURRENT_TIMESTAMP"
}

// RejectExpiredFileSaves runs independently of System availability. A missing
// or stale observation alone is never evidence that the execution authorization expired.
func (r *FileExecutionRepository) RejectExpiredFileSaves(ctx context.Context, limit int) error {
	db := r.db.WithContext(ctx)
	expired := func(tx *gorm.DB) *gorm.DB {
		return tx.Model(&commonexecution.TaskExecution{}).
			Where("module = ? AND source = ? AND task_type = ? AND trigger_type = ? AND parent_execution_id IS NULL",
				commonexecution.ModuleDevelop, commonexecution.ModuleDevelop, commonexecution.TaskTypeWorkflow, commonexecution.TriggerTypeManual).
			Where("status = ? AND attempt = 0 AND progress = 0 AND started_at IS NULL AND completed_at IS NULL AND lease_token IS NULL AND lease_owner IS NULL AND lease_expires_at IS NULL", commonexecution.ExecutionStatusPending).
			Where("execution_authorization_id IS NOT NULL AND authorization_expires_at <= " + fileAdmissionClock(tx))
	}
	hasTarget := "JSON_EXTRACT(intent_json, '$.targets[0]') IS NOT NULL"
	if db.Dialector.Name() == "postgres" {
		hasTarget = "intent_json->'targets'->0 IS NOT NULL"
	}
	var rows []models.FileExecution
	if err := db.Select("execution_id", "tenant_id", "version", "issued_authorization_json").
		Where("execution_id IN (?)", expired(db).Select("execution_id")).
		Where("admission_state IN ? AND issued_authorization_json IS NOT NULL", []string{"pending", "ready"}).
		Where(hasTarget).
		Where("runtime_execution_id IS NULL AND runtime_manifest_json IS NULL AND source_read_proofs_json IS NULL AND publication_json IS NULL").
		Where("COALESCE(input_owner_instance_id, '') = '' AND COALESCE(input_directory, '') = ''").
		Order("updated_at, execution_id").Limit(limit).Find(&rows).Error; err != nil {
		return err
	}
	var failures []error
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		var issued commonclient.IssuedDevelopFileAuthorization
		if err := json.Unmarshal(row.IssuedAuthorizationJSON, &issued); err != nil {
			failures = append(failures, err)
			continue
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			// Lock in the same order as ApplyAdmission. The version fences
			// concurrent observations and a second supervisor's recovery.
			var original models.FileExecution
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("execution_id").
				Where("execution_id = ? AND tenant_id = ? AND version = ?", row.ExecutionID, row.TenantID, row.Version).Take(&original).Error; err != nil {
				return err
			}
			var item commonexecution.TaskExecution
			if err := expired(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Select("execution_id").
				Where("execution_id = ? AND tenant_id = ? AND execution_authorization_id = ? AND authorization_expires_at = ?",
					row.ExecutionID, row.TenantID, issued.Authorization.ID, issued.Authorization.ExpiresAt.UTC()).Take(&item).Error; err != nil {
				return err
			}
			identity := commonexecution.PendingIdentity{ExecutionID: row.ExecutionID, TenantID: int(row.TenantID),
				Module: commonexecution.ModuleDevelop, Source: commonexecution.ModuleDevelop, TaskType: commonexecution.TaskTypeWorkflow}
			if err := commonexecution.RejectUnstarted(ctx, tx, identity, map[string]interface{}{
				"error_details": commonmodels.JSONMap{
					"code":       "develop.workflow.file_authorization_expired",
					"diagnostic": commonexecution.NewFailureDiagnostic("authorization", "authorization_invalid"),
				},
			}); err != nil {
				return err
			}
			return tx.Model(&row).Updates(map[string]any{"admission_state": "rejected", "version": row.Version + 1}).Error
		})
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (r *FileExecutionRepository) PendingAdmissions(ctx context.Context, limit int, target *events.DevelopFileAdmissionHint) ([]PendingFileAdmission, error) {
	var rows []models.FileExecution
	clock := fileAdmissionClock(r.db)
	query := r.db.WithContext(ctx).Model(&models.FileExecution{})
	if target != nil {
		query = query.Where("file_executions.tenant_id = ? AND file_executions.execution_id = ?", target.TenantID, target.ExecutionID.String())
	}
	err := query.Joins("JOIN common.task_executions AS original ON original.execution_id = file_executions.execution_id AND original.tenant_id = file_executions.tenant_id").
		Where("original.module = ? AND original.source IN ? AND original.task_type = ? AND original.status = ? AND original.attempt = 0 AND original.lease_token IS NULL AND original.started_at IS NULL", commonexecution.ModuleDevelop, []string{commonexecution.ModuleDevelop, commonexecution.ModuleOrchestrator}, commonexecution.TaskTypeWorkflow, commonexecution.ExecutionStatusPending).
		Where("original.execution_authorization_id IS NOT NULL AND original.authorization_expires_at > "+clock+" AND file_executions.issued_authorization_json IS NOT NULL").
		Where("file_executions.admission_state = ? OR (file_executions.admission_state = ? AND file_executions.admission_expires_at <= "+clock+")", "pending", "ready").
		Order("file_executions.updated_at ASC, file_executions.execution_id ASC").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	candidates := make([]PendingFileAdmission, 0, len(rows))
	for i := range rows {
		facts, err := privateFileFacts(&rows[i])
		if err != nil {
			return nil, err
		}
		var issued commonclient.IssuedDevelopFileAuthorization
		if err := json.Unmarshal(rows[i].IssuedAuthorizationJSON, &issued); err != nil {
			return nil, err
		}
		candidates = append(candidates, PendingFileAdmission{Facts: facts, Issued: issued})
	}
	return candidates, nil
}

func consumeParentStep(tx *gorm.DB, item *commonexecution.TaskExecution) error {
	var parent commonexecution.TaskExecution
	if item.ParentExecutionID == nil {
		return ErrReleaseConflict
	}
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id=? AND execution_id=?", item.TenantID, *item.ParentExecutionID).Take(&parent).Error; err != nil {
		return err
	}
	id, err := commonexecution.ParseSourceTaskIDUint(item.SourceTaskID)
	if err != nil || parent.CurrentStep == nil || item.ExecutionConfig["production_step"] != *parent.CurrentStep {
		return ErrReleaseConflict
	}
	pin, batch, err := commonexecution.ConsumeProductionStep(tx, &parent, item.Module, item.TaskType, id, item.TriggerType)
	if err != nil || pin == nil {
		return ErrReleaseConflict
	}
	var origin struct {
		Inputs struct {
			Origin struct {
				Digest string `json:"plan_hash"`
				Number int64  `json:"release_number"`
			} `json:"task_origin"`
		} `json:"inputs"`
	}
	data, err := json.Marshal(item.ExecutionConfig)
	if err != nil || json.Unmarshal(data, &origin) != nil || origin.Inputs.Origin.Digest != pin.Digest || origin.Inputs.Origin.Number != pin.Number {
		return ErrReleaseConflict
	}
	if batch != nil {
		item.ExecutionConfig["business_batch"] = batch
	}
	return commonexecution.CopyActorOrigin(item, &parent)
}

func (r *DevTaskRepository) EnqueueProductionChild(ctx context.Context, item *commonexecution.TaskExecution, insert func(*commonexecution.TaskExecutionRepository) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := consumeParentStep(tx, item); err != nil {
			return err
		}
		return insert(commonexecution.NewTaskExecutionRepository(tx))
	})
}
