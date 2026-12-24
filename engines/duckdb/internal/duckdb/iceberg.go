package duckdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/client"
	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/icebergrest"
	"github.com/addp/common/query"
)

// The caller owns a fresh in-memory database for this execution. Credentials
// are scoped to the table there and disappear when the database is closed.
func mountIcebergReadLease(ctx context.Context, conn *sql.Conn, lease *client.IcebergRuntimeRead) error {
	if lease == nil || !lease.ExpiresAt.After(time.Now()) {
		return errors.New("Iceberg read lease is missing or expired")
	}
	for _, ext := range []string{"httpfs", "avro", "iceberg"} {
		if err := ensureDuckDBExtension(ctx, conn, ext, ext); err != nil {
			return err
		}
	}
	stmt := fmt.Sprintf("CREATE TEMPORARY SECRET addp_iceberg (TYPE s3, KEY_ID %s, SECRET %s, SESSION_TOKEN %s, REGION %s, ENDPOINT %s, URL_STYLE 'path', USE_SSL %t, SCOPE %s)", duckDBString(lease.AccessKey), duckDBString(lease.SecretKey), duckDBString(lease.SessionToken), duckDBString(lease.Region), duckDBString(lease.Endpoint), lease.TLS, duckDBString(lease.Location+"/"))
	if _, err := conn.ExecContext(ctx, stmt); err != nil {
		return errors.New("could not install table-scoped Iceberg session credentials")
	}
	return nil
}

// ReadIcebergPage keeps storage credentials in a fresh database. Both reads use
// the same immutable metadata file selected and authenticated by System.
func ReadIcebergPage(ctx context.Context, lease *client.IcebergRuntimeRead, offset, limit int, options FederatedSessionOptions) (*client.IcebergPage, error) {
	if lease == nil || limit < 1 || limit > 2000 || offset < 0 {
		return nil, errors.New("invalid Iceberg page")
	}
	if lease.Aggregate != nil {
		if offset != 0 || (lease.Aggregate.Keys == nil && (limit != 1 || lease.GroupLimit != 0)) ||
			(lease.Aggregate.Keys != nil && (limit != lease.GroupLimit || len(lease.Aggregate.Keys) == 0)) || lease.FieldSelection != nil || lease.ExplicitProjection {
			return nil, client.ErrIcebergReadChanged
		}
	} else if !datatype.ValidIcebergFields(lease.TableUUID, lease.FieldSelection, lease.ExplicitProjection) {
		return nil, client.ErrIcebergReadChanged
	}
	// DuckDB 1.4.5 with one scan thread drops surviving rows when the same
	// snapshot contains position and equality deletes. Respect the instance budget.
	if options.Threads < 2 {
		return nil, errors.New("Iceberg snapshot reads require at least two DuckDB threads")
	}
	ctx, cancel := context.WithDeadline(ctx, lease.ExpiresAt)
	defer cancel()
	db, conn, err := openQueryConnection(ctx, false)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	defer conn.Close()
	if err := configureFederatedSession(ctx, conn, options); err != nil {
		return nil, err
	}
	if err := mountIcebergReadLease(ctx, conn, lease); err != nil {
		return nil, err
	}
	location := lease.Version.MetadataLocation
	if strings.ContainsAny(location, "*?[") { // read_blob accepts glob patterns.
		return nil, client.ErrIcebergReadChanged
	}
	var metadata []byte
	if err := conn.QueryRowContext(ctx, "SELECT content FROM read_blob(?)", location).Scan(&metadata); err != nil {
		return nil, errors.New("could not load the authorized Iceberg metadata")
	}
	fields, err := icebergrest.PinnedFields(metadata, lease.TableUUID, lease.Version.SnapshotID)
	if err != nil {
		return nil, client.ErrIcebergReadChanged
	}
	var bound int64
	if lease.Aggregate != nil && (lease.Aggregate.IntegerStats != "" || lease.Aggregate.DecimalStats != "") {
		bound, err = snapshotUpper(ctx, conn, lease, metadata)
		if err != nil {
			return nil, client.ErrIcebergReadChanged
		}
	}
	var projection string
	var expected []datatype.FieldInfo
	var measures []client.IcebergAppliedMeasure
	var keys []int
	var groupBy []string
	if lease.Aggregate != nil {
		projection, expected, measures, err = icebergAggregate(lease, fields)
		if err == nil && lease.Aggregate.Keys != nil {
			// Resolve verified every key against the pinned schema. Compile the
			// SELECT prefix, grouping clause and ordered receipt together.
			quote := query.ForDialect("duckdb").QuoteIdentifier
			var keyFields []datatype.FieldInfo
			for _, key := range lease.Aggregate.Keys {
				groupBy = append(groupBy, "src."+quote(key.Name))
				keys = append(keys, key.FieldID)
				keyFields = append(keyFields, datatype.FieldInfo{Name: key.Name, Type: key.Type, Nullable: key.Nullable, Iceberg: &datatype.IcebergFieldIdentity{TableUUID: key.TableUUID, FieldID: key.FieldID}})
			}
			projection = strings.Join(groupBy, ", ") + ", " + projection
			expected = append(keyFields, expected...)
		}
	} else {
		projection, expected, err = icebergProjection(lease, fields)
	}
	if err != nil {
		return nil, err
	}
	// PinnedFields verified this file's current snapshot. snapshot_from_id
	// would use its original schema, ignoring subsequent schema-only commits.
	where, params, applied, err := icebergWhere(lease, fields)
	if err != nil {
		return nil, err
	}
	args := append([]any{location}, params...)
	statement := "SELECT " + projection + " FROM iceberg_scan(?) AS src" + where
	if len(groupBy) > 0 {
		statement += " GROUP BY " + strings.Join(groupBy, ", ") + " ORDER BY " + strings.Join(groupBy, " ASC NULLS LAST, ") + " ASC NULLS LAST LIMIT ?"
		args = append(args, limit+1)
	} else if lease.Aggregate == nil {
		statement += " ORDER BY ALL ASC NULLS LAST LIMIT ? OFFSET ?"
		args = append(args, limit+1, offset)
	}
	result, err := ExecuteQuery(ctx, conn, statement, args...)
	if err != nil {
		return nil, errors.New("could not read the authorized Iceberg snapshot")
	}
	if lease.Aggregate != nil && lease.Aggregate.IntegerStats != "" {
		if err := finishIntegerStats(result, lease.Aggregate, bound); err != nil {
			return nil, err
		}
	}
	if lease.Aggregate != nil && lease.Aggregate.DecimalStats != "" {
		if err := finishDecimalStats(result, lease.Aggregate, bound); err != nil {
			return nil, err
		}
	}
	if err := bindIcebergFields(result, expected); err != nil {
		return nil, err
	}
	if lease.Aggregate != nil && (len(result.Rows) > limit || keys == nil && len(result.Rows) != 1) {
		return nil, client.ErrIcebergReadChanged
	}
	page := &client.IcebergPage{AppliedKeys: keys, AppliedMeasures: measures, AppliedGroups: applied, TableUUID: lease.TableUUID, Version: lease.Version, HasMore: len(result.Rows) > limit, Query: plugin.QueryResult{Columns: result.Columns, Fields: result.Fields, Rows: result.Rows}}
	if page.HasMore {
		page.Query.Rows = page.Query.Rows[:limit]
	}
	return page, nil
}

