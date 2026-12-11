package supermap_workflow

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
	"github.com/addp/common/engine/plugins/postgresql"
)

const (
	SuperMapTableBatchProtocol = "supermap.table-batch/v1"

	operatorTableDelete       = "table.delete"
	operatorTablePreviewOpen  = "table.preview_open"
	operatorTableReadOpen     = "table.read_open"
	operatorTableReadBatch    = "table.read_batch"
	operatorTableReadClose    = "table.read_close"
	operatorTableWritePrepare = "table.write_prepare"
	operatorTableWriteOpen    = "table.write_open"
	operatorTableWriteBatch   = "table.write_batch"
	operatorTableWriteClose   = "table.write_close"
	operatorTableWriteAbort   = "table.write_abort"
)

// ErrReadOnlyWorkspaceRequired indicates that the source login fails the SDK read preflight.
var ErrReadOnlyWorkspaceRequired = errors.New("SDX preview requires a read-only workspace login")

var ErrPreviewDatasetUnsupported = errors.New("SDX dataset type does not support preview")

func RequiredTableReadOperators() []string {
	return []string{operatorTableReadOpen, operatorTableReadBatch, operatorTableReadClose}
}

func RequiredTablePreviewOperators() []string {
	return []string{operatorTablePreviewOpen, operatorTableReadBatch, operatorTableReadClose}
}

func RequiredTableWriteOperators() []string {
	return []string{
		operatorTableDelete,
		operatorTableWritePrepare,
		operatorTableWriteOpen,
		operatorTableWriteBatch,
		operatorTableWriteClose,
		operatorTableWriteAbort,
	}
}

func RequiredTableOperators() []string {
	operators := RequiredTableReadOperators()
	return append(operators, RequiredTableWriteOperators()...)
}

// SDXPostgreSQLTableProvider adapts one PostgreSQL Engine Instance to its bound
// SuperMap Workflow runtime. It is instance-scoped and is never registered as a
// separate database engine type.
type SDXPostgreSQLTableProvider struct {
	runtime     plugin.WorkflowRuntimeProvider
	runtimeConn plugin.ConnectionInfo
	postgresql  *postgresql.PostgreSQLPlugin
}

func NewSDXPostgreSQLTableProvider(runtime plugin.WorkflowRuntimeProvider, runtimeConn plugin.ConnectionInfo) (*SDXPostgreSQLTableProvider, error) {
	if runtime == nil {
		return nil, fmt.Errorf("SuperMap Workflow runtime provider is required")
	}
	if err := runtime.ValidateConnectionInfo(runtimeConn); err != nil {
		return nil, fmt.Errorf("validate SuperMap Workflow runtime connection: %w", err)
	}
	return &SDXPostgreSQLTableProvider{
		runtime:     runtime,
		runtimeConn: cloneConnectionInfo(runtimeConn),
		postgresql:  &postgresql.PostgreSQLPlugin{},
	}, nil
}

func (p *SDXPostgreSQLTableProvider) Type() string { return "supermap_workflow" }

func (p *SDXPostgreSQLTableProvider) DisplayName() string {
	return "SuperMap SDX+ for PostgreSQL Table Provider"
}

func (p *SDXPostgreSQLTableProvider) EngineOrigin() string { return "extension" }

func (p *SDXPostgreSQLTableProvider) DefaultPort() int { return 0 }

func (p *SDXPostgreSQLTableProvider) RequiredFields() []string { return nil }

func (p *SDXPostgreSQLTableProvider) SensitiveFields() []string { return nil }

func (p *SDXPostgreSQLTableProvider) ValidateConnectionInfo(connInfo plugin.ConnectionInfo) error {
	if strings.TrimSpace(plugin.GetString(connInfo, "host")) == "" || plugin.GetInt(connInfo, "port") == 0 || strings.TrimSpace(plugin.GetString(connInfo, "database")) == "" || strings.TrimSpace(plugin.GetString(connInfo, "user")) == "" {
		return fmt.Errorf("SuperMap SDX+ for PostgreSQL requires host, port, database, and user")
	}
	return nil
}

func (p *SDXPostgreSQLTableProvider) TestConnection(ctx context.Context, connInfo plugin.ConnectionInfo) error {
	if err := p.ValidateConnectionInfo(connInfo); err != nil {
		return err
	}
	return p.runtime.TestConnection(ctx, p.runtimeConn)
}

