package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	commonauth "github.com/addp/common/authorization"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/middleware"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type fakeTaskSubjectService struct {
	calls int
	input iam.AuthorizeTaskSubjectInput
}

func (f *fakeTaskSubjectService) Authorize(_ context.Context, input iam.AuthorizeTaskSubjectInput) (*iam.ResolvedTaskAuthorizationSubject, error) {
	f.calls++
	f.input = input
	return &iam.ResolvedTaskAuthorizationSubject{ID: 81, OwnerModule: input.OwnerModule, TaskType: input.TaskType, TaskRef: input.TaskRef, DefinitionHash: input.DefinitionHash, TenantID: input.TenantID, PrincipalID: input.PrincipalID, TenantMembershipID: input.TenantMembershipID, AuthorizationVersion: input.AuthorizationVersion, AuthorizedAt: time.Now().UTC()}, nil
}
func (f *fakeTaskSubjectService) Resolve(context.Context, iam.ResolveTaskSubjectInput) (*iam.ResolvedTaskAuthorizationSubject, error) {
	panic("unexpected resolve")
}
func TestTaskSubjectAuthorizeUsesStrictOwnerPermissionAndVerifiedUser(t *testing.T) {
	for _, scenario := range []string{"transfer", "orchestrator", "wrong_owner_permission", "missing_create", "unknown_owner", "unknown_type", "spoofed_principal", "service"} {
		t.Run(scenario, func(t *testing.T) {
			fake := &fakeTaskSubjectService{}
			handler, _ := NewIAMTaskAuthorizationSubjectHandler(fake)
			facts := testIAMActorContext("tenant")
			permissions := []string{"system.execution_authorization.create", "transfer.task.execute"}
			request := map[string]any{"owner_module": "transfer", "task_type": "sync", "task_ref": uuid.NewString(), "definition_hash": strings.Repeat("a", 64)}
			want := 200
			switch scenario {
			case "orchestrator":
				request["owner_module"] = "orchestrator"
				request["task_type"] = "orchestration"
				permissions[1] = "orchestrator.workflow.execute"
			case "wrong_owner_permission":
				permissions[1] = "orchestrator.workflow.execute"
				want = 403
			case "missing_create":
				permissions = permissions[1:]
				want = 403
			case "unknown_owner":
				request["owner_module"] = "manager"
				want = 400
			case "unknown_type":
				request["task_type"] = "orchestration"
				want = 400
			case "spoofed_principal":
				request["principal_id"] = "99"
				want = 400
			case "service":
				facts = testIAMServiceActorContext("tenant", "addp-transfer")
				want = 403
			}
			sort.Strings(permissions)
			tenant := *facts.Context.TenantID
			facts.Authorization.RoleAssignments = []commonauth.RoleAssignment{{AssignmentID: "1", RoleKey: "tenant.test", Scope: commonauth.AssignmentScope{Type: "tenant", TenantID: &tenant}, Permissions: permissions, SourceType: "manual", ValidFrom: time.Now().Add(-time.Hour)}}
			router := gin.New()
			router.Use(func(c *gin.Context) {
				if err := sharedauth.SetAuthContextForGin(c, facts); err != nil {
					t.Fatal(err)
				}
			})
			guard, _ := middleware.NewIAMPermissionGuard("system.execution_authorization.create")
			router.POST("/subject", guard, handler.Authorize)
			response := performIAMJSONRequest(t, router, http.MethodPost, "/subject", request, nil)
			if response.Code != want {
				t.Fatalf("status=%d want=%d body=%s", response.Code, want, response.Body)
			}
			if want == 200 {
				if fake.calls != 1 || fake.input.PrincipalID != 12 || fake.input.TenantMembershipID != 4 || fake.input.TenantID != 3 || fake.input.AuthorizationVersion != 1 {
					t.Fatal("subject did not use verified current User")
				}
			} else if fake.calls != 0 {
				t.Fatal("rejected request reached service")
			}
		})
	}
}

type scheduleResolveService struct {
	fakeTaskSubjectService
	resolveInput iam.ResolveTaskSubjectInput
	err          error
}

func (s *scheduleResolveService) Resolve(_ context.Context, input iam.ResolveTaskSubjectInput) (*iam.ResolvedTaskAuthorizationSubject, error) {
	s.resolveInput = input
	if s.err != nil {
		return nil, s.err
	}
	return &iam.ResolvedTaskAuthorizationSubject{AuthorizationVersion: 3, ExecutionAuthorizationVersion: 5}, nil
}

func TestTransferScheduleResolveSeparatesRevocationFromServiceDenial(t *testing.T) {
	fake := &scheduleResolveService{}
	handler, _ := NewIAMTaskAuthorizationSubjectHandler(fake)
	router := gin.New()
	router.POST("/subject/:id", func(c *gin.Context) {
		if err := sharedauth.SetAuthContextForGin(c, testIAMServiceActorContext("tenant", "addp-transfer")); err != nil {
			t.Fatal(err)
		}
	}, handler.Resolve)
	authorizedAt := time.Now().UTC().Truncate(time.Microsecond)
	body := map[string]any{"owner_module": "transfer", "task_type": "sync", "task_ref": uuid.NewString(), "definition_hash": strings.Repeat("a", 64), "authorized_at": authorizedAt}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{nil, 200, ""},
		{iam.ErrTaskAuthorizationRevoked, 403, "task_authorization_revoked"},
		{iam.ErrExecutionAuthorizationPermissionDenied, 403, "permission_denied"},
		{iam.ErrExecutionAuthorizationUnavailable, 403, "execution_authorization_unavailable"},
	} {
		fake.err = tc.err
		res := performIAMJSONRequest(t, router, http.MethodPost, "/subject/81", body, nil)
		var data map[string]any
		if err := json.Unmarshal(res.Body.Bytes(), &data); err != nil || res.Code != tc.status || fake.resolveInput.AuthorizedAt == nil || !fake.resolveInput.AuthorizedAt.Equal(authorizedAt) || fake.resolveInput.TenantID != 3 || fake.resolveInput.ServiceClientID != "addp-transfer" {
			t.Fatalf("resolve %v: %d %s", tc.err, res.Code, res.Body)
		}
		if tc.err != nil && data["error_code"] != tc.code {
			t.Fatalf("error for %v: %s", tc.err, res.Body)
		}
		if tc.err == nil && (data["authorization_version"] != "3" || data["execution_authorization_version"] != "5") {
			t.Fatalf("versions: %s", res.Body)
		}
	}
}
