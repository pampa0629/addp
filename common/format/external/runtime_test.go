package external

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/addp/common/client"
	"github.com/addp/common/models"
	"github.com/apache/arrow-go/v18/arrow"
)

func TestIndependentFormatOrigin(t *testing.T) {
	for _, invalid := range []string{"http://formats.example", "https://user@formats.example", "https://formats.example:0", "https://formats.example:65536",
		"https://formats.example/reader", "https://formats.example?a", "https://formats.example#fragment", "https://localhost", "https://127.0.0.1",
		"https://[::ffff:127.0.0.1]", "https://169.254.169.254", "https://10.0.0.1", "https://[fd00::1]"} {
		if _, _, err := RuntimeOrigin(invalid); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
	if h, p, err := RuntimeOrigin("https://Reader.Example/"); err != nil || h != "reader.example" || p != 443 {
		t.Fatal(h, p, err)
	}
	if c, err := runtimeTransport.DialContext(t.Context(), "tcp", "127.0.0.1:443"); err == nil {
		c.Close()
		t.Fatal("dialed loopback")
	}
}

func TestIndependentFormatUsesTLSWithoutOwnerCredentials(t *testing.T) {
	const digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const manifest = `{"protocol":"addp.format.table/v1","descriptor":{"id":"field.sample","version":"1","format":"field_sample","data_type":"table","layouts":["single"],"identification":{"extensions":[".field"]}}}`
	page := arrowBytes(t, "DEPTH", nil, 1.25)
	calls := 0
	remote := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.TLS == nil || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Tenant-ID") != "" {
			t.Error("private context leaked")
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/formats" && r.Method == "GET" {
			io.WriteString(w, `{"format_plugins":[]}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if string(b) != "authorized bytes" || r.Method != "POST" {
			t.Error("unexpected source or verb")
		}
		switch strings.TrimPrefix(r.URL.Path, "/api/formats/field_sample/"+digest+"/") {
		case "probe":
			io.WriteString(w, `{"matched":true}`)
		case "inspect":
			io.WriteString(w, inspection)
		case "read":
			if r.URL.RawQuery != "limit=2&offset=1" {
				t.Error(r.URL.RawQuery)
			}
			w.Header().Set("Content-Type", "application/vnd.apache.arrow.stream")
			w.Write(page)
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer remote.Close()
	// Trust only the fixture certificate and direct example.com to the TLS fixture.
	original := runtimeTransport
	runtimeTransport = remote.Client().Transport.(*http.Transport).Clone()
	runtimeTransport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "example.com:443" {
			t.Error(addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, remote.Listener.Addr().String())
	}
	defer func() { runtimeTransport.CloseIdleConnections(); runtimeTransport = original }()
	response, err := DiscoverRuntime(t.Context(), "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	enabled := true
	protocol := "https"
	system := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer owner-secret" {
			t.Error("missing System auth")
		}
		switch r.URL.Path {
		case "/api/v1/system/runtime/format-bindings/field_sample":
			if !enabled {
				w.WriteHeader(404)
				return
			}
			json.NewEncoder(w).Encode(client.ExternalFormatBinding{EngineID: 7, ManifestDigest: digest, Manifest: json.RawMessage(manifest)})
		case "/api/v1/system/runtime/engine-descriptors/7":
			json.NewEncoder(w).Encode(models.EngineRuntimeDescriptor{ID: 7, EngineType: RuntimeEngineType, ConnectionStatus: "online", LifecycleState: "active", RuntimeEndpoint: &models.EngineRuntimeEndpoint{Protocol: protocol, Host: "example.com", Port: 443}})
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer system.Close()
	ctx := t.Context()
	owner := client.NewSystemServiceClient(system.URL, staticSystemServiceTokenSource("owner-secret"), system.Client())
	reader, _, err := OpenTenantTable(ctx, owner, 3, "field_sample")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := reader.Probe(ctx, []byte("authorized bytes")); err != nil || !ok {
		t.Fatal(ok, err)
	}
	source := func() Source {
		return Source{TenantID: 3, Version: "v1", Locator: "private location", Content: strings.NewReader("authorized bytes")}
	}
	table, err := reader.Inspect(ctx, source())
	if err != nil {
		t.Fatal(err)
	}
	limit := int64(2)
	rows := int64(0)
	err = reader.Read(ctx, source(), table, 1, &limit, func(b arrow.RecordBatch) error { rows += b.NumRows(); return nil })
	if err != nil || rows != 2 {
		t.Fatal(rows, err)
	}
	protocol = "http"
	if _, _, err = OpenTenantTable(ctx, owner, 3, "field_sample"); err == nil {
		t.Fatal("accepted HTTP")
	}
	enabled = false
	if _, err = reader.Probe(ctx, []byte("authorized bytes")); err == nil || calls != 4 {
		t.Fatal("disabled reader", calls, err)
	}
}
