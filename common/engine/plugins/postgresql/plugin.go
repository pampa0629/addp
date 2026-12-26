package postgresql

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	commonquery "github.com/addp/common/query"
	_ "github.com/lib/pq"
	pgquery "github.com/pganalyze/pg_query_go/v6"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// PostgreSQLPlugin implements the PostgreSQL wire-protocol and SQL behavior.
// The optional identity is used by independently registered engines that have
// certified this protocol implementation while retaining their own engine type.
type PostgreSQLPlugin struct {
	identity *ProtocolIdentity
}

// ProtocolIdentity identifies an engine that reuses PostgreSQL protocol
// behavior. It does not copy PostgreSQL capabilities into that engine.
type ProtocolIdentity struct {
	EngineType  string
	DisplayName string
	// DriverName binds an independently registered database/sql driver to all
	// protocol operations. Empty preserves PostgreSQL's existing drivers.
	DriverName     string
	DefaultPort    int
	DefaultSSLMode string
	DSNParameters  map[string]string
	// CatalogFacts binds the owning plugin's certified optional catalog surface.
	// Nil leaves relational enrichment disabled for protocol adapters.
	CatalogFacts *plugin.EngineCatalogFactsCapability
	// AdditionalSystemSchemas extends PostgreSQL's built-in catalog filter for
	// a protocol-compatible engine's own reserved schemas.
	AdditionalSystemSchemas []string
	// AdditionalSystemTables extends the catalog filter for protocol-compatible
	// engines that expose reserved objects inside an otherwise business schema.
	AdditionalSystemTables []string
	// QueryCursor supplies driver-specific execution for FETCH without a cached
	// statement description. Nil uses the protocol driver's default.
	QueryCursor func(context.Context, *sql.Tx, string) (*sql.Rows, error)
	// TableResult catalog expressions adapt native facts in the shared target
	// guard. They are trusted Provider SQL, never request/connection options;
	// aliases c, a and n are pg_class, pg_attribute and pg_namespace respectively.
	// Empty expressions use the PostgreSQL catalog.
	TableResultRowSecurityExpression      string
	TableResultGeneratedExpression        string
	TableResultBuiltinNamespaceExpression string
	// TableReadCatalogCheckSQL is a compiled, native ordinary-table predicate
	// returning one boolean for schema, table and index-check parameters. The shared read path
	// holds the relation lock before executing it; requests cannot supply SQL.
	TableReadCatalogCheckSQL string
}

// NewProtocolCompatiblePlugin creates a PostgreSQL protocol implementation
// whose prepared queries and catalog paths retain the owning engine identity.
func NewProtocolCompatiblePlugin(identity ProtocolIdentity) *PostgreSQLPlugin {
	if identity.CatalogFacts != nil {
		facts := *identity.CatalogFacts
		identity.CatalogFacts = &facts
	}
	return &PostgreSQLPlugin{identity: &identity}
}

func (p *PostgreSQLPlugin) sqlDriverName() string {
	if p != nil && p.identity != nil && p.identity.DriverName != "" {
		return p.identity.DriverName
	}
	return "postgres"
}

var (
	_ plugin.BoundedWatermarkReadProvider        = (*PostgreSQLPlugin)(nil)
	_ plugin.SpatialFeatureReadProvider          = (*PostgreSQLPlugin)(nil)
	_ plugin.TableUpsertProvider                 = (*PostgreSQLPlugin)(nil)
	_ plugin.PartitionedTableChangeApplyProvider = (*PostgreSQLPlugin)(nil)
)

var superMapSDXSystemTableNames = []string{
	"smadditionalinfo",
	"smbandregister",
	"smcodedomains",
	"smdatasetlock",
	"smdatasourceinfo",
	"smdomainfield",
	"smdomains",
	"smdynamicindex",
	"smentityrelation",
	"smfieldinfo",
	"smgroupitems",
	"smhistoricalmoments",
	"smimgregister",
	"smpyramidcolumns",
	"smrangedomains",
	"smregister",
	"smreplicas",
	"smsequencemanage",
	"smtileindex",
	"smtoporelation",
	"smtoporules",
	"smuserinfo",
	"smversionconflicts",
	"smversiondtitems",
	"smversions",
}

