package infer

import (
	"fmt"
	"maps"
	"slices"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
)

func (s *solver) expr(c scope, e ast.Expr) *typ {
	s.depth++
	s.steps++
	s.pos = e.Position()
	if s.depth > 1024 || s.steps > 18000000 {
		s.limit(fmt.Sprintf("expression budget exhausted (%d deep, %d steps, %d types, pass %d)", s.depth, s.steps, len(s.pool), s.pass))
	}
	defer func() { s.depth-- }()
	if len(c.facts) > 0 && c.skip == nil {
		switch e.(type) {
		case *ast.FieldExpr, *ast.TriggerExpr, *ast.CallExpr:
			if v := c.facts[path(e)]; v != nil {
				return v
			}
		}
	}
	switch x := e.(type) {
	case *ast.IntLit:
		return integer
	case *ast.FloatLit:
		return float
	case *ast.BoolLit:
		if x.Value {
			return yes
		}
		return no
	case *ast.StrLit:
		return str
	case *ast.NilLit:
		return nilT
	case *ast.Ident:
		return s.lookup(c, x)
	case *ast.InterpStr:
		for _, part := range x.Parts {
			if part.Expr != nil {
				s.expr(c, part.Expr)
			}
		}
		return str
	case *ast.ListLit:
		var t []*typ
		for _, a := range x.Elems {
			t = append(t, s.expr(c, a))
		}
		if slices.Contains(t, never) {
			return never
		}
		return s.list(s.join(t...))
	case *ast.TupleLit:
		var t []*typ
		for i, a := range x.Elems {
			v := s.expr(c, a)
			// A literal first element commonly discriminates a tuple union.
			if n, ok := a.(*ast.IntLit); ok && i == 0 {
				v = s.intern("Int", fmt.Sprint(n.Value), nil, nil)
			}
			t = append(t, v)
		}
		if slices.Contains(t, never) {
			return never
		}
		return s.regular(x, s.tuple(t...))
	case *ast.FieldExpr:
		return s.field(x.Pos, s.expr(c, x.Object), x.Field)
	case *ast.CallExpr:
		return s.regular(x, s.call(c, x, nil))
	case *ast.TriggerExpr:
		node := s.expr(c, x.Target)
		prev := s.via
		s.via = x
		out := s.trigger(x.Pos, node)
		s.via = prev
		if node.decl == nil && (node.name == "list.push" || node.name == "list.set" || node.name == "list.prepend" || node.name == "concat" || node.name == "list.concat") {
			out = s.regular(x, out)
		}
		return out
	case *ast.PipeExpr:
		left := s.expr(c, x.Left)
		if call, ok := x.Right.(*ast.CallExpr); ok {
			return s.trigger(x.Pos, s.call(c, call, left))
		}
		return s.callback(x.Pos, s.expr(c, x.Right), left)
	case *ast.UnaryExpr:
		v := s.expr(c, x.Right)
		switch x.Op {
		case token.BANG:
			s.expect(x.Pos, "!", v, "Bool")
			return boolean
		case token.TILDE:
			s.expect(x.Pos, "~", v, "Int")
			return integer
		default:
			s.expect(x.Pos, "unary -", v, "Int|Float")
			return s.each(v, func(a *typ) *typ {
				if a.kind == "Int" {
					return integer
				}
				return a
			})
		}
	case *ast.BinaryExpr:
		a := s.expr(c, x.Left)
		if x.Op == token.AND || x.Op == token.OR {
			s.expect(x.Pos, x.Op.String(), a, "Bool")
			if next, ok := s.branch(c, x.Left, x.Op == token.AND); ok {
				s.expect(x.Pos, x.Op.String(), s.expr(next, x.Right), "Bool")
			}
			return boolean
		}
		b := s.expr(c, x.Right)
		if l, ok := x.Left.(*ast.Ident); ok {
			if r, ok := x.Right.(*ast.Ident); ok && l.Name == r.Name && a == b {
				return s.each(a, func(t *typ) *typ { return s.binary(x.Pos, x.Op, t, t) })
			}
		}
		return s.each(a, func(l *typ) *typ {
			return s.each(b, func(r *typ) *typ { return s.binary(x.Pos, x.Op, l, r) })
		})
	case *ast.TernaryExpr:
		test := s.expr(c, x.Cond)
		s.expect(x.Cond.Position(), "conditional", test, "Bool")
		a, b := never, never
		if next, ok := s.branch(c, x.Cond, true); ok {
			a = s.expr(next, x.Then)
		}
		if next, ok := s.branch(c, x.Cond, false); ok {
			b = s.expr(next, x.Else)
		}
		return s.join(a, b)
	}
	s.fail(e.Position(), "unsupported expression %T", e)
	return never
}

