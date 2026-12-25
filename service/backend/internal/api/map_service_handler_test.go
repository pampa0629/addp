package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	commonauth "github.com/addp/common/authorization"
	"github.com/addp/common/client"
	"github.com/addp/common/dataprotection"
	"github.com/addp/common/dataprotection/projectionstore"
	"github.com/addp/common/engine/plugin"
	geo "github.com/addp/common/engine/plugins/geoserver"
	_ "github.com/addp/common/engine/plugins/nfs"
	_ "github.com/addp/common/engine/plugins/postgresql"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/common/modulelifecycle"
	"github.com/addp/service/internal/config"
	"github.com/addp/service/internal/models"
	"github.com/addp/service/internal/postgis"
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
			testMapPublicationAndCurrentAuthorization(t, test.srs, test.bbox, test.bounds, test.geographic, "supermap_iserver", false)
		})
	}
}

func TestMapConsumerImpactIsStableAndPublic(t *testing.T) {
	item := models.MapService{MapDefinition: models.MapDefinition{ServingEngineID: 8, SourceItemID: 53, MapName: "railway"}}
	first := mapConsumerImpact(item)
	second := mapConsumerImpact(item)
	if first != second || first.ContractFingerprint == "" || !first.AddressStable || !first.OfflineTemporarilyUnavailable || !first.SourceGrantRevocationStopsMap {
		t.Fatalf("unexpected map consumer impact: first=%+v second=%+v", first, second)
	}
	if first.TitleChangeAffectsConsumers {
		t.Fatal("title changes must not be reported as changing the WMS address or layer contract")
	}
}

func TestGeoServerMapPublicationAndCurrentAuthorization(t *testing.T) {
	for _, fixture := range []struct {
		name   string
		native bool
	}{{"existing project layer", true}, {"new private layer", false}} {
		t.Run(fixture.name, func(t *testing.T) {
			testMapPublicationAndCurrentAuthorization(t, "EPSG:4326", "114,38,119,42", `minx="114" miny="38" maxx="119" maxy="42"`, `<LatLonBoundingBox minx="114" miny="38" maxx="119" maxy="42"/>`, geo.Type, fixture.native)
		})
	}
}

func TestMapServerPublicationAndCurrentAuthorization(t *testing.T) {
	testMapPublicationAndCurrentAuthorization(t, "EPSG:4326", "114,38,119,42", `minx="114" miny="38" maxx="119" maxy="42"`,
		`<LatLonBoundingBox minx="114" miny="38" maxx="119" maxy="42"/>`, "mapserver", false)
}

const mapServerToken = "mapserver-fixture-token-0123456789"

