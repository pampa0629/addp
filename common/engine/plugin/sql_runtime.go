package plugin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/addp/common/datatype"
	commonquery "github.com/addp/common/query"
	"gorm.io/gorm"
)

// sqlStatementFailure marks failures from this statement or its result stream.
// Pool, transaction and preflight errors cannot borrow the user's SQL position.
type sqlStatementFailure struct {
	statement string
	cause     error
}

func (e *sqlStatementFailure) Error() string { return e.cause.Error() }
func (e *sqlStatementFailure) Unwrap() error { return e.cause }

func ExecutedSQLForError(err error) (string, bool) {
	var failure *sqlStatementFailure
	if !errors.As(err, &failure) {
		return "", false
	}
	return failure.statement, true
}

// ExecuteSQLWithConnectionPool executes SQL through a plugin-provided GORM pool.
// It is intended for SQLQueryRuntimeProvider implementations that do not need
// engine-id based pool reuse.
func ExecuteSQLWithConnectionPool(ctx context.Context, poolPlugin interface {
	ConnectionPoolPlugin
	SQLQueryRuntimeProvider
}, connInfo ConnectionInfo, querySQL string, opts QueryOptions, mapField func(*sql.ColumnType) datatype.FieldInfo) (*QueryResult, error) {
	return executeSQLWithConnectionPool(ctx, poolPlugin, connInfo, querySQL, opts, mapField, false)
}

// ExecuteSingleStatementReadOnlySQLWithConnectionPool executes one guarded SQL
// statement without an explicit transaction. Only a validated_statement Provider
// may use it; it does not establish a snapshot or retry with another strategy.
func ExecuteSingleStatementReadOnlySQLWithConnectionPool(ctx context.Context, poolPlugin interface {
	ConnectionPoolPlugin
	SQLQueryRuntimeProvider
}, connInfo ConnectionInfo, querySQL string, opts QueryOptions, mapField func(*sql.ColumnType) datatype.FieldInfo) (*QueryResult, error) {
	if !opts.ReadOnly {
		return nil, fmt.Errorf("single-statement SQL execution requires read-only options")
	}
	if opts.outputPreflight != nil {
		return nil, ErrQueryOutputTransformUnsupported
	}
	if opts.analytical != nil {
		return nil, ErrAnalyticalUnsupported
	}
	return executeSQLWithConnectionPool(ctx, poolPlugin, connInfo, querySQL, opts, mapField, true)
}