func (p *SDXPostgreSQLTableProvider) Capabilities() plugin.EngineCapabilities {
	return plugin.EngineCapabilities{
		SchemaVersion: plugin.CapabilitiesSchemaVersion,
		EngineType:    p.Type(),
		EngineFamily:  "workflow",
		Storage: &plugin.StorageCapabilities{Store: &plugin.StoreCapability{
			Delete:            true,
			TableReadSession:  true,
			TableWritePrepare: true,
			TableWriteSession: true,
			TableSpatialEncoding: &plugin.NativeTableSpatialEncodingCapability{
				GeometryReadEncodings:  []string{"ewkb"},
				GeometryWriteEncodings: []string{"ewkb"},
			},
		}},
	}
}

func (p *SDXPostgreSQLTableProvider) StoreSemantics() plugin.StoreSemantics {
	return plugin.StoreSemanticsFromCapabilities(p.Capabilities())
}

func (p *SDXPostgreSQLTableProvider) EngineCatalogModel() plugin.EngineCatalogModelSpec {
	return p.postgresql.EngineCatalogModel()
}

func (p *SDXPostgreSQLTableProvider) ListChildren(ctx context.Context, connInfo plugin.ConnectionInfo, parent plugin.EngineCatalogPath, opts plugin.ListOptions) ([]plugin.EngineCatalogEntry, error) {
	entries, err := p.postgresql.ListChildren(ctx, connInfo, parent, opts)
	if err != nil {
		return nil, err
	}
	root := plugin.IsEngineCatalogRootPath(parent)
	var workspace *plugin.EngineCatalogEntry
	if root {
		i := slices.IndexFunc(entries, func(entry plugin.EngineCatalogEntry) bool { return entry.Name == "sdx" })
		if i < 0 || entries[i].LeafCount == nil {
			return entries, nil
		}
		workspace = &entries[i]
	} else if parent.Segments[len(parent.Segments)-1].Name != "sdx" {
		return entries, nil
	}
	networks, err := p.networkCatalog(ctx, connInfo, parent.EngineID, "")
	if err != nil {
		// An unreadable registry must not prevent navigation of other schemas.
		var state interface{ SQLState() string }
		if root && errors.As(err, &state) && state.SQLState() == "42501" {
			workspace.LeafCount = nil
			return entries, nil
		}
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnavailable, err)
	}
	if root {
		for _, member := range networks {
			if member.counted && !member.main {
				(*workspace.LeafCount)--
			}
		}
		return entries, nil
	}
	return slices.DeleteFunc(entries, func(entry plugin.EngineCatalogEntry) bool { return !networks.project(entry) }), nil
}

func (p *SDXPostgreSQLTableProvider) ResolvePath(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath) (*plugin.EngineCatalogEntry, error) {
	entry, err := p.postgresql.ResolvePath(ctx, connInfo, path)
	if err != nil || entry.Table == nil || path.Segments[len(path.Segments)-2].Name != "sdx" {
		return entry, err
	}
	networks, err := p.networkCatalog(ctx, connInfo, path.EngineID, entry.Name)
	if err != nil {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorUnavailable, err)
	}
	if !networks.project(*entry) {
		return nil, plugin.WrapEngineCatalogError(plugin.EngineCatalogErrorNotFound, fmt.Errorf("catalog table %q not found in namespace %q", entry.Name, "sdx"))
	}
	return entry, nil
}

// Track all registered names, even when a physical table is missing or has
// become a view. Only visible base tables contributed to the PG leaf count.
type networkMember struct {
	main, counted         bool
	mainID, childID       int
	mainTable, childTable string
}
type networkCatalog map[string]networkMember

func (networks networkCatalog) project(entry plugin.EngineCatalogEntry) bool {
	member, registered := networks[entry.Name]
	if !registered {
		return true
	}
	if !member.main || entry.Table == nil {
		return false
	}
	if entry.Table.Native == nil {
		entry.Table.Native = map[string]any{}
	}
	entry.Table.Native["scope_format"] = datatype.NativeDatasetScope
	return true
}

