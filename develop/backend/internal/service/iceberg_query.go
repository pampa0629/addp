package service

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/addp/common/client"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/federatedquery"
	"github.com/addp/develop/backend/internal/models"
)

var errIcebergQueryUnsupported = plugin.NewQueryError(plugin.QueryErrorCodeIcebergQueryUnsupported, errors.New("Iceberg query supports one table, SELECT *, and optional LIMIT only"))

// This is the complete language executed by the fixed single-table reader.
// Match the whole statement before deriving its sole read target.
const icebergQuotedIdentifier = "\"(?:[^\"]|\"\")+\"|`(?:[^`]|``)+`"

var icebergIdentifier = regexp.MustCompile(icebergQuotedIdentifier)
var icebergSelect = regexp.MustCompile(`(?is)^\s*select\s+\*\s+from\s+((?:` + icebergQuotedIdentifier + `)(?:\s*\.\s*(?:` + icebergQuotedIdentifier + `)){2,})(?:\s+limit\s+([0-9]+))?\s*;?\s*$`)

func icebergQueryParts(query, audience string) ([]string, int, error) {
	match := icebergSelect.FindStringSubmatch(query)
	if match == nil {
		return nil, 0, errIcebergQueryUnsupported
	}
	quote := "\""
	if audience == "spark" {
		quote = "`"
	} else if audience != "duckdb" {
		return nil, 0, errIcebergQueryUnsupported
	}
	var names []string
	for _, token := range icebergIdentifier.FindAllString(match[1], -1) {
		if token[:1] != quote {
			return nil, 0, errIcebergQueryUnsupported
		}
		names = append(names, strings.ReplaceAll(token[1:len(token)-1], quote+quote, quote))
	}
	limit := -1
	if match[2] != "" {
		n, err := strconv.Atoi(match[2])
		if err != nil {
			return nil, 0, errIcebergQueryUnsupported
		}
		limit = n
	}
	return names, limit, nil
}

type icebergQuery struct {
	table    *models.IcebergQueryTable
	versions map[uint]string
	limit    int
	read     func(context.Context, *plugin.IcebergReadVersion, int, int) (*client.IcebergPage, error)
}

func prepareIcebergQuery(sql string, limit int, frozen *models.FederatedQueryBinding, binding *federatedquery.ExecutionBinding) (plugin.PreparedFederatedQuery, error) {
	names, requested, err := icebergQueryParts(sql, binding.Audience)
	table := frozen.Iceberg
	if err != nil {
		return nil, err
	}
	if len(table.Target.Segments) != len(names) || names[0] != table.Alias || !slices.Equal(frozen.SourceEngineIDs, []uint{table.Target.EngineID}) {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	for i, segment := range table.Target.Segments[1:] {
		if names[i+1] != segment.Name {
			return nil, plugin.ErrQueryReadSetUnresolved
		}
	}
	if requested >= 0 {
		limit = min(limit, requested)
	}
	versions := map[uint]string{table.Target.EngineID: strconv.FormatInt(table.EngineVersion, 10)}
	if binding.TargetEngineID != 0 {
		versions[binding.TargetEngineID] = strconv.FormatInt(binding.Target.Version, 10)
	}
	return &icebergQuery{table: table, versions: versions, limit: limit}, nil
}
func (q *icebergQuery) Analysis(context.Context) (*plugin.QueryAnalysis, error) {
	return plugin.NewQueryAnalysis("sql", plugin.QuerySchemaCoverageUnknown)
}
func (q *icebergQuery) EngineReadScope(context.Context) (*plugin.QueryEngineReadScope, error) {
	return plugin.NewQueryEngineReadScope(q.table.Target.EngineID)
}
func (q *icebergQuery) ReadSet(context.Context) (*plugin.QueryReadSet, error) {
	return (&plugin.QueryReadSet{Paths: []plugin.EngineCatalogPath{q.table.Target}}).Clone(), nil
}
func (q *icebergQuery) EngineVersions() map[uint]string { return q.versions }
func (q *icebergQuery) SourceCatalogModels() map[uint]plugin.EngineCatalogModelSpec {
	return map[uint]plugin.EngineCatalogModelSpec{q.table.Target.EngineID: plugin.IcebergCatalogModel()}
}
func (q *icebergQuery) Close(context.Context) error { q.read = nil; return nil }
func (q *icebergQuery) Execute(ctx context.Context) (*plugin.QueryResult, error) {
	read := q.read
	if read == nil {
		return nil, plugin.ErrPreparedQueryConsumed
	}
	q.read = nil
	var version *plugin.IcebergReadVersion
	var result plugin.QueryResult
	for {
		size := min(2000, max(1, q.limit-len(result.Rows)))
		page, err := read(ctx, version, len(result.Rows), size)
		if err != nil {
			return nil, err
		}
		if page.TableUUID != q.table.TableUUID || (version != nil && *version != page.Version) || len(page.Query.Rows) > size || (page.HasMore && len(page.Query.Rows) != size) {
			return nil, client.ErrIcebergReadChanged
		}
		if version == nil {
			version = &page.Version
			result.Fields = page.Query.Fields
			result.Columns = page.Query.Columns
		}
		if q.limit > 0 {
			result.Rows = append(result.Rows, page.Query.Rows...)
		}
		if len(result.Rows) >= q.limit || !page.HasMore {
			return &result, nil
		}
	}
}