func executeSQLWithConnectionPool(ctx context.Context, poolPlugin interface {
	ConnectionPoolPlugin
	SQLQueryRuntimeProvider
}, connInfo ConnectionInfo, querySQL string, opts QueryOptions, mapField func(*sql.ColumnType) datatype.FieldInfo, singleStatement bool) (*QueryResult, error) {
	if opts.analytical != nil && !opts.ReadOnly {
		return nil, ErrAnalyticalInvalid
	}
	if poolPlugin == nil {
		return nil, fmt.Errorf("connection pool plugin cannot be nil")
	}
	boundSQL, boundArgs, err := BindSQLRuntimeParameters(poolPlugin.SQLDialect(), querySQL, opts)
	if err != nil {
		return nil, err
	}
	if opts.Parameters != nil {
		querySQL = boundSQL
		opts.Args = boundArgs
	}
	if opts.ReadOnly {
		if err := commonquery.RequireReadOnly(querySQL); err != nil {
			return nil, fmt.Errorf("read-only SQL validation failed: %w", err)
		}
	}
	var readOnlyBoundary ControlledReadOnlySQLBoundary
	if opts.ReadOnly {
		controlled, ok := any(poolPlugin).(ControlledReadOnlySQLProvider)
		if !ok {
			return nil, fmt.Errorf("引擎 %s 不支持受控只读 SQL 执行", poolPlugin.Type())
		}
		readOnlyBoundary = controlled.ControlledReadOnlySQLBoundary()
		if !readOnlyBoundary.Valid() {
			return nil, fmt.Errorf("引擎 %s 的受控只读 SQL 边界无效：%q", poolPlugin.Type(), readOnlyBoundary)
		}
		if singleStatement && readOnlyBoundary != ControlledReadOnlySQLBoundaryValidatedStatement {
			return nil, fmt.Errorf("single-statement SQL execution requires validated_statement boundary")
		}
	}
	if opts.Limit > 0 {
		querySQL = commonquery.ForDialect(poolPlugin.SQLDialect()).PaginateQuerySQL(querySQL, opts.Limit, 0)
	}

	var db *gorm.DB
	var closeAfter bool
	if opts.EngineID != 0 && opts.EngineType != "" {
		pooled, err := GetOrCreatePoolFromFactory(&Engine{
			ID:             opts.EngineID,
			Version:        PoolEngineVersion(ctx, opts.EngineID),
			EngineType:     opts.EngineType,
			ConnectionInfo: connInfo,
		}, DefaultPoolConfig())
		if err != nil {
			return nil, fmt.Errorf("获取连接池失败：%w", err)
		}
		db = pooled
	} else {
		created, err := poolPlugin.CreateConnectionPool(connInfo, DefaultPoolConfig())
		if err != nil {
			return nil, fmt.Errorf("获取连接池失败：%w", err)
		}
		db = created
		closeAfter = true
	}

	if closeAfter {
		sqlDB, err := db.DB()
		if err == nil {
			defer sqlDB.Close()
		}
	}

	var decode func(datatype.FieldInfo, interface{}) (interface{}, error)
	if provider, ok := any(poolPlugin).(interface {
		DecodeSQLQueryValue(datatype.FieldInfo, interface{}) (interface{}, error)
	}); ok {
		decode = provider.DecodeSQLQueryValue
	}
	if singleStatement {
		sqlDB, err := db.DB()
		if err != nil {
			return nil, err
		}
		rows, err := sqlDB.QueryContext(ctx, querySQL, opts.Args...)
		if err != nil {
			return nil, &sqlStatementFailure{statement: querySQL, cause: err}
		}
		result, err := ScanSQLRows(rows, mapField, decode)
		if err != nil {
			return nil, &sqlStatementFailure{statement: querySQL, cause: err}
		}
		return result, nil
	}
	if opts.ReadOnly {
		preflight := opts.outputPreflight
		if opts.analytical != nil {
			validator, ok := any(poolPlugin).(AnalyticalSQLExecutionValidator)
			if !ok {
				return nil, ErrAnalyticalUnsupported
			}
			preflight = func(ctx context.Context, tx *sql.Tx) error {
				return validator.ValidateAnalyticalExecution(ctx, tx, opts.analytical.sourceBindings())
			}
		}
		trackTimeout := opts.EngineID != 0 && opts.EngineType != ""
		return executeReadOnlySQL(ctx, db, poolPlugin.SQLDialect(), readOnlyBoundary, querySQL, opts.Args, preflight, mapField, decode, trackTimeout, poolPlugin)
	}
	rows, err := db.WithContext(ctx).Raw(querySQL, opts.Args...).Rows()
	if err != nil {
		return nil, &sqlStatementFailure{statement: querySQL, cause: err}
	}
	result, err := ScanSQLRows(rows, mapField, decode)
	if err != nil {
		return nil, &sqlStatementFailure{statement: querySQL, cause: err}
	}
	return result, nil
}

func executeReadOnlySQL(ctx context.Context, db *gorm.DB, dialect string, boundary ControlledReadOnlySQLBoundary, query string, args []interface{}, preflight func(context.Context, *sql.Tx) error, mapField func(*sql.ColumnType) datatype.FieldInfo, decode func(datatype.FieldInfo, interface{}) (interface{}, error), trackTimeout bool, provider EnginePlugin) (_ *QueryResult, err error) {
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("获取数据库连接失败：%w", err)
	}
	isolation := sql.LevelDefault
	if preflight != nil {
		isolation = sql.LevelReadCommitted
	}
	begin := sqlDB.BeginTx
	var readConn *SQLReadConnection
	if trackTimeout {
		conn, acquireErr := AcquireSQLReadConnection(ctx, sqlDB, provider)
		if acquireErr != nil {
			return nil, acquireErr
		}
		defer func() { err = errors.Join(err, conn.Close()) }()
		readConn = conn
		begin = conn.BeginTx
		defer func() { err = SQLExecutionError(err) }()
	}
	tx, err := BeginControlledReadOnlySQLTransactionWith(ctx, begin, dialect, boundary, isolation)
	if err != nil {
		return nil, fmt.Errorf("开启只读事务失败：%w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if preflight != nil {
		if err := preflight(ctx, tx); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
	}
	if readConn != nil {
		if err := readConn.BeforeQuery(ctx, tx, query); err != nil {
			return nil, err
		}
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		if ctx.Err() != nil {
			err = errors.Join(ctx.Err(), err)
		}
		return nil, &sqlStatementFailure{statement: query, cause: err}
	}
	result, err := ScanSQLRows(rows, mapField, decode)
	if err != nil {
		if ctx.Err() != nil {
			err = errors.Join(ctx.Err(), err)
		}
		return nil, &sqlStatementFailure{statement: query, cause: err}
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交只读事务失败：%w", err)
	}
	committed = true
	return result, nil
}

