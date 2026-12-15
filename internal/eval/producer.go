package eval

import "github.com/JDK8u341/soli/internal/token"

// A recursive producer has one decreasing counter and either a stream
// parameter or one/two integer state variables. Discover it by following
// resolved definitions and field projections, independent of source names.
type listProducer struct {
	counter    int
	zeroOnly   bool
	list       bool
	seed       int64
	combine    token.Type
	state      int
	head, tail string
	step       *intTransition
}

// A finite prefix of an integer recurrence. next == nil denotes an
// arithmetic progression and can use the same loops as range. There is no
// end sentinel: the state may wrap in either direction.
type intSource struct {
	intRange
	xs     *ListVal
	second int64
	next   *intTransition
	maps   []fusedInt
}

func (src *intSource) each(yield func(int64)) bool {
	if src.xs != nil {
		if src.xs.forEachInt(yield) {
			return true
		}
		ok := true
		src.xs.ForEach(func(_ int, v Value) bool {
			x, integer := v.(IntVal)
			if !integer {
				ok = false
				return false
			}
			yield(x.V)
			return true
		})
		return ok
	}
	a, b := src.start, src.second
	for range src.count {
		x := a
		if t := src.next; t != nil {
			x = t.emit(a, b)
			old := a
			a = t.first(a, b)
			if t.second != nil {
				b = t.second(old, b)
			}
		} else {
			a += src.step
		}
		for i := len(src.maps) - 1; i >= 0; i-- {
			x = src.maps[i](x, 0)
		}
		yield(x)
	}
	return true
}

func plainSlot(d *compiledDef, x fastExpr) fastExpr {
	// Follow only single unguarded bindings and never force a real slot.
	for range inlineBudget {
		s, ok := x.(*irDefSlot)
		if !ok {
			return x
		}
		if s.up != 0 || d.FastSlotIR == nil {
			return nil
		}
		x = d.FastSlotIR[s.slotIdx]
	}
	return nil
}

func localParam(x fastExpr) int { return listParam(x) }

func (rt *Runtime) recognizeProducer(d *compiledDef) *listProducer {
	if d.UsesSelf || len(d.Params) < 2 || len(d.Params) > 3 {
		return nil
	}
	t, ok := d.OutputIR.(*irTernary)
	if !ok {
		return nil
	}
	cmp, ok := t.cond.(*irBinary)
	if !ok {
		return nil
	}
	p := &listProducer{counter: localParam(cmp.left), state: -1}
	if p.counter < 0 {
		return nil
	}
	stop, ok := literalInt(cmp.right)
	if !ok {
		return nil
	}
	end, more := t.then, t.els
	switch {
	case cmp.op == token.LTE && stop == 0, cmp.op == token.LT && stop == 1:
	case cmp.op == token.GT && stop == 0, cmp.op == token.GTE && stop == 1:
		end, more = more, end
	case cmp.op == token.EQ && stop == 0:
		p.zeroOnly = true
	case cmp.op == token.NEQ && stop == 0:
		p.zeroOnly = true
		end, more = more, end
	default:
		return nil
	}

	var item, rest fastExpr
	if l, ok := end.(*irListLit); ok && len(l.elems) == 0 {
		f, head, args, _ := fusionCall(more)
		if len(args) != 1 {
			return nil
		}
		list := rt.TopDefs["list"]
		switch {
		case f == rt.Builtins["concat"] || list != nil && f != nil && f == list.BuiltinNested["concat"]:
			one, ok := head.(*irListLit)
			if !ok || len(one.elems) != 1 {
				return nil
			}
			item, rest = one.elems[0], args[0]
		case list != nil && f != nil && f == list.BuiltinNested["prepend"]:
			item, rest = args[0], head
		default:
			return nil
		}
		p.list = true
	} else {
		// Right-associated integer reductions. Only associative operations
		// on modular machine integers may be folded in producer order.
		p.seed, ok = literalInt(end)
		if !ok {
			return nil
		}
		op, ok := more.(*irBinary)
		if !ok || (op.op != token.PLUS && op.op != token.STAR) {
			return nil
		}
		p.combine = op.op
		item, rest = op.left, op.right
	}
	trigger, ok := plainSlot(d, rest).(*irTrigger)
	if !ok {
		return nil
	}
	recur, ok := plainSlot(d, trigger.target).(*irDirectDefCall)
	if !ok || !selfCall(d, recur) {
		return nil
	}
	dec, ok := plainSlot(d, recur.args[p.counter]).(*irBinary)
	if !ok || localParam(dec.left) != p.counter || dec.op != token.MINUS {
		return nil
	}
	if n, ok := literalInt(dec.right); !ok || n != 1 {
		return nil
	}
	item = plainSlot(d, item)
	if field, ok := item.(*irField); ok && len(d.Params) == 2 {
		p.state = 1 - p.counter
		tail, ok := plainSlot(d, recur.args[p.state]).(*irField)
		if !ok || localParam(field.object) != p.state || localParam(tail.object) != p.state {
			return nil
		}
		p.head, p.tail = field.field, tail.field
	} else {
		p.step = transition(d, item, recur.args, p.counter)
		if p.step == nil {
			return nil
		}
	}
	return p
}

