package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/client"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/addp/system/internal/models"
	"github.com/gin-gonic/gin"
)

type deniedCDCSourceFixture struct{ calls int }

func (f *deniedCDCSourceFixture) AuthorizeCDCCaptureSource(_ context.Context, saved client.ApprovedCDCTarget, token string) (*models.Engine, client.CDCCaptureSubject, *time.Time, error) {
	f.calls++
	if saved.Source.Subject.PrincipalID != 63 || saved.Source.Subject.MembershipID != 42 || token != "" {
		return nil, client.CDCCaptureSubject{}, nil, commonapi.ErrBadRequest
	}
	return nil, client.CDCCaptureSubject{}, nil, commonapi.ErrForbidden
}

func TestCDCCaptureSourceDenialBeforeConnectionDisclosure(t *testing.T) {
	saved := client.ApprovedCDCTarget{TenantID: 3, TaskID: 17, HasCapture: true, ApplyIdentity: "9d1e190a-283f-4fb2-8373-83741fe2d0e3", DefinitionHash: strings.Repeat("a", 64)}
	saved.Source = client.CDCCaptureSource{CaptureID: 32, Generation: 1, Subject: client.CDCCaptureSubject{PrincipalID: 63, MembershipID: 42, DefinitionHash: saved.DefinitionHash}}
	authorizer := &deniedCDCSourceFixture{}
	// No engine service: a denied outcome must stop before credential materialization.
	handler := &EngineHandler{cdcTargets: &cdcBindingFixture{value: saved}, cdcSourceAuth: authorizer}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if err := sharedauth.SetAuthContextForGin(c, testIAMServiceActorContext("tenant", "addp-transfer")); err != nil {
			t.Fatal(err)
		}
		c.Next()
	})
	router.POST("/tasks/:id", handler.AuthorizeCDCCaptureSource)
	for _, generation := range []uint64{2, 1} {
		body, err := json.Marshal(client.CDCCaptureSourceRequest{
			ApplyIdentity: saved.ApplyIdentity, DefinitionHash: saved.DefinitionHash, CaptureID: 32, Generation: generation,
		})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/tasks/17", strings.NewReader(string(body))))
		if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "connection_info") {
			t.Fatalf("generation %d: unexpected status=%d body=%s", generation, w.Code, w.Body.String())
		}
		wantCalls := 0
		if generation == 1 {
			wantCalls = 1
		}
		if authorizer.calls != wantCalls {
			t.Fatalf("generation %d: authorization calls=%d, want=%d", generation, authorizer.calls, wantCalls)
		}
	}
}