func icebergAggregate(lease *client.IcebergRuntimeRead, pinned []datatype.FieldInfo) (string, []datatype.FieldInfo, []client.IcebergAppliedMeasure, error) {
	source, ok := datatype.FreezeIcebergFields(lease.TableUUID, pinned)
	if !ok {
		return "", nil, nil, client.ErrIcebergReadChanged
	}
	plan, ok := lease.Aggregate.Resolve(lease.TableUUID, source)
	if !ok {
		return "", nil, nil, client.ErrIcebergReadChanged
	}
	quote := query.ForDialect("duckdb").QuoteIdentifier
	var columns []string
	var expected []datatype.FieldInfo
	var applied []client.IcebergAppliedMeasure
	for _, m := range plan.Measures {
		receipt := client.IcebergAppliedMeasure{Alias: m.Alias}
		var expr string
		if m.Field == nil {
			expr, receipt.Op = "COUNT(*)", "count_rows"
		} else {
			col := "src." + quote(m.Field.Name)
			receipt.FieldID = &m.Field.FieldID
			switch m.Op {
			case "sum", "avg":
				scale := 0
				if m.Field.Type == datatype.FieldTypeDecimal {
					scale = m.Field.Decimal.Scale
				}
				expr = fmt.Sprintf("struct_pack(total := SUM(CAST(%s AS DECIMAL(38,%d))), n := COUNT(%s))", col, scale, col)
				receipt.Op = m.Op
				if m.Field.Type == datatype.FieldTypeDecimal {
					receipt.DecimalStats = client.IcebergDecimalStatsV1
				} else {
					receipt.IntegerStats = client.IcebergIntegerStatsV1
				}
			case "count_value":
				expr, receipt.Op = "COUNT("+col+")", "count_value"
			case "min":
				expr, receipt.Op = "MIN("+col+")", "min"
			case "max":
				expr, receipt.Op = "MAX("+col+")", "max"
			default:
				return "", nil, nil, client.ErrIcebergReadChanged
			}
		}
		columns = append(columns, expr+" AS "+quote(m.Alias))
		expected = append(expected, m.Output())
		applied = append(applied, receipt)
	}
	return strings.Join(columns, ", "), expected, applied, nil
}

