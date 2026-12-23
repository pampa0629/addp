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

func TestClickHouseDeploymentRequiresDistinctEndpointAndInstance(t *testing.T) {
	source := Source{Catalog: "events", EngineID: 13, Version: 4, EngineType: "clickhouse",
		Host: "ch", Port: 9000, Database: "business", User: "registered", JDBCHost: "ch", JDBCUser: "reader",
		JDBCPort: 8123, ServerUUID: "cb9ef261-3d80-4beb-87bd-4a245589d684"}
	read := func(s Source) (*Deployment, error) {
		t.Helper()
		raw, err := json.Marshal([]Source{s})
		if err != nil {
			t.Fatal(err)
		}
		return ReadDeployment(raw)
	}
	deployment, err := read(source)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := deployment.Source(Table{"events", "business", "orders"}); !ok || got != source {
		t.Fatalf("ClickHouse binding changed: %+v", got)
	}
	if _, ok := deployment.Source(Table{"events", "other", "orders"}); ok {
		t.Fatal("different database admitted")
	}
	for _, bad := range []struct {
		kind string
		port uint16
		uuid string
	}{
		{"clickhouse", 0, source.ServerUUID},
		{"clickhouse", 9000, source.ServerUUID},
		{"clickhouse", 8123, ""},
		{"clickhouse", 8123, "00000000-0000-0000-0000-000000000000"},
		{"clickhouse", 8123, "invalid"},
		{"mysql", 8123, source.ServerUUID},
		{"postgresql", 8123, ""},
	} {
		other := source
		other.EngineType, other.JDBCPort, other.ServerUUID = bad.kind, bad.port, bad.uuid
		if _, err := read(other); err == nil {
			t.Fatalf("invalid catalog admitted: %+v", bad)
		}
	}
}

func TestStarRocksDeploymentRequiresPinnedFECertificate(t *testing.T) {
	source := Source{Catalog: "sr", EngineID: 14, Version: 2, EngineType: "starrocks",
		Host: "starrocks", Port: 9030, Database: "default_catalog", User: "registered", JDBCHost: "starrocks", JDBCUser: "reader",
		ServerCertificateSHA256: "d168a31e5f3e9ee531bdcb7a645f55ff0385d2ee4074936e5e826987caddd613"}
	read := func(s Source) (*Deployment, error) {
		t.Helper()
		raw, err := json.Marshal([]Source{s})
		if err != nil {
			t.Fatal(err)
		}
		return ReadDeployment(raw)
	}
	deployment, err := read(source)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := deployment.Source(Table{"sr", "default_catalog", "orders"}); !ok || got != source {
		t.Fatalf("StarRocks binding changed: %+v", got)
	}
	if _, ok := deployment.Source(Table{"sr", "other_catalog", "orders"}); ok {
		t.Fatal("different StarRocks database admitted")
	}
	for _, bad := range []string{"", "not-a-fingerprint", "000000000000000000000000000000000000000000000000000000000000000g"} {
		other := source
		other.ServerCertificateSHA256 = bad
		if _, err := read(other); err == nil {
			t.Fatalf("invalid StarRocks certificate fingerprint admitted: %q", bad)
		}
	}
}

func TestDorisSealedReplica(t *testing.T) {
	source := Source{Catalog: "dor", EngineType: "doris", EngineID: 41, Version: 1, Host: "primary", Port: 9030, Database: "business", User: "owner",
		JDBCHost: "sealed", JDBCUser: "reader", ServerCertificateSHA256: fmt.Sprintf("%064x", 1),
		Replica: &DorisReplica{EngineID: 42, Version: 2, Host: "sealed", Port: 9030, User: "reader", FE: "fe_1", ClusterID: 120, Table: "customers", Partitions: "1:2,3:4", Sealed: true}}
	read := func(s Source) (*Deployment, error) {
		b, err := json.Marshal([]Source{s})
		if err != nil {
			t.Fatal(err)
		}
		return ReadDeployment(b)
	}
	d, err := read(source)
	if err != nil {
		t.Fatal(err)
	}
	table := Table{"dor", "business", "customers"}
	got, ok := d.Source(table)
	if !ok || got.EngineID != 41 || *got.Replica != *source.Replica {
		t.Fatal("lost replica binding")
	}
	got.Replica.Table = "altered"
	if _, ok := d.Source(table); !ok {
		t.Fatal("deployment is mutable")
	}
	for _, other := range []Table{{"dor", "business", "altered"}, {"dor", "other", "customers"}} {
		if _, ok := d.Source(other); ok {
			t.Fatal(other)
		}
	}
	for i, change := range []func(*Source){
		func(s *Source) { s.Replica = nil }, func(s *Source) { s.Replica.EngineID = s.EngineID }, func(s *Source) { s.EngineType = "starrocks" },
		func(s *Source) { s.JDBCHost = s.Host }, func(s *Source) { s.Replica.Host = s.Host; s.JDBCHost = s.Host }, func(s *Source) { s.Replica.Sealed = false },
		func(s *Source) { s.Replica.Version = 0 }, func(s *Source) { s.Replica.Partitions = "1:2,1:3" }, func(s *Source) { s.Replica.Partitions = "1:0" },
		func(s *Source) { s.ServerCertificateSHA256 = "" }, func(s *Source) { s.Replica.User = "admin"; s.JDBCUser = "admin" },
	} {
		bad := source.clone()
		change(&bad)
		if _, err := read(bad); err == nil {
			t.Errorf("accepted invalid binding %d", i)
		}
	}
}
