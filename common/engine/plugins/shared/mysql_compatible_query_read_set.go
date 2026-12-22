package shared

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"

	"github.com/addp/common/engine/plugin"
	commonquery "github.com/addp/common/query"
	"github.com/dolthub/vitess/go/vt/sqlparser"
)

// MySQLCompatibleQueryProvenance provides fail-closed query source and output
// lineage resolution for engines that share MySQL SELECT and information_schema
// semantics. Engine identity remains owned by the calling plugin.
type MySQLCompatibleQueryProvenance struct {
	EngineName        string
	DefaultPort       int
	CatalogModel      plugin.EngineCatalogModelSpec
	BuildDSN          func(plugin.ConnectionInfo) (string, error)
	IsSystemNamespace func(string) bool
	DescribeFacts     func(context.Context, plugin.ConnectionInfo, plugin.EngineCatalogPath, plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error)
	// Native table engine admitted by the owner (for example InnoDB or StarRocks).
	TableEngine string
	// Retain the bound metadata statement until all reads on this connection finish.
	KeepCatalogStatement bool
	// Extra native value operations and the server products/versions that own them.
	NativeValueFunctions map[string]func(version, product string) bool
}

type mysqlCompatibleRelationReference struct {
	Database string
	Name     string
}

type mysqlCompatibleResolvedRelation struct {
	Database  string
	Name      string
	TableType string
	Engine    string
}

type mysqlCompatibleReadCatalog interface {
	ResolveRelation(context.Context, mysqlCompatibleRelationReference) (mysqlCompatibleResolvedRelation, error)
}

type mysqlCompatibleQueryConnection interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type mysqlCompatibleDatabaseReadCatalog struct {
	db     mysqlCompatibleQueryConnection
	lookup *sql.Stmt
}

// ResolveReadSet resolves every base table read by a supported SELECT.
func (p MySQLCompatibleQueryProvenance) ResolveReadSet(
	ctx context.Context,
	connInfo plugin.ConnectionInfo,
	req plugin.QueryRequest,
) (*plugin.QueryReadSet, error) {
	if !req.Options.ReadOnly || req.EngineID == 0 || !strings.EqualFold(strings.TrimSpace(req.Language), "sql") {
		return nil, p.readSetError("query must be a read-only SQL query with an engine")
	}
	defaultDatabase := strings.TrimSpace(plugin.ParseDriverConnInfo(connInfo, p.DefaultPort, "").Database)
	if defaultDatabase == "" {
		return nil, p.readSetError("current database is required")
	}
	references, nativeFunctions, err := p.inspectReadReferences(req.Query)
	if err != nil {
		return nil, err
	}
	if p.BuildDSN == nil {
		return nil, p.readSetError("DSN builder is required")
	}
	dsn, err := p.BuildDSN(connInfo)
	if err != nil {
		return nil, fmt.Errorf("%w: build %s catalog connection: %v", plugin.ErrQueryReadSetUnresolved, p.engineName(), err)
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("%w: open %s catalog connection: %v", plugin.ErrQueryReadSetUnresolved, p.engineName(), err)
	}
	defer db.Close() //nolint:errcheck

	if err := p.checkNativeValueFunctions(ctx, db, nativeFunctions); err != nil {
		return nil, err
	}
	catalog := &mysqlCompatibleDatabaseReadCatalog{db: db}
	if p.KeepCatalogStatement && len(references) > 1 {
		catalog.lookup, err = db.PrepareContext(ctx, relationLookupSQL)
		if err != nil {
			return nil, fmt.Errorf("%w: prepare catalog lookup: %w", plugin.ErrQueryReadSetUnresolved, err)
		}
		defer catalog.lookup.Close()
	}
	return p.resolveReadSet(ctx, req, defaultDatabase, references, catalog)
}

// ResolveSessionReadSet resolves a prepared query against its actual
// execution session. The provider is responsible for the table identity
// boundary and the authorization check before opening the cursor.
func (p MySQLCompatibleQueryProvenance) ResolveSessionReadSet(ctx context.Context, conn mysqlCompatibleQueryConnection, req plugin.QueryRequest) (*plugin.QueryReadSet, error) {
	return p.resolveSessionReadSet(ctx, &mysqlCompatibleDatabaseReadCatalog{db: conn}, req)
}

