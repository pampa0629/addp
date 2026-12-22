package capture

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/repository"
)

// The single monitoring loop owns recovery. Pausing consumption leaves capture
// active. Never resume an execution, recreate a connector or reset its offsets.
func (s *Supervisor) recoverBusinessSource(ctx context.Context, r *models.CaptureResource, status *ConnectorStatus) {
	if s.config.AuthorizeBusinessRecovery == nil || r.SourceType != models.CaptureSourceMySQL || !r.ConnectorCreated || !r.TopicCreated {
		return
	}
	if connectorHealthy(status) {
		delete(s.restarted, r.ID)
		return
	}
	if s.restarted[r.ID] || r.Status != models.CaptureStatusFailed || !businessConnectionFailure(status, r.ConnectorName) {
		return
	}
	c, ok := s.connect.(*ConnectClient)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, s.config.SourceProbeTimeout)
	defer cancel()
	admission, err := s.config.AuthorizeBusinessRecovery(ctx, r)
	if err != nil || admission.Connection == nil {
		return
	}
	if deadline := admission.Connection.ExpiresAt; deadline != nil {
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, *deadline)
		defer stop()
	}
	ctx = repository.WithCDCSourceAdmission(ctx, admission)
	plan, err := s.plans.ResolveForObservation(ctx, r)
	if err != nil {
		return
	}
	expected, err := buildMySQLConnectorConfig(plan, r, s.config)
	if err != nil || expected["database.hostname"] != "business-mysql" || expected["database.port"] != "3306" {
		return
	}
	if err = s.probeSource(ctx, plan, r); err != nil {
		return
	}
	var actual map[string]string
	if c.do(ctx, http.MethodGet, "/connectors/"+url.PathEscape(r.ConnectorName)+"/config", nil, &actual, http.StatusOK) != nil {
		return
	}
	if actual["name"] != r.ConnectorName || len(actual) != len(expected)+1 {
		return
	}
	for k, v := range expected {
		if got, ok := actual[k]; !ok || got != v {
			return
		}
	}
	fresh, err := c.Status(ctx, r.ConnectorName)
	if err != nil || !businessConnectionFailure(fresh, r.ConnectorName) {
		return
	}
	current, err := s.currentControlGeneration(ctx, r)
	if err != nil || current.ConnectorName != r.ConnectorName || current.ResourceVersion != r.ResourceVersion || current.Status != models.CaptureStatusFailed || ctx.Err() != nil {
		return
	}
	if err = c.restartFailed(ctx, r.ConnectorName); err != nil {
		return
	}
	if s.restarted == nil {
		s.restarted = make(map[uint]bool)
	}
	s.restarted[r.ID] = true
	s.logger.Info("Business MySQL capture restart accepted", "task_id", r.TaskID, "generation", r.Generation)
}

func businessConnectionFailure(status *ConnectorStatus, name string) bool {
	if status == nil || status.Name != name || status.ConnectorState != "RUNNING" || len(status.TaskStates) != 1 || status.TaskStates[0] != "FAILED" {
		return false
	}
	return strings.Contains(status.Error, "CommunicationsException") && (strings.Contains(status.Error, "java.net.UnknownHostException: business-mysql") || strings.Contains(status.Error, "java.net.ConnectException: Connection refused"))
}
