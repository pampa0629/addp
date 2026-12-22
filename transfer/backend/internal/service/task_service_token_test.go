package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/transfer/internal/config"
)

func TestTaskServiceSharesProcessTenantToken(t *testing.T) {
	var issues, reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/system/oauth/token":
			if r.FormValue("tenant_id") != "4" {
				t.Error("wrong tenant")
			}
			fmt.Fprintf(w, `{"access_token":"addp_at_test%d","token_type":"Bearer","expires_in":300}`, issues.Add(1))
		case "/api/v1/meta/items/8":
			reads.Add(1)
			if r.Header.Get("Authorization") != "Bearer addp_at_test1" {
				t.Error("second source issued another token")
			}
			fmt.Fprint(w, `{"id":8}`)
		default:
			t.Error("unexpected request")
		}
	}))
	defer server.Close()
	cfg := &config.Config{MetaServiceURL: server.URL, ServiceClientSecret: strings.Repeat("x", 32)}
	cfg.SystemServiceURL = server.URL
	source, err := client.NewOAuthServiceTokenSource(cfg.SystemServiceURL, "addp-transfer", cfg.ServiceClientSecret, nil)
	if err != nil {
		t.Fatal(err)
	}
	processMeta := client.NewMetaClient(cfg.MetaServiceURL, source)
	tasks := NewTaskService(nil, nil, cfg)
	tasks.SetMetaClient(processMeta)
	for _, meta := range []*client.MetaClient{processMeta, tasks.metaClient} {
		if _, err := meta.WithTenantID(4).GetItemByID(t.Context(), 8); err != nil {
			t.Fatal(err)
		}
	}
	if issues.Load() != 1 || reads.Load() != 2 {
		t.Fatalf("exchanges=%d reads=%d", issues.Load(), reads.Load())
	}
}