func (p MySQLCompatibleQueryProvenance) resolveSessionReadSet(ctx context.Context, catalog *mysqlCompatibleDatabaseReadCatalog, req plugin.QueryRequest) (*plugin.QueryReadSet, error) {
	conn := catalog.db
	if strings.Contains(req.Query, "/*+") {
		return nil, p.readSetError("statement-level optimizer hints are not supported in a bound read")
	}
	var database sql.NullString
	var mode string
	if err := conn.QueryRowContext(ctx, "SELECT DATABASE(), @@SESSION.sql_mode").Scan(&database, &mode); err != nil {
		return nil, fmt.Errorf("%w: read MySQL execution session: %w", plugin.ErrQueryReadSetUnresolved, err)
	}
	for _, option := range strings.Split(mode, ",") {
		switch option {
		case "ANSI_QUOTES", "NO_BACKSLASH_ESCAPES", "IGNORE_SPACE":
			return nil, p.readSetError("session SQL mode is not supported in a bound read")
		}
	}
	references, nativeFunctions, err := p.inspectReadReferences(req.Query)
	if err != nil {
		return nil, err
	}
	if err := p.checkNativeValueFunctions(ctx, conn, nativeFunctions); err != nil {
		return nil, err
	}
	return p.resolveReadSet(ctx, req, database.String, references, catalog)
}

