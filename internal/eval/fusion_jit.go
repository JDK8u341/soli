package eval

import "github.com/JDK8u341/soli/internal/token"

// fusedNumericLoop builds private bytecode for the native compiler. Only
// the guard and one recursive edge are visible to it. A side exit always
// re-enters the original VM at pc=0, including for a failing return branch.
func (rt *Runtime) fusedNumericLoop(fn *vmFunc) *vmFunc {
	d, n := fn.cd, fn.numParams
	if fn.entry || fn.needsOwner || n < 1 || n > jitMaxArgs || d == nil || d.producer != nil {
		return nil
	}
	t, ok := d.OutputIR.(*irTernary)
	if !ok {
		return nil
	}
	// Match exactly the opTailSelf case in compileTrigger. An explicit
	// singleton parent (up == -2) is instead an opTailCallVM.
	tail := func(x fastExpr) *irDirectDefCall {
		if tr, ok := x.(*irTrigger); ok {
			if c, ok := tr.target.(*irDirectDefCall); ok && c.subCD == d && (c.up == -1 || c.up == 1) && len(c.args) == n {
				return c
			}
		}
		return nil
	}
	yes, no := tail(t.then), tail(t.els)
	if (yes == nil) == (no == nil) {
		return nil
	}
	call := yes
	if call == nil {
		call = no
	}

	// Keep one substitution scope across the guard and all arguments.
	// A slot referenced twice, including through another slot, must keep
	// its ordinary call-by-need behavior. Each helper gets its own scope.
	var params [jitMaxArgs]fastExpr
	var uses [jitMaxArgs]int
	for i := range n {
		params[i] = &irDefParam{idx: i}
	}
	in := fusionInline{remaining: inlineBudget, scalar: true}
	s := inlineScope{fusionInline: &in, def: d, args: params[:n], uses: uses[:n]}
	guard, ok := s.copy(t.cond).(*irBinary)
	if !ok || !jitInteger(guard.left) || !jitInteger(guard.right) {
		return nil
	}
	switch guard.op {
	case token.EQ, token.NEQ, token.LT, token.LTE, token.GT, token.GTE:
	default:
		return nil
	}
	next := *call
	next.args = s.list(call.args)
	if s.failed || (s.slots == 0 && in.calls == 0) {
		return nil
	}
	for _, arg := range next.args {
		if !jitInteger(arg) {
			return nil
		}
	}

	loop := &irTernary{cond: guard, then: &irTrigger{target: &next}, els: &irLit{val: nilVal}}
	if yes == nil {
		loop.then, loop.els = loop.els, loop.then
	}
	shadow := &vmFunc{cd: d, numParams: n}
	c := vmCompiler{rt: rt, fn: shadow, nextReg: n, maxReg: n}
	dst := c.allocReg()
	c.compileExpr(loop, dst, true)
	if c.failed {
		return nil
	}
	c.emit(vmInst{op: opRet, a: uint16(dst)}, d.Decl.Pos)
	shadow.numRegs = c.maxReg
	return shadow
}

// Check totality on the substituted IR, before VM constant folding. All
// parameter leaves have been rebound to the guarded integer arguments.
func jitInteger(e fastExpr) bool {
	switch x := e.(type) {
	case *irDefParam:
		return x.up == 0
	case *irLit:
		_, ok := x.val.(IntVal)
		return ok
	case *irUnary:
		return (x.op == token.MINUS || x.op == token.TILDE) && jitInteger(x.right)
	case *irBinary:
		switch x.op {
		case token.PLUS, token.MINUS, token.STAR, token.BIT_AND, token.BIT_OR, token.BIT_XOR:
			return jitInteger(x.left) && jitInteger(x.right)
		case token.SHL, token.SHR, token.USHR:
			n, ok := literalInt(x.right)
			return ok && n >= 0 && n < 64 && jitInteger(x.left)
		}
	}
	return false
}
