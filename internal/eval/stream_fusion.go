package eval

// A stream shape describes the two projections demanded by a particular
// consumer. It holds no reference to a live stream, captured callback or
// element. Field names are discovered from the consumer, never hard-coded.
type streamShape struct {
	head, tail           string
	step                 *intTransition
	source, callback     int
	innerHead, innerTail string
	initial              []Value
}

func streamField(d *compiledDef, name string) fastExpr {
	if i, ok := d.paramIndex(name); ok {
		return &irDefParam{idx: i}
	}
	if i, ok := d.lookupSlot(name); ok && d.FastSlotIR != nil {
		return d.FastSlotIR[i]
	}
	return nil
}

func streamPattern(d *compiledDef, head, tail string) *streamShape {
	if d.UsesSelf || head == tail {
		return nil
	}
	h, t := streamField(d, head), streamField(d, tail)
	if h == nil || t == nil {
		return nil
	}
	shape := &streamShape{head: head, tail: tail}
	// A public view may delegate both projections to the same private
	// initial state (for example, the standard Fibonacci stream).
	if first, ok := h.(*irField); ok {
		rest, ok := t.(*irField)
		if !ok {
			return nil
		}
		a, aok := first.object.(*irDefSlot)
		b, bok := rest.object.(*irDefSlot)
		if !aok || !bok || a.up != 0 || b.up != 0 || a.slotIdx != b.slotIdx {
			return nil
		}
		init, ok := plainSlot(d, a).(*irDirectDefCall)
		if !ok || len(init.args) < 1 || len(init.args) > 2 {
			return nil
		}
		for _, arg := range init.args {
			x, ok := literalInt(arg)
			if !ok {
				return nil
			}
			shape.initial = append(shape.initial, boxInt(x))
		}
		d = init.subCD
		// Only the first projection goes through the view. Its successor
		// is the inner node and is projected by the original field names.
		if d.UsesSelf || first.field != head || rest.field != tail {
			return nil
		}
		h, t = streamField(d, first.field), streamField(d, rest.field)
	}
	next, ok := t.(*irDirectDefCall)
	if !ok || !selfCall(d, next) {
		return nil
	}
	// Lazy map: apply an unchanging callback to an inner projection,
	// then pass that same callback to the successor of the inner state.
	if tr, ok := h.(*irTrigger); ok && len(next.args) == 2 && shape.initial == nil {
		fn, ok := tr.target.(*irCall)
		if !ok || len(fn.args) != 1 || len(fn.namedArgs) != 0 {
			return nil
		}
		f := localParam(fn.callee)
		if f < 0 || f > 1 || localParam(next.args[f]) != f {
			return nil
		}
		input := 1 - f
		x, xok := fn.args[0].(*irField)
		y, yok := next.args[input].(*irField)
		if !xok || !yok || localParam(x.object) != input || localParam(y.object) != input {
			return nil
		}
		shape.source, shape.callback = input, f
		shape.innerHead, shape.innerTail = x.field, y.field
		return shape
	}
	shape.step = transition(d, h, next.args, -1)
	if shape.step == nil {
		return nil
	}
	return shape
}

func (src *intSource) bindStream(v Value, head, tail string) bool {
	// A finite compiler budget does not bound the user's stream length.
	// Deeper chains of dynamic adapters keep normal call-by-need behavior.
	for range 32 {
		s, ok := v.(*NodeInstance)
		if !ok || s.Compiled == nil {
			return false
		}
		d := s.Compiled
		for i := range s.Slots {
			if s.Slots[i].State != stateUnforced {
				return false
			}
		}
		shape := d.stream
		if shape == nil || shape.head != head || shape.tail != tail {
			shape = streamPattern(d, head, tail)
			if shape == nil {
				return false
			}
			d.stream = shape
		}
		if shape.initial != nil {
			return src.bind(shape.step, shape.initial, -1)
		}
		if shape.step != nil {
			return src.bind(shape.step, s.ArgList, -1)
		}
		f, ok := s.ArgList[shape.callback].(*DefRefVal)
		if !ok || f.Compiled == nil {
			return false
		}
		if f.Compiled.element == nil {
			body, _ := scalarBody(f.Compiled, 1)
			fn := integerExpr(body)
			if fn == nil {
				return false
			}
			f.Compiled.element = fn
		}
		src.maps = append(src.maps, f.Compiled.element)
		v = s.ArgList[shape.source]
		head, tail = shape.innerHead, shape.innerTail
	}
	return false
}
