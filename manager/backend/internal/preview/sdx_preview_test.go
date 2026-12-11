package preview

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/dataitem/authorizationfacts"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	common "github.com/addp/common/models"
	"github.com/addp/common/resourcetree"
	"github.com/addp/manager/internal/models"
)

func TestNetworkPreviewRequiresMatchingWholeItemBeforeRuntime(t *testing.T) {
	tenant := uint(2)
	root := plugin.TabularItemPath(12, "schema", "sdx", "roads")
	item := pgMetaForRead("roads")
	item.FullName = "sdx.roads"
	item.Fingerprint = common.GenerateItemFingerprint(12, item.FullName)
	item.Attributes = map[string]any{"storage": map[string]any{"schema_name": "sdx"}, "item": map[string]any{"layout": "whole"}, "type_info": map[string]any{"table": map[string]any{"native": map[string]any{"scope_format": datatype.NativeDatasetScope}}}}
	cap := plugin.EngineCapabilities{SchemaVersion: plugin.CapabilitiesSchemaVersion, EngineType: "postgresql"}
	id := uint(21)
	plugin.SetSpatialWorkspacesExtension(&cap, []plugin.SpatialWorkspaceFact{{Ecosystem: "supermap", Kind: plugin.SpatialWorkspaceSuperMapSDXPostgreSQL, State: plugin.SpatialWorkspaceStateEnabled, BackendEngineType: "postgresql", BoundRuntimeEngineID: &id}})
	raw, err := plugin.MarshalEngineCapabilities(cap)
	if err != nil {
		t.Fatal(err)
	}
	caps := common.JSONString(raw)
	req := &PreviewResolverRequest{MetaItem: item, ItemType: "table", TenantID: &tenant, Engine: &common.Engine{EngineType: "postgresql", ID: 12, Capabilities: &caps}, Locator: &resourcetree.ResourceLocator{EngineID: 12, Type: resourcetree.TypeTable, Path: []string{"sdx", "roads"}}, Pagination: &Pagination{Page: 1, PageSize: 10}}
	fact := authorizationfacts.AuthorizationFacts{EngineID: 12, SchemaVersion: authorizationfacts.AuthorizationFactsSchemaV1, ItemFingerprint: item.Fingerprint, FullName: item.FullName, ItemType: "table", BasisState: authorizationfacts.AuthorizationBasisComplete, ObservedAt: time.Now().UTC()}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hash, e := fact.ComputeBoundaryHash()
		if e != nil {
			t.Error(e)
			return
		}
		row := fact
		row.BoundaryHash = &hash
		_ = json.NewEncoder(w).Encode(authorizationfacts.AuthorizationFactsBatch{Data: []authorizationfacts.AuthorizationFactsResult{{ItemFingerprint: item.Fingerprint, Facts: &row}}})
	}))
	defer server.Close()
	r := &PreviewResolver{metaClient: client.NewMetaClient(server.URL, client.ServiceTokenProviderFunc(func(context.Context, uint) (string, error) { return "meta-service", nil }))}
	calls := 0
	deny := func(ctx context.Context, b []authorizationfacts.Binding) error {
		calls++
		if len(b) != 1 || b[0].Scope == nil || b[0].ItemFingerprint != item.Fingerprint {
			t.Fatal("not the main item")
		}
		return client.ErrManagerPreviewReadDenied
	}
	fact.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "single", NativeTarget: root}
	if _, err := r.PreviewSDX(t.Context(), req, nil, "nodes", deny); !errors.Is(err, ErrPreviewRequiresScannedMeta) || calls != 0 {
		t.Fatalf("single grant used: %v", err)
	}
	fact.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "whole", Scope: &authorizationfacts.ScopeBoundary{Format: datatype.NativeDatasetScope, RuleVersion: 1, Root: root}}
	if _, err := r.PreviewSDX(t.Context(), req, nil, "roads_node", deny); err == nil || calls != 0 {
		t.Fatal("physical child accepted")
	}
	for _, part := range []string{"", "edges", "nodes"} {
		if _, err := r.PreviewSDX(t.Context(), req, nil, part, deny); !errors.Is(err, client.ErrManagerPreviewReadDenied) {
			t.Fatalf("denial must precede SDK resolution: %v", err)
		}
	}
	if calls != 3 {
		t.Fatalf("authorization calls %d", calls)
	}

	// A scanned single table requires its own precise binding. Neither the
	// whole dataset fact nor a client-supplied network part may be used.
	item.Attributes = map[string]any{"storage": map[string]any{"schema_name": "sdx"}}
	if _, err := r.PreviewSDX(t.Context(), req, nil, "", deny); !errors.Is(err, ErrPreviewRequiresScannedMeta) || calls != 3 {
		t.Fatalf("whole dataset grant used for independent preview: %v", err)
	}
	fact.Boundary = &authorizationfacts.AuthorizationBoundary{Layout: "single", NativeTarget: root}
	if _, err := r.PreviewSDX(t.Context(), req, nil, "nodes", deny); err == nil || calls != 3 {
		t.Fatal("single table accepted network part")
	}
	denySingle := func(_ context.Context, b []authorizationfacts.Binding) error {
		calls++
		if len(b) != 1 || b[0].Scope != nil || b[0].NativeTarget.StringPath() != root.StringPath() || b[0].ItemFingerprint != item.Fingerprint {
			t.Fatal("expected exact single-table binding")
		}
		return client.ErrManagerPreviewReadDenied
	}
	if _, err := r.PreviewSDX(t.Context(), req, nil, "", denySingle); !errors.Is(err, client.ErrManagerPreviewReadDenied) || calls != 4 {
		t.Fatalf("single-table denial must precede SDK resolution: %v", err)
	}
}

