package authorizationfacts

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/addp/common/engine/plugin"
	gitplugin "github.com/addp/common/engine/plugins/git"
)

func TestIdentityQueryDistinguishesCapacityFromInvalidInput(t *testing.T) {
	query := IdentityQuery{EngineID: 2, Page: 1, PageSize: 20, FingerprintFilter: "include"}
	for i := 0; i <= MaxIdentityQueryFingerprints; i++ {
		query.Fingerprints = append(query.Fingerprints, fmt.Sprintf("%064x", i))
	}
	if err := query.Validate(); !errors.Is(err, ErrIdentityQueryCapacity) {
		t.Fatalf("20001 complete fingerprints: %v", err)
	}
	query.Fingerprints = query.Fingerprints[:MaxIdentityQueryFingerprints]
	if err := query.Validate(); err != nil {
		t.Fatalf("20000 complete fingerprints: %v", err)
	}
	query.FingerprintFilter = "invalid"
	if err := query.Validate(); err == nil || errors.Is(err, ErrIdentityQueryCapacity) {
		t.Fatalf("invalid filter classified as capacity: %v", err)
	}
}

func TestIdentityQueryRejectsAmbiguousOrUnboundedFilters(t *testing.T) {
	base := IdentityQuery{EngineID: 2, Page: 1, PageSize: 20}
	for _, change := range []func(*IdentityQuery){
		func(q *IdentityQuery) { q.EngineID = 0 }, func(q *IdentityQuery) { q.Page = 0 }, func(q *IdentityQuery) { q.PageSize = 101 },
		func(q *IdentityQuery) { q.Search = "\x00" }, func(q *IdentityQuery) { q.Search = strings.Repeat("a", 513) },
		func(q *IdentityQuery) { q.FingerprintFilter = "all" }, func(q *IdentityQuery) { q.Fingerprints = []string{strings.Repeat("a", 64)} },
		func(q *IdentityQuery) { q.FingerprintFilter = "include"; q.Fingerprints = []string{"invalid"} },
		func(q *IdentityQuery) {
			q.FingerprintFilter = "include"
			q.Fingerprints = []string{strings.Repeat("a", 64), strings.Repeat("a", 64)}
		},
		func(q *IdentityQuery) {
			q.FingerprintFilter = "exclude"
			q.Fingerprints = make([]string, MaxIdentityQueryFingerprints+1)
		},
	} {
		q := base
		change(&q)
		if q.Validate() == nil {
			t.Fatal("invalid query accepted")
		}
	}
	for _, mode := range []string{"", "include", "exclude"} {
		q := base
		q.FingerprintFilter = mode
		if err := q.Validate(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIdentityPageBindsMembershipAndOrdering(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	query := IdentityQuery{EngineID: 2, Page: 1, PageSize: 20, FingerprintFilter: "include", Fingerprints: []string{a}}
	page := IdentityPage{Data: []DataItemIdentity{{ItemFingerprint: a, EngineID: 2, Name: "n", FullName: "s.n", ItemType: "table", Ancestors: []IdentityNode{{ID: 1, Name: "outdoor", NodeType: "schema"}}}}, Total: 1, Page: 1, PageSize: 20, TotalPages: 1}
	if err := page.Validate(query); err != nil {
		t.Fatal(err)
	}
	query.Fingerprints = []string{b}
	if page.Validate(query) == nil {
		t.Fatal("include mismatch accepted")
	}
	query.FingerprintFilter = "exclude"
	query.Fingerprints = []string{a}
	if page.Validate(query) == nil {
		t.Fatal("excluded identity returned")
	}
	query.FingerprintFilter = ""
	query.Fingerprints = nil
	page.Data = append(page.Data, page.Data[0])
	page.Total = 2
	if page.Validate(query) == nil {
		t.Fatal("duplicate identity accepted")
	}
	page.Data[0].ItemFingerprint = b
	if page.Validate(query) == nil {
		t.Fatal("unordered identities accepted")
	}
}

func TestIdentityAncestorsRejectIncompleteOrCyclicChains(t *testing.T) {
	for _, nodes := range [][]IdentityNode{nil, {}, {{ID: 0, NodeType: "schema"}}, {{ID: 1}}, {{ID: 1, NodeType: "schema"}, {ID: 1, NodeType: "schema"}}} {
		if ValidateIdentityAncestors(nodes) == nil {
			t.Fatalf("invalid ancestors accepted: %+v", nodes)
		}
	}
	if err := ValidateIdentityAncestors([]IdentityNode{{ID: 1, NodeType: "server"}, {ID: 2, NodeType: "schema", Name: "A.b/slash"}}); err != nil {
		t.Fatal(err)
	}
}

func TestIdentityPageRejectsNonDirectParentRows(t *testing.T) {
	parent := plugin.FileDirectoryPath(2, "exports")
	query := IdentityQuery{EngineID: 2, Parent: &parent, Page: 1, PageSize: 100}
	row := DataItemIdentity{ItemFingerprint: strings.Repeat("a", 64), EngineID: 2, Name: "a.csv", FullName: "exports/a.csv", ItemType: "file", Ancestors: []IdentityNode{{ID: 1, NodeType: "root"}, {ID: 2, NodeType: "dir", Name: "exports"}}}
	page := IdentityPage{Data: []DataItemIdentity{row}, Total: 1, Page: 1, PageSize: 100, TotalPages: 1}
	if err := page.Validate(query); err != nil {
		t.Fatal(err)
	}
	page.Data[0].Ancestors[1].Name = "exports2"
	if page.Validate(query) == nil {
		t.Fatal("sibling accepted")
	}
	page.Data[0].Ancestors[1].Name = "exports"
	page.Data[0].Ancestors = append(page.Data[0].Ancestors, IdentityNode{ID: 3, NodeType: "dir", Name: "nested"})
	if page.Validate(query) == nil {
		t.Fatal("descendant accepted")
	}
	page.Data[0].Name = "nested"
	page.Data[0].FullName = "exports/nested"
	if err := page.Validate(query); err != nil {
		t.Fatal("whole container rejected", err)
	}
	parent.EngineID = 3
	if query.Validate() == nil {
		t.Fatal("foreign parent accepted")
	}
	parent.EngineID = 2
	parent.Segments[1].Kind = "file"
	if query.Validate() == nil {
		t.Fatal("malformed parent accepted")
	}
}

func TestGitIdentityDirectChildRequiresTypedRef(t *testing.T) {
	for _, name := range []string{"main", "feature/%2F", strings.Repeat("字", 255)} {
		parent := gitplugin.RefPath(49, []string{"team"}, "repo", gitplugin.KindBranch, name)
		ref := &parent.Segments[3]
		item := DataItemIdentity{ItemType: "file", Name: "README.md", FullName: parent.StoragePath() + "/README.md",
			Ancestors: []IdentityNode{{NodeType: "service"}, {NodeType: "namespace", Name: "team"}, {NodeType: "repository", Name: "repo"}, {NodeType: "ref", Name: ref.GitRefNodeName()}}}
		if !identityDirectChild(item, parent) {
			t.Errorf("branch file rejected for %q", name)
		}
		ref.Kind = gitplugin.KindTag
		if identityDirectChild(item, parent) {
			t.Error("branch file accepted under tag")
		}
		item.Ancestors[3].Name = ref.GitRefNodeName()
		if identityDirectChild(item, parent) {
			t.Error("tag ancestry accepted with branch full name")
		}
	}
}
