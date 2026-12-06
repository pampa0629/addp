package iserver

import (
	"bytes"
	"errors"
	"github.com/addp/service/internal/wms"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/addp/common/engine/plugin"
)

func TestGetMapUsesOnlySelectedWholeMapAndAcceptsExpectedPNG(t *testing.T) {
	publication := Publication{Name: "addp-0123456789abcdef0123456789abcdef", Workspace: "/shared/China.smwu", Map: "China Map"}
	view := wms.MapView{SRS: "EPSG:4326", Bounds: [4]float64{110, 30, 120, 45}, Width: 2, Height: 3}
	var raster bytes.Buffer
	if err := png.Encode(&raster, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, contentType string
		body              []byte
		want              bool
	}{
		{"valid map", "image/png", raster.Bytes(), true},
		{"login page", "text/html", []byte("<html>login</html>"), false},
		{"invalid map", "image/png", []byte("corrupt"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/iserver/services/security/login.json":
					http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "test", Path: "/iserver"})
					_, _ = w.Write([]byte(`{"succeed":true}`))
				case "/iserver/services/security/logout":
					w.WriteHeader(http.StatusFound)
				case "/iserver/services/" + publication.Name + "/wms111/China Map":
					q := r.URL.Query()
					if q.Get("REQUEST") == "GetCapabilities" {
						_, _ = w.Write([]byte(`<WMT_MS_Capabilities><Capability><Layer><Layer><Name>0</Name><SRS>EPSG:4326</SRS><LatLonBoundingBox minx="110" miny="30" maxx="120" maxy="45"/></Layer></Layer></Capability></WMT_MS_Capabilities>`))
						return
					}
					if _, err := r.Cookie("JSESSIONID"); err != nil || r.Method != http.MethodGet || len(q) != 10 ||
						q.Get("LAYERS") != "0" || q.Get("REQUEST") != "GetMap" || q.Get("BBOX") != "110,30,120,45" || q.Get("FORMAT") != "image/png" {
						t.Errorf("unexpected upstream WMS request: %s %s", r.Method, r.URL)
					}
					w.Header().Set("Content-Type", tc.contentType)
					_, _ = w.Write(tc.body)
				default:
					t.Errorf("unexpected upstream path %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			connection := plugin.ConnectionInfo{"base_url": server.URL + "/iserver", "user": "publisher", "password": "fixture", "publication_role": "maps"}
			data, err := publication.GetMap(t.Context(), connection, view)
			if tc.want {
				if err != nil || !bytes.Equal(data, tc.body) {
					t.Fatalf("PNG rejected: %v", err)
				}
			} else if len(data) != 0 || !errors.Is(err, ErrUpstream) {
				t.Fatalf("invalid response returned %d bytes, error %v", len(data), err)
			}
		})
	}
}
