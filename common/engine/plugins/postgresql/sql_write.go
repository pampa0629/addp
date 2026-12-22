package postgresql

import (
	"context"
	"database/sql"

	"github.com/addp/common/engine/plugin"
	pg "github.com/pganalyze/pg_query_go/v6"
	"google.golang.org/protobuf/reflect/protopath"
	"google.golang.org/protobuf/reflect/protorange"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func (*PostgreSQLPlugin) SQLWriteTarget(statement, _ string, id uint) (plugin.EngineCatalogPath, string, error) {
	var empty plugin.EngineCatalogPath
	tree, err := pg.Parse(statement)
	if err != nil || len(tree.Stmts) != 1 {
		return empty, "", plugin.ErrSQLWriteScope
	}
	root := tree.Stmts[0].Stmt
	var target *pg.RangeVar
	var action string
	switch {
	case root.GetUpdateStmt() != nil:
		s := root.GetUpdateStmt()
		if s.WithClause == nil && len(s.FromClause) == 0 && len(s.ReturningList) == 0 {
			target, action = s.Relation, "update"
		}
	case root.GetDeleteStmt() != nil:
		s := root.GetDeleteStmt()
		if s.WithClause == nil && len(s.UsingClause) == 0 && len(s.ReturningList) == 0 {
			target, action = s.Relation, "delete"
		}
	case root.GetInsertStmt() != nil:
		s := root.GetInsertStmt()
		if s.WithClause == nil && s.OnConflictClause == nil && len(s.ReturningList) == 0 && len(s.SelectStmt.GetSelectStmt().GetValuesLists()) > 0 {
			target, action = s.Relation, "insert"
		}
	}
	if target == nil || target.Catalogname != "" || target.Relname == "" {
		return empty, "", plugin.ErrSQLWriteScope
	}
	// Reject nested reads and calls, including expressions nested in VALUES.
	err = protorange.Range(root.ProtoReflect(), func(stack protopath.Values) error {
		m, ok := stack.Index(-1).Value.Interface().(protoreflect.Message)
		if !ok {
			return nil
		}
		switch m.Interface().(type) {
		case *pg.SubLink, *pg.FuncCall, *pg.TypeCast, *pg.RangeFunction:
			return plugin.ErrSQLWriteScope
		}
		return nil
	})
	if err != nil {
		return empty, "", err
	}
	schema := target.Schemaname
	if schema == "" {
		schema = "public"
	}
	return plugin.TabularItemPath(id, "schema", schema, target.Relname), action, nil
}

func (p *PostgreSQLPlugin) LockSQLWrite(ctx context.Context, tx *sql.Tx, path plugin.EngineCatalogPath) error {
	// Keep unqualified names on the same schema used by the resolver.
	if _, err := tx.ExecContext(ctx, "SET LOCAL search_path = pg_catalog, public, pg_temp"); err != nil {
		return err
	}
	w := observePostgresCreationWitness(ctx, tx, path.Segments[1].Name, path.Segments[2].Name, true)
	guard := plugin.CurrentBoundedWrite(ctx)
	if w == nil || guard == nil || !guard.MatchDigest(path, postgresWriteDigest(w)) {
		return plugin.ErrBoundedTargetChanged
	}
	return p.validateTableResultTarget(ctx, tx, int64(w.Relation))
}
