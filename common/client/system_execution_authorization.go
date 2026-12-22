package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/execution"
	"github.com/addp/common/models"
	"github.com/google/uuid"
)

type IssueExecutionAuthorizationRequest struct {
	InternalTask *execution.InternalTaskScope `json:"internal_task,omitempty"`
	Audience     string                       `json:"audience"`
	ExecutionID  string                       `json:"execution_id"`
	Accesses     []ExecutionEngineAccessScope `json:"accesses"`
	ExpiresIn    int64                        `json:"expires_in"`
}

type ExecutionEngineAccessScope struct {
	EngineID string   `json:"engine_id"`
	Effects  []string `json:"effects"`
}

type IssueExecutionAuthorizationFromExecutionRequest struct {
	ParentExecutionID string                       `json:"parent_execution_id"`
	Audience          string                       `json:"audience"`
	ExecutionID       string                       `json:"execution_id"`
	Attempt           int                          `json:"attempt,omitempty"`
	LeaseToken        string                       `json:"lease_token,omitempty"`
	Accesses          []ExecutionEngineAccessScope `json:"accesses"`
	ExpiresIn         int64                        `json:"expires_in"`
}

type IssueExecutionAuthorizationFromServiceDefinitionRequest struct {
	ExecutionID       string                       `json:"execution_id"`
	Accesses          []ExecutionEngineAccessScope `json:"accesses"`
	DefinitionID      string                       `json:"definition_id"`
	DefinitionVersion string                       `json:"definition_version"`
	ExpiresIn         int64                        `json:"expires_in"`
}

type IssuedExecutionAuthorization struct {
	InternalTask               *execution.InternalTaskScope `json:"internal_task,omitempty"`
	ID                         string                       `json:"id"`
	ExecutionID                string                       `json:"execution_id"`
	Audience                   string                       `json:"audience"`
	Accesses                   []ExecutionEngineAccessScope `json:"accesses"`
	ExpiresAt                  time.Time                    `json:"expires_at"`
	ActorPrincipalID           string                       `json:"actor_principal_id"`
	TenantID                   string                       `json:"tenant_id"`
	TenantMembershipID         string                       `json:"tenant_membership_id"`
	IssuedAuthorizationVersion string                       `json:"issued_authorization_version"`
	SourceType                 string                       `json:"source_type"`
	SourceDefinitionID         *string                      `json:"source_definition_id,omitempty"`
	SourceDefinitionVersion    *string                      `json:"source_definition_version,omitempty"`
}

// DevelopSQLWriteRequest identifies the running attempt. The target and
// operation come from the persisted execution, never the caller.
type DevelopSQLWriteRequest struct {
	Attempt    int    `json:"attempt"`
	LeaseToken string `json:"lease_token"`
	GrantID    string `json:"grant_id,omitempty"`
}

type DevelopSQLWriteDecision struct {
	Namespace     string    `json:"namespace"`
	Table         string    `json:"table"`
	Action        string    `json:"action"`
	EngineVersion int64     `json:"engine_version"`
	Digest        string    `json:"digest"`
	GrantID       string    `json:"grant_id"`
	ObservedAt    time.Time `json:"observed_at"`
	ExpiresAt     time.Time `json:"expires_at"`
}

// Attempt zero identifies an unstarted query. A heartbeat must identify its live lease.
type DevelopQueryAdmission struct {
	Attempt    int    `json:"attempt"`
	LeaseToken string `json:"lease_token,omitempty"`
}

type ExecutionEngineAccessRequest struct {
	DevelopRead      *DevelopQueryAdmission  `json:"develop_read,omitempty"`
	DevelopAdmission *DevelopQueryAdmission  `json:"develop_admission,omitempty"`
	DevelopWrite     *DevelopSQLWriteRequest `json:"develop_write,omitempty"`
	ExecutionID      string                  `json:"execution_id"`
	EngineID         string                  `json:"engine_id"`
	RequiredEffects  []string                `json:"required_effects"`
}

type ExecutionEngineAccess struct {
	DevelopAdmission *DevelopQueryReadObservation `json:"develop_admission,omitempty"`
	DevelopWrite     *DevelopSQLWriteDecision     `json:"develop_write,omitempty"`
	RuntimeRegistrar string                       `json:"runtime_registrar,omitempty"`
	AuthorizationID  string                       `json:"authorization_id"`
	ExecutionID      string                       `json:"execution_id"`
	Audience         string                       `json:"audience"`
	EngineID         string                       `json:"engine_id"`
	Effects          []string                     `json:"effects"`
	ExpiresAt        time.Time                    `json:"expires_at"`
	Engine           *models.Engine               `json:"engine"`
}