func (s *solver) binary(p token.Pos, op token.Type, a, b *typ) *typ {
	symbolic := a.kind == "Symbol" || b.kind == "Symbol"
	switch op {
	case token.EQ, token.NEQ:
		if !symbolic && a.tag() != b.tag() && !(a.numeric() && b.numeric()) && a != nilT && b != nilT {
			s.fail(p, "incompatible equality operands %s and %s (check for missing ':')", a, b)
		}
		return boolean
	case token.GT, token.GTE, token.LT, token.LTE:
		if symbolic {
			s.require(fmt.Sprintf("Comparable(%s, %s)", a, b))
			return boolean
		}
		s.orderable(p, a, b)
		return boolean
	case token.PLUS, token.MINUS, token.STAR, token.SLASH:
		if op == token.PLUS && a == str && b == str {
			return str
		}
		if symbolic {
			label := "Int|Float"
			if op == token.PLUS {
				if a == str || b == str {
					label = "Str"
				} else if !a.numeric() && !b.numeric() {
					label += "|Str"
					s.require(fmt.Sprintf("Add(%s, %s)", a, b))
				}
			}
			s.expect(p, op.String(), a, label)
			s.expect(p, op.String(), b, label)
			if label == "Str" {
				return str
			}
			if a == float || b == float {
				return float
			}
			return s.symbol(fmt.Sprintf("(%s %s %s)", a, op, b))
		}
		if a.numeric() && b.numeric() {
			if a == float || b == float {
				return float
			}
			return integer
		}
	default:
		s.expect(p, op.String(), a, "Int")
		s.expect(p, op.String(), b, "Int")
		return integer
	}
	s.fail(p, "operator %s cannot combine %s and %s", op, a, b)
	return never
}

// Lists and tuples use lexicographic ordering. Check possible pairs without
// traversing shared nested shapes exponentially.
func (s *solver) orderable(p token.Pos, left, right *typ) {
	for _, a := range left.variants() {
		for _, b := range right.variants() {
			if a.kind == "Symbol" || b.kind == "Symbol" {
				s.require(fmt.Sprintf("Comparable(%s, %s)", a, b))
				continue
			}
			pair := [2]*typ{a, b}
			if s.compared[pair] || a.numeric() && b.numeric() {
				continue
			}
			s.compared[pair] = true
			if a.tag() != b.tag() || !slices.Contains([]string{"Bool", "Bytes", "Str", "Tuple", "List"}, a.tag()) {
				s.fail(p, "cannot order %s and %s", a, b)
			}
			for i := 0; i < min(len(a.args), len(b.args)); i++ {
				s.orderable(p, a.args[i], b.args[i])
			}
		}
	}
}

