package api

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestGridSlicePublicQueryRequiresExactBoundedSelection(t *testing.T) {
	valid := `{"variable":"/temperature","indices":[1],"x":0,"y":0,"width":64,"height":64}`
	for _, test := range []struct {
		raw string
		ok  bool
	}{
		{"locator=addp://engine/1/path/grid.nc&grid_slice=" + url.QueryEscape(valid), true},
		{"locator=x&grid_slice=" + url.QueryEscape(valid) + "&grid_slice=" + url.QueryEscape(valid), false},
		{"locator=x&grid_slice=" + url.QueryEscape(valid) + "&child_name=other", false},
		{"grid_slice=" + url.QueryEscape(valid[:len(valid)-1]+`,"axes":["/depth","/lon"]}`), true},
		{"grid_slice=" + url.QueryEscape(valid[:len(valid)-1]+`,"axes":["/lat","/lon"],"strides":[3,6]}`), true},
		{"grid_slice=" + url.QueryEscape(valid[:len(valid)-1]+`,"strides":[3,6]}`), false},
		{"grid_slice=" + url.QueryEscape(valid[:len(valid)-1]+`,"axes":["/lat","/lon"],"strides":[0,6]}`), false},
		{"grid_slice=" + url.QueryEscape(valid[:len(valid)-1]+`,"axes":["/lat","/lon"],"strides":null}`), false},
		{"grid_slice=" + url.QueryEscape(valid[:len(valid)-1]+`,"axes":["/depth","/depth"]}`), false},
		{"grid_slice=" + url.QueryEscape(valid[:len(valid)-1]+`,"axes":null}`), false},
		{"grid_slice=" + url.QueryEscape(valid[:len(valid)-1]+`,"AXES":["/x","/y"]}`), false},
		{"locator=x&grid_slice=" + url.QueryEscape(`{"variable":"/t","indices":[],"x":0,"y":0,"width":128,"height":128}`), false},
		{"locator=x&grid_slice=" + url.QueryEscape(`{"variable":"/t","indices":[9007199254740993],"x":0,"y":0,"width":1,"height":1}`), true},
		{"locator=x&grid_slice=" + url.QueryEscape(`{"variable":"/t","x":0,"y":0,"width":1,"height":1,"other":0}`), false},
		{"locator=x&grid_slice=" + url.QueryEscape(`{"variable":"/t","variable":"/t","indices":[],"x":0,"y":0,"width":1,"height":1}`), false},
		{"locator=x&grid_slice=" + url.QueryEscape(`{"variable":"/t","indices":[],"x":null,"y":0,"width":1,"height":1}`), false},
		{"locator=x&grid_slice=" + url.QueryEscape(`{"variable":"/t","indices":null,"x":0,"y":0,"width":1,"height":1}`), false},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("GET", "/preview?"+test.raw, nil)
		selection, err := gridSliceFromQuery(c)
		if (err == nil && selection != nil) != test.ok {
			t.Fatal(test.raw, selection, err)
		}
	}
}

func TestGridSliceCurtainRequiresExactBoundedCoordinates(t *testing.T) {
	valid := `{"variable":"/v","curtain":{"depth_indices":[12,2],"columns":[[0,359],[0,0],[1,1]]}}`
	tests := []struct {
		raw string
		ok  bool
	}{
		{valid, true},
		{`{"variable":"/v","curtain":null}`, false},
		{`{"variable":"/v","curtain":{"depth_indices":[2,null],"columns":[[0,0],[0,1],[1,1]]}}`, false},
		{`{"variable":"/v","curtain":{"depth_indices":[2,2],"columns":[[0,0],[0,1],[1,1]]}}`, false},
		{`{"variable":"/v","curtain":{"depth_indices":[2,3],"columns":[[0,0,3],[0,1],[1,1]]}}`, false},
		{`{"variable":"/v","curtain":{"depth_indices":[2,3],"columns":[[0,0],[0,-1],[1,1]]}}`, false},
		{`{"variable":"/v","curtain":{"depth_indices":[2,3],"columns":[[0,0],[0,null],[1,1]]}}`, false},
		{`{"variable":"/v","curtain":{"depth_indices":[2,3],"columns":[[0,0],[0,1],[1,1]],"direction":"z"}}`, false},
		{`{"variable":"/v","x":0,"curtain":{"depth_indices":[2,3],"columns":[[0,0],[0,1],[1,1]]}}`, false},
	}
	for _, tt := range tests {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("GET", "/preview?locator=x&grid_slice="+url.QueryEscape(tt.raw), nil)
		result, err := gridSliceFromQuery(c)
		if (err == nil && result != nil) != tt.ok {
			t.Fatalf("%s: got selection %v, err %v", tt.raw, result, err)
		}
	}
}

func TestGridSliceCannotReadRawValuesWithPreviewPermissionOnly(t *testing.T) {
	h := &ExplorerHandler{}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/preview?locator=x&grid_slice="+url.QueryEscape(`{"variable":"/t","indices":[],"x":0,"y":0,"width":1,"height":1}`), nil)
	// No raw-content role permission: reject before resolver, Meta or Runtime IO.
	h.Preview(c)
	if w.Code != 403 {
		t.Fatalf("raw read without content permission: %d", w.Code)
	}
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/preview?locator=x&grid_slice="+url.QueryEscape(`{"variable":"/v","curtain":{"depth_indices":[0,1],"columns":[[0,0],[1,0],[0,1]]}}`), nil)
	h.Preview(c)
	if w.Code != 403 {
		t.Fatalf("curtain raw read without content permission: %d", w.Code)
	}
}

func TestGridSliceBatchQuery(t *testing.T) {
	window := `{"variable":"/v","indices":[0],"x":0,"y":0,"width":64,"height":64}`
	curtain := `{"variable":"/v","curtain":{"depth_indices":[12,2],"columns":[[0,359],[0,0],[1,1]]}}`
	valid := `{"batch":[` + window + "," + curtain + `]}`
	for _, raw := range []string{valid, `{"batch":[]}`, `{"batch":[` + window + `]}`, `{"batch":[null,` + window + `]}`,
		`{"batch":[` + window + "," + valid + `]}`, `{"batch":[` + window + "," + curtain + `],"x":0}`,
		`{"batch":[` + window + "," + window + "," + window + "," + window + `]}`,
		`{"batch":[` + curtain + "," + curtain + "," + curtain + "," + curtain + "," + curtain + `]}`,
		strings.Replace(valid, "[0]", "[null]", 1), strings.Replace(valid, `"/v"`, `"/t"`, 1),
		strings.Replace(valid, `"x":0`, `"x":0,"x":1`, 1), valid + "{}"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("GET", "/preview?locator=x&grid_slice="+url.QueryEscape(raw), nil)
		got, err := gridSliceFromQuery(c)
		if raw != valid {
			if err == nil {
				t.Fatalf("accepted %s", raw)
			}
			continue
		}
		if err != nil || len(got) != 2 || got[1].Curtain == nil {
			t.Fatal(got, err)
		}
		(&ExplorerHandler{}).Preview(c)
		if w.Code != 403 {
			t.Fatalf("batch without read permission: %d", w.Code)
		}
	}
}
