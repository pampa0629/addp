package dameng

import (
	"errors"
	"reflect"
	"testing"

	"github.com/addp/common/engine/plugin"
)

func TestDM8SelectReadSets(t *testing.T) {
	const engineID = 7
	item := func(schema, table string) plugin.EngineCatalogPath {
		return plugin.TabularItemPath(engineID, plugin.EngineCatalogTermSchema, schema, table)
	}
	for _, test := range []struct {
		sql   string
		paths []plugin.EngineCatalogPath
	}{
		{`SELECT * FROM owner.items WHERE id=?`, []plugin.EngineCatalogPath{item("OWNER", "ITEMS")}},
		{`SELECT a.id FROM owner.items a JOIN "Other"."items" b ON a.id=b.id WHERE a.id=?`, []plugin.EngineCatalogPath{item("OWNER", "ITEMS"), item("Other", "items")}},
		{`SELECT a.id FROM owner.items a JOIN owner.items b ON a.id=b.id`, []plugin.EngineCatalogPath{item("OWNER", "ITEMS")}},
	} {
		got, err := inspectDM8ReadSQL(test.sql, engineID)
		want, wantErr := plugin.NewQueryReadSet(test.paths...)
		if wantErr != nil || err != nil || got == nil || !reflect.DeepEqual(got.set, want) {
			t.Fatalf("read set mismatch for %q: got %v, want %v, errors %v / %v", test.sql, got, want, err, wantErr)
		}
	}
	binding, err := inspectDM8ReadSQL(`SELECT a.id FROM owner.items a WHERE a.id=?`, engineID)
	if err != nil || binding.statement != `SELECT a.id FROM "OWNER"."ITEMS" a WHERE a.id=?` {
		t.Fatalf("native statement changed bound SQL: %+v %v", binding, err)
	}
	for _, text := range []string{
		`SELECT * FROM items`, `SELECT * FROM SYS.DUAL`, `SELECT * FROM owner.items@remote`,
		`SELECT * FROM owner.items WHERE id IN (SELECT id FROM owner.control)`,
		`SELECT * FROM owner.items WHERE call_proc(id)=1`, `SELECT seq.nextval FROM owner.items`,
		`SELECT * FROM owner.items FOR UPDATE`, `SELECT * FROM owner.items; SELECT * FROM owner.control`,
		`SELECT * FROM owner.items /* dialect-specific hint */`,
	} {
		if set, err := inspectDM8ReadSQL(text, engineID); set != nil || !errors.Is(err, plugin.ErrQueryReadSetUnresolved) {
			t.Fatalf("unproven SQL %q unexpectedly had read set %v (%v)", text, set, err)
		}
	}
}