// Resolve both physical members in one catalog snapshot. Count registrations
// before filtering by visibility: an inaccessible sibling is still a sibling.
// SDK SQL folds unquoted names; quoted mixed-case tables remain independent.
func (p *SDXPostgreSQLTableProvider) networkCatalog(ctx context.Context, connInfo plugin.ConnectionInfo, id uint, target string) (networkCatalog, error) {
	db, err := plugin.GetOrCreatePoolFromFactory(&plugin.Engine{
		ID: id, Version: plugin.PoolEngineVersion(ctx, id), EngineType: p.postgresql.Type(), ConnectionInfo: connInfo,
	}, plugin.DefaultPoolConfig())
	if err != nil {
		return nil, err
	}
	const sql = `WITH registered AS (
		SELECT smdatasetid, smparentid, smdatasettype, smtablename, lower(smtablename COLLATE "C") AS name,
		       count(*) OVER (PARTITION BY lower(smtablename COLLATE "C")) AS owners,
		       count(*) FILTER (WHERE smdatasettype=1) OVER (PARTITION BY smparentid) AS points
		FROM sdx.smregister
	), physical AS (
		SELECT t.table_name::text AS name, c.relkind='r' AND has_table_privilege(c.oid,'SELECT') AS readable
		FROM information_schema.tables t
		JOIN pg_catalog.pg_class c ON c.relnamespace='sdx'::regnamespace AND c.relname=t.table_name
		WHERE t.table_schema='sdx' AND t.table_type='BASE TABLE'
	)
	SELECT parent.name AS main, coalesce(child.name,'') AS child,
	       parent.smdatasetid AS main_id, child.smdatasetid AS child_id,
	       parent.smtablename AS main_table, child.smtablename AS child_table,
	       m.name IS NOT NULL AS main_counted, n.name IS NOT NULL AS child_counted,
	       coalesce(parent.owners=1 AND child.owners=1 AND child.points=1 AND m.readable AND n.readable,false) AS complete
	FROM registered parent
	LEFT JOIN registered child ON child.smparentid=parent.smdatasetid AND child.smdatasettype=1
	LEFT JOIN physical m ON m.name=parent.name
	LEFT JOIN physical n ON n.name=child.name
	WHERE parent.smdatasettype=4`
	var rows []struct {
		Main, Child, MainTable, ChildTable  string
		MainID, ChildID                     int
		Complete, MainCounted, ChildCounted bool
	}
	query := db.WithContext(ctx)
	if target == "" {
		query = query.Raw(sql)
	} else {
		query = query.Raw(sql+" AND (parent.name=? OR child.name=?)", target, target)
	}
	if err := query.Scan(&rows).Error; err != nil {
		return nil, err
	}
	result := make(networkCatalog)
	for _, row := range rows {
		if row.Main != "" {
			result[row.Main] = networkMember{
				main: row.Complete, counted: row.MainCounted,
				mainID: row.MainID, childID: row.ChildID,
				mainTable: row.MainTable, childTable: row.ChildTable,
			}
		}
		if row.Child != "" {
			result[row.Child] = networkMember{counted: row.ChildCounted}
		}
	}
	return result, nil
}

func (p *SDXPostgreSQLTableProvider) DescribeEngineCatalogFacts(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.EngineCatalogFactsOptions) (*plugin.EngineCatalogFacts, error) {
	if !IsSDXPostgreSQLTablePath(path) {
		return p.postgresql.DescribeEngineCatalogFacts(ctx, connInfo, path, opts)
	}
	params, err := p.tableParams(connInfo, path)
	if err != nil {
		return nil, err
	}
	params["protocol"] = SuperMapTableBatchProtocol
	params["query"] = ""
	params["hints"] = map[string]interface{}{}
	result, err := p.invoke(ctx, operatorTableReadOpen, params)
	if err != nil {
		return nil, err
	}
	sessionID, err := requiredResultString(result, "session_id")
	if err != nil {
		return nil, fmt.Errorf("describe SuperMap table facts: %w", err)
	}
	closeSession := func() error {
		_, closeErr := p.invoke(ctx, operatorTableReadClose, map[string]interface{}{"session_id": sessionID})
		return closeErr
	}

	var fields []datatype.FieldInfo
	if err := decodeResultValue(result.Result["fields"], &fields); err != nil {
		_ = closeSession()
		return nil, fmt.Errorf("decode SuperMap table fields: %w", err)
	}
	var spatialInfo datatype.SpatialInfo
	if err := decodeResultValue(result.Result["spatial"], &spatialInfo); err != nil {
		_ = closeSession()
		return nil, fmt.Errorf("decode SuperMap table spatial facts: %w", err)
	}
	var rowCount int64
	if err := decodeResultValue(result.Result["row_count"], &rowCount); err != nil {
		_ = closeSession()
		return nil, fmt.Errorf("decode SuperMap table row count: %w", err)
	}
	if err := closeSession(); err != nil {
		return nil, fmt.Errorf("close SuperMap table facts session: %w", err)
	}

	_, table, err := superMapTablePath(path)
	if err != nil {
		return nil, err
	}
	return &plugin.EngineCatalogFacts{
		Path: path,
		Kind: plugin.EngineCatalogKindTable,
		Table: &datatype.TableInfo{
			Name:     table,
			Kind:     plugin.EngineCatalogKindTable,
			RowCount: &rowCount,
			Fields:   fields,
		},
		Spatial: spatialInfo.Clone(),
	}, nil
}

