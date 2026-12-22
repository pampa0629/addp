package starrocks

import (
	"crypto/x509"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/addp/common/engine/plugin"
	mysql "github.com/go-sql-driver/mysql"
)

func TestReadOnlyProbeTLS(t *testing.T) {
	info := plugin.ConnectionInfo{"host": "127.0.0.1", "user": "reader", "password": "fixture", "database": "business"}
	path := filepath.Join(t.TempDir(), "probe.pem")
	t.Setenv("SYSTEM_STARROCKS_PROBE_CA_FILE", path)
	if dsn, err := (&Plugin{}).BuildDSN(info); err == nil || dsn != "" {
		t.Fatal("missing CA")
	}
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if dsn, err := (&Plugin{}).BuildDSN(info); err == nil || dsn != "" {
		t.Fatal("invalid CA")
	}
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	p := &Plugin{}
	// Parse the actual DSN used by the grant verifier's GORM pool.
	dsn, err := p.BuildDSN(info)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil || cfg.TLS == nil || cfg.TLS.ServerName != "127.0.0.1" || cfg.TLS.InsecureSkipVerify || cfg.AllowFallbackToPlaintext || cfg.InterpolateParams {
		t.Fatal("probe did not require verified TLS")
	}
	if _, err := server.Certificate().Verify(x509.VerifyOptions{Roots: cfg.TLS.RootCAs, DNSName: "127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.Certificate().Verify(x509.VerifyOptions{Roots: cfg.TLS.RootCAs, DNSName: "wrong.example"}); err == nil {
		t.Fatal("wrong name accepted")
	}
	t.Setenv("SYSTEM_STARROCKS_PROBE_CA_FILE", "")
	if again, err := p.BuildDSN(info); err != nil || again != dsn {
		t.Fatal("loaded provider trust changed")
	}
	plain, err := (&Plugin{}).BuildDSN(info)
	if err != nil {
		t.Fatal(err)
	}
	other, err := mysql.ParseDSN(plain)
	if err != nil || other.TLS != nil {
		t.Fatal("probe roots leaked")
	}
}
