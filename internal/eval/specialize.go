package eval

import (
	"math"
	"slices"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
)

// Promote a private copy of a function's bytecode. Never rewrite the original
// stream used by the native compiler. Offsets and deoptimization PCs coincide.
func (rt *Runtime) Specialize(hints map[*ast.DefDecl]bool) {
	if len(hints) == 0 {
		return
	}
	var visit func(*compiledDef)
	visit = func(d *compiledDef) {
		if hints[d.Decl] && d.vm != nil {
			rt.promote(d.vm)
		}
		for _, m := range d.NestedDefs {
			visit(m)
		}
	}
	for _, d := range rt.TopDefs {
		visit(d)
	}
}

func (rt *Runtime) promote(fn *vmFunc) {
	if fn.hot != nil {
		return
	}
	fn.hot = fn.code
	if fn.guard = rt.compileGuard(fn); fn.guard != nil {
		rt.Stats.Specialized++
	}
	// One unboxed arithmetic instruction followed by return. Called after
	// argument evaluation and memo lookup, with ordinary publication on success.
	if len(fn.code) == 2 && !fn.needsOwner && fn.numSlots == 0 && !fn.entry {
		x, r := fn.code[0], fn.code[1]
		if r.op == opRet && x.a == r.a && int(x.b) < fn.numParams && int(x.c) < fn.numParams {
			switch x.op {
			case opAdd, opSub, opMul, opAddImm, opSubImm, opBandImm:
				fn.inline = true
				rt.Stats.Specialized++
			}
		}
	}
	// Fuse LOAD_INT, CMP, JUMP_IF_FALSE. On a tag miss execute the original
	// load and fall through to the unchanged comparison (including diagnostics).
	cloned := false
	for pc := 0; pc+2 < len(fn.code); pc++ {
		x, c, j := fn.code[pc], fn.code[pc+1], fn.code[pc+2]
		if x.op != opLoadInt || c.op < opEq || c.op > opGte || j.op != opJmpFalse || j.a != c.a || c.c != x.a || x.a == c.b {
			continue
		}
		if !cloned {
			fn.hot = slices.Clone(fn.code)
			cloned = true
			rt.Stats.Specialized++
		}
		fn.hot[pc].op = opBranchImm
		fn.hot[pc].b = c.b
	}
}

func (rt *Runtime) instructions(fn *vmFunc) []vmInst {
	if fn.hot == nil {
		fn.warm++
		if fn.warm < 64 {
			return fn.code
		}
		rt.promote(fn)
	}
	return fn.hot
}

func intRelation(op vmOp, a, b int64) bool {
	switch op {
	case opEq:
		return a == b
	case opNeq:
		return a != b
	case opLt:
		return a < b
	case opLte:
		return a <= b
	case opGt:
		return a > b
	default:
		return a >= b
	}
}

func inlineInt(x vmInst, args []vmVal) (vmVal, bool) {
	a, b := args[x.b], args[x.c]
	if x.op == opAddImm || x.op == opSubImm || x.op == opBandImm {
		b = vmVal{tag: vmInt, i: int64(x.imm)}
	}
	if a.tag != vmInt || b.tag != vmInt {
		return vmVal{}, false
	}
	switch x.op {
	case opAdd, opAddImm:
		a.i += b.i
	case opSub, opSubImm:
		a.i -= b.i
	case opBandImm:
		a.i &= b.i
	case opMul:
		a.i *= b.i
	default:
		return vmVal{}, false
	}
	return a, true
}

func scalarFloat(v vmVal) float64 {
	if v.tag == vmInt {
		return float64(v.i)
	}
	return math.Float64frombits(uint64(v.i))
}
func floatVM(f float64) vmVal { return vmVal{tag: vmFloat, i: int64(math.Float64bits(f))} }
func numericPair(a, b vmVal) bool {
	return (a.tag == vmInt || a.tag == vmFloat) && (b.tag == vmInt || b.tag == vmFloat)
}

// Do not fold a failing operation. Its error belongs at the demand site,
// which may never execute (for example behind a lazy guard).
func foldConstants(x *irBinary) *irLit {
	l, lok := x.left.(*irLit)
	r, rok := x.right.(*irLit)
	if !lok || !rok {
		return nil
	}
	switch x.op {
	case token.PLUS, token.MINUS, token.STAR, token.SLASH, token.PERCENT:
		if v, err := evalArith(l.val, r.val, x.op, x.pos); err == nil {
			return &irLit{val: v}
		}
	}
	return nil
}
