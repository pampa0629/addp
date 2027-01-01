package api

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/nfs"
	"github.com/addp/system/internal/engineaccess"
	"github.com/addp/system/internal/iam"
	"github.com/addp/system/internal/middleware"
	"github.com/addp/system/internal/models"
	"github.com/addp/system/internal/repository"
	"github.com/addp/system/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type knowledgeFixtureProvider struct {
	nfs.NFSPlugin
	data string
}

func (p *knowledgeFixtureProvider) OpenContent(context.Context, plugin.ConnectionInfo, plugin.EngineCatalogPath, plugin.ReadOptions) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(p.data)), nil
}

// A recorder misses net/http's switch to chunked transfer for larger responses.
// Knowledge requires the total before accepting any bytes.
func TestKnowledgeDocumentHTTPFraming(t *testing.T) {
	original, err := plugin.Get("nfs")
	if err != nil {
		t.Fatal(err)
	}
	provider := &knowledgeFixtureProvider{data: strings.Repeat("x", 64<<10)}
	plugin.Register(provider)
	t.Cleanup(func() { plugin.Register(original) })
	engines, engine := knowledgeHTTPTestEngine(t, "nfs")
	online := &KnowledgeSourceStreamHandler{
		engines: engines,
		observe: knowledgeSourceStreamObserverFunc(func(context.Context, string, engineaccess.SourceReadCheckRequest) (*engineaccess.SourceReadCheck, error) {
			return &engineaccess.SourceReadCheck{}, nil
		}),
	}
	offline := knowledgeBatchHandler{new(batchHTTPFixture), func(context.Context, *iam.ExecutionSourceReadObservation) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(provider.data)), nil
	}}
	user, err := middleware.NewIAMAuthenticationMiddleware(model3DHTTPResolver{testIAMActorContext("tenant")})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := middleware.NewIAMAuthenticationMiddleware(model3DHTTPResolver{testIAMServiceActorContext("tenant", "addp-knowledge")})
	if err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.GET("/online", user, online.Stream)
	r.POST("/offline/:id", worker, offline.Access)
	srv := httptest.NewServer(r)
	defer srv.Close()
	locator := fmt.Sprintf("addp://engine/%d/path/docs/manual.txt?type=file&item_id=1", engine.ID)
	body := fmt.Sprintf(`{"execution_id":"%s","batch_id":"%s","attempt":1,"lease_token":"%s","library_id":5,"item_id":1,"operation":"read","source_digest":"%x"}`, model3DHTTPExecution, model3DHTTPExecution, model3DHTTPLease, sha256.Sum256([]byte(provider.data)))
	for _, tc := range []struct{ name, method, path, payload string }{
		{"online", "GET", "/online?locator=" + url.QueryEscape(locator) + "&storage_ref=docs/manual.txt", ""},
		{"offline", "POST", "/offline/9", body},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), tc.method, srv.URL+tc.path, strings.NewReader(tc.payload))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer fixture")
			req.Header.Set("Accept-Encoding", "identity")
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			got, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != 200 || string(got) != provider.data {
				t.Fatalf("status=%d bytes=%d err=%v", resp.StatusCode, len(got), err)
			}
			if resp.Header.Get("Content-Length") != strconv.Itoa(len(got)) || len(resp.TransferEncoding) != 0 || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Content-Range") != "" {
				t.Fatalf("length=%d encoding=%v cache=%q", resp.ContentLength, resp.TransferEncoding, resp.Header.Get("Cache-Control"))
			}
		})
	}
}

func knowledgeHTTPTestEngine(t *testing.T, engineType string) (*service.EngineService, models.Engine) {
	t.Helper()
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
	engine := models.Engine{TenantID: &tenant, Name: "document", EngineType: engineType, EngineOrigin: "general", Version: 1, LifecycleState: models.EngineLifecycleActive}
	if err := db.Create(&engine).Error; err != nil {
		t.Fatal(err)
	}
	return service.NewEngineService(repository.NewEngineRepository(db), nil, nil), engine
}
