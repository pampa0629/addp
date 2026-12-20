package repository

import (
	"strings"
	"testing"
)

func TestCatalogUpgradeReplacesOnlyRootDeletes(t *testing.T) {
	var scripts []string
	for _, r := range mysqlCatalogResources {
		scripts = append(scripts, r.triggers()...)
	}
	old := previousCatalogDeletes(scripts)
	if len(old) != 5 {
		t.Fatalf("expected five root deletes, got %d", len(old))
	}
	for _, r := range mysqlCatalogResources {
		found := false
		for script, body := range old {
			if strings.Contains(script, "\nAFTER DELETE ON "+r.root+" FOR EACH ROW\n") {
				found = strings.Contains(body, "ORDER BY c.id DESC") && strings.HasSuffix(script, strings.Replace(body, "ORDER BY c.id DESC", "ORDER BY c.feed_seq DESC", 1))
			}
		}
		if !found {
			t.Fatal(r.root)
		}
	}
}
