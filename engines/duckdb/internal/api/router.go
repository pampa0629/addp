package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	commonapi "github.com/addp/common/api"
	"github.com/addp/common/buildinfo"
	commonclient "github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	authmiddleware "github.com/addp/common/middleware/auth"
	commoni18n "github.com/addp/common/middleware/i18n"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/engines/duckdb/internal/runtime"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type RouterConfig struct {
	SystemURL        string
	AllowedCallerIDs map[string]struct{}
}

func NewRouter(cfg RouterConfig, executor *runtime.Executor) (*gin.Engine, error) {
	authn, err := authmiddleware.NewMiddleware(authmiddleware.MiddlewareConfig{SystemURL: cfg.SystemURL})
	if err != nil {
		return nil, err
	}
	router := modulelifecycle.NewRouter()
	router.Use(commoni18n.I18nMiddleware())
	router.GET("/health", func(c *gin.Context) { c.JSON(http.StatusOK, buildinfo.Health("duckdb")) })
	router.POST("/api/v1/iceberg/pages", authn, func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		auth, ok := authmiddleware.AuthContextFromGin(c)
		tenant, hasTenant := authmiddleware.TenantIDFromGin(c)
		if !ok || !hasTenant || auth.Principal.Type != "service_principal" || auth.Client.ClientID == nil || (*auth.Client.ClientID != "addp-manager" && *auth.Client.ClientID != "addp-develop") {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		var request commonclient.IcebergPageRequest
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 512<<10)
		if c.Request.URL.RawQuery != "" || commonapi.BindOptionalJSONStrict(c, &request) != nil || request.Limit < 1 || request.Limit > 2000 || request.Offset < 0 {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		result, err := executor.ReadIcebergPage(c.Request.Context(), uint(tenant), *auth.Client.ClientID, request)
		if err != nil {
			if errors.Is(err, commonclient.ErrManagerPreviewReadDenied) {
				c.AbortWithStatus(http.StatusForbidden)
			} else if errors.Is(err, commonclient.ErrIcebergReadChanged) {
				c.AbortWithStatus(http.StatusConflict)
			} else {
				c.AbortWithStatus(http.StatusServiceUnavailable)
			}
			return
		}
		result.Query.Rows, err = datatype.QueryRowsForJSON(result.Query.Fields, result.Query.Rows)
		if err != nil {
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		c.JSON(http.StatusOK, result)
	})
	queries := router.Group("/api/v1/queries", authn)
	sessions := &querySessions{entries: make(map[string]*querySession)}
	queries.Use(func(c *gin.Context) {
		authContext, ok := authmiddleware.AuthContextFromGin(c)
		if !ok || authContext.Principal.Type != "service_principal" || authContext.Client.ClientID == nil {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "service principal is required"})
			return
		}
		if _, allowed := cfg.AllowedCallerIDs[*authContext.Client.ClientID]; !allowed {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "caller is not allowed to invoke DuckDB runtime"})
			return
		}
		tenantIDValue, ok := authmiddleware.TenantIDFromGin(c)
		if !ok {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "tenant runtime context is required"})
			return
		}
		c.Set("duckdb.query.owner", queryOwner{tenantID: uint(tenantIDValue), principal: authContext.Principal.ID, client: *authContext.Client.ClientID})
		c.Next()
	})
	queries.POST("", func(c *gin.Context) {
		owner := c.MustGet("duckdb.query.owner").(queryOwner)
		var body plugin.FederatedQueryRequest
		decoder := json.NewDecoder(c.Request.Body)
		decoder.DisallowUnknownFields()
		decoder.UseNumber()
		if err := decoder.Decode(&body); err != nil || decoder.Decode(new(interface{})) != io.EOF || uuid.Validate(body.ExecutionID) != nil ||
			!canonicalID(body.ExecutionAuthorizationID) || len(body.SourceEngineIDs) == 0 || strings.TrimSpace(body.Query) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid federated query request"})
			return
		}
		body.Language = strings.ToLower(strings.TrimSpace(body.Language))
		prepared, err := executor.Prepare(c.Request.Context(), owner.tenantID, body)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.ErrorMessage(c, err)})
			return
		}
		id := uuid.NewString()
		facts := prepared.Facts
		facts.QueryID = id
		sessions.add(id, owner, prepared)
		c.JSON(http.StatusOK, facts)
	})
	queries.DELETE("/:id", func(c *gin.Context) {
		sessions.release(c.Param("id"), c.MustGet("duckdb.query.owner").(queryOwner))
		c.Status(http.StatusNoContent)
	})
	queries.POST("/:id/execute", func(c *gin.Context) {
		id := c.Param("id")
		owner := c.MustGet("duckdb.query.owner").(queryOwner)
		session, ctx, ok := sessions.take(c.Request.Context(), id, owner)
		if !ok {
			c.Status(http.StatusNotFound)
			return
		}
		defer sessions.finish(id, session)
		result, err := session.plan.Execute(ctx)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": commoni18n.ErrorMessage(c, err)})
			return
		}
		rows, err := datatype.QueryRowsForJSON(result.Fields, result.Rows)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": commoni18n.T(c, "engine.query_runtime.output_invalid")})
			return
		}
		c.JSON(http.StatusOK, gin.H{"columns": result.Columns, "fields": result.Fields, "rows": rows})
	})
	return router, nil
}

func canonicalID(value string) bool {
	parsed, err := strconv.ParseUint(value, 10, 64)
	return err == nil && parsed > 0 && strconv.FormatUint(parsed, 10) == value
}

// A prepared connection is owned by the caller and tenant that opened it.
// The executor owns disposal after take. Before take, release owns disposal.
type queryOwner struct {
	tenantID          uint
	principal, client string
}
type querySession struct {
	owner  queryOwner
	plan   *runtime.PreparedQuery
	timer  *time.Timer
	cancel context.CancelFunc
}
type querySessions struct {
	mu      sync.Mutex
	entries map[string]*querySession
}

func (s *querySessions) add(id string, owner queryOwner, plan *runtime.PreparedQuery) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := &querySession{owner: owner, plan: plan}
	s.entries[id] = entry
	entry.timer = time.AfterFunc(time.Until(plan.Deadline), func() { s.release(id, owner) })
}

func (s *querySessions) take(ctx context.Context, id string, owner queryOwner) (*querySession, context.Context, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.entries[id]
	if entry == nil || entry.owner != owner || entry.cancel != nil || !time.Now().Before(entry.plan.Deadline) {
		return nil, nil, false
	}
	execution, cancel := context.WithDeadline(ctx, entry.plan.Deadline)
	entry.cancel = cancel
	return entry, execution, true
}

func (s *querySessions) release(id string, owner queryOwner) {
	s.mu.Lock()
	entry := s.entries[id]
	if entry == nil || entry.owner != owner {
		s.mu.Unlock()
		return
	}
	delete(s.entries, id)
	entry.timer.Stop()
	if entry.cancel != nil {
		entry.cancel()
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	entry.plan.Close()
}

func (s *querySessions) finish(id string, entry *querySession) {
	s.mu.Lock()
	delete(s.entries, id)
	entry.timer.Stop()
	entry.cancel()
	s.mu.Unlock()
	entry.plan.Close()
}
