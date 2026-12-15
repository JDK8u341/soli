package eval

import "github.com/JDK8u341/soli/internal/token"

// Returning through a host builtin may reenter the interpreter. Guard this
// boundary independently of the bytecode stack, including in reference mode.
const maxHostDepth = 512

func depthError(name string) error {
	return newRuntimeErr(ErrStackDepth, token.Pos{}, "evaluation stack budget exceeded in %s", name)
}

// Drop oversized scratch buffers after a run. Small allocations are reused.
func (rt *Runtime) trimStacks() {
	if len(rt.vmFrames) > 0 || len(rt.evalStack) > 0 {
		return
	}
	if cap(rt.vmRegs) > 16384 {
		rt.vmRegs = nil
	}
	if cap(rt.vmFrames) > 1024 {
		rt.vmFrames = nil
	}
	if cap(rt.vmSlotStack) > 2048 {
		rt.vmSlotStack = nil
	}
	if cap(rt.evalStack) > 2048 {
		rt.evalStack = nil
	}
	if cap(rt.argStack) > 8192 {
		rt.argStack = nil
	}
}

// Only lexical capture, complex slots and self require a materialized node
// on a direct call. Others run entirely from unboxed registers.
func (rt *Runtime) materialize(fn *vmFunc, parent *NodeInstance, base int) *NodeInstance {
	if !fn.needsOwner {
		return nil
	}
	start := len(rt.argStack)
	for _, v := range rt.vmRegs[base : base+fn.numParams] {
		rt.argStack = append(rt.argStack, fromVMVal(v))
	}
	n := rt.acquireNode(fn.cd, parent, rt.argStack[start:], false)
	rt.popArgStack(start)
	return n
}

func (rt *Runtime) rollbackDemands(top int) {
	for i := len(rt.evalStack) - 1; i >= top; i-- {
		f := rt.evalStack[i]
		if f.slotIdx < 0 {
			f.node.defaultState = stateUnforced
		} else {
			f.node.Slots[f.slotIdx].State = stateUnforced
		}
	}
	clear(rt.evalStack[top:])
	rt.evalStack = rt.evalStack[:top]
}

func (rt *Runtime) publishVM(f *vmFrame, v vmVal) {
	if f.publish != nil {
		f.publish.defaultVal = unwrapOrMarkEscape(fromVMVal(v))
		f.publish.defaultState = stateDone
		rt.popEvalFrame()
	}
	if f.memoPending {
		f.memoKey.def.memo.active = false
		rt.storeAutoMemoVM(f.memoKey.def, f.memoKey, v)
	}
}

// Returns a completed scalar hit, or records the key to publish when
// this activation returns (including a tail jump into a different def).
func (rt *Runtime) startMemo(f *vmFrame, key resultKey) Value {
	p := &key.def.memo
	if p.active && !p.recursive {
		p.recursive = true
		p.last = nil
	}
	var hit Value
	if p.recursive {
		hit = rt.results.values[key]
	} else if p.last != nil && p.last.key == key {
		hit = p.last.value
	}
	if hit != nil {
		rt.Stats.AutoHits++
		rt.Stats.MemoHits++
		return hit
	}
	rt.Stats.AutoMisses++
	rt.Stats.MemoMisses++
	p.active = true
	f.memoPending = true
	f.memoKey = key
	return nil
}
func (rt *Runtime) roomVM(fn *vmFunc) bool {
	return len(rt.vmFrames) < vmMaxFrames && rt.vmRegTop+fn.numRegs <= vmMaxRegisters
}
func (rt *Runtime) countVM() {
	rt.Stats.VMCalls++
	rt.Stats.PeakFrames = max(rt.Stats.PeakFrames, len(rt.vmFrames))
	rt.Stats.PeakRegisters = max(rt.Stats.PeakRegisters, rt.vmRegTop)
}
