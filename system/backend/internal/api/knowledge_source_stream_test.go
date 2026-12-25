package api

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
)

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
