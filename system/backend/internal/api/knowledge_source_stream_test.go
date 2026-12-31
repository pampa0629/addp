package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	commonapi "github.com/addp/common/api"
	shared "github.com/addp/common/authorization"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/middleware"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
)

func TestRespondKnowledgeSourceStreamObservationErrorPreservesRequestCode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/system/knowledge/source-stream", func(c *gin.Context) {
		respondKnowledgeSourceStreamObservationError(c, commonapi.ErrForbidden)
	})
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/knowledge/source-stream", nil)
	router.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
	var payload struct {
		ErrorCode string `json:"error_code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.ErrorCode != knowledgeSourceAuthorizationRequiredCode {
		t.Fatalf("error_code = %q, want %q", payload.ErrorCode, knowledgeSourceAuthorizationRequiredCode)
	}
}

func TestRespondKnowledgeSourceStreamObservationErrorPreservesRequestCodeOnHEAD(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.HEAD("/api/v1/system/knowledge/source-stream", func(c *gin.Context) {
		respondKnowledgeSourceStreamObservationError(c, commonapi.ErrForbidden)
	})
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodHead, "/api/v1/system/knowledge/source-stream", nil)
	router.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusForbidden)
	}
	if got := recorder.Header().Get("X-ADDP-Error-Code"); got != knowledgeSourceAuthorizationRequiredCode {
		t.Fatalf("X-ADDP-Error-Code = %q, want %q", got, knowledgeSourceAuthorizationRequiredCode)
	}
}

func TestRespondKnowledgeSourceStreamObservationErrorKeepsUnavailableMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/system/knowledge/source-stream", func(c *gin.Context) {
		respondKnowledgeSourceStreamObservationError(c, errors.New("upstream unavailable"))
	})
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/knowledge/source-stream", nil)
	router.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
}

func TestRespondKnowledgeSourceUnavailableUsesStableServiceError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/system/knowledge/source-stream", func(c *gin.Context) {
		respondKnowledgeSourceUnavailable(c)
	})
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/knowledge/source-stream", nil)
	router.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
	var payload struct {
		ErrorCode string `json:"error_code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.ErrorCode != knowledgeSourceUnavailableCode {
		t.Fatalf("error_code = %q, want %q", payload.ErrorCode, knowledgeSourceUnavailableCode)
	}
}

func TestRespondKnowledgeSourceResultTooLargeUsesStableResultError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/system/knowledge/source-stream", func(c *gin.Context) {
		respondKnowledgeSourceResultTooLarge(c)
	})
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/knowledge/source-stream", nil)
	router.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusRequestEntityTooLarge)
	}
	var payload struct {
		ErrorCode string `json:"error_code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.ErrorCode != knowledgeSourceResultTooLargeCode {
		t.Fatalf("error_code = %q, want %q", payload.ErrorCode, knowledgeSourceResultTooLargeCode)
	}
}

func TestKnowledgeSourceStreamUsesCatalogPermissionBeforeSourceGrant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	projection := testIAMActorContext("tenant")
	projection.Authorization.RoleAssignments = []shared.RoleAssignment{{
		AssignmentID: "1",
		RoleKey:      "custom.catalog",
		SourceType:   "manual",
		ValidFrom:    time.Now().Add(-time.Minute),
		Scope:        shared.AssignmentScope{Type: "tenant", TenantID: projection.Context.TenantID},
		Permissions:  []string{engineaccess.MetaCatalogReadPermission},
	}}
	authentication, err := middleware.NewIAMAuthenticationMiddleware(iamActorResolver{authContext: &projection})
	if err != nil {
		t.Fatal(err)
	}
	credential, err := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeFirstPartyAccess, middleware.IAMTokenTypeOAuthAccess)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	handler := &KnowledgeSourceStreamHandler{
		observe: knowledgeSourceStreamObserverFunc(func(context.Context, string, engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error) {
			return nil, commonapi.ErrForbidden
		}),
		engines: &service.EngineService{},
	}
	if err := RegisterKnowledgeSourceStreamRoutes(router.Group("/api/v1/system"), &IAMRuntime{Authentication: authentication, UserAccessCredential: credential}, handler); err != nil {
		t.Fatal(err)
	}
	response := engineDelegationTestRequest(t, router, http.MethodGet,
		"/api/v1/system/knowledge/source-stream?locator="+url.QueryEscape("addp://engine/39/path/docs/manual.pdf?type=file&item_id=49855")+"&storage_ref=docs/manual.pdf", nil,
		http.StatusForbidden)
	var payload struct {
		ErrorCode string `json:"error_code"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ErrorCode != knowledgeSourceAuthorizationRequiredCode {
		t.Fatalf("error_code = %q, want %q", payload.ErrorCode, knowledgeSourceAuthorizationRequiredCode)
	}
}

