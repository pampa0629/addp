package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonauth "github.com/addp/common/authorization"
	commonClient "github.com/addp/common/client"
	"github.com/addp/common/datatype"
	commonAuth "github.com/addp/common/middleware/auth"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestSQLOutputContractNullabilityAgainstPostgres(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("SERVICE_POSTGRES_TEST_DSN"))
	if dsn == "" {
		t.Skip("requires Service PostgreSQL gate")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })

	const query = `SELECT activity_id, activity_date
FROM (VALUES ('undated', NULL::date), ('dated', DATE '2026-01-02')) AS activities(activity_id, activity_date)
WHERE activity_id = ?`
	for _, id := range []string{"undated", "dated", "missing"} {
		t.Run(id, func(t *testing.T) {
			contract, err := (&ResourceCapabilityHandler{}).detectSQLOutputContract(t.Context(), db, "postgresql", query, []any{id})
			if err != nil {
				t.Fatal(err)
			}
			fields := contract.Table.Fields
			if len(fields) != 2 || fields[0].Name != "activity_id" || fields[1].Name != "activity_date" ||
				fields[1].Type != datatype.FieldTypeDate || !fields[1].Nullable {
				t.Fatalf("unexpected output contract: %+v", fields)
			}
		})
	}
}

func TestQueryOutputFieldSizeOmitsUnboundedAndUnsafeLengths(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		length    int64
		available bool
		want      int
	}{
		{name: "bounded varchar", length: 50, available: true, want: 50},
		{name: "driver does not provide length", length: 0, available: false, want: 0},
		{name: "postgres text sentinel", length: math.MaxInt64, available: true, want: 0},
		{name: "not exactly representable in JSON clients", length: maxJSONSafeInteger + 1, available: true, want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := queryOutputFieldSize(tt.length, tt.available); got != tt.want {
				t.Fatalf("queryOutputFieldSize(%d, %t) = %d, want %d", tt.length, tt.available, got, tt.want)
			}
		})
	}
}

func TestQueryOutputFieldTypeUsesPluginSQLDialect(t *testing.T) {
	t.Parallel()

	if got := queryOutputFieldType("oceanbase", "bigint"); got != datatype.FieldTypeBigInt {
		t.Fatalf("OceanBase bigint = %s, want bigint", got)
	}
}

type recordingServiceTokenProvider struct {
	tenantID atomic.Uint32
}

func (provider *recordingServiceTokenProvider) Token(_ context.Context, tenantID uint) (string, error) {
	provider.tenantID.Store(uint32(tenantID))
	return "addp_at_service_token", nil
}

func TestResourceCapabilityHandlerUsesServiceIdentityForMeta(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	metaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer addp_at_service_token" {
			t.Fatalf("Meta Authorization = %q", got)
		}
		if r.Header.Get("X-Internal-API-Key") != "" || r.Header.Get("X-Tenant-ID") != "" {
			t.Fatal("Meta request sent legacy authentication headers")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 9, "attributes": map[string]any{}})
	}))
	defer metaServer.Close()

	tokenProvider := &recordingServiceTokenProvider{}
	metaClient := commonClient.NewMetaClient(metaServer.URL, tokenProvider)
	handler := NewResourceCapabilityHandler(nil, metaClient)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if err := commonAuth.SetAuthContextForGin(c, testTenantUserAuthContext(t, 7)); err != nil {
			t.Fatal(err)
		}
		c.Next()
	})
	router.GET("/graphs/node-shapes", handler.GetGraphNodeShapes)

	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/graphs/node-shapes?engine_id=9", nil)
	request.Header.Set("Authorization", "Bearer user-token")
	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", response.Code, http.StatusOK, response.Body.String())
	}
	if got := tokenProvider.tenantID.Load(); got != 7 {
		t.Fatalf("service token tenant ID = %d, want 7", got)
	}
}

func TestResourceCapabilityHandlerUsesTenantContextForSystemEngine(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	tokenProvider := &recordingServiceTokenProvider{}
	systemServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Path; got != "/api/v1/system/engines/3" {
			t.Fatalf("System path = %q, want /api/v1/system/engines/3", got)
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer systemServer.Close()

	handler := NewResourceCapabilityHandler(commonClient.NewSystemClient(systemServer.URL, tokenProvider), nil)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if err := commonAuth.SetAuthContextForGin(c, testTenantUserAuthContext(t, 7)); err != nil {
			t.Fatal(err)
		}
		c.Next()
	})
	router.POST("/sql/output-contract", handler.GetSQLOutputContract)

	response := httptest.NewRecorder()
	request := httptest.NewRequest(
		http.MethodPost,
		"/sql/output-contract",
		bytes.NewBufferString(`{"engine_id":3,"sql":"SELECT 1"}`),
	)
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(response, request)

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d, body = %s", response.Code, http.StatusInternalServerError, response.Body.String())
	}
	if got := tokenProvider.tenantID.Load(); got != 7 {
		t.Fatalf("System service token tenant ID = %d, want 7", got)
	}
}

func TestSQLOutputContractRejectsNonReadOnlySQLBeforeEngineLookup(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	var lookups atomic.Int32
	systemServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lookups.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer systemServer.Close()

	handler := NewResourceCapabilityHandler(commonClient.NewSystemClient(systemServer.URL, nil), nil)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if err := commonAuth.SetAuthContextForGin(c, testTenantUserAuthContext(t, 7)); err != nil {
			t.Fatal(err)
		}
		c.Next()
	})
	router.POST("/sql/output-contract", handler.GetSQLOutputContract)

	for _, sql := range []string{"DROP TABLE sensitive", "SELECT 1; DROP TABLE sensitive"} {
		t.Run(sql, func(t *testing.T) {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(
				http.MethodPost,
				"/sql/output-contract",
				bytes.NewBufferString(fmt.Sprintf(`{"engine_id":3,"sql":%q}`, sql)),
			)
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(response, request)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d, body = %s", response.Code, http.StatusBadRequest, response.Body.String())
			}
		})
	}
	if got := lookups.Load(); got != 0 {
		t.Fatalf("System engine lookups = %d, want 0 for rejected SQL", got)
	}
}

func testTenantUserAuthContext(t *testing.T, tenantID uint) commonauth.AuthContext {
	t.Helper()
	now := time.Now().UTC()
	tenant := strconv.FormatUint(uint64(tenantID), 10)
	membershipID := "1"
	clientID := "addp-web"
	return commonauth.AuthContext{
		SchemaVersion: commonauth.AuthContextSchemaVersion,
		Principal:     commonauth.AuthPrincipal{Type: "user", ID: "3"},
		Context: commonauth.AuthSessionContext{
			Type: "tenant", TenantID: &tenant, TenantMembershipID: &membershipID,
		},
		Authentication: commonauth.AuthenticationFacts{
			Methods: []string{"password"}, AssuranceLevel: "aal1", AuthenticatedAt: now,
		},
		Client: commonauth.ClientConstraints{
			ClientID: &clientID, Audiences: []string{"addp.api"}, ScopeMode: "unrestricted", Scopes: []string{},
		},
		Organization: commonauth.OrganizationContext{
			Departments: []commonauth.DepartmentMembership{}, ProjectGroups: []commonauth.ProjectGroupMembership{},
		},
		Authorization: commonauth.AuthorizationFacts{
			AuthorizationVersion: "1", RoleAssignments: []commonauth.RoleAssignment{},
		},
		Token: commonauth.TokenFacts{
			Type: "first_party_access_token", IssuedAt: now, ExpiresAt: now.Add(time.Hour),
		},
	}
}
