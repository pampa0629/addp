package inference_runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/inference"
)

func TestInferenceRuntimeCapabilitiesMatchProvider(t *testing.T) {
	p := &Plugin{}
	if err := plugin.ValidatePluginCapabilities(p); err != nil {
		t.Fatal(err)
	}
	caps := p.Capabilities()
	if caps.Compute == nil || caps.Compute.Inference == nil || caps.Compute.Inference.RuntimeAPI != "addp.inference/v1" {
		t.Fatalf("unexpected inference capability: %#v", caps.Compute)
	}
}

func TestConnectionUsesReadyHealthEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/health/ready" {
			t.Fatalf("unexpected health request: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil {
		t.Fatal(err)
	}
	connInfo := plugin.ConnectionInfo{
		"protocol": parsed.Scheme,
		"host":     parsed.Hostname(),
		"port":     port,
	}
	if err := (&Plugin{}).TestConnection(context.Background(), connInfo); err != nil {
		t.Fatal(err)
	}
}

func TestSemanticProfileUsesDedicatedRoute(t *testing.T) {
	for _, tc := range []struct{ op, route string }{
		{inference.OperationSemanticSegment, "semantic"}, {inference.OperationPromptSegment, "prompt"}, {inference.OperationOrientedDetection, "detection"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/inference/internal/"+tc.route+"/profiles/resolve" || r.Header.Get("Authorization") != "Bearer develop" {
					t.Error("unexpected resolution request")
					return
				}
				http.Redirect(w, r, "/unexpected", 307)
			}))
			defer server.Close()
			parsed, _ := url.Parse(server.URL)
			port, _ := strconv.Atoi(parsed.Port())
			_, err := (&Plugin{}).ResolveProfile(t.Context(), plugin.ConnectionInfo{"protocol": parsed.Scheme, "host": parsed.Hostname(), "port": port}, inference.ResolveProfileRequest{Operation: tc.op, CallerToken: "develop"})
			if err == nil {
				t.Fatal("followed recognition redirect")
			}
		})
	}
}