func (p *SDXPostgreSQLTableProvider) DeleteResource(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath) error {
	if !IsSDXPostgreSQLTablePath(path) {
		return p.postgresql.DeleteResource(ctx, connInfo, path)
	}
	params, err := p.tableParams(connInfo, path)
	if err != nil {
		return err
	}
	_, err = p.invoke(ctx, operatorTableDelete, params)
	return err
}

func (p *SDXPostgreSQLTableProvider) PrepareTableWrite(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.TableWriteOptions) error {
	if !IsSDXPostgreSQLTablePath(path) {
		return p.postgresql.PrepareTableWrite(ctx, connInfo, path, opts)
	}
	params, err := p.tableParams(connInfo, path)
	if err != nil {
		return err
	}
	params["protocol"] = SuperMapTableBatchProtocol
	params["fields"] = opts.Fields
	params["spatial"] = opts.SpatialInfo
	_, err = p.invoke(ctx, operatorTableWritePrepare, params)
	return err
}

// OpenPreview binds the SDK session to a registered dataset and leaves the
// business cursor closed until the caller finishes its live access checks.
func (p *SDXPostgreSQLTableProvider) OpenPreview(ctx context.Context, conn plugin.ConnectionInfo, path plugin.EngineCatalogPath, part string, offset int) (plugin.TableReadSession, *plugin.BatchData, error) {
	if len(path.Segments) != 3 || path.Segments[1].Name != "sdx" || path.Segments[2].Term != plugin.EngineCatalogTermTable ||
		offset < 0 || (part != "" && part != "edges" && part != "nodes") {
		return nil, nil, fmt.Errorf("invalid SDX preview selection")
	}
	params, err := p.tableParams(conn, path)
	if err != nil {
		return nil, nil, err
	}
	name := path.Segments[2].Name
	db, err := plugin.GetOrCreatePoolFromFactory(&plugin.Engine{
		ID: path.EngineID, Version: plugin.PoolEngineVersion(ctx, path.EngineID),
		EngineType: p.postgresql.Type(), ConnectionInfo: conn,
	}, plugin.DefaultPoolConfig())
	if err != nil {
		return nil, nil, err
	}
	// SDK may attempt workspace DDL on open. Check the effective login and
	// bind the registration to the exact, readable physical table first.
	var sources []struct {
		ID, DatasetType, ParentID int
		Name, TableName           string
		Readable, ReadOnly        bool
	}
	err = db.WithContext(ctx).Raw(`SELECT r.smdatasetid AS id, r.smdatasettype AS dataset_type,
   COALESCE(r.smparentid,-1) AS parent_id, r.smdatasetname AS name, r.smtablename AS table_name,
   COALESCE(t.relkind='r' AND has_table_privilege(t.oid,'SELECT')
     AND NOT EXISTS (SELECT FROM pg_inherits WHERE inhparent=t.oid),false) AS readable,
   NOT has_schema_privilege('sdx','CREATE')
   AND COALESCE(has_sequence_privilege(to_regclass('sdx.sm_seq_fieldinfo'),'SELECT'),false)
   AND NOT EXISTS (SELECT FROM pg_class c WHERE c.relnamespace='sdx'::regnamespace AND
    (pg_has_role(c.relowner,'USAGE') OR CASE WHEN c.relkind='S' THEN has_sequence_privilege(c.oid,'USAGE,UPDATE')
     WHEN c.relkind IN ('r','p','v','f') THEN has_table_privilege(c.oid,'INSERT,UPDATE,DELETE,TRUNCATE')
       OR has_any_column_privilege(c.oid,'INSERT,UPDATE') ELSE false END))
   AS read_only FROM sdx.smregister r
   LEFT JOIN pg_class t ON t.relnamespace='sdx'::regnamespace AND t.relname=?
   WHERE lower(r.smtablename COLLATE "C")=?`, name, name).Scan(&sources).Error
	if err != nil {
		return nil, nil, err
	}
	if len(sources) == 0 && part == "" {
		return nil, nil, ErrPreviewDatasetUnsupported
	}
	if len(sources) != 1 || sources[0].Name == "" || sources[0].ID <= 0 {
		return nil, nil, fmt.Errorf("SDX dataset registration is incomplete or ambiguous")
	}
	source := sources[0]
	if !source.ReadOnly {
		return nil, nil, ErrReadOnlyWorkspaceRequired
	}
	if !source.Readable {
		return nil, nil, fmt.Errorf("SDX source is not an independent readable table")
	}
	params["protocol"] = SuperMapTableBatchProtocol
	params["table"] = source.Name
	if part == "" {
		// The registration uses SDK DatasetType values: Point, Line, Region.
		if source.ParentID != 0 || (source.DatasetType != 1 && source.DatasetType != 3 && source.DatasetType != 5) {
			return nil, nil, ErrPreviewDatasetUnsupported
		}
		params["vector"] = map[string]any{
			"dataset_id": source.ID, "dataset_type": source.DatasetType,
			"table": source.TableName, "offset": offset,
		}
	} else {
		networks, err := p.networkCatalog(ctx, conn, path.EngineID, name)
		if err != nil {
			return nil, nil, err
		}
		m := networks[name]
		if !m.main || m.mainID != source.ID || m.mainTable != source.TableName {
			return nil, nil, fmt.Errorf("incomplete network")
		}
		params["network"] = map[string]any{
			"part": part, "offset": offset,
			"main_id": m.mainID, "child_id": m.childID,
			"main_table": m.mainTable, "child_table": m.childTable,
		}
	}
	result, err := p.invoke(ctx, operatorTablePreviewOpen, params)
	if err != nil {
		return nil, nil, err
	}
	id, err := requiredResultString(result, "session_id")
	if err != nil {
		return nil, nil, err
	}
	session := &sdxPostgreSQLReadSession{provider: p, sessionID: id}
	info := &plugin.BatchData{}
	var spatial datatype.SpatialInfo
	if decodeResultValue(result.Result["fields"], &info.Fields) != nil || len(info.Fields) == 0 || decodeResultValue(result.Result["spatial"], &spatial) != nil {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = session.Close(release)
		return nil, nil, fmt.Errorf("missing SDX preview field facts")
	}
	info.Spatial = &spatial
	return session, info, nil
}

