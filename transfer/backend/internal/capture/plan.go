package capture

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/addp/transfer/internal/repository"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/addp/common/datatype"
	engineplugin "github.com/addp/common/engine/plugin"
	"github.com/addp/common/execution"
	mysqltypes "github.com/addp/common/format/mappers/mysql"
	postgresqltypes "github.com/addp/common/format/mappers/postgresql"
	commonmodels "github.com/addp/common/models"
	"github.com/addp/transfer/internal/models"
	"github.com/addp/transfer/internal/planner"
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"
)

type CapturePlan struct {
	cleanupExpiresAt            time.Time
	SourceType                  models.CaptureSourceType
	SourceConnInfo              engineplugin.ConnectionInfo
	CDCConnInfo                 engineplugin.ConnectionInfo
	SourceEngineID              uint
	SourceDatabase              string
	SourceCDBName               string
	SourceSchema                string
	SourceTable                 string
	SourceIdentity              string
	SourceConnectionFingerprint string
	SourceKeys                  []string
	SourceFields                []string
	SourceFieldTypes            map[string]datatype.FieldType
	SourceFieldNullables        map[string]bool
	SourceSpatialInfo           *datatype.SpatialInfo
}

type PlanResolver interface {
	CheckResumeTarget(context.Context, *models.TransferTask) error
	Resolve(ctx context.Context, task *models.TransferTask) (*CapturePlan, error)
	ResolveForCleanup(ctx context.Context, task *models.TransferTask) (*CapturePlan, error)
	ResolveForObservation(ctx context.Context, resource *models.CaptureResource) (*CapturePlan, error)
}

type DatabasePlanResolver struct {
	engines    planner.EngineResolver
	descriptor func(context.Context, uint, uint) (*commonmodels.EngineRuntimeDescriptor, error)
}

func NewDatabasePlanResolver(engines planner.EngineResolver, descriptor func(context.Context, uint, uint) (*commonmodels.EngineRuntimeDescriptor, error)) *DatabasePlanResolver {
	return &DatabasePlanResolver{engines: engines, descriptor: descriptor}
}

func (r *DatabasePlanResolver) Resolve(ctx context.Context, task *models.TransferTask) (*CapturePlan, error) {
	if task == nil || r == nil || r.engines == nil {
		return nil, fmt.Errorf("database CDC capture requires task and engine resolver")
	}
	spec, err := planner.ParseDatabaseCDCTaskSpec(task.Config)
	if err != nil {
		return nil, err
	}
	resolver := planner.BindEngineResolver(r.engines, task.TenantID)
	targetDescriptor := planner.DescriptorEngineResolver{Context: ctx, TenantID: task.TenantID, Lookup: r.descriptor}
	bindings, err := planner.ResolveDatabaseCDCEndpoints(spec, resolver, targetDescriptor)
	if err != nil {
		return nil, err
	}
	if admission, ok := repository.CDCStartAdmissionFromContext(ctx); ok && admission.Target.EngineVersion != bindings.Target.EngineVersion {
		return nil, fmt.Errorf("CDC target engine revision changed after approval")
	}
	plan, err := databaseCapturePlan(spec, bindings)
	if err != nil {
		return nil, err
	}
	switch plan.SourceType {
	case models.CaptureSourcePostgreSQL:
		if err := validatePostgreSQLSourceFields(ctx, plan); err != nil {
			return nil, err
		}
		if err := validatePostgreSQLSourcePrimaryKey(ctx, plan); err != nil {
			return nil, err
		}
	case models.CaptureSourceMySQL:
		if err := validateMySQLCaptureSettings(ctx, plan); err != nil {
			return nil, err
		}
		if err := validateMySQLSourceFields(ctx, plan); err != nil {
			return nil, err
		}
		if err := validateMySQLSourcePrimaryKey(ctx, plan); err != nil {
			return nil, err
		}
	case models.CaptureSourceOracle:
		if err := validateOracleCaptureSettings(ctx, plan); err != nil {
			return nil, err
		}
		if err := validateOracleSourceFields(ctx, plan); err != nil {
			return nil, err
		}
		if err := validateOracleSourcePrimaryKey(ctx, plan); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported database CDC source type %q", plan.SourceType)
	}
	if err := checkCDCTarget(ctx, spec.Target, bindings.Target, resolver, true); err != nil {
		return nil, err
	}
	return plan, nil
}

