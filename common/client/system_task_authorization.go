package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

var ErrTaskAuthorizationRevoked = errors.New("System revoked scheduled task authorization")

type TaskAuthorizationSubjectRequest struct {
	AuthorizedAt   *time.Time `json:"authorized_at,omitempty"`
	OwnerModule    string     `json:"owner_module"`
	TaskType       string     `json:"task_type"`
	TaskRef        string     `json:"task_ref"`
	DefinitionHash string     `json:"definition_hash"`
}

type TaskAuthorizationSubject struct {
	ID                            string    `json:"id"`
	OwnerModule                   string    `json:"owner_module"`
	TaskType                      string    `json:"task_type"`
	TaskRef                       string    `json:"task_ref"`
	DefinitionHash                string    `json:"definition_hash"`
	TenantID                      string    `json:"tenant_id"`
	PrincipalID                   string    `json:"principal_id"`
	TenantMembershipID            string    `json:"tenant_membership_id"`
	AuthorizationVersion          string    `json:"authorization_version"`
	ExecutionAuthorizationVersion string    `json:"execution_authorization_version,omitempty"`
	AuthorizedAt                  time.Time `json:"authorized_at"`
}

func (c *SystemExecutionAuthorizationClient) AuthorizeTaskSubject(
	ctx context.Context,
	userAccessToken string,
	request TaskAuthorizationSubjectRequest,
) (*TaskAuthorizationSubject, error) {
	if c == nil || c.system == nil || c.system.baseURL == "" ||
		!strings.HasPrefix(userAccessToken, "addp_at_") || len(userAccessToken) == len("addp_at_") {
		return nil, errors.New("task authorization requires a System URL and User Access Token")
	}
	var response TaskAuthorizationSubject
	_, err := c.system.taskAuthorizationTransport().doJSON(
		ctx, http.MethodPost, "/api/v1/system/auth/task-authorization-subjects",
		userAccessToken, request, &response,
	)
	if err != nil {
		return nil, err
	}
	if err := validateTaskAuthorizationSubject(&response, request); err != nil {
		return nil, err
	}
	return &response, nil
}

func (c *SystemServiceClient) ResolveTaskAuthorizationSubject(
	ctx context.Context,
	subjectID string,
	request TaskAuthorizationSubjectRequest,
) (*TaskAuthorizationSubject, error) {
	if _, err := parseCanonicalPositiveID(subjectID); err != nil {
		return nil, errors.New("task authorization resolve requires a canonical subject ID")
	}
	var response TaskAuthorizationSubject
	path := fmt.Sprintf("/api/v1/system/runtime/task-authorization-subjects/%s/resolve", subjectID)
	if err := c.taskAuthorizationTransport().doTenantJSON(ctx, http.MethodPost, path, request, &response); err != nil {
		// A failed machine token request never establishes user revocation.
		var apiErr *SystemAPIError
		if errors.As(err, &apiErr) && apiErr.Method == http.MethodPost && apiErr.Path == path && apiErr.StatusCode == http.StatusForbidden && apiErr.ErrorCode == "task_authorization_revoked" {
			return nil, ErrTaskAuthorizationRevoked
		}
		return nil, err
	}
	if request.OwnerModule == "transfer" {
		current, err := parseCanonicalPositiveID(response.ExecutionAuthorizationVersion)
		saved, savedErr := parseCanonicalPositiveID(response.AuthorizationVersion)
		if err != nil || savedErr != nil || current < saved {
			return nil, errors.New("System task authorization returned an invalid execution version")
		}
	}
	if response.ID != subjectID {
		return nil, errors.New("System task authorization returned a mismatched subject")
	}
	if err := validateTaskAuthorizationSubject(&response, request); err != nil {
		return nil, err
	}
	return &response, nil
}

func validateTaskAuthorizationSubject(
	response *TaskAuthorizationSubject,
	request TaskAuthorizationSubjectRequest,
) error {
	if response == nil || response.OwnerModule != request.OwnerModule || response.TaskType != request.TaskType ||
		response.TaskRef != request.TaskRef || response.DefinitionHash != request.DefinitionHash ||
		response.AuthorizedAt.IsZero() {
		return errors.New("System task authorization returned an invalid response")
	}
	if parsed, err := uuid.Parse(response.TaskRef); err != nil || parsed == uuid.Nil || parsed.String() != response.TaskRef {
		return errors.New("System task authorization returned an invalid task ref")
	}
	for _, value := range []string{
		response.ID, response.TenantID, response.PrincipalID,
		response.TenantMembershipID, response.AuthorizationVersion,
	} {
		if _, err := parseCanonicalPositiveID(value); err != nil {
			return errors.New("System task authorization returned an invalid IAM ID")
		}
	}
	return nil
}

// Task authorization credentials are confined to the configured System origin.
// Copy request policy without mutating the client shared by other RPCs.
func (c *SystemServiceClient) taskAuthorizationTransport() *SystemServiceClient {
	if c == nil || c.httpClient == nil {
		return c
	}
	scoped := *c
	transport := *c.httpClient
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	scoped.httpClient = &transport
	return &scoped
}
