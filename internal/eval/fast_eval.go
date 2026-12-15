package eval

import (
	"fmt"
	"strings"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
)

// fastExpr is a pre-resolved, allocation-lean expression node compiled once per Runtime.
// Never mutates shared AST nodes, so concurrent RunEntry / LoadDefs usage remains race-free.
type fastExpr interface {
	isFastExpr()
}

type irLit struct {
	val Value
}

type irDefParam struct {
	up  int
	idx int
}

type irDefSlot struct {
	up      int
	slotIdx int
}

type irNestedDef struct {
	up int
	cd *compiledDef
}

type irTopNestedDef struct {
	targetCD *compiledDef
	subCD    *compiledDef
}

type irSelf struct{ up int }

type irTopDef struct {
	cd *compiledDef
}

type irBuiltinDef struct {
	b   *BuiltinDef
	ref *DefRefVal
}

type irUnresolved struct {
	pos  token.Pos
	name string
}

type irInterpPart struct {
	text string
	expr fastExpr
}

type irInterpStr struct {
	parts []irInterpPart
}

type irListLit struct {
	elems []fastExpr
}

type irTupleLit struct {
	elems []fastExpr
}

type irNamedArg struct {
	pos   token.Pos
	name  string
	value fastExpr
}

type irField struct {
	pos    token.Pos
	object fastExpr
	field  string
}

type irUnary struct {
	pos   token.Pos
	op    token.Type
	right fastExpr
}

type irBinary struct {
	pos   token.Pos
	op    token.Type
	left  fastExpr
	right fastExpr
}

type irPipe struct {
	pos       token.Pos
	left      fastExpr
	right     fastExpr
	restArgs  []fastExpr
	namedArgs []irNamedArg
}

type irTernary struct {
	cond fastExpr
	then fastExpr
	els  fastExpr
}

type irCall struct {
	pos       token.Pos
	callee    fastExpr
	args      []fastExpr
	namedArgs []irNamedArg
}

type irTrigger struct {
	pos    token.Pos
	target fastExpr
}

type irDirectDefCall struct {
	pos      token.Pos
	up       int // -1 means top-level (parent = nil), -2 means topCD singleton parent, >=0 means ancestor up steps
	targetCD *compiledDef
	subCD    *compiledDef
	args     []fastExpr
}

type irDirectBuiltinCall struct {
	pos  token.Pos
	b    *BuiltinDef
	args []fastExpr
}

func (*irLit) isFastExpr()               {}
func (*irDefParam) isFastExpr()          {}
func (*irDefSlot) isFastExpr()           {}
func (*irNestedDef) isFastExpr()         {}
func (*irTopNestedDef) isFastExpr()      {}
func (*irSelf) isFastExpr()              {}
func (*irTopDef) isFastExpr()            {}
func (*irBuiltinDef) isFastExpr()        {}
func (*irUnresolved) isFastExpr()        {}
func (*irInterpStr) isFastExpr()         {}
func (*irListLit) isFastExpr()           {}
func (*irTupleLit) isFastExpr()          {}
func (*irField) isFastExpr()             {}
func (*irUnary) isFastExpr()             {}
func (*irBinary) isFastExpr()            {}
func (*irPipe) isFastExpr()              {}
func (*irTernary) isFastExpr()           {}
func (*irCall) isFastExpr()              {}
func (*irTrigger) isFastExpr()           {}
func (*irDirectDefCall) isFastExpr()     {}
func (*irDirectBuiltinCall) isFastExpr() {}

func unwrapOrMarkEscape(v Value) Value {
	switch x := v.(type) {
	case LazySlot:
		if x.Owner != nil {
			th := &x.Owner.Slots[x.SlotIdx]
			if th.State == stateDone {
				return unwrapOrMarkEscape(th.Val)
			}
			markEscaped(x.Owner)
		}
	case *NodeInstance:
		markEscaped(x)
	case *DefRefVal:
		if x != nil {
			markEscaped(x.Parent)
		}
	}
	return v
}

func (rt *Runtime) compileAllIR() {
	for _, cd := range rt.TopDefs {
		rt.initDefRefs(cd)
	}
	for _, cd := range rt.TopDefs {
		rt.compileDefIR(cd, []*compiledDef{cd})
	}
	rt.prepareFusion()
	rt.compileAllVM()
	rt.entryCode = make(map[*ast.EntryDecl]*compiledDef, len(rt.Entries))
	for _, entry := range rt.Entries {
		ir := rt.fusedEntries[entry]
		if ir == nil {
			ir = rt.compileExprIR(entry.Expr, nil, false, -1)
		}
		name := "entry " + entry.Name
		cd := &compiledDef{Decl: &ast.DefDecl{Name: name, Pos: entry.Pos}, qualifiedName: name, Output: entry.Expr, OutputIR: ir}
		cd.vm = &vmFunc{cd: cd, entry: true}
		if rt.compileDefToVM(cd) == "" {
			rt.entryCode[entry] = cd
		}
	}
}

func (rt *Runtime) initDefRefs(cd *compiledDef) {
	if cd == nil {
		return
	}
	if len(cd.Params) == 0 && cd.SingletonRef == nil {
		cd.SingletonRef = &DefRefVal{Name: cd.Decl.Name, Compiled: cd}
	}
	for _, sub := range cd.NestedDefs {
		rt.initDefRefs(sub)
	}
}

func shouldSkipOwnerSlotForUsing(u *ast.UsingItem) bool {
	switch ex := u.Expr.(type) {
	case *ast.Ident:
		return isSelfBinding(u, ex.Name)
	case *ast.CallExpr:
		if id, ok := ex.Callee.(*ast.Ident); ok {
			return isSelfBinding(u, id.Name)
		}
	case *ast.TriggerExpr:
		switch inner := ex.Target.(type) {
		case *ast.Ident:
			return isSelfBinding(u, inner.Name)
		case *ast.CallExpr:
			if id, ok := inner.Callee.(*ast.Ident); ok {
				return isSelfBinding(u, id.Name)
			}
		}
	}
	return false
}
func (rt *Runtime) compileDefIR(cd *compiledDef, chain []*compiledDef) {
	if cd == nil {
		return
	}
	if cd.HasDefaults {
		cd.ParamDefaultIRs = make([]fastExpr, len(cd.ParamDefaults))
		for i, de := range cd.ParamDefaults {
			if de != nil {
				// Default expressions may only reference outer scopes or earlier params (< i),
				// never own using slots, own nested defs, own/later params, or `self`.
				cd.ParamDefaultIRs[i] = rt.compileExprIR(de, chain, false, i)
			}
		}
	}
	if cd.Output != nil {
		cd.OutputIR = rt.compileExprIR(cd.Output, chain, false, -1)
	}
	if len(cd.Decl.Usings) > 0 {
		cd.RuleExprIRs = make([]fastExpr, len(cd.Decl.Usings))
		if cd.CondCount > 0 {
			cd.CondExprIRs = make(map[int]fastExpr, cd.CondCount)
		}
		for ri, u := range cd.Decl.Usings {
			skip := shouldSkipOwnerSlotForUsing(u)
			cd.RuleExprIRs[ri] = rt.compileExprIR(u.Expr, chain, skip, -1)
		}
		if cd.SlotCount > 0 {
			var fastSlots []fastExpr
			for si, cands := range cd.SlotRules {
				if len(cands) == 1 && len(cands[0].condChecks) == 0 && cands[0].tupleIdx < 0 {
					if fastSlots == nil {
						fastSlots = make([]fastExpr, cd.SlotCount)
					}
					fastSlots[si] = cd.RuleExprIRs[cands[0].ruleIdx]
				}
			}
			cd.FastSlotIR = fastSlots
		}
		for _, cands := range cd.SlotRules {
			for _, cand := range cands {
				for _, cc := range cand.condChecks {
					if _, exists := cd.CondExprIRs[cc.condID]; !exists {
						cd.CondExprIRs[cc.condID] = rt.compileExprIR(cc.condExpr, chain, false, -1)
					}
				}
			}
		}
	}
	for _, sub := range cd.NestedDefs {
		subChain := make([]*compiledDef, len(chain)+1)
		copy(subChain, chain)
		subChain[len(chain)] = sub
		rt.compileDefIR(sub, subChain)
	}
}

