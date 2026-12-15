package infer

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
)

// Interned types are immutable. Regular products are separate solver-local
// equations with stable identities and monotonically growing fields.
// A declaration and its parent *instance* identify a captured blueprint.
type typ struct {
	regular    bool
	id         int
	kind, name string
	decl       *ast.DefDecl
	parent     *typ
	args       []*typ
	depth      int
	open       bool
	// Facts valid where a nested blueprint was captured.
	facts map[string]*typ
}

var (
	never   = &typ{id: 1, kind: "Never"}
	integer = &typ{id: 2, kind: "Int"}
	float   = &typ{id: 3, kind: "Float"}
	str     = &typ{id: 4, kind: "Str"}
	bytesT  = &typ{id: 5, kind: "Bytes"}
	boolean = &typ{id: 6, kind: "Bool"}
	yes     = &typ{id: 7, kind: "True"}
	no      = &typ{id: 8, kind: "False"}
	nilT    = &typ{id: 9, kind: "Nil"}
	array   = &typ{id: 10, kind: "IArray"}
)

func (t *typ) variants() []*typ {
	if t == never {
		return nil
	}
	if t.kind == "Union" {
		return t.args
	}
	return []*typ{t}
}
func (t *typ) tag() string {
	if t == yes || t == no {
		return "Bool"
	}
	return t.kind
}
func (t *typ) numeric() bool  { return t.kind == "Int" || t == float }
func (t *typ) String() string { budget := 80; return t.render(0, &budget) }
func (t *typ) render(depth int, budget *int) string {
	*budget--
	if depth > 8 || *budget < 0 {
		return "…"
	}
	var parts []string
	for i, a := range t.args {
		if i >= 16 || *budget < 0 {
			parts = append(parts, "…")
			break
		}
		parts = append(parts, a.render(depth+1, budget))
	}
	switch t.kind {
	case "Symbol":
		if len(t.name) > 2048 {
			return fmt.Sprintf("…#%d", t.id)
		}
		return t.name
	case "List":
		return "List<" + parts[0] + ">"
	case "Tuple":
		v := strings.Join(parts, ", ")
		if len(parts) == 1 {
			v += ","
		}
		return "(" + v + ")"
	case "Union":
		slices.Sort(parts)
		return strings.Join(slices.Compact(parts), " | ")
	case "Def":
		return "Def<" + t.name + ">"
	case "Node":
		return "Node<" + t.name + "(" + strings.Join(parts, ", ") + ")>"
	}
	return t.kind
}

func (s *solver) intern(k, name string, d *ast.DefDecl, p *typ, a ...*typ) *typ {
	depth := 0
	open := k == "Symbol"
	key := fmt.Sprintf("%s:%p:%d:%s", k, d, len(name), name)
	var b strings.Builder
	b.WriteString(key)
	part := func(x *typ) {
		b.WriteByte('/')
		if x == nil {
			b.WriteByte('-')
			return
		}
		b.WriteString(strconv.Itoa(x.id))
		open = open || x.open
		depth = max(depth, x.depth+1)
	}
	part(p)
	for _, x := range a {
		part(x)
	}
	if t := s.pool[b.String()]; t != nil {
		return t
	}
	if depth > 48 || len(s.pool) >= 120000 {
		s.limit(fmt.Sprintf("growth at %s %s (depth %d, %d types, pass %d)", k, name, depth, len(s.pool), s.pass))
	}
	t := &typ{id: len(s.pool) + 100, kind: k, name: name, decl: d, parent: p, args: slices.Clone(a), depth: depth, open: open}
	s.pool[b.String()] = t
	return t
}

func (s *solver) symbol(v string) *typ {
	if !s.template {
		s.fail(s.pos, "symbolic type in closed inference")
	}
	return s.intern("Symbol", v, nil, nil)
}
func (s *solver) list(x *typ) *typ      { return s.intern("List", "", nil, nil, x) }
func (s *solver) tuple(xs ...*typ) *typ { return s.intern("Tuple", "", nil, nil, xs...) }
func (t *typ) product() bool {
	d := t.decl
	return t.kind == "Tuple" || t.kind == "Node" && d != nil && d.Result == nil && len(d.Usings) == 0 && len(d.Members) == 0
}
func isTag(a *typ) bool { return a == yes || a == no || a.kind == "Int" && a.name != "" }
func (s *solver) join(xs ...*typ) *typ {
	var v, items []*typ
	for _, x := range xs {
		for _, t := range x.variants() {
			if t.kind == "List" && !t.regular {
				items = append(items, t.args[0])
				continue
			}
			if t == yes || t == no {
				if slices.Contains(v, boolean) {
					continue
				}
				if t == yes && slices.Contains(v, no) || t == no && slices.Contains(v, yes) {
					t = boolean
				}
			}
			if t == boolean {
				v = slices.DeleteFunc(v, func(a *typ) bool { return a == yes || a == no })
			}
			// Join like products fieldwise, retaining distinct discriminator alternatives.
			if !s.template && !t.regular && t.product() {
				for i, old := range v {
					if old == t || old.regular || old.kind != t.kind || old.parent != t.parent || old.decl != t.decl || len(old.args) != len(t.args) {
						continue
					}
					if t.kind == "Tuple" && len(t.args) > 0 && old.args[0] != t.args[0] && (isTag(t.args[0]) || isTag(old.args[0])) {
						continue
					}
					a := slices.Clone(old.args)
					for j, b := range t.args {
						if b != a[j] {
							a[j] = s.join(a[j], b)
						}
					}
					t = s.intern(t.kind, t.name, t.decl, t.parent, a...)
					v[i] = t
					break
				}
			}
			if !slices.Contains(v, t) {
				v = append(v, t)
			}
			if len(v) > 512 {
				sample := map[string]int{}
				for _, u := range v {
					sample[u.kind+u.name]++
				}
				s.limit(fmt.Sprintf("union exceeds 512 alternatives: %v", sample))
			}
		}
	}
	if len(items) > 0 {
		v = append(v, s.list(s.join(items...)))
	}
	if len(v) > 512 {
		s.limit("union exceeds 512 alternatives")
	}
	switch len(v) {
	case 0:
		return never
	case 1:
		return v[0]
	}
	slices.SortFunc(v, func(a, b *typ) int { return a.id - b.id })
	return s.intern("Union", "", nil, nil, v...)
}

func (s *solver) each(t *typ, f func(*typ) *typ) *typ {
	if t == never {
		return never
	}
	if t.kind != "Union" {
		return f(t)
	}
	var xs []*typ
	for _, alt := range t.args {
		xs = append(xs, f(alt))
	}
	return s.join(xs...)
}

func (s *solver) expect(pos token.Pos, op string, t *typ, want string) {
	for _, a := range t.variants() {
		if a.kind == "Symbol" {
			s.require(fmt.Sprintf("%s ∈ %s", a, want))
			continue
		}
		if slices.Contains(strings.Split(want, "|"), a.tag()) {
			continue
		}
		hint := ""
		if a.kind == "Node" || a.kind == "Def" {
			hint = " (check for a missing ':' or use a constructor test)"
		}
		s.fail(pos, "%s expects %s, got %s%s", op, want, a, hint)
	}
}
