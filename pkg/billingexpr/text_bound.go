package billingexpr

import (
	"math"

	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
)

// TextCostUpperBound bounds a token expression over an evidenced range of
// supplier-billed usage. Each input counter may reach the whole input limit,
// even if a provider's cache counters overlap. Unsupported charges fail closed.
func TextCostUpperBound(expr string, maxInput, maxOutput int) (float64, bool) {
	if maxInput <= 0 || maxOutput <= 0 {
		return 0, false
	}
	_, body := ParseExprVersion(expr)
	tree, err := parser.Parse(body)
	if err != nil {
		return 0, false
	}
	value, ok := textCostBound(tree.Node, float64(maxInput), float64(maxOutput))
	return value, ok && value >= 0 && !math.IsInf(value, 0) && !math.IsNaN(value)
}

func textCostBound(node ast.Node, input, output float64) (float64, bool) {
	if value, ok := requestRuleNumber(node); ok {
		return value, value >= 0
	}
	switch n := node.(type) {
	case *ast.IdentifierNode:
		switch n.Value {
		case "p", "cr", "cc", "cc1h", "len":
			return input, true
		case "c":
			return output, true
		}
	case *ast.CallNode:
		name, ok := n.Callee.(*ast.IdentifierNode)
		if ok && name.Value == "tier" && len(n.Arguments) == 2 {
			return textCostBound(n.Arguments[1], input, output)
		}
	case *ast.BinaryNode:
		if n.Operator != "+" && n.Operator != "*" {
			return 0, false
		}
		a, ok := textCostBound(n.Left, input, output)
		if !ok {
			return 0, false
		}
		b, ok := textCostBound(n.Right, input, output)
		if n.Operator == "+" {
			return a + b, ok
		}
		return a * b, ok
	case *ast.ConditionalNode:
		// Eliminate an unreachable high-context tier only when the entire
		// input range satisfies the actual strict/inclusive comparison.
		if cond, ok := n.Cond.(*ast.BinaryNode); ok {
			id, variable := cond.Left.(*ast.IdentifierNode)
			limit, literal := requestRuleNumber(cond.Right)
			if variable && id.Value == "len" && literal &&
				(cond.Operator == "<" && input < limit || cond.Operator == "<=" && input <= limit) {
				return textCostBound(n.Exp1, input, output)
			}
		}
		a, ok := textCostBound(n.Exp1, input, output)
		if !ok {
			return 0, false
		}
		b, ok := textCostBound(n.Exp2, input, output)
		return math.Max(a, b), ok
	}
	return 0, false
}