func (r *DatabasePlanResolver) ResolveForCleanup(ctx context.Context, task *models.TransferTask) (*CapturePlan, error) {
	if task == nil || r == nil || r.engines == nil {
		return nil, fmt.Errorf("database CDC capture cleanup requires task and engine resolver")
	}
	spec, err := planner.ParseDatabaseCDCTaskSpec(task.Config)
	if err != nil {
		return nil, err
	}
	sourceRef, err := spec.Source.EngineRef()
	if err != nil {
		return nil, err
	}
	var source planner.EngineBinding
	var expires time.Time
	purpose, bound := ctx.Value(cleanupConnectionContextKey{}).(*cleanupConnectionContext)
	if bound && (purpose.engineID == 0 || purpose.resolve == nil) {
		return nil, fmt.Errorf("invalid cleanup connection context")
	}
	if bound && sourceRef.ID == purpose.engineID {
		grant, grantErr := purpose.resolve(ctx, sourceRef.ID)
		if grantErr != nil {
			return nil, grantErr
		}
		if grant == nil || grant.Engine == nil || grant.EngineID != strconv.FormatUint(uint64(sourceRef.ID), 10) || grant.Purpose != execution.CleanupEngineConnectionPurpose || grant.Engine.ID != sourceRef.ID || grant.Engine.TenantID != task.TenantID || grant.Engine.LifecycleState != "deleting" || !grant.ExpiresAt.After(time.Now()) {
			return nil, fmt.Errorf("cleanup connection does not match the frozen capture source")
		}
		source, err = planner.EngineBindingFromEngine(&commonmodels.Engine{ID: grant.Engine.ID, TenantID: &grant.Engine.TenantID, EngineType: grant.Engine.EngineType, LifecycleState: grant.Engine.LifecycleState, Capabilities: grant.Engine.Capabilities, ConnectionInfo: grant.Engine.ConnectionInfo})
		if err == nil && sourceRef.Type != "" && source.Type != sourceRef.Type {
			return nil, fmt.Errorf("cleanup source engine type changed")
		}
		expires = grant.ExpiresAt
	} else {
		source, err = planner.BindEngineResolver(r.engines, task.TenantID).ResolveEngine(sourceRef)
	}
	if err != nil {
		return nil, fmt.Errorf("resolve database CDC source engine for cleanup: %w", err)
	}
	sourceType := strings.ToLower(strings.TrimSpace(source.Type))
	if sourceType != "postgresql" && sourceType != "mysql" && sourceType != "oracle" {
		return nil, fmt.Errorf("unsupported database CDC source engine %q", sourceType)
	}
	sourceLocator, _ := spec.Source.ResourceLocator()
	plan := &CapturePlan{
		cleanupExpiresAt: expires,
		SourceConnInfo:   source.ConnInfo, SourceEngineID: source.EngineID,
		SourceTable: sourceLocator.Path[1], SourceIdentity: strings.TrimSpace(spec.Source.Locator),
	}
	switch sourceType {
	case "postgresql":
		plan.SourceType = models.CaptureSourcePostgreSQL
		plan.SourceDatabase = engineplugin.GetString(source.ConnInfo, "database")
		plan.SourceSchema = sourceLocator.Path[0]
	case "mysql":
		plan.SourceType = models.CaptureSourceMySQL
		plan.SourceDatabase = sourceLocator.Path[0]
	case "oracle":
		plan.SourceType = models.CaptureSourceOracle
		plan.SourceDatabase = strings.TrimSpace(engineplugin.GetString(source.ConnInfo, "service_name"))
		plan.SourceSchema = sourceLocator.Path[0]
		plan.SourceCDBName = strings.TrimSpace(engineplugin.GetString(source.ConnInfo, "cdc_database_name"))
	}
	plan.SourceConnectionFingerprint = captureConnectionFingerprint(plan)
	if plan.SourceDatabase == "" {
		return nil, fmt.Errorf("database CDC source database is required")
	}
	return plan, nil
}

// ResolveForObservation rebuilds the frozen source identity used by a capture generation.
// It never mutates the task definition or generation state.
func (r *DatabasePlanResolver) ResolveForObservation(ctx context.Context, resource *models.CaptureResource) (*CapturePlan, error) {
	if resource == nil || r == nil || r.engines == nil {
		return nil, fmt.Errorf("database CDC observation requires capture resource and engine resolver")
	}
	ref := planner.EngineRef{ID: resource.SourceEngineID, Type: string(resource.SourceType)}
	binding, err := planner.BindEngineResolver(r.engines, resource.TenantID).ResolveEngine(ref)
	if err != nil {
		return nil, fmt.Errorf("resolve capture source engine for observation: %w", err)
	}
	plan := &CapturePlan{
		SourceType: resource.SourceType, SourceConnInfo: binding.ConnInfo, SourceEngineID: resource.SourceEngineID,
		SourceDatabase: resource.SourceDatabase, SourceSchema: resource.SourceSchema, SourceTable: resource.SourceTable,
		SourceConnectionFingerprint: resource.SourceConnectionFingerprint,
	}
	if resource.SourceType == models.CaptureSourceOracle {
		plan.CDCConnInfo = oracleCDCConnectionInfo(binding.ConnInfo)
	}
	if captureConnectionFingerprint(plan) != resource.SourceConnectionFingerprint {
		return nil, fmt.Errorf("capture source connection identity changed after generation creation")
	}
	return plan, nil
}

func captureConnectionFingerprint(plan *CapturePlan) string {
	if plan == nil {
		return ""
	}
	_, fingerprint := engineplugin.CDCSourceIdentity(string(plan.SourceType), plan.SourceConnInfo, plan.SourceDatabase)
	return fingerprint
}

