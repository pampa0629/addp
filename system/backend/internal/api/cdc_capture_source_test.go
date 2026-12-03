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

func (f *deniedCDCSourceFixture) AuthorizeCDCCaptureSource(_ context.Context, saved client.CDCSourceBinding, token string) (*models.Engine, client.CDCCaptureSubject, *time.Time, error) {
	f.calls++
	if saved.Source.Subject.PrincipalID != 63 || saved.Source.Subject.MembershipID != 42 || token != "" {
		return nil, client.CDCCaptureSubject{}, nil, commonapi.ErrBadRequest
	}
	return nil, client.CDCCaptureSubject{}, nil, commonapi.ErrForbidden
}

func (f *deniedCDCSourceFixture) RenewCDCSourceLease(context.Context, client.CDCSourceBinding) (*time.Time, error) {
	panic("unexpected background lease")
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

type runningCDCSourceFixture struct {
	binding     client.CDCSourceBinding
	deadline    time.Time
	lookupErr   error
	decisionErr error
	checks      int
}

func (f *runningCDCSourceFixture) ReadRunningCDCSource(context.Context, uint, uint) (*client.CDCSourceBinding, error) {
	return &f.binding, f.lookupErr
}
func (f *runningCDCSourceFixture) AuthorizeCDCCaptureSource(context.Context, client.CDCSourceBinding, string) (*models.Engine, client.CDCCaptureSubject, *time.Time, error) {
	panic("lease requested a source credential")
}
func (f *runningCDCSourceFixture) RenewCDCSourceLease(_ context.Context, b client.CDCSourceBinding) (*time.Time, error) {
	f.checks++
	if b != f.binding {
		panic("wrong source")
	}
	return &f.deadline, f.decisionErr
}
func TestCDCSourceLeaseRequiresExactBindingAndReturnsOnlyDeadline(t *testing.T) {
	req := client.CDCSourceLeaseRequest{ApplyIdentity: "9d1e190a-283f-4fb2-8373-83741fe2d0e3", DefinitionHash: strings.Repeat("a", 64), CaptureID: 32, Generation: 1, PrincipalID: 63, MembershipID: 42}
	f := &runningCDCSourceFixture{deadline: time.Now().UTC().Add(20 * time.Second)}
	f.binding = client.CDCSourceBinding{TenantID: 3, TaskID: 17, ApplyIdentity: req.ApplyIdentity, DefinitionHash: req.DefinitionHash, Source: client.CDCCaptureSource{CaptureID: 32, Generation: 1, Subject: client.CDCCaptureSubject{PrincipalID: 63, MembershipID: 42, DefinitionHash: req.DefinitionHash}}}
	h := &EngineHandler{cdcSources: f, cdcSourceAuth: f}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if err := sharedauth.SetAuthContextForGin(c, testIAMServiceActorContext("tenant", "addp-transfer")); err != nil {
			t.Fatal(err)
		}
		c.Next()
	})
	r.POST("/tasks/:id", h.RenewCDCSourceLease)
	check := func(expected int, wantChecks int) {
		t.Helper()
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/tasks/17", strings.NewReader(string(body))))
		if w.Code != expected || f.checks != wantChecks || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("status=%d checks=%d body=%s", w.Code, f.checks, w.Body.String())
		}
		if expected == 200 {
			var data map[string]time.Time
			if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || len(data) != 1 || !data["expires_at"].Equal(f.deadline) {
				t.Fatalf("unexpected lease %s", w.Body.String())
			}
		}
	}
	check(200, 1)
	req.PrincipalID++
	check(403, 1)
	req.PrincipalID--
	req.Generation++
	check(403, 1)
	req.Generation--
	f.decisionErr = commonapi.ErrForbidden
	check(403, 2)
	f.lookupErr = context.DeadlineExceeded
	check(503, 2)
}
