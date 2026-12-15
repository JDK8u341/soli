package eval

import (
	"fmt"
)

const vmBind = -2 // construct a node using default argument bytecode

// Compile a separate temp window for each resumable expression. A condition
// may itself read a slot whose guard must not overwrite the suspended one.
func (c *vmCompiler) compileSuspensions(result int) {
	fn := c.fn
	cd := fn.cd
	if cd.HasDefaults {
		fn.defaultsPC = len(fn.code)
		c.nextReg = c.maxReg
		for i := range cd.Params {
			pos := cd.Decl.Pos
			j := c.emit(vmInst{op: opBound, a: uint16(i)}, pos)
			if i < len(cd.ParamDefaultIRs) && cd.ParamDefaultIRs[i] != nil {
				fn.code[j].b = 1
				c.compileExpr(cd.ParamDefaultIRs[i], i, false)
			}
			fn.code[j].imm = int32(len(fn.code))
		}
		r := uint16(result)
		c.emit(vmInst{op: opConstruct, a: r}, cd.Decl.Pos)
		c.emit(vmInst{op: opTrigger, a: r, b: r}, cd.Decl.Pos)
		c.emit(vmInst{op: opRet, a: r}, cd.Decl.Pos)
	}
	compile := func(expr fastExpr, op vmOp) int {
		offset := len(fn.code)
		c.nextReg = c.maxReg
		dst := c.allocReg()
		c.compileExpr(expr, dst, false)
		c.emit(vmInst{op: op, a: uint16(dst)}, cd.Decl.Pos)
		return offset
	}
	for i, pc := range fn.slotPC {
		if fn.code[pc].op != opSelectRule {
			continue
		}
		if fn.rulePC == nil {
			fn.rulePC = make([]int, cd.RuleCount)
			fn.condPC = make([]int, cd.CondCount)
		}
		for _, cand := range cd.SlotRules[i] {
			if fn.rulePC[cand.ruleIdx] == 0 {
				fn.rulePC[cand.ruleIdx] = compile(cd.RuleExprIRs[cand.ruleIdx], opRuleRet)
			}
			for _, cc := range cand.condChecks {
				if fn.condPC[cc.condID] == 0 {
					fn.condPC[cc.condID] = compile(cd.CondExprIRs[cc.condID], opCondRet)
				}
			}
		}
	}
}

type vmCheckpoint struct{ frame, slot, eval, reg int }

func (rt *Runtime) vmMark() vmCheckpoint {
	return vmCheckpoint{len(rt.vmFrames), len(rt.vmSlotStack), len(rt.evalStack), rt.vmRegTop}
}

func (rt *Runtime) unwindVM(m vmCheckpoint) {
	rt.rollbackDemands(m.eval)
	frames := rt.vmFrames[m.frame:]
	for i := range frames {
		if frames[i].memoPending {
			frames[i].memoKey.def.memo.active = false
		}
	}
	clear(frames)
	rt.vmFrames = rt.vmFrames[:m.frame]
	slots := rt.vmSlotStack[m.slot:]
	for _, sr := range slots {
		if sel := sr.selection; sel != nil && sel.pending != nil {
			sel.pending.State = stateUnforced
		}
	}
	clear(slots)
	rt.vmSlotStack = rt.vmSlotStack[:m.slot]
	clear(rt.vmRegs[m.reg:rt.vmRegTop])
	rt.vmRegTop = m.reg
}

// A candidate error cannot hide a conflict between two later guards.
// Resume the innermost failed condition and keep checking its siblings.
type vmSelection struct {
	pc, i, j       int
	chosen, second *slotCandidate
	firstErr       error
	pending        *LazyThunk
	guard          bool
	mark           vmCheckpoint
}

func (sel *vmSelection) reject(err error) {
	if sel.firstErr == nil {
		sel.firstErr = err
	}
	sel.i++
	sel.j = 0
}

func (rt *Runtime) catchGuard(bottom int, err error) bool {
	for i := len(rt.vmSlotStack) - 1; i >= bottom; i-- {
		sel := rt.vmSlotStack[i].selection
		if sel == nil || sel.pending == nil || !sel.guard {
			continue
		}
		rt.unwindVM(sel.mark)
		sel.pending.State = stateUnforced
		sel.pending = nil
		sel.reject(err)
		f := &rt.vmFrames[len(rt.vmFrames)-1]
		f.pc = sel.pc
		f.hof = nil
		return true
	}
	return false
}