func (p *SDXPostgreSQLTableProvider) OpenTableReadSession(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.TableReadSessionOptions) (plugin.TableReadSession, error) {
	if !IsSDXPostgreSQLTablePath(path) {
		return p.postgresql.OpenTableReadSession(ctx, connInfo, path, opts)
	}
	if opts.ResumeMarker != nil {
		return nil, fmt.Errorf("SuperMap table read session does not support resume markers")
	}
	params, err := p.tableParams(connInfo, path)
	if err != nil {
		return nil, err
	}
	params["protocol"] = SuperMapTableBatchProtocol
	params["query"] = strings.TrimSpace(opts.Query)
	params["hints"] = opts.Hints
	result, err := p.invoke(ctx, operatorTableReadOpen, params)
	if err != nil {
		return nil, err
	}
	sessionID, err := requiredResultString(result, "session_id")
	if err != nil {
		return nil, fmt.Errorf("open SuperMap table read session: %w", err)
	}
	return &sdxPostgreSQLReadSession{provider: p, sessionID: sessionID}, nil
}

func (p *SDXPostgreSQLTableProvider) OpenTableWriteSession(ctx context.Context, connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath, opts plugin.TableWriteSessionOptions) (plugin.TableWriteSession, error) {
	if !IsSDXPostgreSQLTablePath(path) {
		return p.postgresql.OpenTableWriteSession(ctx, connInfo, path, opts)
	}
	if opts.ResumeMarker != nil {
		return nil, fmt.Errorf("SuperMap table write session does not support resume markers")
	}
	params, err := p.tableParams(connInfo, path)
	if err != nil {
		return nil, err
	}
	params["protocol"] = SuperMapTableBatchProtocol
	params["fields"] = opts.Fields
	params["spatial"] = opts.SpatialInfo
	params["replace"] = opts.Replace
	result, err := p.invoke(ctx, operatorTableWriteOpen, params)
	if err != nil {
		return nil, err
	}
	sessionID, err := requiredResultString(result, "session_id")
	if err != nil {
		return nil, fmt.Errorf("open SuperMap table write session: %w", err)
	}
	return &sdxPostgreSQLWriteSession{provider: p, sessionID: sessionID}, nil
}

