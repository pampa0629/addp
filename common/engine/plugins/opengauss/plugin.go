package opengauss

import (
	"context"
	"fmt"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/postgresql"
	commonquery "github.com/addp/common/query"
	"github.com/addp/common/resume"
	"gorm.io/gorm"
)

// Plugin exposes openGauss as an independent ADDP engine type. PostgreSQL
// protocol behavior is reused only for the explicitly forwarded and certified
// providers below; PostgreSQL-only spatial and change-apply providers remain
// outside the openGauss capability surface.
type Plugin struct{}

var openGaussSystemSchemas = []string{
	"blockchain",
	"coverage",
	"cstore",
	"db4ai",
	"dbe_perf",
	"dbe_pldebugger",
	"dbe_pldeveloper",
	"dbe_sql_util",
	"pkg_service",
	"snapshot",
	"sqladvisor",
}

var (
	_ plugin.BatchReadableProvider                = (*Plugin)(nil)
	_ plugin.BoundedWatermarkReadProvider         = (*Plugin)(nil)
	_ plugin.ConnectionPoolPlugin                 = (*Plugin)(nil)
	_ plugin.ControlledReadOnlySQLProvider        = (*Plugin)(nil)
	_ plugin.EngineCatalogFactsProvider           = (*Plugin)(nil)
	_ plugin.EngineCatalogModelProvider           = (*Plugin)(nil)
	_ plugin.EngineCatalogProvider                = (*Plugin)(nil)
	_ plugin.ParameterizedSQLQueryRuntimeProvider = (*Plugin)(nil)
	_ plugin.QueryReadSessionProvider             = (*Plugin)(nil)
	_ plugin.GuardedQueryReadSessionProvider      = (*Plugin)(nil)
	_ plugin.ResourceDeleteProvider               = (*Plugin)(nil)
	_ plugin.TableReadSessionProvider             = (*Plugin)(nil)
	_ plugin.TableUpsertProvider                  = (*Plugin)(nil)
	_ plugin.TableWritePreparer                   = (*Plugin)(nil)
	_ plugin.TableWriteDefinitionChecker          = (*Plugin)(nil)
	_ plugin.TableWriteSessionProvider            = (*Plugin)(nil)
)

func init() {
	plugin.Register(&Plugin{})
}

func (p *Plugin) Type() string         { return "opengauss" }
func (p *Plugin) DisplayName() string  { return "openGauss" }
func (p *Plugin) EngineOrigin() string { return "general" }

func (p *Plugin) protocol() *postgresql.PostgreSQLPlugin {
	return postgresql.NewProtocolCompatiblePlugin(p.protocolIdentity())
}

const rowSecurityExpression = `EXISTS(SELECT 1 FROM pg_catalog.unnest(c.reloptions) AS catalog_option(value)
 WHERE CASE WHEN pg_catalog.split_part(catalog_option.value,'=',1)='enable_rowsecurity' THEN pg_catalog.split_part(catalog_option.value,'=',2)::boolean ELSE false END)`
const generatedColumnExpression = `EXISTS(SELECT 1 FROM pg_catalog.pg_attrdef d
 WHERE d.adrelid=a.attrelid AND d.adnum=a.attnum AND d.adgencol='s')`

const guardedTableCatalogSQL = `SELECT c.relkind='r' AND c.relpersistence IN ('p','u')
 AND c.parttype='n' AND NOT c.relhasrules
 AND NOT (` + rowSecurityExpression + `)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_rlspolicy policy WHERE policy.polrelid=c.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.unnest(c.reloptions) option(value)
   WHERE pg_catalog.split_part(option.value,'=',1)='orientation' AND pg_catalog.split_part(option.value,'=',2)<>'row')
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_inherits i WHERE i.inhrelid=c.oid OR i.inhparent=c.oid)
 AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_attribute a
   WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped AND (` + generatedColumnExpression + `))
 AND NOT $3::boolean
 FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
 WHERE n.nspname=$1 AND c.relname=$2`

func (p *Plugin) protocolIdentity() postgresql.ProtocolIdentity {
	return postgresql.ProtocolIdentity{
		EngineType:                       p.Type(),
		DisplayName:                      p.DisplayName(),
		AdditionalSystemSchemas:          append([]string(nil), openGaussSystemSchemas...),
		TableResultRowSecurityExpression: rowSecurityExpression,
		TableResultGeneratedExpression:   generatedColumnExpression,
		TableReadCatalogCheckSQL:         guardedTableCatalogSQL,
	}
}

