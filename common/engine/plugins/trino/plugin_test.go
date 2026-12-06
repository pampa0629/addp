package trino

import (
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/addp/common/engine/plugin"
)

func TestConnectionUsesDedicatedProbeCA(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/info" {
			t.Errorf("unexpected probe: %s %s", r.Method, r.URL.Path)
		}
		io.WriteString(w, `{"nodeVersion":{"version":"484"},"coordinator":true,"starting":false}`)
	}))
	defer server.Close()

	host, portText, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	info := plugin.ConnectionInfo{"host": host, "port": port, "protocol": "https"}
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(caFile, certificate, 0600); err != nil {
		t.Fatal(err)
	}
	probe, err := NewWithProbeCA(caFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := probe.TestConnection(t.Context(), info); err != nil {
		t.Fatalf("probe with configured CA: %v", err)
	}
	if err := (&Plugin{}).TestConnection(t.Context(), info); err == nil {
		t.Fatal("configured trust leaked to the probe using the default system pool")
	}
	info["host"] = "localhost"
	if err := probe.TestConnection(t.Context(), info); err == nil {
		t.Fatal("probe accepted a hostname absent from the certificate")
	}
}

func TestProbeCARejectsMissingAndInvalidFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ca.pem")
	if _, err := NewWithProbeCA(path); err == nil {
		t.Fatal("missing CA file was accepted")
	}
	if err := os.WriteFile(path, []byte("invalid certificate"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewWithProbeCA(path); err == nil {
		t.Fatal("invalid CA file was accepted")
	}
}
