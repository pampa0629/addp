package capture

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/transfer/internal/models"
)

var errCDCSourceLeaseEnded = errors.New("CDC source receiver is no longer authorized")

func (s *Supervisor) usesSourceLease(resource *models.CaptureResource) bool {
	return resource.SourceType == models.CaptureSourcePostgreSQL && s.config.IssueSourceLease != nil
}

// An explicit start or resume may activate a new receiver. The monitor may
// extend an existing receiver, including after a Transfer process restart.
func (s *Supervisor) exchangeSourceLease(ctx context.Context, resource *models.CaptureResource, activate bool) (string, error) {
	binding, err := s.config.ReadSourceLeaseBinding(ctx, resource.TenantID, resource.TaskID)
	if err != nil {
		return "", err
	}
	if binding == nil {
		return "", fmt.Errorf("CDC source lease has no current binding")
	}
	source := binding.Source
	if binding.TaskID != resource.TaskID || binding.TenantID != resource.TenantID || source.CaptureID != resource.ID || source.Generation != resource.Generation ||
		source.Subject.PrincipalID != resource.SourcePrincipalID || source.Subject.MembershipID != resource.SourceMembershipID ||
		source.Subject.DefinitionHash != resource.SourceDefinitionHash || source.Fingerprint != resource.SourceConnectionFingerprint {
		return "", fmt.Errorf("CDC source lease binding changed")
	}
	digest, err := binding.Digest()
	if err != nil {
		return "", err
	}
	connect := s.connect.(*ConnectClient)
	endpoint := "/addp/cdc-source/" + digest
	action := "/challenge"
	if activate {
		action = "/activate"
	}
	var challenge struct {
		Challenge string `json:"challenge"`
	}
	if err := connect.do(ctx, http.MethodPost, endpoint+action, nil, &challenge, http.StatusOK); err != nil {
		var response *connectResponseError
		if !activate && (errors.Is(err, ErrConnectorNotFound) ||
			(errors.As(err, &response) && response.status == http.StatusConflict)) {
			return "", fmt.Errorf("%w: %v", errCDCSourceLeaseEnded, err)
		}
		return "", err
	}
	result, err := s.config.IssueSourceLease(ctx, resource.TenantID, resource.TaskID, client.CDCSourceLeaseRequest{
		Challenge: challenge.Challenge, ApplyIdentity: binding.ApplyIdentity, DefinitionHash: binding.DefinitionHash,
		CaptureID: resource.ID, Generation: resource.Generation,
		PrincipalID: source.Subject.PrincipalID, MembershipID: source.Subject.MembershipID,
	})
	if err != nil {
		status, _ := client.SystemAPIStatusCode(err)
		if status == http.StatusForbidden {
			deniedAt := time.Now().UTC()
			if closeErr := connect.do(ctx, http.MethodDelete, endpoint, nil, nil, http.StatusNoContent); closeErr != nil {
				return "", fmt.Errorf("%w: close receiver: %v", errCDCSourceLeaseEnded, closeErr)
			}
			s.logger.Info("CDC source close acknowledged after authorization denial",
				"tenant_id", resource.TenantID, "task_id", resource.TaskID, "generation", resource.Generation,
				"denied_at", deniedAt)
			return "", errCDCSourceLeaseEnded
		}
		return "", err
	}
	if result == nil || result.Assertion == "" {
		return "", fmt.Errorf("CDC source lease has no signed decision")
	}
	if err := connect.do(ctx, http.MethodPost, endpoint+"/assertion", result, nil, http.StatusNoContent); err != nil {
		return "", err
	}
	return digest, nil
}

func configureSourceSocket(config map[string]string, digest string) {
	config["driver.socketFactory"] = "io.addp.cdc.PostgresSourceSocketFactory"
	config["driver.socketFactoryArg"] = digest
}

func (s *Supervisor) resumeGuardedPostgres(ctx context.Context, resource *models.CaptureResource, status *ConnectorStatus) error {
	plan, err := s.resolveAndProbeSource(ctx, resource)
	if err != nil {
		return err
	}
	if err := s.checkControlGeneration(ctx, resource); err != nil {
		return err
	}
	digest, err := s.exchangeSourceLease(ctx, resource, true)
	if err != nil {
		return err
	}
	var current map[string]string
	connect := s.connect.(*ConnectClient)
	if err := connect.do(ctx, http.MethodGet, "/connectors/"+url.PathEscape(resource.ConnectorName)+"/config", nil, &current, http.StatusOK); err != nil {
		return err
	}
	if current["driver.socketFactoryArg"] != digest || !connectorHealthy(status) {
		configureSourceSocket(current, digest)
		if err := connect.PutConfig(ctx, resource.ConnectorName, current); err != nil {
			return err
		}
		if status.ConnectorState == "PAUSED" || status.ConnectorState == "STOPPED" {
			if err := connect.Resume(ctx, resource.ConnectorName); err != nil {
				return err
			}
		} else if status.ConnectorState == "FAILED" || containsState(status.TaskStates, "FAILED") {
			if err := connect.restartFailed(ctx, resource.ConnectorName); err != nil {
				return err
			}
		}
		status, err = s.waitRunning(ctx, resource.ConnectorName, false)
		if err != nil {
			return err
		}
	}
	currentResource, err := s.currentControlGeneration(ctx, resource)
	if err != nil {
		return err
	}
	// The apply Worker can claim immediately after Resume returns.
	return s.publishRunning(ctx, currentResource, status, plan)
}
