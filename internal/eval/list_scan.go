package eval

import "github.com/JDK8u341/soli/internal/token"

// Recognize a reduction with one indexed list read, an induction variable
// and an accumulator. The read may be in a simple using slot. Other parameters
// must be loop-invariant. Neither erroring arithmetic nor arbitrary calls can
// move past the read. A tag or bounds miss restarts that iteration in the VM.
type scanExpr func(i, acc, item int64, regs []vmVal) int64
type listScan struct {
	listLoop
	source        int
	index, reduce scanExpr
	slot          bool
	used          []int
}

func (c *vmCompiler) compileScan() *listScan {
	f := c.fn
	if f.needsOwner || f.numParams < 3 || f.numSlots > 1 {
		return nil
	}
	t, ok := f.cd.OutputIR.(*irTernary)
	if !ok {
		return nil
	}
	cond, ok := t.cond.(*irBinary)
	if !ok {
		return nil
	}
	switch cond.op {
	case token.LT, token.LTE, token.GT, token.GTE, token.EQ, token.NEQ:
	default:
		return nil
	}
	p := &listScan{source: -1}
	p.cmp = cond.op
	p.counter = listParam(cond.left)
	p.acc = listParam(t.then)
	body := t.els
	if p.acc < 0 {
		body = t.then
		p.acc = listParam(t.els)
		p.recurseIf = true
	}
	if p.acc < 0 || p.counter < 0 || p.acc == p.counter {
		return nil
	}
	p.bound = listParam(cond.right)
	if p.bound < 0 {
		p.limit, ok = listIntLit(cond.right)
		if !ok {
			return nil
		}
	} else if p.bound == p.counter || p.bound == p.acc {
		return nil
	}
	tr, ok := body.(*irTrigger)
	if !ok {
		return nil
	}
	call, ok := tr.target.(*irDirectDefCall)
	if !ok || call.subCD != f.cd || (call.up != -1 && call.up != 1) || len(call.args) != f.numParams {
		return nil
	}
	for i, a := range call.args {
		if i != p.acc && i != p.counter && listParam(a) != i {
			return nil
		}
	}
	u, ok := call.args[p.counter].(*irBinary)
	if !ok || listParam(u.left) != p.counter || u.op != token.PLUS && u.op != token.MINUS {
		return nil
	}
	p.step, ok = listIntLit(u.right)
	if !ok || p.step == 0 {
		return nil
	}
	if u.op == token.MINUS {
		p.step = -p.step
	}
	p.reduce = p.expr(c, call.args[p.acc], true)
	if p.source < 0 || p.index == nil || p.reduce == nil {
		return nil
	}
	return p
}

func (p *listScan) expr(c *vmCompiler, x fastExpr, allowRead bool) scanExpr {
	if n, ok := literalInt(x); ok {
		return func(i, a, v int64, r []vmVal) int64 { return n }
	}
	if k := listParam(x); k >= 0 {
		if k == p.counter {
			return func(i, a, v int64, r []vmVal) int64 { return i }
		}
		if k == p.acc {
			return func(i, a, v int64, r []vmVal) int64 { return a }
		}
		p.used = append(p.used, k)
		return func(i, a, v int64, r []vmVal) int64 { return r[k].i }
	}
	if t, ok := x.(*irBinary); ok {
		l := p.expr(c, t.left, allowRead)
		r := p.expr(c, t.right, allowRead)
		if l == nil || r == nil {
			return nil
		}
		switch t.op {
		case token.PLUS:
			return func(i, a, v int64, b []vmVal) int64 { return l(i, a, v, b) + r(i, a, v, b) }
		case token.MINUS:
			return func(i, a, v int64, b []vmVal) int64 { return l(i, a, v, b) - r(i, a, v, b) }
		case token.STAR:
			return func(i, a, v int64, b []vmVal) int64 { return l(i, a, v, b) * r(i, a, v, b) }
		case token.BIT_XOR:
			return func(i, a, v int64, b []vmVal) int64 { return l(i, a, v, b) ^ r(i, a, v, b) }
		case token.BIT_AND:
			return func(i, a, v int64, b []vmVal) int64 { return l(i, a, v, b) & r(i, a, v, b) }
		case token.BIT_OR:
			return func(i, a, v int64, b []vmVal) int64 { return l(i, a, v, b) | r(i, a, v, b) }
		}
		return nil
	}
	if !allowRead || p.source >= 0 {
		return nil
	}
	if s, ok := x.(*irDefSlot); ok && s.up == 0 {
		x = c.fn.cd.FastSlotIR[s.slotIdx]
		p.slot = true
	}
	get, ok := x.(*irDirectBuiltinCall)
	if !ok || get.b != c.listPrims["get"] || len(get.args) != 2 {
		return nil
	}
	p.source = listParam(get.args[0])
	if p.source == p.acc || p.source == p.counter {
		return nil
	}
	p.index = p.expr(c, get.args[1], false)
	return func(i, a, v int64, r []vmVal) int64 { return v }
}

func (p *listScan) run(args []vmVal) int {
	xs, ok := args[p.source].obj.(*ListVal)
	if !ok || args[p.counter].tag != vmInt || args[p.acc].tag != vmInt {
		return 0
	}
	for _, k := range p.used {
		if args[k].tag != vmInt {
			return 0
		}
	}
	end := p.limit
	if p.bound >= 0 {
		if args[p.bound].tag != vmInt {
			return 0
		}
		end = args[p.bound].i
	}
	i, a := args[p.counter].i, args[p.acc].i
	n := 0
	for n < 4096 && p.continues(i, end) {
		j := p.index(i, a, 0, args)
		if uint64(j) >= uint64(xs.Len()) {
			break
		}
		v, ok := xs.Get(int(j)).(IntVal)
		if !ok {
			break
		}
		a = p.reduce(i, a, v.V, args)
		i += p.step
		n++
	}
	args[p.counter].i, args[p.acc].i = i, a
	return n
}