// TaskExecutionAuthorizationFields converts a validated System response into
// the complete authorization fact set stored on common.task_executions.
func TaskExecutionAuthorizationFields(issued *IssuedExecutionAuthorization) (map[string]interface{}, error) {
	if issued == nil {
		return nil, errors.New("execution authorization is empty")
	}
	parse := func(value string) (*int64, error) {
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil || parsed <= 0 {
			return nil, fmt.Errorf("invalid IAM ID %q", value)
		}
		return &parsed, nil
	}
	authorizationID, err := parse(issued.ID)
	if err != nil {
		return nil, err
	}
	actorID, err := parse(issued.ActorPrincipalID)
	if err != nil {
		return nil, err
	}
	membershipID, err := parse(issued.TenantMembershipID)
	if err != nil {
		return nil, err
	}
	version, err := parse(issued.IssuedAuthorizationVersion)
	if err != nil {
		return nil, err
	}
	if !issued.ExpiresAt.After(time.Now().UTC()) {
		return nil, errors.New("execution authorization expiry is invalid")
	}
	return map[string]interface{}{
		"execution_authorization_id":   authorizationID,
		"actor_principal_id":           actorID,
		"actor_tenant_membership_id":   membershipID,
		"issued_authorization_version": version,
		"authorization_expires_at":     issued.ExpiresAt,
	}, nil
}

// SystemExecutionAuthorizationClient derives an execution authorization from
// the current request's User Access Token. The token is method-scoped and is
// never retained by the client.
type SystemExecutionAuthorizationClient struct {
	system *SystemServiceClient
}

func NewSystemExecutionAuthorizationClient(baseURL string, httpClient *http.Client) *SystemExecutionAuthorizationClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &SystemExecutionAuthorizationClient{system: &SystemServiceClient{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		httpClient: httpClient,
	}}
}

func (c *SystemExecutionAuthorizationClient) Issue(
	ctx context.Context,
	userAccessToken string,
	request IssueExecutionAuthorizationRequest,
) (*IssuedExecutionAuthorization, error) {
	if c == nil || c.system == nil || c.system.baseURL == "" ||
		!strings.HasPrefix(userAccessToken, "addp_at_") || len(userAccessToken) == len("addp_at_") {
		return nil, errors.New("execution authorization issue requires a System URL and User Access Token")
	}
	var response IssuedExecutionAuthorization
	_, err := c.system.doJSON(
		ctx, http.MethodPost, "/api/v1/system/auth/execution-authorizations",
		userAccessToken, request, &response,
	)
	if err != nil {
		return nil, err
	}
	if err := validateIssuedExecutionAuthorization(&response, request); err != nil {
		return nil, err
	}
	return &response, nil
}

func (c *SystemServiceClient) GetExecutionEngineAccess(
	ctx context.Context,
	authorizationID string,
	request ExecutionEngineAccessRequest,
) (*ExecutionEngineAccess, error) {
	if _, err := parseCanonicalPositiveID(authorizationID); err != nil {
		return nil, errors.New("execution engine access requires a canonical authorization ID")
	}
	var response ExecutionEngineAccess
	path := fmt.Sprintf("/api/v1/system/execution-authorizations/%s/engine-accesses", authorizationID)
	if request.DevelopAdmission != nil {
		return nil, errors.New("use decision-only query admission")
	}
	var err error
	if request.DevelopRead != nil || request.DevelopWrite != nil {
		if c == nil || c.tenantID == nil || c.tenantTokens == nil {
			return nil, errors.New("missing Develop tenant")
		}
		token, e := c.executionServiceCredential(ctx, "addp-develop")
		if e != nil {
			return nil, e
		}
		err = c.executionAuthorizationJSON(ctx, path, token, request, &response, http.StatusOK)
	} else {
		err = c.doTenantJSON(ctx, http.MethodPost, path, request, &response)
	}
	if err != nil {
		return nil, err
	}
	verifyOnly := request.DevelopWrite != nil && request.DevelopWrite.GrantID != ""
	validEngine := response.Engine != nil && response.Engine.ID > 0 && strconv.FormatUint(uint64(response.Engine.ID), 10) == request.EngineID
	if verifyOnly {
		validEngine = response.Engine == nil && response.DevelopWrite != nil && response.DevelopWrite.GrantID == request.DevelopWrite.GrantID
	}
	if response.AuthorizationID != authorizationID || response.ExecutionID != request.ExecutionID ||
		response.EngineID != request.EngineID || !validEngine || !response.ExpiresAt.After(time.Now().UTC()) ||
		!sameStringSet(response.Effects, request.RequiredEffects) {
		return nil, errors.New("System execution engine access returned an invalid response")
	}
	return &response, nil
}