func (rt *Runtime) compileExprListIR(exprs []ast.Expr, chain []*compiledDef, defaultParamLimit int) []fastExpr {
	if len(exprs) == 0 {
		return nil
	}
	out := make([]fastExpr, len(exprs))
	for i, ex := range exprs {
		out[i] = rt.compileExprIR(ex, chain, false, defaultParamLimit)
	}
	return out
}

func (rt *Runtime) compileNamedArgsIR(named []ast.NamedArg, chain []*compiledDef, defaultParamLimit int) []irNamedArg {
	if len(named) == 0 {
		return nil
	}
	out := make([]irNamedArg, len(named))
	for i, na := range named {
		out[i] = irNamedArg{
			pos:   na.Pos,
			name:  na.Name,
			value: rt.compileExprIR(na.Value, chain, false, defaultParamLimit),
		}
	}
	return out
}

func (rt *Runtime) evalIRNamedArgs(named []irNamedArg, node *NodeInstance, frame *outputFrame) ([]namedArgVal, error) {
	if len(named) == 0 {
		return nil, nil
	}
	out := make([]namedArgVal, len(named))
	for i, na := range named {
		v, err := rt.evalIR(na.value, node, frame)
		if err != nil {
			return nil, err
		}
		if _, isSlot := v.(LazySlot); isSlot {
			v, err = rt.resolveValue(v)
			if err != nil {
				return nil, err
			}
		}
		out[i] = namedArgVal{Name: na.name, Val: v, Pos: na.pos}
	}
	return out, nil
}

func (rt *Runtime) compileIdentIR(name string, pos token.Pos, chain []*compiledDef, skipOwnerSlot bool, defaultParamLimit int) fastExpr {
	curIdx := len(chain) - 1
	for k := curIdx; k >= 0; k-- {
		c := chain[k]
		up := curIdx - k
		if defaultParamLimit >= 0 && k == curIdx {
			if pi, ok := c.paramIndex(name); ok && pi < defaultParamLimit {
				return &irDefParam{up: 0, idx: pi}
			}
			continue
		}
		if pi, ok := c.paramIndex(name); ok {
			return &irDefParam{up: up, idx: pi}
		}
		if !(skipOwnerSlot && k == curIdx) {
			if si, ok := c.lookupSlot(name); ok {
				return &irDefSlot{up: up, slotIdx: si}
			}
		}
		if sub, ok := c.NestedDefs[name]; ok {
			return &irNestedDef{up: up, cd: sub}
		}
		if sub, ok := c.BuiltinNested[name]; ok {
			return &irBuiltinDef{b: sub, ref: &DefRefVal{Name: sub.Name, Builtin: sub}}
		}
		if name == "self" {
			c.UsesSelf = true
			return &irSelf{up: up}
		}
	}
	if topCD, ok := rt.TopDefs[name]; ok {
		return &irTopDef{cd: topCD}
	}
	if b, ok := rt.Builtins[name]; ok {
		return &irBuiltinDef{b: b, ref: &DefRefVal{Name: b.Name, Builtin: b}}
	}
	return &irUnresolved{pos: pos, name: name}
}

