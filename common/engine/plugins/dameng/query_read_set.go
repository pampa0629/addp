package dameng

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/addp/common/engine/plugin"
	pg "github.com/pganalyze/pg_query_go/v6"
	"google.golang.org/protobuf/reflect/protoreflect"
)

var (
	dm8ReadIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z_0-9]*$`)
	dm8BindToken      = regexp.MustCompile(`^[=<>+*/%\-]*\?$`)
)

type dm8ReadBinding struct {
	set       *plugin.QueryReadSet
	statement string
}

func dm8ReadUnresolved(reason string) error {
	return fmt.Errorf("%w: %s", plugin.ErrQueryReadSetUnresolved, reason)
}

func (p *Plugin) resolveQueryReadSet(_ context.Context, _ plugin.ConnectionInfo, req plugin.QueryRequest) (*plugin.QueryReadSet, error) {
	if !req.Options.ReadOnly || req.EngineID == 0 {
		return nil, plugin.ErrQueryReadSetUnresolved
	}
	binding, err := inspectDM8ReadSQL(req.Query, req.EngineID)
	if err != nil {
		return nil, err
	}
	return binding.set, nil
}

// Admit only SELECT syntax whose relation binding agrees with DM8's native
// case-sensitive instances. The native statement uses exactly the quoted
// schema/table names that the execution transaction locks.
func inspectDM8ReadSQL(query string, engineID uint) (*dm8ReadBinding, error) {
	if strings.ContainsAny(query, "\\$#`\x00") || strings.Contains(query, "/*") || strings.Contains(query, "--") {
		return nil, dm8ReadUnresolved("unsupported DM8 SQL syntax")
	}
	scan, err := pg.Scan(query)
	if err != nil {
		return nil, dm8ReadUnresolved("cannot scan DM8 SELECT")
	}
	tokens := scan.Tokens
	positions := make(map[int32]int, len(tokens))
	parsedSQL := []byte(query)
	for i, token := range tokens {
		positions[token.Start] = i
		if dm8BindToken.MatchString(query[token.Start:token.End]) {
			// Preserve byte offsets. This placeholder is analyzed as a scalar
			// expression only; execution still uses the original bind syntax.
			parsedSQL[token.End-1] = '0'
		}
	}
	tree, err := pg.Parse(string(parsedSQL))
	if err != nil || len(tree.GetStmts()) != 1 || tree.Stmts[0].Stmt.GetSelectStmt() == nil {
		return nil, dm8ReadUnresolved("expected one supported DM8 SELECT")
	}
	var paths []plugin.EngineCatalogPath
	type relationBinding struct {
		start, end int32
		qualified  string
	}
	var relations []relationBinding
	var walk func(protoreflect.Message) error
	walk = func(msg protoreflect.Message) error {
		switch node := msg.Interface().(type) {
		case *pg.Node, *pg.JoinExpr, *pg.Alias, *pg.ResTarget, *pg.A_Const,
			*pg.A_Star, *pg.BoolExpr, *pg.NullTest, *pg.BooleanTest, *pg.Integer, *pg.Float,
			*pg.Boolean, *pg.String, *pg.List:
		case *pg.SortBy:
			if len(node.UseOp) > 0 {
				return dm8ReadUnresolved("unproven DM8 ordering operator")
			}
		case *pg.SelectStmt:
			if node.IntoClause != nil || node.WithClause != nil || len(node.LockingClause) > 0 ||
				len(node.ValuesLists) > 0 || len(node.WindowClause) > 0 || node.Larg != nil || node.Rarg != nil {
				return dm8ReadUnresolved("DM8 SELECT clause has no source proof")
			}
		case *pg.ColumnRef:
			for _, part := range node.Fields {
				switch strings.ToUpper(part.GetString_().GetSval()) {
				case "NEXTVAL", "CURRVAL":
					return dm8ReadUnresolved("DM8 sequence reference is outside the read boundary")
				}
			}
		case *pg.A_Expr:
			if len(node.Name) != 1 {
				return dm8ReadUnresolved("unproven DM8 expression operator")
			}
			switch node.Name[0].GetString_().GetSval() {
			case "=", "<>", "<", "<=", ">", ">=", "+", "-", "*", "/", "%":
			default:
				return dm8ReadUnresolved("unproven DM8 expression operator")
			}
		case *pg.RangeVar:
			i, ok := positions[node.Location]
			if !ok || node.Catalogname != "" || node.Schemaname == "" || i+2 >= len(tokens) ||
				query[tokens[i+1].Start:tokens[i+1].End] != "." {
				return dm8ReadUnresolved("DM8 table references require explicit schema and name")
			}
			schema := dm8ReadName(query[tokens[i].Start:tokens[i].End])
			table := dm8ReadName(query[tokens[i+2].Start:tokens[i+2].End])
			if schema == "" || table == "" || strings.EqualFold(schema, "SYS") {
				return dm8ReadUnresolved("DM8 business table identity is unproven")
			}
			paths = append(paths, plugin.TabularItemPath(engineID, plugin.EngineCatalogTermSchema, schema, table))
			relations = append(relations, relationBinding{tokens[i].Start, tokens[i+2].End, dm8QualifiedTable(schema, table)})
			return nil
		default:
			return dm8ReadUnresolved("unsupported DM8 SELECT expression or relation")
		}
		var childErr error
		msg.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
			if field.Kind() != protoreflect.MessageKind {
				return true
			}
			if field.IsList() {
				list := value.List()
				for i := 0; i < list.Len() && childErr == nil; i++ {
					childErr = walk(list.Get(i).Message())
				}
			} else {
				childErr = walk(value.Message())
			}
			return childErr == nil
		})
		return childErr
	}
	if err := walk(tree.Stmts[0].Stmt.ProtoReflect()); err != nil {
		return nil, err
	}
	set, err := plugin.NewQueryReadSet(paths...)
	if err != nil {
		return nil, err
	}
	sort.Slice(relations, func(i, j int) bool { return relations[i].start < relations[j].start })
	var statement strings.Builder
	var offset int32
	for _, relation := range relations {
		statement.WriteString(query[offset:relation.start])
		statement.WriteString(relation.qualified)
		offset = relation.end
	}
	statement.WriteString(query[offset:])
	return &dm8ReadBinding{set: set, statement: statement.String()}, nil
}

func dm8ReadName(token string) string {
	if body, quoted := strings.CutPrefix(token, `"`); quoted {
		if name, closed := strings.CutSuffix(body, `"`); closed && dm8ReadIdentifier.MatchString(name) {
			return name
		}
	} else if dm8ReadIdentifier.MatchString(token) {
		return strings.ToUpper(token)
	}
	return ""
}

// The table names are admitted by the restricted identifier grammar.
func dm8QualifiedTable(schema, table string) string {
	return `"` + schema + `"."` + table + `"`
}
