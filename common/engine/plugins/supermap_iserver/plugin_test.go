package supermap_iserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/addp/common/engine/plugin"
)

func TestIServerSessionProbe(t *testing.T) {
	for _, tc := range []struct {
		name   string
		login  string
		status int
		cookie bool
		want   bool
	}{
		{"session", `{"succeed":true}`, 200, true, true},
		{"invalid credentials", `{"succeed":false}`, 200, true, false},
		{"login page", "<html>Login</html>", 200, true, false},
		{"missing session", `{"succeed":true}`, 200, false, false},
		{"redirect", "", 307, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var loggedOut atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/gis/services/security/login.json":
					var body map[string]string
					if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil || body["username"] != "publisher" || body["password"] != "test-password" {
						t.Error("incorrect login request")
					}
					if tc.cookie {
						http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "fixture", Path: "/gis"})
					}
					if tc.status == 307 {
						w.Header().Set("Location", "/unexpected")
					}
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.login))
				case "/gis/services/security/logout":
					c, err := r.Cookie("JSESSIONID")
					if r.Method != "GET" || err != nil || c.Value != "fixture" {
						t.Error("logout did not use the probe's session")
					}
					loggedOut.Store(true)
					http.Redirect(w, r, "/unexpected", http.StatusFound)
				default:
					t.Errorf("unexpected path: %s", r.URL.Path)
				}
			}))
			defer server.Close()
			info := plugin.ConnectionInfo{"base_url": server.URL + "/gis/", "user": "publisher", "password": "test-password", "publication_role": "maps"}
			err := (&Plugin{}).TestConnection(t.Context(), info)
			if (err == nil) != tc.want || loggedOut.Load() != tc.want {
				t.Fatalf("error=%v loggedOut=%v", err, loggedOut.Load())
			}
		})
	}
}
