package migration

import (
	"io/fs"
	"strings"
	"testing"
)

func TestSourceReadRequestsMigrationKeepsIntentSeparateFromGrant(t *testing.T) {
	raw, err := fs.ReadFile(EmbeddedSQL, "sql/000370_source_read_requests.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(raw)
	for _, want := range []string{
		"CREATE TABLE system.source_read_requests",
		"CREATE UNIQUE INDEX uq_source_read_requests_pending",
		"WHERE status = 'pending'",
		"requested_action text NOT NULL DEFAULT 'read'",
		"status IN ('pending','approved','rejected','expired','cancelled')",
		"source_locator text NOT NULL",
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("migration missing %q", want)
		}
	}
	if strings.Contains(sql, "engine_access_grants") {
		t.Fatal("source-read request migration must not create or write engine grants")
	}
}
