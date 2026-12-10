package eval

import (
	"errors"
	"fmt"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
)

// --- One-Shot Algebraic Effects Runtime ---
//
// Two execution paths, both enforcing exact deep-handler one-shot semantics:
//   1. Fast Path (zero goroutines): automatically selected whenever all arms of a
//      `handle` block are abort-only (no `resume`) or tail-resumptive (`resume(v)`
//      only in strict tail position). Runs directly on the active call stack.
//   2. One-Shot Fiber Path: used when any arm calls `resume(v)` in non-tail position
//      (e.g. `let r = resume(1); r + 1`) or uses `resume` as a first-class value.
//      Uses strict lock-step unbuffered channel handoff (zero races under `-race`)
//      and guaranteed cancellation cleanup on exit (zero goroutine leaks).

var errFiberCancelled = errors.New("algebraic effect fiber cancelled")

type tailResumeSignal struct {
	handlerID uint64
	val       Value
}

func (*tailResumeSignal) Error() string { return "internal: tail resume signal" }

type abortHandleSignal struct {
	handlerID uint64
	val       Value
}

func (*abortHandleSignal) Error() string { return "internal: abort handle signal" }

type activeHandler struct {
	id         uint64
	expr       *ast.HandleExpr
	node       *NodeInstance
	baseLocals []localVar
	wiring     *WiringCtx
	isFiber    bool
	evCh       chan fiberEvent
	resCh      chan fiberResponse
}

func (h *activeHandler) findArm(effect, op string) *ast.HandleArm {
	for _, arm := range h.expr.Arms {
		if arm.Effect == effect && arm.Op == op {
			return arm
		}
	}
	return nil
}

type fiberEvent struct {
	done bool
	val  Value
	err  error
	arm  *ast.HandleArm
	args []Value
}

type fiberResponse struct {
	cancelled bool
	val       Value
}

type effectFiber struct {
	rt         *Runtime
	handler    *activeHandler
	evCh       chan fiberEvent
	resCh      chan fiberResponse
	finishedCh chan struct{}
	done       bool
	awaiting   bool // true while child is blocked on <-resCh waiting for resume/cancel
}

func (f *effectFiber) cancel() {
	if !f.done && f.awaiting {
		f.awaiting = false
		f.resCh <- fiberResponse{cancelled: true}
	}
	<-f.finishedCh
}

// ResumeVal is a first-class one-shot continuation bound to `resume` inside `handle` arms.
type ResumeVal struct {
	ID     uint64
	fastID uint64       // non-zero on fast path
	fiber  *effectFiber // non-nil on fiber path
	used   bool
}

func (*ResumeVal) TypeName() string             { return "Resume" }
func (r *ResumeVal) Display() string            { return fmt.Sprintf("<Resume#%d>", r.ID) }
func (r *ResumeVal) CanonicalKey() (string, bool) { return fmt.Sprintf("RESUME:%d", r.ID), false }
func (r *ResumeVal) Equal(o Value) bool {
	ov, ok := o.(*ResumeVal)
	return ok && r.ID == ov.ID
}

func (rt *Runtime) callResume(rv *ResumeVal, args []Value, pos token.Pos) (Value, error) {
	if len(args) > 1 {
		return nil, fmt.Errorf("%s: resume expects 0 or 1 argument, got %d", pos, len(args))
	}
	var val Value = NilVal{}
	if len(args) == 1 {
		val = args[0]
	}
	if rv.used {
		return nil, fmt.Errorf("%s: one-shot continuation `resume` already invoked", pos)
	}
	rv.used = true
	if rv.fastID != 0 {
		return nil, &tailResumeSignal{handlerID: rv.fastID, val: val}
	}
	// One-shot fiber path: send resumed value to child and drive until next perform or completion.
	f := rv.fiber
	if f.done || !f.awaiting {
		return nil, fmt.Errorf("%s: cannot resume completed continuation", pos)
	}
	f.awaiting = false
	f.resCh <- fiberResponse{val: val}
	resVal, err := rt.driveFiber(f)
	if err != nil {
		return nil, err
	}
	return resVal, nil
}