// init 函数在包被导入时自动注册插件
func init() {
	plugin.Register(&PostgreSQLPlugin{})
}

// Type 返回数据库类型标识
func (p *PostgreSQLPlugin) Type() string {
	if p != nil && p.identity != nil && strings.TrimSpace(p.identity.EngineType) != "" {
		return strings.ToLower(strings.TrimSpace(p.identity.EngineType))
	}
	return "postgresql"
}

// DisplayName 返回显示名称
func (p *PostgreSQLPlugin) DisplayName() string {
	if p != nil && p.identity != nil && strings.TrimSpace(p.identity.DisplayName) != "" {
		return strings.TrimSpace(p.identity.DisplayName)
	}
	return "PostgreSQL"
}

// EngineOrigin 返回引擎分类
func (p *PostgreSQLPlugin) EngineOrigin() string {
	return "general"
}

func (p *PostgreSQLPlugin) ConnectionSpec() plugin.ConnectionSpec {
	spec := plugin.NewConnectionSpec(
		plugin.ConnectionFieldSpec{Key: "host", LabelKey: "storageEngine.host", Input: plugin.ConnectionFieldText, Required: true, Identity: true, Default: "localhost", Placeholder: "localhost"},
		plugin.ConnectionFieldSpec{Key: "port", LabelKey: "storageEngine.port", Input: plugin.ConnectionFieldNumber, Identity: true, Default: 5432, Min: plugin.Int(1), Max: plugin.Int(65535)},
		plugin.ConnectionFieldSpec{Key: "database", LabelKey: "storageEngine.database", Input: plugin.ConnectionFieldText, Required: true, Identity: true, PlaceholderKey: "storageEngine.databasePlaceholder"},
		plugin.ConnectionFieldSpec{Key: "user", LabelKey: "storageEngine.username", Input: plugin.ConnectionFieldText, Required: true, PlaceholderKey: "storageEngine.usernamePlaceholder"},
		plugin.ConnectionFieldSpec{Key: "password", LabelKey: "storageEngine.passwordOptional", Input: plugin.ConnectionFieldPassword, Sensitive: true, PlaceholderKey: "storageEngine.passwordPlaceholder"},
		plugin.ConnectionFieldSpec{Key: "sslmode", LabelKey: "storageEngine.sslMode", Input: plugin.ConnectionFieldSelect, Default: "disable", Options: []plugin.ConnectionFieldOption{
			{Value: "disable", LabelKey: "storageEngine.sslDisable"}, {Value: "require", LabelKey: "storageEngine.sslRequire"},
			{Value: "verify-ca", LabelKey: "storageEngine.sslVerifyCa"}, {Value: "verify-full", LabelKey: "storageEngine.sslVerifyFull"},
		}},
	)
	if p.Type() == "postgresql" {
		return plugin.WithSharedSQLPoolFields(spec)
	}
	return spec
}

// DefaultPort 返回默认端口
func (p *PostgreSQLPlugin) DefaultPort() int {
	if p != nil && p.identity != nil && p.identity.DefaultPort > 0 {
		return p.identity.DefaultPort
	}
	return p.ConnectionSpec().DefaultPortValue()
}

// RequiredFields 返回必填字段列表
func (p *PostgreSQLPlugin) RequiredFields() []string {
	return p.ConnectionSpec().RequiredFields()
}

// SensitiveFields 返回敏感字段列表
func (p *PostgreSQLPlugin) SensitiveFields() []string {
	return p.ConnectionSpec().SensitiveFields()
}

func (p *PostgreSQLPlugin) ConnectionIdentityFields() []string {
	return p.ConnectionSpec().IdentityFields()
}

