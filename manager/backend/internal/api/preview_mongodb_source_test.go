package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/mongodb"
	commonModels "github.com/addp/common/models"
	"github.com/addp/manager/internal/preview"
	managerprotection "github.com/addp/manager/internal/protection"
	"github.com/gin-gonic/gin"
)

type mongoPreviewProbe struct {
	mongodb.MongoDBPlugin
	events                 []string
	samplePath, cursorPath plugin.EngineCatalogPath
	sent                   bool
}

func (p *mongoPreviewProbe) DescribeEngineCatalogFacts(_ context.Context, _ plugin.ConnectionInfo, path plugin.EngineCatalogPath, _ plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error) {
	p.events = append(p.events, "sample")
	p.samplePath = path
	return &plugin.EngineCatalogFacts{Table: &datatype.TableInfo{Fields: []datatype.FieldInfo{{Name: "title", Type: datatype.FieldTypeString}}}}, nil
}

func (p *mongoPreviewProbe) OpenRecordReadSession(_ context.Context, _ plugin.ConnectionInfo, path plugin.EngineCatalogPath, _ plugin.RecordReadSessionOptions) (plugin.RecordReadSession, error) {
	p.events = append(p.events, "cursor")
	p.cursorPath = path
	return p, nil
}

func (p *mongoPreviewProbe) ReadBatch(context.Context, int) (*plugin.RecordBatchData, error) {
	if p.sent {
		return &plugin.RecordBatchData{}, nil
	}
	p.sent = true
	p.events = append(p.events, "read")
	return &plugin.RecordBatchData{Records: []map[string]any{{"title": "private-row"}}}, nil
}

func (p *mongoPreviewProbe) Close(context.Context) error {
	p.events = append(p.events, "close")
	return nil
}

func TestMongoCollectionPreviewAuthorization(t *testing.T) {
	previous, previousErr := plugin.Get("mongodb")
	t.Cleanup(func() {
		if previousErr == nil {
			plugin.Register(previous)
		} else {
			plugin.Unregister("mongodb")
		}
	})
	want := plugin.EngineCatalogBranchLeafPath(plugin.DynamicSchemaCatalogModel(), 9, "database", "Outdoor", "collection", "collection", "Persons.v2")
	const complete = "check sample check cursor read close check"
	for _, tc := range []struct {
		name    string
		failAt  int
		failure error
		status  int
		events  string
	}{
		{"allowed", 0, nil, 200, complete},
		{"denied before sampling", 1, client.ErrManagerPreviewReadDenied, 403, "check"},
		{"lost before cursor", 2, client.ErrManagerPreviewReadDenied, 403, "check sample check"},
		{"lost before delivery", 3, client.ErrManagerPreviewReadDenied, 403, complete},
		{"unavailable at delivery", 3, client.ErrManagerPreviewReadUnavailable, 503, complete},
		{"same name in another database", 0, nil, 404, ""},
		{"different tenant", 0, nil, 404, ""},
		{"different item", 0, nil, 404, ""},
		{"stale fingerprint", 0, nil, 404, ""},
		{"missing checker", 0, nil, 403, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &mongoPreviewProbe{}
			plugin.Register(probe)
			meta := commonModels.MetaItem{
				ID: 1, TenantID: 1, EngineID: 9, ItemType: "collection", Name: "Persons.v2",
				FullName: "Outdoor.Persons.v2", ScannedDepth: "deep",
				Attributes: map[string]any{"item": map[string]any{"data_type": "table", "layout": "single"}},
			}
			switch tc.name {
			case "same name in another database":
				meta.FullName = "Other.Persons.v2"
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
			registry.Register(preview.NewDocumentRecordSetPreviewProvider())
			resolver := preview.NewPreviewResolver(registry, apiDownloadTestSystemClient(t, 9, "mongodb"), apiDownloadTestMetaItemClient(t, string(item)))
			checks := 0
			var checker managerprotection.PreviewSourceChecker = managerprotection.PreviewSourceCheckFunc(func(_ context.Context, credential string, paths []plugin.EngineCatalogPath) error {
				checks++
				probe.events = append(probe.events, "check")
				if credential != "addp_at_preview" || len(paths) != 1 || !reflect.DeepEqual(paths[0], want) {
					t.Fatalf("wrong user or collection: %+v", paths)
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
			req := httptest.NewRequest("GET", "/preview?locator="+urlQueryEscape("addp://engine/9/path/Outdoor/Persons.v2?type=collection&item_id=1"), nil)
			req.Header.Set("Authorization", "Bearer addp_at_preview")
			router.ServeHTTP(w, req)
			if w.Code != tc.status || strings.Join(probe.events, " ") != tc.events || strings.Contains(w.Body.String(), "private-row") != (tc.status == 200) || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d events=%v body=%s", w.Code, probe.events, w.Body.String())
			}
			if strings.Contains(tc.events, "sample") && !reflect.DeepEqual(probe.samplePath, want) || strings.Contains(tc.events, "cursor") && !reflect.DeepEqual(probe.cursorPath, want) {
				t.Fatal("provider read a different collection")
			}
		})
	}
}
