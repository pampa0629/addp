package trino

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeploymentKeepsRegistrationAndJDBCConnectionDistinct(t *testing.T) {
	for _, tt := range []struct {
		name, host, jdbcHost, jdbcUser string
		valid                          bool
	}{
		{"same DNS host", "postgres", "POSTGRES", "trino_reader", true},
		{"localhost from Docker", "localhost", "host.docker.internal", "trino_reader", true},
		{"IPv4 loopback from Docker", "127.0.0.1", "host.docker.internal", "trino_reader", true},
		{"different server", "postgres", "pg-twin", "trino_reader", false},
		{"Docker alias for remote source", "postgres", "host.docker.internal", "trino_reader", false},
		{"unspecified JDBC host", "postgres", "", "trino_reader", false},
		{"unspecified JDBC user", "postgres", "postgres", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			source := Source{Catalog: "pg", EngineID: 11, Version: 2, EngineType: "postgresql",
				Host: tt.host, Port: 5432, Database: "business", User: "registered_user",
				JDBCHost: tt.jdbcHost, JDBCUser: tt.jdbcUser}
			raw, err := json.Marshal([]Source{source})
			if err != nil {
				t.Fatal(err)
			}
			deployment, err := ReadDeployment(raw)
			if !tt.valid {
				if err == nil {
					t.Fatal("accepted an unapproved JDBC connection")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, ok := deployment.Source(Table{Catalog: "pg"})
			if !ok || got != source {
				t.Fatalf("source binding changed: %+v", got)
			}
		})
	}
}

func TestRegisteredEndpointRequiresApprovedLeaf(t *testing.T) {
	var submissions atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		submissions.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	root := t.TempDir()
	dir := filepath.Join(root, "coordinators", "2", "3", "4")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "client-ca.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	write(filepath.Join(dir, "sources.json"), []byte(`[{"catalog":"pg","engine_id":11,"version":2,"engine_type":"postgresql","host":"pg","port":5432,"database":"example","user":"reader","jdbc_host":"pg","jdbc_user":"trino_reader"}]`))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	run := func(pin [sha256.Size]byte) {
		t.Helper()
		write(filepath.Join(dir, "coordinator.json"), fmt.Appendf(nil, `{"endpoint":%q,"certificate_sha256":"%x"}`, server.URL, pin))
		cb := &Callbacks{}
		engine, err := cb.OpenCoordinator(root, 2, 3, 4, server.URL)
		if err != nil {
			t.Fatal(err)
		}
		if plan, err := engine.Prepare(ctx, "SELECT id FROM pg.public.t", []string{"pg"}, 1); err == nil || plan != nil {
			t.Fatal("server did not authorize a query")
		}
	}
	run(sha256.Sum256([]byte("other coordinator")))
	if submissions.Load() != 0 {
		t.Fatal("phase credential reached an unapproved coordinator")
	}
	run(sha256.Sum256(server.Certificate().Raw))
	if submissions.Load() != 1 {
		t.Fatal("approved coordinator did not receive preparation")
	}
}