func (p *PostgreSQLPlugin) Capabilities() plugin.EngineCapabilities {
	relational := p.relationalFactsCapability()
	caps := plugin.NewTabularCapabilities(p.Type(), "schema", plugin.TabularCapabilityOptions{
		Write:                     true,
		BulkWrite:                 true,
		TableReadSession:          true,
		TableResult:               true,
		QueryReadSession:          true,
		TableReadSpatialTransform: true,
		TableSpatialEncoding: &plugin.NativeTableSpatialEncodingCapability{
			GeometryReadEncodings:  []string{"ewkb", "geojson"},
			GeometryWriteEncodings: []string{"ewkb"},
			ReadTransform:          true,
			NativeSpatialFunctions: true,
		},
		BatchWrite:           true,
		TableWriteSession:    true,
		TableWritePrepare:    true,
		BoundedWatermarkRead: true,
		TableUpsert:          true,
		PartitionedTableChangeApplyOperations: []string{
			plugin.TableChangeOperationUpsert,
			plugin.TableChangeOperationDelete,
			plugin.TableChangeOperationSkip,
		},
		Delete:  true,
		Indexes: relational.Indexes, Constraints: relational.Constraints, Partitioning: relational.Partitioning,
		SpatialFacts:       true,
		SupportsExplain:    true,
		SupportsCancel:     true,
		SupportsParameters: true,
		AdditionalParameterTypes: []string{
			"relation",
			"timestamp",
		},
		BusinessWindow:  plugin.UTCBusinessWindowCapability("postgresql_ast"),
		IdentifierQuote: `"`,
		WriterConnector: "postgres_copy",
	})
	caps.InstanceOverview = p.identity == nil
	return caps
}

func (p *PostgreSQLPlugin) EngineCatalogModel() plugin.EngineCatalogModelSpec {
	return plugin.TabularCatalogModel("schema")
}

func (p *PostgreSQLPlugin) StoreSemantics() plugin.StoreSemantics {
	return plugin.StoreSemanticsFromCapabilities(p.Capabilities())
}

func (p *PostgreSQLPlugin) tabularCatalogCallbacks() plugin.TabularCatalogCallbacks {
	callbacks := plugin.TabularCatalogCallbacks{
		NamespaceTerm:         "schema",
		ListNamespaces:        p.listNamespaces,
		ListTables:            p.listTables,
		GetTable:              p.getTable,
		ListColumns:           p.listColumns,
		RowCount:              p.getTableRowCount,
		DescribeSpatial:       p.describeSpatialFacts,
		IsSystemNamespaceFunc: p.isSystemSchema,
	}
	relational := p.relationalFactsCapability()
	if relational.Indexes {
		callbacks.ListIndexes = p.listIndexes
	}
	if relational.Constraints {
		callbacks.ListConstraints = p.listConstraints
	}
	if relational.Partitioning {
		callbacks.DescribePartitioning = p.describePartitioning
	}
	return callbacks
}

func (p *PostgreSQLPlugin) ListChildren(ctx context.Context, connInfo plugin.ConnectionInfo, parent plugin.EngineCatalogPath, opts plugin.ListOptions) ([]plugin.EngineCatalogEntry, error) {
	if err := p.rejectHiddenCatalogPath(parent); err != nil {
		return nil, err
	}
	return plugin.ListTabularCatalogChildren(ctx, p.tabularCatalogCallbacks(), &plugin.Engine{ID: parent.EngineID, EngineType: p.Type(), ConnectionInfo: connInfo}, parent, opts)
}

func (p *PostgreSQLPlugin) ResolvePath(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
	if err := p.rejectHiddenCatalogPath(path); err != nil {
		return nil, err
	}
	return plugin.ResolveTabularCatalogPath(ctx, p.tabularCatalogCallbacks(), &plugin.Engine{ID: path.EngineID, EngineType: p.Type(), ConnectionInfo: connInfo}, path)
}

