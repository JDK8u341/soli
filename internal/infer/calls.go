package infer

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
)

type scope struct {
	owner *typ
	facts map[string]*typ
	skip  *ast.Ident
}

func data(d *ast.DefDecl) bool {
	return d != nil && len(d.Params) == 0 && len(d.Members) == 0 && len(d.Usings) == 0 && d.Result == nil
}
func (s *solver) reference(d *ast.DefDecl, p *typ) *typ {
	k := "Def"
	if data(d) {
		k = "Node"
	}
	return s.intern(k, s.names[d], d, p)
}
func (s *solver) builtin(name string) *typ { return s.intern("Def", name, nil, nil) }

// A nested definition can outlive its caller. Capture branch refinements
// alongside the lexical parent, without modifying the unrefined instance.
func (s *solver) capture(n *typ, facts map[string]*typ) *typ {
	if len(facts) == 0 || s.template || maps.Equal(n.facts, facts) {
		return n
	}
	keys := slices.Sorted(maps.Keys(facts))
	a := []*typ{n}
	for _, k := range keys {
		a = append(a, facts[k])
	}
	env := s.intern("Environment", strings.Join(keys, ","), nil, nil, a...)
	if existing := s.captures[env]; existing != nil {
		return existing
	}
	copyNode := *n
	copyNode.facts = maps.Clone(facts)
	copyNode.id = env.id
	copyNode.depth = env.depth
	s.captures[env] = &copyNode
	return &copyNode
}
func (s *solver) member(n *typ, name string, skip bool, facts map[string]*typ) *typ {
	if !skip && n.facts[name] != nil {
		return n.facts[name]
	}
	if facts == nil {
		facts = n.facts
	}
	if d := n.decl; d != nil {
		if i := slices.Index(d.Params, name); i >= 0 {
			return n.args[i]
		}
		if !skip {
			for _, u := range d.Usings {
				if slices.Contains(u.TargetNames(), name) {
					return s.readUnder(n, name, facts)
				}
			}
		}
		for _, m := range d.Members {
			if m.Name == name {
				return s.reference(m, s.capture(n, facts))
			}
		}
	}
	if n.decl == nil || s.library[n.name] == n.decl {
		if qualified := n.name + "." + name; native[qualified] != "" {
			return s.builtin(qualified)
		}
	}
	return nil
}
func (s *solver) lookup(c scope, id *ast.Ident) *typ {
	if c.skip != id && c.facts[id.Name] != nil {
		return c.facts[id.Name]
	}
	for p := c.owner; p != nil; p = p.parent {
		var facts map[string]*typ
		if p == c.owner {
			facts = c.facts
		}
		if t := s.member(p, id.Name, c.skip == id && p == c.owner, facts); t != nil {
			return t
		}
		if id.Name == "self" {
			return p
		}
	}
	if d := s.top[id.Name]; d != nil {
		return s.reference(d, nil)
	}
	if native[id.Name] != "" {
		return s.builtin(id.Name)
	}
	s.fail(id.Pos, "undefined identifier %q", id.Name)
	return never
}
func (s *solver) field(p token.Pos, obj *typ, name string) *typ {
	return s.each(obj, func(n *typ) *typ {
		if n.kind == "Symbol" {
			s.require(fmt.Sprintf("HasField(%s, %s)", n, name))
			return s.symbol(n.name + "." + name)
		}
		if n.kind == "Def" && (n.decl != nil && len(n.decl.Params) == 0 || n.decl == nil && native[n.name] == "module") {
			n = s.intern("Node", n.name, n.decl, n.parent)
		}
		if n.kind == "Node" {
			if x := s.member(n, name, false, nil); x != nil {
				return x
			}
		}
		s.fail(p, "%s has no member %q", n, name)
		return never
	})
}

type named struct {
	name  string
	value *typ
}

