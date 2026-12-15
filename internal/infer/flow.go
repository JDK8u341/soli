package infer

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
)

// Paths denote pure expressions in one lexical scope. Unsupported forms
// have no path: they cannot contribute facts to a different expression.
func path(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.IntLit:
		return strconv.FormatInt(x.Value, 10)
	case *ast.StrLit:
		return strconv.Quote(x.Value)
	case *ast.BoolLit:
		return strconv.FormatBool(x.Value)
	case *ast.NilLit:
		return "nil"
	case *ast.FieldExpr:
		if p := path(x.Object); p != "" {
			return p + "." + x.Field
		}
	case *ast.TriggerExpr:
		if p := path(x.Target); p != "" {
			return p + ":"
		}
	case *ast.CallExpr:
		if len(x.NamedArgs) > 0 {
			return ""
		}
		f := path(x.Callee)
		if f == "" {
			return ""
		}
		var b strings.Builder
		b.WriteString(f + "(")
		for _, a := range x.Args {
			p := path(a)
			if p == "" {
				return ""
			}
			b.WriteString(p + ",")
		}
		return b.String() + ")"
	case *ast.BinaryExpr:
		l, r := path(x.Left), path(x.Right)
		if l != "" && r != "" {
			return "(" + l + " " + x.Op.String() + " " + r + ")"
		}
	}
	return ""
}
func (c scope) with(name string, t *typ) scope {
	if name == "" || c.facts[name] == t {
		return c
	}
	c.facts = maps.Clone(c.facts)
	if c.facts == nil {
		c.facts = map[string]*typ{}
	}
	c.facts[name] = t
	return c
}
func (s *solver) narrow(c scope, e ast.Expr, pick func(*typ) *typ) (scope, bool) {
	if id, ok := e.(*ast.Ident); ok {
		return s.restrict(c, id, pick)
	}
	k := path(e)
	if k == "" {
		return c, true
	}
	v := s.each(s.expr(c, e), pick)
	if v == never {
		return c, false
	}
	return c.with(k, v), true
}

type implication struct {
	when     string
	then     ast.Expr
	positive bool
}

func (s *solver) branch(c scope, e ast.Expr, positive bool) (scope, bool) {
	s.branchDepth++
	defer func() { s.branchDepth-- }()
	if s.branchDepth > 512 {
		s.limit("cyclic or deeply nested guard")
	}
	if s.template {
		return s.refine(c, e, positive)
	}
	if q, ok := e.(*ast.UnaryExpr); ok && q.Op == token.BANG {
		return s.branch(c, q.Right, !positive)
	}
	if q, ok := e.(*ast.BoolLit); ok {
		return c, positive == q.Value
	}
	// For example after "bad && !ok ? ... : ...", testing bad
	// again in the else arm proves ok. Keep implications scope-local.
	if q, ok := e.(*ast.BinaryExpr); ok && q.Op == token.AND && !positive {
		if k := path(q.Left); k != "" {
			rule := fmt.Sprintf("@%p", q)
			s.rules[rule] = implication{k, q.Right, positive}
			return c.with(rule, boolean), true
		}
		return c, true
	}
	next, ok := s.refine(c, e, positive)
	if !ok {
		return c, false
	}
	if len(c.facts) == 0 {
		return next, true
	}
	k := path(e)
	for _, key := range slices.Sorted(maps.Keys(c.facts)) {
		if key[0] != '@' {
			continue
		}
		r := s.rules[key]
		if k != r.when || r.positive == positive {
			continue
		}
		next.facts = maps.Clone(next.facts)
		delete(next.facts, key)
		next, ok = s.branch(next, r.then, r.positive)
		if !ok {
			return c, false
		}
	}
	return next, true
}