func (p *Plugin) ConnectionSpec() plugin.ConnectionSpec {
	return plugin.NewConnectionSpec(
		plugin.ConnectionFieldSpec{Key: "host", LabelKey: "storageEngine.host", Input: plugin.ConnectionFieldText, Required: true, Identity: true, Default: "localhost", Placeholder: "localhost"},
		plugin.ConnectionFieldSpec{Key: "port", LabelKey: "storageEngine.port", Input: plugin.ConnectionFieldNumber, Identity: true, Default: 5432, Min: plugin.Int(1), Max: plugin.Int(65535)},
		plugin.ConnectionFieldSpec{Key: "database", LabelKey: "storageEngine.database", Input: plugin.ConnectionFieldText, Required: true, Identity: true, Default: "business", PlaceholderKey: "storageEngine.databasePlaceholder"},
		plugin.ConnectionFieldSpec{Key: "user", LabelKey: "storageEngine.username", Input: plugin.ConnectionFieldText, Required: true, Default: "gaussdb", Placeholder: "gaussdb"},
		plugin.ConnectionFieldSpec{Key: "password", LabelKey: "storageEngine.password", Input: plugin.ConnectionFieldPassword, Required: true, Sensitive: true},
		plugin.ConnectionFieldSpec{Key: "sslmode", LabelKey: "storageEngine.sslMode", Input: plugin.ConnectionFieldSelect, Default: "disable", Options: []plugin.ConnectionFieldOption{
			{Value: "disable", LabelKey: "storageEngine.sslDisable"}, {Value: "require", LabelKey: "storageEngine.sslRequire"},
			{Value: "verify-ca", LabelKey: "storageEngine.sslVerifyCa"}, {Value: "verify-full", LabelKey: "storageEngine.sslVerifyFull"},
		}},
	)
}

func (p *Plugin) DefaultPort() int                   { return p.ConnectionSpec().DefaultPortValue() }
func (p *Plugin) RequiredFields() []string           { return p.ConnectionSpec().RequiredFields() }
func (p *Plugin) SensitiveFields() []string          { return p.ConnectionSpec().SensitiveFields() }
func (p *Plugin) ConnectionIdentityFields() []string { return p.ConnectionSpec().IdentityFields() }

func (p *Plugin) Capabilities() plugin.EngineCapabilities {
	return plugin.NewTabularCapabilities(p.Type(), plugin.EngineCatalogTermSchema, plugin.TabularCapabilityOptions{
		Constraints:          true,
		TableReadSession:     true,
		TableResult:          true,
		QueryReadSession:     true,
		TableWriteSession:    true,
		TableWritePrepare:    true,
		BoundedWatermarkRead: true,
		TableUpsert:          true,
		Delete:               true,
		SupportsExplain:      true,
		SupportsCancel:       true,
		SupportsParameters:   true,
		AdditionalParameterTypes: []string{
			"relation",
			"timestamp",
		},
		BusinessWindow:  plugin.UTCBusinessWindowCapability("postgresql_ast"),
		IdentifierQuote: `"`,
		WriterConnector: "postgres_copy",
	})
}

func (p *Plugin) EngineCatalogModel() plugin.EngineCatalogModelSpec {
	return plugin.TabularCatalogModel(plugin.EngineCatalogTermSchema)
}

func (p *Plugin) StoreSemantics() plugin.StoreSemantics {
	return plugin.StoreSemanticsFromCapabilities(p.Capabilities())
}

func (p *Plugin) ListChildren(ctx context.Context, connInfo plugin.ConnectionInfo, parent plugin.EngineCatalogPath, opts plugin.ListOptions) ([]plugin.EngineCatalogEntry, error) {
	return p.protocol().ListChildren(ctx, connInfo, parent, opts)
}

func (p *Plugin) ResolvePath(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
	return p.protocol().ResolvePath(ctx, connInfo, path)
}

func (p *Plugin) DescribeEngineCatalogFacts(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error) {
	return p.protocol().DescribeEngineCatalogFacts(ctx, connInfo, path, opts)
}

func (p *Plugin) QueryLanguages() []string { return []string{"sql"} }

func (p *Plugin) GenerateSampleQuery(ctx context.Context, connInfo plugin.ConnectionInfo, opts plugin.SampleQueryOptions) (string, string) {
	return p.protocol().GenerateSampleQuery(ctx, connInfo, opts)
}

func (p *Plugin) PrepareQuery(ctx context.Context, connInfo plugin.ConnectionInfo, req plugin.QueryRequest) (plugin.PreparedQuery, error) {
	return p.protocol().PrepareQuery(ctx, connInfo, req)
}

func (p *Plugin) OpenQueryReadSession(ctx context.Context, prepared plugin.PreparedQuery) (plugin.QueryReadSession, error) {
	return p.protocol().OpenQueryReadSession(ctx, prepared)
}

func (p *Plugin) OpenGuardedQueryReadSession(ctx context.Context, prepared plugin.PreparedQuery, authorize plugin.QueryReadAuthorizer) (plugin.GuardedQueryReadSession, error) {
	return p.protocol().OpenGuardedQueryReadSession(ctx, prepared, authorize)
}

