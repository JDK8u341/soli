package eval

import (
	"slices"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
)

// Lower only closed, total integer operations. Eager operators normally
// finish a whole stage before the next one starts. Running by row is safe
// here because no stage can observe any other row, force a slot, call the
// host, raise an error or diverge. The source still runs exactly once.
// No inference result is needed or trusted, even in an unchecked program.
type fusedInt func(int64, int64) int64
type fusedPred func(int64) bool

type fusedStage struct {
	op        *BuiltinDef
	args      []Value // remaining static arguments for ordinary execution
	transform fusedInt
	keep      fusedPred
}

type fusionPlan struct {
	fromRange bool
	stages    []fusedStage
	reduce    fusedInt
	seed      int64
}

// Runs once after resolving all user definitions, including forward refs.
// Only the runtime's private IR is rewritten. The AST remains the oracle.
func (rt *Runtime) prepareFusion() {
	var visit func(*compiledDef)
	visit = func(cd *compiledDef) {
		rt.fuse(&cd.OutputIR)
		for i := range cd.RuleExprIRs {
			rt.fuse(&cd.RuleExprIRs[i])
		}
		// The simple-slot shortcut aliases the expression of its rule.
		for i, ir := range cd.FastSlotIR {
			if ir != nil {
				cd.FastSlotIR[i] = cd.RuleExprIRs[cd.SlotRules[i][0].ruleIdx]
			}
		}
		for _, sub := range cd.NestedDefs {
			visit(sub)
		}
	}
	for _, cd := range rt.TopDefs {
		visit(cd)
	}
	for _, e := range rt.Entries {
		expr := rt.compileExprIR(e.Expr, nil, false, -1)
		if rt.fuse(&expr) {
			if rt.fusedEntries == nil {
				rt.fusedEntries = make(map[*ast.EntryDecl]fastExpr)
			}
			rt.fusedEntries[e] = expr
		}
	}
}

func (rt *Runtime) evalEntryFused(e *ast.EntryDecl) (Value, error) {
	if ir := rt.fusedEntries[e]; ir != nil {
		return rt.evalIR(ir, nil, nil)
	}
	return rt.evalExpr(e.Expr, nil, nil)
}

// Look for maximal pipelines first. Only descend into value positions.
// Do not look through an alias or rewrite the constructor of a shared node.
func (rt *Runtime) fuse(slot *fastExpr) bool {
	if plan := rt.fusionCandidate(*slot); plan != nil {
		*slot = plan
		return true
	}
	changed := false
	child := func(p *fastExpr) {
		if rt.fuse(p) {
			changed = true
		}
	}
	args := func(a []fastExpr) {
		for i := range a {
			child(&a[i])
		}
	}
	switch e := (*slot).(type) {
	case *irPipe:
		child(&e.left)
		args(e.restArgs)
	case *irTrigger:
		switch c := e.target.(type) {
		case *irCall:
			args(c.args)
		case *irDirectDefCall:
			args(c.args)
		}
	case *irBinary:
		child(&e.left)
		child(&e.right)
	case *irUnary:
		child(&e.right)
	case *irTernary:
		child(&e.cond)
		child(&e.then)
		child(&e.els)
	case *irDirectDefCall:
		args(e.args)
	case *irDirectBuiltinCall:
		args(e.args)
	case *irCall:
		args(e.args)
	case *irListLit:
		args(e.elems)
	case *irTupleLit:
		args(e.elems)
	case *irInterpStr:
		for i := range e.parts {
			child(&e.parts[i].expr)
		}
	}
	return changed
}

// Normalize only saturated calls to statically resolved native definitions.
// User declarations, dynamic blueprints and named arguments stay untouched.
func fusionCall(expr fastExpr) (b *BuiltinDef, src fastExpr, rest []fastExpr, pos token.Pos) {
	switch e := expr.(type) {
	case *irPipe:
		if f, ok := e.right.(*irBuiltinDef); ok && len(e.namedArgs) == 0 {
			return f.b, e.left, e.restArgs, e.pos
		}
	case *irTrigger:
		if c, ok := e.target.(*irCall); ok && len(c.namedArgs) == 0 && len(c.args) > 0 {
			if f, ok := c.callee.(*irBuiltinDef); ok {
				return f.b, c.args[0], c.args[1:], e.pos
			}
		}
	case *irDirectBuiltinCall:
		if len(e.args) > 0 {
			return e.b, e.args[0], e.args[1:], e.pos
		}
	}
	return nil, nil, nil, token.Pos{}
}

