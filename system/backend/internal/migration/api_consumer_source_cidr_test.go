package migration

import (
	"io/fs"
	"strings"
	"testing"
)

func TestAPIConsumerSourceCIDRMigrationAddsBoundedJSONPolicy(t *testing.T) {
	data, err := fs.ReadFile(EmbeddedSQL, "sql/000364_iam_api_consumer_source_cidrs.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(data)
	for _, fragment := range []string{
		"ADD COLUMN allowed_source_cidrs jsonb NOT NULL DEFAULT '[]'::jsonb",
		"jsonb_typeof(allowed_source_cidrs) = 'array'",
		"jsonb_array_length(allowed_source_cidrs) <= 64",
	} {
		if !strings.Contains(sql, fragment) {
			t.Fatalf("migration missing %q", fragment)
		}
	}
}