func (rt *Runtime) compileExprIR(expr ast.Expr, chain []*compiledDef, skipOwnerSlot bool, defaultParamLimit int) fastExpr {
	switch e := expr.(type) {
	case *ast.IntLit:
		return &irLit{val: boxInt(e.Value)}
	case *ast.FloatLit:
		return &irLit{val: FloatVal{V: e.Value}}
	case *ast.BoolLit:
		return &irLit{val: boxBool(e.Value)}
	case *ast.StrLit:
		return &irLit{val: StrVal{V: e.Value}}
	case *ast.NilLit:
		return &irLit{val: nilVal}
	case *ast.Ident:
		return rt.compileIdentIR(e.Name, e.Pos, chain, skipOwnerSlot, defaultParamLimit)
	case *ast.InterpStr:
		parts := make([]irInterpPart, len(e.Parts))
		for i, p := range e.Parts {
			if p.Expr == nil {
				parts[i] = irInterpPart{text: p.Text}
			} else {
				parts[i] = irInterpPart{expr: rt.compileExprIR(p.Expr, chain, false, defaultParamLimit)}
			}
		}
		return &irInterpStr{parts: parts}
	case *ast.ListLit:
		return &irListLit{elems: rt.compileExprListIR(e.Elems, chain, defaultParamLimit)}
	case *ast.TupleLit:
		return &irTupleLit{elems: rt.compileExprListIR(e.Elems, chain, defaultParamLimit)}
	case *ast.FieldExpr:
		objIR := rt.compileExprIR(e.Object, chain, false, defaultParamLimit)
		if td, ok := objIR.(*irTopDef); ok && len(td.cd.Params) == 0 {
			if sub, exists := td.cd.NestedDefs[e.Field]; exists {
				return &irTopNestedDef{targetCD: td.cd, subCD: sub}
			}
			if sub, exists := td.cd.BuiltinNested[e.Field]; exists {
				return &irBuiltinDef{b: sub, ref: &DefRefVal{Name: sub.Name, Builtin: sub}}
			}
		}
		if bd, ok := objIR.(*irBuiltinDef); ok && bd.b.ParamCount == 0 {
			if sub, exists := bd.b.Nested[e.Field]; exists {
				return &irBuiltinDef{b: sub, ref: &DefRefVal{Name: sub.Name, Builtin: sub}}
			}
		}
		return &irField{
			pos:    e.Pos,
			object: objIR,
			field:  e.Field,
		}
	case *ast.UnaryExpr:
		return &irUnary{
			pos:   e.Pos,
			op:    e.Op,
			right: rt.compileExprIR(e.Right, chain, false, defaultParamLimit),
		}
	case *ast.BinaryExpr:
		return &irBinary{
			pos:   e.Pos,
			op:    e.Op,
			left:  rt.compileExprIR(e.Left, chain, false, defaultParamLimit),
			right: rt.compileExprIR(e.Right, chain, false, defaultParamLimit),
		}
	case *ast.PipeExpr:
		leftIR := rt.compileExprIR(e.Left, chain, false, defaultParamLimit)
		if r, ok := e.Right.(*ast.CallExpr); ok {
			calleeIR := rt.compileExprIR(r.Callee, chain, false, defaultParamLimit)
			restIR := rt.compileExprListIR(r.Args, chain, defaultParamLimit)
			namedIR := rt.compileNamedArgsIR(r.NamedArgs, chain, defaultParamLimit)
			if len(namedIR) == 0 {
				allArgs := make([]fastExpr, 1+len(restIR))
				allArgs[0] = leftIR
				copy(allArgs[1:], restIR)
				switch c := calleeIR.(type) {
				case *irBuiltinDef:
					if c.b.FastCall != nil && (c.b.ParamCount < 0 || c.b.ParamCount == len(allArgs)) {
						return &irDirectBuiltinCall{pos: e.Pos, b: c.b, args: allArgs}
					}
				case *irTopDef:
					if len(c.cd.Decl.Params) == len(allArgs) {
						return &irTrigger{pos: e.Pos, target: &irDirectDefCall{pos: e.Pos, up: -1, subCD: c.cd, args: allArgs}}
					}
				case *irTopNestedDef:
					if len(c.subCD.Decl.Params) == len(allArgs) {
						return &irTrigger{pos: e.Pos, target: &irDirectDefCall{pos: e.Pos, up: -2, targetCD: c.targetCD, subCD: c.subCD, args: allArgs}}
					}
				case *irNestedDef:
					if len(c.cd.Decl.Params) == len(allArgs) {
						return &irTrigger{pos: e.Pos, target: &irDirectDefCall{pos: e.Pos, up: c.up, subCD: c.cd, args: allArgs}}
					}
				}
			}
			// Dynamic callee or named args: evaluate `left` strictly BEFORE `callee` and `restArgs`.
			return &irPipe{
				pos:       e.Pos,
				left:      leftIR,
				right:     calleeIR,
				restArgs:  restIR,
				namedArgs: namedIR,
			}
		}
		rightIR := rt.compileExprIR(e.Right, chain, false, defaultParamLimit)
		switch r := rightIR.(type) {
		case *irBuiltinDef:
			if r.b.FastCall != nil && (r.b.ParamCount < 0 || r.b.ParamCount == 1) {
				return &irDirectBuiltinCall{pos: e.Pos, b: r.b, args: []fastExpr{leftIR}}
			}
		case *irTopDef:
			if len(r.cd.Decl.Params) == 1 {
				return &irTrigger{pos: e.Pos, target: &irDirectDefCall{pos: e.Pos, up: -1, subCD: r.cd, args: []fastExpr{leftIR}}}
			}
		case *irTopNestedDef:
			if len(r.subCD.Decl.Params) == 1 {
				return &irTrigger{pos: e.Pos, target: &irDirectDefCall{pos: e.Pos, up: -2, targetCD: r.targetCD, subCD: r.subCD, args: []fastExpr{leftIR}}}
			}
		case *irNestedDef:
			if len(r.cd.Decl.Params) == 1 {
				return &irTrigger{pos: e.Pos, target: &irDirectDefCall{pos: e.Pos, up: r.up, subCD: r.cd, args: []fastExpr{leftIR}}}
			}
		}
		return &irPipe{
			pos:   e.Pos,
			left:  leftIR,
			right: rightIR,
		}
	case *ast.TernaryExpr:
		return &irTernary{
			cond: rt.compileExprIR(e.Cond, chain, false, defaultParamLimit),
			then: rt.compileExprIR(e.Then, chain, false, defaultParamLimit),
			els:  rt.compileExprIR(e.Else, chain, false, defaultParamLimit),
		}
	case *ast.CallExpr:
		var calleeIR fastExpr
		if id, ok := e.Callee.(*ast.Ident); ok {
			calleeIR = rt.compileIdentIR(id.Name, id.Pos, chain, skipOwnerSlot, defaultParamLimit)
		} else {
			calleeIR = rt.compileExprIR(e.Callee, chain, false, defaultParamLimit)
		}
		argsIR := rt.compileExprListIR(e.Args, chain, defaultParamLimit)
		namedIR := rt.compileNamedArgsIR(e.NamedArgs, chain, defaultParamLimit)
		if len(namedIR) == 0 {
			switch c := calleeIR.(type) {
			case *irTopDef:
				if len(argsIR) == len(c.cd.Decl.Params) {
					return &irDirectDefCall{pos: e.Pos, up: -1, subCD: c.cd, args: argsIR}
				}
			case *irNestedDef:
				if len(argsIR) == len(c.cd.Decl.Params) {
					return &irDirectDefCall{pos: e.Pos, up: c.up, subCD: c.cd, args: argsIR}
				}
			case *irTopNestedDef:
				if len(argsIR) == len(c.subCD.Decl.Params) {
					return &irDirectDefCall{pos: e.Pos, up: -2, targetCD: c.targetCD, subCD: c.subCD, args: argsIR}
				}
			}
		}
		return &irCall{
			pos:       e.Pos,
			callee:    calleeIR,
			args:      argsIR,
			namedArgs: namedIR,
		}
	case *ast.TriggerExpr:
		innerSkip := false
		if skipOwnerSlot {
			switch inner := e.Target.(type) {
			case *ast.Ident:
				innerSkip = true
			case *ast.CallExpr:
				_, innerSkip = inner.Callee.(*ast.Ident)
			}
		}
		targetIR := rt.compileExprIR(e.Target, chain, innerSkip, defaultParamLimit)
		if c, ok := targetIR.(*irCall); ok && len(c.namedArgs) == 0 {
			if bd, ok := c.callee.(*irBuiltinDef); ok && bd.b.FastCall != nil && (bd.b.ParamCount < 0 || len(c.args) == bd.b.ParamCount) {
				return &irDirectBuiltinCall{pos: e.Pos, b: bd.b, args: c.args}
			}
		}
		if bd, ok := targetIR.(*irBuiltinDef); ok && bd.b.FastCall != nil && bd.b.ParamCount == 0 {
			return &irDirectBuiltinCall{pos: e.Pos, b: bd.b}
		}
		return &irTrigger{
			pos:    e.Pos,
			target: targetIR,
		}
	default:
		return &irUnresolved{pos: expr.Position(), name: fmt.Sprintf("%T", expr)}
	}
}

func (rt *Runtime) resolveTopSingleton(cd *compiledDef) (*NodeInstance, error) {
	if cd.SingletonNode != nil {
		return cd.SingletonNode, nil
	}
	inst, err := rt.instantiateUserDef(cd, nil, nil)
	if err != nil {
		return nil, err
	}
	if inst.IsGlobal {
		cd.SingletonNode = inst
	}
	return inst, nil
}

func dupValueSlice(s []Value) []Value {
	if len(s) == 0 {
		return nil
	}
	out := make([]Value, len(s))
	copy(out, s)
	return out
}

func (s *outputFrame) setTail(node *NodeInstance) { s.tailNode = node }

// evalIRArgs evaluates exprs onto rt.argStack and returns (base, args, err).
// Callers must call rt.popArgStack(base) once args are no longer needed (evalIRArgs cleans up on error).
func (rt *Runtime) evalIRArgs(exprs []fastExpr, node *NodeInstance, frame *outputFrame) (int, []Value, error) {
	n := len(exprs)
	base := len(rt.argStack)
	if n == 0 {
		return base, nil, nil
	}
	need := base + n
	if cap(rt.argStack) >= need {
		rt.argStack = rt.argStack[:need]
	} else {
		newCap := cap(rt.argStack) * 2
		if newCap < need {
			newCap = need + 32
		}
		ns := make([]Value, need, newCap)
		copy(ns, rt.argStack)
		rt.argStack = ns
	}
	for i, ex := range exprs {
		v, err := rt.evalIR(ex, node, frame)
		if err != nil {
			clear(rt.argStack[base:need])
			rt.argStack = rt.argStack[:base]
			return base, nil, err
		}
		if _, isSlot := v.(LazySlot); isSlot {
			v, err = rt.resolveValue(v)
			if err != nil {
				clear(rt.argStack[base:need])
				rt.argStack = rt.argStack[:base]
				return base, nil, err
			}
		}
		rt.argStack[base+i] = v
	}
	return base, rt.argStack[base:need], nil
}