func (p *PostgreSQLPlugin) DescribeEngineCatalogFacts(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error) {
	if err := p.rejectHiddenCatalogPath(path); err != nil {
		return nil, err
	}
	return plugin.DescribeTabularCatalogFacts(ctx, p.tabularCatalogCallbacks(), &plugin.Engine{ID: path.EngineID, EngineType: p.Type(), ConnectionInfo: connInfo}, path, opts)
}

func (p *PostgreSQLPlugin) QueryLanguages() []string {
	return []string{"sql"}
}

func (p *PostgreSQLPlugin) GenerateSampleQuery(ctx context.Context, connInfo plugin.ConnectionInfo, opts plugin.SampleQueryOptions) (string, string) {
	return plugin.SampleSQLForDialectCatalogPath(p.SQLDialect(), opts.Path, 10), "sql"
}

func (p *PostgreSQLPlugin) PrepareQuery(_ context.Context, connInfo plugin.ConnectionInfo, req plugin.QueryRequest) (plugin.PreparedQuery, error) {
	boundQuery, _, err := plugin.BindSQLRuntimeParameters(p.SQLDialect(), req.Query, req.Options)
	if err != nil {
		return nil, err
	}
	if _, err := pgquery.Parse(boundQuery); err != nil {
		return nil, postgresSyntaxError(plugin.NewQueryError(plugin.QueryErrorCodeSyntaxInvalid, fmt.Errorf("PostgreSQL 查询语法无效: %w", err)), req.Query, boundQuery)
	}
	return plugin.PrepareSQLRuntimeQuery(p, connInfo, req, p.resolvePreparedQueryReadSet, p.resolvePreparedQueryOutputLineage)
}

func (p *PostgreSQLPlugin) SQLDialect() string {
	return commonquery.DialectPostgreSQL
}

func (p *PostgreSQLPlugin) SupportsParameterizedQueries() bool {
	return true
}

func (p *PostgreSQLPlugin) ControlledReadOnlySQLBoundary() plugin.ControlledReadOnlySQLBoundary {
	return plugin.ControlledReadOnlySQLBoundaryDatabaseTransaction
}

func (p *PostgreSQLPlugin) ExecuteSQL(ctx context.Context, connInfo plugin.ConnectionInfo, sql string, opts plugin.QueryOptions) (*plugin.QueryResult, error) {
	result, err := plugin.ExecuteSQLWithConnectionPool(ctx, p, connInfo, sql, opts, SQLResultField)
	return result, postgresNativeQueryError(err, sql, opts)
}

func (p *PostgreSQLPlugin) ReadBatch(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.BatchReadOptions) (*plugin.BatchData, error) {
	return p.readBatch(ctx, connInfo, path, opts)
}

// ValidateConnectionInfo 验证连接信息
func (p *PostgreSQLPlugin) ValidateConnectionInfo(connInfo plugin.ConnectionInfo) error {
	if err := plugin.ValidateSharedSQLPoolSettings(p.Type(), connInfo); err != nil {
		return err
	}
	return plugin.ValidateRequiredFields(connInfo, p.RequiredFields())
}

// BuildDSN 构建连接字符串
func (p *PostgreSQLPlugin) BuildDSN(connInfo plugin.ConnectionInfo) (string, error) {
	if p.identity != nil && p.identity.DefaultSSLMode != "" && plugin.GetString(connInfo, "sslmode") == "" {
		copyInfo := make(plugin.ConnectionInfo, len(connInfo)+1)
		for key, value := range connInfo {
			copyInfo[key] = value
		}
		copyInfo["sslmode"] = p.identity.DefaultSSLMode
		connInfo = copyInfo
	}
	return plugin.BuildPostgreSQLDSNWithParameters(connInfo, p.DefaultPort(), p.identityParameters())
}

func (p *PostgreSQLPlugin) identityParameters() map[string]string {
	if p.identity == nil || len(p.identity.DSNParameters) == 0 {
		return nil
	}
	parameters := make(map[string]string, len(p.identity.DSNParameters))
	for key, value := range p.identity.DSNParameters {
		parameters[key] = value
	}
	return parameters
}