func selfCall(d *compiledDef, c *irDirectDefCall) bool {
	return c.subCD == d && (c.up == -1 || c.up == 1 || c.up == -2) && len(c.args) == len(d.Params)
}

// The recurrence compiler substitutes state variables into a total
// integer expression. Both next values read the same old state.
type intTransition struct {
	emit, first, second fusedInt
	linear              bool
	stride              int64
}

func transition(d *compiledDef, head fastExpr, args []fastExpr, skip int) *intTransition {
	var params [3]fastExpr
	var next [2]fastExpr
	n := 0
	for i, x := range args {
		if i == skip {
			continue
		}
		if n == 2 {
			return nil
		}
		params[i] = &irDefParam{idx: n}
		next[n] = x
		n++
	}
	if n < 1 {
		return nil
	}
	in := fusionInline{remaining: inlineBudget, scalar: true}
	normalize := func(x fastExpr) fastExpr {
		var uses [3]int
		s := inlineScope{fusionInline: &in, def: d, args: params[:len(args)], uses: uses[:len(args)]}
		y := s.copy(x)
		if s.failed || skip >= 0 && s.uses[skip] != 0 {
			return nil
		}
		return y
	}
	h, a := normalize(head), normalize(next[0])
	t := &intTransition{emit: integerExpr(h), first: integerExpr(a)}
	if t.emit == nil || t.first == nil {
		return nil
	}
	if n == 2 {
		t.second = integerExpr(normalize(next[1]))
		if t.second == nil {
			return nil
		}
	} else if localParam(h) == 0 {
		if localParam(a) == 0 {
			t.linear = true
		}
		if u, ok := a.(*irBinary); ok && localParam(u.left) == 0 && (u.op == token.PLUS || u.op == token.MINUS) {
			t.stride, t.linear = literalInt(u.right)
			if u.op == token.MINUS {
				t.stride = -t.stride
			}
		}
	}
	return t
}

func (src *intSource) bind(t *intTransition, values []Value, skip int) bool {
	at := 0
	for i, v := range values {
		if i == skip {
			continue
		}
		x, ok := v.(IntVal)
		if !ok {
			return false
		}
		if at == 0 {
			src.start = x.V
		} else {
			src.second = x.V
		}
		at++
	}
	if t.linear {
		src.step = t.stride
	} else {
		src.next = t
	}
	return true
}

// Returns nil on a guard miss. Nothing has been demanded or published,
// so the caller resumes the original bytecode at exactly the same point.
func (p *listProducer) run(rt *Runtime, values []Value, plan *fusionPlan) Value {
	n, ok := values[p.counter].(IntVal)
	if !ok || (p.zeroOnly && n.V < 0) || n.V > maxRangeCount {
		return nil
	}
	src := intSource{intRange: intRange{count: int(max(0, n.V))}}
	if src.count > 0 {
		if p.state >= 0 {
			if !src.bindStream(values[p.state], p.head, p.tail) {
				return nil
			}
		} else if !src.bind(p.step, values, p.counter) {
			return nil
		}
	}
	rt.Stats.StreamLoops++
	rt.Stats.StreamSteps += uint64(src.count)
	if p.list {
		if plan == nil {
			plan = &fusionPlan{}
		} else {
			rt.Stats.ElidedLists++
		}
		return plan.collect(rt, src)
	}
	acc := p.seed
	if src.next == nil && len(src.maps) == 0 && p.combine == token.PLUS {
		x := src.start
		for range src.count {
			acc += x
			x += src.step
		}
	} else {
		src.each(func(x int64) {
			if p.combine == token.PLUS {
				acc += x
			} else {
				acc *= x
			}
		})
	}
	return boxInt(acc)
}
