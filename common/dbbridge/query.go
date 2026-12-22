package dbbridge

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/oracle"
	"github.com/addp/common/models"
	commonquery "github.com/addp/common/query"
)

var (
	ErrSampleQueryUnavailable   = errors.New("当前引擎没有可生成样例查询的真实数据")
	ErrSampleQueryResourceEmpty = errors.New("所选资源没有可生成查询模板的真实数据")
)

// ExecutableSampleQueryOptions separates the query returned to the caller from
// the bounded query used to validate it. QueryLimit only applies to generated
// SQL; ValidationLimit never changes the returned query.
type ExecutableSampleQueryOptions struct {
	QueryLimit      int
	ValidationLimit int
	Path            *plugin.EngineCatalogPath
}

// GenerateSampleQuery 从当前引擎的实时 Catalog 生成一个可直接执行的样例查询。
func GenerateSampleQuery(ctx context.Context, engine *models.Engine, queryLimit int) (query string, language string, err error) {
	return generateSampleQueryWithPath(ctx, engine, queryLimit, nil)
}

func generateSampleQueryWithPath(ctx context.Context, engine *models.Engine, queryLimit int, selectedPath *plugin.EngineCatalogPath) (query string, language string, err error) {
	if engine == nil {
		return "", "", fmt.Errorf("%w: 引擎不能为空", ErrSampleQueryUnavailable)
	}
	engineType := strings.ToLower(engine.EngineType)

	sampleCtx, cancel := context.WithTimeout(plugin.WithPoolEngineVersion(ctx, engine.ID, engine.Version), 10*time.Second)
	defer cancel()

	p, err := plugin.Get(engineType)
	if err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrSampleQueryUnavailable, err)
	}
	connInfo := plugin.ConnectionInfo(engine.ConnectionInfo)
	if selectedPath != nil {
		qp, ok := p.(plugin.QueryRuntimeProvider)
		if !ok {
			return "", "", fmt.Errorf("%w: 引擎未提供查询运行时", ErrSampleQueryUnavailable)
		}
		q, language := qp.GenerateSampleQuery(sampleCtx, connInfo, plugin.SampleQueryOptions{Path: *selectedPath})
		if strings.TrimSpace(q) == "" || strings.TrimSpace(language) == "" {
			return "", "", ErrSampleQueryUnavailable
		}
		return q, language, nil
	}

	if _, ok := p.(plugin.SQLQueryRuntimeProvider); ok {
		cp, ok := p.(plugin.EngineCatalogProvider)
		if !ok {
			return "", "", fmt.Errorf("%w: 引擎未提供实时 Catalog", ErrSampleQueryUnavailable)
		}
		q, catalogErr := generateCatalogSampleQuery(sampleCtx, p, cp, connInfo, engine.ID, engineType, queryLimit)
		if catalogErr != nil {
			return "", "", catalogErr
		}
		return q, "sql", nil
	}

	qp, ok := p.(plugin.QueryRuntimeProvider)
	if !ok {
		return "", "", fmt.Errorf("%w: 引擎未提供查询运行时", ErrSampleQueryUnavailable)
	}
	q, language := qp.GenerateSampleQuery(sampleCtx, connInfo, plugin.SampleQueryOptions{})
	if strings.TrimSpace(q) == "" || strings.TrimSpace(language) == "" {
		return "", "", ErrSampleQueryUnavailable
	}
	return q, language, nil
}

// GenerateExecutableSampleQuery returns a real catalog-based sample only after
// the same read-only runtime path has produced at least one row.
func GenerateExecutableSampleQuery(
	ctx context.Context,
	engine *models.Engine,
	requiredLanguage string,
	options ExecutableSampleQueryOptions,
) (string, string, error) {
	query, language, err := generateSampleQueryWithPath(ctx, engine, options.QueryLimit, options.Path)
	if err != nil {
		return "", "", err
	}
	if requiredLanguage != "" && !strings.EqualFold(language, requiredLanguage) {
		return "", "", fmt.Errorf("%w: 查询语言 %s 不受当前入口支持", ErrSampleQueryUnavailable, language)
	}
	validationQuery := query
	if options.ValidationLimit > 0 && strings.EqualFold(language, "sql") {
		dialect, dialectErr := sqlDialectForEngine(engine.EngineType)
		if dialectErr != nil {
			return "", "", fmt.Errorf("%w: %v", ErrSampleQueryUnavailable, dialectErr)
		}
		validationQuery = commonquery.ForDialect(dialect).PaginateQuerySQL(query, options.ValidationLimit, 0)
	}
	result, err := ExecuteReadOnlyRuntimeQueryWithPath(ctx, engine, language, validationQuery, nil, 0, options.Path)
	if err != nil {
		return "", "", fmt.Errorf("%w: 样例查询执行失败: %v", ErrSampleQueryUnavailable, err)
	}
	if result == nil || len(result.Rows) == 0 {
		if options.Path != nil {
			return "", "", fmt.Errorf("%w: 样例查询没有返回数据", ErrSampleQueryResourceEmpty)
		}
		return "", "", fmt.Errorf("%w: 样例查询没有返回数据", ErrSampleQueryUnavailable)
	}
	return query, language, nil
}