func (rt *Runtime) selectVMRule(fn *vmFunc, base int, pc *int, idx int) error {
	owner := rt.vmFrames[len(rt.vmFrames)-1].owner
	sr := &rt.vmSlotStack[len(rt.vmSlotStack)-1]
	if sr.selection == nil {
		sr.selection = &vmSelection{pc: *pc - 1}
		if len(owner.Conds) == 0 && fn.cd.CondCount != 0 {
			owner.Conds = make([]LazyThunk, fn.cd.CondCount)
		}
		if len(owner.Rules) == 0 {
			owner.Rules = make([]LazyThunk, fn.cd.RuleCount)
		}
	}
	sel := sr.selection
	candidates := fn.cd.SlotRules[idx]
	for sel.i < len(candidates) {
		c := &candidates[sel.i]
		if sel.j == len(c.condChecks) {
			if sel.chosen == nil {
				sel.chosen = c
			} else if sel.second == nil {
				sel.second = c
			}
			sel.i++
			sel.j = 0
			continue
		}
		cc := c.condChecks[sel.j]
		th := &owner.Conds[cc.condID]
		switch th.State {
		case stateDone:
			if IsTruthy(th.Val) == cc.wantTrue {
				sel.j++
			} else {
				sel.i++
				sel.j = 0
			}
		case stateEvaluating:
			sel.reject(fmt.Errorf("%s: cyclic condition detected in using guard of %s", cc.condExpr.Position(), owner.Display()))
		default:
			th.State = stateEvaluating
			sel.pending = th
			sel.guard = true
			sel.mark = rt.vmMark()
			*pc = fn.condPC[cc.condID]
			return nil
		}
	}
	c := sel.chosen
	if sel.second != nil {
		first, second := c.rule.Pos, sel.second.rule.Pos
		return newRuntimeErr(ErrGuardConflict, second, "using target %q in %s matched multiple branches (%s and %s)", fn.cd.SlotNames[idx], owner.Display(), first, second)
	}
	if sel.firstErr != nil {
		return sel.firstErr
	}
	if c == nil {
		return newRuntimeErr(ErrGuardUncreated, fn.cd.Decl.Pos, "using target %q in %s was not created (guard condition not met)", fn.cd.SlotNames[idx], owner.Display())
	}
	rt.Stats.ThunksForced++
	th := &owner.Rules[c.ruleIdx]
	switch th.State {
	case stateEvaluating:
		return rt.makeCycleError(evalFrame{owner, -1})
	case stateDone:
		v, err := projectRule(c, th.Val)
		if err == nil {
			rt.finishVMSlot(fn, base, pc, toVMVal(v))
		}
		return err
	}
	th.State = stateEvaluating
	sel.guard = false
	sel.pending = th
	*pc = fn.rulePC[c.ruleIdx]
	return nil
}

func projectRule(c *slotCandidate, v Value) (Value, error) {
	if c.tupleIdx < 0 {
		return v, nil
	}
	tv, ok := v.(*TupleVal)
	if !ok {
		return nil, fmt.Errorf("%s: tuple destructuring expected Tuple, got %s", c.rule.Pos, v.TypeName())
	}
	if len(tv.Elems) != c.tupleArity {
		return nil, fmt.Errorf("%s: tuple destructuring expected %d elements, got %d", c.rule.Pos, c.tupleArity, len(tv.Elems))
	}
	return tv.Elems[c.tupleIdx], nil
}

func (rt *Runtime) finishVMSlot(fn *vmFunc, base int, pc *int, val vmVal) {
	n := len(rt.vmSlotStack) - 1
	sr := rt.vmSlotStack[n]
	rt.vmSlotStack[n] = vmSlotRet{}
	rt.vmSlotStack = rt.vmSlotStack[:n]
	if owner := rt.vmFrames[len(rt.vmFrames)-1].owner; owner != nil {
		th := &owner.Slots[int(sr.slotReg)-fn.numParams]
		th.Val = unwrapOrMarkEscape(fromVMVal(val))
		th.State = stateDone
		rt.popEvalFrame()
	}
	rt.vmRegs[base+int(sr.slotReg)] = val
	rt.vmRegs[base+int(sr.dstReg)] = val
	*pc = sr.retPC
}