// Bind the identifiers in SQL to the pinned file's native IDs. For historical
// reads a field may have an older name there. Only explicit selections label
// the output with the current name (or alias) from System.
func icebergProjection(lease *client.IcebergRuntimeRead, pinned []datatype.FieldInfo) (string, []datatype.FieldInfo, error) {
	source, ok := datatype.FreezeIcebergFields(lease.TableUUID, pinned)
	if !ok {
		return "", nil, client.ErrIcebergReadChanged
	}
	fields, ok := datatype.ResolveIcebergSelection(lease.TableUUID, source, lease.FieldSelection, lease.ExplicitProjection)
	if !ok {
		return "", nil, client.ErrIcebergReadChanged
	}
	quote := query.ForDialect("duckdb").QuoteIdentifier
	columns := make([]string, len(fields))
	expected := make([]datatype.FieldInfo, len(fields))
	for i, field := range fields {
		label := field.Name
		if lease.ExplicitProjection {
			selected := lease.FieldSelection[i]
			label = selected.Name
			if selected.Alias != "" {
				label = selected.Alias
			}
		}
		columns[i] = "src." + quote(field.Name) + " AS " + quote(label)
		expected[i] = field.SourceInfo()
		expected[i].Name = label
	}
	return strings.Join(columns, ", "), expected, nil
}

// Require exact output names in the authorized order. Keep DuckDB's native
// descriptors for serializing nested values and Iceberg's required/optional flag.
func bindIcebergFields(result *QueryResult, expected []datatype.FieldInfo) error {
	if len(result.Fields) != len(expected) || len(result.Columns) != len(expected) {
		return client.ErrIcebergReadChanged
	}
	for i, field := range expected {
		column := &result.Fields[i]
		if result.Columns[i] != field.Name || column.Name != field.Name || column.Type != field.Type {
			return client.ErrIcebergReadChanged
		}
		if field.Iceberg != nil && field.Type == datatype.FieldTypeDecimal {
			d, ok := column.IcebergDecimal()
			if !ok || d.Precision != field.Precision || d.Scale != field.Scale {
				return client.ErrIcebergReadChanged
			}
		}
		column.Iceberg = field.Iceberg
		column.Nullable = field.Nullable
	}
	return nil
}

func icebergWhere(lease *client.IcebergRuntimeRead, pinned []datatype.FieldInfo) (string, []any, []client.IcebergAppliedGroup, error) {
	if lease.Filter == nil {
		return "", nil, nil, nil
	}
	source, ok := datatype.FreezeIcebergFields(lease.TableUUID, pinned)
	if !ok {
		return "", nil, nil, client.ErrIcebergReadChanged
	}
	resolved, ok := lease.Filter.Resolve(lease.TableUUID, source)
	if !ok {
		return "", nil, nil, client.ErrIcebergReadChanged
	}
	var predicates []string
	var args []any
	var applied []client.IcebergAppliedGroup
	quote := query.ForDialect("duckdb").QuoteIdentifier
	for _, group := range resolved.Groups {
		column := "src." + quote(group.Field.Name)
		receipt := client.IcebergAppliedGroup{FieldID: group.Field.FieldID}
		for _, term := range group.Terms {
			switch term.Op {
			case "is_null":
				predicates = append(predicates, column+" IS NULL")
			case "not_null":
				predicates = append(predicates, column+" IS NOT NULL")
			default:
				op := map[string]string{"eq": "=", "ne": "<>", "lt": "<", "le": "<=", "gt": ">", "ge": ">="}[term.Op]
				arg, err := icebergArgument(term)
				if op == "" || err != nil {
					return "", nil, nil, client.ErrIcebergReadChanged
				}
				predicates = append(predicates, column+" "+op+" ?")
				args = append(args, arg)
			}
			receipt.Ops = append(receipt.Ops, term.Op)
		}
		applied = append(applied, receipt)
	}
	return " WHERE " + strings.Join(predicates, " AND "), args, applied, nil
}

// Resolve has already checked canonical text and exact integer widths.
func icebergArgument(term client.IcebergTerm) (any, error) {
	v := term.Value
	switch v.Type {
	case datatype.FieldTypeString:
		return v.Text, nil
	case datatype.FieldTypeBool:
		return v.Text == "true", nil
	case datatype.FieldTypeInt:
		n, err := strconv.ParseInt(v.Text, 10, 32)
		return int32(n), err
	case datatype.FieldTypeBigInt:
		return strconv.ParseInt(v.Text, 10, 64)
	default:
		return nil, client.ErrIcebergReadChanged
	}
}