// CheckTransactionTables compares the actual base tables to the prepared read set
// on the execution transaction. Each provider owns its native DDL boundary.
func (p MySQLCompatibleQueryProvenance) CheckTransactionTables(ctx context.Context, tx *sql.Tx, request plugin.QueryRequest, expected *plugin.QueryReadSet) (*plugin.QueryReadSet, error) {
	actual, err := p.ResolveSessionReadSet(ctx, tx, request)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(expected.Paths, actual.Paths) || len(actual.Paths) > 200 {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	dialect := commonquery.ForDialect(commonquery.DialectMySQL)
	for _, path := range actual.Paths {
		database, table := path.Segments[1].Name, path.Segments[2].Name
		qualified := dialect.QualifiedTable(database, table)
		rows, err := tx.QueryContext(ctx, "SELECT 1 FROM "+qualified+" LIMIT 0")
		if err != nil {
			return nil, fmt.Errorf("%w: bind %s table: %w", plugin.ErrQueryReadSetUnresolved, p.EngineName, err)
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
		var name, definition string
		if err := tx.QueryRowContext(ctx, "SHOW CREATE TABLE "+qualified).Scan(&name, &definition); err != nil {
			return nil, fmt.Errorf("%w: verify %s table: %w", plugin.ErrQueryReadSetUnresolved, p.EngineName, err)
		}
		if name != table || !strings.HasPrefix(definition, "CREATE TABLE ") {
			return nil, plugin.ErrQueryReadSetUnresolved
		}
	}
	return actual, nil
}

func (p MySQLCompatibleQueryProvenance) inspectReadReferences(query string) ([]mysqlCompatibleRelationReference, []string, error) {
	query = strings.TrimSpace(query)
	if strings.Contains(query, "/*!") {
		return nil, nil, p.readSetError("executable comments are not supported")
	}
	var nativeFunctions []string
	statement, err := parseMySQLReadQuery(query, func(name string) bool {
		if p.NativeValueFunctions[name] == nil {
			return false
		}
		nativeFunctions = append(nativeFunctions, name)
		return true
	})
	if err != nil {
		return nil, nil, p.readSetError("query must contain exactly one supported SELECT")
	}
	if _, ok := statement.(sqlparser.SelectStatement); !ok {
		return nil, nil, p.readSetError("query must contain exactly one SELECT")
	}

	references := make([]mysqlCompatibleRelationReference, 0)
	err = sqlparser.Walk(func(node sqlparser.SQLNode) (bool, error) {
		switch typed := node.(type) {
		case *sqlparser.Select:
			if strings.TrimSpace(typed.Lock) != "" {
				return false, p.readSetError("row locking is not a read-only query source")
			}
		case *sqlparser.AliasedTableExpr:
			relation, ok := typed.Expr.(sqlparser.TableName)
			if !ok {
				return true, nil
			}
			if !relation.SchemaQualifier.IsEmpty() {
				return false, p.readSetError("external or three-part catalog references are unsupported")
			}
			name, database := relation.Name.String(), relation.DbQualifier.String()
			if name == "" || name != strings.TrimSpace(name) || database != strings.TrimSpace(database) {
				return false, p.readSetError("relation name is unresolved")
			}
			references = append(references, mysqlCompatibleRelationReference{
				Database: database,
				Name:     name,
			})
		}
		return true, nil
	}, statement)
	if err != nil {
		return nil, nil, err
	}
	return references, nativeFunctions, nil
}

func (p MySQLCompatibleQueryProvenance) checkNativeValueFunctions(ctx context.Context, db mysqlCompatibleQueryConnection, names []string) error {
	if len(names) == 0 {
		return nil
	}
	var version, product string
	if err := db.QueryRowContext(ctx, "SELECT @@version, @@version_comment").Scan(&version, &product); err != nil {
		return fmt.Errorf("%w: identify native functions: %w", plugin.ErrQueryReadSetUnresolved, err)
	}
	for _, name := range names {
		if !p.NativeValueFunctions[name](version, product) {
			return p.readSetError("function " + name + " has no verified native implementation on this server")
		}
	}
	return nil
}

func (p MySQLCompatibleQueryProvenance) resolveReadSet(
	ctx context.Context,
	req plugin.QueryRequest,
	defaultDatabase string,
	references []mysqlCompatibleRelationReference,
	catalog mysqlCompatibleReadCatalog,
) (*plugin.QueryReadSet, error) {
	defaultDatabase = strings.TrimSpace(defaultDatabase)
	if !req.Options.ReadOnly || req.EngineID == 0 || defaultDatabase == "" || catalog == nil || p.IsSystemNamespace == nil || strings.TrimSpace(p.TableEngine) == "" {
		return nil, p.readSetError("query context is incomplete")
	}
	paths := make([]plugin.EngineCatalogPath, 0, len(references))
	for _, reference := range references {
		if reference.Database == "" {
			reference.Database = defaultDatabase
		}
		if reference.Name == "" || p.IsSystemNamespace(reference.Database) {
			return nil, p.readSetError("relation is not a business base table")
		}
		resolved, err := catalog.ResolveRelation(ctx, reference)
		if err != nil {
			return nil, fmt.Errorf("%w: resolve %s relation: %v", plugin.ErrQueryReadSetUnresolved, p.engineName(), err)
		}
		if strings.TrimSpace(resolved.Database) == "" || strings.TrimSpace(resolved.Name) == "" ||
			!strings.EqualFold(strings.TrimSpace(resolved.TableType), "BASE TABLE") ||
			!strings.EqualFold(strings.TrimSpace(resolved.Engine), p.TableEngine) || p.IsSystemNamespace(resolved.Database) {
			return nil, p.readSetError("relation is not a business base table")
		}
		paths = append(paths, plugin.EngineCatalogBranchLeafPath(
			p.CatalogModel, req.EngineID,
			plugin.EngineCatalogTermDatabase, resolved.Database,
			plugin.EngineCatalogTermTable, plugin.EngineCatalogKindTable, resolved.Name,
		))
	}
	readSet, err := plugin.NewQueryReadSet(paths...)
	if err != nil {
		return nil, err
	}
	if err := plugin.ValidateQueryReadSet(req, readSet); err != nil {
		return nil, err
	}
	return readSet, nil
}

const relationLookupSQL = `
		SELECT table_schema, table_name, table_type, COALESCE(engine, '')
		FROM information_schema.tables
		WHERE table_schema = ? AND table_name = ?
		  AND table_type IN ('BASE TABLE', 'VIEW')
	`

func (c *mysqlCompatibleDatabaseReadCatalog) ResolveRelation(ctx context.Context, reference mysqlCompatibleRelationReference) (mysqlCompatibleResolvedRelation, error) {
	if c == nil || c.db == nil {
		return mysqlCompatibleResolvedRelation{}, fmt.Errorf("catalog connection is required")
	}
	var rows *sql.Rows
	var err error
	if c.lookup != nil {
		rows, err = c.lookup.QueryContext(ctx, reference.Database, reference.Name)
	} else {
		rows, err = c.db.QueryContext(ctx, relationLookupSQL, reference.Database, reference.Name)
	}
	if err != nil {
		return mysqlCompatibleResolvedRelation{}, err
	}
	defer rows.Close()

	var matches []mysqlCompatibleResolvedRelation
	for rows.Next() {
		var relation mysqlCompatibleResolvedRelation
		if err := rows.Scan(&relation.Database, &relation.Name, &relation.TableType, &relation.Engine); err != nil {
			return mysqlCompatibleResolvedRelation{}, err
		}
		matches = append(matches, relation)
	}
	if err := rows.Err(); err != nil {
		return mysqlCompatibleResolvedRelation{}, err
	}
	if len(matches) != 1 {
		return mysqlCompatibleResolvedRelation{}, fmt.Errorf("relation resolution returned %d matches", len(matches))
	}
	return matches[0], nil
}

func (p MySQLCompatibleQueryProvenance) engineName() string {
	if name := strings.TrimSpace(p.EngineName); name != "" {
		return name
	}
	return "MySQL-compatible engine"
}

func (p MySQLCompatibleQueryProvenance) readSetError(reason string) error {
	return fmt.Errorf("%w: %s %s", plugin.ErrQueryReadSetUnresolved, p.engineName(), reason)
}