type networkPageFixture struct{ reads, closed int }

func (s *networkPageFixture) ReadBatch(_ context.Context, limit int) (*plugin.BatchData, error) {
	s.reads++
	return &plugin.BatchData{Offset: 1, Rows: []map[string]any{{"label": "second"}, {"label": "next"}}}, nil
}
func (s *networkPageFixture) Close(context.Context) error { s.closed++; return nil }

func TestNetworkPreviewRechecksBeforeCursorAndReleases(t *testing.T) {
	info := &plugin.BatchData{Fields: []datatype.FieldInfo{{Name: "label"}}, Spatial: &datatype.SpatialInfo{}}
	for _, tc := range []string{"schema", "revoked", "allowed"} {
		t.Run(tc, func(t *testing.T) {
			session := new(networkPageFixture)
			q := &PreviewResolverRequest{Engine: &common.Engine{ID: 12}, Locator: &resourcetree.ResourceLocator{EngineID: 12, Type: resourcetree.TypeTable, Path: []string{"sdx", "roads"}}, Pagination: &Pagination{Page: 2, PageSize: 1}}
			q.CheckTableSchema = func(fields []datatype.FieldInfo) error {
				if tc == "schema" {
					return ErrSourceAuthorizationRequired
				}
				return nil
			}
			q.CheckDatasetRead = func(context.Context) error {
				if tc == "revoked" {
					return client.ErrManagerPreviewReadDenied
				}
				return nil
			}
			got, err := new(PreviewResolver).sdxPage(t.Context(), q, "nodes", session, info)
			if session.closed != 1 {
				t.Fatal("session leaked")
			}
			if tc != "allowed" {
				if err == nil || got != nil || session.reads != 0 {
					t.Fatal("denied read reached SDK cursor")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			v := got.Data.(*models.TablePreview)
			if !v.HasMore || len(v.Rows) != 1 || v.Rows[0]["label"] != "second" || v.DatasetPart != "nodes" || session.reads != 1 {
				t.Fatal("invalid member page")
			}
		})
	}
}