func testMapPublicationAndCurrentAuthorization(t *testing.T, srs, bbox, bounds, geographic, engineType string, nativeLayer bool) {
	useGeoServer, useMapServer := engineType == geo.Type, engineType == "mapserver"
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	var upstream *httptest.Server
	var publicGeoServer, publicMapServer, revokeOnRender atomic.Bool
	var personal, sourceGrant atomic.Bool
	grant := &sourceGrant
	var tableRead atomic.Int32
	var mapServerConfig service.MapServerConfig
	var reboundGeoServer, changedReader, layerCreated, blockedGeoServerLayer, activated atomic.Bool
	onRender := func() {
		if revokeOnRender.Swap(false) {
			grant.Store(false)
		}
	}
	if useGeoServer {
		upstream = newMapGeoServerFixture(t, raster.Bytes(), bounds, geographic, &publicGeoServer, &reboundGeoServer, &changedReader, &layerCreated, &blockedGeoServerLayer, &activated, nativeLayer, onRender)
	} else if useMapServer {
		mapServerConfig.Directory = t.TempDir()
		upstream = newMapServerFixture(t, mapServerConfig.Directory, bounds, geographic, &publicMapServer, onRender)
	} else {
		upstream = newMapIServerFixture(t, raster.Bytes(), srs, bbox, bounds, geographic, onRender)
	}
	defer upstream.Close()
	db := tileProtocolTestDB(t)
	db.Config.TranslateError = true
	if err := db.Exec(`CREATE TABLE service.map_services (version INTEGER NOT NULL DEFAULT 1, source_revision TEXT DEFAULT '', id INTEGER PRIMARY KEY, tenant_id INTEGER, name TEXT UNIQUE, title TEXT,
		serving_engine_id INTEGER, source_item_id INTEGER, map_name TEXT, created_by INTEGER DEFAULT 0, owner_membership_id INTEGER DEFAULT 0, publisher_id INTEGER, remote_name TEXT DEFAULT '',
		workspace_path TEXT DEFAULT '', targets JSON, published BOOLEAN DEFAULT FALSE, offline BOOLEAN NOT NULL DEFAULT FALSE, upstream_store TEXT NOT NULL DEFAULT '')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.MapAccessRule{}, &models.ApplicationManager{}, &models.ServiceManager{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE service.protection_reads(read_id TEXT PRIMARY KEY,tenant_id INTEGER,process_instance_id TEXT,started_at DATETIME)").Error; err != nil {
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
	personal.Store(true)
	sourceGrant.Store(true)
	var checked atomic.Int32
	connection := plugin.ConnectionInfo{"base_url": upstream.URL + "/iserver", "user": "publisher", "password": "fixture", "publication_role": "private", "nfs_engine_id": "12", "workspace_root": "/readonly"}
	if useGeoServer {
		connection = plugin.ConnectionInfo{"base_url": upstream.URL + "/geoserver", "user": "publisher", "password": "fixture",
			"workspace": "managed", "datastore": "store", "source_engine_id": "12", "datastore_host": "source", "datastore_port": "5432"}
	}
	if useMapServer {
		connection = plugin.ConnectionInfo{"base_url": upstream.URL, "token": mapServerToken,
			"source_engine_id": "12", "reader": "reader", "provision_user": "delegate", "provision_password": "private-delegation-fixture"}
	}
	system := mapAuthorityFixture(t, engineType, connection, &sourceGrant, &personal, &checked)
	defer system.Close()
	tenantClient := client.NewSystemServiceClient(system.URL, apiRoleTestTokens{}, system.Client())
	meta := client.NewMetaClient(system.URL, apiRoleTestTokens{})
	maps := service.NewMapService(db, tenantClient, meta, protection.NewGate(store, db, "map"), "https://publish.example.test", func(ctx context.Context, source *commonmodels.Engine, c postgis.Delegation, schema, table, reader string) error {
		if (nativeLayer && publicGeoServer.Load()) || !grant.Load() || checked.Load() == 0 || source.ID != 12 || schema != "public" || table != "test_points" || reader != "reader" {
			t.Fatal("table read delegation outside authorized binding")
		}
		if useMapServer && (publicMapServer.Load() || c.ProvisionUser != "delegate" || c.ProvisionPassword != "private-delegation-fixture") {
			t.Fatal("MapServer attempted table grant without private upstream and expected delegation")
		}
		tableRead.Add(1)
		return nil
	}, mapServerConfig)
	cfg := &config.Config{}
	cfg.SystemServiceURL = system.URL
	router := SetupRouter(cfg, db, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, tenantClient, nil, nil, maps, modulelifecycle.NewStandalone("service"))
	call := func(method, path, token, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if strings.HasPrefix(token, "addp_api_") {
			req.Header.Set("X-API-Key", token)
		} else if token != "" {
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
	draft := `{"name":"china","title":"China","serving_engine_id":8,"source_item_id":53,"map_name":"China"}`
	if useGeoServer || useMapServer {
		draft = strings.Replace(draft, `"map_name":"China"`, `"map_name":"test_points"`, 1)
	}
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
	if duplicate := call("POST", "/api/v1/service/maps", publisherToken, draft, 409); !strings.Contains(duplicate.Body.String(), "服务名称已被使用") {
		t.Fatalf("duplicate service name response: %s", duplicate.Body.String())
	}
	const search = `{"search":"Map"}`
	const memberSearchPath = "/api/v1/service/maps/1/access-grants/member-search"
	call("POST", memberSearchPath, publisherToken, search, 404)
	call("POST", offlineEndpoint, publisherToken, `{"version":1}`, 409)
	call("POST", "/api/v1/service/maps/1/publish", "addp_at_viewer", `{"version":1}`, 403)
	query := "?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetMap&LAYERS=map&STYLES=&SRS=" + srs + "&BBOX=" + bbox + "&WIDTH=2&HEIGHT=3&FORMAT=image/png"
	call("GET", endpoint+query, publisherToken, "", 404)
	if useGeoServer {
		blockedGeoServerLayer.Store(true)
		if failed := call("POST", "/api/v1/service/maps/1/publish", publisherToken, `{"version":1}`, 503); !strings.Contains(failed.Body.String(), "无法读取 GeoServer 的目标图层") {
			t.Fatalf("GeoServer layer read response: %s", failed.Body.String())
		}
		call("GET", endpoint+query, publisherToken, "", 404)
		blockedGeoServerLayer.Store(false)
		personal.Store(false)
		call("POST", "/api/v1/service/maps/1/publish", publisherToken, `{"version":1}`, 403)
		if layerCreated.Load() {
			t.Fatal("GeoServer layer created without data read permission")
		}
		personal.Store(true)
		publicGeoServer.Store(true)
		call("POST", "/api/v1/service/maps/1/publish", publisherToken, `{"version":1}`, 503)
		call("GET", endpoint+query, publisherToken, "", 404)
		if layerCreated.Load() == nativeLayer || activated.Load() {
			t.Fatal("public probe released real features")
		}
		publicGeoServer.Store(false)
	}
	if useMapServer {
		personal.Store(false)
		call("POST", "/api/v1/service/maps/1/publish", publisherToken, `{"version":1}`, 403)
		personal.Store(true)
		publicMapServer.Store(true)
		call("POST", "/api/v1/service/maps/1/publish", publisherToken, `{"version":1}`, 503)
		publicMapServer.Store(false)
		files, err := os.ReadDir(mapServerConfig.Directory)
		if err != nil || len(files) != 0 || tableRead.Load() != 0 {
			t.Fatalf("MapServer denial wrote artifacts or granted table read: files=%v grants=%d error=%v", files, tableRead.Load(), err)
		}
	}
	if useMapServer || useGeoServer {
		// The failed remote probe left a bound draft. Retry must use only
		// the original service grant, without issuing a new revision.
		personal.Store(false)
		grant.Store(false)
		call("POST", "/api/v1/service/maps/1/publish", publisherToken, `{"version":1}`, 403)
		grant.Store(true)
	} else {
		personal.Store(false)
		call("POST", "/api/v1/service/maps/1/publish", publisherToken, `{"version":1}`, 403)
		personal.Store(true)
	}
	checked.Store(0)
	resp := call("POST", "/api/v1/service/maps/1/publish", publisherToken, `{"version":1}`, 200)
	personal.Store(false)
	var public mapServiceDTO
	if err := json.Unmarshal(resp.Body.Bytes(), &public); err != nil || public.Version != 2 || public.URL != "https://publish.example.test"+endpoint {
		t.Fatal("publish did not return the stable gateway URL")
	}
	capabilities := call("GET", endpoint+"?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetCapabilities", publisherToken, "", 200).Body.String()
	if strings.Count(capabilities, "<Layer") != 1 || !strings.Contains(capabilities, "https://publish.example.test"+endpoint) || strings.Contains(capabilities, upstream.URL) {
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
	expectedChecks := int32(9) // Includes activation and final delivery of capabilities and both PNGs.
	if (!useMapServer && !bytes.Equal(before, raster.Bytes())) || !bytes.Equal(after, before) || checked.Load() != expectedChecks {
		t.Fatal("stable WMS address did not recheck current grants")
	}
	call("GET", endpoint+strings.Replace(query, "LAYERS=map", "LAYERS=0.1", 1), publisherToken, "", 400)
	unsupported := "EPSG:0"
	if srs == "EPSG:0" {
		unsupported = "EPSG:4326"
	}
	call("GET", endpoint+strings.Replace(query, "SRS="+srs, "SRS="+unsupported, 1), publisherToken, "", 400)
	call("GET", endpoint+query, "addp_at_other_publisher", "", 403)
	const accessRule = "/api/v1/service/maps/1/access-grants/4"
	call("PUT", accessRule, "addp_at_viewer", "", 403)
	call("PUT", accessRule, "addp_at_other_publisher", "", 403)
	for _, token := range []string{"addp_at_viewer", "addp_at_other_publisher"} {
		call("POST", memberSearchPath, token, search, 403)
	}
	for _, invalid := range []string{`{}`, `{"search":" "}`, `{"membership_ids":[4]}`, `{"search":"Map","tenant_id":8}`} {
		call("POST", memberSearchPath, publisherToken, invalid, 400)
	}
	if result := call("POST", memberSearchPath, "addp_at_publisher_no_execute", search, 200); result.Header().Get("Cache-Control") != "no-store" || !strings.Contains(result.Body.String(), `"username":"map_user"`) {
		t.Fatal("missing member search result or cache guard")
	}
	// A missing directory entry must not hide an existing grant or prevent revocation.
	call("PUT", "/api/v1/service/maps/1/access-grants/6", publisherToken, "", 204)
	if result := call("GET", "/api/v1/service/maps/1/access-grants", publisherToken, "", 200); !strings.Contains(result.Body.String(), `"membership_id":"6"`) || strings.Contains(result.Body.String(), `"username"`) {
		t.Fatal("unresolved member grant lost its identity")
	}
	call("DELETE", "/api/v1/service/maps/1/access-grants/6", publisherToken, "", 204)
	call("PUT", accessRule, publisherToken, "", 204)
	if result := call("GET", "/api/v1/service/maps/1/access-grants", publisherToken, "", 200); !strings.Contains(result.Body.String(), `"display_name":"Map User"`) {
		t.Fatal("missing granted member identity")
	}
	if result := call("GET", "/api/v1/service/maps", "addp_at_other_publisher", "", 200).Body.String(); !strings.Contains(result, `"can_manage":false`) || strings.Contains(result, "source_revision") || strings.Contains(result, "source_item_id") || strings.Contains(result, "serving_engine_id") {
		t.Fatalf("unsafe member projection: %s", result)
	}
	if result := call("GET", "/api/v1/service/maps", publisherToken, "", 200).Body.String(); !strings.Contains(result, `"can_manage":true`) || !strings.Contains(result, "source_item_id") {
		t.Fatalf("missing manager definition: %s", result)
	}
	var anotherMap models.MapService
	if err := db.Take(&anotherMap, 1).Error; err != nil {
		t.Fatal(err)
	}
	anotherMap.ID, anotherMap.Name = 0, "separate-map"
	if !useMapServer {
		// Legacy published layers and workspaces retain publisher checks.
		anotherMap.SourceRevision = ""
	}
	if useGeoServer {
		anotherMap.UpstreamStore = upstream.URL + "/geoserver/rest/workspaces/managed/datastores/store"
	}
	if err := db.Create(&anotherMap).Error; err != nil {
		t.Fatal(err)
	}
	if !useMapServer {
		call("GET", "/wms/separate-map"+query, publisherToken, "", 403)
		personal.Store(true)
		grant.Store(false)
		call("GET", "/wms/separate-map"+query, publisherToken, "", 200)
		call("GET", endpoint+query, publisherToken, "", 403)
		grant.Store(true)
		personal.Store(false)
	}
	call("GET", "/wms/separate-map"+query, "addp_at_viewer", "", 403)
	const consumerRule = "/api/v1/service/application-access/map/1/consumers/4"
	const key = "addp_api_example"
	const caps = "?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetCapabilities"
	call("GET", endpoint+query, key, "", 403)
	call("GET", endpoint+caps, key, "", 403)
	call("PUT", consumerRule, "addp_at_other_publisher", "", 403)
	call("PUT", consumerRule, "addp_at_viewer", "", 403)
	call("PUT", "/api/v1/service/application-access/map/1/consumers/5", publisherToken, "", 403)
	if err := db.Exec("CREATE TABLE service.query_services (id INTEGER PRIMARY KEY, tenant_id INTEGER, created_by INTEGER, owner_membership_id INTEGER DEFAULT 0)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO service.query_services (id,tenant_id,created_by) VALUES (1,7,1),(2,8,1)").Error; err != nil {
		t.Fatal(err)
	}
	const manager = "/api/v1/service/application-access/map/1/managers/4"
	call("PUT", manager, "addp_at_other_publisher", "", 403)
	call("PUT", manager, publisherToken, "", 204)
	const queryManager = "/api/v1/service/application-access/query/1/managers/4"
	const queryApp = "/api/v1/service/application-access/query/1/consumers/4"
	call("PUT", queryApp, "addp_at_other_publisher", "", 403)
	call("PUT", "/api/v1/service/application-access/query/2/consumers/4", publisherToken, "", 404)
	call("POST", "/api/v1/service/application-access/query/2/member-search", publisherToken, search, 404)
	call("PUT", queryManager, publisherToken, "", 204)
	for _, kind := range []string{"map", "query"} {
		path := "/api/v1/service/application-access/" + kind + "/1/member-search"
		call("POST", path, "addp_at_viewer", search, 403)
		call("POST", path, "addp_at_other_publisher", search, 403)
		call("POST", path, publisherToken, search, 200)
	}
	if result := call("GET", "/api/v1/service/application-access/map/1", publisherToken, "", 200); !strings.Contains(result.Body.String(), `"username":"map_user"`) {
		t.Fatal("missing manager identity")
	}
	call("PUT", queryApp, "addp_at_other_publisher", "", 204)
	call("DELETE", queryManager, publisherToken, "", 204)
	call("DELETE", queryApp, "addp_at_other_publisher", "", 403)
	call("GET", endpoint+query, key, "", 403)
	call("PUT", consumerRule, "addp_at_viewer", "", 403)
	call("PUT", "/api/v1/service/application-access/map/2/consumers/4", "addp_at_other_publisher", "", 403)
	call("PUT", "/api/v1/service/application-access/map/1/managers/5", "addp_at_other_publisher", "", 403)
	call("PUT", consumerRule, "addp_at_other_publisher", "", 204)
	if result := call("GET", "/api/v1/service/application-access/map/1", "addp_at_other_publisher", "", 200); strings.Contains(result.Body.String(), `"managers"`) {
		t.Fatal("delegated manager received member details")
	}
	call("DELETE", manager, publisherToken, "", 204)
	call("GET", endpoint+caps, key, "", 200)
	call("GET", "/wms/separate-map"+query, key, "", 403)
	pngResponse := call("GET", endpoint+query, key, "", 200)
	if pngResponse.Header().Get("Content-Type") != "image/png" || !bytes.Equal(pngResponse.Body.Bytes(), before) {
		t.Fatal("wrong consumer output")
	}
	grant.Store(false)
	call("GET", endpoint+query, key, "", 403)
	grant.Store(true)
	call("DELETE", consumerRule, "addp_at_other_publisher", "", 403)
	call("DELETE", consumerRule, publisherToken, "", 204)
	call("GET", endpoint+query, key, "", 403)
	call("GET", endpoint+caps, key, "", 403)
	call("GET", endpoint+query, "addp_at_publisher_no_execute", "", 403)
	call("GET", endpoint+query, "addp_at_viewer", "", 403)
	shared := call("GET", endpoint+query, "addp_at_other_publisher", "", 200)
	if shared.Header().Get("Content-Type") != "image/png" || !bytes.Equal(shared.Body.Bytes(), before) {
		t.Fatal("granted viewer did not receive the same map output")
	}
	call("GET", endpoint+"?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetCapabilities", "addp_at_other_publisher", "", 200)
	grant.Store(false)
	call("GET", endpoint+query, "addp_at_other_publisher", "", 403)
	grant.Store(true)
	call("DELETE", accessRule, "addp_at_other_publisher", "", 403)
	call("DELETE", accessRule, publisherToken, "", 204)
	call("GET", endpoint+query, "addp_at_other_publisher", "", 403)
	call("GET", endpoint+query, "addp_at_viewer", "", 403)
	call("POST", offlineEndpoint, "", "", 401)
	call("POST", offlineEndpoint, "addp_at_viewer", `{"version":2}`, 403)
	call("POST", offlineEndpoint, "addp_at_other_publisher", `{"version":2}`, 403)

	const titleURL = "/api/v1/service/maps/1/title"
	const update = `{"title":"管理者 & 地图","version":2}`
	call("PUT", titleURL, "addp_at_other_publisher", update, 403)
	call("PUT", titleURL, "addp_at_viewer", update, 403)
	for _, body := range []string{`{"title":"test"}`, `{"title":"test","version":0}`, `{"title":" ","version":2}`, `{"title":"test","version":2,"source_item_id":8}`} {
		call("PUT", titleURL, publisherToken, body, 400)
	}
	for _, path := range []string{offlineEndpoint, "/api/v1/service/maps/1/publish"} {
		call("POST", path, publisherToken, `{}`, 400)
		call("POST", path, publisherToken, `{"version":1}`, 409)
	}
	const managed = "/api/v1/service/management/map/1/managers/4"
	call("PUT", managed, publisherToken, "", 204)
	personal.Store(false)

	edited := call("PUT", titleURL, "addp_at_other_publisher", update, 200)
	var changed mapServiceDTO
	if err := json.Unmarshal(edited.Body.Bytes(), &changed); err != nil || changed.Title != "管理者 & 地图" || changed.Version != 3 || changed.SourceRevision != public.SourceRevision || changed.URL != public.URL || changed.Offline || !changed.Published {
		t.Fatalf("title edit lost publication: %s", edited.Body.String())
	}
	if stale := call("PUT", titleURL, publisherToken, update, 409); !strings.Contains(stale.Body.String(), "resource_version_conflict") {
		t.Fatal(stale.Body.String())
	}
	if doc := call("GET", endpoint+caps, publisherToken, "", 200).Body.String(); !strings.Contains(doc, "管理者 &amp; 地图") {
		t.Fatal(doc)
	}
	revokeOnRender.Store(true)
	denied := call("GET", endpoint+query, publisherToken, "", 403)
	if denied.Header().Get("Content-Type") == "image/png" || grant.Load() {
		t.Fatal("render delivered after grant withdrawal")
	}
	grant.Store(true)
	call("GET", endpoint+query, publisherToken, "", 200)
	call("POST", offlineEndpoint, "addp_at_other_publisher", `{"version":3}`, 200)
	call("GET", endpoint+query, publisherToken, "", 503)
	// Withdrawing the grant during the remote probe must leave the map offline.
	revokeOnRender.Store(true)
	call("POST", "/api/v1/service/maps/1/publish", "addp_at_other_publisher", `{"version":4}`, 403)
	call("GET", endpoint+query, publisherToken, "", 503)
	grant.Store(true)
	call("POST", "/api/v1/service/maps/1/publish", "addp_at_other_publisher", `{"version":4}`, 200)
	call("GET", endpoint+query, publisherToken, "", 200)
	personal.Store(true)
	call("GET", endpoint+query, "addp_at_other_publisher", "", 200)
	call("GET", "/wms/separate-map"+query, "addp_at_other_publisher", "", 403)
	call("GET", "/api/v1/service/maps/1/access-grants", "addp_at_other_publisher", "", 200)
	call("DELETE", managed, publisherToken, "", 204)
	call("GET", endpoint+query, "addp_at_other_publisher", "", 403)
	disabled := call("POST", offlineEndpoint, publisherToken, `{"version":5}`, 200)
	var offline mapServiceDTO
	if err := json.Unmarshal(disabled.Body.Bytes(), &offline); err != nil || offline.Version != 6 || !offline.Published || !offline.Offline || offline.URL != public.URL {
		t.Fatal("offline did not preserve the publication and address:", disabled.Body.String())
	}
	call("POST", offlineEndpoint, publisherToken, `{"version":6}`, 200)
	capabilitiesURL := endpoint + "?SERVICE=WMS&VERSION=1.1.1&REQUEST=GetCapabilities"
	call("GET", capabilitiesURL, publisherToken, "", 503)
	if body := call("GET", endpoint+query, publisherToken, "", 503).Body.String(); !strings.Contains(body, "已停用") {
		t.Fatal("offline map returned the wrong error:", body)
	}
	call("GET", endpoint+query, "addp_at_viewer", "", 403)
	grant.Store(false)
	call("POST", "/api/v1/service/maps/1/publish", publisherToken, `{"version":6}`, 403)
	call("GET", endpoint+query, publisherToken, "", 503)
	grant.Store(true)
	resumed := call("POST", "/api/v1/service/maps/1/publish", publisherToken, `{"version":6}`, 200)
	var active mapServiceDTO
	if err := json.Unmarshal(resumed.Body.Bytes(), &active); err != nil || active.Version != 7 || active.Offline || active.URL != public.URL {
		t.Fatal("resume did not restore the original address:", resumed.Body.String())
	}
	restored := call("GET", endpoint+query, publisherToken, "", 200).Body.Bytes()
	if useGeoServer {
		reboundGeoServer.Store(true)
		call("GET", endpoint+query, publisherToken, "", 503)
		reboundGeoServer.Store(false)
		changedReader.Store(true)
		call("GET", endpoint+query, publisherToken, "", 503)
		call("GET", capabilitiesURL, publisherToken, "", 503)
		changedReader.Store(false)
	}
	if !useGeoServer && !useMapServer {
		// A frozen workspace cannot follow a different mount or a new UDB.
		var saved models.MapService
		if err := db.First(&saved, 1).Error; err != nil {
			t.Fatal(err)
		}
		changed := []plugin.EngineCatalogPath{saved.Targets[0], plugin.FileItemPath(12, "data/other.udb")}
		if err := db.Model(&saved).Select("Targets").Updates(&models.MapService{Targets: changed}).Error; err != nil {
			t.Fatal(err)
		}
		call("GET", endpoint+query, publisherToken, "", 403)
		if err := db.Model(&saved).Select("Targets").Updates(&models.MapService{Targets: []plugin.EngineCatalogPath{saved.Targets[0], plugin.FileItemPath(12, "data/source.udb")}}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&saved).Update("workspace_path", "/other/data/China.smwu").Error; err != nil {
			t.Fatal(err)
		}
		call("GET", capabilitiesURL, publisherToken, "", 403)
		if err := db.Model(&saved).Update("workspace_path", "/readonly/data/China.smwu").Error; err != nil {
			t.Fatal(err)
		}
		call("GET", endpoint+query, publisherToken, "", 200)
	}
	if public.SourceRevision == "" || active.SourceRevision != public.SourceRevision {
		t.Fatal("resume changed the source revision")
	}
	if useMapServer && tableRead.Load() != 4 {
		t.Fatalf("expected initial and resumed read checks, got %d", tableRead.Load())
	}
	if !bytes.Equal(before, restored) {
		t.Fatal("resumed WMS returned a different PNG")
	}
	// Transfer must not rewrite the publisher used by the source-read check.
	call("PUT", "/api/v1/service/management/map/1/owner/4", publisherToken, "", 204)
	call("POST", offlineEndpoint, publisherToken, `{"version":7}`, 403)
	call("GET", endpoint+query, publisherToken, "", 403)
	call("GET", endpoint+query, "addp_at_other_publisher", "", 200)
	call("POST", offlineEndpoint, "addp_at_other_publisher", `{"version":7}`, 200)
}

func mapAuthorityFixture(t *testing.T, engineType string, connection plugin.ConnectionInfo, grant, personal *atomic.Bool, checked *atomic.Int32) *httptest.Server {
	t.Helper()
	var applicationGranted atomic.Bool
	var mu sync.Mutex
	var issued client.ServiceSource
	spatialTable := engineType != "supermap_iserver"
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		write := func(value any) { _ = json.NewEncoder(w).Encode(value) }
		switch r.URL.Path {
		case "/api/v1/system/auth/context":
			facts := protocolAuthContext(7)
			permissions := []string{"service.definition.read", "service.definition.update", "service.definition.delete", "service.definition.create", "service.data_read.execute"}
			switch r.Header.Get("Authorization") {
			case "Bearer addp_at_publisher":
				permissions = append(permissions, "service.definition.publish", "service.definition.offline", "service.map_access.update", "service.application_access.update")
			case "Bearer addp_at_publisher_no_execute":
				permissions = []string{"service.definition.update", "service.definition.publish", "service.map_access.update", "service.query_access.update"}
			case "Bearer addp_at_other_publisher":
				permissions = append(permissions, "service.query_access.update")
				membership := "4"
				facts.Context.TenantMembershipID = &membership
				facts.Principal.ID = "2"
				permissions = append(permissions, "service.definition.publish", "service.definition.offline", "service.map_access.update", "service.application_access.update")
			case "Bearer addp_at_viewer":
				facts.Principal.ID = "2"
				membership := "4"
				facts.Context.TenantMembershipID = &membership
				permissions = []string{"service.definition.read"}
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
			write(commonmodels.Engine{ID: 8, TenantID: &tenant, EngineType: engineType, EngineOrigin: "general", LifecycleState: "active", ConnectionStatus: "online", ConnectionInfo: commonmodels.ConnectionInfo(connection)})
		case "/api/v1/system/engines/12":
			tenant := uint(7)
			write(commonmodels.Engine{ID: 12, TenantID: &tenant, EngineType: "postgresql", LifecycleState: "active",
				ConnectionInfo: commonmodels.ConnectionInfo{"host": "source", "database": "business", "password": "source-writer-secret"}})
		case "/api/v1/meta/items/53":
			if spatialTable {
				write(commonmodels.MetaItem{ID: 53, TenantID: 7, EngineID: 12, ItemType: "table", Name: "test_points", FullName: "public.test_points", Attributes: map[string]any{
					"type_info": map[string]any{"table": map[string]any{
						"native": map[string]any{"relkind": "r"}, "primary_key": []string{"gid"},
						"fields": []map[string]any{{"name": "gid", "type": "int"}, {"name": "shape", "type": "geometry"}},
					}},
					"capabilities": map[string]any{"spatial": map[string]any{
						"primary_geometry_column": "shape", "extent": []float64{114, 38, 119, 42},
						"geometry_columns": []map[string]any{{"name": "shape", "geometry_type": "Point", "srid": 4326, "crs_ref": "EPSG:4326"}},
					}},
				}})
				return
			}
			write(commonmodels.MetaItem{ID: 53, TenantID: 7, EngineID: 12, ItemType: "file", FullName: "data/China.smwu", Attributes: map[string]any{
				"storage": map[string]any{"content_hash_algorithm": "sha256", "content_hash": strings.Repeat("b", 64)},
				"format_info": map[string]any{"smwu": map[string]any{"maps": map[string]any{"China": map[string]any{
					"direct_sources_resolved": true, "sources": map[string]any{"China": map[string]any{
						"catalog_path": "data/source.udb", "data_item_fingerprint": commonmodels.GenerateItemFingerprint(12, "data/source.udb"), "read_only": true,
					}},
				}}}},
			}})
		case "/api/v1/system/runtime/api-consumer-credentials/validate":
			grants := []client.APIConsumerServiceReference{{ServiceType: "query", ServiceID: 1}}
			if applicationGranted.Load() {
				grants = append(grants, client.APIConsumerServiceReference{ServiceType: "map", ServiceID: 1})
			}
			write(client.APIConsumerCredentialValidationResponse{Valid: true, APIConsumerID: 4, TenantID: 7, ServiceGrants: grants})
		case "/api/v1/system/service-applications/query/1/4":
			w.WriteHeader(204)
		case "/api/v1/system/service-applications/map/1/5":
			w.WriteHeader(403)
		case "/api/v1/system/service-applications/map/1/4":
			if r.Header.Get("Authorization") != "Bearer addp_at_owner" {
				t.Error("expected service identity")
				w.WriteHeader(403)
				return
			}
			applicationGranted.Store(r.Method == http.MethodPut)
			w.WriteHeader(204)
		case "/api/v1/system/service-applications/map/1":
			write([]client.ApplicationOption{{ID: 4, Name: "test", Active: true, Granted: applicationGranted.Load()}})
		case "/api/v1/system/engine-access/read-checks/service-members":
			var input client.ServiceMemberLookup
			if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer addp_at_owner" || json.NewDecoder(r.Body).Decode(&input) != nil {
				t.Error("invalid member lookup request")
				w.WriteHeader(403)
				return
			}
			if input.Search == "" && slices.Equal(input.MembershipIDs, []uint{6}) {
				write([]client.ServiceMember{})
				return
			}
			if !(input.Search == "Map" && len(input.MembershipIDs) == 0 || input.Search == "" && slices.Equal(input.MembershipIDs, []uint{4})) {
				t.Error("invalid member lookup")
				w.WriteHeader(403)
				return
			}
			write([]client.ServiceMember{{MembershipID: 4, DisplayName: "Map User", Username: "map_user"}})
		case "/api/v1/system/engine-access/read-checks/service-map-recipient/4", "/api/v1/system/engine-access/read-checks/service-map-recipient/6":
			if r.Header.Get("Authorization") != "Bearer addp_at_owner" {
				t.Error("grant recipient verification used a user credential")
				w.WriteHeader(403)
				return
			}
			w.WriteHeader(204)
		case "/api/v1/system/engine-access/read-checks/service-source-publication", "/api/v1/system/engine-access/read-checks/service-source":
			mu.Lock()
			defer mu.Unlock()
			if r.Header.Get("Authorization") != "Bearer addp_at_owner" {
				t.Error("unexpected grant client")
			}
			checked.Add(1)
			if strings.HasSuffix(r.URL.Path, "-publication") {
				var req client.ServiceSourcePublication
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.UserCredential != "addp_at_publisher" || req.Source.ItemID != 53 || req.Source.ServiceID == 0 || req.Source.ServiceType != "map" || req.Source.Target.EngineID != 12 || req.Source.Revision == "" || issued.Revision != "" {
					t.Error("wrong or repeated issue")
				}
				if spatialTable {
					if req.Source.ServiceID != 1 || req.Source.Target.StringPath() != "public/test_points" || len(req.Source.Dependencies) != 0 || req.Source.WorkspaceSHA256 != "" {
						t.Error("wrong table grant")
					}
				} else if req.Source.Target.StringPath() != "data/China.smwu" || len(req.Source.Dependencies) != 1 || req.Source.Dependencies[0].StringPath() != "data/source.udb" || req.Source.WorkspaceSHA256 != strings.Repeat("b", 64) {
					t.Error("wrong workspace grant")
				}
				if !personal.Load() {
					w.WriteHeader(403)
					return
				}
				issued = req.Source
			} else {
				var source client.ServiceSource
				if err := json.NewDecoder(r.Body).Decode(&source); err != nil || !reflect.DeepEqual(source, issued) {
					t.Error("changed publication")
				}
				if !grant.Load() {
					w.WriteHeader(403)
					return
				}
			}
			write(map[string]time.Time{"observed_at": time.Now()})
		case "/api/v1/system/engine-access/read-checks/service-map-publish", "/api/v1/system/engine-access/read-checks/service-map-render":
			mu.Lock()
			defer mu.Unlock()
			if engineType == "mapserver" || (issued.Revision != "" && strings.HasSuffix(r.URL.Path, "-publish")) {
				t.Error("personal fallback for bound service")
			}
			var input client.ServiceMapRenderReadRequest
			decodeErr := json.NewDecoder(r.Body).Decode(&input)
			var validTargets bool
			if spatialTable {
				validTargets = len(input.Targets) == 1 && input.Targets[0].EngineID == 12 && input.Targets[0].StringPath() == "public/test_points"
			} else {
				validTargets = len(input.Targets) == 2 && input.Targets[0].StringPath() == "data/China.smwu" && input.Targets[1].StringPath() == "data/source.udb"
			}
			wantBearer := "Bearer addp_at_publisher"
			if strings.HasSuffix(r.URL.Path, "service-map-render") {
				wantBearer = "Bearer addp_at_owner"
				validTargets = validTargets && input.PublisherID == 1
			}
			if decodeErr != nil || !validTargets || r.Header.Get("Authorization") != wantBearer {
				t.Errorf("unexpected source read observation request: %s", r.URL.Path)
				w.WriteHeader(403)
				return
			}
			checked.Add(1)
			if !personal.Load() {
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

func newMapServerFixture(t *testing.T, directory, bounds, geographic string, public *atomic.Bool, onRender func()) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+mapServerToken {
			if public.Load() {
				w.WriteHeader(200)
			} else {
				w.WriteHeader(401)
			}
			return
		}
		if r.URL.Path == "/health" {
			fmt.Fprint(w, "addp-mapserver/1")
			return
		}
		alias, ok := strings.CutPrefix(r.URL.Path, "/wms/")
		if !ok || alias != filepath.Base(alias) || !strings.HasPrefix(alias, "addp-") {
			t.Errorf("unexpected MapServer alias: %q", alias)
			w.WriteHeader(400)
			return
		}
		data, err := os.ReadFile(filepath.Join(directory, alias+".map"))
		if err != nil || !bytes.Contains(data, []byte("postgresql://reader@source:5432/business")) ||
			!bytes.Contains(data, []byte(`DATA "shape FROM \"public\".\"test_points\" USING UNIQUE gid USING SRID=4326"`)) {
			t.Errorf("missing generated Mapfile source: %v", err)
			w.WriteHeader(503)
			return
		}
		for _, secret := range []string{mapServerToken, "private-delegation-fixture", "source-writer-secret"} {
			if bytes.Contains(data, []byte(secret)) {
				t.Error("Mapfile contains a credential")
				w.WriteHeader(503)
				return
			}
		}
		switch r.URL.Query().Get("REQUEST") {
		case "GetCapabilities":
			fmt.Fprintf(w, `<WMT_MS_Capabilities><Capability><Layer><Layer><Name>%s</Name><SRS>EPSG:4326</SRS><BoundingBox SRS="EPSG:4326" %s/>%s</Layer></Layer></Capability></WMT_MS_Capabilities>`, alias, bounds, geographic)
		case "GetMap":
			onRender()
			width, _ := strconv.Atoi(r.URL.Query().Get("WIDTH"))
			height, _ := strconv.Atoi(r.URL.Query().Get("HEIGHT"))
			if r.URL.Query().Get("LAYERS") != alias || width <= 0 || height <= 0 {
				t.Error("invalid MapServer GetMap request")
				w.WriteHeader(400)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			if err := png.Encode(w, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
				t.Error(err)
			}
		default:
			w.WriteHeader(400)
		}
	}))
}

func newMapIServerFixture(t *testing.T, raster []byte, srs, bbox, bounds, geographic string, onRender func()) *httptest.Server {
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
				onRender()
				fmt.Fprintf(w, `<WMT_MS_Capabilities><Capability><Layer><SRS>%s</SRS><Layer><Name>0</Name>%s<BoundingBox SRS="%s" %s/><Layer><Name>0.1</Name></Layer></Layer></Layer></Capability></WMT_MS_Capabilities>`, srs, geographic, srs, bounds)
			case "GetMap":
				onRender()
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

func newMapGeoServerFixture(t *testing.T, raster []byte, bounds, geographic string, public, rebound, changedReader, created, blockedLayer, activated *atomic.Bool, nativeLayer bool, onRender func()) *httptest.Server {
	t.Helper()
	var layer atomic.Value
	layer.Store("")
	if nativeLayer {
		layer.Store("test_points")
	}
	const collection = "/geoserver/rest/workspaces/managed/datastores/store/featuretypes"
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, _ := r.BasicAuth()
		if user != "publisher" || password != "fixture" {
			if r.URL.Path != "/geoserver/wms" || !public.Load() {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.Write(raster)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == collection {
			var body map[string]map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				t.Error("invalid create payload")
			}
			f := body["featureType"]
			alias := f["name"]
			if nativeLayer || len(body) != 1 || len(f) != 4 || !strings.HasPrefix(alias, geo.ManagedPrefix) || f["abstract"] != "ADDP "+alias || f["nativeName"] != "test_points" || f["cqlFilter"] != "EXCLUDE" || created.Swap(true) {
				t.Error("unexpected staged layer")
			}
			layer.Store(alias)
			w.WriteHeader(http.StatusCreated)
			return
		}
		name := layer.Load().(string)
		if r.Method == http.MethodPut && created.Load() && r.URL.Path == collection+"/"+name+".json" {
			var body map[string]map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || body["featureType"]["cqlFilter"] != "INCLUDE" ||
				r.URL.Query().Get("recalculate") != "nativebbox,latlonbbox" ||
				body["featureType"]["nativeName"] != "test_points" || body["featureType"]["srs"] != "EPSG:4326" ||
				public.Load() || activated.Swap(true) {
				t.Error("unexpected activation")
			}
			return
		}
		if r.Method != http.MethodGet {
			t.Errorf("unexpected mutation: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(405)
			return
		}
		switch r.URL.Path {
		case "/geoserver/rest/workspaces/managed/datastores/store.json":
			reader := "reader"
			if changedReader.Load() {
				reader = "different_reader"
			}
			fmt.Fprintf(w, `{"dataStore":{"name":"store","type":"PostGIS","enabled":true,"connectionParameters":{"entry":[{"@key":"user","$":%q},{"@key":"dbtype","$":"postgis"},{"@key":"host","$":"source"},{"@key":"port","$":"5432"},{"@key":"database","$":"business"},{"@key":"schema","$":"public"}]}}}`, reader)
		case collection + "/test_points.json":
			if blockedLayer.Load() {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if nativeLayer {
				native := "test_points"
				if rebound.Load() {
					native = "other_table"
				}
				fmt.Fprintf(w, `{"featureType":{"enabled":true,"name":"test_points","nativeName":%q,"store":{"name":"managed:store"},"namespace":{"name":"managed"}}}`, native)
				return
			}

			http.NotFound(w, r)
		case collection + "/" + name + ".json":
			if !created.Load() {
				http.NotFound(w, r)
				return
			}
			native := "test_points"
			if rebound.Load() {
				native = "other_table"
			}
			filter := "EXCLUDE"
			if activated.Load() {
				filter = "INCLUDE"
			}
			fmt.Fprintf(w, `{"featureType":{"enabled":true,"name":%q,"nativeName":%q,"abstract":%q,"srs":"EPSG:4326","projectionPolicy":"FORCE_DECLARED","cqlFilter":%q,"store":{"name":"managed:store"},"namespace":{"name":"managed"}}}`, name, native, "ADDP "+name, filter)
		case "/geoserver/wms":
			values := r.URL.Query()
			switch values.Get("REQUEST") {
			case "GetCapabilities":
				layerBounds, layerGeographic := bounds, geographic
				if !nativeLayer && !activated.Load() {
					layerBounds = `minx="0" miny="0" maxx="1" maxy="1"`
					layerGeographic = ""
				}
				fmt.Fprintf(w, `<WMT_MS_Capabilities><Capability><Layer><SRS>EPSG:4326</SRS><Layer><Name>managed:other</Name></Layer><Layer><Name>managed:%s</Name>%s<BoundingBox SRS="EPSG:4326" %s/></Layer></Layer></Capability></WMT_MS_Capabilities>`, name, layerGeographic, layerBounds)
			case "GetMap":
				onRender()
				if values.Get("LAYERS") != "managed:"+name {
					t.Error("GetMap requested a layer outside its managed binding")
				}
				w.Header().Set("Content-Type", "image/png")
				if values.Get("WIDTH") == "64" && values.Get("HEIGHT") == "64" {
					if values.Get("BBOX") != "114,38,119,42" {
						t.Error("authenticated publication probe did not use the active layer's extent")
					}
					_ = png.Encode(w, image.NewRGBA(image.Rect(0, 0, 64, 64)))
				} else {
					w.Write(raster)
				}
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
}