// BeginControlledReadOnlySQLTransaction begins the transaction required by a
// declared read-only boundary. Validated-statement callers must validate or
// generate the SQL before calling this helper.
func BeginControlledReadOnlySQLTransaction(ctx context.Context, db *sql.DB, dialect string, boundary ControlledReadOnlySQLBoundary, isolation sql.IsolationLevel) (*sql.Tx, error) {
	if db == nil {
		return nil, fmt.Errorf("SQL database cannot be nil")
	}
	return BeginControlledReadOnlySQLTransactionWith(ctx, db.BeginTx, dialect, boundary, isolation)
}

// BeginControlledReadOnlySQLTransactionWith uses the same transaction boundary on a borrowed connection.
func BeginControlledReadOnlySQLTransactionWith(ctx context.Context, begin func(context.Context, *sql.TxOptions) (*sql.Tx, error), dialect string, boundary ControlledReadOnlySQLBoundary, isolation sql.IsolationLevel) (*sql.Tx, error) {
	dialectName := strings.ToLower(strings.TrimSpace(dialect))
	switch boundary {
	case ControlledReadOnlySQLBoundaryDatabaseTransaction:
		if dialectName != commonquery.DialectPostgreSQL && dialectName != commonquery.DialectMySQL && dialectName != commonquery.DialectOracle && dialectName != commonquery.DialectDameng {
			return nil, fmt.Errorf("SQL 方言 %s 不支持数据库事务只读边界", dialect)
		}
		var options *sql.TxOptions
		if dialectName == commonquery.DialectOracle || dialectName == commonquery.DialectDameng {
			if isolation != sql.LevelDefault {
				options = &sql.TxOptions{Isolation: isolation}
			}
		} else {
			options = &sql.TxOptions{Isolation: isolation, ReadOnly: true}
		}
		tx, err := begin(ctx, options)
		if err != nil {
			return nil, err
		}
		if dialectName == commonquery.DialectOracle || dialectName == commonquery.DialectDameng {
			if _, err := tx.ExecContext(ctx, "SET TRANSACTION READ ONLY"); err != nil {
				_ = tx.Rollback()
				return nil, fmt.Errorf("设置只读事务失败：%w", err)
			}
			return tx, nil
		}
		return tx, nil
	case ControlledReadOnlySQLBoundaryValidatedStatement:
		if isolation == sql.LevelDefault {
			return begin(ctx, nil)
		}
		return begin(ctx, &sql.TxOptions{Isolation: isolation})
	default:
		return nil, fmt.Errorf("受控只读 SQL 边界无效：%q", boundary)
	}
}

// ScanSQLRows is the single bounded SQL result scanner. The Provider supplies
// native field facts and, when needed, its engine-specific value decoder.
func ScanSQLRows(rows *sql.Rows, mapField func(*sql.ColumnType) datatype.FieldInfo, decode func(datatype.FieldInfo, interface{}) (interface{}, error)) (*QueryResult, error) {
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("获取列名失败：%w", err)
	}

	if mapField == nil {
		return nil, fmt.Errorf("SQL result type mapper is required")
	}
	types, err := rows.ColumnTypes()
	if err != nil {
		return nil, fmt.Errorf("read SQL result column types: %w", err)
	}
	fields := make([]datatype.FieldInfo, len(types))
	seen := make(map[string]bool, len(types))
	for i, column := range types {
		if seen[column.Name()] {
			return nil, fmt.Errorf("SQL result contains duplicate output column names")
		}
		seen[column.Name()] = true
		field := mapField(column)
		field.Name = column.Name()
		fields[i] = field
	}
	// Scan overwrites each destination. Each result row retains its own values.
	values := make([]interface{}, len(columns))
	valuePtrs := make([]interface{}, len(columns))
	for i := range values {
		valuePtrs[i] = &values[i]
	}
	var resultRows []map[string]interface{}
	for rows.Next() {
		if err := rows.Scan(valuePtrs...); err != nil {
			return nil, fmt.Errorf("扫描行失败：%w", err)
		}
		row := make(map[string]interface{}, len(columns))
		for i, col := range columns {
			value := SQLQueryValue(fields[i], values[i])
			if decode != nil {
				value, err = decode(fields[i], value)
				if err != nil {
					return nil, err
				}
			}
			row[col] = value
		}
		resultRows = append(resultRows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历结果失败：%w", err)
	}

	return &QueryResult{Columns: columns, Fields: fields, Rows: resultRows}, nil
}