func generateCatalogSampleQuery(ctx context.Context, enginePlugin plugin.EnginePlugin, cp plugin.EngineCatalogProvider, connInfo plugin.ConnectionInfo, engineID uint, engineType string, queryLimit int) (string, error) {
	sqlProvider, ok := enginePlugin.(plugin.SQLQueryRuntimeProvider)
	if !ok {
		return "", fmt.Errorf("%w: 引擎未声明 SQL 方言", ErrSampleQueryUnavailable)
	}
	modelProvider, ok := enginePlugin.(plugin.EngineCatalogModelProvider)
	if !ok {
		return "", fmt.Errorf("%w: 引擎未声明 Catalog 模型", ErrSampleQueryUnavailable)
	}
	model := modelProvider.EngineCatalogModel()
	if plugin.EngineCatalogLeafTerm(model) != plugin.EngineCatalogTermTable {
		return "", fmt.Errorf("%w: Catalog leaf 不是表", ErrSampleQueryUnavailable)
	}

	namespaces, err := cp.ListChildren(ctx, connInfo, plugin.EngineCatalogRootPath(model, engineID), plugin.ListOptions{})
	if err != nil {
		return "", fmt.Errorf("%w: 列出 Catalog namespace 失败: %v", ErrSampleQueryUnavailable, err)
	}

	resource := &plugin.Engine{ID: engineID, EngineType: engineType, ConnectionInfo: connInfo}
	foundTable := false
	for _, namespace := range namespaces {
		if namespace.Role != plugin.EngineCatalogRoleBranch {
			continue
		}

		items, err := cp.ListChildren(ctx, connInfo, namespace.Path, plugin.ListOptions{})
		if err != nil {
			return "", fmt.Errorf("%w: 列出 Catalog leaf 失败: %v", ErrSampleQueryUnavailable, err)
		}

		for _, item := range items {
			if item.Role != plugin.EngineCatalogRoleLeaf {
				continue
			}
			foundTable = true
			if catalogEntryRowCount(item) > 0 {
				return tableSampleSQL(sqlProvider.SQLDialect(), namespace.Name, item.Name, queryLimit), nil
			}
			count, countErr := plugin.CountEngineCatalogItemRows(ctx, resource, item.Path)
			if countErr == nil && count > 0 {
				return tableSampleSQL(sqlProvider.SQLDialect(), namespace.Name, item.Name, queryLimit), nil
			}
		}
	}

	if foundTable {
		return "", fmt.Errorf("%w: Catalog 中没有有数据的表", ErrSampleQueryUnavailable)
	}
	return "", fmt.Errorf("%w: Catalog 中没有表", ErrSampleQueryUnavailable)
}

func tableSampleSQL(dialect, namespace, table string, limit int) string {
	return commonquery.SelectAllSampleSQL(dialect, namespace, table, limit)
}

func catalogEntryRowCount(entry plugin.EngineCatalogEntry) int64 {
	if entry.Table == nil || entry.Table.RowCount == nil {
		return 0
	}
	return *entry.Table.RowCount
}

// ExecuteQuery executes an ordinary query through the Provider-owned
// PrepareQuery -> Execute route for every query language and engine.
func ExecuteQuery(ctx context.Context, engine *models.Engine, query string) (*plugin.QueryResult, error) {
	if engine == nil {
		return nil, fmt.Errorf("引擎不能为空")
	}
	ctx = plugin.WithPoolEngineVersion(ctx, engine.ID, engine.Version)
	engineType := strings.ToLower(engine.EngineType)
	p, err := plugin.Get(engineType)
	if err != nil {
		return nil, err
	}
	provider, ok := p.(plugin.QueryRuntimeProvider)
	if !ok {
		return nil, fmt.Errorf("引擎不支持普通查询运行时")
	}
	prepared, err := provider.PrepareQuery(ctx, plugin.ConnectionInfo(engine.ConnectionInfo), plugin.QueryRequest{
		EngineID: engine.ID,
		Language: firstQueryLanguage(provider.QueryLanguages()),
		Query:    query,
		Options: plugin.QueryOptions{
			EngineID: engine.ID, EngineType: engine.EngineType,
		},
	})
	if err != nil {
		return nil, err
	}
	return prepared.Execute(ctx)
}