func (rt *Runtime) fusionCandidate(expr fastExpr) *irDirectBuiltinCall {
	b, source, rest, pos := fusionCall(expr)
	if b == nil {
		return nil
	}
	builtins := rt.Builtins
	var p fusionPlan
	var args []fastExpr
	for b != nil {
		if b == builtins["range"] && len(rest) <= 2 {
			p.fromRange = true
			args = append([]fastExpr{source}, rest...)
			break
		}
		if b.ParamCount != 1+len(rest) {
			break
		}
		stage := fusedStage{op: b}
		switch {
		case b == builtins["map"] || b == builtins["filter"]:
			fn, body := fusionCallback(rest[0], 1)
			if fn != nil {
				stage.args = []Value{fn}
				if b == builtins["map"] {
					stage.transform = integerExpr(body)
				} else {
					stage.keep = rt.predicateExpr(body)
				}
			}
		case len(p.stages) == 0 && b == builtins["sum"]:
			p.reduce = func(a, x int64) int64 { return a + x }
		case len(p.stages) == 0 && b == builtins["product"]:
			p.reduce = func(a, x int64) int64 { return a * x }
			p.seed = 1
		case len(p.stages) == 0 && b == builtins["fold"]:
			seed, ok := literalInt(rest[0])
			fn, body := fusionCallback(rest[1], 2)
			if !ok || fn == nil {
				return nil
			}
			stage.args = []Value{boxInt(seed), fn}
			p.reduce = integerExpr(body)
			p.seed = seed
		}
		if stage.transform == nil && stage.keep == nil && !(len(p.stages) == 0 && p.reduce != nil) {
			break
		}
		p.stages = append(p.stages, stage)
		expr = source
		b, source, rest, _ = fusionCall(expr)
	}
	if len(p.stages) == 0 || len(p.stages) == 1 && !p.fromRange {
		return nil
	}
	if !p.fromRange {
		args = []fastExpr{expr}
	}
	slices.Reverse(p.stages)
	// Reuse the ordinary FastCall ABI for both IR and VM. The synthetic
	// builtin is local to this call site and never visible to Soli code.
	return &irDirectBuiltinCall{pos: pos, b: &BuiltinDef{Name: "$fused", ParamCount: len(args), FastCall: p.run}, args: args}
}

func fusionCallback(expr fastExpr, arity int) (Value, fastExpr) {
	switch f := expr.(type) {
	case *irTopDef:
		d := f.cd
		if len(d.Params) == arity && d.OutputIR != nil && !d.UsesSelf && !d.HasDefaults && d.SlotCount == 0 {
			return &DefRefVal{Name: d.Decl.Name, Compiled: d}, d.OutputIR
		}
	case *irBuiltinDef:
		if arity == 1 && f.b.ParamCount == 1 {
			return f.ref, &irDirectBuiltinCall{b: f.b, args: []fastExpr{&irDefParam{}}}
		}
	}
	return nil, nil
}

// Non-integer input invalidates specialization. The original stages run
// in full, from the already evaluated input. No callback or lazy slot has
// been invoked speculatively.
func (p *fusionPlan) ordinary(rt *Runtime, v Value) (Value, error) {
	for _, s := range p.stages {
		var err error
		v, err = s.op.OnTrigger(rt, &NodeInstance{Builtin: s.op, ArgList: append([]Value{v}, s.args...)})
		if err != nil {
			return nil, err
		}
	}
	return v, nil
}

func (p *fusionPlan) run(rt *Runtime, args []Value) (Value, error) {
	stages, acc := p.stages, p.seed
	if p.reduce != nil {
		stages = stages[:len(stages)-1]
	}
	var out listBuilder
	step := func(x int64) {
		for i := range stages {
			s := &stages[i]
			if s.keep != nil {
				if !s.keep(x) {
					return
				}
			} else {
				x = s.transform(x, 0)
			}
		}
		if p.reduce != nil {
			acc = p.reduce(acc, x)
		} else {
			out.append(boxInt(x))
		}
	}
	if p.fromRange {
		r, err := rangeArgs(args)
		if err != nil {
			return nil, err
		}
		out = newListBuilder(r.count)
		x := r.start
		for range r.count {
			step(x)
			x += r.step
		}
	} else {
		src, ok := args[0].(*ListVal)
		if !ok {
			return p.ordinary(rt, args[0])
		}
		out = newListBuilder(src.Len())
		src.ForEach(func(_ int, v Value) bool {
			el, integer := v.(IntVal)
			if !integer {
				ok = false
				return false
			}
			step(el.V)
			return true
		})
		if !ok {
			return p.ordinary(rt, src)
		}
	}
	rt.Stats.FusedPipelines++
	if p.reduce != nil {
		return boxInt(acc), nil
	}
	return out.finish(), nil
}

