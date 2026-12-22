package mysql

import (
	"context"
	"database/sql"
	"strings"

	"github.com/addp/common/engine/plugin"
	"github.com/dolthub/vitess/go/vt/sqlparser"
)

func (*MySQLPlugin) SQLWriteTarget(statement, database string, id uint) (plugin.EngineCatalogPath, string, error) {
	var empty plugin.EngineCatalogPath
	stmt, err := sqlparser.Parse(statement)
	if err != nil || strings.Contains(statement, "/*!") || strings.Contains(statement, "/*+") {
		return empty, "", plugin.ErrSQLWriteScope
	}
	single := func(exprs sqlparser.TableExprs) sqlparser.TableName {
		if len(exprs) == 1 {
			if a, ok := exprs[0].(*sqlparser.AliasedTableExpr); ok {
				if t, ok := a.Expr.(sqlparser.TableName); ok {
					return t
				}
			}
		}
		return sqlparser.TableName{}
	}
	var target sqlparser.TableName
	var action string
	switch s := stmt.(type) {
	case *sqlparser.Insert:
		if _, ok := s.Rows.(*sqlparser.AliasedValues); ok && s.Action == sqlparser.InsertStr && s.With == nil && len(s.OnDup) == 0 && len(s.Returning) == 0 {
			target, action = s.Table, "insert"
		}
	case *sqlparser.Update:
		if s.With == nil && len(s.Returning) == 0 {
			target, action = single(s.TableExprs), "update"
		}
	case *sqlparser.Delete:
		if s.With == nil && len(s.Targets) == 0 && len(s.Returning) == 0 {
			target, action = single(s.TableExprs), "delete"
		}
	}
	if target.Name.IsEmpty() || !target.SchemaQualifier.IsEmpty() || database == "" || !target.DbQualifier.IsEmpty() && target.DbQualifier.String() != database {
		return empty, "", plugin.ErrSQLWriteScope
	}
	err = sqlparser.Walk(func(n sqlparser.SQLNode) (bool, error) {
		switch n.(type) {
		case *sqlparser.Subquery, *sqlparser.FuncExpr:
			return false, plugin.ErrSQLWriteScope
		}
		return true, nil
	}, stmt)
	if err != nil {
		return empty, "", err
	}
	return plugin.TabularItemPath(id, "database", database, target.Name.String()), action, nil
}

func (*MySQLPlugin) LockSQLWrite(ctx context.Context, tx *sql.Tx, path plugin.EngineCatalogPath) error {
	if plugin.CurrentBoundedWrite(ctx) == nil {
		return plugin.ErrBoundedTargetChanged
	}
	var database string
	if err := tx.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&database); err != nil {
		return err
	}
	if database != path.Segments[1].Name {
		return plugin.ErrBoundedTargetChanged
	}
	return lockBoundedMySQL(ctx, tx, path, database, path.Segments[2].Name)
}