func (c *SystemServiceClient) IssueExecutionAuthorizationFromExecution(
	ctx context.Context,
	request IssueExecutionAuthorizationFromExecutionRequest,
) (*IssuedExecutionAuthorization, error) {
	if c == nil {
		return nil, errors.New("System service client is required")
	}
	hasAttempt := request.Attempt != 0
	hasLeaseToken := strings.TrimSpace(request.LeaseToken) != ""
	if hasAttempt != hasLeaseToken || request.Attempt < 0 {
		return nil, errors.New("execution authorization lease attempt and token must be provided together")
	}
	if hasLeaseToken {
		parsed, err := uuid.Parse(request.LeaseToken)
		if err != nil || parsed == uuid.Nil || parsed.String() != request.LeaseToken {
			return nil, errors.New("execution authorization lease token must be a canonical UUID")
		}
	}
	var response IssuedExecutionAuthorization
	if err := c.doTenantJSON(
		ctx, http.MethodPost, "/api/v1/system/runtime/execution-authorizations",
		request, &response,
	); err != nil {
		return nil, err
	}
	if response.ExecutionID != request.ExecutionID || response.Audience != request.Audience ||
		!sameExecutionEngineAccessScopes(response.Accesses, request.Accesses) || !response.ExpiresAt.After(time.Now().UTC()) {
		return nil, errors.New("System execution authorization returned an invalid response")
	}
	for _, value := range []string{
		response.ID, response.ActorPrincipalID, response.TenantID,
		response.TenantMembershipID, response.IssuedAuthorizationVersion,
	} {
		if _, err := parseCanonicalPositiveID(value); err != nil {
			return nil, errors.New("System execution authorization returned an invalid IAM ID")
		}
	}
	return &response, nil
}

func (c *SystemServiceClient) IssueExecutionAuthorizationFromServiceDefinition(
	ctx context.Context,
	request IssueExecutionAuthorizationFromServiceDefinitionRequest,
) (*IssuedExecutionAuthorization, error) {
	if c == nil {
		return nil, errors.New("System service client is required")
	}
	var response IssuedExecutionAuthorization
	if err := c.doTenantJSON(
		ctx, http.MethodPost, "/api/v1/system/runtime/execution-authorizations/service-definitions",
		request, &response,
	); err != nil {
		return nil, err
	}
	if response.ExecutionID != request.ExecutionID || response.Audience != "duckdb" ||
		!sameExecutionEngineAccessScopes(response.Accesses, request.Accesses) || response.SourceType != "service_definition" ||
		response.SourceDefinitionID == nil || *response.SourceDefinitionID != request.DefinitionID ||
		response.SourceDefinitionVersion == nil || *response.SourceDefinitionVersion != request.DefinitionVersion ||
		!response.ExpiresAt.After(time.Now().UTC()) {
		return nil, errors.New("System service definition authorization returned an invalid response")
	}
	for _, value := range []string{
		response.ID, response.ActorPrincipalID, response.TenantID,
		response.TenantMembershipID, response.IssuedAuthorizationVersion,
	} {
		if _, err := parseCanonicalPositiveID(value); err != nil {
			return nil, errors.New("System service definition authorization returned an invalid IAM ID")
		}
	}
	return &response, nil
}

func sameStringSet(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	values := make(map[string]struct{}, len(left))
	for _, value := range left {
		if value == "" {
			return false
		}
		values[value] = struct{}{}
	}
	if len(values) != len(left) {
		return false
	}
	for _, value := range right {
		if _, exists := values[value]; !exists {
			return false
		}
	}
	return true
}

func sameExecutionEngineAccessScopes(left, right []ExecutionEngineAccessScope) bool {
	if len(left) == 0 || len(left) != len(right) {
		return false
	}
	leftByEngine := make(map[string][]string, len(left))
	for _, access := range left {
		if _, err := parseCanonicalPositiveID(access.EngineID); err != nil {
			return false
		}
		if _, duplicate := leftByEngine[access.EngineID]; duplicate || len(access.Effects) == 0 {
			return false
		}
		leftByEngine[access.EngineID] = access.Effects
	}
	for _, access := range right {
		effects, exists := leftByEngine[access.EngineID]
		if !exists || !sameStringSet(effects, access.Effects) {
			return false
		}
		delete(leftByEngine, access.EngineID)
	}
	return len(leftByEngine) == 0
}

