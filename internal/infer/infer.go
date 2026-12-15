package infer

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
	"github.com/JDK8u341/soli/std"
)

type diagnostic struct{ message string }

func (d diagnostic) Error() string { return d.message }

type key struct {
	node       *typ
	member     string
	refinement string
}
type cell struct {
	value *typ
	pass  int
}
type solver struct {
	files                           map[string]string
	via                             ast.Expr
	sites                           []ast.Expr
	frames                          []*typ
	onStack                         map[*ast.DefDecl]int
	shapes                          map[site]*typ
	recursion                       int
	top                             map[string]*ast.DefDecl
	names                           map[*ast.DefDecl]string
	library                         map[string]*ast.DefDecl
	pool                            map[string]*typ
	cells                           map[key]*cell
	pass, steps, depth, branchDepth int
	changed                         bool
	where                           string
	pos                             token.Pos
	template                        bool
	needs                           []string
	active                          map[key]bool
	templates                       map[key]*typ
	captures                        map[*typ]*typ
	predicates                      map[*ast.DefDecl]bool
	rules                           map[string]implication
	compared                        map[[2]*typ]bool
}

// Infer expects a structurally checked program. No evaluation or runtime state
// is needed, even when the program has a Dialogue entry.
func Infer(prog *ast.Program) ([]string, error) { return analyze(prog, nil) }

// NumericDefs validates exactly like Infer and returns declarations observed
// with scalar numeric arguments. Hints belong to this program and are never
// proofs about future calls. The interpreter still checks live register tags.
func NumericDefs(prog *ast.Program) (map[*ast.DefDecl]bool, error) {
	hints := map[*ast.DefDecl]bool{}
	_, err := analyze(prog, hints)
	if err != nil {
		return nil, err
	}
	return hints, nil
}

func analyze(prog *ast.Program, hints map[*ast.DefDecl]bool) (report []string, err error) {
	defer func() {
		if p := recover(); p != nil {
			if d, ok := p.(diagnostic); ok {
				report = nil
				err = d
				return
			}
			panic(p)
		}
	}()
	defs, err := std.LoadDefs()
	if err != nil {
		return nil, err
	}
	s := &solver{files: map[string]string{}, onStack: map[*ast.DefDecl]int{}, shapes: map[site]*typ{},
		top: map[string]*ast.DefDecl{}, names: map[*ast.DefDecl]string{},
		library: map[string]*ast.DefDecl{}, pool: map[string]*typ{},
		cells: map[key]*cell{}, active: map[key]bool{},
		captures: map[*typ]*typ{}, predicates: map[*ast.DefDecl]bool{},
		rules: map[string]implication{}, compared: map[[2]*typ]bool{},
	}
	var register func(*ast.DefDecl, string, bool)
	register = func(d *ast.DefDecl, name string, lib bool) {
		s.names[d] = name
		if lib {
			s.library[name] = d
		}
		for _, m := range d.Members {
			register(m, name+"."+m.Name, lib)
		}
	}
	for _, d := range defs {
		s.top[d.Name] = d
		register(d, d.Name, true)
	}
	var user []*ast.DefDecl
	var entries []*ast.EntryDecl
	for _, dec := range prog.Decls {
		switch d := dec.(type) {
		case *ast.DefDecl:
			s.top[d.Name] = d
			register(d, d.Name, false)
			s.files[d.Name] = prog.Sources[d]
			user = append(user, d)
		case *ast.EntryDecl:
			entries = append(entries, d)
		}
	}
	// A pass reads the preceding lower bound on a back edge. Re-evaluating all
	// reachable equations also propagates changes through mutual recursion and
	// higher-order edges that were absent in the first pass.
	var outputs []string
	for s.pass = 1; ; s.pass++ {
		if s.pass > 128 {
			s.limit("recursive outputs did not stabilize")
		}
		outputs = nil
		// Recursive product fields can grow between passes.
		clear(s.compared)
		s.changed = false
		for _, e := range entries {
			s.where = "entry " + e.Name
			t := s.expr(scope{}, e.Expr)
			s.dialogue(e.Pos, t, map[*typ]bool{})
			if t.open {
				s.fail(e.Pos, "undischarged constraint in %s", t)
			}
			outputs = append(outputs, fmt.Sprintf("%s : %s", s.where, t))
		}
		if !s.changed {
			break
		}
	}
	var instances []string
	for k, c := range s.cells {
		if c.pass != s.pass || k.member != "" || s.library[k.node.name] == k.node.decl {
			continue
		}
		if hints != nil && len(k.node.args) > 0 && !slices.ContainsFunc(k.node.args, func(a *typ) bool { return !a.numeric() }) {
			hints[k.node.decl] = true
		}
		instances = append(instances, fmt.Sprintf("instance %s → %s", signature(k.node), c.value))
	}
	slices.Sort(instances)
	// Open signatures describe the obligations left to each independent use.
	// Never place their symbolic variables into the closed fixed point.
	s.template = true
	for _, d := range user {
		report = append(report, s.describe(d, nil)...)
	}
	report = append(report, slices.Compact(instances)...)
	return append(report, outputs...), nil
}