// branch derives facts only for recognized predicates. Applying a field name
// from a shadowed module must not turn it into a trusted type discriminator.
func (s *solver) refine(c scope, e ast.Expr, positive bool) (scope, bool) {
	switch q := e.(type) {
	case *ast.UnaryExpr:
		if q.Op == token.BANG {
			return s.branch(c, q.Right, !positive)
		}
	case *ast.Ident:
		if v := c.facts[q.Name]; v == yes || v == no {
			return c, (v == yes) == positive
		}
		if src := directBinding(c, q); src != nil {
			if cmp, ok := src.(*ast.BinaryExpr); ok && (cmp.Op == token.EQ || cmp.Op == token.NEQ || cmp.Op == token.AND || cmp.Op == token.OR) {
				return s.branch(c, cmp, positive)
			}
			if u, ok := src.(*ast.UnaryExpr); ok && u.Op == token.BANG && triggeredCall(u.Right) != nil {
				return s.branch(c, u.Right, !positive)
			}
			if triggeredCall(src) != nil {
				return s.branch(c, src, positive)
			}
		}
		return s.restrict(c, q, func(t *typ) *typ {
			if t.kind == "Symbol" {
				return t
			}
			if t == boolean {
				if positive {
					return yes
				}
				return no
			}
			if t == yes && positive || t == no && !positive {
				return t
			}
			return never
		})
	case *ast.BinaryExpr:
		if q.Op == token.AND && positive || q.Op == token.OR && !positive {
			left, ok := s.branch(c, q.Left, positive)
			if !ok {
				return c, false
			}
			return s.branch(left, q.Right, positive)
		}
		if q.Op == token.OR && positive || q.Op == token.AND && !positive {
			l, ok := s.branch(c, q.Left, positive)
			mid, more := s.branch(c, q.Left, !positive)
			if !more {
				return l, ok
			}
			r, ok2 := s.branch(mid, q.Right, positive)
			if !ok {
				return r, ok2
			}
			if !ok2 {
				return l, ok
			}
			for k, a := range l.facts {
				if b := r.facts[k]; b != nil && k[0] != '@' {
					c = c.with(k, s.join(a, b))
				}
			}
			return c, true
		}
		if q.Op == token.EQ || q.Op == token.NEQ {
			if q.Op == token.NEQ {
				positive = !positive
			}
			if lit, ok := q.Right.(*ast.IntLit); ok {
				return s.tupleBranch(c, q.Left, lit.Value, positive)
			}
			if _, ok := q.Right.(*ast.NilLit); ok {
				return s.test(c, q.Left, positive, func(t *typ) bool { return t == nilT })
			}
			if lit, ok := q.Right.(*ast.StrLit); ok {
				lhs := q.Left
				if id, ok := lhs.(*ast.Ident); ok {
					lhs = directBinding(c, id)
				}
				if call := triggeredCall(lhs); call != nil && len(call.Args) == 1 && s.isBuiltin(c, call.Callee, "type_of") {
					return s.test(c, call.Args[0], positive, func(t *typ) bool { return t.tag() == lit.Value })
				}
			}
		}
	case *ast.TriggerExpr:
		call := triggeredCall(e)
		if call == nil || len(call.Args) == 0 {
			return c, true
		}
		if path(call.Args[0]) == "" {
			return c, true
		}
		f := s.expr(c, call.Callee)
		if f.kind != "Def" {
			return c, true
		}
		if f.decl == nil && f.name == "is_nil" {
			return s.test(c, call.Args[0], positive, func(t *typ) bool { return t == nilT })
		}
		if f.name == "host.is_cmd" && f.decl != nil && s.library[f.name] == f.decl {
			return s.test(c, call.Args[0], positive, s.isCommand)
		}
		var target *ast.DefDecl
		if f.decl == nil && f.name == "is" && len(call.Args) == 2 {
			target = s.expr(c, call.Args[1]).decl
		} else if f.decl != nil && s.library[f.name] == f.decl {
			name := map[string]string{"result.is_ok": "result.ok", "result.is_err": "result.err", "option.is_some": "option.some", "option.is_none": "option.none"}[f.name]
			target = s.library[name]
		}
		if target != nil {
			return s.test(c, call.Args[0], positive, func(t *typ) bool { return t.decl == target })
		}
		// A one-argument predicate may simply wrap another discriminator.
		// Interpret its branch facts in its own lexical environment. Only
		// facts about the formal parameter can escape to the actual value.
		if d := f.decl; d != nil && len(d.Params) == 1 && d.Result != nil && !s.predicates[d] && !s.template {
			if _, literal := d.Result.(*ast.BoolLit); literal {
				return c, true
			}
			s.predicates[d] = true
			defer delete(s.predicates, d)
			actual := call.Args[0]
			n := s.intern("Node", f.name, d, f.parent, s.expr(c, actual))
			next, ok := s.branch(scope{owner: n}, d.Result, positive)
			if !ok {
				return c, false
			}
			if narrowed := next.facts[d.Params[0]]; narrowed != nil {
				c.facts = maps.Clone(c.facts)
				if c.facts == nil {
					c.facts = map[string]*typ{}
				}
				c.facts[path(actual)] = narrowed
			}
		}
	}
	return c, true
}