// SQLResultFieldMapper derives output fields from native result metadata using
// the Provider's existing type mapping. Providers can normalize protocol-specific
// metadata before returning the field; the scanner never guesses from row values.
func SQLResultFieldMapper(mapType func(string) datatype.FieldType) func(*sql.ColumnType) datatype.FieldInfo {
	return func(column *sql.ColumnType) datatype.FieldInfo {
		native := column.DatabaseTypeName()
		declaration := native
		precision, scale, hasDecimal := column.DecimalSize()
		if hasDecimal && precision > 0 && scale >= 0 && !strings.Contains(native, "(") {
			declaration = fmt.Sprintf("%s(%d,%d)", native, precision, scale)
		}
		field := datatype.FieldInfo{Name: column.Name(), NativeType: native, Type: mapType(declaration), Nullable: true}
		if nullable, ok := column.Nullable(); ok {
			field.Nullable = nullable
		}
		if field.Type == datatype.FieldTypeDecimal && hasDecimal && precision > 0 && scale >= 0 {
			field.Precision, field.Scale = int(precision), int(scale)
		}
		return field
	}
}

// BindSQLRuntimeParameters applies the same parameter contract used by SQL
// execution. Dialect providers may use it before parsing the execution-bound
// statement for query planning facts such as QueryReadSet.
func BindSQLRuntimeParameters(dialect, sql string, opts QueryOptions) (string, []interface{}, error) {
	if opts.Parameters != nil && len(opts.Args) > 0 {
		return "", nil, fmt.Errorf("query options cannot contain both named parameters and positional args")
	}
	if opts.Parameters == nil {
		return sql, opts.Args, nil
	}
	boundSQL, boundArgs, err := commonquery.BindSQL(sql, opts.Parameters, commonquery.SQLPlaceholderStyleForDialect(dialect))
	if err != nil {
		return "", nil, fmt.Errorf("bind SQL query parameters: %w", err)
	}
	return boundSQL, boundArgs, nil
}