// TestConnection 测试数据库连接
func (p *PostgreSQLPlugin) TestConnection(ctx context.Context, connInfo plugin.ConnectionInfo) error {
	connStr, err := p.BuildDSN(connInfo)
	if err != nil {
		return fmt.Errorf("failed to build connection string: %w", err)
	}
	return plugin.TestSQLConnection(ctx, p.sqlDriverName(), connStr, "SELECT version()")
}

// === ConnectionPoolPlugin 接口实现 ===

// CreateConnectionPool 创建GORM连接池
func (p *PostgreSQLPlugin) CreateConnectionPool(connInfo plugin.ConnectionInfo, poolConfig *plugin.PoolConfig) (*gorm.DB, error) {
	connStr, err := p.BuildDSN(connInfo)
	if err != nil {
		return nil, fmt.Errorf("failed to build connection string: %w", err)
	}

	if p.identity == nil {
		db, err := p.openQueryDB(connInfo)
		if err != nil {
			return nil, err
		}
		pool, err := plugin.OpenGORMPool(postgres.New(postgres.Config{Conn: db}), poolConfig)
		if err != nil {
			_ = db.Close()
		}
		return pool, err
	}
	config := postgres.Config{DSN: connStr}
	if p.identity != nil {
		config.DriverName = p.identity.DriverName
	}
	return plugin.OpenGORMPool(postgres.New(config), poolConfig)
}

// GetDialect 获取数据库方言
func (p *PostgreSQLPlugin) GORMDialect() string {
	return "postgres"
}

// === EngineCatalogProvider / EngineCatalogFactsProvider 回调实现 ===

// listNamespaces 列出所有 Schema。
func (p *PostgreSQLPlugin) listNamespaces(ctx context.Context, db *gorm.DB, root plugin.EngineCatalogPath) ([]plugin.EngineCatalogEntry, error) {
	var rows []postgresNamespaceRow

	query, args := p.listNamespacesQuery()
	err := db.WithContext(ctx).Raw(query, args...).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list namespaces: %w", err)
	}

	namespaces := make([]plugin.EngineCatalogEntry, 0, len(rows))
	for _, row := range rows {
		namespaces = append(namespaces, plugin.TabularNamespaceCatalogEntry(root, "schema", row.Name, row.LeafCount))
	}
	return namespaces, nil
}

func (p *PostgreSQLPlugin) listNamespacesQuery() (string, []interface{}) {
	systemTables := p.additionalSystemTableNames()
	tablePlaceholders := make([]string, len(systemTables))
	args := make([]interface{}, 0, len(systemTables)+len(p.systemSchemaNames()))
	for index, table := range systemTables {
		tablePlaceholders[index] = "?"
		args = append(args, table)
	}
	tableFilter := ""
	if p.identity == nil {
		tableFilter = `AND (lower(table_name) NOT IN (` + superMapSDXSystemTableSQLList() + `)
			OR table_schema NOT IN (SELECT schema_name FROM (` + superMapSDXSchemasSQL() + `) workspaces))`
	} else if len(tablePlaceholders) > 0 {
		tableFilter = "AND lower(table_name) NOT IN (" + strings.Join(tablePlaceholders, ", ") + ")"
	}

	systemSchemas := p.systemSchemaNames()
	placeholders := make([]string, len(systemSchemas))
	for index, schema := range systemSchemas {
		placeholders[index] = "?"
		args = append(args, schema)
	}

	query := `
		SELECT
			schema_name as name,
			(SELECT COUNT(*)
			 FROM information_schema.tables
			 WHERE table_schema = s.schema_name
			   AND table_type = 'BASE TABLE'
			   ` + tableFilter + `) as leaf_count
		FROM (SELECT nspname AS schema_name FROM pg_catalog.pg_namespace) s
		WHERE lower(schema_name) NOT IN (` + strings.Join(placeholders, ", ") + `)
		  AND has_schema_privilege(s.schema_name, 'USAGE')
		ORDER BY schema_name
	`
	return query, args
}