func (rt *Runtime) popArgStack(base int) {
	if len(rt.argStack) > base {
		clear(rt.argStack[base:])
		rt.argStack = rt.argStack[:base]
	}
}

func (rt *Runtime) evalIRListOwned(exprs []fastExpr, node *NodeInstance, frame *outputFrame) ([]Value, error) {
	n := len(exprs)
	if n == 0 {
		return nil, nil
	}
	out := make([]Value, n)
	for i, ex := range exprs {
		v, err := rt.evalIR(ex, node, frame)
		if err != nil {
			return nil, err
		}
		if _, isSlot := v.(LazySlot); isSlot {
			v, err = rt.resolveValue(v)
			if err != nil {
				return nil, err
			}
		}
		out[i] = v
	}
	return out, nil
}

func (rt *Runtime) evalIRTail(expr fastExpr, node *NodeInstance, frame *outputFrame) (Value, error) {
	for {
		switch e := expr.(type) {
		case *irTernary:
			cond, err := rt.evalIR(e.cond, node, frame)
			if err != nil {
				return nil, err
			}
			if _, ok := cond.(LazySlot); ok {
				cond, err = rt.resolveValue(cond)
				if err != nil {
					return nil, err
				}
			}
			if IsTruthy(cond) {
				expr = e.then
			} else {
				expr = e.els
			}
			continue

		case *irDirectBuiltinCall:
			base, args, err := rt.evalIRArgs(e.args, node, frame)
			if err != nil {
				return nil, err
			}
			if err := rt.resolveArgsInPlace(args); err != nil {
				rt.popArgStack(base)
				return nil, err
			}
			res, err := e.b.FastCall(rt, args)
			rt.popArgStack(base)
			return res, err

		case *irTrigger:
			// Fast 0-arg builtin trigger without FastCall
			if bd, isBuiltin := e.target.(*irBuiltinDef); isBuiltin && bd.b != nil && bd.b.ParamCount == 0 && bd.b.OnTrigger != nil {
				return bd.b.OnTrigger(rt, rt.zeroBuiltinNode(bd.b))
			}
			// Only a private transient execution node (not using `self`) may be overwritten on a tail call.
			if dc, isDirect := e.target.(*irDirectDefCall); isDirect {
				var parent *NodeInstance
				if dc.up == -2 {
					var err error
					parent, err = rt.resolveTopSingleton(dc.targetCD)
					if err != nil {
						return nil, err
					}
				} else if dc.up >= 0 {
					parent = node
					for i := 0; i < dc.up; i++ {
						parent = parent.Parent
					}
				}
				base, defArgs, err := rt.evalIRArgs(dc.args, node, frame)
				if err != nil {
					return nil, err
				}
				isGlobalSingleton := len(defArgs) == 0 && (parent == nil || parent.IsGlobal)
				if !isGlobalSingleton && parent == node.Parent && node.transient && !node.Escaped && !dc.subCD.UsesSelf && dc.subCD.Output != nil {
					if okReuse, err := rt.prepareInPlaceReuseO1(node, defArgs); err != nil {
						rt.popArgStack(base)
						return nil, err
					} else if okReuse {
						rt.reuseNodeInPlace(node, dc.subCD, defArgs)
						rt.popArgStack(base)
						frame.setTail(node)
						return nil, nil
					}
				}
				if !isGlobalSingleton && !dc.subCD.UsesSelf && dc.subCD.Output != nil && frame != nil {
					if err := rt.resolveArgsInPlace(defArgs); err != nil {
						rt.popArgStack(base)
						return nil, err
					}
					inst := rt.acquireNode(dc.subCD, parent, defArgs, true)
					rt.popArgStack(base)
					if frame.transientCount < len(frame.transientNodes) {
						frame.transientNodes[frame.transientCount] = inst
						frame.transientCount++
					}
					frame.setTail(inst)
					return nil, nil
				}
				inst, err := rt.instantiateUserDef(dc.subCD, parent, defArgs)
				rt.popArgStack(base)
				if err != nil {
					return nil, err
				}
				return rt.triggerValueIR(inst, e.pos, frame)
			}
			// General CallExpr tail path (positional only): pooled callbacks & builtins
			if c, isCall := e.target.(*irCall); isCall && len(c.namedArgs) == 0 {
				calleeVal, err := rt.evalIR(c.callee, node, frame)
				if err != nil {
					return nil, err
				}
				if _, ok := calleeVal.(LazySlot); ok {
					calleeVal, err = rt.resolveValue(calleeVal)
					if err != nil {
						return nil, err
					}
				}
				base, defArgs, err := rt.evalIRArgs(c.args, node, frame)
				if err != nil {
					return nil, err
				}
				if ref, isRef := calleeVal.(*DefRefVal); isRef {
					if ref.Compiled != nil && !ref.Compiled.HasDefaults && len(defArgs) == len(ref.Compiled.Params) {
						isGlobalSingleton := len(defArgs) == 0 && (ref.Parent == nil || ref.Parent.IsGlobal)
						if !isGlobalSingleton && ref.Parent == node.Parent && node.transient && !node.Escaped && !ref.Compiled.UsesSelf && ref.Compiled.Output != nil {
							if okReuse, err := rt.prepareInPlaceReuseO1(node, defArgs); err != nil {
								rt.popArgStack(base)
								return nil, err
							} else if okReuse {
								rt.reuseNodeInPlace(node, ref.Compiled, defArgs)
								rt.popArgStack(base)
								frame.setTail(node)
								return nil, nil
							}
						}
						if !isGlobalSingleton && !ref.Compiled.UsesSelf && ref.Compiled.Output != nil && frame != nil {
							if err := rt.resolveArgsInPlace(defArgs); err != nil {
								rt.popArgStack(base)
								return nil, err
							}
							inst := rt.acquireNode(ref.Compiled, ref.Parent, defArgs, true)
							rt.popArgStack(base)
							if frame.transientCount < len(frame.transientNodes) {
								frame.transientNodes[frame.transientCount] = inst
								frame.transientCount++
							}
							frame.setTail(inst)
							return nil, nil
						}
					} else if ref.Builtin != nil && ref.Builtin.OnTrigger != nil && (ref.Builtin.ParamCount < 0 || len(defArgs) == ref.Builtin.ParamCount) {
						if err := rt.resolveArgsInPlace(defArgs); err != nil {
							rt.popArgStack(base)
							return nil, err
						}
						if ref.Builtin.FastCall != nil {
							val, err := ref.Builtin.FastCall(rt, defArgs)
							rt.popArgStack(base)
							return val, err
						}
						inst := rt.acquireBuiltinNode(ref.Builtin, ref.Parent, defArgs, true)
						rt.popArgStack(base)
						val, err := ref.Builtin.OnTrigger(rt, inst)
						if err != nil {
							rt.releaseNode(inst)
							return nil, err
						}
						val = unwrapOrMarkEscape(val)
						if inst.Escaped {
							markNodeEscapedDeps(inst)
						} else {
							rt.releaseNode(inst)
						}
						return val, nil
					}
				}
				owned := dupValueSlice(defArgs)
				rt.popArgStack(base)
				instVal, err := rt.evalCallValue(calleeVal, owned, nil, c.pos)
				if err != nil {
					return nil, err
				}
				return rt.triggerValueIR(instVal, e.pos, frame)
			}
			targetVal, err := rt.evalIR(e.target, node, frame)
			if err != nil {
				return nil, err
			}
			return rt.triggerValueIR(targetVal, e.pos, frame)

		case *irPipe:
			leftVal, err := rt.evalIR(e.left, node, frame)
			if err != nil {
				return nil, err
			}
			if _, isSlot := leftVal.(LazySlot); isSlot {
				leftVal, err = rt.resolveValue(leftVal)
				if err != nil {
					return nil, err
				}
			}
			rightVal, err := rt.evalIR(e.right, node, frame)
			if err != nil {
				return nil, err
			}
			if _, isSlot := rightVal.(LazySlot); isSlot {
				rightVal, err = rt.resolveValue(rightVal)
				if err != nil {
					return nil, err
				}
			}
			if len(e.restArgs) == 0 && len(e.namedArgs) == 0 {
				return rt.callCallbackIR(rightVal, []Value{leftVal}, e.pos, frame)
			}
			restVals, err := rt.evalIRListOwned(e.restArgs, node, frame)
			if err != nil {
				return nil, err
			}
			named, err := rt.evalIRNamedArgs(e.namedArgs, node, frame)
			if err != nil {
				return nil, err
			}
			allArgs := make([]Value, 1+len(restVals))
			allArgs[0] = leftVal
			copy(allArgs[1:], restVals)
			instVal, err := rt.evalCallValue(rightVal, allArgs, named, e.pos)
			if err != nil {
				return nil, err
			}
			return rt.triggerValueIR(instVal, e.pos, frame)

		default:
			return rt.evalIR(expr, node, frame)
		}
	}
}