// PrepareSQLRuntimeQuery binds parameters once and returns the only execution
// route for an ordinary SQL query. A nil resolver means the dialect has not yet
// implemented a complete QueryReadSet; execution remains available, while
// ReadSet fails closed with ErrQueryReadSetUnresolved.
func PrepareSQLRuntimeQuery(
	provider SQLQueryRuntimeProvider,
	connInfo ConnectionInfo,
	req QueryRequest,
	resolveReadSet func(context.Context, ConnectionInfo, QueryRequest) (*QueryReadSet, error),
	resolveLineage func(context.Context, ConnectionInfo, QueryRequest, *QueryReadSet) (*QueryOutputLineage, error),
) (PreparedQuery, error) {
	if provider == nil {
		return nil, fmt.Errorf("SQL query runtime provider cannot be nil")
	}
	if err := validateAnalyticalQueryRequest(provider, req); err != nil {
		return nil, err
	}
	preparedReq, err := prepareQueryRequest(provider.Type(), req)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(preparedReq.Language, "sql") {
		return nil, fmt.Errorf("SQL query runtime requires language sql")
	}
	boundSQL, boundArgs, err := BindSQLRuntimeParameters(provider.SQLDialect(), preparedReq.Query, preparedReq.Options)
	if err != nil {
		return nil, err
	}
	preparedReq.Query = boundSQL
	preparedReq.Options.Parameters = nil
	preparedReq.Options.Args = cloneQueryValues(boundArgs)
	if preparedReq.Options.ReadOnly {
		if err := commonquery.RequireReadOnly(preparedReq.Query); err != nil {
			return nil, fmt.Errorf("read-only SQL validation failed: %w", err)
		}
	}
	analysis, err := NewQueryAnalysis(preparedReq.Language, QuerySchemaCoverageUnknown)
	if err != nil {
		return nil, err
	}
	preparedConnInfo := cloneQueryConnectionInfo(connInfo)
	var readSet func(context.Context) (*QueryReadSet, error)
	if resolveReadSet != nil {
		readSet = func(ctx context.Context) (*QueryReadSet, error) {
			result, err := resolveReadSet(ctx, cloneQueryConnectionInfo(preparedConnInfo), cloneQueryRequest(preparedReq))
			return result, remapQueryErrorSource(err, req.Query, preparedReq.Query)
		}
	}
	var lineage func(context.Context, *QueryReadSet) (*QueryOutputLineage, error)
	if resolveLineage != nil {
		lineage = func(ctx context.Context, readSet *QueryReadSet) (*QueryOutputLineage, error) {
			result, err := resolveLineage(ctx, cloneQueryConnectionInfo(preparedConnInfo), cloneQueryRequest(preparedReq), readSet.Clone())
			if err == nil && preparedReq.analytical != nil {
				result = preparedReq.analytical.normalizeLineage(result)
			}
			return result, err
		}
	}
	plan := &preparedSQLQuery{providerType: provider.Type(), connInfo: preparedConnInfo, request: preparedReq}
	if outputProvider, ok := provider.(SQLQueryOutputCompilerProvider); ok {
		plan.outputCompiler = outputProvider.SQLQueryOutputCompiler()
	}
	prepared, err := NewPreparedQuery(analysis, nil, readSet, lineage, func(ctx context.Context) (*QueryResult, error) {
		if plan.outputErr != nil {
			return nil, plan.outputErr
		}
		request := cloneQueryRequest(plan.request)
		request.Options.analytical = request.analytical
		if request.analytical != nil && request.Options.Timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, request.Options.Timeout)
			defer cancel()
		}
		result, err := provider.ExecuteSQL(ctx, cloneQueryConnectionInfo(preparedConnInfo), request.Query, request.Options)
		if err != nil {
			return nil, remapQueryErrorSource(err, req.Query, request.Query)
		}
		if plan.outputFinalize != nil {
			if err := plan.outputFinalize(result); err != nil {
				return nil, err
			}
		}
		if request.analytical != nil {
			return request.analytical.normalizeResult(result)
		}
		return result, nil
	})
	if err != nil {
		return nil, err
	}
	plan.preparedQuery = prepared.(*preparedQuery)
	if plan.outputCompiler != nil {
		return &preparedSQLQueryWithOutput{plan}, nil
	}
	return plan, nil
}

type preparedSQLQuery struct {
	*preparedQuery
	providerType    string
	connInfo        ConnectionInfo
	request         QueryRequest
	outputCompiler  SQLQueryOutputCompiler
	outputAttempted bool
	outputErr       error
	outputFinalize  func(*QueryResult) error
}

func (p *preparedSQLQuery) sqlPreparedState() *preparedSQLQuery { return p }

// ConsumeSQLPreparedQuery transfers the already-bound SQL request from the
// shared one-shot PreparedQuery to a streaming session or atomic table result owned by the same
// provider type. It is the only SQL prepared-request bridge; providers must not
// re-bind the original request or call Execute after consuming it.
func ConsumeSQLPreparedQuery(prepared PreparedQuery, provider SQLQueryRuntimeProvider) (ConnectionInfo, QueryRequest, error) {
	_, conn, request, err := consumeSQLPreparedQuery(prepared, provider, false)
	return conn, request, err
}