type postgresNamespaceRow struct {
	Name      string
	LeafCount int
}

const postgresListTablesQuery = `
		SELECT
			t.table_name as name,
			t.table_type,
			COALESCE(c.relkind::text, '') as relkind,
			c.relhassubclass,
			CASE
				WHEN t.table_type = 'VIEW' THEN 'view'
				WHEN t.table_type = 'BASE TABLE' THEN 'table'
				ELSE lower(replace(t.table_type, ' ', '_'))
			END AS kind,
			COALESCE(pg_total_relation_size(quote_ident(t.table_schema)||'.'||quote_ident(t.table_name)), 0) as size_bytes,
			CASE WHEN c.reltuples >= 0 THEN c.reltuples::bigint END as row_count,
			GREATEST(
				s.last_autoanalyze,
				s.last_autovacuum,
				s.last_analyze,
				s.last_vacuum
			) as updated_at
		FROM information_schema.tables t
		LEFT JOIN pg_catalog.pg_stat_user_tables s
			ON t.table_schema = s.schemaname AND t.table_name = s.relname
		LEFT JOIN pg_catalog.pg_namespace n
			ON n.nspname = t.table_schema
		LEFT JOIN pg_catalog.pg_class c
			ON c.relnamespace = n.oid AND c.relname = t.table_name
		WHERE t.table_schema = $1
		  AND t.table_type IN ('BASE TABLE', 'VIEW')
		  AND has_schema_privilege(t.table_schema, 'USAGE')
	`

// ListTables 列出指定Schema下的所有表
func (p *PostgreSQLPlugin) listTables(ctx context.Context, db *gorm.DB, schema string) ([]datatype.TableInfo, error) {
	return p.queryTables(ctx, db, schema, nil)
}

func (p *PostgreSQLPlugin) getTable(ctx context.Context, db *gorm.DB, schema, table string) (*datatype.TableInfo, error) {
	tables, err := p.queryTables(ctx, db, schema, &table)
	if err != nil || len(tables) == 0 {
		return nil, err
	}
	return &tables[0], nil
}

func isSuperMapSDXTableName(table string) bool {
	for _, name := range superMapSDXSystemTableNames {
		if strings.EqualFold(strings.TrimSpace(table), name) {
			return true
		}
	}
	return false
}

func (p *PostgreSQLPlugin) queryTables(ctx context.Context, db *gorm.DB, schema string, target *string) ([]datatype.TableInfo, error) {
	var rows []postgresTableRow

	var superMapSDXDetected bool
	if p.identity == nil && (target == nil || isSuperMapSDXTableName(*target)) {
		var err error
		superMapSDXDetected, err = p.hasSuperMapSDXSystemTables(ctx, db, schema)
		if err != nil {
			return nil, err
		}
	}
	query := postgresListTablesQuery
	args := []interface{}{schema}
	if target != nil {
		query += " AND t.table_name = $2"
		args = append(args, *target)
	}
	query += " ORDER BY t.table_name"
	err := db.WithContext(ctx).Raw(query, args...).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list tables: %w", err)
	}

	tables := make([]datatype.TableInfo, 0, len(rows))
	for _, row := range rows {
		tables = append(tables, datatype.TableInfo{
			Name:              row.Name,
			Kind:              row.Kind,
			EstimatedRowCount: row.RowCount,
			SizeBytes:         row.SizeBytes,
			UpdatedAt:         row.UpdatedAt,
			Native:            postgresTableNative(row.TableType, row.Relkind, row.Relhassubclass),
		})
	}

	return p.filterSystemTables(tables, superMapSDXDetected), nil
}

type postgresTableRow struct {
	Name           string
	TableType      string
	Relkind        string
	Relhassubclass bool
	Kind           string
	RowCount       *int64
	SizeBytes      *int64
	UpdatedAt      *time.Time
}

var postgresTableNativeKeys = datatype.NewNativeAllowedKeys("table_type", "relkind", "relhassubclass")