func signature(n *typ) string {
	var args []string
	for _, t := range n.args {
		args = append(args, t.String())
	}
	name := n.name
	if p := n.parent; p != nil && p.decl != nil && len(p.args) > 0 {
		name = signature(p) + strings.TrimPrefix(n.name, p.name)
	}
	return name + "(" + strings.Join(args, ", ") + ")"
}
func (s *solver) describe(d *ast.DefDecl, parent *typ) []string {
	s.where = s.names[d]
	s.needs = nil
	s.templates = map[key]*typ{}
	var args []*typ
	for _, p := range d.Params {
		args = append(args, s.symbol(p))
	}
	n := s.intern("Node", s.names[d], d, parent, args...)
	ctx := scope{owner: n}
	for _, v := range d.ParamDefaults {
		if v != nil {
			s.expr(ctx, v)
		}
	}
	out := "no output"
	if d.Result != nil {
		out = s.read(n, "").String()
	}
	// Prefer the facts at a demand site over an unconditional evaluation
	// of a lazy binding. Still check independent, otherwise unused slots.
	visited := map[string]bool{}
	for k := range s.templates {
		if k.node == n {
			visited[k.member] = true
		}
	}
	for _, u := range d.Usings {
		for _, name := range u.TargetNames() {
			if !visited[name] {
				s.read(n, name)
			}
		}
	}
	line := "template " + signature(n) + " → " + out
	if len(s.needs) > 0 {
		line += " where " + strings.Join(s.needs, ", ")
	}
	lines := []string{line}
	for _, m := range d.Members {
		lines = append(lines, s.describe(m, n)...)
	}
	return lines
}
func (s *solver) require(c string) {
	if !s.template {
		s.fail(s.pos, "cannot prove %s", c)
	}
	if !slices.Contains(s.needs, c) {
		s.needs = append(s.needs, c)
	}
}
func (s *solver) fail(pos token.Pos, format string, args ...any) {
	var trace []string
	for i := len(s.frames) - 2; i >= 0 && len(trace) < 6; i-- {
		trace = append(trace, s.frames[i].name)
	}
	root, _, _ := strings.Cut(s.where, ".")
	loc := pos.String()
	if file := s.files[root]; file != "" {
		loc = file + ":" + loc
	}
	msg := fmt.Sprintf("%s in %s: %s", loc, s.where, fmt.Sprintf(format, args...))
	if len(trace) > 0 {
		msg += "\n  from " + strings.Join(trace, " ← ")
	}
	panic(diagnostic{msg})
}
func (s *solver) limit(reason string) {
	s.fail(s.pos, "inference limit: %s (check for polymorphic recursion)", reason)
}

func (s *solver) read(n *typ, member string) *typ {
	return s.readUnder(n, member, nil)
}

// A delayed slot can first be demanded inside an is/!is branch. Facts about
// its owner's names remain valid there, but must not leak to a different use.
func (s *solver) readUnder(n *typ, member string, facts map[string]*typ) *typ {
	k := key{node: n, member: member}
	if len(facts) > 0 {
		var keyText strings.Builder
		for _, name := range slices.Sorted(maps.Keys(facts)) {
			fmt.Fprintf(&keyText, "%s=%d;", name, facts[name].id)
		}
		k.refinement = keyText.String()
	}
	if s.template {
		if t := s.templates[k]; t != nil {
			return t
		}
		if s.active[k] {
			return s.symbol("rec(" + n.name + "." + member + ")")
		}
		s.active[k] = true
		defer delete(s.active, k)
		t := s.body(n, member, facts)
		s.templates[k] = t
		return t
	}
	c := s.cells[k]
	if c == nil {
		c = &cell{value: never}
		s.cells[k] = c
	}
	if c.pass == s.pass {
		return c.value
	}
	c.pass = s.pass
	old := s.where
	s.where = n.name
	if member == "" {
		defer s.pushFrame(n)()
	}
	t := s.body(n, member, facts)
	s.where = old
	if t != c.value {
		t = s.join(c.value, t)
		if c.value != t {
			s.changed = true
			c.value = t
		}
	}
	return c.value
}

func (s *solver) body(n *typ, member string, facts map[string]*typ) *typ {
	ctx := scope{owner: n, facts: facts}
	if member == "" {
		return s.expr(ctx, n.decl.Result)
	}
	var result []*typ
	for _, u := range n.decl.Usings {
		if !slices.Contains(u.TargetNames(), member) {
			continue
		}
		var walk func(*ast.UsingTarget, scope)
		walk = func(t *ast.UsingTarget, c scope) {
			if t == nil {
				return
			}
			if t.Cond != nil {
				cond := s.expr(c, t.Cond)
				s.expect(t.Pos, "using guard", cond, "Bool")
				if b, ok := s.branch(c, t.Cond, true); ok {
					walk(t.ThenTarget, b)
				}
				if b, ok := s.branch(c, t.Cond, false); ok {
					walk(t.ElseTarget, b)
				}
				return
			}
			i := slices.Index(t.Pattern.Names, member)
			if i < 0 {
				return
			}
			c.skip = sourceIdent(u)
			v := s.expr(c, u.Expr)
			if t.Pattern.IsTuple {
				v = s.project(t.Pos, v, i, len(t.Pattern.Names))
			}
			result = append(result, v)
		}
		walk(u.Target, ctx)
	}
	return s.join(result...)
}

func sourceIdent(u *ast.UsingItem) *ast.Ident {
	e := u.Expr
	if x, ok := e.(*ast.TriggerExpr); ok {
		e = x.Target
	}
	if x, ok := e.(*ast.CallExpr); ok {
		e = x.Callee
	}
	if x, ok := e.(*ast.Ident); ok && slices.Contains(u.TargetNames(), x.Name) {
		return x
	}
	return nil
}
func (s *solver) project(p token.Pos, v *typ, i, arity int) *typ {
	return s.each(v, func(a *typ) *typ {
		if a.kind == "Symbol" {
			s.require(fmt.Sprintf("Tuple%d(%s)", arity, a))
			return s.symbol(fmt.Sprintf("%s.%d", a, i))
		}
		if a.kind != "Tuple" || len(a.args) != arity {
			s.fail(p, "expected %d-tuple, got %s", arity, a)
		}
		return a.args[i]
	})
}
