package database

import (
	"fmt"
	"strconv"
	"strings"
	"wwfc/filter"

	"github.com/jackc/pgconn"
)

type expression struct {
	ast   *filter.TreeNode
	query strings.Builder
	conn  *pgconn.PgConn
}

func createSqlFilter(conn *pgconn.PgConn, basenode *filter.TreeNode) (value string, err error) {
	defer func() {
		if str := recover(); str != nil {
			value = ""
			err = fmt.Errorf("%v", str)
		}
	}()

	var e expression
	e.ast = basenode
	e.conn = conn
	e.query.Grow(128)
	e.query.WriteByte('(')
	e.filterAppendRoot(basenode)
	e.query.WriteByte(')')
	return e.query.String(), nil
}

func (e *expression) filterAppendRoot(basenode *filter.TreeNode) {
	for _, node := range basenode.Items() {
		switch node.Value.Category() {
		case filter.CatFunction:
			e.filterSwitchFunction(node)
			return

		case filter.CatValue:
			e.filterAppendNode(node)
			return

		case filter.CatOther:
			e.filterSwitchOther(node)
			return
		}
	}
	panic("eval failed")
}

func (e *expression) filterSwitchOther(node *filter.TreeNode) {
	switch v1 := node.Value.(type) {
	case *filter.GroupToken:
		if v1.GroupType == "()" {
			e.filterAppendRoot(node)
			return
		}
	}
	panic("invalid node " + node.String())
}

func (e *expression) filterSwitchFunction(node *filter.TreeNode) {
	switch v := node.Value.(type) {
	case *filter.OperatorToken:
		e.filterSwitchOperator(node, v)
	case *filter.FuncToken:
		switch strings.ToLower(v.Name) {
		case "substring":
			e.filterAppendFuncSubstring(v)
		default:
			panic("function not supported: " + v.Name)
		}
	default:
		panic("unexpected function type: " + node.String())
	}
}

func (e *expression) filterSwitchOperator(node *filter.TreeNode, val1 *filter.OperatorToken) {
	switch strings.ToLower(val1.Operator) {
	case "=", "!=":
		e.filterAppendOperator(strings.ToLower(val1.Operator), node.Items())

	case ">", "<", ">=", "<=", "+", "-", "&", "|", "^", "<<", ">>":
		e.filterAppendMathOperator(strings.ToLower(val1.Operator), node.Items())

	case "and":
		e.filterAppendAnd(node.Items())
	case "or":
		e.filterAppendOr(node.Items())

	default:
		panic("operator not supported: " + val1.Operator)
	}
}

func (e *expression) filterAppendNode(node *filter.TreeNode) {
	switch v := node.Value.(type) {
	case *filter.NumberToken:
		e.query.WriteByte('\'')
		e.query.WriteString(strconv.FormatInt(v.Value, 10))
		e.query.WriteByte('\'')
	case *filter.IdentityToken:
		e.filterAppendQueryValue(v)
	case *filter.OperatorToken, *filter.FuncToken:
		e.filterSwitchFunction(node)
	case *filter.GroupToken:
		if v.GroupType == "()" {
			e.query.WriteByte('(')
			e.filterAppendRoot(node)
			e.query.WriteByte(')')
			return
		}
		panic("unexpected grouping type '" + v.GroupType + "': " + node.String())
	case *filter.TextToken:
		e.query.WriteByte('(')
		e.query.WriteString(e.filterPushArg(v.Text))
		e.query.WriteString(")::varchar")

	default:
		panic("unexpected value: " + node.String())
	}
}

func (e *expression) filterAppendAnd(args []*filter.TreeNode) {
	cnt := len(args)
	if cnt < 2 {
		panic("operator missing arguments")
	}

	e.query.WriteString("( ")
	e.filterAppendNode(args[0])
	e.query.WriteString(" AND ")
	e.filterAppendNode(args[1])
	e.query.WriteString(" )")
}

func (e *expression) filterAppendOr(args []*filter.TreeNode) {
	cnt := len(args)
	if cnt < 2 {
		panic("operator missing arguments")
	}

	e.query.WriteString("( ")
	e.filterAppendNode(args[0])
	e.query.WriteString(" OR ")
	e.filterAppendNode(args[1])
	e.query.WriteString(" )")
}

func (e *expression) filterAppendOperator(operator string, args []*filter.TreeNode) {
	cnt := len(args)
	if cnt != 2 {
		panic("operator requires exactly 2 arguments")
	}
	e.query.WriteString("( ")
	e.filterAppendNode(args[0])
	e.query.WriteByte(' ')
	e.query.WriteString(operator)
	e.query.WriteByte(' ')
	e.filterAppendNode(args[1])
	e.query.WriteString(" )")
}

func (e *expression) filterAppendMathOperator(operator string, args []*filter.TreeNode) {
	cnt := len(args)
	if cnt != 2 {
		panic("operator requires exactly 2 arguments")
	}
	e.query.WriteString("( (")
	e.filterAppendNode(args[0])
	e.query.WriteString(")::bigint ")
	e.query.WriteString(operator)
	e.query.WriteString(" (")
	e.filterAppendNode(args[1])
	e.query.WriteString(")::bigint )")
}

func (e *expression) filterAppendFuncSubstring(token *filter.FuncToken) {
	if len(token.Arguments) != 3 {
		panic("substring requires exactly 3 arguments")
	}

	e.query.WriteString("SUBSTRING( ")
	e.filterAppendRoot(token.Arguments[0])
	e.query.WriteString(", (")
	e.filterAppendRoot(token.Arguments[1])
	e.query.WriteString(")::bigint, (")
	e.filterAppendRoot(token.Arguments[2])
	e.query.WriteString(")::bigint )")
}

// Get a value from the record
func (e *expression) filterAppendQueryValue(token *filter.IdentityToken) {
	if token.Name == "ownerid" {
		e.query.WriteString("(owner_id)")
		return
	}
	if token.Name == "recordid" {
		e.query.WriteString("(record_id)")
		return
	}
	if token.Name == "gameid" {
		e.query.WriteString("(game_id)")
		return
	}
	if token.Name == "tableid" {
		e.query.WriteString("(table_id)")
		return
	}

	e.query.WriteString("COALESCE(fields->")
	e.query.WriteString(e.filterPushArg(token.Name))
	e.query.WriteString("->>'value', '0')")
}

func (e *expression) filterPushArg(arg string) string {
	// This is scary!!!
	if e.conn == nil {
		return `'` + strings.ReplaceAll(arg, "'", "''") + `'`
	}

	str, err := e.conn.EscapeString(arg)
	if err != nil {
		panic(err)
	}
	return `'` + str + `'`
}