func postgresTableNative(tableType, relkind string, hasSubclass bool) map[string]interface{} {
	native := map[string]interface{}{}
	if tableType = strings.TrimSpace(tableType); tableType != "" {
		native["table_type"] = tableType
	}
	if relkind = strings.TrimSpace(relkind); relkind != "" {
		native["relkind"] = relkind
		native["relhassubclass"] = hasSubclass
	}
	return datatype.FilterTableNative(native, postgresTableNativeKeys)
}

// ListColumns 列出指定表的所有列
func (p *PostgreSQLPlugin) listColumns(ctx context.Context, db *gorm.DB, schema, table string) ([]datatype.FieldInfo, error) {
	var columns []postgresColumnInfo

	query := `
		SELECT
			c.column_name as name,
			c.data_type as data_type,
			c.udt_name as udt_name,
			format_type(a.atttypid, a.atttypmod) as native_type,
			c.numeric_precision as numeric_precision,
			c.numeric_scale as numeric_scale,
			CASE WHEN c.is_nullable = 'YES' THEN true ELSE false END as nullable,
			EXISTS (
				SELECT 1 FROM pg_catalog.pg_constraint pk
				WHERE pk.conrelid = cls.oid AND pk.contype = 'p'
				  AND a.attnum = ANY(pk.conkey)
			) as primary_key,
			COALESCE(col_description(cls.oid, a.attnum), '') as comment
		FROM information_schema.columns c
		JOIN pg_catalog.pg_namespace n
			ON n.nspname = c.table_schema
		JOIN pg_catalog.pg_class cls
			ON cls.relnamespace = n.oid
			AND cls.relname = c.table_name
		JOIN pg_catalog.pg_attribute a
			ON a.attrelid = cls.oid
			AND a.attname = c.column_name
			AND a.attnum > 0
			AND NOT a.attisdropped
		WHERE c.table_schema = $1
		  AND c.table_name = $2
		ORDER BY c.ordinal_position
	`

	err := db.WithContext(ctx).Raw(query, schema, table).Scan(&columns).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list columns: %w", err)
	}

	fields := make([]datatype.FieldInfo, 0, len(columns))
	for _, column := range columns {
		fields = append(fields, postgresFieldInfoFromColumn(column))
	}
	return plugin.NormalizeFieldInfos(fields), nil
}

// GetTableRowCount 获取表的行数
func (p *PostgreSQLPlugin) getTableRowCount(ctx context.Context, db *gorm.DB, schema, table string) (int64, error) {
	var count int64
	query := commonquery.ForDialect(p.SQLDialect()).CountTableSQL(schema, table, "")
	err := db.WithContext(ctx).Raw(query).Scan(&count).Error
	if err != nil {
		return 0, fmt.Errorf("failed to get row count: %w", err)
	}

	return count, nil
}

// isSystemSchema 判断是否为系统 Schema
func (p *PostgreSQLPlugin) isSystemSchema(schemaName string) bool {
	normalized := strings.ToLower(strings.TrimSpace(schemaName))
	for _, systemSchema := range p.systemSchemaNames() {
		if normalized == systemSchema {
			return true
		}
	}

	return strings.HasPrefix(normalized, "pg_toast_") || strings.HasPrefix(normalized, "pg_temp_")
}

func (p *PostgreSQLPlugin) systemSchemaNames() []string {
	names := map[string]struct{}{
		"information_schema": {},
		"pg_catalog":         {},
		"pg_toast":           {},
	}
	if p != nil && p.identity != nil {
		for _, schema := range p.identity.AdditionalSystemSchemas {
			if normalized := strings.ToLower(strings.TrimSpace(schema)); normalized != "" {
				names[normalized] = struct{}{}
			}
		}
	}

	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	sort.Strings(result)
	return result
}

func (p *PostgreSQLPlugin) additionalSystemTableNames() []string {
	names := map[string]struct{}{}
	if p != nil && p.identity != nil {
		for _, table := range p.identity.AdditionalSystemTables {
			if normalized := strings.ToLower(strings.TrimSpace(table)); normalized != "" {
				names[normalized] = struct{}{}
			}
		}
	}

	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	sort.Strings(result)
	return result
}

