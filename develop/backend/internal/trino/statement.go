package trino

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"slices"
	"sync"
)

// Table is the native three-part Trino name. All identifiers are exact.
type Table struct{ Catalog, Schema, Name string }
type Reads map[Table]map[string]bool

// Statement binds one coordinator submission to its callback evidence. During
// validation expected is nil. Execution only admits columns in the frozen plan.
// The submitter sends the capability as the addp_phase extra credential and
// returns Trino's terminal query ID. It must retain rows until delivery checks.
func (c *Callbacks) Statement(ctx context.Context, certificate [sha256.Size]byte, deployment *Deployment, catalogs []string, expected Reads, submit func(string) (string, error)) (Reads, error) {
	if deployment == nil {
		return nil, errors.New("missing Trino source deployment")
	}
	for _, catalog := range catalogs {
		if _, ok := deployment.sources[catalog]; !ok {
			return nil, errors.New("unknown Trino source catalog")
		}
	}
	var lock sync.Mutex
	var queryID string
	reads := make(Reads)
	denied := false
	allow := func(operation, id string, resource Resource) bool {
		if operation == "ExecuteQuery" {
			return true
		}
		if id == "" || queryID != "" && id != queryID {
			return false
		}
		queryID = id
		switch operation {
		case "AccessCatalog":
			return slices.Contains(catalogs, resource.Catalog.Name)
		case "SelectFromColumns":
			t := resource.Table
			if t.Schema == "" || t.Name == "" || t.Columns == nil || !slices.Contains(catalogs, t.Catalog) {
				return false
			}
			table := Table{t.Catalog, t.Schema, t.Name}
			if _, bound := deployment.Source(table); !bound {
				return false
			}
			approved, ok := expected[table]
			if expected != nil && !ok {
				return false
			}
			if reads[table] == nil {
				reads[table] = map[string]bool{}
			}
			for _, column := range t.Columns {
				if column == "" || expected != nil && !approved[column] {
					return false
				}
				reads[table][column] = true
			}
			return true
		}
		return false
	}
	token, closePhase := c.register(ctx, certificate, deployment.digest, func(op, id string, r Resource) bool {
		lock.Lock()
		defer lock.Unlock()
		if denied || !allow(op, id, r) {
			denied = true
			return false
		}
		return true
	})
	actual, err := func() (string, error) {
		defer closePhase() // Drain in-flight decisions before examining the final set.
		return submit(token)
	}()
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if denied || queryID == "" || actual != queryID || len(reads) == 0 || expected != nil && !maps.EqualFunc(reads, expected, maps.Equal[map[string]bool, map[string]bool]) {
		return nil, errors.New("Trino read set was not proven")
	}
	return reads, nil
}
