package infer

import (
	"slices"
	"strconv"

	"github.com/JDK8u341/soli/internal/ast"
)

// A regular shape names a product at a construction site inside a loop.
// Its fields grow monotonically, even when a field points back into this
// product through another constructor. Consumers are revisited after growth.
// No field is replaced with a top type. Different callers of a shared helper
// get separate equations.
type site struct {
	expr, external ast.Expr
	caller         *ast.DefDecl
	payload        string
	domain         string
	decl           *ast.DefDecl
	kind           string
	tag            *typ
}

func (s *solver) pushFrame(n *typ) func() {
	old := s.recursion
	if s.onStack[n.decl] > 0 {
		s.recursion++
	}
	s.onStack[n.decl]++
	s.frames = append(s.frames, n)
	s.sites = append(s.sites, s.via)
	return func() {
		s.sites = s.sites[:len(s.sites)-1]
		s.frames = s.frames[:len(s.frames)-1]
		s.onStack[n.decl]--
		s.recursion = old
	}
}

// Keep short, non-recursive products exact. Inside a cycle we start
// summarizing nested lists and tuples earlier. A long acyclic call path
// can also be one leg of a cycle crossing a Dialogue continuation.
func (s *solver) regular(e ast.Expr, t *typ) *typ {
	if s.template || len(s.frames) == 0 || t == never || t.open {
		return t
	}
	k := site{expr: e, decl: t.decl, kind: t.kind}
	switch t.kind {
	case "Node":
		if !s.isCommand(t) || t.depth < 8 || !slices.ContainsFunc(t.args, func(a *typ) bool { return slices.ContainsFunc(a.variants(), s.isCommand) }) {
			return t
		}
	case "List":
		if s.recursion == 0 && t.depth < 8 || t.depth < 3 {
			return t
		}
	case "Tuple":
		if s.recursion == 0 && t.depth < 8 || t.depth < 4 {
			return t
		}
		if len(t.args) > 0 && (t.args[0].name != "" || t.args[0] == yes || t.args[0] == no) {
			k.tag = t.args[0]
		}
	default:
		return t
	}
	// A recursive worker may call itself directly or via sibling workers.
	d := s.frames[len(s.frames)-1].decl
	family := s.frames[len(s.frames)-1].parent
	for i := len(s.frames) - 2; i >= 0; i-- {
		f := s.frames[i]
		if f.decl == d {
			continue
		}
		if k.caller == nil {
			k.caller = f.decl
		}
		if f.parent != family || family == nil {
			k.external = s.sites[i+1]
			// Preserve scalar specializations of a generic wrapper around the same worker.
			for _, arg := range f.args {
				switch arg.tag() {
				case "Int", "Float", "Str", "Bool", "Bytes", "IArray":
					k.domain += "/" + arg.tag()
				case "Def":
					k.domain += "/Def." + arg.name
				default:
					k.domain += "/_"
				}
			}
			break
		}
	}
	if t.kind == "List" {
		k.payload = shapeClass(t.args[0], 1)
	}
	if t.kind == "Tuple" && len(t.args) > 0 {
		k.payload = shapeClass(t, 0)
	}
	a := s.shapes[k]
	if a == nil {
		copyT := *t
		copyT.args = slices.Clone(t.args)
		copyT.id = -len(s.shapes) - 1
		copyT.depth = 1
		copyT.regular = true
		a = &copyT
		s.shapes[k] = a
		s.changed = true
		return a
	}
	if a.parent != t.parent || len(a.args) != len(t.args) {
		return t
	}
	for i, v := range t.args {
		if next := s.join(a.args[i], v); next != a.args[i] {
			a.args[i] = next
			s.changed = true
		}
	}
	return a
}

// A shallow partition avoids combining independent key/value domains in
// a generic container. It only selects an equation: the full alternatives
// still participate in each field's join.
func shapeClass(t *typ, depth int) string {
	if t.kind == "Union" && depth >= 0 {
		var other *typ
		for _, a := range t.args {
			if a == nilT {
				continue
			}
			if other != nil {
				return "Union"
			}
			other = a
		}
		if other != nil {
			return "?" + shapeClass(other, depth)
		}
	}
	if t.kind == "Tuple" && depth >= 0 {
		key := strconv.Itoa(len(t.args)) + "("
		for _, a := range t.args {
			key += shapeClass(a, depth-1) + ","
		}
		return key + ")"
	}
	if t.kind == "Node" {
		return t.name
	}
	return t.tag()
}
