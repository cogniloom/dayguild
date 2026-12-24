package core

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"strconv"
)

// Formula evaluates a small arithmetic language, not Go or JavaScript code.
// Calls, selectors, indexing, allocation and arbitrary execution are impossible.
func Formula(source string, lookup func(string) (float64, error)) (float64, error) {
	if len(source) > 2048 {
		return 0, Bad("Formula is too long.")
	}
	node, e := parser.ParseExpr(source)
	if e != nil {
		return 0, Bad("Formula must be an arithmetic expression.")
	}
	count := 0
	var eval func(ast.Expr) (float64, error)
	eval = func(n ast.Expr) (float64, error) {
		count++
		if count > 128 {
			return 0, Bad("Formula is too complex.")
		}
		switch x := n.(type) {
		case *ast.BasicLit:
			if x.Kind != token.INT && x.Kind != token.FLOAT {
				return 0, Bad("Only numeric literals are allowed.")
			}
			v, e := strconv.ParseFloat(x.Value, 64)
			return v, e
		case *ast.ParenExpr:
			return eval(x.X)
		case *ast.Ident:
			return lookup(x.Name)
		case *ast.UnaryExpr:
			v, e := eval(x.X)
			if e != nil {
				return 0, e
			}
			switch x.Op {
			case token.ADD:
				return v, nil
			case token.SUB:
				return -v, nil
			}
			return 0, Bad("Unsupported unary operator.")
		case *ast.BinaryExpr:
			a, e := eval(x.X)
			if e != nil {
				return 0, e
			}
			b, e := eval(x.Y)
			if e != nil {
				return 0, e
			}
			switch x.Op {
			case token.ADD:
				return a + b, nil
			case token.SUB:
				return a - b, nil
			case token.MUL:
				return a * b, nil
			case token.QUO:
				if b == 0 {
					return 0, Bad("Division by zero.")
				}
				return a / b, nil
			}
			return 0, Bad("Unsupported formula operator.")
		case *ast.CallExpr:
			f, ok := x.Fun.(*ast.Ident)
			if !ok || x.Ellipsis.IsValid() {
				return 0, Bad("Unsupported formula function.")
			}
			args := []float64{}
			for _, n := range x.Args {
				v, e := eval(n)
				if e != nil {
					return 0, e
				}
				args = append(args, v)
			}
			switch f.Name {
			case "min", "max":
				if len(args) != 2 {
					return 0, Bad("min and max need two arguments.")
				}
				if f.Name == "min" {
					return math.Min(args[0], args[1]), nil
				}
				return math.Max(args[0], args[1]), nil
			case "round", "abs", "ceil", "floor":
				if len(args) != 1 {
					return 0, Bad("This function needs one argument.")
				}
				switch f.Name {
				case "round":
					return math.Round(args[0]), nil
				case "abs":
					return math.Abs(args[0]), nil
				case "ceil":
					return math.Ceil(args[0]), nil
				default:
					return math.Floor(args[0]), nil
				}
			}
		}
		return 0, Bad("Unsupported formula syntax.")
	}
	value, e := eval(node)
	if e != nil {
		return 0, e
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, Bad("Formula result is not finite.")
	}
	return value, nil
}

// FormulaVariables validates syntax without evaluating sample values. A valid
// denominator such as (confidence-1) must not be rejected during schema editing.
func FormulaVariables(source string) ([]string, error) {
	if len(source) > 2048 {
		return nil, Bad("Formula is too long.")
	}
	node, err := parser.ParseExpr(source)
	if err != nil {
		return nil, Bad("Formula must be an arithmetic expression.")
	}
	vars := []string{}
	count := 0
	var walk func(ast.Expr) error
	walk = func(n ast.Expr) error {
		count++
		if count > 128 {
			return Bad("Formula is too complex.")
		}
		switch x := n.(type) {
		case *ast.BasicLit:
			if x.Kind != token.INT && x.Kind != token.FLOAT {
				return Bad("Only numeric literals are allowed.")
			}
			_, e := strconv.ParseFloat(x.Value, 64)
			return e
		case *ast.ParenExpr:
			return walk(x.X)
		case *ast.Ident:
			vars = append(vars, x.Name)
			return nil
		case *ast.UnaryExpr:
			if x.Op != token.ADD && x.Op != token.SUB {
				return Bad("Unsupported unary operator.")
			}
			return walk(x.X)
		case *ast.BinaryExpr:
			if x.Op != token.ADD && x.Op != token.SUB && x.Op != token.MUL && x.Op != token.QUO {
				return Bad("Unsupported formula operator.")
			}
			if e := walk(x.X); e != nil {
				return e
			}
			return walk(x.Y)
		case *ast.CallExpr:
			f, ok := x.Fun.(*ast.Ident)
			if !ok || x.Ellipsis.IsValid() {
				return Bad("Unsupported formula function.")
			}
			arity := 0
			switch f.Name {
			case "min", "max":
				arity = 2
			case "round", "abs", "ceil", "floor":
				arity = 1
			default:
				return Bad("Unsupported formula function.")
			}
			if len(x.Args) != arity {
				return Bad("Incorrect formula argument count.")
			}
			for _, a := range x.Args {
				if e := walk(a); e != nil {
					return e
				}
			}
			return nil
		}
		return Bad("Unsupported formula syntax.")
	}
	if e := walk(node); e != nil {
		return nil, e
	}
	return vars, nil
}
func number(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	default:
		return 0
	}
}
func round(v float64) float64              { return math.Round(v*100) / 100 }
func fieldError(id string, e error) string { return fmt.Sprintf("%s: %s", id, e) }
