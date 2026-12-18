package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/redis"
	commonModels "github.com/addp/common/models"
	"github.com/addp/manager/internal/preview"
	managerprotection "github.com/addp/manager/internal/protection"
	"github.com/gin-gonic/gin"
)

type redisPreviewProbe struct {
	redis.RedisPlugin
	events []string
}

func (p *redisPreviewProbe) ListKeyValues(_ context.Context, _ plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.KeyValueReadOptions) (*plugin.KeyValueDatasetPreview, error) {
	p.events = append(p.events, "list")
	return &plugin.KeyValueDatasetPreview{Keys: []plugin.KeyValueSummary{{Name: plugin.NewByteValue("private-key")}}}, nil
}
func (p *redisPreviewProbe) ReadKeyValue(_ context.Context, _ plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.KeyValueReadOptions) (*plugin.KeyValuePreview, error) {
	p.events = append(p.events, "read")
	v := plugin.NewByteValue("private-key")
	return &plugin.KeyValuePreview{Value: &v}, nil
}
func TestPreviewCatalogRedisReadAuthorization(t *testing.T) {
	previous, previousErr := plugin.Get("redis")
	t.Cleanup(func() {
		if previousErr == nil {
			plugin.Register(previous)
		} else {
			plugin.Unregister("redis")
		}
	})
	want := plugin.KeyspacePath(9)
	for _, tc := range []struct {
		name, query string
		failAt      int
		failure     error
		status      int
		events      string
	}{
		{"allowed", "", 0, nil, 200, "check list check"},
		{"prefix", "&key_prefix=abc", 0, nil, 200, "check list check"},
		{"cursor", "&key_cursor=2", 0, nil, 200, "check list check"},
		{"detail", "&key_name=k:YQ", 0, nil, 200, "check read check"},
		{"denied", "", 1, client.ErrManagerPreviewReadDenied, 403, "check"},
		{"revoked cursor", "&key_cursor=2", 1, client.ErrManagerPreviewReadDenied, 403, "check"},
		{"denied detail", "&key_name=k:YQ", 1, client.ErrManagerPreviewReadDenied, 403, "check"},
		{"lost before delivery", "&key_name=k:YQ", 2, client.ErrManagerPreviewReadDenied, 403, "check read check"},
		{"unavailable at delivery", "", 2, client.ErrManagerPreviewReadUnavailable, 503, "check list check"},
		{"different tenant", "", 0, nil, 404, ""},
		{"different item", "", 0, nil, 404, ""},
		{"stale fingerprint", "", 0, nil, 404, ""},
		{"missing checker", "", 0, nil, 403, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &redisPreviewProbe{}
			plugin.Register(probe)
			meta := commonModels.MetaItem{
				ID: 1, TenantID: 1, EngineID: 9, ItemType: "keyspace", Name: "keyspace",
				FullName: "keyspace", ScannedDepth: "deep",
				Attributes: map[string]any{"item": map[string]any{"data_type": "key_value", "layout": "single"}},
			}
			switch tc.name {
			case "different tenant":
				meta.TenantID = 2
			case "different item":
				meta.ID = 2
			}
			meta.Fingerprint = commonModels.GenerateItemFingerprint(9, meta.FullName)
			if tc.name == "stale fingerprint" {
				meta.Fingerprint = commonModels.GenerateItemFingerprint(9, "Outdoor.Other")
			}
			item, err := json.Marshal(meta)
			if err != nil {
				t.Fatal(err)
			}
			registry := preview.NewPreviewRegistry()
			registry.Register(preview.NewKeyValuePreviewProvider())
			resolver := preview.NewPreviewResolver(registry, apiDownloadTestSystemClient(t, 9, "redis"), apiDownloadTestMetaItemClient(t, string(item)))
			checks := 0
			var checker managerprotection.PreviewSourceChecker = managerprotection.PreviewSourceCheckFunc(func(_ context.Context, credential string, paths []plugin.EngineCatalogPath) error {
				checks++
				probe.events = append(probe.events, "check")
				if credential != "addp_at_preview" || len(paths) != 1 || !reflect.DeepEqual(paths[0], want) {
					t.Fatalf("wrong user or keyspace: %+v", paths)
				}
				if checks == tc.failAt {
					return tc.failure
				}
				return nil
			})
			if tc.name == "missing checker" {
				checker = nil
			}
			handler := NewExplorerHandler(nil, resolver, nil, apiDownloadProtectionGate{}, checker)
			router := gin.New()
			router.Use(func(c *gin.Context) { setTenantAuthContextForTest(c, 1, 33); c.Next() })
			router.GET("/preview", handler.Preview)
			w := httptest.NewRecorder()
			req := httptest.NewRequest("GET", "/preview?locator="+urlQueryEscape("addp://engine/9/path/keyspace?type=keyspace&item_id=1")+tc.query, nil)
			req.Header.Set("Authorization", "Bearer addp_at_preview")
			router.ServeHTTP(w, req)
			if w.Code != tc.status || strings.Join(probe.events, " ") != tc.events || strings.Contains(w.Body.String(), "private-key") != (tc.status == 200) || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d events=%v body=%s", w.Code, probe.events, w.Body.String())
			}
		})
	}
}
