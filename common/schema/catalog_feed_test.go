package schema

import (
	"slices"
	"strings"
	"testing"
)

func TestCatalogFeedAllocator(t *testing.T) {
	if _, err := catalogLog("other"); err == nil {
		t.Fatal("unknown owner accepted")
	}
	for _, owner := range strings.Fields("meta model develop service standard workbench") {
		t.Run(owner, func(t *testing.T) {
			table, err := catalogLog(owner)
			if err != nil {
				t.Fatal(err)
			}
			scripts := MySQLCatalogTriggers(owner, []string{"capture"})
			header := mysqlTriggerHeader.FindStringSubmatch(scripts[0])
			if len(scripts) != 2 || scripts[1] != "capture" || header == nil || header[2] != "BEFORE" || header[3] != "INSERT" || header[4] != table {
				t.Fatal(scripts)
			}
			for _, q := range []string{"ON DUPLICATE KEY UPDATE last_seq=last_seq+1", "WHERE tenant_id=NEW.tenant_id FOR UPDATE", "SET NEW.feed_seq=assigned"} {
				if !strings.Contains(scripts[0], q) {
					t.Fatal(q)
				}
			}
			pg := strings.Join(postgresFeedDDL(owner, table), "\n")
			for _, q := range []string{"UPDATE " + owner + "." + table + " SET feed_seq=id WHERE feed_seq IS NULL", "GREATEST(p.last_seq,EXCLUDED.last_seq)", "RETURNING last_seq INTO NEW.feed_seq", "BEFORE INSERT ON " + owner + "." + table, "UNIQUE INDEX IF NOT EXISTS uq_catalog_feed_seq ON " + owner + "." + table + " (tenant_id,feed_seq)"} {
				if !strings.Contains(pg, q) {
					t.Fatal(q)
				}
			}
		})
	}
}

func TestCatalogTriggerUpgradeRequiresExactPredecessor(t *testing.T) {
	want := mysqlTrigger{Name: "catalog_documents_delete", Timing: "AFTER", Event: "DELETE", TableName: "documents", Body: "new", Definer: "installer@%", Position: 1}
	old := want
	old.Body = "old"
	if !matchesPredecessor(old, want, "old") || matchesPredecessor(old, want, "") || matchesPredecessor(old, want, "unexpected") {
		t.Fatal("incorrect body check")
	}
	for _, modify := range []func(*mysqlTrigger){
		func(m *mysqlTrigger) { m.Definer = "other@%" },
		func(m *mysqlTrigger) { m.TableName = "other" },
		func(m *mysqlTrigger) { m.Position++ },
		func(m *mysqlTrigger) { m.Event = "UPDATE" },
	} {
		changed := old
		modify(&changed)
		if matchesPredecessor(changed, want, "old") {
			t.Fatal(changed)
		}
	}
}

func TestCheckedColumnDDL(t *testing.T) {
	const alter = "ALTER TABLE data_item_changes "
	const modify = "MODIFY COLUMN feed_seq BIGINT NOT NULL DEFAULT 0"
	const check = "ADD CONSTRAINT ck_catalog_feed_seq CHECK (feed_seq > 0)"
	for _, tc := range []struct {
		change              string
		installed, separate bool
		want                []string
	}{
		{modify, false, false, []string{alter + modify + ", " + check}},
		{modify, false, true, []string{alter + modify, alter + check}},
		{"", false, true, []string{alter + check}},
		{"", true, true, nil},
		{modify, true, true, []string{alter + modify}},
	} {
		got := checkedColumnDDL("data_item_changes", tc.change, "ck_catalog_feed_seq", "feed_seq > 0", tc.installed, tc.separate)
		if !slices.Equal(got, tc.want) {
			t.Errorf("got %v, want %v", got, tc.want)
		}
	}
}
