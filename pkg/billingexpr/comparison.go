package billingexpr

import (
	"maps"
	"slices"
	"time"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
	"github.com/expr-lang/expr/vm"
)

// PriceComparison evaluates unit prices within the tier selected by actual
// usage. A catalog can compare only linear token rates or fixed request prices
// with enumerable tier boundaries.
type PriceComparison struct {
	PromptBounds, ContextBounds, CompletionBounds []float64
	ClockLocation                                 *time.Location
	program                                       *vm.Program
	usedVars                                      map[string]bool
}

// CompilePriceComparison returns nil when a price depends on an unbounded
// request value or cannot be expressed as a set of unit rates.
func CompilePriceComparison(expression string) *PriceComparison {
	entry, err := compileEntryFromCacheByHash(expression, ExprHashString(expression))
	if err != nil {
		return nil
	}
	entry.comparisonOnce.Do(func() {
		version, body := ParseExprVersion(expression)
		tree, err := parser.Parse(body)
		if err != nil {
			return
		}
		comparison := &PriceComparison{program: entry.prog, usedVars: entry.usedVars}
		if comparison.priceDegree(tree.Node) != 1 {
			return
		}
		if len(comparison.PromptBounds)+len(comparison.CompletionBounds) > 0 {
			env := maps.Clone(getCompileEnv(version))
			env["_catalog_p"], env["_catalog_c"] = float64(0), float64(0)
			comparison.program, err = expr.Compile(body, expr.Env(env), expr.Patch(catalogTierQuantities{}), expr.AsFloat64())
			if err != nil {
				return
			}
		}
		entry.comparison = comparison
	})
	return entry.comparison
}

func (price *PriceComparison) Uses(quantity string) bool {
	return price.usedVars[quantity]
}

// Run evaluates one unit with the specified tier quantities and civil time.
// The catalog enumerates local clock values for both prices in the same zone.
func (price *PriceComparison) Run(units, usage TokenParams, at time.Time) (float64, TraceResult, error) {
	units.Len = usage.Len
	return runProgram(price.program, nil, price.usedVars, units, RequestInput{At: at}, &usage)
}

// Within supported predicates, p and c are compared directly to a literal.
// Keep the tier's actual quantities separate from the unit being priced.
type catalogTierQuantities struct{}

func (catalogTierQuantities) Visit(node *ast.Node) {
	comparison, ok := (*node).(*ast.BinaryNode)
	if !ok || !slices.Contains(comparisonOperators, comparison.Operator) {
		return
	}
	for _, operand := range []*ast.Node{&comparison.Left, &comparison.Right} {
		if id, ok := (*operand).(*ast.IdentifierNode); ok && (id.Value == "p" || id.Value == "c") {
			ast.Patch(operand, &ast.IdentifierNode{Value: "_catalog_" + id.Value})
		}
	}
}

var comparisonOperators = []string{"<", "<=", ">", ">=", "==", "!="}

func (price *PriceComparison) condition(node ast.Node) bool {
	switch n := node.(type) {
	case *ast.BoolNode:
		return true
	case *ast.UnaryNode:
		return (n.Operator == "!" || n.Operator == "not") && price.condition(n.Node)
	case *ast.BinaryNode:
		switch n.Operator {
		case "&&", "||", "and", "or":
			return price.condition(n.Left) && price.condition(n.Right)
		}
		if !slices.Contains(comparisonOperators, n.Operator) {
			return false
		}
		variable, bound := n.Left, n.Right
		if _, ok := requestRuleNumber(bound); !ok {
			variable, bound = bound, variable
		}
		value, ok := requestRuleNumber(bound)
		if !ok {
			return false
		}
		switch operand := variable.(type) {
		case *ast.IdentifierNode:
			switch operand.Value {
			case "p":
				price.PromptBounds = append(price.PromptBounds, value)
			case "len":
				price.ContextBounds = append(price.ContextBounds, value)
			case "c":
				price.CompletionBounds = append(price.CompletionBounds, value)
			default:
				return false
			}
			return true
		case *ast.CallNode:
			fn, ok := operand.Callee.(*ast.IdentifierNode)
			if !ok || !slices.Contains([]string{"hour", "minute", "weekday", "month", "day"}, fn.Value) || len(operand.Arguments) != 1 {
				return false
			}
			zone, literal := operand.Arguments[0].(*ast.StringNode)
			if !literal {
				return false
			}
			location := timeInZone(time.Unix(0, 0), zone.Value).Location()
			if price.ClockLocation != nil && price.ClockLocation.String() != location.String() {
				return false
			}
			price.ClockLocation = location
			return true
		}
	}
	return false
}

// Degree 0 is a scalar multiplier, 1 is a linear charge, and -1 cannot be
// represented by component unit prices (for example, c*c or a request probe).
func (price *PriceComparison) priceDegree(node ast.Node) int {
	switch n := node.(type) {
	case *ast.IntegerNode, *ast.FloatNode:
		return 0
	case *ast.IdentifierNode:
		if slices.Contains(chatQuantityVars, n.Value) && n.Value != "len" && n.Value != "image_count" {
			return 1
		}
	case *ast.BinaryNode:
		left, right := price.priceDegree(n.Left), price.priceDegree(n.Right)
		if left < 0 || right < 0 {
			return -1
		}
		switch n.Operator {
		case "+", "-":
			if left == right {
				return left
			}
		case "*":
			if left+right <= 1 {
				return left + right
			}
		case "/":
			if right == 0 {
				return left
			}
		}
	case *ast.ConditionalNode:
		if !price.condition(n.Cond) {
			return -1
		}
		left, right := price.priceDegree(n.Exp1), price.priceDegree(n.Exp2)
		if left == right {
			return left
		}
	case *ast.CallNode:
		fn, ok := n.Callee.(*ast.IdentifierNode)
		if !ok {
			return -1
		}
		// The billing compiler has already validated the fixed amount; verify
		// the argument stays a scalar so dynamic fixed expressions never pass.
		if fn.Value == "fixed" && len(n.Arguments) == 1 && price.priceDegree(n.Arguments[0]) == 0 {
			return 1
		}
		if fn.Value == "tier" && len(n.Arguments) == 2 {
			if _, literal := n.Arguments[0].(*ast.StringNode); literal {
				return price.priceDegree(n.Arguments[1])
			}
		}
	}
	return -1
}