func (rt *Runtime) reuseNodeInPlace(node *NodeInstance, cd *compiledDef, defArgs []Value) {
	// Captured calls in the next activation must see a fresh lexical environment.
	node.ID = rt.allocID()
	node.Name = cd.Decl.Name
	node.Compiled = cd
	oldArgLen := len(node.ArgList)
	if len(defArgs) > 0 {
		if cap(node.ArgList) >= len(defArgs) {
			node.ArgList = node.ArgList[:len(defArgs)]
			copy(node.ArgList, defArgs)
			if oldArgLen > len(defArgs) {
				clear(node.ArgList[len(defArgs):oldArgLen])
			}
		} else {
			node.ArgList = dupValueSlice(defArgs)
		}
	} else if oldArgLen > 0 {
		clear(node.ArgList)
		node.ArgList = node.ArgList[:0]
	}
	if cd.SlotCount > 0 {
		if cap(node.Slots) >= cd.SlotCount {
			oldSlotLen := len(node.Slots)
			if oldSlotLen > cd.SlotCount {
				clear(node.Slots[cd.SlotCount:oldSlotLen])
			}
			node.Slots = node.Slots[:cd.SlotCount]
			clear(node.Slots)
		} else {
			node.Slots = make([]LazyThunk, cd.SlotCount)
		}
	} else if len(node.Slots) > 0 {
		clear(node.Slots)
		node.Slots = node.Slots[:0]
	}
	if len(node.Rules) > 0 {
		clear(node.Rules)
		node.Rules = node.Rules[:0]
	}
	if len(node.Conds) > 0 {
		clear(node.Conds)
		node.Conds = node.Conds[:0]
	}
	node.defaultState = stateUnforced
	node.defaultVal = nil
}

// prepareInPlaceReuseO1 resolves all LazySlot parameter fields before clearing `node.Slots`,
// and ensures no escaping closure/node references `node` before reusing it in place.
func (rt *Runtime) prepareInPlaceReuseO1(node *NodeInstance, defArgs []Value) (bool, error) {
	for i, a := range defArgs {
		switch x := a.(type) {
		case LazySlot:
			v, err := rt.resolveValue(a)
			if err != nil {
				return false, err
			}
			v = unwrapOrMarkEscape(v)
			defArgs[i] = v
		case *DefRefVal:
			if x != nil {
				markEscaped(x.Parent)
			}
		case *NodeInstance:
			markEscaped(x)
		}
		if node.Escaped {
			return false, nil
		}
	}
	return !node.Escaped, nil
}

func (rt *Runtime) triggerValueIR(v Value, pos token.Pos, frame *outputFrame) (Value, error) {
	if _, ok := v.(LazySlot); ok {
		var err error
		v, err = rt.resolveValue(v)
		if err != nil {
			return nil, err
		}
	}
	if ref, ok := v.(*DefRefVal); ok {
		if ref.Builtin != nil && ref.Builtin.FastCall != nil && ref.Builtin.ParamCount == 0 {
			return ref.Builtin.FastCall(rt, nil)
		}
		inst, err := rt.instantiateZeroArgRef(ref, pos)
		if err != nil {
			return nil, err
		}
		v = inst
	}
	if inst, ok := v.(*NodeInstance); ok && inst.Builtin == nil && inst.Compiled != nil && inst.Compiled.Output != nil {
		if inst.transient && !inst.Compiled.UsesSelf {
			if frame != nil {
				frame.setTail(inst)
				return nil, nil
			}
			return rt.evalOutput(inst)
		}
		return rt.triggerNode(inst)
	}
	return rt.triggerValue(v)
}

func (rt *Runtime) callCallbackIR(cb Value, args []Value, pos token.Pos, frame *outputFrame) (Value, error) {
	if _, ok := cb.(LazySlot); ok {
		var err error
		cb, err = rt.resolveValue(cb)
		if err != nil {
			return nil, err
		}
	}
	if len(args) == 0 {
		return rt.triggerValueIR(cb, pos, frame)
	}
	if ref, ok := cb.(*DefRefVal); ok {
		if ref.Compiled != nil && !ref.Compiled.HasDefaults && !ref.Compiled.UsesSelf && len(ref.Compiled.Params) == len(args) && ref.Compiled.Output != nil {
			resolved, err := rt.resolveArgsIfNeeded(args)
			if err != nil {
				return nil, err
			}
			if frame != nil && frame.transientCount < len(frame.transientNodes) {
				inst := rt.acquireNode(ref.Compiled, ref.Parent, resolved, true)
				frame.transientNodes[frame.transientCount] = inst
				frame.transientCount++
				frame.setTail(inst)
				return nil, nil
			}
			inst := rt.acquireNode(ref.Compiled, ref.Parent, resolved, true)
			val, err := rt.evalOutput(inst)
			if err != nil {
				rt.releaseNode(inst)
				return nil, err
			}
			val = unwrapOrMarkEscape(val)
			if inst.Escaped {
				markNodeEscapedDeps(inst)
			} else {
				rt.releaseNode(inst)
			}
			return val, nil
		}
		if ref.Builtin != nil && ref.Builtin.OnTrigger != nil && (ref.Builtin.ParamCount < 0 || len(args) == ref.Builtin.ParamCount) {
			resolved, err := rt.resolveArgsIfNeeded(args)
			if err != nil {
				return nil, err
			}
			if ref.Builtin.FastCall != nil {
				return ref.Builtin.FastCall(rt, resolved)
			}
			inst := rt.acquireBuiltinNode(ref.Builtin, ref.Parent, resolved, true)
			val, err := ref.Builtin.OnTrigger(rt, inst)
			if err != nil {
				rt.releaseNode(inst)
				return nil, err
			}
			val = unwrapOrMarkEscape(val)
			if inst.Escaped {
				markNodeEscapedDeps(inst)
			} else {
				rt.releaseNode(inst)
			}
			return val, nil
		}
	}
	instVal, err := rt.evalCallValue(cb, args, nil, pos)
	if err != nil {
		return nil, err
	}
	return rt.triggerValueIR(instVal, pos, frame)
}

