package eval

import "github.com/JDK8u341/soli/internal/token"

// A list recursion can be the final stage of a pipeline. Match resolved
// list operations and the recursive edge, not their spelling. A right
// fold may be reassociated only for modular addition and multiplication.
// An explicit accumulator is updated in the original left-to-right order.
func (rt *Runtime) recursiveFold(x fastExpr, p *fusionPlan) (*irDirectDefCall, bool) {
	tr, ok := x.(*irTrigger)
	if !ok {
		return nil, false
	}
	call, ok := tr.target.(*irDirectDefCall)
	if !ok || call.up != -1 || len(call.args) < 1 || len(call.args) > 2 {
		return nil, false
	}
	d := call.subCD
	body, ok := d.OutputIR.(*irTernary)
	list := rt.TopDefs["list"]
	if !ok || list == nil || d.UsesSelf || d.HasDefaults {
		return nil, false
	}
	projection := func(x fastExpr, name string) bool {
		f, arg, rest, _ := fusionCall(plainSlot(d, x))
		return f != nil && f == list.BuiltinNested[name] && len(rest) == 0 && localParam(arg) == 0
	}
	if !projection(body.cond, "is_empty") {
		return nil, false
	}

	var seed int64
	var combine fusedInt
	var rest []Value
	next := body.els
	if len(call.args) == 1 {
		seed, ok = literalInt(body.then)
		b, binary := next.(*irBinary)
		if !ok || !binary || !projection(b.left, "head") {
			return nil, false
		}
		switch b.op {
		case token.PLUS:
			combine = func(a, x int64) int64 { return a + x }
		case token.STAR:
			combine = func(a, x int64) int64 { return a * x }
		default:
			return nil, false
		}
		next = b.right
	} else {
		seed, ok = literalInt(call.args[1])
		if !ok || localParam(body.then) != 1 {
			return nil, false
		}
		rest = []Value{boxInt(seed)}
	}
	trigger, ok := plainSlot(d, next).(*irTrigger)
	if !ok {
		return nil, false
	}
	recur, ok := plainSlot(d, trigger.target).(*irDirectDefCall)
	if !ok || !selfCall(d, recur) || !projection(recur.args[0], "tail") {
		return nil, false
	}
	if len(call.args) == 2 {
		// Translate just the integer expression over acc and head(xs).
		// Substitution is bounded even for cyclic or shared slot aliases.
		budget := inlineBudget
		var lower func(fastExpr) fastExpr
		lower = func(x fastExpr) fastExpr {
			budget--
			if budget < 0 {
				return nil
			}
			x = plainSlot(d, x)
			switch {
			case localParam(x) == 1:
				return &irDefParam{}
			case projection(x, "head"):
				return &irDefParam{idx: 1}
			}
			switch e := x.(type) {
			case *irLit:
				return e
			case *irUnary:
				return &irUnary{op: e.op, right: lower(e.right)}
			case *irBinary:
				return &irBinary{op: e.op, left: lower(e.left), right: lower(e.right)}
			}
			return nil
		}
		combine = integerExpr(lower(recur.args[1]))
		if combine == nil {
			return nil, false
		}
	}
	// A guard miss must run the same def on the original materialized
	// list. In particular its output type may depend on the element type.
	ref := &DefRefVal{Name: d.Decl.Name, Compiled: d}
	fallback := fastBuiltin("$recursiveFold", len(call.args), func(rt *Runtime, args []Value) (Value, error) {
		return rt.callCallback(ref, args, tr.pos)
	})
	p.stages = append(p.stages, fusedStage{op: fallback, args: rest})
	p.reduce, p.seed, p.cross = combine, seed, true
	return call, true
}