func (p *Plugin) SQLDialect() string                 { return commonquery.DialectPostgreSQL }
func (p *Plugin) SupportsParameterizedQueries() bool { return true }
func (p *Plugin) ControlledReadOnlySQLBoundary() plugin.ControlledReadOnlySQLBoundary {
	return plugin.ControlledReadOnlySQLBoundaryDatabaseTransaction
}

func (p *Plugin) ExecuteSQL(ctx context.Context, connInfo plugin.ConnectionInfo, sql string, opts plugin.QueryOptions) (*plugin.QueryResult, error) {
	return plugin.ExecuteSQLWithConnectionPool(ctx, p, connInfo, sql, opts, postgresql.SQLResultField)
}

func (p *Plugin) ReadBatch(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.BatchReadOptions) (*plugin.BatchData, error) {
	return p.protocol().ReadBatch(ctx, connInfo, path, opts)
}

func (p *Plugin) OpenTableReadSession(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.TableReadSessionOptions) (plugin.TableReadSession, error) {
	return p.protocol().OpenTableReadSession(ctx, connInfo, path, opts)
}

func (p *Plugin) OpenBoundedWatermarkRead(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.BoundedWatermarkReadOptions) (plugin.BoundedWatermarkReadSession, error) {
	return p.protocol().OpenBoundedWatermarkRead(ctx, connInfo, path, opts)
}

func (p *Plugin) PrepareTableWrite(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.TableWriteOptions) error {
	if err := validateNonSpatialWrite(opts.Fields, opts.SpatialInfo); err != nil {
		return err
	}
	if err := p.CheckTableWriteDefinition(plugin.TableWriteDefinitionFromOptions(opts)).UnsupportedError(); err != nil {
		return err
	}
	return p.protocol().PrepareTableWrite(ctx, connInfo, path, opts)
}

func (p *Plugin) CheckTableWriteDefinition(definition plugin.TableWriteDefinition) plugin.TableWriteDefinitionReport {
	return p.protocol().CheckNonSpatialTableWriteDefinition(definition)
}

func (p *Plugin) OpenTableWriteSession(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.TableWriteSessionOptions) (plugin.TableWriteSession, error) {
	if err := validateNonSpatialWrite(opts.Fields, opts.SpatialInfo); err != nil {
		return nil, err
	}
	session, err := p.protocol().OpenTableWriteSession(ctx, connInfo, path, opts)
	if err != nil {
		return nil, err
	}
	return &tableWriteSession{TableWriteSession: session}, nil
}

type tableWriteSession struct {
	plugin.TableWriteSession
}

func (s *tableWriteSession) CommitMarker() *resume.Marker {
	provider, ok := s.TableWriteSession.(plugin.CommitMarkerProvider)
	if !ok {
		return nil
	}
	marker := provider.CommitMarker()
	if marker != nil {
		marker.Provider = "opengauss.table_write_session"
	}
	return marker
}

func validateNonSpatialWrite(fields []datatype.FieldInfo, spatialInfo *datatype.SpatialInfo) error {
	if spatialInfo != nil && spatialInfo.IsSpatial() {
		return fmt.Errorf("openGauss provider does not support spatial fields")
	}
	for _, field := range fields {
		if datatype.IsSpatialFieldType(field.Type) {
			return fmt.Errorf("openGauss provider does not support spatial fields")
		}
	}
	return nil
}

func (p *Plugin) DeleteResource(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath) error {
	return p.protocol().DeleteResource(ctx, connInfo, path)
}

func (p *Plugin) ValidateConnectionInfo(connInfo plugin.ConnectionInfo) error {
	return plugin.ValidateRequiredFields(connInfo, p.RequiredFields())
}

func (p *Plugin) BuildDSN(connInfo plugin.ConnectionInfo) (string, error) {
	return plugin.BuildPostgreSQLDSN(connInfo, p.DefaultPort())
}

func (p *Plugin) TestConnection(ctx context.Context, connInfo plugin.ConnectionInfo) error {
	dsn, err := p.BuildDSN(connInfo)
	if err != nil {
		return fmt.Errorf("failed to build openGauss connection string: %w", err)
	}
	return plugin.TestSQLConnection(ctx, "postgres", dsn, "SELECT version()")
}

func (p *Plugin) CreateConnectionPool(connInfo plugin.ConnectionInfo, poolConfig *plugin.PoolConfig) (*gorm.DB, error) {
	return p.protocol().CreateConnectionPool(connInfo, poolConfig)
}

func (p *Plugin) GORMDialect() string { return "postgres" }

func (p *Plugin) PrepareTableResult(ctx context.Context, connInfo plugin.ConnectionInfo, req plugin.TableResultRequest) (plugin.PreparedTableResult, error) {
	return p.protocol().PrepareTableResult(ctx, connInfo, req)
}