func (rt *Runtime) evalIR(expr fastExpr, node *NodeInstance, frame *outputFrame) (Value, error) {
	switch e := expr.(type) {
	case *irConsume:
		return e.run(rt, node, frame)
	case *irLit:
		return e.val, nil

	case *irDefParam:
		cur := node
		for i := 0; i < e.up; i++ {
			cur = cur.Parent
		}
		v := cur.ArgList[e.idx]
		if v == nil {
			return nil, fmt.Errorf("parameter %q referenced before initialization in default expression", cur.Compiled.Params[e.idx])
		}
		return v, nil

	case *irDefSlot:
		cur := node
		for i := 0; i < e.up; i++ {
			cur = cur.Parent
		}
		return LazySlot{Owner: cur, SlotIdx: e.slotIdx}, nil

	case *irNestedDef:
		cur := node
		for i := 0; i < e.up; i++ {
			cur = cur.Parent
		}
		markEscaped(cur)
		if isZeroArgDataDef(e.cd) {
			return rt.instantiateUserDef(e.cd, cur, nil)
		}
		return &DefRefVal{Name: e.cd.Decl.Name, Compiled: e.cd, Parent: cur}, nil

	case *irTopNestedDef:
		parent, err := rt.resolveTopSingleton(e.targetCD)
		if err != nil {
			return nil, err
		}
		if isZeroArgDataDef(e.subCD) {
			return rt.instantiateUserDef(e.subCD, parent, nil)
		}
		return &DefRefVal{Name: e.subCD.Decl.Name, Compiled: e.subCD, Parent: parent}, nil

	case *irSelf:
		for i := 0; i < e.up; i++ {
			node = node.Parent
		}
		markEscaped(node)
		return node, nil

	case *irDirectDefCall:
		var parent *NodeInstance
		if e.up == -2 {
			var err error
			parent, err = rt.resolveTopSingleton(e.targetCD)
			if err != nil {
				return nil, err
			}
		} else if e.up >= 0 {
			parent = node
			for i := 0; i < e.up; i++ {
				parent = parent.Parent
			}
		}
		base, args, err := rt.evalIRArgs(e.args, node, frame)
		if err != nil {
			return nil, err
		}
		inst, err := rt.instantiateUserDef(e.subCD, parent, args)
		rt.popArgStack(base)
		return inst, err

	case *irDirectBuiltinCall:
		base, args, err := rt.evalIRArgs(e.args, node, frame)
		if err != nil {
			return nil, err
		}
		if err := rt.resolveArgsInPlace(args); err != nil {
			rt.popArgStack(base)
			return nil, err
		}
		res, err := e.b.FastCall(rt, args)
		rt.popArgStack(base)
		return res, err

	case *irTopDef:
		if isZeroArgDataDef(e.cd) {
			return rt.resolveTopSingleton(e.cd)
		}
		if e.cd.SingletonRef != nil {
			return e.cd.SingletonRef, nil
		}
		return &DefRefVal{Name: e.cd.Decl.Name, Compiled: e.cd}, nil

	case *irBuiltinDef:
		return e.ref, nil

	case *irUnresolved:
		return nil, newRuntimeErr(ErrUndefined, e.pos, "undefined identifier %q", e.name)

	case *irInterpStr:
		var sb strings.Builder
		for _, p := range e.parts {
			if p.expr == nil {
				sb.WriteString(p.text)
			} else {
				v, err := rt.evalIR(p.expr, node, frame)
				if err != nil {
					return nil, err
				}
				if hasLazySlot(v) {
					v, err = rt.deepResolveValue(v)
					if err != nil {
						return nil, err
					}
				}
				sb.WriteString(v.Display())
			}
		}
		return StrVal{V: sb.String()}, nil

	case *irListLit:
		base, elems, err := rt.evalIRArgs(e.elems, node, frame)
		if err != nil {
			return nil, err
		}
		for i, el := range elems {
			if _, isSlot := el.(LazySlot); isSlot {
				el, err = rt.resolveValue(el)
				if err != nil {
					rt.popArgStack(base)
					return nil, err
				}
			}
			elems[i] = unwrapOrMarkEscape(el)
		}
		lv := NewListVal(elems)
		rt.popArgStack(base)
		return lv, nil

	case *irTupleLit:
		elems, err := rt.evalIRListOwned(e.elems, node, frame)
		if err != nil {
			return nil, err
		}
		for i, el := range elems {
			if _, isSlot := el.(LazySlot); isSlot {
				el, err = rt.resolveValue(el)
				if err != nil {
					return nil, err
				}
			}
			elems[i] = unwrapOrMarkEscape(el)
		}
		return &TupleVal{Elems: elems}, nil

	case *irField:
		obj, err := rt.evalIR(e.object, node, frame)
		if err != nil {
			return nil, err
		}
		return rt.evalFieldAccess(obj, e.field, e.pos)

	case *irUnary:
		rv, err := rt.evalIR(e.right, node, frame)
		if err != nil {
			return nil, err
		}
		if _, ok := rv.(LazySlot); ok {
			rv, err = rt.resolveValue(rv)
			if err != nil {
				return nil, err
			}
		}
		switch e.op {
		case token.MINUS:
			switch n := rv.(type) {
			case IntVal:
				return boxInt(-n.V), nil
			case FloatVal:
				return FloatVal{V: -n.V}, nil
			default:
				return nil, newRuntimeErr(ErrType, e.pos, "unary `-` expects number, got %s", rv.TypeName())
			}
		case token.BANG:
			return boxBool(!IsTruthy(rv)), nil
		case token.TILDE:
			if n, ok := rv.(IntVal); ok {
				return boxInt(^n.V), nil
			}
			return nil, newRuntimeErr(ErrType, e.pos, "unary `~` expects Int, got %s", rv.TypeName())
		default:
			return nil, newRuntimeErr(ErrType, e.pos, "unknown unary op %s", e.op)
		}

	case *irBinary:
		return rt.evalBinaryIR(e, node, frame)

	case *irPipe:
		leftVal, err := rt.evalIR(e.left, node, frame)
		if err != nil {
			return nil, err
		}
		if _, isSlot := leftVal.(LazySlot); isSlot {
			leftVal, err = rt.resolveValue(leftVal)
			if err != nil {
				return nil, err
			}
		}
		rightVal, err := rt.evalIR(e.right, node, frame)
		if err != nil {
			return nil, err
		}
		if _, isSlot := rightVal.(LazySlot); isSlot {
			rightVal, err = rt.resolveValue(rightVal)
			if err != nil {
				return nil, err
			}
		}
		if len(e.restArgs) == 0 && len(e.namedArgs) == 0 {
			return rt.callCallbackIR(rightVal, []Value{leftVal}, e.pos, nil)
		}
		restVals, err := rt.evalIRListOwned(e.restArgs, node, frame)
		if err != nil {
			return nil, err
		}
		named, err := rt.evalIRNamedArgs(e.namedArgs, node, frame)
		if err != nil {
			return nil, err
		}
		allArgs := make([]Value, 1+len(restVals))
		allArgs[0] = leftVal
		copy(allArgs[1:], restVals)
		instVal, err := rt.evalCallValue(rightVal, allArgs, named, e.pos)
		if err != nil {
			return nil, err
		}
		return rt.triggerValueIR(instVal, e.pos, nil)

	case *irTernary:
		cond, err := rt.evalIR(e.cond, node, frame)
		if err != nil {
			return nil, err
		}
		if _, ok := cond.(LazySlot); ok {
			cond, err = rt.resolveValue(cond)
			if err != nil {
				return nil, err
			}
		}
		if IsTruthy(cond) {
			return rt.evalIR(e.then, node, frame)
		}
		return rt.evalIR(e.els, node, frame)

	case *irCall:
		calleeVal, err := rt.evalIR(e.callee, node, frame)
		if err != nil {
			return nil, err
		}
		if _, isSlot := calleeVal.(LazySlot); isSlot {
			calleeVal, err = rt.resolveValue(calleeVal)
			if err != nil {
				return nil, err
			}
		}
		args, err := rt.evalIRListOwned(e.args, node, frame)
		if err != nil {
			return nil, err
		}
		named, err := rt.evalIRNamedArgs(e.namedArgs, node, frame)
		if err != nil {
			return nil, err
		}
		return rt.evalCallValue(calleeVal, args, named, e.pos)

	case *irTrigger:
		// Fast 0-arg builtin trigger without FastCall
		if bd, isBuiltin := e.target.(*irBuiltinDef); isBuiltin && bd.b != nil && bd.b.ParamCount == 0 && bd.b.OnTrigger != nil {
			return bd.b.OnTrigger(rt, rt.zeroBuiltinNode(bd.b))
		}
		// Fast non-tail pooled def(args): execution with O(1) escape-safe NodeInstance recycling!
		if dc, isDirect := e.target.(*irDirectDefCall); isDirect && !dc.subCD.UsesSelf && len(dc.subCD.Decl.Params) > 0 && dc.subCD.Output != nil {
			var parent *NodeInstance
			if dc.up == -2 {
				var err error
				parent, err = rt.resolveTopSingleton(dc.targetCD)
				if err != nil {
					return nil, err
				}
			} else if dc.up >= 0 {
				parent = node
				for i := 0; i < dc.up; i++ {
					parent = parent.Parent
				}
			}
			base, defArgs, err := rt.evalIRArgs(dc.args, node, frame)
			if err != nil {
				return nil, err
			}
			if err := rt.resolveArgsInPlace(defArgs); err != nil {
				rt.popArgStack(base)
				return nil, err
			}
			inst := rt.acquireNode(dc.subCD, parent, defArgs, true)
			rt.popArgStack(base)
			val, err := rt.evalOutput(inst)
			if err != nil {
				rt.releaseNode(inst)
				return nil, err
			}
			val = unwrapOrMarkEscape(val)
			if inst.Escaped {
				markNodeEscapedDeps(inst)
			} else {
				rt.releaseNode(inst)
			}
			return val, nil
		}
		// Fast non-tail pooled callback & builtin trigger (`cb(args...):`, `parse_int(raw):`)
		if c, isCall := e.target.(*irCall); isCall && len(c.namedArgs) == 0 {
			calleeVal, err := rt.evalIR(c.callee, node, frame)
			if err != nil {
				return nil, err
			}
			if _, ok := calleeVal.(LazySlot); ok {
				calleeVal, err = rt.resolveValue(calleeVal)
				if err != nil {
					return nil, err
				}
			}
			base, defArgs, err := rt.evalIRArgs(c.args, node, frame)
			if err != nil {
				return nil, err
			}
			if ref, isRef := calleeVal.(*DefRefVal); isRef {
				if ref.Compiled != nil && !ref.Compiled.HasDefaults && !ref.Compiled.UsesSelf && len(ref.Compiled.Params) > 0 && len(defArgs) == len(ref.Compiled.Params) && ref.Compiled.Output != nil {
					if err := rt.resolveArgsInPlace(defArgs); err != nil {
						rt.popArgStack(base)
						return nil, err
					}
					inst := rt.acquireNode(ref.Compiled, ref.Parent, defArgs, true)
					rt.popArgStack(base)
					val, err := rt.evalOutput(inst)
					if err != nil {
						rt.releaseNode(inst)
						return nil, err
					}
					val = unwrapOrMarkEscape(val)
					if inst.Escaped {
						markNodeEscapedDeps(inst)
					} else {
						rt.releaseNode(inst)
					}
					return val, nil
				}
				if ref.Builtin != nil && ref.Builtin.OnTrigger != nil && (ref.Builtin.ParamCount < 0 || len(defArgs) == ref.Builtin.ParamCount) {
					if err := rt.resolveArgsInPlace(defArgs); err != nil {
						rt.popArgStack(base)
						return nil, err
					}
					if ref.Builtin.FastCall != nil {
						val, err := ref.Builtin.FastCall(rt, defArgs)
						rt.popArgStack(base)
						return val, err
					}
					inst := rt.acquireBuiltinNode(ref.Builtin, ref.Parent, defArgs, true)
					rt.popArgStack(base)
					val, err := ref.Builtin.OnTrigger(rt, inst)
					if err != nil {
						rt.releaseNode(inst)
						return nil, err
					}
					val = unwrapOrMarkEscape(val)
					if inst.Escaped {
						markNodeEscapedDeps(inst)
					} else {
						rt.releaseNode(inst)
					}
					return val, nil
				}
			}
			owned := dupValueSlice(defArgs)
			rt.popArgStack(base)
			instVal, err := rt.evalCallValue(calleeVal, owned, nil, c.pos)
			if err != nil {
				return nil, err
			}
			return rt.triggerValueIR(instVal, e.pos, nil)
		}
		targetVal, err := rt.evalIR(e.target, node, frame)
		if err != nil {
			return nil, err
		}
		return rt.triggerValueIR(targetVal, e.pos, nil)

	default:
		return nil, fmt.Errorf("internal: unexpected fastExpr %T", expr)
	}
}