func (p *SDXPostgreSQLTableProvider) tableParams(connInfo plugin.ConnectionInfo, path plugin.EngineCatalogPath) (map[string]interface{}, error) {
	if err := p.ValidateConnectionInfo(connInfo); err != nil {
		return nil, err
	}
	schema, table, err := superMapTablePath(path)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"connection_info": cloneConnectionInfo(connInfo),
		"schema":          schema,
		"table":           table,
	}, nil
}

func (p *SDXPostgreSQLTableProvider) invoke(ctx context.Context, operator string, params map[string]interface{}) (*plugin.OperatorInvokeResult, error) {
	result, err := p.runtime.InvokeOperator(ctx, p.runtimeConn, operator, plugin.OperatorInvokeRequest{Params: params})
	if err != nil {
		return result, fmt.Errorf("invoke SuperMap operator %s: %w", operator, err)
	}
	if result == nil {
		return nil, fmt.Errorf("SuperMap operator %s returned no result", operator)
	}
	return result, nil
}

type sdxPostgreSQLReadSession struct {
	provider  *SDXPostgreSQLTableProvider
	sessionID string
	closed    bool
}

func (s *sdxPostgreSQLReadSession) ReadBatch(ctx context.Context, limit int) (*plugin.BatchData, error) {
	if s.closed {
		return &plugin.BatchData{}, nil
	}
	if limit <= 0 {
		return nil, fmt.Errorf("SuperMap table read batch limit must be positive")
	}
	result, err := s.provider.invoke(ctx, operatorTableReadBatch, map[string]interface{}{
		"protocol":   SuperMapTableBatchProtocol,
		"session_id": s.sessionID,
		"limit":      limit,
	})
	if err != nil {
		return nil, err
	}
	var batch plugin.BatchData
	if err := decodeResultValue(result.Result["batch"], &batch); err != nil {
		return nil, fmt.Errorf("decode SuperMap table batch: %w", err)
	}
	if err := decodeBatchBinaryFields(&batch); err != nil {
		return nil, fmt.Errorf("decode SuperMap table batch binary fields: %w", err)
	}
	return &batch, nil
}

func (s *sdxPostgreSQLReadSession) Close(ctx context.Context) error {
	if s.closed {
		return nil
	}
	s.closed = true
	_, err := s.provider.invoke(ctx, operatorTableReadClose, map[string]interface{}{"session_id": s.sessionID})
	return err
}

type sdxPostgreSQLWriteSession struct {
	provider  *SDXPostgreSQLTableProvider
	sessionID string
	closed    bool
}

func (s *sdxPostgreSQLWriteSession) WriteBatch(ctx context.Context, batch *plugin.BatchData) error {
	if s.closed {
		return fmt.Errorf("SuperMap table write session is closed")
	}
	if batch == nil || len(batch.Rows) == 0 {
		return nil
	}
	_, err := s.provider.invoke(ctx, operatorTableWriteBatch, map[string]interface{}{
		"protocol":   SuperMapTableBatchProtocol,
		"session_id": s.sessionID,
		"batch":      batch,
	})
	return err
}

