// Modified from github.com/zdebeer99/goexpression
package filter

import (
	"fmt"
	"strconv"
	"wwfc/common"
)

type expression struct {
	ast       *TreeNode
	context   map[string]string
	queryGame string
}

// Eval evaluates a parsed filter AST against context without allocating.
// Bug(zdebeer): functions is eval from right to left instead from left to right.
func Eval(basenode *TreeNode, context map[string]string, queryGame string) (value int64, err error) {
	defer func() {
		if str := recover(); str != nil {
			value = 0
			err = fmt.Errorf("%v", str)
		}
	}()

	return EvalFast(basenode, context, queryGame), nil
}

// EvalFast evaluates a parsed filter AST directly without setting up a per-call defer/recover.
// Callers evaluating many records in a loop can wrap the loop with a single recover if needed.
func EvalFast(basenode *TreeNode, context map[string]string, queryGame string) int64 {
	e := expression{basenode, context, queryGame}
	return e.eval(basenode)
}

func (e expression) eval(basenode *TreeNode) int64 {
	for _, node := range basenode.items {
		switch node.Value.Category() {
		case CatFunction:
			return e.switchFunction(node)

		case CatValue:
			return e.getNumber(node)

		case CatOther:
			return e.switchOther(node)
		}
	}
	panic("eval failed")
}

func (e expression) switchOther(node *TreeNode) int64 {
	switch v1 := node.Value.(type) {
	case *GroupToken:
		if v1.GroupType == "()" {
			return e.eval(node)
		}
	}
	panic("invalid node " + node.String())
}

func (e expression) switchFunction(node *TreeNode) int64 {
	val1 := node.Value.(*OperatorToken)
	switch val1.lowerOp {
	case "=":
		return e.evalEquals(node.Items())
	case "==":
		return e.evalEquals(node.Items())
	case "!=":
		return e.evalNotEquals(node.Items())

	case ">":
		return e.evalMathOperator(e.evalMathGreater, node.Items())
	case "<":
		return e.evalMathOperator(e.evalMathLess, node.Items())
	case ">=":
		return e.evalMathOperator(e.evalMathGreaterOrEqual, node.Items())
	case "<=":
		return e.evalMathOperator(e.evalMathLessOrEqual, node.Items())
	case "+":
		return e.evalMathOperator(e.evalMathPlus, node.Items())
	case "-":
		return e.evalMathOperator(e.evalMathMinus, node.Items())
	case "&":
		return e.evalMathOperator(e.evalMathAnd, node.Items())
	case "|":
		return e.evalMathOperator(e.evalMathOr, node.Items())
	case "^":
		return e.evalMathOperator(e.evalMathXor, node.Items())
	case "<<":
		return e.evalMathOperator(e.evalMathLShift, node.Items())
	case ">>":
		return e.evalMathOperator(e.evalMathRShift, node.Items())

	case "and":
		return e.evalAnd(node.Items())
	case "or":
		return e.evalOr(node.Items())
	case "&&":
		return e.evalAnd(node.Items())
	case "||":
		return e.evalOr(node.Items())

	case "like":
		return e.evalLike(node.Items())

	default:
		panic("function not supported: " + val1.Operator)
	}

}

func (e expression) getString(node *TreeNode) string {
	switch v := node.Value.(type) {
	case *NumberToken:
		return v.str
	case *IdentityToken:
		return e.getValue(v)
	case *OperatorToken:
		return strconv.FormatInt(e.switchFunction(node), 10)
	case *GroupToken:
		if v.GroupType == "()" {
			return strconv.FormatInt(e.eval(node), 10)
		}
		panic("unexpected grouping type: " + node.String())
	case *TextToken:
		return node.Value.(*TextToken).Text

	default:
		panic("unexpected value: " + node.String())
	}
}

func (e expression) evalEquals(args []*TreeNode) int64 {
	cnt := len(args)
	switch {
	case cnt < 2:
		panic("operator missing arguments")
	case cnt == 2:
		if n, ok := args[0].Value.(*IdentityToken); ok {
			if n.Name == "rk" && e.queryGame == "mariokartwii" {
				return e.evalEqualsRK(e.getString(args[1]))
			}
		}

		if e.getString(args[0]) == e.getString(args[1]) {
			return 1
		}
		return 0
	default:
		arg := e.getString(args[0])
		for i := 1; i < cnt; i++ {
			if arg != e.getString(args[i]) {
				return 0
			}
		}
		return 1
	}
}

// Operator override
func (e expression) evalEqualsRK(value string) int64 {
	if common.NormalizeMKWRK(e.context["rk"]) == common.NormalizeMKWRK(value) {
		return 1
	}
	return 0
}

func (e expression) evalNotEquals(args []*TreeNode) int64 {
	cnt := len(args)
	switch {
	case cnt < 2:
		panic("operator missing arguments")
	case cnt == 2:
		if e.getString(args[0]) != e.getString(args[1]) {
			return 1
		}
		return 0
	default:
		arg := e.getString(args[0])
		for i := 1; i < cnt; i++ {
			if arg == e.getString(args[i]) {
				return 0
			}
		}
		return 1
	}
}

