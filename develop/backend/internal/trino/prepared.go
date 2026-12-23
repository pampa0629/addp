package trino

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
)

// BoundTable is a native read and the verified System registration of its catalog.
type BoundTable struct {
	Table   Table
	Source  Source
	Columns []string
}

// Prepared retains the same SQL, coordinator, deployment and allowed columns
// from validation through execution. Callers receive copies of its read facts.
type Prepared struct {
	coordinator *Coordinator
	sql         string
	catalogs    []string
	reads       Reads
	limit       int
	consumed    *atomic.Bool
}

func (c *Coordinator) Prepare(ctx context.Context, sql string, catalogs []string, limit int) (*Prepared, error) {
	if limit < 0 {
		return nil, errors.New("invalid Trino result limit")
	}
	// The statement protocol expects the SQL without the editor terminator.
	sql = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(sql), ";"))
	catalogs = slices.Clone(catalogs)
	reads, _, err := c.run(ctx, sql, catalogs, nil, 0)
	if err != nil {
		return nil, err
	}
	return &Prepared{coordinator: c, sql: sql, catalogs: catalogs, reads: reads, limit: limit, consumed: new(atomic.Bool)}, nil
}

func (p *Prepared) Tables() []BoundTable {
	tables := make([]BoundTable, 0, len(p.reads))
	for table, columns := range p.reads {
		source := p.coordinator.deployment.sources[table.Catalog]
		tables = append(tables, BoundTable{table, source.clone(), slices.Sorted(maps.Keys(columns))})
	}
	slices.SortFunc(tables, func(a, b BoundTable) int {
		return cmp.Or(cmp.Compare(a.Source.EngineID, b.Source.EngineID), cmp.Compare(a.Table.Schema, b.Table.Schema), cmp.Compare(a.Table.Name, b.Table.Name))
	})
	return tables
}

func (p *Prepared) Execute(ctx context.Context) (*Result, error) {
	if p.consumed.Swap(true) {
		return nil, errors.New("Trino preparation already consumed")
	}
	_, result, err := p.coordinator.run(ctx, p.sql, p.catalogs, p.reads, p.limit)
	return result, err
}