func consumeSQLPreparedQuery(prepared PreparedQuery, provider SQLQueryRuntimeProvider, outputProtocol bool) (*preparedSQLQuery, ConnectionInfo, QueryRequest, error) {
	state, ok := prepared.(interface{ sqlPreparedState() *preparedSQLQuery })
	if !ok || provider == nil {
		return nil, nil, QueryRequest{}, fmt.Errorf("SQL query read session requires a PreparedQuery from the same provider type")
	}
	plan := state.sqlPreparedState()
	if plan == nil || plan.providerType != provider.Type() {
		return nil, nil, QueryRequest{}, fmt.Errorf("SQL query read session requires a PreparedQuery from the same provider type")
	}
	plan.mu.Lock()
	defer plan.mu.Unlock()
	if plan.consumed {
		return nil, nil, QueryRequest{}, ErrPreparedQueryConsumed
	}
	if plan.outputErr != nil {
		return nil, nil, QueryRequest{}, plan.outputErr
	}
	if plan.outputFinalize != nil && !outputProtocol {
		return nil, nil, QueryRequest{}, ErrQueryOutputTransformUnsupported
	}
	// Streaming cannot release data before all analytical checks are consumed.
	if plan.request.analytical != nil {
		return nil, nil, QueryRequest{}, ErrAnalyticalUnsupported
	}
	plan.consumed = true
	return plan, cloneQueryConnectionInfo(plan.connInfo), cloneQueryRequest(plan.request), nil
}

func prepareQueryRequest(engineType string, req QueryRequest) (QueryRequest, error) {
	prepared := cloneQueryRequest(req)
	prepared.Language = strings.ToLower(strings.TrimSpace(prepared.Language))
	prepared.Query = strings.TrimSpace(prepared.Query)
	if prepared.Language == "" || prepared.Query == "" {
		return QueryRequest{}, fmt.Errorf("query language and text are required")
	}
	if prepared.EngineID != 0 && prepared.Options.EngineID != 0 && prepared.EngineID != prepared.Options.EngineID {
		return QueryRequest{}, fmt.Errorf("query engine identity is inconsistent")
	}
	if prepared.EngineID == 0 {
		prepared.EngineID = prepared.Options.EngineID
	}
	prepared.Options.EngineID = prepared.EngineID
	if prepared.Options.EngineType == "" {
		prepared.Options.EngineType = strings.TrimSpace(engineType)
	}
	return prepared, nil
}

func cloneQueryRequest(req QueryRequest) QueryRequest {
	cloned := req
	if req.TargetPath != nil {
		path := cloneEngineCatalogPath(*req.TargetPath)
		cloned.TargetPath = &path
	}
	cloned.Options.Args = cloneQueryValues(req.Options.Args)
	cloned.Options.Parameters = cloneQueryValueMap(req.Options.Parameters)
	return cloned
}

func cloneQueryConnectionInfo(connInfo ConnectionInfo) ConnectionInfo {
	if connInfo == nil {
		return nil
	}
	cloned := make(ConnectionInfo, len(connInfo))
	for key, value := range connInfo {
		cloned[key] = cloneQueryValue(value)
	}
	return cloned
}

func cloneQueryValueMap(values map[string]interface{}) map[string]interface{} {
	if values == nil {
		return nil
	}
	cloned := make(map[string]interface{}, len(values))
	for key, value := range values {
		cloned[key] = cloneQueryValue(value)
	}
	return cloned
}

func cloneQueryValues(values []interface{}) []interface{} {
	if values == nil {
		return nil
	}
	cloned := make([]interface{}, len(values))
	for index, value := range values {
		cloned[index] = cloneQueryValue(value)
	}
	return cloned
}

func cloneQueryValue(value interface{}) interface{} {
	switch typed := value.(type) {
	case []byte:
		return append([]byte(nil), typed...)
	case []interface{}:
		return cloneQueryValues(typed)
	case map[string]interface{}:
		return cloneQueryValueMap(typed)
	default:
		return value
	}
}

// ReadSQLBatch adapts SQLQueryRuntimeProvider to BatchReadableProvider.
func ReadSQLBatch(ctx context.Context, provider SQLQueryRuntimeProvider, connInfo ConnectionInfo, path EngineCatalogPath, opts BatchReadOptions) (*BatchData, error) {
	if len(opts.Args) > 0 {
		parameterized, ok := provider.(ParameterizedSQLQueryRuntimeProvider)
		if !ok || !parameterized.SupportsParameterizedQueries() {
			return nil, fmt.Errorf("engine %s does not support parameterized SQL batch reads", provider.Type())
		}
	}
	query := strings.TrimSpace(opts.Query)
	if query == "" {
		segments := EngineCatalogPathWithoutRoot(path).Segments
		if len(segments) < 2 {
			return nil, fmt.Errorf("SQL batch read requires item path or query")
		}
		namespace := segments[len(segments)-2].Name
		item := segments[len(segments)-1].Name
		query = sampleSQLForDialect(provider.SQLDialect(), namespace, item, opts.Limit, opts.Offset)
	} else if opts.Limit > 0 {
		query = commonquery.ForDialect(provider.SQLDialect()).PaginateQuerySQL(query, opts.Limit, int(opts.Offset))
	}
	result, err := provider.ExecuteSQL(ctx, connInfo, query, QueryOptions{
		EngineID: path.EngineID, EngineType: provider.Type(), Limit: opts.Limit, Args: opts.Args,
	})
	if err != nil {
		return nil, err
	}
	return QueryResultToBatchData(result, opts.Offset), nil
}

