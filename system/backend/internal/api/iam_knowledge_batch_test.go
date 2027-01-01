package api

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	auth "github.com/addp/common/authorization"
	"github.com/addp/common/execution"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/middleware"
	"github.com/gin-gonic/gin"
	"io"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

type batchHTTPFixture struct {
	phases  []string
	revoked bool
}

func (f *batchHTTPFixture) Issue(_ context.Context, in iam.IssueKnowledgeInput) (*iam.KnowledgeIssued, error) {
	f.phases = append(f.phases, "issue")
	return &iam.KnowledgeIssued{ID: 9, ExecutionID: in.ExecutionID.String(), Audience: "knowledge", ConfigDigest: strings.Repeat("a", 64), TenantID: 3, ExpiresAt: time.Now().Add(time.Minute)}, nil
}
func (f *batchHTTPFixture) Authorize(_ context.Context, in iam.KnowledgeAccess) (*iam.ExecutionSourceReadObservation, error) {
	f.phases = append(f.phases, in.Phase)
	if f.revoked {
		return nil, iam.ErrExecutionAuthorizationPermissionDenied
	}
	return &iam.ExecutionSourceReadObservation{Document: &execution.KnowledgeDocument{ItemID: in.ItemID, SourceDigest: in.SourceDigest}}, nil
}

func TestKnowledgeDocumentNoReleaseOnDrift(t *testing.T) {
	in := iam.KnowledgeAccess{ItemID: 1, SourceDigest: fmt.Sprintf("%x", sha256.Sum256([]byte("confirmed")))}
	for _, tc := range []struct {
		op, content, want string
		revoke, fail      bool
		phases            []string
	}{
		{"check", "", "", false, false, []string{"check"}},
		{"verify", "confirmed", "", false, false, []string{"open", "verify"}},
		{"read", "confirmed", "confirmed", false, false, []string{"open", "deliver"}},
		{"read", "changed", "", false, true, []string{"open"}},
		{"verify", "changed", "", false, true, []string{"open"}},
		{"read", "confirmed", "", true, true, []string{"open", "deliver"}},
		{"read", "", "", false, true, []string{"open"}},
	} {
		f := new(batchHTTPFixture)
		h := knowledgeBatchHandler{f, func(context.Context, *iam.ExecutionSourceReadObservation) (io.ReadCloser, error) {
			if tc.op == "check" {
				t.Fatal("check opened a stream")
			}
			if tc.content == "" {
				return nil, errors.New("offline")
			}
			f.revoked = tc.revoke
			return io.NopCloser(strings.NewReader(tc.content)), nil
		}}
		body, err := h.document(t.Context(), in, tc.op)
		if (err != nil) != tc.fail || string(body) != tc.want || !reflect.DeepEqual(tc.phases, f.phases) {
			t.Fatal(tc, err, f.phases)
		}
	}
}
func TestKnowledgeBatchRouteGuards(t *testing.T) {
	for _, tc := range []struct {
		name        string
		service     bool
		client      string
		permissions []string
		extra       string
		want        int
	}{
		{"user", false, "", []string{"knowledge.library.update", "meta.catalog.read", "manager.data_item.read"}, "", 201},
		{"no source reader", false, "", []string{"knowledge.library.update", "meta.catalog.read"}, "", 403},
		{"no catalog", false, "", []string{"knowledge.library.update", "manager.data_item.read"}, "", 403},
		{"no library", false, "", []string{"meta.catalog.read", "manager.data_item.read"}, "", 403},
		{"fixed client", true, "addp-knowledge", []string{"system.execution_authorization.execute"}, "", 204},
		{"wrong client", true, "addp-manager", []string{"system.execution_authorization.execute"}, "", 403},
		{"arbitrary path", true, "addp-knowledge", []string{"system.execution_authorization.execute"}, `,"storage_ref":"other"`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := testIAMActorContext("tenant")
			if tc.service {
				current = testIAMServiceActorContext("tenant", tc.client)
			}
			sort.Strings(tc.permissions)
			current.Authorization.RoleAssignments = []auth.RoleAssignment{{AssignmentID: "1", RoleKey: "custom.knowledge_batch", SourceType: "manual", ValidFrom: time.Now().Add(-time.Minute), Scope: auth.AssignmentScope{Type: "tenant", TenantID: current.Context.TenantID}, Permissions: tc.permissions}}
			if err := auth.ValidateAuthContext(current); err != nil {
				t.Fatal(err)
			}
			authentication, err := middleware.NewIAMAuthenticationMiddleware(model3DHTTPResolver{current})
			if err != nil {
				t.Fatal(err)
			}
			user, _ := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeFirstPartyAccess, middleware.IAMTokenTypeOAuthAccess)
			runtime, _ := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeServiceAccess)

			f := new(batchHTTPFixture)
			r := gin.New()
			if err := registerKnowledgeBatchRoutes(r.Group("/api/v1/system"), &IAMRuntime{Authentication: authentication, UserAccessCredential: user, ServiceCredential: runtime}, f); err != nil {
				t.Fatal(err)
			}
			path := "/api/v1/system/auth/execution-authorizations/knowledge-batches"
			body := `{"execution_id":"` + model3DHTTPExecution + `"`
			if tc.service {
				path = "/api/v1/system/execution-authorizations/9/knowledge-document-accesses"
				body += `,"batch_id":"` + model3DHTTPExecution + `","attempt":1,"lease_token":"` + model3DHTTPLease + `","library_id":5,"item_id":1,"operation":"check","source_digest":"` + strings.Repeat("a", 64) + `"`
			}
			req := httptest.NewRequest("POST", path, strings.NewReader(body+tc.extra+"}"))
			req.Header.Set("Authorization", "Bearer fixture")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != tc.want || w.Header().Get("Cache-Control") != "no-store" || (tc.want >= 400 && len(f.phases) > 0) {
				t.Fatal(tc.name, w.Code, w.Body.String(), f.phases)
			}
		})
	}
}
