package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	commonauth "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	sharedauth "github.com/addp/common/middleware/auth"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/secretcipher"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type claimedCDCTargetLookup func(context.Context, uint, uint, client.CDCApplyClaim) (*client.ApprovedCDCTarget, error)

func (f claimedCDCTargetLookup) ReadClaimedCDCTarget(ctx context.Context, tenant, task uint, claim client.CDCApplyClaim) (*client.ApprovedCDCTarget, error) {
	return f(ctx, tenant, task, claim)
}

func TestCDCTargetConnectionRequiresWorkerAndCurrentClaim(t *testing.T) {
	const worker = "addp-transfer-continuous-worker"
	const permission = "system.transfer_cdc_target_connection.read"
	const marker = "private database fixture value"
	claim := client.CDCApplyClaim{
		ExecutionID: "9d1e190a-283f-4fb2-8373-83741fe2d0e3",
		ClaimProof:  "41f9a93f-1616-4eca-9d11-41f414affc16",
	}
	payload, err := json.Marshal(claim)
	if err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(&models.Engine{}); err != nil {
		t.Fatal(err)
	}
	tenant := uint(3)
	key := []byte("0123456789abcdef0123456789abcdef")
	password, err := secretcipher.Encrypt(marker, key)
	if err != nil {
		t.Fatal(err)
	}
	engine := models.Engine{
		TenantID: &tenant, Name: "CDC target fixture", EngineType: "postgresql", EngineOrigin: "general",
		Version: 2, LifecycleState: models.EngineLifecycleActive, ConnectionStatus: "online",
		ConnectionInfo: commonmodels.ConnectionInfo{"host": "postgres", "password": password},
	}
	if err := db.Create(&engine).Error; err != nil {
		t.Fatal(err)
	}
	expires := time.Now().UTC().Add(time.Hour)
	for _, tc := range []struct {
		name       string
		clientID   string
		permission bool
		ownerError error
		denialRead int
		oldEngine  bool
		mysql      bool
		noCapture  bool
		changed    bool
		status     int
		reads      int
	}{
		{name: "approved", clientID: worker, permission: true, status: 200, reads: 2},
		{name: "MySQL missing registration identity", clientID: worker, permission: true, mysql: true, status: 503, reads: 1},
		{name: "MySQL missing capture", clientID: worker, permission: true, mysql: true, noCapture: true, status: 403, reads: 1},
		{name: "backend identity", clientID: "addp-transfer", permission: true, status: 403},
		{name: "worker without role", clientID: worker, status: 403},
		{name: "owner denied", clientID: worker, permission: true, ownerError: &client.TenantAPIError{StatusCode: 403}, denialRead: 1, status: 403, reads: 1},
		{name: "revoked during lookup", clientID: worker, permission: true, ownerError: &client.TenantAPIError{StatusCode: 403}, denialRead: 2, status: 403, reads: 2},
		{name: "owner unavailable", clientID: worker, permission: true, ownerError: errors.New(marker), denialRead: 1, status: 503, reads: 1},
		{name: "engine revision changed", clientID: worker, permission: true, oldEngine: true, status: 409, reads: 1},
		{name: "approval changed", clientID: worker, permission: true, changed: true, status: 409, reads: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.mysql {
				if err := db.Model(&models.Engine{}).Where("id = ?", engine.ID).Update("engine_type", "mysql").Error; err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := db.Model(&models.Engine{}).Where("id = ?", engine.ID).Update("engine_type", "postgresql").Error; err != nil {
						t.Error(err)
					}
				})
			}
			h := NewEngineHandler(service.NewEngineService(repository.NewEngineRepository(db), key, nil))
			reads := 0
			h.claimedCDCTargets = claimedCDCTargetLookup(func(_ context.Context, tenantID, taskID uint, got client.CDCApplyClaim) (*client.ApprovedCDCTarget, error) {
				reads++
				if tenantID != tenant || taskID != 17 || got != claim {
					t.Fatalf("claim facts do not match")
				}
				if tc.denialRead == reads {
					return nil, tc.ownerError
				}
				approval := &client.ApprovedCDCTarget{
					TenantID: tenantID, TaskID: taskID, EngineID: engine.ID, EngineVersion: engine.Version,
					Namespace: "public", Table: "orders", Revision: 1, HasCapture: !tc.noCapture, ExpiresAt: expires,
				}
				if tc.oldEngine {
					approval.EngineVersion--
				}
				if tc.changed && reads == 2 {
					approval.Revision++
				}
				return approval, nil
			})
			router := gin.New()
			router.Use(func(c *gin.Context) {
				facts := testIAMServiceActorContext("tenant", tc.clientID)
				if tc.permission {
					facts.Authorization.RoleAssignments = []commonauth.RoleAssignment{{
						AssignmentID: "1", RoleKey: "tenant.transfer_continuous_worker_runtime", SourceType: "bootstrap",
						ValidFrom: time.Now().Add(-time.Minute), Scope: commonauth.AssignmentScope{Type: "tenant", TenantID: facts.Context.TenantID},
						Permissions: []string{permission},
					}}
				}
				if err := sharedauth.SetAuthContextForGin(c, facts); err != nil {
					t.Fatal(err)
				}
				c.Next()
			})
			router.POST("/tasks/:id", sharedauth.MustNewServiceClientGuard(worker), sharedauth.MustNewPermissionGuard(permission), h.ReadCDCTargetConnection)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/tasks/17", strings.NewReader(string(payload))))
			if w.Code != tc.status || reads != tc.reads {
				t.Fatalf("status=%d reads=%d, want %d and %d", w.Code, reads, tc.status, tc.reads)
			}
			if tc.status != 200 {
				if strings.Contains(w.Body.String(), marker) || strings.Contains(w.Body.String(), claim.ClaimProof) {
					t.Fatal("error leaked connection information or proof")
				}
				return
			}
			var result client.CDCTargetConnection
			if w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &result) != nil ||
				result.EngineID != engine.ID || result.EngineVersion != engine.Version ||
				result.Namespace != "public" || result.Table != "orders" || result.ConnectionInfo["password"] != marker ||
				strings.Contains(w.Body.String(), claim.ClaimProof) {
				t.Fatal("response did not bind the private connection to the approved target")
			}
		})
	}
}
