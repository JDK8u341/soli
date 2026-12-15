package eval

import "github.com/JDK8u341/soli/internal/token"

// A hot unary helper can act as a type test or byte classifier. A
// recognized classifier is total for integer input. Generate its lookup
// table once per definition, then use ordinary bytecode outside 0..255.
type vmGuard struct {
	types []string
	set   [4]uint64
}

// Recognize a disjunction of exact type tests on the same parameter.
// Do not walk into further definitions, captures or arbitrary conditions.
func (rt *Runtime) guardTypes(x fastExpr, names *[]string) bool {
	b, ok := x.(*irBinary)
	if !ok {
		return false
	}
	if b.op == token.OR {
		return rt.guardTypes(b.left, names) && rt.guardTypes(b.right, names)
	}
	if b.op != token.EQ {
		return false
	}
	check, ok := b.left.(*irDirectBuiltinCall)
	if !ok || check.b != rt.Builtins["type_of"] || len(check.args) != 1 || localParam(check.args[0]) != 0 {
		return false
	}
	lit, ok := b.right.(*irLit)
	if !ok {
		return false
	}
	s, ok := lit.val.(StrVal)
	if !ok {
		return false
	}
	*names = append(*names, s.V)
	return true
}

func (rt *Runtime) compileGuard(fn *vmFunc) *vmGuard {
	if fn.entry || fn.numParams != 1 || fn.needsOwner || fn.numSlots != 0 || len(fn.code) > 64 || fn.cd == nil {
		return nil
	}
	x := fn.cd.OutputIR
	var types []string
	if rt.guardTypes(x, &types) {
		return &vmGuard{types: types}
	}
	p := rt.predicateExpr(x)
	if p == nil {
		return nil
	}
	var g vmGuard
	for i := range 256 {
		if p(int64(i)) {
			g.set[i>>6] |= 1 << (i & 63)
		}
	}
	return &g
}

func (g *vmGuard) eval(x vmVal) (vmVal, bool) {
	if g.types != nil {
		name := x.typeName()
		for _, s := range g.types {
			if name == s {
				return vmBoolVal(true), true
			}
		}
		return vmBoolVal(false), true
	}
	if x.tag != vmInt || uint64(x.i) > 255 {
		return vmVal{}, false
	}
	return vmBoolVal(g.set[x.i>>6]&(1<<(x.i&63)) != 0), true
}
