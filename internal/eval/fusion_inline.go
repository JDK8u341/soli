package eval

// The optimizer looks through a call only while proving a complete pipeline
// or a total scalar callback. Keep the source IR available for deoptimization.
// Bound both nesting and work, including aliases, mutual recursion and growth
// from repeatedly substituting a helper's parameters.
const inlineBudget = 96

type fusionInline struct {
	remaining int
	calls     int
	scalar    bool
}

type inlineScope struct {
	*fusionInline
	def    *compiledDef
	args   []fastExpr
	uses   []int
	slots  uint64
	failed bool
}

// A strict argument may not disappear, be duplicated or move past a failure.
// Pipeline wrappers can have a single computed input (the first argument).
// Any other argument must be a constant, bound parameter or closed callback.
// The scalar case is checked for totality after substitution.
func stableInput(x fastExpr) bool {
	switch t := x.(type) {
	case *irLit:
		return true
	case *irDefParam:
		return t.up == 0
	case *irTopDef:
		return len(t.cd.Params) > 0
	case *irBuiltinDef:
		return t.b.ParamCount > 0
	}
	return false
}

func (p *fusionInline) expand(cd *compiledDef, args []fastExpr) fastExpr {
	if p.remaining <= 0 || cd == nil || cd.OutputIR == nil || cd.UsesSelf || len(args) == 0 || len(args) > 8 || len(args) != len(cd.Params) {
		return nil
	}
	if !p.scalar {
		for _, x := range args[1:] {
			if !stableInput(x) {
				return nil
			}
		}
	}
	var uses [8]int
	s := inlineScope{fusionInline: p, def: cd, args: args, uses: uses[:len(args)]}
	result := s.copy(cd.OutputIR)
	if s.failed {
		return nil
	}
	if !p.scalar && !stableInput(args[0]) && !firstArgument(result, args[0]) {
		return nil
	}
	for _, n := range s.uses {
		if n == 0 {
			return nil
		}
	}
	p.calls++
	return result
}

// A computation supplied by the caller must precede every operation in
// the wrapper, including a possibly failing argument of range.
func firstArgument(expr, want fastExpr) bool {
	for expr != want {
		switch t := expr.(type) {
		case *irTrigger:
			expr = t.target
		case *irDirectDefCall:
			if len(t.args) == 0 {
				return false
			}
			expr = t.args[0]
		case *irPipe:
			expr = t.left
		case *irDirectBuiltinCall:
			if len(t.args) == 0 {
				return false
			}
			expr = t.args[0]
		case *irCall:
			if _, ok := t.callee.(*irBuiltinDef); !ok || len(t.args) == 0 {
				return false
			}
			expr = t.args[0]
		default:
			return false
		}
	}
	return true
}

func (s *inlineScope) list(xs []fastExpr) []fastExpr {
	if len(xs) > s.remaining {
		s.failed = true
		return nil
	}
	out := make([]fastExpr, len(xs))
	for i, x := range xs {
		out[i] = s.copy(x)
	}
	return out
}

func (s *inlineScope) copy(expr fastExpr) fastExpr {
	s.remaining--
	if s.failed || s.remaining < 0 {
		s.failed = true
		return nil
	}
	switch t := expr.(type) {
	case *irLit, *irBuiltinDef, *irTopDef:
		return expr
	case *irDefParam:
		if t.up != 0 || t.idx >= len(s.args) {
			break
		}
		x := s.args[t.idx]
		s.uses[t.idx]++
		if s.uses[t.idx] > 1 && !stableInput(x) {
			break
		}
		return x
	case *irDefSlot:
		if t.up != 0 || t.slotIdx >= 64 || s.def.FastSlotIR == nil {
			break
		}
		bit := uint64(1) << t.slotIdx
		if s.slots&bit != 0 {
			break
		}
		s.slots |= bit
		return s.copy(s.def.FastSlotIR[t.slotIdx])
	case *irUnary:
		if !s.scalar {
			break
		}
		return &irUnary{pos: t.pos, op: t.op, right: s.copy(t.right)}
	case *irBinary:
		if !s.scalar {
			break
		}
		return &irBinary{pos: t.pos, op: t.op, left: s.copy(t.left), right: s.copy(t.right)}
	case *irDirectBuiltinCall:
		return &irDirectBuiltinCall{pos: t.pos, b: t.b, args: s.list(t.args)}
	case *irPipe:
		if len(t.namedArgs) != 0 {
			break
		}
		return &irPipe{pos: t.pos, left: s.copy(t.left), right: s.copy(t.right), restArgs: s.list(t.restArgs)}
	case *irTrigger:
		target := s.copy(t.target)
		if s.failed {
			break
		}
		if dc, ok := target.(*irDirectDefCall); ok && s.scalar {
			x := s.expand(dc.subCD, dc.args)
			if x == nil {
				break
			}
			return x
		}
		return &irTrigger{pos: t.pos, target: target}
	case *irDirectDefCall:
		// A lexical parent cannot be moved to another scope. In scalar
		// bodies all such calls must disappear into closed arithmetic.
		if t.up >= 0 && !s.scalar {
			break
		}
		return &irDirectDefCall{pos: t.pos, up: t.up, targetCD: t.targetCD, subCD: t.subCD, args: s.list(t.args)}
	case *irCall:
		if len(t.namedArgs) != 0 {
			break
		}
		return &irCall{pos: t.pos, callee: s.copy(t.callee), args: s.list(t.args)}
	}
	s.failed = true
	return nil
}

// Walk through definitions on the spine of a pipeline. Never inline a
// partially recognized wrapper into the remaining ordinary expression.
func (p *fusionInline) peel(expr fastExpr) fastExpr {
	x := expr
	for p.remaining > 0 {
		tr, ok := x.(*irTrigger)
		if !ok {
			break
		}
		dc, ok := tr.target.(*irDirectDefCall)
		if !ok {
			break
		}
		if dc.subCD.producer != nil {
			return x
		}
		body := p.expand(dc.subCD, dc.args)
		if body == nil {
			return expr
		}
		x = body
	}
	if b, _, _, _ := fusionCall(x); b != nil {
		return x
	}
	return expr
}

// Callbacks are evaluated on unboxed integers only after every operation
// in the expanded body has passed the whitelist in integerExpr/predicateExpr.
func scalarBody(d *compiledDef, arity int) (fastExpr, bool) {
	if len(d.Params) != arity || d.UsesSelf || d.OutputIR == nil || d.HasDefaults {
		return nil, false
	}
	args := []fastExpr{&irDefParam{}, &irDefParam{idx: 1}}
	in := fusionInline{remaining: inlineBudget, scalar: true}
	x := in.expand(d, args[:arity])
	return x, in.calls > 1
}
