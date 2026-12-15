package eval

import "github.com/JDK8u341/soli/internal/token"

// Recognize a reduction with one indexed list or byte read, an induction variable
// and an accumulator. The read may be in a simple using slot. Other parameters
// must be loop-invariant. Neither erroring arithmetic nor arbitrary calls can
// move past the read. A tag or bounds miss restarts that iteration in the VM.
type scanExpr func(i, acc, item int64, regs []vmVal) int64
type listScan struct {
	listLoop
	source        int
	index, reduce scanExpr
	linear, mask  scanExpr
	slot, bytes   bool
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
	if p.counter < 0 {
		return nil
	}
	// The exit may apply a final transformation, even one that fails.
	// Run it in ordinary bytecode after the last successful back edge.
	backEdge := func(e fastExpr) *irDirectDefCall {
		tr, ok := e.(*irTrigger)
		if !ok {
			return nil
		}
		call, ok := tr.target.(*irDirectDefCall)
		if !ok || call.subCD != f.cd || (call.up != -1 && call.up != 1) || len(call.args) != f.numParams {
			return nil
		}
		return call
	}
	call := backEdge(t.els)
	if call == nil {
		call = backEdge(t.then)
		if call == nil {
			return nil
		}
		p.recurseIf = true
	}
	p.acc = -1
	for i, a := range call.args {
		if i != p.counter && listParam(a) != i {
			if p.acc >= 0 {
				return nil
			}
			p.acc = i
		}
	}
	if p.acc < 0 {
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
	if direct := p.directReduction(call.args[p.acc]); direct != nil {
		p.reduce = direct
	}
	return p
}

// A small arithmetic expression on the three loop values needs no
// per-operand callback. This lowering runs only after expr has checked
// arities and types of operations and found exactly one list read.
func (p *listScan) directReduction(e fastExpr) scanExpr {
	mask := int64(-1)
	if b, ok := e.(*irBinary); ok && b.op == token.BIT_AND {
		if n, ok := literalInt(b.right); ok {
			mask = n
			e = b.left
		}
	}
	b, ok := e.(*irBinary)
	if !ok {
		return nil
	}
	operand := func(x fastExpr) int {
		switch listParam(x) {
		case p.counter:
			return 0
		case p.acc:
			return 1
		}
		switch x.(type) {
		case *irDefSlot, *irDirectBuiltinCall:
			return 2
		}
		return -1
	}
	var outer token.Type
	var last int
	if left, ok := b.left.(*irBinary); ok {
		last = operand(b.right)
		outer = b.op
		b = left
	}
	l, r := operand(b.left), operand(b.right)
	if l < 0 || r < 0 || last < 0 {
		return nil
	}
	op := b.op
	// The accumulator and the item are already in registers in this order.
	// Avoid spilling and reloading the three operands for a left fold.
	if l == 1 && r == 2 && (outer == 0 || last == 0) {
		return func(i, a, v int64, _ []vmVal) int64 {
			x := scanApply(op, a, v)
			if outer != 0 {
				x = scanApply(outer, x, i)
			}
			return x & mask
		}
	}
	return func(i, a, v int64, _ []vmVal) int64 {
		inputs := [3]int64{i, a, v}
		x := scanApply(op, inputs[l], inputs[r])
		if outer != 0 {
			x = scanApply(outer, x, inputs[last])
		}
		return x & mask
	}
}

func scanApply(op token.Type, a, b int64) int64 {
	switch op {
	case token.PLUS:
		return a + b
	case token.MINUS:
		return a - b
	case token.STAR:
		return a * b
	case token.BIT_AND:
		return a & b
	case token.BIT_OR:
		return a | b
	case token.BIT_XOR:
		return a ^ b
	}
	panic("invalid scan operation")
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
		switch op := t.op; op {
		case token.PLUS, token.MINUS, token.STAR, token.BIT_XOR, token.BIT_AND, token.BIT_OR:
			return func(i, a, v int64, b []vmVal) int64 { return scanApply(op, l(i, a, v, b), r(i, a, v, b)) }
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
	if !ok || len(get.args) != 2 {
		return nil
	}
	p.bytes = c.isFastBuiltin(get.b, c.bytesMod, "get")
	if !p.bytes && get.b != c.listPrims["get"] {
		return nil
	}
	p.source = listParam(get.args[0])
	if p.source < 0 || p.source == p.acc || p.source == p.counter {
		return nil
	}
	key := get.args[1]
	p.index = p.expr(c, key, false)
	if p.index == nil {
		return nil
	}
	if p.indexDegree(key) >= 0 {
		p.linear = p.index
	} else if m, ok := key.(*irBinary); ok && m.op == token.BIT_AND {
		// Wrap an affine progression with a loop-invariant bit mask.
		x, mask := m.left, m.right
		if p.indexDegree(x) == 0 {
			x, mask = mask, x
		}
		if p.indexDegree(x) == 1 && p.indexDegree(mask) == 0 {
			p.linear = p.expr(c, x, false)
			p.mask = p.expr(c, mask, false)
		}
	}
	return func(i, a, v int64, r []vmVal) int64 { return v }
}

// Classify a validated index as invariant (0), affine in the induction
// variable (1) or general (-1). Never assume the accumulator is invariant.
func (p *listScan) indexDegree(x fastExpr) int {
	if _, ok := literalInt(x); ok {
		return 0
	}
	if k := listParam(x); k >= 0 {
		if k == p.counter {
			return 1
		}
		if k != p.acc {
			return 0
		}
	}
	if t, ok := x.(*irBinary); ok {
		a, b := p.indexDegree(t.left), p.indexDegree(t.right)
		if a < 0 || b < 0 {
			return -1
		}
		if a == 0 && b == 0 {
			return 0
		}
		if t.op == token.PLUS || t.op == token.MINUS || t.op == token.STAR && a+b == 1 {
			return 1
		}
	}
	return -1
}

func (p *listScan) run(args []vmVal) int {
	if args[p.counter].tag != vmInt || args[p.acc].tag != vmInt {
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
	if p.bytes {
		b, ok := args[p.source].obj.(*BytesVal)
		if !ok {
			return 0
		}
		data := b.Bytes()
		for n < 4096 && p.continues(i, end) {
			j := p.index(i, a, 0, args)
			if uint64(j) >= uint64(len(data)) {
				break
			}
			a = p.reduce(i, a, int64(data[j]), args)
			i += p.step
			n++
		}
		args[p.counter].i, args[p.acc].i = i, a
		return n
	}
	xs, ok := args[p.source].obj.(*ListVal)
	if !ok {
		return 0
	}
	size := uint64(xs.Len())
	if xs.packedInts() {
		data := xs.root.(*intPages)
		if p.linear != nil {
			mask := int64(-1)
			if p.mask != nil {
				mask = p.mask(i, a, 0, args)
			}
			// Evaluating a validated affine polynomial at two consecutive
			// counters gives its exact stride, including signed wraparound.
			pos := p.linear(i, a, 0, args)
			step := p.linear(i+p.step, a, 0, args) - pos
			for n < 4096 && p.continues(i, end) {
				j := pos & mask
				if uint64(j) >= size {
					break
				}
				a = p.reduce(i, a, data.get(int(j)), args)
				pos += step
				i += p.step
				n++
			}
			args[p.counter].i, args[p.acc].i = i, a
			return n
		}
		for n < 4096 && p.continues(i, end) {
			j := p.index(i, a, 0, args)
			if uint64(j) >= size {
				break
			}
			a = p.reduce(i, a, data.get(int(j)), args)
			i += p.step
			n++
		}
		args[p.counter].i, args[p.acc].i = i, a
		return n
	}
	for n < 4096 && p.continues(i, end) {
		j := p.index(i, a, 0, args)
		if uint64(j) >= size {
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
