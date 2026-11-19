package workflow

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
	"github.com/expr-lang/expr/vm"
)

// exprOptions is the fixed environment of every workflow expression: names
// resolve against a map, an unknown name is nil, and exists() is the only
// function the engine adds to the library's pure built-ins.
//
// A field of nil is an error in the library, so the engine gives each
// declared delivery, step and role a record whose fields are nil until they
// have a value. exists() treats such an empty record as absent.
func exprOptions() []expr.Option {
	return []expr.Option{
		expr.Env(map[string]any{}),
		expr.AllowUndefinedVariables(),
		expr.Function("exists", func(params ...any) (any, error) {
			if len(params) != 1 {
				return nil, fmt.Errorf("exists takes one argument")
			}
			return !isEmptyRecord(params[0]), nil
		}),
	}
}

// isEmptyRecord reports whether v is nil or a record with no value yet.
func isEmptyRecord(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case map[string]any:
		for _, field := range x {
			if !isEmptyRecord(field) {
				return false
			}
		}
		return true
	}
	return false
}

// Expression is a compiled bare expression, as used by if, while and until.
type Expression struct {
	src  string
	prog *vm.Program
}

// CompileExpr compiles a bare expression.
func CompileExpr(src string) (*Expression, error) {
	prog, err := expr.Compile(src, exprOptions()...)
	if err != nil {
		return nil, fmt.Errorf("expression %q: %w", src, firstLine(err))
	}
	return &Expression{src: src, prog: prog}, nil
}

// Eval runs the expression against env.
func (e *Expression) Eval(env map[string]any) (any, error) {
	out, err := expr.Run(e.prog, env)
	if err != nil {
		return nil, fmt.Errorf("expression %q: %w", e.src, firstLine(err))
	}
	return out, nil
}

// EvalBool evaluates a bare expression as a condition.
func EvalBool(src string, env map[string]any) (bool, error) {
	e, err := CompileExpr(src)
	if err != nil {
		return false, err
	}
	v, err := e.Eval(env)
	if err != nil {
		return false, err
	}
	return Truthy(v), nil
}

// Truthy maps a value to a condition result: nil, false, zero and the empty
// string are false.
func Truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	}
	return true
}

// templatePart is a literal piece of text or one ${{ }} expression.
type templatePart struct {
	text string
	expr string
}

// splitTemplate cuts a string at its ${{ }} markers.
func splitTemplate(s string) ([]templatePart, error) {
	var parts []templatePart
	for {
		i := strings.Index(s, "${{")
		if i < 0 {
			if s != "" {
				parts = append(parts, templatePart{text: s})
			}
			return parts, nil
		}
		if i > 0 {
			parts = append(parts, templatePart{text: s[:i]})
		}
		rest := s[i+3:]
		j := strings.Index(rest, "}}")
		if j < 0 {
			return nil, fmt.Errorf("unclosed ${{ in %q", truncate(s, 60))
		}
		parts = append(parts, templatePart{expr: strings.TrimSpace(rest[:j])})
		s = rest[j+2:]
	}
}

// TemplateExprs returns the expressions inside the ${{ }} markers of s.
func TemplateExprs(s string) ([]string, error) {
	parts, err := splitTemplate(s)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range parts {
		if p.expr != "" {
			out = append(out, p.expr)
		}
	}
	return out, nil
}

// Render evaluates the ${{ }} markers of s. A string that is exactly one
// marker keeps the type of its value; otherwise the result is a string.
func Render(s string, env map[string]any) (any, error) {
	parts, err := splitTemplate(s)
	if err != nil {
		return nil, err
	}
	if len(parts) == 1 && parts[0].expr != "" {
		e, err := CompileExpr(parts[0].expr)
		if err != nil {
			return nil, err
		}
		return e.Eval(env)
	}
	var b strings.Builder
	for _, p := range parts {
		if p.expr == "" {
			b.WriteString(p.text)
			continue
		}
		e, err := CompileExpr(p.expr)
		if err != nil {
			return nil, err
		}
		v, err := e.Eval(env)
		if err != nil {
			return nil, err
		}
		b.WriteString(Stringify(v))
	}
	return b.String(), nil
}

// RenderString is Render with the result converted to text.
func RenderString(s string, env map[string]any) (string, error) {
	v, err := Render(s, env)
	if err != nil {
		return "", err
	}
	return Stringify(v), nil
}

// Stringify formats a value for interpolation. A float with no fraction
// prints as an integer, because run state passes through JSON.
func Stringify(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// Ref is one dotted name that an expression reads, such as steps.work.outcome.
type Ref []string

func (r Ref) String() string { return strings.Join(r, ".") }

// Refs returns the dotted names that a bare expression reads.
func Refs(src string) ([]Ref, error) {
	tree, err := parser.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("expression %q: %w", src, firstLine(err))
	}
	v := &refVisitor{inner: map[ast.Node]bool{}}
	ast.Walk(&tree.Node, v)
	// Walk visits children first, so a chain is recorded innermost first.
	// Keep only the outermost chain of each access.
	var out []Ref
	for _, c := range v.chains {
		if !v.inner[c.node] {
			out = append(out, c.ref)
		}
	}
	return out, nil
}

type refChain struct {
	node ast.Node
	ref  Ref
}

type refVisitor struct {
	chains []refChain
	inner  map[ast.Node]bool
}

func (v *refVisitor) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.IdentifierNode:
		v.chains = append(v.chains, refChain{node: n, ref: Ref{n.Value}})
	case *ast.MemberNode:
		if ref, ok := chainOf(n); ok {
			v.inner[n.Node] = true
			v.chains = append(v.chains, refChain{node: n, ref: ref})
		}
	}
}

// chainOf flattens a.b.c into its names. It fails for computed access.
func chainOf(n ast.Node) (Ref, bool) {
	switch x := n.(type) {
	case *ast.IdentifierNode:
		return Ref{x.Value}, true
	case *ast.MemberNode:
		prop, ok := x.Property.(*ast.StringNode)
		if !ok {
			return nil, false
		}
		base, ok := chainOf(x.Node)
		if !ok {
			return nil, false
		}
		return append(base, prop.Value), true
	}
	return nil, false
}

func firstLine(err error) error {
	s := err.Error()
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return fmt.Errorf("%s", s)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