// ExecuteGraphQuery 统一图查询执行入口
// 对支持 GraphQueryProvider 的引擎（Neo4j 等）同时返回表格数据和图结构数据（节点/关系）
// 对其他引擎回退到 ExecuteQuery 并包装结果（GraphData 为 nil）
func ExecuteGraphQuery(ctx context.Context, engine *models.Engine, query string) (*plugin.GraphQueryResult, error) {
	engineType := strings.ToLower(engine.EngineType)

	p, err := plugin.Get(engineType)
	if err == nil {
		if gqp, ok := p.(plugin.GraphQueryProvider); ok {
			return gqp.ExecuteGraphQuery(ctx, plugin.ConnectionInfo(engine.ConnectionInfo), query, plugin.QueryOptions{
				EngineID:   engine.ID,
				EngineType: engine.EngineType,
			})
		}
	}

	// 回退：普通查询，无图数据
	qr, err := ExecuteQuery(ctx, engine, query)
	if err != nil {
		return nil, err
	}
	return &plugin.GraphQueryResult{QueryResult: *qr}, nil
}

// SupportsReadOnlySQLExecution reports whether dbbridge can establish the
// provider-declared controlled read-only boundary. Unsupported engines must be
// rejected instead of falling back to an ordinary privileged connection.
func SupportsReadOnlySQLExecution(engineType string) bool {
	registered, err := plugin.Get(strings.ToLower(strings.TrimSpace(engineType)))
	if err != nil {
		return false
	}
	provider, ok := registered.(plugin.ControlledReadOnlySQLProvider)
	return ok && provider.ControlledReadOnlySQLBoundary().Valid()
}

