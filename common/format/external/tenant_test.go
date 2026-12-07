package external

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/format"
	"github.com/addp/common/models"
	"github.com/apache/arrow-go/v18/arrow"
)

func TestTenantFormatReaderUsesActiveSystemDeployment(t *testing.T) {
	const digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const kind = format.FormatType("well_log_las")
	var calls int
	body := arrowBytes(t, "DEPTH", 1.0, 2.0, 3.0)
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if !strings.HasPrefix(r.URL.Path, "/api/formats/well_log_las/"+digest+"/") || r.Header.Get("Authorization") != "Bearer tenant-token" {
			t.Errorf("unexpected host call %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/inspect"):
			_, _ = w.Write([]byte(inspection))
		case strings.HasSuffix(r.URL.Path, "/read"):
			w.Header().Set("Content-Type", "application/vnd.apache.arrow.stream")
			_, _ = w.Write(body)
		default:
			_, _ = w.Write([]byte(`{"matched":true}`))
		}
	}))
	defer host.Close()
	hostURL, _ := url.Parse(host.URL)
	port, _ := strconv.Atoi(hostURL.Port())
	manifest := format.ExternalTableRelease{Protocol: format.ExternalTableProtocol, Descriptor: format.FormatDescriptor{ID: "geology.well-log-las", Version: "1", Format: kind, DataType: "table", Layouts: []string{"single"}}}
	manifest.Descriptor.Identification.Extensions = []string{".las"}
	raw, _ := json.Marshal(manifest)
	binding := client.ExternalFormatBinding{EngineID: 7, ManifestDigest: digest, Manifest: raw}
	enabled := true
	sys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tenant-token" {
			t.Error("missing System service token")
		}
		switch r.URL.Path {
		case "/api/v1/system/runtime/format-bindings":
			if r.URL.Query().Get("extension") != ".las" {
				t.Error(r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode([]client.ExternalFormatBinding{binding})
		case "/api/v1/system/runtime/format-bindings/well_log_las":
			if !enabled {
				w.WriteHeader(404)
				return
			}
			_ = json.NewEncoder(w).Encode(binding)
		case "/api/v1/system/runtime/engine-descriptors/7":
			_ = json.NewEncoder(w).Encode(models.EngineRuntimeDescriptor{ID: 7, EngineType: "geopython_workflow", IsBuiltin: true, LifecycleState: "active", RuntimeEndpoint: &models.EngineRuntimeEndpoint{Protocol: "http", Host: hostURL.Hostname(), Port: port}})
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer sys.Close()
	owner := client.NewSystemServiceClient(sys.URL, staticSystemServiceTokenSource("tenant-token"), sys.Client()).WithTenantID(3)
	rows, err := owner.ExternalFormatCandidates(t.Context(), ".las")
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	reader, _, err := OpenTenantTable(t.Context(), owner, 3, kind)
	if err != nil {
		t.Fatal(err)
	}
	if matched, err := reader.Probe(t.Context(), []byte("~V")); err != nil || !matched {
		t.Fatal(matched, err)
	}
	source := func(id uint) Source {
		return Source{TenantID: id, Version: "v1", Locator: "approved", Content: strings.NewReader("~V")}
	}
	if _, err := reader.Inspect(t.Context(), source(4)); err == nil {
		t.Fatal("sent another tenant source")
	}
	inspected, err := reader.Inspect(t.Context(), source(3))
	if err != nil {
		t.Fatal(err)
	}
	delivered := 0
	err = reader.Read(t.Context(), source(3), inspected, 0, nil, func(batch arrow.RecordBatch) error { delivered++; enabled = false; return nil })
	if err == nil || delivered != 1 {
		t.Fatal("disabled mid-stream", delivered, err)
	}
	enabled = true
	manifest.Descriptor.Version = "2"
	binding.Manifest, _ = json.Marshal(manifest)
	if _, err := reader.Probe(t.Context(), []byte("~V")); err == nil {
		t.Fatal("stale reader sent source")
	}
	enabled = false
	if _, err := reader.Probe(t.Context(), []byte("~V")); err == nil || calls != 3 {
		t.Fatal("disabled reader sent source", calls, err)
	}
}

type staticSystemServiceTokenSource string

func (s staticSystemServiceTokenSource) Token(context.Context, uint) (string, error) {
	return string(s), nil
}
func (s staticSystemServiceTokenSource) PlatformToken(context.Context) (string, error) {
	return string(s), nil
}