func databaseCapturePlan(spec planner.DatabaseCDCTaskSpec, bindings planner.DatabaseCDCBindings) (*CapturePlan, error) {
	sourceLocator, _ := spec.Source.ResourceLocator()
	sourceKeys, _, err := planner.DatabaseCDCSourceToTargetKeys(spec)
	if err != nil {
		return nil, err
	}
	plan := &CapturePlan{
		SourceConnInfo: bindings.Source.ConnInfo,
		SourceEngineID: bindings.Source.EngineID,
		SourceTable:    sourceLocator.Path[1],
		SourceIdentity: strings.TrimSpace(spec.Source.Locator),
		SourceKeys:     sourceKeys, SourceFieldTypes: make(map[string]datatype.FieldType, len(spec.Transforms[0].Fields)),
		SourceFieldNullables: make(map[string]bool, len(spec.Transforms[0].Fields)),
	}
	switch bindings.SourceType {
	case "postgresql":
		plan.SourceType = models.CaptureSourcePostgreSQL
		plan.SourceDatabase = engineplugin.GetString(bindings.Source.ConnInfo, "database")
		plan.SourceSchema = sourceLocator.Path[0]
	case "mysql":
		plan.SourceType = models.CaptureSourceMySQL
		plan.SourceDatabase = sourceLocator.Path[0]
	case "oracle":
		plan.SourceType = models.CaptureSourceOracle
		plan.SourceDatabase = strings.TrimSpace(engineplugin.GetString(bindings.Source.ConnInfo, "service_name"))
		plan.SourceSchema = sourceLocator.Path[0]
		plan.SourceCDBName = strings.TrimSpace(engineplugin.GetString(bindings.Source.ConnInfo, "cdc_database_name"))
		plan.CDCConnInfo = oracleCDCConnectionInfo(bindings.Source.ConnInfo)
	default:
		return nil, fmt.Errorf("unsupported database CDC source type %q", bindings.SourceType)
	}
	plan.SourceConnectionFingerprint = captureConnectionFingerprint(plan)
	for _, field := range spec.Transforms[0].Fields {
		sourceField := strings.TrimSpace(field.Source)
		plan.SourceFields = append(plan.SourceFields, sourceField)
		plan.SourceFieldTypes[sourceField] = datatype.ParseFieldType(field.TargetType)
		plan.SourceFieldNullables[sourceField] = *field.Nullable
	}
	if plan.SourceDatabase == "" {
		return nil, fmt.Errorf("database CDC source database is required")
	}
	return plan, nil
}

func validatePostgreSQLSourceFields(ctx context.Context, plan *CapturePlan) error {
	db, err := openPostgreSQL(plan.SourceConnInfo)
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `
		SELECT a.attname, format_type(a.atttypid, a.atttypmod), ic.datetime_precision, NOT a.attnotnull
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN information_schema.columns ic
		  ON ic.table_schema = n.nspname AND ic.table_name = c.relname AND ic.column_name = a.attname
		WHERE n.nspname = $1 AND c.relname = $2
		  AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY a.attnum`, plan.SourceSchema, plan.SourceTable)
	if err != nil {
		return fmt.Errorf("query PostgreSQL CDC source fields: %w", err)
	}
	defer rows.Close()
	actual := make([]string, 0)
	actualTypes := make(map[string]string)
	temporalPrecisions := make(map[string]sql.NullInt64)
	nullableFields := make(map[string]bool)
	for rows.Next() {
		var name, nativeType string
		var temporalPrecision sql.NullInt64
		var nullable bool
		if err := rows.Scan(&name, &nativeType, &temporalPrecision, &nullable); err != nil {
			return err
		}
		actual = append(actual, name)
		actualTypes[name] = nativeType
		temporalPrecisions[name] = temporalPrecision
		nullableFields[name] = nullable
	}
	if err := rows.Err(); err != nil {
		return err
	}
	configured := append([]string(nil), plan.SourceFields...)
	sort.Strings(actual)
	sort.Strings(configured)
	if !reflect.DeepEqual(actual, configured) {
		return fmt.Errorf("PostgreSQL CDC field mapping must cover the complete source schema: actual=%v configured=%v", actual, configured)
	}
	spatialColumns := make([]datatype.GeometryColumnInfo, 0)
	for _, name := range actual {
		nativeType := actualTypes[name]
		if err := validatePostgreSQLCDCSourceFieldType(name, nativeType, temporalPrecisions[name], plan.SourceFieldTypes[name]); err != nil {
			return err
		}
		if nullableFields[name] != plan.SourceFieldNullables[name] {
			return fmt.Errorf("PostgreSQL CDC source field %q nullable=%t, but field_mapping declares nullable=%t", name, nullableFields[name], plan.SourceFieldNullables[name])
		}
		if plan.SourceFieldTypes[name] == datatype.FieldTypeGeometry {
			geometryType, srid, dimension, err := parsePostgreSQLCDCGeometryType(nativeType)
			if err != nil {
				return fmt.Errorf("PostgreSQL CDC source field %q: %w", name, err)
			}
			nullable := nullableFields[name]
			spatialColumns = append(spatialColumns, datatype.GeometryColumnInfo{
				Name: name, GeometryType: geometryType, SRID: &srid,
				CRSRef: datatype.EPSGCRSRef(srid), Dimension: &dimension, Nullable: &nullable,
			})
		}
	}
	if len(spatialColumns) > 0 {
		plan.SourceSpatialInfo = &datatype.SpatialInfo{
			GeometryColumns: spatialColumns, PrimaryGeometryColumn: spatialColumns[0].Name,
		}
		if len(spatialColumns) == 1 {
			plan.SourceSpatialInfo.SRID = spatialColumns[0].SRID
			plan.SourceSpatialInfo.CRSRef = spatialColumns[0].CRSRef
		}
	}
	return nil
}

