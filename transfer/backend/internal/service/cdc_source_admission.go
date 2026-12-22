package service

import (
	"context"
	"net/http"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	"github.com/addp/common/execution"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/repository"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *TaskService) SetCDCSourceAuthorizer(authorize func(context.Context, uint, uint, client.CDCCaptureSourceRequest) (*client.CDCCaptureSourceConnection, error)) {
	s.cdcSourceAuthorize = authorize
}

// AuthorizeBusinessRecovery rechecks the original source subject. A paused
// consumer still captures changes, but a stopped task must never be restarted.
func (s *TaskService) AuthorizeBusinessRecovery(ctx context.Context, resource *models.CaptureResource) (repository.CDCSourceAdmission, error) {
	var task models.TransferTask
	if err := s.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", resource.TenantID, resource.TaskID).Take(&task).Error; err != nil {
		return repository.CDCSourceAdmission{}, err
	}
	if task.DesiredState != models.TaskDesiredStateRunning && task.DesiredState != models.TaskDesiredStatePaused {
		return repository.CDCSourceAdmission{}, commonapi.ErrForbidden
	}
	return s.authorizeCDCSource(ctx, &task, resource)
}

func (s *TaskService) authorizeCDCSource(ctx context.Context, task *models.TransferTask, capture *models.CaptureResource) (repository.CDCSourceAdmission, error) {
	admission := repository.CDCSourceAdmission{}
	if s.cdcSourceAuthorize == nil {
		return admission, ErrTaskAuthorizationUnavailable
	}
	digest, err := task.DefinitionAuthorizationHash()
	if err != nil {
		return admission, err
	}
	request := client.CDCCaptureSourceRequest{ApplyIdentity: task.ApplyIdentity, DefinitionHash: digest}
	var expected client.CDCCaptureSubject
	if capture != nil {
		request.CaptureID, request.Generation = capture.ID, capture.Generation
		expected = client.CDCCaptureSubject{PrincipalID: capture.SourcePrincipalID, MembershipID: capture.SourceMembershipID, DefinitionHash: capture.SourceDefinitionHash}
		if capture.ID == 0 || capture.Generation == 0 || expected.PrincipalID <= 0 || expected.MembershipID <= 0 || expected.DefinitionHash != digest {
			return admission, commonapi.ErrForbidden
		}
	} else {
		request.UserCredential, _ = ctx.Value(taskAuthorizationTokenKey{}).(string)
		if request.UserCredential == "" {
			return admission, commonapi.ErrForbidden
		}
	}
	connection, err := s.requestCDCSourceAuthorization(ctx, task.TenantID, task.ID, request)
	if err != nil {
		return admission, err
	}
	if capture != nil {
		if connection.Subject != expected || connection.EngineID != capture.SourceEngineID || connection.Provider != string(capture.SourceType) {
			return admission, commonapi.ErrForbidden
		}
	} else if start, ok := repository.CDCStartAdmissionFromContext(ctx); !ok || start.StarterID != connection.Subject.PrincipalID {
		return admission, commonapi.ErrForbidden
	}
	return repository.CDCSourceAdmission{Connection: connection, CaptureID: request.CaptureID, Generation: request.Generation}, nil
}

func (s *TaskService) requestCDCSourceAuthorization(ctx context.Context, tenant, task uint, request client.CDCCaptureSourceRequest) (*client.CDCCaptureSourceConnection, error) {
	connection, err := s.cdcSourceAuthorize(ctx, tenant, task, request)
	if err != nil {
		if status, ok := client.SystemAPIStatusCode(err); ok && (status == http.StatusForbidden || status == http.StatusUnauthorized) {
			return nil, commonapi.ErrForbidden
		}
		return nil, ErrTaskAuthorizationUnavailable
	}
	if connection == nil || connection.Subject.DefinitionHash != request.DefinitionHash ||
		connection.Subject.PrincipalID <= 0 || connection.Subject.MembershipID <= 0 {
		return nil, commonapi.ErrForbidden
	}
	return connection, nil
}

// ReauthorizeCDCSource explicitly replaces the original capture subject for a
// paused task. The owner proof is compared again under the task lock.
func (s *TaskService) ReauthorizeCDCSource(ctx context.Context, tenant, id uint) error {
	token, _ := ctx.Value(taskAuthorizationTokenKey{}).(string)
	if token == "" {
		return commonapi.ErrForbidden
	}
	if s.cdcSourceAuthorize == nil || s.captureControl == nil {
		return ErrTaskAuthorizationUnavailable
	}
	task, err := s.GetTask(ctx, id, tenant)
	if err != nil {
		return err
	}
	if task.DesiredState != models.TaskDesiredStatePaused {
		return commonapi.ErrForbidden
	}
	resource, err := s.captureControl.Get(ctx, id, tenant)
	if err != nil {
		return commonapi.ErrForbidden
	}
	if resource.Status == models.CaptureStatusCleaning || resource.Status == models.CaptureStatusCleanupFailed || resource.Status == models.CaptureStatusStopped {
		return repository.ErrCaptureTerminal
	}
	digest, err := task.DefinitionAuthorizationHash()
	if err != nil {
		return err
	}
	req := client.CDCCaptureSourceRequest{ApplyIdentity: task.ApplyIdentity, DefinitionHash: digest, CaptureID: resource.ID, Generation: resource.Generation, UserCredential: token}
	receipt, err := s.requestCDCSourceAuthorization(ctx, tenant, id, req)
	if err != nil {
		return err
	}
	if receipt.EngineID != resource.SourceEngineID || receipt.Provider != string(resource.SourceType) {
		return commonapi.ErrForbidden
	}

	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current models.TransferTask
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", tenant, id).Take(&current).Error; err != nil {
			return err
		}
		currentDigest, err := current.DefinitionAuthorizationHash()
		if err != nil {
			return err
		}
		if current.ApplyIdentity != task.ApplyIdentity || currentDigest != digest || current.DesiredState != models.TaskDesiredStatePaused {
			return commonapi.ErrForbidden
		}
		now, err := execution.DatabaseNow(tx)
		if err != nil {
			return err
		}
		if receipt.ExpiresAt != nil && !receipt.ExpiresAt.After(now) {
			return commonapi.ErrForbidden
		}
		result := tx.Model(&models.CaptureResource{}).
			Where("id = ? AND tenant_id = ? AND task_id = ? AND generation = ? AND status IN ?",
				resource.ID, tenant, id, resource.Generation, []models.CaptureStatus{models.CaptureStatusRunning, models.CaptureStatusFailed, models.CaptureStatusProvisioning}).
			Where("source_principal_id = ? AND source_membership_id = ? AND source_definition_hash = ?", resource.SourcePrincipalID, resource.SourceMembershipID, resource.SourceDefinitionHash).
			Updates(map[string]interface{}{
				"source_principal_id": receipt.Subject.PrincipalID, "source_membership_id": receipt.Subject.MembershipID, "source_definition_hash": digest,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return commonapi.ErrForbidden
		}
		return nil
	})
}
