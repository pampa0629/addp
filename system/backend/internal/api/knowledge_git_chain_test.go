//go:build git_scope_integration

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	shared "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	_ "github.com/addp/common/engine/plugins/git"
	_ "github.com/addp/common/format/builtin"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/middleware"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Only the OAuth context resolver is a fixture. The route, service guards,
// repository, engine lookup, Meta RPC and Git content provider are real.
func TestGitScopeSystem(t *testing.T) {
	var setup struct {
		DSN, Meta string
		Key       []byte
		Tenant    int64
	}
	if err := json.NewDecoder(os.Stdin).Decode(&setup); err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(postgres.Open(setup.DSN), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	engines := service.NewEngineService(repository.NewEngineRepository(db), setup.Key, nil)
	meta := client.NewMetaClient(setup.Meta, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) { return "test-service", nil }))
	svc := engineaccess.NewService(engineaccess.NewRepository(db), func(e *models.Engine) bool { return e.EngineType == "git" }).WithAuthorizationFactsReader(meta)
	current := testIAMServiceActorContext("tenant", "addp-knowledge")
	tenant := strconv.FormatInt(setup.Tenant, 10)
	current.Context.TenantID = &tenant
	current.Authorization.RoleAssignments = []shared.RoleAssignment{{
		AssignmentID: "1",
		RoleKey:      "custom.executor",
		SourceType:   "manual",
		ValidFrom:    time.Now().Add(-time.Minute),
		Scope:        shared.AssignmentScope{Type: "tenant", TenantID: &tenant},
		Permissions:  []string{"system.execution_authorization.execute"},
	}}
	authentication, err := middleware.NewIAMAuthenticationMiddleware(iamActorResolver{authContext: &current})
	if err != nil {
		t.Fatal(err)
	}
	user, err := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeFirstPartyAccess, middleware.IAMTokenTypeOAuthAccess)
	if err != nil {
		t.Fatal(err)
	}
	machine, err := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeServiceAccess)
	if err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(commoni18n.I18nMiddleware())
	runtime := &IAMRuntime{Authentication: authentication, UserAccessCredential: user, ServiceCredential: machine}
	if err = registerKnowledgeGitRoutes(r.Group("/api/v1/system"), runtime, svc, engines); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(r)
	defer server.Close()
	if err = json.NewEncoder(os.NewFile(3, "ready")).Encode(server.URL); err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, os.Stdin)
}
