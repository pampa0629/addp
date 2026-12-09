package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	geo "github.com/addp/common/engine/plugins/geoserver"
	native "github.com/addp/common/engine/plugins/native_serving"
	iserver "github.com/addp/common/engine/plugins/supermap_iserver"
	auth "github.com/addp/common/middleware/auth"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/service/internal/repository"
	"github.com/addp/service/internal/service"
	"github.com/gin-gonic/gin"
)

func TestServingEngineChoicesMatchTheRequestedServiceType(t *testing.T) {
	descriptor := func(id uint, engine plugin.EnginePlugin, builtin bool) commonmodels.EngineRuntimeDescriptor {
		caps, err := plugin.MarshalEngineCapabilities(engine.Capabilities())
		if err != nil {
			t.Fatal(err)
		}
		value := commonmodels.JSONString(caps)
		return commonmodels.EngineRuntimeDescriptor{ID: id, EngineType: engine.Type(), EngineOrigin: engine.EngineOrigin(), IsBuiltin: builtin, ConnectionStatus: "online", LifecycleState: "active", Capabilities: &value}
	}
	local := descriptor(72, &native.Plugin{}, true)
	gis := descriptor(73, &iserver.Plugin{}, false)
	disabled, otherNative := gis, local
	disabled.ID, disabled.LifecycleState, otherNative.ID = 74, "disabled", 75
	geoEngine := descriptor(76, &geo.Plugin{}, false)
	rows := []commonmodels.EngineRuntimeDescriptor{local, gis, disabled, otherNative, geoEngine}
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/system/engines/76" {
			tenant := uint(7)
			_ = json.NewEncoder(w).Encode(commonmodels.Engine{ID: 76, TenantID: &tenant, ConnectionInfo: commonmodels.ConnectionInfo{"source_engine_id": "2", "provision_user": "fixture-account", "provision_password": "fixture-credential"}})
			return
		}
		if r.URL.Path != "/api/v1/system/runtime/engine-descriptors" || r.Header.Get("Authorization") != "Bearer addp_at_owner" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(gin.H{"data": rows, "total": len(rows), "page": 1, "page_size": 100})
	}))
	defer system.Close()
	catalog := service.NewServingEngineCatalog(client.NewSystemServiceClient(system.URL, apiRoleTestTokens{}, system.Client()), service.MapServerConfig{})
	tiles := service.NewTileServiceService(repository.NewTileServiceRepository(tileProtocolTestDB(t)), nil, "", catalog)
	if err := tiles.AttachNativeServingEngine(t.Context(), 72); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.GET("/serving-engines", func(c *gin.Context) {
		if err := auth.SetAuthContextForGin(c, testTenantUserAuthContext(t, 7)); err != nil {
			t.Fatal(err)
		}
		servingEngineHandler{catalog}.List(c)
	})
	for _, tc := range []struct {
		kind string
		id   uint
		code int
	}{{"map", 73, 200}, {"tile", 72, 200}, {"", 0, 400}, {"unknown", 0, 400}} {
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, httptest.NewRequest("GET", "/serving-engines?service_type="+tc.kind, nil))
		if resp.Code != tc.code {
			t.Fatalf("%q: %d %s", tc.kind, resp.Code, resp.Body.String())
		}
		if tc.id == 0 {
			continue
		}
		var body struct{ Data []service.ServingEngineOption }
		if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil || len(body.Data) == 0 || body.Data[0].ID != tc.id || len(body.Data[0].Publications) == 0 {
			t.Fatalf("%s: %s", tc.kind, resp.Body.String())
		}
		if tc.kind == "map" {
			if body.Data[0].DelegationReady != nil || len(body.Data) != 2 || body.Data[1].ID != 76 ||
				body.Data[1].EngineType != "geoserver" || body.Data[1].SourceEngineID != 2 ||
				body.Data[1].DelegationReady == nil || !*body.Data[1].DelegationReady ||
				strings.Contains(resp.Body.String(), "fixture-") {
				t.Fatalf("expected GeoServer and its source engine: %+v", body.Data)
			}
		} else if len(body.Data) != 1 {
			t.Fatalf("foreign serving engine in tile choices: %+v", body.Data)
		}
		for _, p := range body.Data[0].Publications {
			if p.ServiceType != tc.kind {
				t.Fatalf("unexpected publication: %+v", p)
			}
		}
	}
}
