package engineaccess

import (
	"encoding/json"
	"testing"

	_ "github.com/addp/common/engine/plugins/mysql"
	_ "github.com/addp/common/engine/plugins/postgresql"
)

func TestDevelopSQLWriteTarget(t *testing.T) {
	cases := map[string]string{
		"UPDATE biz.dst SET v=v+1 WHERE id IN (1,2)":                       "update",
		"INSERT INTO biz.dst(id,v) VALUES (1,2),(2,3)":                     "insert",
		"DELETE FROM biz.dst":                                              "delete",
		"UPDATE biz.dst SET v=(SELECT v FROM biz.src)":                     "",
		"UPDATE biz.dst SET v=unknown_fn(1)":                               "",
		"UPDATE biz.dst SET v=1; DELETE FROM biz.src":                      "",
		"INSERT INTO biz.dst SELECT * FROM biz.src":                        "",
		"INSERT INTO biz.dst VALUES (1,2) ON CONFLICT DO NOTHING":          "",
		"INSERT INTO biz.dst VALUES (1,2) ON DUPLICATE KEY UPDATE v=2":     "",
		"WITH t AS (DELETE FROM biz.src RETURNING id) DELETE FROM biz.dst": "",
		"DELETE FROM biz.dst USING biz.src WHERE src.id=dst.id":            "",
		"UPDATE biz.dst JOIN biz.src ON dst.id=src.id SET dst.v=src.v":     "",
		"DELETE FROM biz.dst RETURNING *":                                  "",
		"TRUNCATE TABLE biz.dst":                                           "",
		"UPDATE information_schema.tables SET v=1":                         "",
	}
	for _, kind := range []string{"postgresql", "mysql"} {
		for sql, want := range cases {
			t.Run(kind+"/"+sql, func(t *testing.T) {
				raw, _ := json.Marshal(map[string]any{"engine_id": 5, "content": map[string]string{"query_type": "sql", "query": sql}})
				run := sqlWriteExecution{ExecutionConfig: string(raw)}
				path, action, err := run.target(kind, "biz", 5)
				if want == "" {
					if err == nil {
						t.Fatal("unexpected authorization target", path, action)
					}
					return
				}
				if err != nil || path.EngineID != 5 || len(path.Segments) != 3 || path.Segments[1].Name != "biz" || path.Segments[2].Name != "dst" || action != want {
					t.Fatal(path, action, err)
				}
				if _, _, err := run.target(kind, "biz", 6); err == nil {
					t.Fatal("wrong engine accepted")
				}
			})
		}
		run := sqlWriteExecution{ExecutionConfig: `{"engine_id":5,"content":{"query_type":"sql","query":"UPDATE biz.dst SET v=:value"},"runtime_parameters":{"value":3}}`}
		if _, action, err := run.target(kind, "biz", 5); err != nil || action != "update" {
			t.Fatal(kind, action, err)
		}
	}
}
