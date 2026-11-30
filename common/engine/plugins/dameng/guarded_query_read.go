package dameng

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"strings"

	"github.com/addp/common/datatype"
	"github.com/addp/common/engine/plugin"
)

var _ plugin.GuardedQueryReadSessionProvider = (*Plugin)(nil)

func (p *Plugin) OpenGuardedQueryReadSession(ctx context.Context, prepared plugin.PreparedQuery, authorize plugin.QueryReadAuthorizer) (plugin.GuardedQueryReadSession, error) {
	if authorize == nil {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	expected, err := prepared.ReadSet(ctx)
	if err != nil {
		return nil, err
	}
	binding, err := plugin.ConsumeSQLPreparedReadSession(prepared, p)
	if err != nil {
		return nil, err
	}
	req := binding.Request
	if expected == nil || !req.Options.ReadOnly || req.Options.Limit != 0 || req.Options.Offset != 0 {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	actual, err := inspectDM8ReadSQL(req.Query, req.EngineID)
	if err != nil || !reflect.DeepEqual(expected, actual.set) {
		return nil, dm8ReadUnresolved("DM8 execution sources differ from the prepared query")
	}
	db, err := p.openDB(binding.ConnectionInfo)
	if err != nil {
		return nil, err
	}
	sessionCtx, cancel := context.WithCancel(ctx)
	var tx *sql.Tx
	var rows *sql.Rows
	opened := false
	defer func() {
		if opened {
			return
		}
		cancel()
		if rows != nil {
			_ = rows.Close()
		}
		if tx != nil {
			_ = tx.Rollback()
		}
		_ = db.Close()
	}()
	tx, err = plugin.BeginControlledReadOnlySQLTransaction(sessionCtx, db, p.SQLDialect(), p.ControlledReadOnlySQLBoundary(), sql.LevelDefault)
	if err != nil {
		return nil, err
	}
	var sensitive int
	if err := tx.QueryRowContext(sessionCtx, "SELECT SF_GET_CASE_SENSITIVE_FLAG()").Scan(&sensitive); err != nil {
		return nil, fmt.Errorf("%w: detect DM8 identifier semantics: %w", plugin.ErrQueryReadSetUnresolved, err)
	}
	if sensitive != 1 {
		return nil, dm8ReadUnresolved("DM8 native identifier semantics are outside the proven scope")
	}
	for _, path := range actual.set.Paths {
		parts := plugin.EngineCatalogPathWithoutRoot(path).Segments
		schema, table := parts[0].Name, parts[1].Name
		beforeLock, err := dm8OrdinaryTableID(sessionCtx, tx, schema, table)
		if err != nil {
			return nil, err
		}
		// Both identifiers came from the restricted ASCII identifier grammar.
		lock := `LOCK TABLE ` + dm8QualifiedTable(schema, table) + ` IN INTENT SHARE MODE NOWAIT`
		if _, err := tx.ExecContext(sessionCtx, lock); err != nil {
			return nil, fmt.Errorf("%w: DM8 source lock: %w", plugin.ErrQueryReadSetUnresolved, err)
		}
		locked, err := dm8OrdinaryTableID(sessionCtx, tx, schema, table)
		if err != nil || locked != beforeLock {
			return nil, dm8ReadUnresolved("DM8 table identity changed before it could be locked")
		}
	}
	if err := authorize(sessionCtx, actual.set.Clone()); err != nil {
		return nil, err
	}
	if err := binding.ValidateExecution(sessionCtx, tx); err != nil {
		return nil, err
	}
	rows, err = tx.QueryContext(sessionCtx, strings.TrimSuffix(strings.TrimSpace(actual.statement), ";"), req.Options.Args...)
	if err != nil {
		return nil, err
	}
	types, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	fields := make([]datatype.FieldInfo, len(types))
	for i, column := range types {
		fields[i] = plugin.SQLResultFieldMapper(commonFieldType)(column)
	}
	cursor, err := plugin.NewSQLTransactionRowsTableReadSession(db, tx, rows, fields)
	if err != nil {
		return nil, err
	}
	opened = true
	return &dm8GuardedRead{TableReadSession: cursor, cancel: cancel, binding: binding, set: actual.set}, nil
}

func dm8OrdinaryTableID(ctx context.Context, tx *sql.Tx, schema, table string) (int64, error) {
	var id int64
	// INFO3 stores the table form in byte 0, distributed-table flags in
	// byte 5, and the materialized-view prebuilt-table flag in bit 57.
	err := tx.QueryRowContext(ctx, `
		SELECT o.OBJECT_ID
		FROM SYS.ALL_OBJECTS o JOIN SYS.VSYSOBJTABLES b ON b.ID = o.OBJECT_ID
		WHERE o.OWNER = ? AND o.OBJECT_NAME = ? AND o.OBJECT_TYPE='TABLE'
		  AND b.SUBTYPE$='UTAB' AND b.VALID='Y'
		  AND BITAND(b.INFO3, ?)=0
		  AND NOT EXISTS (SELECT 1 FROM SYS.ALL_TAB_COLS c
		    WHERE c.OWNER=o.OWNER AND c.TABLE_NAME=o.OBJECT_NAME AND c.VIRTUAL_COLUMN='YES')`, schema, table, int64(1<<57|0xff<<40|0xff)).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("%w: verify DM8 ordinary table: %w", plugin.ErrQueryReadSetUnresolved, err)
	}
	return id, nil
}

type dm8GuardedRead struct {
	plugin.TableReadSession
	cancel  context.CancelFunc
	binding *plugin.SQLPreparedReadSession
	set     *plugin.QueryReadSet
}

func (s *dm8GuardedRead) ReadSet(context.Context) (*plugin.QueryReadSet, error) {
	return s.set.Clone(), nil
}

func (s *dm8GuardedRead) ReadBatch(ctx context.Context, limit int) (*plugin.BatchData, error) {
	stop := context.AfterFunc(ctx, s.cancel)
	defer stop()
	batch, err := s.TableReadSession.ReadBatch(ctx, limit)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return batch, s.binding.FinalizeBatch(batch)
}

func (s *dm8GuardedRead) Close(ctx context.Context) error {
	defer s.cancel()
	return s.TableReadSession.Close(ctx)
}