func literalInt(e fastExpr) (int64, bool) {
	if v, ok := e.(*irLit); ok {
		n, ok := v.val.(IntVal)
		return n.V, ok
	}
	if u, ok := e.(*irUnary); ok && u.op == token.MINUS {
		n, ok := literalInt(u.right)
		return -n, ok
	}
	return 0, false
}

// This whitelist is also the proof of totality. Arithmetic matches the
// signed 64-bit interpreter. Division and remainder require a nonzero
// literal divisor, so failure in an earlier stage cannot be skipped.
func integerExpr(e fastExpr) fusedInt {
	switch t := e.(type) {
	case *irDefParam:
		if t.up != 0 {
			return nil
		}
		switch t.idx {
		case 0:
			return func(a, b int64) int64 { return a }
		case 1:
			return func(a, b int64) int64 { return b }
		}
	case *irLit:
		if n, ok := literalInt(t); ok {
			return func(a, b int64) int64 { return n }
		}
	case *irUnary:
		f := integerExpr(t.right)
		if f == nil {
			return nil
		}
		switch t.op {
		case token.MINUS:
			return func(a, b int64) int64 { return -f(a, b) }
		case token.TILDE:
			return func(a, b int64) int64 { return ^f(a, b) }
		}
	case *irBinary:
		l, r := integerExpr(t.left), integerExpr(t.right)
		if l == nil || r == nil {
			return nil
		}
		switch t.op {
		case token.PLUS:
			return func(a, b int64) int64 { return l(a, b) + r(a, b) }
		case token.MINUS:
			return func(a, b int64) int64 { return l(a, b) - r(a, b) }
		case token.STAR:
			return func(a, b int64) int64 { return l(a, b) * r(a, b) }
		case token.BIT_AND:
			return func(a, b int64) int64 { return l(a, b) & r(a, b) }
		case token.BIT_OR:
			return func(a, b int64) int64 { return l(a, b) | r(a, b) }
		case token.BIT_XOR:
			return func(a, b int64) int64 { return l(a, b) ^ r(a, b) }
		case token.SLASH, token.PERCENT:
			div, ok := literalInt(t.right)
			if !ok || div == 0 {
				return nil
			}
			if t.op == token.SLASH {
				return func(a, b int64) int64 { return l(a, b) / div }
			}
			return func(a, b int64) int64 { return l(a, b) % div }
		}
	}
	return nil
}

func (rt *Runtime) predicateExpr(e fastExpr) fusedPred {
	switch t := e.(type) {
	case *irDirectBuiltinCall:
		if len(t.args) != 1 {
			return nil
		}
		f := integerExpr(t.args[0])
		if f == nil {
			return nil
		}
		switch t.b {
		case rt.Builtins["int"].Nested["is_even"]:
			return func(x int64) bool { return f(x, 0)&1 == 0 }
		case rt.Builtins["int"].Nested["is_odd"]:
			return func(x int64) bool { return f(x, 0)&1 != 0 }
		}
	case *irUnary:
		if p := rt.predicateExpr(t.right); t.op == token.BANG && p != nil {
			return func(x int64) bool { return !p(x) }
		}
	case *irBinary:
		if t.op == token.AND || t.op == token.OR {
			l, r := rt.predicateExpr(t.left), rt.predicateExpr(t.right)
			if l == nil || r == nil {
				return nil
			}
			if t.op == token.AND {
				return func(x int64) bool { return l(x) && r(x) }
			}
			return func(x int64) bool { return l(x) || r(x) }
		}
		l, r := integerExpr(t.left), integerExpr(t.right)
		if l == nil || r == nil {
			return nil
		}
		switch t.op {
		case token.EQ:
			return func(x int64) bool { return l(x, 0) == r(x, 0) }
		case token.NEQ:
			return func(x int64) bool { return l(x, 0) != r(x, 0) }
		case token.LT:
			return func(x int64) bool { return l(x, 0) < r(x, 0) }
		case token.LTE:
			return func(x int64) bool { return l(x, 0) <= r(x, 0) }
		case token.GT:
			return func(x int64) bool { return l(x, 0) > r(x, 0) }
		case token.GTE:
			return func(x int64) bool { return l(x, 0) >= r(x, 0) }
		}
	}
	return nil
}