func (rt *Runtime) evalBinaryIR(e *irBinary, node *NodeInstance, frame *outputFrame) (Value, error) {
	if e.op == token.AND {
		lv, err := rt.evalIR(e.left, node, frame)
		if err != nil {
			return nil, err
		}
		if _, ok := lv.(LazySlot); ok {
			lv, err = rt.resolveValue(lv)
			if err != nil {
				return nil, err
			}
		}
		if !IsTruthy(lv) {
			return falseVal, nil
		}
		rv, err := rt.evalIR(e.right, node, frame)
		if err != nil {
			return nil, err
		}
		if _, ok := rv.(LazySlot); ok {
			rv, err = rt.resolveValue(rv)
			if err != nil {
				return nil, err
			}
		}
		return boxBool(IsTruthy(rv)), nil
	}
	if e.op == token.OR {
		lv, err := rt.evalIR(e.left, node, frame)
		if err != nil {
			return nil, err
		}
		if _, ok := lv.(LazySlot); ok {
			lv, err = rt.resolveValue(lv)
			if err != nil {
				return nil, err
			}
		}
		if IsTruthy(lv) {
			return trueVal, nil
		}
		rv, err := rt.evalIR(e.right, node, frame)
		if err != nil {
			return nil, err
		}
		if _, ok := rv.(LazySlot); ok {
			rv, err = rt.resolveValue(rv)
			if err != nil {
				return nil, err
			}
		}
		return boxBool(IsTruthy(rv)), nil
	}

	lv, err := rt.evalIR(e.left, node, frame)
	if err != nil {
		return nil, err
	}
	if _, isSlot := lv.(LazySlot); isSlot {
		lv, err = rt.resolveValue(lv)
		if err != nil {
			return nil, err
		}
	}
	rv, err := rt.evalIR(e.right, node, frame)
	if err != nil {
		return nil, err
	}
	if _, isSlot := rv.(LazySlot); isSlot {
		rv, err = rt.resolveValue(rv)
		if err != nil {
			return nil, err
		}
	}

	switch e.op {
	case token.EQ:
		if li, ok1 := lv.(IntVal); ok1 {
			if ri, ok2 := rv.(IntVal); ok2 {
				return boxBool(li.V == ri.V), nil
			}
		}
		if hasLazySlot(lv) {
			lv, err = rt.deepResolveValue(lv)
			if err != nil {
				return nil, err
			}
		}
		if hasLazySlot(rv) {
			rv, err = rt.deepResolveValue(rv)
			if err != nil {
				return nil, err
			}
		}
		return boxBool(lv.Equal(rv)), nil
	case token.NEQ:
		if li, ok1 := lv.(IntVal); ok1 {
			if ri, ok2 := rv.(IntVal); ok2 {
				return boxBool(li.V != ri.V), nil
			}
		}
		if hasLazySlot(lv) {
			lv, err = rt.deepResolveValue(lv)
			if err != nil {
				return nil, err
			}
		}
		if hasLazySlot(rv) {
			rv, err = rt.deepResolveValue(rv)
			if err != nil {
				return nil, err
			}
		}
		return boxBool(!lv.Equal(rv)), nil
	case token.LT, token.LTE, token.GT, token.GTE:
		if li, ok1 := lv.(IntVal); ok1 {
			if ri, ok2 := rv.(IntVal); ok2 {
				switch e.op {
				case token.LT:
					return boxBool(li.V < ri.V), nil
				case token.LTE:
					return boxBool(li.V <= ri.V), nil
				case token.GT:
					return boxBool(li.V > ri.V), nil
				case token.GTE:
					return boxBool(li.V >= ri.V), nil
				}
			}
		}
		if hasLazySlot(lv) {
			lv, err = rt.deepResolveValue(lv)
			if err != nil {
				return nil, err
			}
		}
		if hasLazySlot(rv) {
			rv, err = rt.deepResolveValue(rv)
			if err != nil {
				return nil, err
			}
		}
		cmp, err := compareNums(lv, rv)
		if err != nil {
			return nil, wrapRuntimePos(e.pos, err)
		}
		switch e.op {
		case token.LT:
			return boxBool(cmp < 0), nil
		case token.LTE:
			return boxBool(cmp <= 0), nil
		case token.GT:
			return boxBool(cmp > 0), nil
		case token.GTE:
			return boxBool(cmp >= 0), nil
		}
	case token.PLUS:
		if li, ok1 := lv.(IntVal); ok1 {
			if ri, ok2 := rv.(IntVal); ok2 {
				return boxInt(li.V + ri.V), nil
			}
		}
		if ls, ok := lv.(StrVal); ok {
			if rs, ok := rv.(StrVal); ok {
				return StrVal{V: ls.V + rs.V}, nil
			}
		}
		if _, ok := lv.(LazySlot); ok {
			lv, err = rt.resolveValue(lv)
			if err != nil {
				return nil, err
			}
		}
		if _, ok := rv.(LazySlot); ok {
			rv, err = rt.resolveValue(rv)
			if err != nil {
				return nil, err
			}
		}
		if ls, ok := lv.(StrVal); ok {
			if rs, ok := rv.(StrVal); ok {
				return StrVal{V: ls.V + rs.V}, nil
			}
		}
		return evalArithBoxed(lv, rv, token.PLUS, e.pos)
	case token.MINUS:
		if li, ok1 := lv.(IntVal); ok1 {
			if ri, ok2 := rv.(IntVal); ok2 {
				return boxInt(li.V - ri.V), nil
			}
		}
		if _, ok := lv.(LazySlot); ok {
			lv, err = rt.resolveValue(lv)
			if err != nil {
				return nil, err
			}
		}
		if _, ok := rv.(LazySlot); ok {
			rv, err = rt.resolveValue(rv)
			if err != nil {
				return nil, err
			}
		}
		return evalArithBoxed(lv, rv, token.MINUS, e.pos)
	case token.STAR, token.SLASH, token.PERCENT:
		if li, ok1 := lv.(IntVal); ok1 {
			if ri, ok2 := rv.(IntVal); ok2 {
				switch e.op {
				case token.STAR:
					return boxInt(li.V * ri.V), nil
				case token.SLASH:
					if ri.V == 0 {
						return nil, newRuntimeErr(ErrDivZero, e.pos, "division by zero")
					}
					return boxInt(li.V / ri.V), nil
				case token.PERCENT:
					if ri.V == 0 {
						return nil, newRuntimeErr(ErrModZero, e.pos, "modulo by zero")
					}
					return boxInt(li.V % ri.V), nil
				}
			}
		}
		if _, ok := lv.(LazySlot); ok {
			lv, err = rt.resolveValue(lv)
			if err != nil {
				return nil, err
			}
		}
		if _, ok := rv.(LazySlot); ok {
			rv, err = rt.resolveValue(rv)
			if err != nil {
				return nil, err
			}
		}
		return evalArithBoxed(lv, rv, e.op, e.pos)
	case token.BIT_AND, token.BIT_OR, token.BIT_XOR, token.SHL, token.SHR, token.USHR:
		if _, ok := lv.(LazySlot); ok {
			lv, err = rt.resolveValue(lv)
			if err != nil {
				return nil, err
			}
		}
		if _, ok := rv.(LazySlot); ok {
			rv, err = rt.resolveValue(rv)
			if err != nil {
				return nil, err
			}
		}
		li, ok1 := lv.(IntVal)
		ri, ok2 := rv.(IntVal)
		if !ok1 || !ok2 {
			return nil, newRuntimeErr(ErrType, e.pos, "bitwise operator %s requires Int operands, got %s and %s", e.op, lv.TypeName(), rv.TypeName())
		}
		switch e.op {
		case token.BIT_AND:
			return boxInt(li.V & ri.V), nil
		case token.BIT_OR:
			return boxInt(li.V | ri.V), nil
		case token.BIT_XOR:
			return boxInt(li.V ^ ri.V), nil
		case token.SHL:
			if ri.V < 0 {
				return nil, newRuntimeErr(ErrNegShift, e.pos, "negative shift count %d", ri.V)
			}
			return boxInt(li.V << uint(ri.V)), nil
		case token.SHR:
			if ri.V < 0 {
				return nil, newRuntimeErr(ErrNegShift, e.pos, "negative shift count %d", ri.V)
			}
			return boxInt(li.V >> uint(ri.V)), nil
		case token.USHR:
			if ri.V < 0 {
				return nil, newRuntimeErr(ErrNegShift, e.pos, "negative shift count %d", ri.V)
			}
			return boxInt(int64(uint64(li.V) >> uint(ri.V))), nil
		}
	}
	return nil, newRuntimeErr(ErrType, e.pos, "unsupported binary operator %s", e.op)
}

func evalArithBoxed(lv, rv Value, op token.Type, pos token.Pos) (Value, error) {
	if li, ok1 := lv.(IntVal); ok1 {
		if ri, ok2 := rv.(IntVal); ok2 {
			switch op {
			case token.PLUS:
				return boxInt(li.V + ri.V), nil
			case token.MINUS:
				return boxInt(li.V - ri.V), nil
			case token.STAR:
				return boxInt(li.V * ri.V), nil
			case token.SLASH:
				if ri.V == 0 {
					return nil, newRuntimeErr(ErrDivZero, pos, "division by zero")
				}
				return boxInt(li.V / ri.V), nil
			case token.PERCENT:
				if ri.V == 0 {
					return nil, newRuntimeErr(ErrModZero, pos, "modulo by zero")
				}
				return boxInt(li.V % ri.V), nil
			}
		}
	}
	return evalArith(lv, rv, op, pos)
}