func (p *PostgreSQLPlugin) catalogSystemTableNames(superMapSDXDetected bool) []string {
	names := map[string]struct{}{}
	for _, name := range p.additionalSystemTableNames() {
		names[name] = struct{}{}
	}
	if superMapSDXDetected {
		for _, name := range superMapSDXSystemTableNames {
			names[name] = struct{}{}
		}
	}

	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	sort.Strings(result)
	return result
}

func (p *PostgreSQLPlugin) isAdditionalSystemTableName(tableName string) bool {
	normalized := strings.ToLower(strings.TrimSpace(tableName))
	for _, name := range p.additionalSystemTableNames() {
		if normalized == name {
			return true
		}
	}
	return false
}

func (p *PostgreSQLPlugin) rejectHiddenCatalogPath(path plugin.EngineCatalogPath) error {
	segments := plugin.EngineCatalogPathWithoutRoot(path).Segments
	if len(segments) == 0 {
		return nil
	}
	if p.isSystemSchema(segments[0].Name) {
		return plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorNotFound, fmt.Errorf("catalog namespace %q is hidden", segments[0].Name))
	}
	if len(segments) > 1 && p.isAdditionalSystemTableName(segments[len(segments)-1].Name) {
		return plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorNotFound, fmt.Errorf("catalog table %q is hidden", segments[len(segments)-1].Name))
	}
	return nil
}

// Keep the workspace evidence scoped to one schema even when the reader
// has SELECT on only some of its tables. Business leaves still come from
// information_schema.tables under the source account's privileges.
func superMapSDXSchemasSQL() string {
	return `SELECT n.nspname AS schema_name, COUNT(DISTINCT lower(c.relname)) AS system_count
		FROM pg_catalog.pg_class c
		JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p')
		  AND n.nspname NOT IN ('pg_catalog', 'information_schema', 'pg_toast')
		  AND has_schema_privilege(n.oid, 'USAGE')
		  AND lower(c.relname) IN (` + superMapSDXSystemTableSQLList() + `)
		GROUP BY n.nspname
		HAVING COUNT(DISTINCT lower(c.relname)) >= ` + fmt.Sprint(superMapSDXSystemTableThreshold)
}

func (p *PostgreSQLPlugin) hasSuperMapSDXSystemTables(ctx context.Context, db *gorm.DB, schema string) (bool, error) {
	var detected bool
	err := db.WithContext(ctx).Raw(`SELECT EXISTS (SELECT 1 FROM (`+superMapSDXSchemasSQL()+`) workspaces
		WHERE schema_name = ?)`, schema).Scan(&detected).Error
	if err != nil {
		return false, fmt.Errorf("failed to detect SuperMap spatial workspace system tables: %w", err)
	}
	return detected, nil
}

func (p *PostgreSQLPlugin) filterSystemTables(tables []datatype.TableInfo, superMapSDXDetected bool) []datatype.TableInfo {
	systemTableNames := p.catalogSystemTableNames(superMapSDXDetected)
	if len(systemTableNames) == 0 {
		return tables
	}
	systemTableNameSet := make(map[string]struct{}, len(systemTableNames))
	for _, name := range systemTableNames {
		systemTableNameSet[name] = struct{}{}
	}

	filtered := make([]datatype.TableInfo, 0, len(tables))
	for _, table := range tables {
		if _, hidden := systemTableNameSet[strings.ToLower(strings.TrimSpace(table.Name))]; hidden {
			continue
		}
		filtered = append(filtered, table)
	}
	return filtered
}

func superMapSDXSystemTableSQLList() string {
	quoted := make([]string, 0, len(superMapSDXSystemTableNames))
	for _, name := range superMapSDXSystemTableNames {
		quoted = append(quoted, "'"+name+"'")
	}
	return strings.Join(quoted, ",")
}