func sampleSQLForDialect(dialect, namespace, item string, limit int, offset int64) string {
	if limit <= 0 {
		limit = 1000
	}
	return commonquery.ForDialect(dialect).SelectTableSQL("*", namespace, item, "", "", limit, int(offset))
}

// SampleSQLForDialectCatalogPath builds a bounded query for one real tabular Catalog leaf.
func SampleSQLForDialectCatalogPath(dialect string, path EngineCatalogPath, limit int) string {
	segments := EngineCatalogPathWithoutRoot(path).Segments
	if len(segments) < 2 {
		return ""
	}
	return sampleSQLForDialect(dialect, segments[len(segments)-2].Name, segments[len(segments)-1].Name, limit, 0)
}

func QueryResultToBatchData(result *QueryResult, offset int64) *BatchData {
	if result == nil {
		return &BatchData{Offset: offset}
	}
	fields := make([]datatype.FieldInfo, 0, len(result.Columns))
	for _, column := range result.Columns {
		fields = append(fields, datatype.FieldInfo{
			Name: column, Type: inferQueryResultFieldType(result.Rows, column), Nullable: true,
		})
	}
	return &BatchData{
		Rows:   result.Rows,
		Fields: fields,
		Offset: offset,
	}
}

func inferQueryResultFieldType(rows []map[string]interface{}, column string) datatype.FieldType {
	fieldType := datatype.FieldTypeUnknown
	for _, row := range rows {
		value := row[column]
		if value == nil {
			continue
		}
		candidate := queryResultValueFieldType(value)
		if fieldType == datatype.FieldTypeUnknown {
			fieldType = candidate
			continue
		}
		if candidate != fieldType {
			if datatype.IsNumericFieldType(fieldType) && datatype.IsNumericFieldType(candidate) {
				fieldType = datatype.FieldTypeDouble
				continue
			}
			return datatype.FieldTypeMixed
		}
	}
	return fieldType
}

func queryResultValueFieldType(value interface{}) datatype.FieldType {
	switch value.(type) {
	case bool:
		return datatype.FieldTypeBool
	case int, int8, int16, int32:
		return datatype.FieldTypeInt
	case int64, uint, uint8, uint16, uint32, uint64:
		return datatype.FieldTypeBigInt
	case float32:
		return datatype.FieldTypeFloat
	case float64:
		return datatype.FieldTypeDouble
	case []byte:
		return datatype.FieldTypeBytes
	case time.Time:
		return datatype.FieldTypeTimestamp
	case map[string]interface{}:
		return datatype.FieldTypeJSON
	case []interface{}:
		return datatype.FieldTypeArray
	case string, fmt.Stringer:
		return datatype.FieldTypeString
	default:
		kind := reflect.TypeOf(value).Kind()
		if kind == reflect.Map || kind == reflect.Struct {
			return datatype.FieldTypeJSON
		}
		if kind == reflect.Array || kind == reflect.Slice {
			return datatype.FieldTypeArray
		}
		return datatype.FieldTypeUnknown
	}
}

// SQLQueryValue preserves native binary semantics using the actual output type.
// Engine decoders run afterwards, before protection and result delivery.
func SQLQueryValue(field datatype.FieldInfo, value interface{}) interface{} {
	if field.Type == datatype.FieldTypeBytes {
		if text, ok := value.(string); ok {
			return []byte(text)
		}
	}
	if raw, ok := value.([]byte); ok {
		if field.Type == datatype.FieldTypeBytes || field.Type == datatype.FieldTypeGeometry {
			if raw == nil {
				return []byte(nil)
			}
			return append([]byte{}, raw...)
		}
		return string(raw)
	}
	return value
}