func (s *sdxPostgreSQLWriteSession) Close(ctx context.Context) error {
	if s.closed {
		return nil
	}
	if _, err := s.provider.invoke(ctx, operatorTableWriteClose, map[string]interface{}{"session_id": s.sessionID}); err != nil {
		return err
	}
	s.closed = true
	return nil
}

func (s *sdxPostgreSQLWriteSession) Abort(ctx context.Context) error {
	if s.closed {
		return nil
	}
	s.closed = true
	_, err := s.provider.invoke(ctx, operatorTableWriteAbort, map[string]interface{}{"session_id": s.sessionID})
	return err
}

func superMapTablePath(path plugin.EngineCatalogPath) (string, string, error) {
	parts := make([]string, 0, len(path.Segments))
	for _, segment := range path.Segments {
		if name := strings.TrimSpace(segment.Name); name != "" {
			parts = append(parts, name)
		}
	}
	if len(parts) < 2 {
		return "", "", fmt.Errorf("SuperMap table path requires schema and table")
	}
	schema := parts[len(parts)-2]
	if !strings.EqualFold(schema, "sdx") {
		return "", "", fmt.Errorf("SuperMap SDX+ for PostgreSQL table schema must be sdx")
	}
	return schema, parts[len(parts)-1], nil
}

// IsSDXPostgreSQLTablePath reports whether a catalog path points at the
// default SuperMap SDX+ for PostgreSQL business schema. The caller must still
// resolve the engine instance capability before using this predicate.
func IsSDXPostgreSQLTablePath(path plugin.EngineCatalogPath) bool {
	parts := make([]string, 0, len(path.Segments))
	for _, segment := range path.Segments {
		if name := strings.TrimSpace(segment.Name); name != "" {
			parts = append(parts, name)
		}
	}
	return len(parts) >= 2 && strings.EqualFold(parts[len(parts)-2], "sdx")
}

func requiredResultString(result *plugin.OperatorInvokeResult, key string) (string, error) {
	if result == nil {
		return "", fmt.Errorf("operator result is required")
	}
	value, _ := result.Result[key].(string)
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("operator result %q is required", key)
	}
	return value, nil
}

func decodeResultValue(value interface{}, target interface{}) error {
	if value == nil {
		return fmt.Errorf("result value is required")
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

func decodeBatchBinaryFields(batch *plugin.BatchData) error {
	if batch == nil || len(batch.Rows) == 0 {
		return nil
	}
	for _, field := range batch.Fields {
		if field.Type != datatype.FieldTypeBytes && field.Type != datatype.FieldTypeGeometry {
			continue
		}
		for rowIndex, row := range batch.Rows {
			value, exists := row[field.Name]
			if !exists || value == nil {
				continue
			}
			encoded, ok := value.(string)
			if !ok {
				return fmt.Errorf("row %d field %q must be base64 text, got %T", rowIndex, field.Name, value)
			}
			decoded, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				return fmt.Errorf("row %d field %q: %w", rowIndex, field.Name, err)
			}
			row[field.Name] = decoded
		}
	}
	return nil
}

func cloneConnectionInfo(value plugin.ConnectionInfo) plugin.ConnectionInfo {
	cloned := make(plugin.ConnectionInfo, len(value))
	for key, item := range value {
		cloned[key] = item
	}
	return cloned
}

var (
	_ plugin.EngineCatalogModelProvider = (*SDXPostgreSQLTableProvider)(nil)
	_ plugin.EngineCatalogProvider      = (*SDXPostgreSQLTableProvider)(nil)
	_ plugin.EngineCatalogFactsProvider = (*SDXPostgreSQLTableProvider)(nil)
	_ plugin.TableReadSessionProvider   = (*SDXPostgreSQLTableProvider)(nil)
	_ plugin.TableWritePreparer         = (*SDXPostgreSQLTableProvider)(nil)
	_ plugin.TableWriteSessionProvider  = (*SDXPostgreSQLTableProvider)(nil)
	_ plugin.ResourceDeleteProvider     = (*SDXPostgreSQLTableProvider)(nil)
	_ plugin.TableReadSession           = (*sdxPostgreSQLReadSession)(nil)
	_ plugin.TableWriteSession          = (*sdxPostgreSQLWriteSession)(nil)
)
