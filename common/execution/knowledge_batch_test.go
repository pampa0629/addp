package execution

import (
	"encoding/json"
	"strings"
	"testing"
)

// Synthetic output from Knowledge's v1 freeze_batch_config, including a
// segment ordering ("a/z" precedes "a-b") different from plain string sort.
func TestKnowledgeBatchCrossLanguage(t *testing.T) {
	const raw = `{"version":1,"batch_id":"66d1ea1d-2ba2-4a9d-8182-a32855b556c5","library_id":2,"entries":[{"engine_id":4,"item_id":7,"relative_path":"a/z","source_digest":"ed41915c09594a9cfbd60c7094cde97444d46c73277d2d84947f73edfc251742","format":"pdf","item_type":"object","storage_ref":"bucket/文档 #1.pdf","fingerprint":"64bb55349e1515cd57b19c37197e74452ab7614383cbeac98a1d322e617a8e48"},{"engine_id":4,"item_id":8,"relative_path":"a-b","source_digest":"9e7a0b2be7b160afbb2ffb574dde48da40f984179caf9d28417abdce9fd5d2fa","format":"markdown","item_type":"file","storage_ref":"docs/README","fingerprint":"005b5f3d32683040c2f63e1061771e65e161348fe165278dbf04f4eaa03166ee"},{"engine_id":4,"item_id":9,"relative_path":"b","source_digest":"ab5aa97074c454a0632057e704220d9a6678fbf773a0a5806fc09b8173b07309","format":"text","item_type":"file","storage_ref":"docs/notes","fingerprint":"0d617dfa2dbc95f57be9516afa35484ed68d29ad80a3fccaf005c04cca467857"}]}`
	b, digest, err := ParseKnowledgeBatch([]byte(raw))
	if err != nil || len(b.Entries) != 3 || digest != "6a6a87a135fb01e57cd15f059f3e9f2d9476e514e4884002181624e76a43fca0" {
		t.Fatal(digest, err)
	}
	for _, pair := range [][2]string{
		{`"version":1`, `"version":1,"version":1`},
		{`"item_id":7`, `"item_id":7,"path":"other"`},
		{`"item_id":7`, `"Item_ID":7`},
		{`"item_id":7`, `"item_id":8`},
		{`"library_id":2`, `"library_id":2.0`},
		{"bucket/文档", "new/文档"}, {"a/z", "a/../z"}, {"a/z", "b/x"}, {"a/z", "a-b"}, {"ed419", "ED419"}, {"pdf", "docx"}, {"66d1ea", "66D1EA"},
	} {
		if _, _, err := ParseKnowledgeBatch([]byte(strings.Replace(raw, pair[0], pair[1], 1))); err == nil {
			t.Fatal("accepted", pair)
		}
	}
	for _, entries := range [][]KnowledgeDocument{nil, {}, make([]KnowledgeDocument, 101)} {
		b.Entries = entries
		body, _ := json.Marshal(b)
		if _, _, err := ParseKnowledgeBatch(body); err == nil {
			t.Fatal(len(entries))
		}
	}
}
