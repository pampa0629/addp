package starrocks

import (
	"crypto/x509"
	"encoding/pem"
	"github.com/addp/common/engine/plugin"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestReadOnlyProbeTLS(t *testing.T) {
	path := filepath.Join(t.TempDir(), "probe.pem")
	if _, err := NewWithProbeCA(path); err == nil {
		t.Fatal("missing CA")
	}
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewWithProbeCA(path); err == nil {
		t.Fatal("invalid CA")
	}
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := NewWithProbeCA(path)
	if err != nil {
		t.Fatal(err)
	}
	info := plugin.ConnectionInfo{"host": "127.0.0.1", "user": "reader", "password": "fixture", "database": "business"}
	cfg, err := p.probeConfig(info)
	if err != nil || cfg.TLS == nil || cfg.TLS.InsecureSkipVerify || cfg.AllowFallbackToPlaintext {
		t.Fatal("probe did not require verified TLS")
	}
	if _, err := server.Certificate().Verify(x509.VerifyOptions{Roots: cfg.TLS.RootCAs, DNSName: "127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Certificate().Verify(x509.VerifyOptions{Roots: cfg.TLS.RootCAs, DNSName: "wrong.example"}); err == nil {
		t.Fatal("wrong name accepted")
	}
	other, err := (&Plugin{}).probeConfig(info)
	if err != nil || other.TLS != nil {
		t.Fatal("probe roots leaked")
	}
}
