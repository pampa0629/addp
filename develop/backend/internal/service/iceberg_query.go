package service

import (
	"context"
	"errors"
	"reflect"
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

var errIcebergQueryUnsupported = plugin.NewQueryError(plugin.QueryErrorCodeIcebergQueryUnsupported, errors.New("Iceberg queries require a single table, direct fields or named COUNT/MIN/MAX aggregates with optional ordered GROUP BY keys, and optional AND-connected source conditions; LIMIT applies only to details"))

// Match the whole statement before deriving its sole read target.
const icebergQuotedIdentifier = "\"(?:[^\"]|\"\")+\"|`(?:[^`]|``)+`"

const icebergQuotedPart = `(?:` + icebergQuotedIdentifier + `)`

var icebergIdentifier = regexp.MustCompile(icebergQuotedIdentifier)

var icebergSelect = regexp.MustCompile(`(?is)^\s*select\s+(.+?)\s+from\s+` +
	`(` + icebergQuotedPart + `(?:\s*\.\s*` + icebergQuotedPart + `){2,})` +
	`(?:\s+where\s+(.+?))?` +
	`(?:\s+group\s+by\s+(` + icebergQuotedPart + `(?:\s*,\s*` + icebergQuotedPart + `)*))?` +
	`(?:\s+limit\s+([0-9]+))?\s*;?\s*$`)

type icebergProjection struct {
	Name  string
	Alias string
}

// Consume an entire quoted column (including any embedded comma) at a time.
var icebergColumn = regexp.MustCompile(`(?i)^(` + icebergQuotedIdentifier + `)(?:\s+as\s+(` + icebergQuotedIdentifier + `))?\s*(,|$)`)

func unquoteIceberg(token, quote string) string {
	return strings.ReplaceAll(token[1:len(token)-1], quote+quote, quote)
}

type icebergStatement struct {
	names       []string
	projections []icebergProjection
	keys        []string
	measures    []icebergMeasure
	filter      []icebergConditionGroup
	limit       int
}

// Keep submission, resume and history closed until both runtimes and
// delivery validate the exact numeric contract end to end.
func parseEnabledIcebergStatement(query, audience string) (*icebergStatement, error) {
	stmt, err := parseIcebergStatement(query, audience)
	if err != nil {
		return nil, err
	}
	for _, item := range stmt.measures {
		if (client.IcebergMeasure{Op: item.op}).IsIntegerStat() {
			return nil, errIcebergQueryUnsupported
		}
	}
	return stmt, nil
}

func parseIcebergStatement(query, audience string) (*icebergStatement, error) {
	match := icebergSelect.FindStringSubmatch(query)
	if match == nil {
		return nil, errIcebergQueryUnsupported
	}
	quote := `"`
	if audience == "spark" {
		quote = "`"
	} else if audience != "duckdb" {
		return nil, errIcebergQueryUnsupported
	}
	names := make([]string, 0)
	for _, token := range icebergIdentifier.FindAllString(match[2], -1) {
		if token[:1] != quote {
			return nil, errIcebergQueryUnsupported
		}
		names = append(names, unquoteIceberg(token, quote))
	}
	var projections []icebergProjection
	var measures []icebergMeasure
	text := strings.TrimSpace(match[1])
	// Group keys must be the exact, unaliased SELECT prefix. Quoted
	// identifiers can themselves contain commas and SQL keywords.
	var keys []string
	if match[4] != "" {
		seen := make(map[string]bool)
		for _, token := range icebergIdentifier.FindAllString(match[4], -1) {
			part := icebergColumn.FindStringSubmatch(text)
			if part == nil || token[:1] != quote || part[1] != token || part[2] != "" || part[3] != "," || seen[token] {
				return nil, errIcebergQueryUnsupported
			}
			seen[token] = true
			keys = append(keys, unquoteIceberg(token, quote))
			text = strings.TrimSpace(text[len(part[0]):])
		}
	}
	if keys != nil || icebergMeasurePattern.MatchString(text) {
		var err error
		measures, err = parseIcebergMeasures(text, quote)
		if err != nil || match[5] != "" {
			return nil, errIcebergQueryUnsupported
		}
	} else if text != "*" {
		for {
			part := icebergColumn.FindStringSubmatch(text)
			if part == nil || part[1][:1] != quote || part[2] != "" && part[2][:1] != quote {
				return nil, errIcebergQueryUnsupported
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
	if match[5] != "" {
		var err error
		limit, err = strconv.Atoi(match[5])
		if err != nil {
			return nil, errIcebergQueryUnsupported
		}
	}
	filter, err := parseIcebergFilter(match[3], quote)
	if err != nil {
		return nil, err
	}
	return &icebergStatement{names: names, projections: projections, keys: keys, measures: measures, filter: filter, limit: limit}, nil
}

// Bind SQL to the exact frozen selection. Legacy executions with a projected
// statement but no selection marker may have produced all columns.
func validateIcebergRead(sql, audience string, table *models.IcebergQueryTable) (int, error) {
	stmt, err := parseEnabledIcebergStatement(sql, audience)
	if err != nil {
		return 0, err
	}
	return stmt.validateFrozen(table)
}

func (stmt *icebergStatement) validateFrozen(table *models.IcebergQueryTable) (int, error) {
	if stmt.measures != nil || table.Aggregate != nil {
		expected, err := stmt.bindAggregate(table.TableUUID, table.SourceFields)
		if err != nil || table.Fields != nil || table.ExplicitProjection || !reflect.DeepEqual(expected, table.Aggregate) {
			return 0, errIcebergQueryUnsupported
		}
	}
	names, projections := stmt.names, stmt.projections
	if !stmt.matchesFilter(table) || (len(projections) > 0) != table.ExplicitProjection || (table.ExplicitProjection && len(projections) != len(table.Fields)) {
		return 0, errIcebergQueryUnsupported
	}
	for i, p := range projections {
		if p.Name != table.Fields[i].Name || p.Alias != table.Fields[i].Alias {
			return 0, errIcebergQueryUnsupported
		}
	}
	if len(table.Target.Segments) != len(names) || names[0] != table.Alias {
		return 0, plugin.ErrQueryReadSetUnresolved
	}
	for i, segment := range table.Target.Segments[1:] {
		if names[i+1] != segment.Name {
			return 0, plugin.ErrQueryReadSetUnresolved
		}
	}
	return stmt.limit, nil
}

type icebergQuery struct {
	receipt  *icebergAggregateReceipt
	table    *models.IcebergQueryTable
	versions map[uint]string
	limit    int
	read     func(context.Context, *plugin.IcebergReadVersion, int, int) (*client.IcebergPage, error)
}

func prepareIcebergQuery(sql string, limit int, frozen *models.FederatedQueryBinding, binding *federatedquery.ExecutionBinding) (*icebergQuery, error) {
	table := frozen.Iceberg
	requested, err := validateIcebergRead(sql, binding.Audience, table)
	if err != nil {
		return nil, err
	}
	if (len(table.Fields) == 0 && table.Aggregate == nil) || !slices.Equal(frozen.SourceEngineIDs, []uint{table.Target.EngineID}) {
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

func freezeIcebergFields(table *federatedquery.TableRef, projections []icebergProjection) ([]datatype.IcebergReadField, error) {
	fields, ok := datatype.FreezeIcebergFields(table.TableUUID, table.IcebergFields)
	if !ok {
		return nil, plugin.NewQueryError(plugin.QueryErrorCodeIcebergMetadataIncomplete, errors.New("Iceberg field metadata is incomplete"))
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
	if !datatype.ValidIcebergFields(table.TableUUID, result, true) {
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
	if q.table.Aggregate != nil {
		if q.table.Aggregate.IntegerStats != "" {
			return nil, errIcebergQueryUnsupported
		}
		size := 1
		if q.table.Aggregate.Keys != nil {
			size = min(q.limit, client.IcebergMaxGroupRows)
			if size < 1 {
				return nil, client.ErrIcebergReadChanged
			}
		}
		page, err := read(ctx, nil, 0, size)
		if err != nil {
			return nil, err
		}
		if page == nil || page.HasMore || len(page.Query.Rows) > size || page.Version.MetadataLocation == "" || !acceptsAggregate(q.table.Aggregate, page.Query) {
			return nil, client.ErrIcebergReadChanged
		}
		receipt := &icebergAggregateReceipt{Keys: page.AppliedKeys, TableUUID: page.TableUUID, SnapshotID: page.Version.SnapshotID, Measures: page.AppliedMeasures, Groups: page.AppliedGroups}
		if !receipt.matches(q.table) {
			return nil, client.ErrIcebergReadChanged
		}
		q.receipt = receipt
		return &page.Query, nil
	}
	var version *plugin.IcebergReadVersion
	var result plugin.QueryResult
	for {
		size := min(2000, max(1, q.limit-len(result.Rows)))
		page, err := read(ctx, version, len(result.Rows), size)
		if err != nil {
			return nil, err
		}
		if page == nil || page.AppliedKeys != nil || page.AppliedMeasures != nil || !q.table.Filter.MatchesApplied(page.AppliedGroups) || !q.accepts(page.Query) || page.TableUUID != q.table.TableUUID || (version != nil && *version != page.Version) || len(page.Query.Rows) > size || (page.HasMore && len(page.Query.Rows) != size) {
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

// Even a zero-row result must prove the selection. Reject the entire query on
// any mismatch, including extra row keys that are absent from the schema.
func (q *icebergQuery) accepts(result plugin.QueryResult) bool {
	if len(result.Columns) != len(q.table.Fields) || len(result.Fields) != len(result.Columns) {
		return false
	}
	for i, want := range q.table.Fields {
		label := want.Name
		if want.Alias != "" {
			label = want.Alias
		}
		got := result.Fields[i]
		if result.Columns[i] != label || got.Name != label || got.Iceberg == nil || got.Iceberg.TableUUID != q.table.TableUUID || got.Iceberg.FieldID != want.FieldID || got.Type != want.Type || got.Nullable != want.Nullable {
			return false
		}
	}
	for _, row := range result.Rows {
		if len(row) != len(result.Columns) {
			return false
		}
		for _, label := range result.Columns {
			if _, ok := row[label]; !ok {
				return false
			}
		}
	}
	return true
}