func directBinding(c scope, id *ast.Ident) ast.Expr {
	if c.owner == nil || c.owner.decl == nil || c.skip == id {
		return nil
	}
	for _, u := range c.owner.decl.Usings {
		if pat := u.Target.Pattern; pat != nil && !pat.IsTuple && pat.Names[0] == id.Name && sourceIdent(u) == nil {
			return u.Expr
		}
	}
	return nil
}

// Refine all payload fields together for a length or integer-tag test.
func (s *solver) tupleBranch(c scope, e ast.Expr, value int64, positive bool) (scope, bool) {
	if id, ok := e.(*ast.Ident); ok {
		if src := directBinding(c, id); src != nil && triggeredCall(src) != nil {
			e = src
		} else {
			return c, true
		}
	}
	call := triggeredCall(e)
	if call == nil || len(call.Args) == 0 {
		return c, true
	}
	f := s.expr(c, call.Callee)
	if f.kind != "Def" || f.decl != nil {
		return c, true
	}
	switch f.name {
	case "tuple.len", "tuple.first":
	case "tuple.get":
		if len(call.Args) != 2 {
			return c, true
		}
		i, ok := call.Args[1].(*ast.IntLit)
		if !ok || i.Value != 0 {
			return c, true
		}
	default:
		return c, true
	}
	return s.narrow(c, call.Args[0], func(t *typ) *typ {
		if t.kind != "Tuple" {
			return t
		}
		hit := int64(len(t.args)) == value
		if f.name != "tuple.len" {
			if len(t.args) == 0 || t.args[0].kind != "Int" || t.args[0].name == "" {
				return t
			}
			hit = t.args[0].name == fmt.Sprint(value)
		}
		if hit == positive {
			return t
		}
		return never
	})
}

func triggeredCall(e ast.Expr) *ast.CallExpr {
	if t, ok := e.(*ast.TriggerExpr); ok {
		if a, ok := t.Target.(*ast.CallExpr); ok {
			return a
		}
	}
	return nil
}
func (s *solver) isBuiltin(c scope, e ast.Expr, name string) bool {
	t := s.expr(c, e)
	return t.kind == "Def" && t.decl == nil && t.name == name
}
func (s *solver) test(c scope, e ast.Expr, positive bool, test func(*typ) bool) (scope, bool) {
	return s.narrow(c, e, func(t *typ) *typ {
		if t.kind == "Symbol" || test(t) == positive {
			return t
		}
		return never
	})
}
func (s *solver) restrict(c scope, id *ast.Ident, pick func(*typ) *typ) (scope, bool) {
	v := s.each(s.lookup(c, id), pick)
	if v == never {
		return c, false
	}
	c.facts = maps.Clone(c.facts)
	if c.facts == nil {
		c.facts = map[string]*typ{}
	}
	c.facts[id.Name] = v
	if c.owner == nil || c.owner.decl == nil || s.template {
		return c, true
	}
	for _, u := range c.owner.decl.Usings {
		pat := u.Target.Pattern
		if pat == nil || !pat.IsTuple {
			continue
		}
		i := slices.Index(pat.Names, id.Name)
		if i < 0 {
			continue
		}
		// The RHS lives in its declaration environment, not in the branch
		// which consumes the discriminator.
		src := s.expr(scope{owner: c.owner, skip: sourceIdent(u)}, u.Expr)
		for j, name := range pat.Names {
			if j == i {
				continue
			}
			var possible []*typ
			for _, alt := range src.variants() {
				if alt.kind == "Tuple" && len(alt.args) == len(pat.Names) && s.each(alt.args[i], pick) != never {
					possible = append(possible, alt.args[j])
				}
			}
			c.facts[name] = s.join(possible...)
		}
	}
	return c, true
}
