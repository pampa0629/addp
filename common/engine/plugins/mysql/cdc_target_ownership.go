package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
)

type cdcColumn struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
}

// Only structured column types and quoted identifiers cross the DEFINER boundary.
func prepareMySQLCDCTarget(ctx context.Context, db *sql.DB, database, table string, opts plugin.PartitionedTableChangeApplyOptions) error {
	keys, err := validateMySQLUpsertOptions(plugin.TableUpsertOptions{Fields: opts.Fields, Keys: opts.Keys})
	if err != nil {
		return err
	}
	keySet := make(map[string]bool, len(keys))
	for _, key := range keys {
		keySet[key] = true
	}
	fields := mysqlWriteFields(append([]datatype.FieldInfo(nil), opts.Fields...))
	columns := make([]cdcColumn, 0, len(fields))
	for i, field := range fields {
		if strings.TrimSpace(field.DefaultExpression) != "" {
			return fmt.Errorf("MySQL CDC does not accept a SQL default expression for %q", field.Name)
		}
		native, err := mysqlSQLTypeForField(field, opts.SpatialInfo)
		if err != nil {
			return err
		}
		fields[i].PrimaryKey = keySet[field.Name]
		fields[i].Nullable = field.Nullable && !fields[i].PrimaryKey
		columns = append(columns, cdcColumn{field.Name, native, fields[i].Nullable})
	}
	var index map[string]string
	spatialField, err := mysqlSpatialIndexField(fields, opts.SpatialInfo)
	if err != nil {
		return err
	}
	if spatialField != nil {
		index = map[string]string{"name": mysqlSpatialIndexName(opts.SpatialInfo.IndexName, spatialField.Name), "column": spatialField.Name}
	}
	columnJSON, _ := json.Marshal(columns)
	keyJSON, _ := json.Marshal(keys)
	indexJSON, _ := json.Marshal(index)
	if _, err := db.ExecContext(ctx, "CALL "+mysqlDialect().QualifiedTable(database, "_addp_transfer_cdc_prepare")+"(?,?,?,?,?,?)", opts.ApplyIdentity, table, string(columnJSON), string(keyJSON), string(indexJSON), opts.RequireTargetAbsent); err != nil {
		return fmt.Errorf("prepare approved MySQL CDC target: %w", err)
	}

	existing, err := mysqlTableColumns(ctx, db, database, table)
	if err != nil {
		return err
	}
	changes, err := mysqlSchemaEvolutionStatements(database, table, fields, opts.SpatialInfo, existing)
	if err != nil {
		return err
	}
	if len(changes) > 0 {
		return fmt.Errorf("MySQL CDC target %s.%s requires an approved additive schema change", database, table)
	}
	return validateMySQLUpsertTarget(ctx, db, database, table, keys)
}

// The metadata lock on the exact permanent relation survives through both the
// business DML and ledger commit. An intervening rename cannot retarget them.
func verifyMySQLCDCWrite(ctx context.Context, tx *sql.Tx, database, table, identity string) error {
	ok, err := lockMySQLInnoDBBaseTable(ctx, tx, database, table)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("MySQL CDC target %s.%s is not the exact persistent InnoDB table", database, table)
	}
	_, err = tx.ExecContext(ctx, "CALL "+mysqlDialect().QualifiedTable(database, "_addp_transfer_cdc_check")+"(?,?)", identity, table)
	return err
}

// ApplyApprovedCDCColumns holds the target's MySQL write lock from the physical
// identity check through the atomic ALTER. The caller owns this dedicated pool.
func ApplyApprovedCDCColumns(ctx context.Context, db *sql.DB, path plugin.EngineCatalogPath, opts plugin.PartitionedTableChangeApplyOptions, approved map[string]bool) error {
	database, table, err := mysqlTablePathParts(path)
	if err != nil {
		return err
	}
	for _, field := range opts.Fields {
		if field.DefaultExpression != "" {
			return fmt.Errorf("CDC schema approval cannot apply a SQL default expression")
		}
	}
	locked, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer locked.Close()
	check, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer check.Close()
	var origin, peer string
	if err := locked.QueryRowContext(ctx, "SELECT @@server_uuid").Scan(&origin); err != nil {
		return err
	}
	if err := check.QueryRowContext(ctx, "SELECT @@server_uuid").Scan(&peer); err != nil {
		return err
	}
	if origin != peer {
		return fmt.Errorf("CDC schema approval connections resolved to different MySQL servers")
	}
	target := mysqlDialect().QualifiedTable(database, table)
	if _, err = locked.ExecContext(ctx, "LOCK TABLES "+target+" WRITE"); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = locked.ExecContext(cleanup, "UNLOCK TABLES")
	}()
	// MySQL only permits explicitly locked tables on the DDL session. The
	// separate session reads the protected dictionary through the definer.
	if _, err = check.ExecContext(ctx, "CALL "+mysqlDialect().QualifiedTable(database, "_addp_transfer_cdc_check")+"(?,?)", opts.ApplyIdentity, table); err != nil {
		return err
	}
	existing, err := mysqlTableColumns(ctx, locked, database, table)
	if err != nil {
		return err
	}
	present := make(map[string]bool, len(existing))
	for _, col := range existing {
		present[col.Name] = true
	}
	for _, field := range opts.Fields {
		if !present[field.Name] && !approved[field.Name] {
			return fmt.Errorf("missing previously mapped MySQL CDC column %q", field.Name)
		}
	}
	additions, err := mysqlSchemaAdditions(opts.Fields, opts.SpatialInfo, existing)
	if err != nil || len(additions) == 0 {
		return err
	}
	_, err = locked.ExecContext(ctx, "ALTER TABLE "+target+" "+strings.Join(additions, ", ")+", ALGORITHM=INSTANT")
	return err
}
