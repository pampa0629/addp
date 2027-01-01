//go:build git_scope_integration

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/addp/common/authorization"
	"github.com/addp/common/client"
	_ "github.com/addp/common/engine/plugins/git"
	"github.com/addp/common/middleware/auth"
	"github.com/addp/manager/internal/objectcontent"
	"github.com/addp/manager/internal/preview"
	"github.com/addp/manager/internal/service"
	"github.com/gin-gonic/gin"
)

// The gate passes the ordinary user's actual IAM context over an anonymous pipe.
func TestGitScopeManager(t *testing.T) {
	var setup struct {
		Meta, System string
		Identity     authorization.AuthContext
	}
	if err := json.NewDecoder(os.Stdin).Decode(&setup); err != nil {
		t.Fatal(err)
	}
	token := client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) { return "test-service", nil })
	system := client.NewSystemClient(setup.System, token)
	meta := client.NewMetaClient(setup.Meta, token)
	checks := client.NewSystemServiceClient(setup.System, nil, nil)
	svc := service.NewMetadataService(nil, system, meta, nil, nil)
	svc.SetObjectSourceReadChecker(checks)
	registry := preview.NewPreviewRegistry()
	content := objectcontent.NewObjectContentRegistry()
	objectcontent.LoadObjectContentPlugins(content, "../../plugins")
	registry.Register(preview.NewFileCatalogPreviewProvider(nil, content))
	h := NewExplorerHandler(nil, preview.NewPreviewResolver(registry, system, meta), svc, apiDownloadProtectionGate{}, nil)
	h.SetObjectPreviewChecker(checks)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if err := auth.SetAuthContextForGin(c, setup.Identity); err != nil {
			t.Error(err)
			c.AbortWithStatus(500)
			return
		}
		c.Next()
	})
	router.GET("/api/v1/manager/preview", h.Preview)
	router.GET("/api/v1/manager/storage-stream", h.StorageStream)
	server := httptest.NewServer(router)
	defer server.Close()
	if err := json.NewEncoder(os.NewFile(3, "ready")).Encode(server.URL); err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, os.Stdin)
}
