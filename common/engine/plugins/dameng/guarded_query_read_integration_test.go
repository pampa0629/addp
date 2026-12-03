//go:build dameng_official

package dameng

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/addp/common/engine/plugin"
)

func TestIntegrationDM8GuardedQueryRead(t *testing.T) {
	if os.Getenv("ADDP_DAMENG_INTEGRATION") != "1" {
		t.Skip("set ADDP_DAMENG_INTEGRATION=1 to run DM8 integration test")
	}
	reader, password := os.Getenv("ADDP_TEST_DAMENG_READER_USER"), os.Getenv("ADDP_TEST_DAMENG_READER_PASSWORD")
	if reader == "" || password == "" {
		t.Fatal("the isolated DM8 fixture must provide the read-only source account")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	p := &Plugin{}
	conn := integrationConnInfo()
	conn["user"], conn["password"] = reader, password
	const engineID = 98002
	const schema = "ADDP_BUSINESS"
	sample := plugin.TabularItemPath(engineID, plugin.EngineCatalogTermSchema, schema, "ADDP_RELATIONAL_SAMPLE")
	control := plugin.TabularItemPath(engineID, plugin.EngineCatalogTermSchema, schema, "ADDP_ENGINE_PROBE")
	branches, err := p.ListChildren(ctx, conn, plugin.EngineCatalogRootPath(p.EngineCatalogModel(), engineID), plugin.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	var outsideFound bool
	disposable := os.Getenv("ADDP_DAMENG_DISPOSABLE") == "true"
	outside := plugin.TabularItemPath(engineID, plugin.EngineCatalogTermSchema, "NODE_CONTROL", "ADDP_RELATIONAL_SAMPLE")
	for _, branch := range branches {
		if disposable && branch.Name == "NODE_CONTROL" {
			outsideFound = true
			entries, err := p.ListChildren(ctx, conn, branch.Path, plugin.ListOptions{})
			if err != nil || len(entries) != 1 || !reflect.DeepEqual(entries[0].Path, outside) {
				t.Fatalf("same-name outside table has wrong catalog identity: %v %v", entries, err)
			}
		}
		if branch.Name == schema {
			found = true
			entries, err := p.ListChildren(ctx, conn, branch.Path, plugin.ListOptions{})
			if err != nil || len(entries) != 2 {
				t.Fatalf("source must see two granted tables: %v %v", entries, err)
			}
		}
	}
	if !found {
		t.Fatalf("source role cannot discover granted schema: %v", branches)
	}
	if disposable && !outsideFound {
		t.Fatal("read-only source account cannot discover the isolated control schema")
	}
	facts, err := p.DescribeEngineCatalogFacts(ctx, conn, sample, plugin.EngineCatalogFactsOptions{IncludeConstraints: true})
	if err != nil || facts == nil || facts.Table == nil || len(facts.Table.Fields) == 0 || len(facts.Constraints) == 0 {
		t.Fatalf("missing granted table facts: %v %v", facts, err)
	}
	const single = `SELECT a.ID FROM ADDP_BUSINESS.ADDP_RELATIONAL_SAMPLE a WHERE a.ID=?`
	const join = `SELECT a.ID FROM ADDP_BUSINESS.ADDP_RELATIONAL_SAMPLE a JOIN ADDP_BUSINESS.ADDP_ENGINE_PROBE b ON a.ID=b.ID WHERE a.ID=?`
	deny := errors.New("test source grant denied")
	type readCase struct {
		name, query string
		paths       []plugin.EngineCatalogPath
		allow       bool
		id          int64
	}
	cases := []readCase{
		{"single", single, []plugin.EngineCatalogPath{sample}, true, 1},
		{"join", join, []plugin.EngineCatalogPath{sample, control}, true, 1},
		{"join_without_second_grant", join, []plugin.EngineCatalogPath{sample, control}, false, 1},
		{"same_query_after_revocation", single, []plugin.EngineCatalogPath{sample}, false, 1},
	}
	if disposable {
		const controlRead = `SELECT b.ID FROM NODE_CONTROL.ADDP_RELATIONAL_SAMPLE b WHERE b.ID=?`
		const crossJoin = `SELECT b.ID FROM ADDP_BUSINESS.ADDP_RELATIONAL_SAMPLE a JOIN NODE_CONTROL.ADDP_RELATIONAL_SAMPLE b ON a.ID+1=b.ID WHERE b.ID=?`
		cases = append(cases,
			readCase{"same_name_in_second_schema", controlRead, []plugin.EngineCatalogPath{outside}, true, 2},
			readCase{"join_same_name_in_second_schema", crossJoin, []plugin.EngineCatalogPath{sample, outside}, true, 2},
			readCase{"deny_same_name_in_second_schema", crossJoin, []plugin.EngineCatalogPath{sample, outside}, false, 2},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := p.PrepareQuery(ctx, conn, plugin.QueryRequest{EngineID: engineID, Language: "sql", Query: tc.query,
				Options: plugin.QueryOptions{ReadOnly: true, Args: []any{tc.id}}})
			if err != nil {
				t.Fatal(err)
			}
			want, err := plugin.NewQueryReadSet(tc.paths...)
			if err != nil {
				t.Fatal(err)
			}
			called := false
			session, err := p.OpenGuardedQueryReadSession(ctx, plan, func(_ context.Context, got *plugin.QueryReadSet) error {
				called = true
				if !reflect.DeepEqual(got, want) {
					return fmt.Errorf("DM8 native read set: got %+v, want %+v", got, want)
				}
				if !tc.allow {
					return deny
				}
				return nil
			})
			if !called {
				t.Fatalf("did not reach authorization after proving DM8 sources: %v", err)
			}
			if !tc.allow {
				if session != nil || !errors.Is(err, deny) {
					t.Fatalf("denied query returned a session: %v %v", session, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close(ctx)
			batch, err := session.ReadBatch(ctx, 2)
			if err != nil || len(batch.Rows) != 1 || fmt.Sprint(batch.Rows[0]["ID"]) != fmt.Sprint(tc.id) {
				t.Fatalf("DM8 guarded rows: %v %v", batch, err)
			}
			if err := session.Close(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}
