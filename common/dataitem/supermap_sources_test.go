package dataitem_test

import (
	"testing"

	"github.com/addp/common/dataitem"
	"github.com/addp/common/datatype"
	"github.com/addp/common/format"
	_ "github.com/addp/common/format/builtin"
)

func TestSuperMapWorkspaceAndUDBHaveIndependentIdentities(t *testing.T) {
	for _, tc := range []struct {
		name, attributes string
		complete         bool
	}{
		{"complete", "maps/source.udd", true}, {"missing", "", false},
		{"appended extension", "maps/source.udb.udd", false}, {"different case", "maps/Source.udd", false},
		{"other directory", "other/source.udd", false}, {"other basename", "maps/project.udd", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidates := []dataitem.Candidate{{Path: "maps/project.smwu"}, {Path: "maps/source.udb"}}
			if tc.attributes != "" {
				candidates = append(candidates, dataitem.Candidate{Path: tc.attributes})
			}
			result, err := dataitem.ResolveItems(dataitem.ResolveInput{ScopeKind: dataitem.ScopeKindContainer, Candidates: candidates})
			if err != nil {
				t.Fatal(err)
			}
			workspace, source := false, false
			for _, item := range result.Items {
				switch {
				case item.Format == "smwu":
					workspace = item.FullName == "maps/project.smwu" && item.Layout == format.LayoutSingle && item.DataType == datatype.Document
				case item.Format == "udb" && item.Layout == format.LayoutMulti:
					source = true
					if item.DataType != datatype.Container || item.FullName != "maps/source.udb" || len(item.RefList) != 2 || item.RefPaths["attributes"] != tc.attributes || item.RefPaths["main"] != item.FullName {
						t.Fatalf("unexpected UDB boundary: %+v", item)
					}
					for _, ref := range item.RefList {
						if !ref.Required || ref.Primary != (ref.Role == "main") {
							t.Fatalf("unexpected UDB member: %+v", ref)
						}
					}
				}
			}
			if !workspace || source != tc.complete {
				t.Fatalf("workspace=%t complete UDB=%t, items %+v", workspace, source, result.Items)
			}
		})
	}
}
