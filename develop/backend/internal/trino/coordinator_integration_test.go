//go:build trino_admission

package trino

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Run by the dual-architecture Business Trino gate, inside the coordinator's
// isolated network namespace. Report only synthetic values and read evidence.
func TestNativeCoordinatorCallback(t *testing.T) {
	const dir = "/proof"
	cb := &Callbacks{}
	server, listener, err := cb.Listen("127.0.0.1:8444", dir)
	if err != nil {
		t.Fatal(err)
	}
	go server.Serve(listener)
	defer server.Close()

	ca, err := os.ReadFile(filepath.Join(dir, "client-ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("invalid fixture CA")
	}
	leaf, err := os.ReadFile(filepath.Join(dir, "coordinator.crt"))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(leaf)
	if block == nil {
		t.Fatal("invalid fixture certificate")
	}
	raw, err := os.ReadFile("/proof/sources.json")
	if err != nil {
		t.Fatal(err)
	}
	deployment, err := ReadDeployment(raw)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewCoordinator("https://127.0.0.1:8443", &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, cb, sha256.Sum256(block.Bytes), deployment)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	const query = "SELECT p.id,p.amount,m.label FROM pg_source.public.orders p JOIN mysql_source.addp_test.customers m ON p.customer_id=m.id ORDER BY p.id"
	catalogs := []string{"pg_source", "mysql_source"}
	want := Reads{
		{"pg_source", "public", "orders"}:          {"id": true, "amount": true, "customer_id": true},
		{"mysql_source", "addp_test", "customers"}: {"id": true, "label": true},
	}
	if s, ok := deployment.Source(Table{"mysql_source", "other_database", "customers"}); ok {
		t.Fatalf("unexpected MySQL namespace accepted for %s", s.Catalog)
	}
	plan, err := c.Prepare(ctx, query, catalogs, 2)
	if err != nil {
		t.Fatal(err)
	}
	facts := Reads{}
	sources := map[string]Source{
		"pg_source":    {Catalog: "pg_source", EngineID: 11, Version: 2, EngineType: "postgresql", Host: "postgres", Port: 5432, Database: "addp_test", User: "reader"},
		"mysql_source": {Catalog: "mysql_source", EngineID: 12, Version: 3, EngineType: "mysql", Host: "mysql", Port: 3306, Database: "addp_test", User: "reader"},
	}
	for _, read := range plan.Tables() {
		if read.Source != sources[read.Table.Catalog] {
			t.Fatalf("missing source registration: %v", read)
		}
		facts[read.Table] = map[string]bool{}
		for _, column := range read.Columns {
			facts[read.Table][column] = true
		}
	}
	catalogs[0] = "outside_preparation"
	// The request buffer and the observed facts now belong to the consumer.
	// Changing either must leave the prepared SQL and its physical sources intact.
	copyOfReads := plan.Tables()
	copyOfReads[0].Columns[0] = "outside_preparation"
	copyOfReads[0].Source.Version++
	if !maps.EqualFunc(want, facts, maps.Equal[map[string]bool, map[string]bool]) {
		t.Fatalf("prepare: %v", facts)
	}
	copiedPlan := *plan
	result, err := plan.Execute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := copiedPlan.Execute(ctx); err == nil || again != nil {
		t.Fatal("preparation executed twice")
	}
	b, err := json.Marshal(result.Rows)
	if err != nil || string(b) != `[[-9007199254740993,"-200.987654321098765432",null],[9007199254740993,"100.123456789012345678","中文  "]]` {
		t.Fatalf("rows: %s %v", b, err)
	}
	_, unreleased, err := c.run(ctx, query, []string{"pg_source", "mysql_source"}, Reads{Table{"pg_source", "public", "orders"}: facts[Table{"pg_source", "public", "orders"}]}, 2)
	if err == nil || unreleased != nil {
		t.Fatal("missing MySQL source accepted")
	}
	record, _ := json.Marshal(map[string]any{"source_tables": len(facts), "rows": result.Rows, "missing_mysql_denied": true, "immutable_preparation": true, "replay_denied": true})
	if err := os.WriteFile("/evidence/coordinator-callback.json", record, 0600); err != nil {
		t.Fatal(err)
	}
}
