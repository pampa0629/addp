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

// Parsing and freezing direct columns does not enable them on the all-column reader.
// Match the whole statement before deriving its sole read target.
const icebergQuotedIdentifier = "\"(?:[^\"]|\"\")+\"|`(?:[^`]|``)+`"

var icebergIdentifier = regexp.MustCompile(icebergQuotedIdentifier)
var icebergSelect = regexp.MustCompile(`(?is)^\s*select\s+(.+?)\s+from\s+((?:` + icebergQuotedIdentifier + `)(?:\s*\.\s*(?:` + icebergQuotedIdentifier + `)){2,})(?:\s+limit\s+([0-9]+))?\s*;?\s*$`)

type icebergProjection struct {
	Name  string
	Alias string
}

// Consume an entire quoted column (including any embedded comma) at a time.
var icebergColumn = regexp.MustCompile(`(?i)^(` + icebergQuotedIdentifier + `)(?:\s+as\s+(` + icebergQuotedIdentifier + `))?\s*(,|$)`)

func unquoteIceberg(token, quote string) string {
	return strings.ReplaceAll(token[1:len(token)-1], quote+quote, quote)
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
		names = append(names, unquoteIceberg(token, quote))
	}
	var projections []icebergProjection // nil means SELECT *
	if text := strings.TrimSpace(match[1]); text != "*" {
		for {
			part := icebergColumn.FindStringSubmatch(text)
			if part == nil || part[1][:1] != quote || part[2] != "" && part[2][:1] != quote {
				return nil, nil, 0, errIcebergQueryUnsupported
			}
			field := icebergProjection{Name: unquoteIceberg(part[1], quote)}
			if part[2] != "" {
				field.Alias = unquoteIceberg(part[2], quote)
			}
			projections = append(projections, field)
			if part[3] == "" {
				break
			}
			text = strings.TrimSpace(text[len(part[0]):])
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

// Both the live reader and persisted results currently contain every column.
// Require the original wildcard statement and the same frozen table, including
// executions frozen before explicit_projection was recorded.
func validateIcebergRead(sql, audience string, table *models.IcebergQueryTable) (int, error) {
	names, projections, limit, err := icebergQuerySelection(sql, audience)
	if err != nil || len(projections) != 0 || table.ExplicitProjection {
		return 0, errIcebergQueryUnsupported
	}
	if len(table.Target.Segments) != len(names) || names[0] != table.Alias {
		return 0, plugin.ErrQueryReadSetUnresolved
	}
	for i, segment := range table.Target.Segments[1:] {
		if names[i+1] != segment.Name {
			return 0, plugin.ErrQueryReadSetUnresolved
		}
	}
	return limit, nil
}

type icebergQuery struct {
	table    *models.IcebergQueryTable
	versions map[uint]string
	limit    int
	read     func(context.Context, *plugin.IcebergReadVersion, int, int) (*client.IcebergPage, error)
}

func prepareIcebergQuery(sql string, limit int, frozen *models.FederatedQueryBinding, binding *federatedquery.ExecutionBinding) (plugin.PreparedFederatedQuery, error) {
	table := frozen.Iceberg
	requested, err := validateIcebergRead(sql, binding.Audience, table)
	if err != nil {
		return nil, err
	}
	if len(table.Fields) == 0 || !slices.Equal(frozen.SourceEngineIDs, []uint{table.Target.EngineID}) {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	if requested >= 0 {
		limit = min(limit, requested)
	}
	versions := map[uint]string{table.Target.EngineID: strconv.FormatInt(table.EngineVersion, 10)}
	if binding.TargetEngineID != 0 {
		versions[binding.TargetEngineID] = strconv.FormatInt(binding.Target.Version, 10)
	}
	return &icebergQuery{table: cloneFederatedBinding(frozen).Iceberg, versions: versions, limit: limit}, nil
}

func validIcebergFields(tableUUID string, fields []datatype.IcebergReadField, explicit bool) bool {
	ids := make(map[int]bool, len(fields))
	names := make(map[string]bool, len(fields))
	outputs := make(map[string]bool, len(fields))
	for _, field := range fields {
		if field.TableUUID != tableUUID || field.FieldID <= 0 || ids[field.FieldID] || field.Name == "" || names[field.Name] ||
			!datatype.IsKnownFieldType(field.Type) || field.Type == datatype.FieldTypeUnknown {
			return false
		}
		label := field.Name
		if field.Alias != "" {
			label = field.Alias
			if !explicit || label == field.Name || strings.TrimSpace(label) == "" || strings.ContainsRune(label, 0) {
				return false
			}
		}
		if outputs[label] {
			return false
		}
		ids[field.FieldID], names[field.Name], outputs[label] = true, true, true
	}
	return len(fields) > 0
}

func freezeIcebergFields(table *federatedquery.TableRef, projections []icebergProjection) ([]datatype.IcebergReadField, error) {
	fields := make([]datatype.IcebergReadField, 0, len(table.IcebergFields))
	for _, field := range table.IcebergFields {
		if field.Iceberg == nil {
			return nil, errIcebergQueryUnsupported
		}
		fields = append(fields, datatype.IcebergReadField{TableUUID: field.Iceberg.TableUUID, FieldID: field.Iceberg.FieldID,
			Name: field.Name, Type: field.Type, Nullable: field.Nullable})
	}
	if !validIcebergFields(table.TableUUID, fields, false) {
		return nil, errIcebergQueryUnsupported
	}
	if len(projections) == 0 {
		return fields, nil
	}
	byName := make(map[string]datatype.IcebergReadField, len(fields))
	for _, field := range fields {
		byName[field.Name] = field
	}
	result := make([]datatype.IcebergReadField, 0, len(projections))
	for _, projection := range projections {
		field, ok := byName[projection.Name]
		if !ok {
			return nil, errIcebergQueryUnsupported
		}
		field.Alias = projection.Alias
		result = append(result, field)
	}
	if !validIcebergFields(table.TableUUID, result, true) {
		return nil, errIcebergQueryUnsupported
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