func (s *solver) invoke(p token.Pos, fn *typ, args []*typ, kw []named) *typ {
	return s.each(fn, func(f *typ) *typ {
		if f.kind == "Symbol" {
			var vals []string
			for _, x := range args {
				vals = append(vals, x.String())
			}
			for _, k := range kw {
				vals = append(vals, k.name+"="+k.value.String())
			}
			v := f.name + "(" + strings.Join(vals, ", ") + ")"
			s.require("Callable(" + v + ")")
			return s.symbol(v)
		}
		d := f.decl
		update := f.kind == "Node" && d != nil && len(args) == 0 && len(kw) > 0
		if !update && f.kind != "Def" {
			if data(d) && len(args) == 0 && len(kw) == 0 {
				return f
			}
			s.fail(p, "cannot call %s", f)
		}
		if d == nil {
			if len(kw) > 0 {
				s.fail(p, "%s does not accept named arguments", f.name)
			}
			s.nativeArgs(p, f.name, args)
			if slices.Contains(args, never) {
				return never
			}
			return s.intern("Node", f.name, nil, f.parent, args...)
		}
		if len(args) > len(d.Params) {
			s.fail(p, "%s expects at most %d arguments, got %d", f.name, len(d.Params), len(args))
		}
		bound := make([]*typ, len(d.Params))
		if update {
			copy(bound, f.args)
		} else {
			copy(bound, args)
		}
		for _, a := range kw {
			i := slices.Index(d.Params, a.name)
			if i < 0 {
				s.fail(p, "%s has no parameter %q", f.name, a.name)
			}
			if i < len(args) {
				s.fail(p, "%s received %q twice", f.name, a.name)
			}
			bound[i] = a.value
		}
		for i, v := range bound {
			if v != nil {
				continue
			}
			if i >= len(d.ParamDefaults) || d.ParamDefaults[i] == nil {
				s.fail(p, "%s needs argument %q", f.name, d.Params[i])
			}
			// Structural checking excludes references to uninitialized arguments.
			tmp := &typ{kind: "Node", decl: d, parent: f.parent, args: bound, name: f.name}
			bound[i] = s.expr(scope{owner: tmp}, d.ParamDefaults[i])
		}
		if slices.Contains(bound, never) {
			return never
		}
		if d == s.library[f.name] && len(bound) > 0 {
			mod, op, _ := strings.Cut(f.name, ".")
			if (mod == "result" || mod == "option") && op != "ok" && op != "err" && op != "some" {
				for _, v := range bound[0].variants() {
					if v.kind == "Symbol" {
						s.require(fmt.Sprintf("%s ∈ %s", v, mod))
						continue
					}
					if v.kind != "Node" || v.decl == nil || s.library[v.name] != v.decl || !strings.HasPrefix(v.name, mod+".") || v.decl.Result != nil {
						s.fail(p, "%s expects a %s constructor, got %s (missing ':'?)", f.name, mod, v)
					}
				}
			}
		}
		// Product records with independent flags otherwise specialize once
		// for every bit mask. Widen to Bool, retaining all field types.
		if (d.Result == nil && len(d.Params) >= 4) || len(d.Params) >= 8 {
			for i, a := range bound {
				if a == yes || a == no {
					bound[i] = boolean
				}
			}
		}
		return s.intern("Node", f.name, d, f.parent, bound...)
	})
}

func (s *solver) trigger(p token.Pos, v *typ) *typ {
	return s.each(v, func(t *typ) *typ {
		if t.kind == "Symbol" {
			s.require("Output(" + t.name + ")")
			return s.symbol(t.name + ":")
		}
		if t.kind == "Def" {
			t = s.invoke(p, t, nil, nil)
			if t == never {
				return never
			}
		}
		if t.kind != "Node" {
			s.fail(p, "cannot trigger %s with ':'", t)
		}
		if t.decl == nil {
			return s.nativeOutput(p, t)
		}
		if t.decl.Result == nil {
			s.fail(p, "%s has no ':' output", t.name)
		}
		if s.template {
			return s.symbol(signature(t) + ":")
		}
		return s.read(t, "")
	})
}
func (s *solver) callback(p token.Pos, f *typ, a ...*typ) *typ {
	return s.trigger(p, s.invoke(p, f, a, nil))
}
func (s *solver) call(c scope, x *ast.CallExpr, first *typ) *typ {
	fn := s.expr(c, x.Callee)
	var a []*typ
	if first != nil {
		a = append(a, first)
	}
	for _, e := range x.Args {
		v := s.expr(c, e)
		// Retain integer tags for small calls and the leading selector of
		// wide workers. Other positions widen to Int, never to an unknown.
		selector := fn.decl != nil && (len(a) == 0 || len(fn.decl.Params) < 8)
		index := fn.kind == "Def" && fn.name == "tuple.get" && len(a) == 1
		if selector || index {
			if i, ok := e.(*ast.IntLit); ok {
				v = s.intern("Int", fmt.Sprint(i.Value), nil, nil)
			}
		}
		a = append(a, v)
	}
	var kw []named
	for _, e := range x.NamedArgs {
		kw = append(kw, named{e.Name, s.expr(c, e.Value)})
	}
	return s.invoke(x.Pos, fn, a, kw)
}
