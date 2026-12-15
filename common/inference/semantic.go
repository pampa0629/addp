package inference

import (
	"strings"

	"github.com/google/uuid"
)

const OperationSemanticSegment = "semantic_segment"

// SemanticExecution is the Develop-owned binding for one leased attempt.
// The binding identifies the execution but never grants access on its own.
type SemanticExecution struct {
	TenantID          uint                   `json:"tenant_id,string"`
	ExecutionID       string                 `json:"execution_id"`
	AuthorizationID   int64                  `json:"authorization_id,string"`
	Attempt           int                    `json:"attempt"`
	EngineID          uint                   `json:"engine_id,string"`
	ConnectionVersion int64                  `json:"connection_version,string"`
	Profile           ResolveProfileResponse `json:"profile"`
}

func (e SemanticExecution) Valid() bool {
	id, err := uuid.Parse(e.ExecutionID)
	p := e.Profile
	return err == nil && id != uuid.Nil && id.String() == e.ExecutionID && e.TenantID > 0 && e.AuthorizationID > 0 && e.Attempt > 0 && e.EngineID > 0 && e.ConnectionVersion > 0 &&
		p.SchemaVersion == SchemaVersion && p.ProfileVersion > 0 && p.Dimension == 0 && strings.TrimSpace(p.ModelProfileID) != "" && strings.TrimSpace(p.DeploymentID) != ""
}
