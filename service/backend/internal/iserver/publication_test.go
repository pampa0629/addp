package iserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/addp/common/engine/plugin"
)

func TestPublishEnablesOnlyAfterPrivateACLReadBack(t *testing.T) {
	for _, acceptsACL := range []bool{true, false} {
		name := "ACL verified"
		if !acceptsACL {
			name = "ACL did not take effect"
		}
		t.Run(name, func(t *testing.T) {
			publication := Publication{Name: "addp-0123456789abcdef0123456789abcdef", Workspace: "/shared/maps/China.smwu", Map: "China"}
			var operations []string
			var provider mapProvider
			var component mapComponent
			wmsMounted := false
			acl := accessSetting{Type: "PUBLIC"}
			base := "/iserver"
			coll := base + "/manager/"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == base+"/services/security/login.json" {
					http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "test", Path: base})
					_ = json.NewEncoder(w).Encode(map[string]bool{"succeed": true})
					return
				}
				if _, err := r.Cookie("JSESSIONID"); err != nil {
					t.Error("operation did not use the dedicated session")
				}
				write := func(value any) { _ = json.NewEncoder(w).Encode(value) }
				switch r.Method + " " + r.URL.Path {
				case "GET " + base + "/services/security/logout":
					w.WriteHeader(http.StatusFound)
				case "GET " + coll + "providers/" + publication.Name + ".rjson":
					if provider.Name == "" {
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					write(provider)
				case "GET " + coll + "providers.rjson", "GET " + coll + "components.rjson":
					write([]any{})

				case "POST " + coll + "providers.rjson":
					if err := json.NewDecoder(r.Body).Decode(&provider); err != nil || provider.Config.Workspace != publication.Workspace || provider.Config.Maps != publication.Map {
						t.Error("provider did not bind the original workspace and selected map")
					}
					operations = append(operations, "create provider")
					write(provider)
				case "GET " + coll + "components/" + publication.Name + ".rjson":
					if component.Name == "" {
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					write(component)
				case "POST " + coll + "components.rjson":
					if err := json.NewDecoder(r.Body).Decode(&component); err != nil || component.Enabled || component.DisabledInterfaces != "wms111" {
						t.Error("WMS component was not created disabled")
					}
					operations = append(operations, "create disabled")
					write(component)
				case "GET " + coll + "instances/" + publication.Name + "/wms111/authorizesetting.rjson":
					operations = append(operations, "read ACL")
					write(acl)
				case "PUT " + coll + "instances/" + publication.Name + "/wms111/authorizesetting.rjson":
					var requested accessSetting
					if err := json.NewDecoder(r.Body).Decode(&requested); err != nil || requested.Type != "PRIVATE" || !slices.Equal(requested.Permitted, []string{"addp_maps"}) {
						t.Error("wrong private ACL sent")
					}
					if acceptsACL {
						acl = requested
					}
					operations = append(operations, "set ACL")
					write(map[string]bool{"succeed": true})
				case "PUT " + coll + "components/" + publication.Name + ".rjson":
					if err := json.NewDecoder(r.Body).Decode(&component); err != nil || !component.Enabled || component.DisabledInterfaces != "" {
						t.Error("WMS component was not enabled correctly")
					}
					operations = append(operations, "enable")
					write(component)
				case "GET " + base + "/services/" + publication.Name + "/wms111/China":
					if !component.Enabled || r.URL.Query().Get("REQUEST") != "GetCapabilities" {
						t.Error("capabilities requested before enabling the WMS")
					}
					operations = append(operations, "read capabilities")
					if !wmsMounted {
						wmsMounted = true
						w.WriteHeader(http.StatusNotFound)
						return
					}
					_, _ = w.Write([]byte(`<WMT_MS_Capabilities><Capability><Layer><Layer><Name>0</Name><SRS>EPSG:4326</SRS><LatLonBoundingBox minx="114" miny="38" maxx="119" maxy="42"/></Layer></Layer></Capability></WMT_MS_Capabilities>`))
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			connection := plugin.ConnectionInfo{"base_url": server.URL + base, "user": "publisher", "password": "fixture", "publication_role": "addp_maps"}
			err := publication.Publish(t.Context(), connection)
			want := []string{"create provider", "create disabled", "read ACL", "set ACL", "read ACL"}
			if acceptsACL {
				want = append(want, "enable", "read capabilities", "read capabilities")
			}
			if (err == nil) != acceptsACL || !slices.Equal(operations, want) {
				t.Fatalf("publish error=%v, operations=%v, want %v", err, operations, want)
			}
			if acceptsACL {
				if err := publication.Publish(t.Context(), connection); err != nil || !slices.Equal(operations, append(want, "read ACL", "read capabilities")) {
					t.Fatalf("resume repeated a remote mutation: %v, %v", err, operations)
				}
			}
		})
	}
}