func validateIssuedExecutionAuthorization(
	response *IssuedExecutionAuthorization,
	request IssueExecutionAuthorizationRequest,
) error {
	if response == nil || !response.ExpiresAt.After(time.Now().UTC()) {
		return errors.New("System execution authorization returned an invalid response")
	}
	return validateIssuedExecutionAuthorizationBinding(response, request)
}

func validateIssuedExecutionAuthorizationBinding(response *IssuedExecutionAuthorization, request IssueExecutionAuthorizationRequest) error {
	if response.Audience != request.Audience || response.ExecutionID != request.ExecutionID ||
		response.ExpiresAt.IsZero() || !sameExecutionAuthorizationBoundary(response, request) {
		return errors.New("System execution authorization returned an invalid response")
	}
	for _, value := range []string{
		response.ID, response.ActorPrincipalID, response.TenantID,
		response.TenantMembershipID, response.IssuedAuthorizationVersion,
	} {
		if _, err := parseCanonicalPositiveID(value); err != nil {
			return errors.New("System execution authorization returned an invalid IAM ID")
		}
	}
	if _, err := uuid.Parse(response.ExecutionID); err != nil {
		return errors.New("System execution authorization returned an invalid execution ID")
	}
	return nil
}

func sameExecutionAuthorizationBoundary(response *IssuedExecutionAuthorization, request IssueExecutionAuthorizationRequest) bool {
	if request.InternalTask == nil {
		return response.InternalTask == nil && sameExecutionEngineAccessScopes(response.Accesses, request.Accesses)
	}
	return request.InternalTask.Validate(request.Audience) == nil && response.InternalTask != nil &&
		*response.InternalTask == *request.InternalTask && len(request.Accesses) == 0 && len(response.Accesses) == 0 &&
		response.SourceType == "user" && response.SourceDefinitionID == nil && response.SourceDefinitionVersion == nil
}

func parseCanonicalPositiveID(value string) (int64, error) {
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed <= 0 || strconv.FormatInt(parsed, 10) != value {
		return 0, errors.New("invalid canonical positive ID")
	}
	return parsed, nil
}

// CheckDevelopQueryAdmission never requests a connection. Only a denial of
// the verified business request can permanently close a queued execution.
func (c *SystemServiceClient) CheckDevelopQueryAdmission(ctx context.Context, id string, req ExecutionEngineAccessRequest) (*time.Time, error) {
	if c == nil || c.tenantID == nil || c.tenantTokens == nil || req.DevelopAdmission == nil || req.DevelopWrite != nil || req.DevelopRead != nil {
		return nil, errors.New("missing Develop admission context")
	}
	if _, err := parseCanonicalPositiveID(id); err != nil {
		return nil, err
	}
	token, err := c.executionServiceCredential(ctx, "addp-develop")
	if err != nil {
		return nil, err
	}
	var response ExecutionEngineAccess
	path := "/api/v1/system/execution-authorizations/" + id + "/engine-accesses"
	if err = c.executionAuthorizationJSON(ctx, path, token, req, &response, http.StatusOK); err != nil {
		code, _ := SystemAPIErrorCode(err)
		if status, _ := SystemAPIStatusCode(err); status == http.StatusForbidden && (code == "permission_denied" || code == "execution_authorization_unavailable") {
			return nil, ErrDevelopQueryDenied
		}
		return nil, err
	}
	o := response.DevelopAdmission
	now := time.Now().UTC()
	if response.AuthorizationID != id || response.Audience != execution.AudienceDevelop || response.ExecutionID != req.ExecutionID || response.EngineID != req.EngineID || !sameStringSet(response.Effects, req.RequiredEffects) || response.Engine != nil || response.DevelopWrite != nil || o == nil || o.ObservedAt.IsZero() || !o.ExpiresAt.After(o.ObservedAt) || o.ExpiresAt.Sub(o.ObservedAt) > 30*time.Second || !o.ExpiresAt.After(now) || o.ExpiresAt.After(response.ExpiresAt) {
		return nil, errors.New("invalid Develop query admission")
	}
	return &o.ExpiresAt, nil
}

var ErrDevelopQueryDenied = errors.New("Develop query authorization denied")
