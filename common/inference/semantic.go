package inference

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
)

const OperationOrientedDetection = "oriented_detection"

const OperationPromptSegment = "prompt_segment"

// PromptBuildingInstances selects a labeled output. The upstream prompt remains "building".
const PromptBuildingInstances = "building_instances"

func ValidPromptTarget(s string) bool {
	switch s {
	case "building", PromptBuildingInstances, "road", "tree", "car":
		return true
	}
	return false
}

const OperationSemanticSegment = "semantic_segment"

// SemanticExecution is the Develop-owned binding for one leased attempt.
// The binding identifies the execution but never grants access on its own.
type SemanticExecution struct {
	PromptTarget      string                 `json:"prompt_target,omitempty"`
	Detection         bool                   `json:"detection,omitempty"`
	Instance          bool                   `json:"instance,omitempty"`
	DispatchSHA256    string                 `json:"dispatch_sha256"`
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
	digest, digestErr := hex.DecodeString(e.DispatchSHA256)
	return (e.PromptTarget == "" || !e.Detection && !e.Instance && ValidPromptTarget(e.PromptTarget)) && !(e.Detection && e.Instance) && digestErr == nil && len(digest) == sha256.Size && e.DispatchSHA256 == strings.ToLower(e.DispatchSHA256) &&
		err == nil && id != uuid.Nil && id.String() == e.ExecutionID && e.TenantID > 0 && e.AuthorizationID > 0 && e.Attempt > 0 && e.EngineID > 0 && e.ConnectionVersion > 0 &&
		p.SchemaVersion == SchemaVersion && p.ProfileVersion > 0 && p.Dimension == 0 && strings.TrimSpace(p.ModelProfileID) != "" && strings.TrimSpace(p.DeploymentID) != ""
}

// SemanticDispatchDigest binds the exact JSON object sent by HTTPExecuteWorkflow,
// including both resolved resource plans, to the discovered Inference origin.
func SemanticDispatchDigest(origin string, definition map[string]any) (string, error) {
	raw, err := json.Marshal(definition)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	hash.Write([]byte(origin + "\n"))
	hash.Write(raw)
	return hex.EncodeToString(hash.Sum(nil)), nil
}