func postgresqlCDCCommonFieldType(nativeType string) datatype.FieldType {
	return (&postgresqltypes.TypeMapper{}).ToCommon(nativeType)
}

func validatePostgreSQLCDCSourceFieldType(name, nativeType string, temporalPrecision sql.NullInt64, configuredType datatype.FieldType) error {
	actualType := postgresqlCDCCommonFieldType(nativeType)
	if actualType == datatype.FieldTypeUnknown || (!planner.ContinuousFieldTypeSupported(actualType) && actualType != datatype.FieldTypeGeometry) {
		return fmt.Errorf("PostgreSQL CDC source field %q uses unsupported PostgreSQL type %q", name, nativeType)
	}
	if actualType != configuredType {
		return fmt.Errorf("PostgreSQL CDC source field %q type %q maps to %q, but field_mapping declares %q", name, nativeType, actualType, configuredType)
	}
	if usesConnectMillisecondTemporalEncoding(nativeType, actualType) {
		if !temporalPrecision.Valid {
			return fmt.Errorf("PostgreSQL CDC source field %q type %q has unknown temporal precision", name, nativeType)
		}
		if temporalPrecision.Int64 > 3 {
			return fmt.Errorf("PostgreSQL CDC source field %q type %q uses precision %d, but CDC v1 only preserves millisecond precision", name, nativeType, temporalPrecision.Int64)
		}
	}
	return nil
}

func parsePostgreSQLCDCGeometryType(nativeType string) (string, int, int, error) {
	value := strings.TrimSpace(nativeType)
	lower := strings.ToLower(value)
	if !strings.HasPrefix(lower, "geometry(") || !strings.HasSuffix(lower, ")") {
		return "", 0, 0, fmt.Errorf("geometry type %q must declare a concrete OGC type and positive SRID", nativeType)
	}
	inner := strings.TrimSpace(value[strings.Index(value, "(")+1 : len(value)-1])
	parts := strings.Split(inner, ",")
	if len(parts) != 2 {
		return "", 0, 0, fmt.Errorf("geometry type %q must declare exactly type and SRID", nativeType)
	}
	typeToken := strings.TrimSpace(parts[0])
	typeLower := strings.ToLower(typeToken)
	if strings.HasSuffix(typeLower, "zm") || strings.HasSuffix(typeLower, "m") {
		return "", 0, 0, fmt.Errorf("geometry type %q uses unsupported M/ZM coordinates", nativeType)
	}
	dimension := 2
	if strings.HasSuffix(typeLower, "z") {
		dimension = 3
	}
	geometryType := datatype.StandardGeometryType(typeToken)
	if geometryType == "" || geometryType == string(datatype.GeometryTypeGeometry) {
		return "", 0, 0, fmt.Errorf("geometry type %q must use a concrete supported OGC type", nativeType)
	}
	srid, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil || srid <= 0 {
		return "", 0, 0, fmt.Errorf("geometry type %q must use a positive SRID", nativeType)
	}
	return geometryType, srid, dimension, nil
}

func usesConnectMillisecondTemporalEncoding(nativeType string, fieldType datatype.FieldType) bool {
	if fieldType == datatype.FieldTypeTime {
		return true
	}
	if fieldType != datatype.FieldTypeTimestamp {
		return false
	}
	return !strings.Contains(strings.ToLower(nativeType), "with time zone")
}

func validatePostgreSQLSourcePrimaryKey(ctx context.Context, plan *CapturePlan) error {
	db, err := openPostgreSQL(plan.SourceConnInfo)
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `
		SELECT a.attname
		FROM pg_index i
		JOIN pg_class c ON c.oid = i.indrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN unnest(i.indkey) WITH ORDINALITY AS k(attnum, ordinality) ON TRUE
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = k.attnum
		WHERE i.indisprimary AND n.nspname = $1 AND c.relname = $2
		ORDER BY k.ordinality`, plan.SourceSchema, plan.SourceTable)
	if err != nil {
		return fmt.Errorf("query PostgreSQL CDC source primary key: %w", err)
	}
	defer rows.Close()
	var actual []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		actual = append(actual, name)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(actual) == 0 {
		return fmt.Errorf("PostgreSQL CDC source table requires a primary key")
	}
	for _, key := range actual {
		if plan.SourceFieldTypes[key] == datatype.FieldTypeGeometry {
			return fmt.Errorf("PostgreSQL CDC source primary key field %q cannot use geometry", key)
		}
	}
	if !reflect.DeepEqual(actual, plan.SourceKeys) {
		return fmt.Errorf("PostgreSQL CDC source primary key %v must map one-to-one to configured target keys via source fields %v", actual, plan.SourceKeys)
	}
	return nil
}