// ExecuteReadOnlyQuery executes one SQL query through the provider-declared
// controlled read-only boundary. It is the only dbbridge path for User
// executions classified as read.
func ExecuteReadOnlyQuery(ctx context.Context, engine *models.Engine, query string, parameters map[string]interface{}, limit int) (*plugin.QueryResult, error) {
	if engine == nil || !SupportsReadOnlySQLExecution(engine.EngineType) {
		return nil, fmt.Errorf("引擎不支持受控只读 SQL 执行")
	}
	ctx = plugin.WithPoolEngineVersion(ctx, engine.ID, engine.Version)
	registered, err := plugin.Get(engine.EngineType)
	if err != nil {
		return nil, err
	}
	sqlRuntime := registered.(plugin.ControlledReadOnlySQLProvider)
	dialect := sqlRuntime.SQLDialect()
	if !commonquery.ForDialect(dialect).IsOracle() {
		return sqlRuntime.ExecuteSQL(ctx, plugin.ConnectionInfo(engine.ConnectionInfo), query, plugin.QueryOptions{
			EngineID: engine.ID, EngineType: engine.EngineType, Limit: limit, ReadOnly: true, Parameters: parameters,
		})
	}
	boundQuery, args, err := bindSQLExecutionParameters(dialect, query, parameters)
	if err != nil {
		return nil, err
	}
	query = boundQuery
	db, err := GetOrCreatePool(engine, DefaultPoolConfig())
	if err != nil {
		return nil, fmt.Errorf("获取连接池失败：%w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("获取数据库连接失败：%w", err)
	}
	tx, err := plugin.BeginControlledReadOnlySQLTransaction(ctx, sqlDB, dialect, sqlRuntime.ControlledReadOnlySQLBoundary(), sql.LevelDefault)
	if err != nil {
		return nil, fmt.Errorf("开启只读事务失败：%w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if commonquery.ForDialect(dialect).IsOracle() {
		query, err = oracle.RewriteSpatialSelectAll(ctx, tx, query)
		if err != nil {
			return nil, fmt.Errorf("准备 Oracle Spatial 查询失败：%w", err)
		}
	}
	if limit > 0 {
		query = commonquery.ForDialect(dialect).PaginateQuerySQL(query, limit, 0)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	result, err := scanSQLRows(rows)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交只读事务失败：%w", err)
	}
	committed = true
	return result, nil
}

// ExecuteReadOnlyRuntimeQuery executes a non-SQL query through the engine's
// native QueryRuntimeProvider. The provider must enforce QueryOptions.ReadOnly.
func ExecuteReadOnlyRuntimeQuery(ctx context.Context, engine *models.Engine, language, query string, parameters map[string]interface{}, limit int) (*plugin.QueryResult, error) {
	return ExecuteReadOnlyRuntimeQueryWithPath(ctx, engine, language, query, parameters, limit, nil)
}

// ExecuteReadOnlyRuntimeQueryWithPath executes a native read-only query against
// the concrete catalog path selected by the caller.
func ExecuteReadOnlyRuntimeQueryWithPath(ctx context.Context, engine *models.Engine, language, query string, parameters map[string]interface{}, limit int, targetPath *plugin.EngineCatalogPath) (*plugin.QueryResult, error) {
	if engine == nil {
		return nil, fmt.Errorf("引擎不能为空")
	}
	ctx = plugin.WithPoolEngineVersion(ctx, engine.ID, engine.Version)
	p, err := plugin.Get(engine.EngineType)
	if err != nil {
		return nil, err
	}
	qp, ok := p.(plugin.QueryRuntimeProvider)
	if !ok {
		return nil, fmt.Errorf("引擎不支持普通查询运行时")
	}
	language = strings.ToLower(strings.TrimSpace(language))
	if language == "" || !slices.Contains(qp.QueryLanguages(), language) {
		return nil, fmt.Errorf("引擎不支持查询语言: %s", language)
	}
	prepared, err := qp.PrepareQuery(ctx, plugin.ConnectionInfo(engine.ConnectionInfo), plugin.QueryRequest{
		EngineID:   engine.ID,
		Language:   language,
		Query:      query,
		TargetPath: targetPath,
		Options: plugin.QueryOptions{
			EngineID: engine.ID, EngineType: engine.EngineType, Limit: limit, ReadOnly: true, Parameters: parameters,
		},
	})
	if err != nil {
		return nil, err
	}
	return prepared.Execute(ctx)
}

// ExecuteReadOnlyGraphQuery executes a native graph query through the same
// read-only and bounded result contract as other ad-hoc queries.
func ExecuteReadOnlyGraphQuery(ctx context.Context, engine *models.Engine, language, query string, parameters map[string]interface{}, limit int) (*plugin.GraphQueryResult, error) {
	return ExecuteReadOnlyGraphQueryWithPath(ctx, engine, language, query, parameters, limit, nil)
}

func ExecuteReadOnlyGraphQueryWithPath(ctx context.Context, engine *models.Engine, language, query string, parameters map[string]interface{}, limit int, targetPath *plugin.EngineCatalogPath) (*plugin.GraphQueryResult, error) {
	if engine == nil {
		return nil, fmt.Errorf("引擎不能为空")
	}
	p, err := plugin.Get(engine.EngineType)
	if err != nil {
		return nil, err
	}
	queryProvider, ok := p.(plugin.QueryRuntimeProvider)
	if !ok {
		return nil, fmt.Errorf("引擎不支持普通查询运行时")
	}
	language = strings.ToLower(strings.TrimSpace(language))
	if language == "" || !slices.Contains(queryProvider.QueryLanguages(), language) {
		return nil, fmt.Errorf("引擎不支持查询语言: %s", language)
	}
	graphProvider, ok := p.(plugin.PreparedGraphQueryProvider)
	if !ok {
		return nil, fmt.Errorf("引擎未提供可验证的图查询运行时")
	}
	prepared, err := graphProvider.PrepareGraphQuery(ctx, plugin.ConnectionInfo(engine.ConnectionInfo), plugin.QueryRequest{
		EngineID: engine.ID, Language: language, Query: query, TargetPath: targetPath,
		Options: plugin.QueryOptions{EngineID: engine.ID, EngineType: engine.EngineType, Limit: limit, ReadOnly: true, Parameters: parameters},
	})
	if err != nil {
		return nil, err
	}
	return prepared.ExecuteGraph(ctx)
}

// ExecuteStatement executes one non-read SQL statement and returns affected
// rows. The caller must classify and authorize the statement effect first.
func ExecuteStatement(ctx context.Context, engine *models.Engine, query string, parameters map[string]interface{}) (int64, error) {
	dialect, err := sqlDialectForEngine(engine.EngineType)
	if err != nil {
		return 0, err
	}
	query, args, err := bindSQLExecutionParameters(dialect, query, parameters)
	if err != nil {
		return 0, err
	}
	if engine.EngineType == "postgresql" || engine.EngineType == "mysql" {
		effect, err := commonquery.Classify(query)
		if err != nil {
			return 0, err
		}
		if effect == commonquery.Write || plugin.CurrentBoundedWrite(ctx) != nil {
			return executeSQLWrite(ctx, engine, query, args)
		}
	}
	db, err := GetOrCreatePool(engine, DefaultPoolConfig())
	if err != nil {
		return 0, fmt.Errorf("获取连接池失败：%w", err)
	}
	result := db.WithContext(ctx).Exec(query, args...)
	if result.Error != nil {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}

func bindSQLExecutionParameters(dialect, query string, parameters map[string]interface{}) (string, []interface{}, error) {
	if parameters == nil {
		return query, nil, nil
	}
	bound, args, err := commonquery.BindSQL(query, parameters, commonquery.SQLPlaceholderStyleForDialect(dialect))
	if err != nil {
		return "", nil, fmt.Errorf("绑定 SQL 查询参数失败: %w", err)
	}
	return bound, args, nil
}

func sqlDialectForEngine(engineType string) (string, error) {
	registered, err := plugin.Get(strings.ToLower(strings.TrimSpace(engineType)))
	if err != nil {
		return "", err
	}
	provider, ok := registered.(plugin.SQLQueryRuntimeProvider)
	if !ok || strings.TrimSpace(provider.SQLDialect()) == "" {
		return "", fmt.Errorf("引擎 %s 未声明 SQL 方言", engineType)
	}
	return provider.SQLDialect(), nil
}

func scanSQLRows(rows *sql.Rows) (*plugin.QueryResult, error) {
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("获取列名失败：%w", err)
	}

	var resultRows []map[string]interface{}
	for rows.Next() {
		values := make([]interface{}, len(columns))
		valuePtrs := make([]interface{}, len(columns))
		for i := range values {
			valuePtrs[i] = &values[i]
		}
		if err := rows.Scan(valuePtrs...); err != nil {
			return nil, fmt.Errorf("扫描行失败：%w", err)
		}
		row := make(map[string]interface{}, len(columns))
		for i, col := range columns {
			val := values[i]
			if b, ok := val.([]byte); ok {
				row[col] = string(b)
			} else {
				row[col] = val
			}
		}
		resultRows = append(resultRows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历结果失败：%w", err)
	}

	return &plugin.QueryResult{Columns: columns, Rows: resultRows}, nil
}

func firstQueryLanguage(languages []string) string {
	if len(languages) == 0 {
		return ""
	}
	return languages[0]
}

// executeSQLWrite never dispatches autocommit DML. In particular a cancelled
// MySQL client can return before the server finishes waiting on a row lock.
func executeSQLWrite(ctx context.Context, engine *models.Engine, statement string, args []any) (int64, error) {
	guard := plugin.CurrentBoundedWrite(ctx)
	p, err := plugin.Get(engine.EngineType)
	provider, ok := p.(plugin.SQLWriteProvider)
	if err != nil || !ok || guard == nil || guard.Recheck == nil {
		return 0, plugin.ErrBoundedTargetChanged
	}
	database, _ := engine.ConnectionInfo["database"].(string)
	path, action, err := provider.SQLWriteTarget(statement, database, engine.ID)
	if err != nil || !guard.Match(path, engine.Version) || guard.Mode != action {
		return 0, plugin.ErrBoundedTargetChanged
	}
	db, err := GetOrCreatePool(engine, DefaultPoolConfig())
	if err != nil {
		return 0, err
	}
	pool, err := db.DB()
	if err != nil {
		return 0, err
	}
	return transactSQLWrite(ctx, pool, provider, path, statement, args)
}

func transactSQLWrite(ctx context.Context, pool *sql.DB, provider plugin.SQLWriteProvider, path plugin.EngineCatalogPath, statement string, args []any) (int64, error) {
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := provider.LockSQLWrite(ctx, tx, path); err != nil {
		return 0, err
	}
	if err := plugin.CheckBoundedWrite(ctx); err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, statement, args...)
	if err != nil {
		return 0, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	if err := plugin.CheckBoundedWrite(ctx); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("SQL write commit outcome uncertain: %w", err)
	}
	return count, nil
}