func (e expression) evalAnd(args []*TreeNode) int64 {
	cnt := len(args)
	if cnt < 2 {
		panic("operator missing arguments")
	}

	for i := 0; i < cnt; i++ {
		if e.getString(args[i]) == "0" {
			return 0
		}
	}
	return 1
}

func (e expression) evalOr(args []*TreeNode) int64 {
	cnt := len(args)
	if cnt < 2 {
		panic("operator missing arguments")
	}

	for i := 0; i < cnt; i++ {
		if e.getString(args[i]) != "0" {
			return 1
		}
	}
	return 0
}

func (e expression) getNumber(node *TreeNode) int64 {
	switch v := node.Value.(type) {
	case *NumberToken:
		return v.Value
	case *IdentityToken:
		r1 := e.getValue(v)
		return e.toInt64(r1)
	case *OperatorToken:
		return e.switchFunction(node)
	case *GroupToken:
		if v.GroupType == "()" {
			return e.eval(node)
		}
		panic("unexpected grouping type: " + node.String())
	case *TextToken:
		return e.toInt64(node.Value.(*TextToken).Text)

	default:
		panic("unexpected value: " + node.String())
	}
}

func (e expression) evalMathOperator(fn func(int64, int64) int64, args []*TreeNode) int64 {
	cnt := len(args)
	switch {
	case cnt < 2:
		panic("operator missing arguments")
	case cnt == 2:
		if n, ok := args[0].Value.(*IdentityToken); ok {
			// Remove VR search due to the limited player count
			if (n.Name == "ev" || n.Name == "eb") && e.queryGame == "mariokartwii" {
				return 1
			}
		}

		return fn(e.getNumber(args[0]), e.getNumber(args[1]))
	default:
		answ := fn(e.getNumber(args[0]), e.getNumber(args[1]))
		for i := 2; i < cnt; i++ {
			answ = fn(answ, e.getNumber(args[i]))
		}
		return answ
	}
}

func (e expression) evalMathPlus(val1, val2 int64) int64 {
	return val1 + val2
}

func (e expression) evalMathMinus(val1, val2 int64) int64 {
	return val1 - val2
}

func (e expression) evalMathGreater(val1, val2 int64) int64 {
	if val1 > val2 {
		return 1
	}
	return 0
}

func (e expression) evalMathLess(val1, val2 int64) int64 {
	if val1 < val2 {
		return 1
	}
	return 0
}

func (e expression) evalMathGreaterOrEqual(val1, val2 int64) int64 {
	if val1 >= val2 {
		return 1
	}
	return 0
}

func (e expression) evalMathLessOrEqual(val1, val2 int64) int64 {
	if val1 <= val2 {
		return 1
	}
	return 0
}

func (e expression) evalMathAnd(val1, val2 int64) int64 {
	return val1 & val2
}

func (e expression) evalMathOr(val1, val2 int64) int64 {
	return val1 | val2
}

func (e expression) evalMathXor(val1, val2 int64) int64 {
	return val1 ^ val2
}

func (e expression) evalMathLShift(val1, val2 int64) int64 {
	if val2 < 0 {
		panic("negative shift amount")
	}
	return val1 << val2
}

func (e expression) evalMathRShift(val1, val2 int64) int64 {
	if val2 < 0 {
		panic("negative shift amount")
	}
	return val1 >> val2
}

func (e expression) evalLike(args []*TreeNode) int64 {
	cnt := len(args)
	switch {
	case cnt < 2:
		panic("operator missing arguments")
	case cnt == 2:
		return e.evalLikeSingle(args[0], args[1])
	default:
		panic("operator LIKE does not support multiple arguments")
	}
}

func isAllowedLikeChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '%' || c == '\\'
}

// matchSQLLike evaluates a SQL LIKE pattern with '%' (any sequence), '_' (any single char),
// and '\' escapes in O(n*m) worst case without compiling a regex.
func matchSQLLike(str, pattern string) bool {
	// Validate allowed characters in pattern (matching previous behavior).
	for i := 0; i < len(pattern); i++ {
		if !isAllowedLikeChar(pattern[i]) {
			panic("invalid character in LIKE pattern: " + string(pattern[i]))
		}
	}

	s, p := 0, 0
	starP := -1
	starS := 0
	for s < len(str) {
		if p < len(pattern) {
			pc := pattern[p]
			if pc == '\\' && p+1 < len(pattern) {
				if str[s] == pattern[p+1] {
					s++
					p += 2
					continue
				}
			} else if pc == '%' {
				starP = p
				starS = s
				p++
				continue
			} else if pc == '_' || pc == str[s] {
				s++
				p++
				continue
			}
		}
		if starP != -1 {
			p = starP + 1
			starS++
			s = starS
			continue
		}
		return false
	}
	for p < len(pattern) && pattern[p] == '%' {
		p++
	}
	return p == len(pattern)
}

func (e expression) evalLikeSingle(arg1, arg2 *TreeNode) int64 {
	val1 := e.getString(arg1)
	val2 := e.getString(arg2)

	if matchSQLLike(val1, val2) {
		return 1
	}

	return 0
}

// Get a value from the context.
func (e expression) getValue(token *IdentityToken) string {
	return e.context[token.Name]
}

func (e expression) toInt64(value string) int64 {
	val, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		panic(err)
	}

	return val
}
