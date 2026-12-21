package dbtypes

import (
	"reflect"
	"testing"
)

func TestStringArrayScans(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  StringArray
	}{
		{nil, nil}, {`{}`, StringArray{}}, {`[]`, StringArray{}},
		{[]byte(" \n" + `["东","a,b",""]`), StringArray{"东", "a,b", ""}},
		{`{"东","a,b",""}`, StringArray{"东", "a,b", ""}},
	} {
		a := StringArray{"old"}
		if err := a.Scan(tc.value); err != nil || !reflect.DeepEqual(a, tc.want) {
			t.Errorf("got %v want %v: %v", a, tc.want, err)
		}
	}
	for _, input := range []string{`[null]`, `["ok",null]`, `["ok",false]`, `{NULL}`, `["x"] true`} {
		a := StringArray{"old"}
		if err := a.Scan(input); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
}