func TestKnowledgeSourceCheckUsesSameStableRequestCode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	projection := testIAMActorContext("tenant")
	projection.Authorization.RoleAssignments = []shared.RoleAssignment{{
		AssignmentID: "1",
		RoleKey:      "custom.catalog",
		SourceType:   "manual",
		ValidFrom:    time.Now().Add(-time.Minute),
		Scope:        shared.AssignmentScope{Type: "tenant", TenantID: projection.Context.TenantID},
		Permissions:  []string{engineaccess.MetaCatalogReadPermission},
	}}
	authentication, err := middleware.NewIAMAuthenticationMiddleware(iamActorResolver{authContext: &projection})
	if err != nil {
		t.Fatal(err)
	}
	credential, err := middleware.NewIAMCredentialGuard(middleware.IAMTokenTypeFirstPartyAccess, middleware.IAMTokenTypeOAuthAccess)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	handler := &KnowledgeSourceStreamHandler{
		observe: knowledgeSourceStreamObserverFunc(func(context.Context, string, engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error) {
			return nil, commonapi.ErrForbidden
		}),
		engines: &service.EngineService{},
	}
	if err := RegisterKnowledgeSourceStreamRoutes(router.Group("/api/v1/system"), &IAMRuntime{Authentication: authentication, UserAccessCredential: credential}, handler); err != nil {
		t.Fatal(err)
	}
	response := engineDelegationTestRequest(t, router, http.MethodHead,
		"/api/v1/system/knowledge/source-stream?locator="+url.QueryEscape("addp://engine/39/path/docs/manual.pdf?type=file&item_id=49855")+"&storage_ref=docs/manual.pdf", nil,
		http.StatusForbidden)
	var payload struct {
		ErrorCode string `json:"error_code"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ErrorCode != knowledgeSourceAuthorizationRequiredCode {
		t.Fatalf("error_code = %q, want %q", payload.ErrorCode, knowledgeSourceAuthorizationRequiredCode)
	}
}

type knowledgeSourceStreamObserverFunc func(context.Context, string, engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error)

func (f knowledgeSourceStreamObserverFunc) ObserveCurrentSourceRead(ctx context.Context, credential string, request engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error) {
	return f(ctx, credential, request)
}

func TestKnowledgeSourceStreamRejectsUnsupportedResourceType(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := &KnowledgeSourceStreamHandler{
		observe: knowledgeSourceStreamObserverFunc(func(context.Context, string, engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error) {
			t.Fatal("source authorization must not run for unsupported resource")
			return nil, nil
		}),
		engines: &service.EngineService{},
	}
	router.GET("/api/v1/system/knowledge/source-stream", handler.Stream)
	req := httptest.NewRequest("GET", "/api/v1/system/knowledge/source-stream?locator=addp://engine/1/path/public/users?type=table&storage_ref=public/users", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	if recorder.Code != 403 {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
}

func TestKnowledgeSourceStreamRejectsStorageReferenceMismatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handler := &KnowledgeSourceStreamHandler{
		observe: knowledgeSourceStreamObserverFunc(func(context.Context, string, engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error) {
			t.Fatal("source authorization must not run for mismatched reference")
			return nil, nil
		}),
		engines: &service.EngineService{},
	}
	router.GET("/api/v1/system/knowledge/source-stream", handler.Stream)
	req := httptest.NewRequest("GET", "/api/v1/system/knowledge/source-stream?locator=addp://engine/1/path/docs/file.txt?type=file&storage_ref=docs/other.txt", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	if recorder.Code != 403 {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
}
