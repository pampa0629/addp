package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	commonauth "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/engine/plugin"
	_ "github.com/addp/common/engine/plugins/nfs"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/service/internal/config"
	"github.com/addp/service/internal/protection"
	"github.com/addp/service/internal/service"
)

func TestMapPublicationAndCurrentAuthorization(t *testing.T) {
	for _, test := range []struct {
		name, srs, bbox, bounds, geographic string
	}{
		{"geographic", "EPSG:4326", "114,38,119,42", `minx="114" miny="38" maxx="119" maxy="42"`, `<LatLonBoundingBox minx="114" miny="38" maxx="119" maxy="42"/>`},
		{"projected", "EPSG:3857", "100000,200000,110000,210000", `minx="100000" miny="200000" maxx="110000" maxy="210000"`, `<LatLonBoundingBox minx="1" miny="2" maxx="1.2" maxy="2.2"/>`},
		{"local planar", "EPSG:0", "48,-7668,8959,-56", `minx="48" miny="-7668" maxx="8959" maxy="-56"`, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			testMapPublicationAndCurrentAuthorization(t, test.srs, test.bbox, test.bounds, test.geographic)
		})
	}
}

func testMapPublicationAndCurrentAuthorization(t *testing.T, srs, bbox, bounds, geographic string) {
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	iServer := newMapIServerFixture(t, raster.Bytes(), srs, bbox, bounds, geographic)
	defer iServer.Close()
	db := tileProtocolTestDB(t)
	if err := db.Exec(`CREATE TABLE service.map_services (id INTEGER PRIMARY KEY, tenant_id INTEGER, name TEXT UNIQUE, title TEXT,
		serving_engine_id INTEGER, workspace_item_id INTEGER, map_name TEXT, publisher_id INTEGER, remote_name TEXT DEFAULT '',
		workspace_path TEXT DEFAULT '', targets JSON, published BOOLEAN DEFAULT FALSE, offline BOOLEAN NOT NULL DEFAULT FALSE)`).Error; err != nil {
		t.Fatal(err)
	}
	store, err := projectionstore.Migrate(db, "service", "service", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyBatch(t.Context(), 7, "", &dataprotection.ProjectionChangesResponse{
		SchemaVersion: dataprotection.ProjectionChangesSchemaV1,
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var grant atomic.Bool
	grant.Store(true)
	var checked atomic.Int32
	connection := plugin.ConnectionInfo{"base_url": iServer.URL + "/iserver", "user": "publisher", "password": "fixture", "publication_role": "private", "nfs_engine_id": "12", "workspace_root": "/readonly"}
	system := mapAuthorityFixture(t, connection, &grant, &checked)
	defer system.Close()
	tenantClient := client.NewSystemServiceClient(system.URL, apiRoleTestTokens{}, system.Client())
	meta := client.NewMetaClient(system.URL, apiRoleTestTokens{})
	maps := service.NewMapService(db, tenantClient, meta, protection.NewGate(store), "https://publish.example.test")
	cfg := &config.Config{}
	cfg.SystemServiceURL = system.URL
	router := SetupRouter(cfg, db, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, maps, modulelifecycle.NewStandalone("service"))
	call := func(method, path, token, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		if resp.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, resp.Code, want, resp.Body.String())
		}
		return resp
	}
	const draft = `{"name":"china","title":"China","serving_engine_id":8,"workspace_item_id":9,"map_name":"China"}`
	const publisherToken = "addp_at_publisher"
	const offlineEndpoint = "/api/v1/service/maps/1/offline"
	const endpoint = "/wms/china"
	for _, name := range []string{"", "iserver服务测试", "China", "1china", "map_1", strings.Repeat("a", 64)} {
		body := strings.Replace(draft, `"china"`, `"`+name+`"`, 1)
		resp := call("POST", "/api/v1/service/maps", publisherToken, body, 400)
		if !strings.Contains(resp.Body.String(), "服务名称") {
			t.Fatalf("incorrect error for service name %q: %s", name, resp.Body.String())
		}
	}
	call("POST", "/api/v1/service/maps", publisherToken, draft, 201)
	call("POST", offlineEndpoint, publisherToken, "", 409)
	call("POST", "/api/v1/service/maps/1/publish", "addp_at_viewer", "", 403)
	query := "?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetMap&LAYERS=map&STYLES=&SRS=" + srs + "&BBOX=" + bbox + "&WIDTH=2&HEIGHT=3&FORMAT=image/png"
	call("GET", endpoint+query, publisherToken, "", 404)
	resp := call("POST", "/api/v1/service/maps/1/publish", publisherToken, "", 200)
	var public mapServiceDTO
	if err := json.Unmarshal(resp.Body.Bytes(), &public); err != nil || public.URL != "https://publish.example.test"+endpoint {
		t.Fatal("publish did not return the stable gateway URL")
	}
	capabilities := call("GET", endpoint+"?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetCapabilities", publisherToken, "", 200).Body.String()
	if strings.Count(capabilities, "<Layer") != 1 || !strings.Contains(capabilities, "https://publish.example.test"+endpoint) || strings.Contains(capabilities, iServer.URL) {
		t.Fatal("capabilities exposed an upstream address or the layer hierarchy")
	}
	if !strings.Contains(capabilities, "<SRS>"+srs+"</SRS>") ||
		!strings.Contains(capabilities, `<BoundingBox SRS="`+srs+`" `+bounds+`/>`) ||
		strings.Count(capabilities, "<SRS>") != 1 ||
		strings.Contains(capabilities, "LatLonBoundingBox") != (geographic != "") {
		t.Fatalf("incorrect coordinate capabilities: %s", capabilities)
	}
	call("GET", endpoint+query, "", "", 401)
	call("GET", endpoint+query, "addp_at_viewer", "", 403)
	before := call("GET", endpoint+query, publisherToken, "", 200).Body.Bytes()
	grant.Store(false)
	call("GET", endpoint+query, publisherToken, "", 403)
	grant.Store(true)
	after := call("GET", endpoint+query, publisherToken, "", 200).Body.Bytes()
	if !bytes.Equal(before, raster.Bytes()) || !bytes.Equal(after, before) || checked.Load() != 5 {
		t.Fatal("stable WMS address did not recheck current grants")
	}
	call("GET", endpoint+strings.Replace(query, "LAYERS=map", "LAYERS=0.1", 1), publisherToken, "", 400)
	unsupported := "EPSG:0"
	if srs == "EPSG:0" {
		unsupported = "EPSG:4326"
	}
	call("GET", endpoint+strings.Replace(query, "SRS="+srs, "SRS="+unsupported, 1), publisherToken, "", 400)
	call("POST", offlineEndpoint, "", "", 401)
	call("POST", offlineEndpoint, "addp_at_viewer", "", 403)
	call("POST", offlineEndpoint, "addp_at_other_publisher", "", 403)
	disabled := call("POST", offlineEndpoint, publisherToken, "", 200)
	var offline mapServiceDTO
	if err := json.Unmarshal(disabled.Body.Bytes(), &offline); err != nil || !offline.Published || !offline.Offline || offline.URL != public.URL {
		t.Fatal("offline did not preserve the publication and address:", disabled.Body.String())
	}
	call("POST", offlineEndpoint, publisherToken, "", 200)
	capabilitiesURL := endpoint + "?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetCapabilities"
	call("GET", capabilitiesURL, publisherToken, "", 503)
	if body := call("GET", endpoint+query, publisherToken, "", 503).Body.String(); !strings.Contains(body, "已停用") {
		t.Fatal("offline map returned the wrong error:", body)
	}
	call("GET", endpoint+query, "addp_at_viewer", "", 403)
	grant.Store(false)
	call("POST", "/api/v1/service/maps/1/publish", publisherToken, "", 403)
	call("GET", endpoint+query, publisherToken, "", 503)
	grant.Store(true)
	resumed := call("POST", "/api/v1/service/maps/1/publish", publisherToken, "", 200)
	var active mapServiceDTO
	if err := json.Unmarshal(resumed.Body.Bytes(), &active); err != nil || active.Offline || active.URL != public.URL {
		t.Fatal("resume did not restore the original address:", resumed.Body.String())
	}
	restored := call("GET", endpoint+query, publisherToken, "", 200).Body.Bytes()
	if !bytes.Equal(before, restored) {
		t.Fatal("resumed WMS returned a different PNG")
	}
}

func mapAuthorityFixture(t *testing.T, connection plugin.ConnectionInfo, grant *atomic.Bool, checked *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		write := func(value any) { _ = json.NewEncoder(w).Encode(value) }
		switch r.URL.Path {
		case "/api/v1/system/auth/context":
			facts := protocolAuthContext(7)
			permissions := []string{"service.definition.read", "service.definition.create", "service.data_read.execute"}
			switch r.Header.Get("Authorization") {
			case "Bearer addp_at_publisher":
				permissions = append(permissions, "service.definition.publish", "service.definition.offline")
			case "Bearer addp_at_other_publisher":
				facts.Principal.ID = "2"
				permissions = append(permissions, "service.definition.publish", "service.definition.offline")
			case "Bearer addp_at_viewer":
				facts.Principal.ID = "2"
			default:
				w.WriteHeader(401)
				return
			}
			slices.Sort(permissions)
			facts.Authorization.RoleAssignments = []commonauth.RoleAssignment{{
				AssignmentID: "1", RoleKey: "test.map", SourceType: "manual", ValidFrom: time.Now().Add(-time.Minute),
				Scope: commonauth.AssignmentScope{Type: "tenant", TenantID: facts.Context.TenantID}, Permissions: permissions,
			}}
			write(facts)
		case "/api/v1/system/engines/8":
			tenant := uint(7)
			write(commonmodels.Engine{ID: 8, TenantID: &tenant, EngineType: "supermap_iserver", EngineOrigin: "general", LifecycleState: "active", ConnectionStatus: "online", ConnectionInfo: commonmodels.ConnectionInfo(connection)})
		case "/api/v1/meta/items/9":
			write(commonmodels.MetaItem{ID: 9, TenantID: 7, EngineID: 12, ItemType: "file", FullName: "data/China.smwu", Attributes: map[string]any{
				"format_info": map[string]any{"smwu": map[string]any{"maps": map[string]any{"China": map[string]any{
					"direct_sources_resolved": true, "sources": map[string]any{"China": map[string]any{
						"catalog_path": "data/source.udb", "data_item_fingerprint": commonmodels.GenerateItemFingerprint(12, "data/source.udb"), "read_only": true,
					}},
				}}}},
			}})
		case "/api/v1/system/engine-access/read-checks/service-map-publish", "/api/v1/system/engine-access/read-checks/service-map-preview":
			var input struct {
				Targets []plugin.EngineCatalogPath `json:"targets"`
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || len(input.Targets) != 2 ||
				input.Targets[0].StringPath() != "data/China.smwu" || input.Targets[1].StringPath() != "data/source.udb" ||
				r.Header.Get("Authorization") != "Bearer addp_at_publisher" {
				t.Errorf("unexpected source read observation request: %s", r.URL.Path)
				w.WriteHeader(403)
				return
			}
			checked.Add(1)
			if !grant.Load() {
				w.WriteHeader(403)
				return
			}
			write(map[string]time.Time{"observed_at": time.Now()})
		default:
			t.Errorf("unexpected authority request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
}

func newMapIServerFixture(t *testing.T, raster []byte, srs, bbox, bounds, geographic string) *httptest.Server {
	t.Helper()
	if srs == "EPSG:0" {
		// iServer also emits the local meter bounds under a geographic tag.
		geographic = `<LatLonBoundingBox ` + bounds + `/>`
	}
	objects := map[string]map[string]any{}
	private := false
	const root = "/iserver"
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := func(value any) { _ = json.NewEncoder(w).Encode(value) }
		key := strings.TrimPrefix(r.URL.Path, root)
		switch key {
		case "/services/security/login.json":
			http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "fixture", Path: root})
			write(map[string]bool{"succeed": true})
			return
		case "/services/security/logout":
			w.WriteHeader(302)
			return
		}
		if _, err := r.Cookie("JSESSIONID"); err != nil {
			t.Error("missing iServer session")
			w.WriteHeader(401)
			return
		}
		switch {
		case strings.HasSuffix(key, "/authorizesetting.rjson"):
			if r.Method == http.MethodPut {
				private = true
				write(map[string]bool{"succeed": true})
				return
			}
			if private {
				write(map[string]any{"type": "PRIVATE", "permittedRoles": []string{"private"}})
			} else {
				write(map[string]string{"type": "PUBLIC"})
			}
		case strings.HasPrefix(key, "/manager/"):
			switch r.Method {
			case http.MethodGet:
				value := objects[key]
				if value == nil {
					w.WriteHeader(404)
					return
				}
				write(value)
			case http.MethodPut, http.MethodPost:
				var input map[string]any
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
					t.Error(err)
				}
				if enabled, _ := input["enabled"].(bool); strings.HasPrefix(key, "/manager/components") && enabled && !private {
					t.Error("enabled WMS before setting its ACL")
				}
				if r.Method == http.MethodPost {
					key = strings.TrimSuffix(key, ".rjson") + "/" + input["name"].(string) + ".rjson"
				}
				objects[key] = input
				write(input)
			}
		case strings.HasSuffix(key, "/wms111/China") && private:
			switch r.URL.Query().Get("REQUEST") {
			case "GetCapabilities":
				fmt.Fprintf(w, `<WMT_MS_Capabilities><Capability><Layer><SRS>%s</SRS><Layer><Name>0</Name>%s<BoundingBox SRS="%s" %s/><Layer><Name>0.1</Name></Layer></Layer></Layer></Capability></WMT_MS_Capabilities>`, srs, geographic, srs, bounds)
			case "GetMap":
				query := r.URL.Query()
				if query.Get("LAYERS") != "0" || query.Get("SRS") != srs || query.Get("BBOX") != bbox {
					t.Error("unexpected whole-map viewport", query)
				}
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(raster)
			}
		default:
			t.Errorf("unexpected upstream request %s", key)
			http.NotFound(w, r)
		}
	}))
}
