package service

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/federatedquery"
	"github.com/addp/develop/backend/internal/models"
)

var errIcebergQueryUnsupported = plugin.NewQueryError(plugin.QueryErrorCodeIcebergQueryUnsupported, errors.New("Iceberg query supports one table, SELECT *, and optional LIMIT only"))

// This is the complete language executed by the fixed single-table reader.
// Match the whole statement before deriving its sole read target.
const icebergQuotedIdentifier = "\"(?:[^\"]|\"\")+\"|`(?:[^`]|``)+`"

var icebergIdentifier = regexp.MustCompile(icebergQuotedIdentifier)
var icebergSelect = regexp.MustCompile(`(?is)^\s*select\s+(.+?)\s+from\s+((?:` + icebergQuotedIdentifier + `)(?:\s*\.\s*(?:` + icebergQuotedIdentifier + `)){2,})(?:\s+limit\s+([0-9]+))?\s*;?\s*$`)

type icebergProjection struct {
	Name  string
	Alias string
}

func parseIcebergProjection(raw, quote string) (icebergProjection, error) {
	parts := regexp.MustCompile(`(?is)^(` + icebergQuotedIdentifier + `)(?:\s+as\s+(` + icebergQuotedIdentifier + `))?$`).FindStringSubmatch(strings.TrimSpace(raw))
	if parts == nil || parts[1][:1] != quote || (parts[2] != "" && parts[2][:1] != quote) {
		return icebergProjection{}, errIcebergQueryUnsupported
	}
	name := strings.ReplaceAll(parts[1][1:len(parts[1])-1], quote+quote, quote)
	alias := ""
	if parts[2] != "" {
		alias = strings.ReplaceAll(parts[2][1:len(parts[2])-1], quote+quote, quote)
	}
	return icebergProjection{Name: name, Alias: alias}, nil
}

func icebergQuerySelection(query, audience string) ([]string, []icebergProjection, int, error) {
	match := icebergSelect.FindStringSubmatch(query)
	if match == nil {
		return nil, nil, 0, errIcebergQueryUnsupported
	}
	quote := `"`
	if audience == "spark" {
		quote = "`"
	} else if audience != "duckdb" {
		return nil, nil, 0, errIcebergQueryUnsupported
	}
	names := make([]string, 0)
	for _, token := range icebergIdentifier.FindAllString(match[2], -1) {
		if token[:1] != quote {
			return nil, nil, 0, errIcebergQueryUnsupported
		}
		names = append(names, strings.ReplaceAll(token[1:len(token)-1], quote+quote, quote))
	}
	projectionText := strings.TrimSpace(match[1])
	projections := make([]icebergProjection, 0)
	if projectionText == "*" {
		projections = append(projections, icebergProjection{})
	} else {
		for _, raw := range strings.Split(projectionText, ",") {
			projection, err := parseIcebergProjection(raw, quote)
			if err != nil {
				return nil, nil, 0, err
			}
			projections = append(projections, projection)
		}
	}
	limit := -1
	if match[3] != "" {
		var err error
		limit, err = strconv.Atoi(match[3])
		if err != nil {
			return nil, nil, 0, errIcebergQueryUnsupported
		}
	}
	return names, projections, limit, nil
}

func icebergQueryParts(query, audience string) ([]string, int, error) {
	names, projections, limit, err := icebergQuerySelection(query, audience)
	if err != nil || len(projections) != 1 || projections[0].Name != "" || projections[0].Alias != "" {
		return nil, 0, errIcebergQueryUnsupported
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
	names, projections, requested, err := icebergQuerySelection(sql, binding.Audience)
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
	fields, err := selectFrozenIcebergFields(table, projections)
	if err != nil {
		return nil, err
	}
	table = cloneIcebergTable(table)
	table.Fields = fields
	return &icebergQuery{table: table, versions: versions, limit: limit}, nil
}

func cloneIcebergTable(table *models.IcebergQueryTable) *models.IcebergQueryTable {
	copy := *table
	copy.Fields = append([]datatype.IcebergReadField(nil), table.Fields...)
	return &copy
}

func freezeIcebergFields(table *models.IcebergQueryTable, projections []icebergProjection) ([]datatype.IcebergReadField, error) {
	if len(table.IcebergFields) == 0 {
		return nil, errIcebergQueryUnsupported
	}
	if len(projections) == 1 && projections[0].Name == "" {
		projections = make([]icebergProjection, 0, len(table.IcebergFields))
		for _, field := range table.IcebergFields {
			projections = append(projections, icebergProjection{Name: field.Name})
		}
	}
	byName := make(map[string]datatype.FieldInfo, len(table.IcebergFields))
	for _, field := range table.IcebergFields {
		if field.Iceberg == nil || field.Iceberg.TableUUID != table.TableUUID || field.Name == "" {
			return nil, errIcebergQueryUnsupported
		}
		byName[field.Name] = field
	}
	result := make([]datatype.IcebergReadField, 0, len(projections))
	seen := make(map[string]struct{}, len(projections))
	for _, projection := range projections {
		field, ok := byName[projection.Name]
		if !ok || projection.Alias != "" && projection.Alias == projection.Name {
			return nil, errIcebergQueryUnsupported
		}
		if _, exists := seen[field.Name]; exists {
			return nil, errIcebergQueryUnsupported
		}
		seen[field.Name] = struct{}{}
		result = append(result, datatype.IcebergReadField{TableUUID: table.TableUUID, FieldID: field.Iceberg.FieldID, Name: field.Name, Type: field.Type, Nullable: field.Nullable, Alias: projection.Alias})
	}
	return result, nil
}

func selectFrozenIcebergFields(table *models.IcebergQueryTable, projections []icebergProjection) ([]datatype.IcebergReadField, error) {
	if table == nil || len(table.Fields) == 0 || table.TableUUID == "" {
		return nil, errIcebergQueryUnsupported
	}
	if len(projections) == 1 && projections[0].Name == "" {
		return append([]datatype.IcebergReadField(nil), table.Fields...), nil
	}
	byName := make(map[string]datatype.IcebergReadField, len(table.Fields))
	for _, field := range table.Fields {
		if field.TableUUID != table.TableUUID || field.FieldID <= 0 || field.Name == "" {
			return nil, errIcebergQueryUnsupported
		}
		byName[field.Name] = field
	}
	result := make([]datatype.IcebergReadField, 0, len(projections))
	seen := make(map[string]struct{}, len(projections))
	for _, projection := range projections {
		field, ok := byName[projection.Name]
		if !ok || projection.Alias != "" && projection.Alias == projection.Name {
			return nil, errIcebergQueryUnsupported
		}
		if _, exists := seen[field.Name]; exists {
			return nil, errIcebergQueryUnsupported
		}
		seen[field.Name] = struct{}{}
		field.Alias = projection.Alias
		result = append(result, field)
	}
	return result, nil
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