// evalRunST evaluates `run_st { body }` and rejects any escaping mutable ST handle.
func (rt *Runtime) evalRunST(e *ast.RunSTExpr, node *NodeInstance, fnEnv *fnScope, wiring *WiringCtx) (Value, error) {
	val, err := rt.evalBlockTail(e.Body, node, fnEnv, wiring, false)
	if err != nil {
		if rs, ok := err.(*returnSignal); ok {
			if esc := checkNoSTEscape(rs.val); esc != nil {
				return nil, fmt.Errorf("%s: %w", e.Pos, esc)
			}
			return nil, rs
		}
		return nil, err
	}
	if err := checkNoSTEscape(val); err != nil {
		return nil, fmt.Errorf("%s: %w", e.Pos, err)
	}
	return val, nil
}

// evalPerform dispatches `perform Effect:op(args...)` to the innermost matching handler.
func (rt *Runtime) evalPerform(e *ast.PerformExpr, node *NodeInstance, fnEnv *fnScope, wiring *WiringCtx) (Value, error) {
	args, err := rt.evalExprList(e.Args, node, fnEnv, wiring)
	if err != nil {
		return nil, err
	}

	// Find innermost handler covering (e.Effect, e.Op).
	idx := -1
	var matchedArm *ast.HandleArm
	for i := len(rt.handlers) - 1; i >= 0; i-- {
		if arm := rt.handlers[i].findArm(e.Effect, e.Op); arm != nil {
			idx = i
			matchedArm = arm
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("%s: unhandled algebraic effect %s:%s", e.Pos, e.Effect, e.Op)
	}

	h := rt.handlers[idx]
	if h.isFiber {
		h.evCh <- fiberEvent{arm: matchedArm, args: args}
		resp := <-h.resCh
		if resp.cancelled {
			return nil, errFiberCancelled
		}
		return resp.val, nil
	}

	// Fast path: deep handler runs arm in enclosing handler environment (handlers[:idx]).
	saved := make([]*activeHandler, len(rt.handlers)-idx)
	copy(saved, rt.handlers[idx:])
	rt.handlers = rt.handlers[:idx]

	armScope := &fnScope{
		locals: make([]localVar, 0, len(h.baseLocals)+len(matchedArm.Params)+1),
	}
	armScope.locals = append(armScope.locals, h.baseLocals...)
	armScope.locals = append(armScope.locals, localVar{
		name: "resume",
		val:  &ResumeVal{ID: rt.allocID(), fastID: h.id},
	})
	for i, p := range matchedArm.Params {
		armScope.locals = append(armScope.locals, localVar{name: p, val: args[i]})
	}

	armVal, armErr := rt.evalArmBody(matchedArm.Body, h.node, armScope, h.wiring)

	// Restore handler stack before returning or unwinding.
	rt.handlers = append(rt.handlers, saved...)

	if armErr != nil {
		if sig, ok := armErr.(*tailResumeSignal); ok && sig.handlerID == h.id {
			return sig.val, nil
		}
		if rs, ok := armErr.(*returnSignal); ok {
			return nil, &abortHandleSignal{handlerID: h.id, val: rs.val}
		}
		return nil, armErr
	}
	// Arm completed without calling `resume`: abort the handled body!
	return nil, &abortHandleSignal{handlerID: h.id, val: armVal}
}

func (rt *Runtime) evalArmBody(body ast.Expr, node *NodeInstance, fnEnv *fnScope, wiring *WiringCtx) (Value, error) {
	if blk, ok := body.(*ast.Block); ok {
		return rt.evalBlockTail(blk, node, fnEnv, wiring, false)
	}
	return rt.evalExpr(body, node, fnEnv, wiring)
}

func (rt *Runtime) evalHandle(h *ast.HandleExpr, node *NodeInstance, fnEnv *fnScope, wiring *WiringCtx) (Value, error) {
	var baseLocals []localVar
	if fnEnv != nil && len(fnEnv.locals) > 0 {
		baseLocals = make([]localVar, len(fnEnv.locals))
		copy(baseLocals, fnEnv.locals)
	}

	if isFastHandle(h) {
		return rt.evalHandleFast(h, node, fnEnv, baseLocals, wiring)
	}
	return rt.evalHandleFiber(h, node, fnEnv, baseLocals, wiring)
}

func (rt *Runtime) evalHandleFast(h *ast.HandleExpr, node *NodeInstance, fnEnv *fnScope, baseLocals []localVar, wiring *WiringCtx) (Value, error) {
	hid := rt.allocID()
	ah := &activeHandler{
		id:         hid,
		expr:       h,
		node:       node,
		baseLocals: baseLocals,
		wiring:     wiring,
		isFiber:    false,
	}
	rt.handlers = append(rt.handlers, ah)
	popHandler := func() {
		for i := len(rt.handlers) - 1; i >= 0; i-- {
			if rt.handlers[i] == ah {
				rt.handlers = append(rt.handlers[:i], rt.handlers[i+1:]...)
				break
			}
		}
	}

	val, err := rt.evalBlockTail(h.Body, node, fnEnv, wiring, false)
	popHandler()

	if err != nil {
		if sig, ok := err.(*abortHandleSignal); ok && sig.handlerID == hid {
			return sig.val, nil
		}
		return nil, err
	}
	return rt.applyHandleReturn(h, val, node, baseLocals, wiring)
}

func (rt *Runtime) evalHandleFiber(h *ast.HandleExpr, node *NodeInstance, fnEnv *fnScope, baseLocals []localVar, wiring *WiringCtx) (Value, error) {
	hid := rt.allocID()
	evCh := make(chan fiberEvent)
	resCh := make(chan fiberResponse)
	finishedCh := make(chan struct{})

	ah := &activeHandler{
		id:         hid,
		expr:       h,
		node:       node,
		baseLocals: baseLocals,
		wiring:     wiring,
		isFiber:    true,
		evCh:       evCh,
		resCh:      resCh,
	}

	f := &effectFiber{
		rt:         rt,
		handler:    ah,
		evCh:       evCh,
		resCh:      resCh,
		finishedCh: finishedCh,
	}

	childScope := &fnScope{
		locals: make([]localVar, len(baseLocals)),
	}
	copy(childScope.locals, baseLocals)

	childRT := rt.forkForFiber(ah)

	go func() {
		defer close(finishedCh)
		val, err := childRT.evalBlockTail(h.Body, node, childScope, wiring, false)
		if errors.Is(err, errFiberCancelled) {
			return
		}
		evCh <- fiberEvent{done: true, val: val, err: err}
	}()

	defer f.cancel()
	return rt.driveFiber(f)
}

func (rt *Runtime) driveFiber(f *effectFiber) (Value, error) {
	ev := <-f.evCh
	if ev.done {
		f.done = true
		if ev.err != nil {
			return nil, ev.err
		}
		return rt.applyHandleReturn(f.handler.expr, ev.val, f.handler.node, f.handler.baseLocals, f.handler.wiring)
	}

	f.awaiting = true
	arm := ev.arm
	armScope := &fnScope{
		locals: make([]localVar, 0, len(f.handler.baseLocals)+len(arm.Params)+1),
	}
	armScope.locals = append(armScope.locals, f.handler.baseLocals...)
	armScope.locals = append(armScope.locals, localVar{
		name: "resume",
		val:  &ResumeVal{ID: rt.allocID(), fiber: f},
	})
	for i, p := range arm.Params {
		armScope.locals = append(armScope.locals, localVar{name: p, val: ev.args[i]})
	}

	val, err := rt.evalArmBody(arm.Body, f.handler.node, armScope, f.handler.wiring)
	if err != nil {
		if rs, ok := err.(*returnSignal); ok {
			return rs.val, nil
		}
		return nil, err
	}
	return val, nil
}

func (rt *Runtime) applyHandleReturn(h *ast.HandleExpr, val Value, node *NodeInstance, baseLocals []localVar, wiring *WiringCtx) (Value, error) {
	if h.ReturnBody == nil {
		return val, nil
	}
	retScope := &fnScope{
		locals: make([]localVar, 0, len(baseLocals)+1),
	}
	retScope.locals = append(retScope.locals, baseLocals...)
	retScope.locals = append(retScope.locals, localVar{name: h.ReturnVar, val: val})
	v, err := rt.evalArmBody(h.ReturnBody, node, retScope, wiring)
	if err != nil {
		if rs, ok := err.(*returnSignal); ok {
			return rs.val, nil
		}
		return nil, err
	}
	return v, nil
}

// --- Static AST Analysis for Tail-Resumptive / Abort Fast Path ---

// isFastHandle returns true iff every arm in `h` either never references `resume`
// or only invokes `resume(...)` in strict tail position.
func isFastHandle(h *ast.HandleExpr) bool {
	for _, arm := range h.Arms {
		shadowed := false
		for _, p := range arm.Params {
			if p == "resume" {
				shadowed = true
				break
			}
		}
		if shadowed {
			continue
		}
		if !exprOnlyTailResume(arm.Body, true) {
			return false
		}
	}
	return true
}

func blockOnlyTailResume(blk *ast.Block, tail bool) bool {
	if blk == nil {
		return true
	}
	for i, st := range blk.Stmts {
		isLast := i == len(blk.Stmts)-1
		switch s := st.(type) {
		case *ast.ReturnStmt:
			if s.Value != nil && !exprOnlyTailResume(s.Value, true) {
				return false
			}
		case *ast.LetStmt:
			if !exprOnlyTailResume(s.Value, false) {
				return false
			}
			if s.Name == "resume" {
				return true // shadowed for rest of block
			}
		case *ast.AssignStmt:
			if !exprOnlyTailResume(s.Value, false) {
				return false
			}
		case *ast.ExprStmt:
			if !exprOnlyTailResume(s.Expr, tail && isLast) {
				return false
			}
		}
	}
	return true
}

func exprOnlyTailResume(expr ast.Expr, tail bool) bool {
	if expr == nil {
		return true
	}
	switch e := expr.(type) {
	case *ast.Ident:
		// Bare reference to `resume` as a value -> requires general fiber path.
		return e.Name != "resume"
	case *ast.CallExpr:
		if id, ok := e.Callee.(*ast.Ident); ok && id.Name == "resume" {
			if !tail {
				return false
			}
			for _, a := range e.Args {
				if !exprOnlyTailResume(a, false) {
					return false
				}
			}
			return true
		}
		if !exprOnlyTailResume(e.Callee, false) {
			return false
		}
		for _, a := range e.Args {
			if !exprOnlyTailResume(a, false) {
				return false
			}
		}
		return true
	case *ast.Block:
		return blockOnlyTailResume(e, tail)
	case *ast.IfExpr:
		if !exprOnlyTailResume(e.Cond, false) {
			return false
		}
		if !blockOnlyTailResume(e.Then, tail) {
			return false
		}
		if e.Else != nil {
			if blk, ok := e.Else.(*ast.Block); ok {
				return blockOnlyTailResume(blk, tail)
			}
			return exprOnlyTailResume(e.Else, tail)
		}
		return true
	case *ast.InterpStr:
		for _, p := range e.Parts {
			if !exprOnlyTailResume(p.Expr, false) {
				return false
			}
		}
	case *ast.ListLit:
		for _, el := range e.Elems {
			if !exprOnlyTailResume(el, false) {
				return false
			}
		}
	case *ast.TupleLit:
		for _, el := range e.Elems {
			if !exprOnlyTailResume(el, false) {
				return false
			}
		}
	case *ast.RecordLit:
		for _, f := range e.Fields {
			if !exprOnlyTailResume(f.Value, false) {
				return false
			}
		}
	case *ast.RecordUpdate:
		if !exprOnlyTailResume(e.Base, false) {
			return false
		}
		for _, f := range e.Fields {
			if !exprOnlyTailResume(f.Value, false) {
				return false
			}
		}
	case *ast.UnaryExpr:
		return exprOnlyTailResume(e.Right, false)
	case *ast.BinaryExpr:
		return exprOnlyTailResume(e.Left, false) && exprOnlyTailResume(e.Right, false)
	case *ast.PipeExpr:
		return exprOnlyTailResume(e.Left, false) && exprOnlyTailResume(e.Right, false)
	case *ast.NewExpr:
		return exprOnlyTailResume(e.Expr, false)
	case *ast.FieldExpr:
		return exprOnlyTailResume(e.Object, false)
	case *ast.TriggerExpr:
		if !exprOnlyTailResume(e.Target, false) {
			return false
		}
		for _, a := range e.Args {
			if !exprOnlyTailResume(a, false) {
				return false
			}
		}
	case *ast.MemberExpr:
		if !exprOnlyTailResume(e.Target, false) {
			return false
		}
		for _, a := range e.Args {
			if !exprOnlyTailResume(a, false) {
				return false
			}
		}
	case *ast.PerformExpr:
		for _, a := range e.Args {
			if !exprOnlyTailResume(a, false) {
				return false
			}
		}
	case *ast.HandleExpr:
		// Inner handle shadows its own `resume`, while outer `resume` might still be referenced inside.
		// Conservatively force fiber path if outer `resume` appears inside nested handle/run_st.
		if !blockOnlyTailResume(e.Body, false) {
			return false
		}
		if e.ReturnBody != nil && !exprOnlyTailResume(e.ReturnBody, false) {
			return false
		}
	case *ast.RunSTExpr:
		return blockOnlyTailResume(e.Body, false)
	}
	return true
}
