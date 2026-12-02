package api

import (
	"context"
	"errors"
	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/postgresql"
	sharedauth "github.com/addp/common/middleware/auth"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type cdcProbeFixture struct {
	postgresql.PostgreSQLPlugin
	calls   int
	err     error
	initial bool
}

func (*cdcProbeFixture) Type() string { return "cdc_preflight_fixture" }
func (p *cdcProbeFixture) CheckCDCTarget(ctx context.Context, _ plugin.ConnectionInfo, ns, table string, initial bool) error {
	if _, ok := ctx.Deadline(); !ok || ns != "business" || table != "orders" {
		return errors.New("unexpected target or missing approval deadline")
	}
	p.calls++
	p.initial = initial
	return p.err
}

type cdcBindingFixture struct {
	value  client.ApprovedCDCTarget
	reads  int
	revoke bool
}

func (f *cdcBindingFixture) ReadApprovedCDCTarget(_ context.Context, tenant, task uint) (*client.ApprovedCDCTarget, error) {
	f.reads++
	if tenant != 3 || task != 17 || (f.reads == 2 && f.revoke) {
		return nil, &client.TenantAPIError{StatusCode: 403}
	}
	v := f.value
	return &v, nil
}

func TestCDCPreflightUsesApprovedTableAndRechecksBeforeDisclosure(t *testing.T) {
	for _, tc := range []struct {
		name, phase     string
		capture, revoke bool
		err             error
		want, calls     int
	}{
		{"initial", "initial", false, false, nil, 200, 1}, {"resume", "resume", true, false, nil, 200, 1}, {"forged resume", "resume", false, false, nil, 403, 0}, {"existing", "initial", false, false, plugin.ErrCDCTargetExists, 409, 1}, {"unavailable", "initial", false, false, errors.New("driver secret"), 503, 1}, {"revoked during probe", "initial", false, true, plugin.ErrCDCTargetExists, 403, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &cdcProbeFixture{err: tc.err}
			plugin.Register(p)
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			if err := db.AutoMigrate(&models.Engine{}); err != nil {
				t.Fatal(err)
			}
			tenant := uint(3)
			engine := models.Engine{TenantID: &tenant, Name: "CDC", EngineType: p.Type(), EngineOrigin: "general", Version: 2, LifecycleState: models.EngineLifecycleActive, ConnectionStatus: "online"}
			if err := db.Create(&engine).Error; err != nil {
				t.Fatal(err)
			}
			binding := &cdcBindingFixture{revoke: tc.revoke, value: client.ApprovedCDCTarget{EngineID: engine.ID, EngineVersion: 2, Namespace: "business", Table: "orders", Revision: 1, ApplyIdentity: "9d1e190a-283f-4fb2-8373-83741fe2d0e3", DefinitionHash: strings.Repeat("a", 64), ExpiresAt: time.Now().Add(time.Hour), HasCapture: tc.capture}}
			h := NewEngineHandler(service.NewEngineService(repository.NewEngineRepository(db), nil, nil))
			h.cdcTargets = binding
			router := gin.New()
			router.Use(func(c *gin.Context) {
				if err := sharedauth.SetAuthContextForGin(c, testIAMServiceActorContext("tenant", "addp-transfer")); err != nil {
					t.Fatal(err)
				}
				c.Next()
			})
			router.POST("/tasks/:id", h.PrepareCDCTarget)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/tasks/17", strings.NewReader(`{"phase":"`+tc.phase+`","apply_identity":"`+binding.value.ApplyIdentity+`","engine_version":2,"definition_hash":"`+binding.value.DefinitionHash+`"}`)))
			if w.Code != tc.want || p.calls != tc.calls || (p.calls > 0 && p.initial != (tc.phase == "initial")) || binding.reads != tc.calls+1 || strings.Contains(w.Body.String(), "driver secret") || (tc.want == 200 && w.Body.String() != `{"ready":true}`) {
				t.Fatalf("status=%d, body=%s, probes=%d, reads=%d", w.Code, w.Body, p.calls, binding.reads)
			}
		})
	}
}
