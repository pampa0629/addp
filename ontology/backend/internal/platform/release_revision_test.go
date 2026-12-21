package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Use the same merge base as the platform gate. Local make exports BASE_REF
// when specified; an unstaged candidate is compared with the committed HEAD.
func TestPlatformReleaseRevision(t *testing.T) {
	base := os.Getenv("ADDP_PLATFORM_REVIEW_BASE")
	if base == "" {
		base = os.Getenv("BASE_REF")
	}
	if base == "" {
		base = "HEAD"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	git := func(args ...string) []byte {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Env = append(os.Environ(), "GIT_NO_LAZY_FETCH=1")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("platform baseline %s: git %v: %v: %s", base, args, err, out)
		}
		return out
	}
	commit := strings.TrimSpace(string(git("rev-parse", "--verify", "--end-of-options", base+"^{commit}")))
	read := func(name string) []byte { return git("show", commit+":./"+name) }
	// Never build or execute code from the Git baseline.
	contract, compiler := baselineVersions(t, read("snapshot.go"))
	current := map[string]*Snapshot{}
	for _, compile := range ReleaseCompilers() {
		snapshot, err := compile()
		if err != nil {
			t.Fatal(err)
		}
		d, err := snapshot.Context()
		if err != nil {
			t.Fatal(err)
		}
		if current[d.Capability] != nil {
			t.Fatalf("duplicate candidate %s", d.Capability)
		}
		current[d.Capability] = snapshot
	}
	seen := map[string]bool{}
	files := strings.Split(string(git("ls-tree", "-z", "--name-only", commit)), "\x00")
	for _, name := range files {
		if strings.HasSuffix(name, ".review.json") && !slices.Contains(files, strings.TrimSuffix(name, ".review.json")+".json") {
			t.Fatalf("orphan baseline review %s:%s", commit, name)
		}
		if !strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".review.json") {
			continue
		}
		definition := read(name)
		review := read(strings.TrimSuffix(name, ".json") + ".review.json")
		var old Context
		if err := json.Unmarshal(definition, &old); err != nil || ValidateIdentity(old.Capability, old.Revision) != nil || seen[old.Capability] {
			t.Fatalf("invalid or duplicate baseline %s:%s", commit, name)
		}
		seen[old.Capability] = true
		if err := checkRevision(old, definition, review, contract, compiler, current[old.Capability]); err != nil {
			t.Errorf("%s baseline %s r%d: %v", old.Capability, commit, old.Revision, err)
		}
	}
	if len(seen) == 0 {
		t.Fatal("missing baseline definitions at " + commit)
	}
}

// A forward revision may change the schema. Only equal revisions must still
// compile under the very same contract and produce the same canonical bytes.
func checkRevision(old Context, definition, review []byte, contract, compiler string, next *Snapshot) error {
	if next == nil {
		return fmt.Errorf("missing deployment capability")
	}
	d, err := next.Context()
	if err != nil {
		return err
	}
	if d.Capability != old.Capability || d.Revision < old.Revision {
		return fmt.Errorf("invalid successor %s r%d", d.Capability, d.Revision)
	}
	if d.Revision > old.Revision {
		return nil
	}
	if contract != ContractVersion || compiler != CompilerVersion {
		return fmt.Errorf("contract or compiler changed; advance revision")
	}
	previous, err := Compile(definition, review)
	if err != nil {
		return fmt.Errorf("compile baseline: %w", err)
	}
	if previous.Digest() != next.Digest() || !bytes.Equal(previous.CanonicalJSON(), next.CanonicalJSON()) {
		return fmt.Errorf("immutable snapshot changed (%s -> %s); advance revision", previous.Digest(), next.Digest())
	}
	return nil
}

func baselineVersions(t *testing.T, source []byte) (string, string) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "snapshot.go", source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	versions := map[string]string{}
	for _, decl := range file.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.CONST {
			continue
		}
		for _, spec := range group.Specs {
			v := spec.(*ast.ValueSpec)
			if len(v.Names) != 1 || len(v.Values) != 1 {
				continue
			}
			if literal, ok := v.Values[0].(*ast.BasicLit); ok && literal.Kind == token.STRING {
				versions[v.Names[0].Name], err = strconv.Unquote(literal.Value)
				if err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if versions["ContractVersion"] == "" || versions["CompilerVersion"] == "" {
		t.Fatal("missing baseline release versions")
	}
	return versions["ContractVersion"], versions["CompilerVersion"]
}

func TestReleaseRevisionComparison(t *testing.T) {
	snapshot, err := Compile(transferStartDefinition, transferStartReview)
	if err != nil {
		t.Fatal(err)
	}
	original, err := snapshot.Context()
	if err != nil {
		t.Fatal(err)
	}
	original.Digest = ""
	for _, tc := range []struct {
		name    string
		edit    func(*Context, *Review)
		allowed bool
	}{
		{"same_normalized_content", func(*Context, *Review) {}, true},
		{"definition_only", func(d *Context, _ *Review) { d.Concepts[0].Name["en"] += " changed" }, false},
		{"source_commit_only", func(_ *Context, r *Review) { r.Sources[0].Commit = strings.Repeat("a", 40) }, false},
		{"coverage_only", func(_ *Context, r *Review) { r.Coverage[0].Summary["en"] += " changed" }, false},
		{"rollback", func(d *Context, _ *Review) { d.Revision-- }, false},
		{"forward_with_gap", func(d *Context, r *Review) { d.Revision += 2; r.Sources[0].Use["en"] += " verified" }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := snapshot.Context()
			if err != nil {
				t.Fatal(err)
			}
			d.Digest = ""
			r, err := snapshot.Review()
			if err != nil {
				t.Fatal(err)
			}
			tc.edit(&d, &r)
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			next, err := Compile(definitionJSON(t, d), data)
			if err != nil {
				t.Fatal(err)
			}
			err = checkRevision(original, transferStartDefinition, transferStartReview, ContractVersion, CompilerVersion, next)
			if (err == nil) != tc.allowed {
				t.Fatalf("allowed=%t, got %v", tc.allowed, err)
			}
		})
	}
	if checkRevision(original, transferStartDefinition, transferStartReview, ContractVersion, "previous", snapshot) == nil ||
		checkRevision(original, transferStartDefinition, transferStartReview, "previous", CompilerVersion, snapshot) == nil {
		t.Fatal("reused revision across compiler or contract change")
	}
}