func validateMySQLCaptureSettings(ctx context.Context, plan *CapturePlan) error {
	db, err := openMySQL(plan.SourceConnInfo)
	if err != nil {
		return err
	}
	defer db.Close()
	var version, logBin, binlogFormat, rowImage, gtidMode string
	var serverID uint64
	if err := db.QueryRowContext(ctx, `
		SELECT VERSION(), @@GLOBAL.log_bin, @@GLOBAL.binlog_format,
		       @@GLOBAL.binlog_row_image, @@GLOBAL.server_id, @@GLOBAL.gtid_mode`).
		Scan(&version, &logBin, &binlogFormat, &rowImage, &serverID, &gtidMode); err != nil {
		return fmt.Errorf("query MySQL CDC server settings: %w", err)
	}
	major := strings.SplitN(strings.TrimSpace(version), ".", 2)[0]
	if major != "8" {
		return fmt.Errorf("MySQL CDC v1 requires MySQL 8.x, got %q", version)
	}
	if !mysqlSystemVariableEnabled(logBin) || !strings.EqualFold(binlogFormat, "ROW") || !strings.EqualFold(rowImage, "FULL") || serverID == 0 {
		return fmt.Errorf("MySQL CDC requires log_bin=ON, binlog_format=ROW, binlog_row_image=FULL and non-zero server_id (actual log_bin=%q binlog_format=%q binlog_row_image=%q server_id=%d)", logBin, binlogFormat, rowImage, serverID)
	}
	if !strings.EqualFold(gtidMode, "ON") && !strings.EqualFold(gtidMode, "OFF") {
		return fmt.Errorf("MySQL CDC v1 supports gtid_mode ON or OFF, got %q", gtidMode)
	}
	rows, err := db.QueryContext(ctx, `SHOW MASTER STATUS`)
	if err != nil {
		return fmt.Errorf("MySQL CDC connector credentials cannot read binary log status: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return fmt.Errorf("MySQL CDC binary log status is empty")
	}
	return nil
}

func mysqlSystemVariableEnabled(value string) bool {
	return strings.EqualFold(strings.TrimSpace(value), "ON") || strings.TrimSpace(value) == "1"
}

func validateMySQLSourceFields(ctx context.Context, plan *CapturePlan) error {
	db, err := openMySQL(plan.SourceConnInfo)
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `
		SELECT column_name, column_type, data_type, datetime_precision, is_nullable, column_default
		FROM information_schema.columns
		WHERE table_schema = ? AND table_name = ?
		ORDER BY ordinal_position`, plan.SourceDatabase, plan.SourceTable)
	if err != nil {
		return fmt.Errorf("query MySQL CDC source fields: %w", err)
	}
	defer rows.Close()
	actual := make([]string, 0)
	for rows.Next() {
		var name, columnType, dataType, nullableText string
		var temporalPrecision sql.NullInt64
		var defaultValue sql.NullString
		if err := rows.Scan(&name, &columnType, &dataType, &temporalPrecision, &nullableText, &defaultValue); err != nil {
			return err
		}
		actual = append(actual, name)
		if err := validateMySQLCDCSourceFieldType(name, columnType, dataType, temporalPrecision, defaultValue, plan.SourceFieldTypes[name]); err != nil {
			return err
		}
		actualNullable := strings.EqualFold(nullableText, "YES")
		if actualNullable != plan.SourceFieldNullables[name] {
			return fmt.Errorf("MySQL CDC source field %q nullable=%t, but field_mapping declares nullable=%t", name, actualNullable, plan.SourceFieldNullables[name])
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	configured := append([]string(nil), plan.SourceFields...)
	sort.Strings(actual)
	sort.Strings(configured)
	if !reflect.DeepEqual(actual, configured) {
		return fmt.Errorf("MySQL CDC field mapping must cover the complete source schema: actual=%v configured=%v", actual, configured)
	}
	return nil
}

func validateMySQLCDCSourceFieldType(name, columnType, dataType string, temporalPrecision sql.NullInt64, defaultValue sql.NullString, configuredType datatype.FieldType) error {
	columnTypeLower := strings.ToLower(strings.TrimSpace(columnType))
	dataTypeLower := strings.ToLower(strings.TrimSpace(dataType))
	if strings.Contains(columnTypeLower, " unsigned") {
		return fmt.Errorf("MySQL CDC source field %q uses unsupported unsigned type %q", name, columnType)
	}
	if dataTypeLower == "tinyint" && strings.HasPrefix(columnTypeLower, "tinyint(1)") {
		return fmt.Errorf("MySQL CDC source field %q uses ambiguous tinyint(1) boolean encoding", name)
	}
	actualType := (&mysqltypes.TypeMapper{}).ToCommon(dataTypeLower)
	switch dataTypeLower {
	case "tinyint", "smallint", "mediumint", "int", "integer", "bigint",
		"char", "varchar", "tinytext", "text", "mediumtext", "longtext",
		"decimal", "numeric", "float", "double", "real",
		"date", "time", "datetime", "timestamp", "json",
		"binary", "varbinary", "tinyblob", "blob", "mediumblob", "longblob":
	default:
		return fmt.Errorf("MySQL CDC source field %q uses unsupported MySQL type %q", name, columnType)
	}
	if actualType == datatype.FieldTypeUnknown || actualType != configuredType {
		return fmt.Errorf("MySQL CDC source field %q type %q maps to %q, but field_mapping declares %q", name, columnType, actualType, configuredType)
	}
	if dataTypeLower == "time" || dataTypeLower == "datetime" || dataTypeLower == "timestamp" {
		if !temporalPrecision.Valid || temporalPrecision.Int64 > 3 {
			return fmt.Errorf("MySQL CDC source field %q type %q must declare precision no greater than 3", name, columnType)
		}
	}
	if defaultValue.Valid && (dataTypeLower == "date" || dataTypeLower == "datetime" || dataTypeLower == "timestamp") && strings.HasPrefix(defaultValue.String, "0000-00-00") {
		return fmt.Errorf("MySQL CDC source field %q has unsupported zero-date default", name)
	}
	return nil
}

func validateMySQLSourcePrimaryKey(ctx context.Context, plan *CapturePlan) error {
	db, err := openMySQL(plan.SourceConnInfo)
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `
		SELECT column_name
		FROM information_schema.statistics
		WHERE table_schema = ? AND table_name = ? AND index_name = 'PRIMARY'
		ORDER BY seq_in_index`, plan.SourceDatabase, plan.SourceTable)
	if err != nil {
		return fmt.Errorf("query MySQL CDC source primary key: %w", err)
	}
	defer rows.Close()
	var actual []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		actual = append(actual, name)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(actual) == 0 {
		return fmt.Errorf("MySQL CDC source table requires a primary key")
	}
	if !reflect.DeepEqual(actual, plan.SourceKeys) {
		return fmt.Errorf("MySQL CDC source primary key %v must map one-to-one to configured target keys via source fields %v", actual, plan.SourceKeys)
	}
	return nil
}

func (r *DatabasePlanResolver) CheckResumeTarget(ctx context.Context, task *models.TransferTask) error {
	spec, err := planner.ParseDatabaseCDCTaskSpec(task.Config)
	if err != nil {
		return err
	}
	ref, err := spec.Target.EngineRef()
	if err != nil {
		return err
	}
	lookup := planner.DescriptorEngineResolver{Context: ctx, TenantID: task.TenantID, Lookup: r.descriptor}
	target, err := lookup.ResolveEngine(ref)
	if err != nil {
		return err
	}
	if a, ok := repository.CDCStartAdmissionFromContext(ctx); ok && target.EngineVersion != a.Target.EngineVersion {
		return fmt.Errorf("CDC target engine revision changed after approval")
	}
	return checkCDCTarget(ctx, spec.Target, target, planner.BindEngineResolver(r.engines, task.TenantID), false)
}

func checkCDCTarget(ctx context.Context, target planner.EndpointSpec, descriptor planner.EngineBinding, resolver planner.EngineResolver, requireAbsent bool) error {
	targetPlugin, err := engineplugin.Get(descriptor.Type)
	if err != nil {
		return fmt.Errorf("load database CDC target plugin %q: %w", descriptor.Type, err)
	}
	catalog, ok := targetPlugin.(engineplugin.EngineCatalogProvider)
	if !ok {
		return fmt.Errorf("database CDC target plugin %q does not implement EngineCatalogProvider", descriptor.Type)
	}
	modelProvider, ok := targetPlugin.(engineplugin.EngineCatalogModelProvider)
	if !ok {
		return fmt.Errorf("database CDC target plugin %q does not implement EngineCatalogModelProvider", descriptor.Type)
	}
	branch, ok := engineplugin.EngineCatalogFirstBusinessBranch(modelProvider.EngineCatalogModel())
	if !ok {
		return fmt.Errorf("database CDC target plugin %q has no namespace catalog level", descriptor.Type)
	}
	locator, _ := target.ParentResourceLocator()
	namespace, table := locator.Path[0], strings.TrimSpace(target.Name)
	parent := engineplugin.TabularNamespacePath(descriptor.EngineID, branch.Term, namespace)
	connection, err := resolver.ResolveEngine(planner.EngineRef{ID: descriptor.EngineID, Type: descriptor.Type})
	if err != nil {
		return fmt.Errorf("resolve database CDC target connection: %w", err)
	}
	if connection.EngineID != descriptor.EngineID || connection.EngineVersion != descriptor.EngineVersion {
		return fmt.Errorf("database CDC target engine changed before catalog check")
	}
	catalogCtx := engineplugin.WithPoolEngineVersion(ctx, connection.EngineID, connection.EngineVersion)
	ledger, ok := targetPlugin.(engineplugin.CDCApplyLedgerChecker)
	if !ok {
		return fmt.Errorf("CDC target %q cannot verify the apply ledger", descriptor.Type)
	}
	if err := ledger.CheckCDCApplyLedger(catalogCtx, connection.ConnInfo, namespace); err != nil {
		return err
	}
	if !requireAbsent {
		return nil
	}
	children, err := catalog.ListChildren(catalogCtx, connection.ConnInfo, parent, engineplugin.ListOptions{})
	if err != nil {
		return fmt.Errorf("list database CDC target namespace %q: %w", namespace, err)
	}
	for _, child := range children {
		if child.Role == engineplugin.EngineCatalogRoleLeaf && child.Name == table {
			return fmt.Errorf("database CDC initial snapshot target table must not already exist")
		}
	}
	return nil
}

func openPostgreSQL(connInfo engineplugin.ConnectionInfo) (*sql.DB, error) {
	dsn, err := engineplugin.BuildPostgreSQLDSN(connInfo, 5432)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	return db, nil
}

func openMySQL(connInfo engineplugin.ConnectionInfo) (*sql.DB, error) {
	dsn, err := engineplugin.BuildMySQLCompatibleDSN(connInfo, 3306, "MySQL", map[string]string{
		"timeout": "10s", "readTimeout": "15s", "writeTimeout": "15s", "parseTime": "false",
	})
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	db.SetConnMaxLifetime(30 * time.Second)
	return db, nil
}

func buildConnectorConfig(plan *CapturePlan, resource *models.CaptureResource, config SupervisorConfig) (map[string]string, error) {
	if plan == nil || resource == nil || plan.SourceType != resource.SourceType {
		return nil, fmt.Errorf("database connector config requires matching capture generation and provider resources")
	}
	switch plan.SourceType {
	case models.CaptureSourcePostgreSQL:
		return buildPostgreSQLConnectorConfig(plan, resource, config.ConnectLoopbackHost)
	case models.CaptureSourceMySQL:
		return buildMySQLConnectorConfig(plan, resource, config)
	case models.CaptureSourceOracle:
		return buildOracleConnectorConfig(plan, resource, config)
	default:
		return nil, fmt.Errorf("unsupported database connector source type %q", plan.SourceType)
	}
}

func buildPostgreSQLConnectorConfig(plan *CapturePlan, resource *models.CaptureResource, connectLoopbackHost string) (map[string]string, error) {
	if resource.PostgreSQL == nil {
		return nil, fmt.Errorf("PostgreSQL connector config requires provider resources")
	}
	parts := engineplugin.ParseDriverConnInfo(plan.SourceConnInfo, 5432, "")
	host := parts.Host
	if (host == "localhost" || host == "127.0.0.1" || host == "::1") && strings.TrimSpace(connectLoopbackHost) != "" {
		host = strings.TrimSpace(connectLoopbackHost)
	}
	sslMode := strings.TrimSpace(engineplugin.GetString(plan.SourceConnInfo, "sslmode"))
	if sslMode == "" {
		sslMode = "disable"
	}
	return map[string]string{
		"connector.class":                "io.debezium.connector.postgresql.PostgresConnector",
		"tasks.max":                      "1",
		"database.hostname":              host,
		"database.port":                  strconv.Itoa(parts.Port),
		"database.user":                  parts.User,
		"database.password":              parts.Password,
		"database.dbname":                parts.Database,
		"database.sslmode":               sslMode,
		"topic.prefix":                   resource.ConnectorName,
		"plugin.name":                    "pgoutput",
		"slot.name":                      resource.PostgreSQL.SlotName,
		"publication.name":               resource.PostgreSQL.PublicationName,
		"publication.autocreate.mode":    "filtered",
		"slot.drop.on.stop":              "false",
		"table.include.list":             regexp.QuoteMeta(plan.SourceSchema + "." + plan.SourceTable),
		"snapshot.mode":                  "initial",
		"notification.enabled.channels":  "sink",
		"notification.sink.topic.name":   resource.TopicName,
		"decimal.handling.mode":          "string",
		"time.precision.mode":            "connect",
		"tombstones.on.delete":           "false",
		"include.schema.changes":         "false",
		"key.converter":                  "org.apache.kafka.connect.json.JsonConverter",
		"key.converter.schemas.enable":   "false",
		"value.converter":                "org.apache.kafka.connect.json.JsonConverter",
		"value.converter.schemas.enable": "false",
		"transforms":                     "route",
		"transforms.route.type":          "org.apache.kafka.connect.transforms.RegexRouter",
		"transforms.route.regex":         ".*",
		"transforms.route.replacement":   resource.TopicName,
	}, nil
}

func buildMySQLConnectorConfig(plan *CapturePlan, resource *models.CaptureResource, config SupervisorConfig) (map[string]string, error) {
	if resource.MySQL == nil || resource.MySQL.ConnectorServerID == 0 || strings.TrimSpace(resource.MySQL.SchemaHistoryTopicName) == "" {
		return nil, fmt.Errorf("MySQL connector config requires provider resources")
	}
	parts := engineplugin.ParseDriverConnInfo(plan.SourceConnInfo, 3306, "")
	if err := parts.Require("MySQL", "host", "user"); err != nil {
		return nil, err
	}
	host := parts.Host
	if (host == "localhost" || host == "127.0.0.1" || host == "::1") && strings.TrimSpace(config.ConnectLoopbackHost) != "" {
		host = strings.TrimSpace(config.ConnectLoopbackHost)
	}
	bootstrapServers := strings.TrimSpace(config.ConnectBootstrapServers)
	if bootstrapServers == "" {
		return nil, fmt.Errorf("MySQL connector requires Kafka Connect-visible bootstrap servers")
	}
	connectorConfig := map[string]string{
		"connector.class":               "io.debezium.connector.mysql.MySqlConnector",
		"tasks.max":                     "1",
		"database.hostname":             host,
		"database.port":                 strconv.Itoa(parts.Port),
		"database.user":                 parts.User,
		"database.password":             parts.Password,
		"database.server.id":            strconv.FormatUint(uint64(resource.MySQL.ConnectorServerID), 10),
		"database.connectionTimeZone":   "UTC",
		"topic.prefix":                  resource.ConnectorName,
		"database.include.list":         regexp.QuoteMeta(plan.SourceDatabase),
		"table.include.list":            regexp.QuoteMeta(plan.SourceDatabase + "." + plan.SourceTable),
		"snapshot.mode":                 "initial",
		"notification.enabled.channels": "sink",
		"notification.sink.topic.name":  resource.TopicName,
		"decimal.handling.mode":         "string",
		"time.precision.mode":           "connect",
		"binary.handling.mode":          "base64",
		"tombstones.on.delete":          "false",
		"include.schema.changes":        "false",
		"include.query":                 "false",
		"schema.history.internal.kafka.bootstrap.servers":        bootstrapServers,
		"schema.history.internal.kafka.topic":                    resource.MySQL.SchemaHistoryTopicName,
		"schema.history.internal.store.only.captured.tables.ddl": "true",
		"schema.history.internal.skip.unparseable.ddl":           "false",
		"key.converter":                  "org.apache.kafka.connect.json.JsonConverter",
		"key.converter.schemas.enable":   "false",
		"value.converter":                "org.apache.kafka.connect.json.JsonConverter",
		"value.converter.schemas.enable": "false",
		"transforms":                     "route",
		"transforms.route.type":          "org.apache.kafka.connect.transforms.RegexRouter",
		"transforms.route.regex":         ".*",
		"transforms.route.replacement":   resource.TopicName,
	}
	if err := applySchemaHistoryKafkaConfig(connectorConfig, config, "MySQL"); err != nil {
		return nil, err
	}
	return connectorConfig, nil
}

func applySchemaHistoryKafkaConfig(connectorConfig map[string]string, config SupervisorConfig, provider string) error {
	protocol := strings.ToLower(strings.TrimSpace(config.ConnectKafkaSecurityProtocol))
	if protocol == "" {
		protocol = "sasl_plaintext"
	}
	if protocol != "plaintext" && protocol != "ssl" && protocol != "sasl_plaintext" && protocol != "sasl_ssl" {
		return fmt.Errorf("unsupported %s connector Kafka security protocol %q", provider, protocol)
	}
	securityProtocol := strings.ToUpper(protocol)
	for _, role := range []string{"producer", "consumer"} {
		connectorConfig["schema.history.internal."+role+".security.protocol"] = securityProtocol
	}
	if protocol == "sasl_plaintext" || protocol == "sasl_ssl" {
		if strings.TrimSpace(config.ConnectKafkaUsername) == "" || config.ConnectKafkaPassword == "" {
			return fmt.Errorf("%s connector schema history requires Kafka Connect SASL credentials", provider)
		}
		mechanism, loginModule, err := kafkaConnectSASL(config.ConnectKafkaSASLMechanism)
		if err != nil {
			return err
		}
		jaas := loginModule + ` required username="` + escapeJAASValue(config.ConnectKafkaUsername) + `" password="` + escapeJAASValue(config.ConnectKafkaPassword) + `";`
		for _, role := range []string{"producer", "consumer"} {
			prefix := "schema.history.internal." + role + "."
			connectorConfig[prefix+"sasl.mechanism"] = mechanism
			connectorConfig[prefix+"sasl.jaas.config"] = jaas
		}
	}
	if protocol == "ssl" || protocol == "sasl_ssl" {
		caFile := strings.TrimSpace(config.ConnectKafkaTLSCACertFile)
		if caFile != "" {
			pem, err := os.ReadFile(caFile)
			if err != nil {
				return fmt.Errorf("read Kafka Connect schema history CA certificate: %w", err)
			}
			if len(strings.TrimSpace(string(pem))) == 0 {
				return fmt.Errorf("Kafka Connect schema history CA certificate is empty")
			}
			for _, role := range []string{"producer", "consumer"} {
				prefix := "schema.history.internal." + role + "."
				connectorConfig[prefix+"ssl.truststore.type"] = "PEM"
				connectorConfig[prefix+"ssl.truststore.certificates"] = string(pem)
			}
		}
	}
	return nil
}

func kafkaConnectSASL(value string) (string, string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "plain":
		return "PLAIN", "org.apache.kafka.common.security.plain.PlainLoginModule", nil
	case "scram-sha-256":
		return "SCRAM-SHA-256", "org.apache.kafka.common.security.scram.ScramLoginModule", nil
	case "scram-sha-512":
		return "SCRAM-SHA-512", "org.apache.kafka.common.security.scram.ScramLoginModule", nil
	default:
		return "", "", fmt.Errorf("unsupported Kafka Connect SASL mechanism %q", value)
	}
}

func escapeJAASValue(value string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value)
}
