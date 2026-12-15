package eval

import "github.com/JDK8u341/soli/internal/token"

// The target is a fresh, saturated constructor at this call site. Evaluate
// it once. An alias or an externally retained output must go through the
// ordinary publication path and cannot be replaced by a scalar.
type irConsume struct {
	target *irDirectDefCall
	plan   *fusionPlan
	pos    token.Pos
}

func (*irConsume) isFastExpr() {}

func (e *irConsume) run(rt *Runtime, node *NodeInstance, frame *outputFrame) (Value, error) {
	v, err := rt.evalIR(e.target, node, frame)
	if err != nil {
		return nil, err
	}
	n := v.(*NodeInstance)
	if result := n.Compiled.producer.run(rt, n.ArgList, e.plan); result != nil {
		return result, nil
	}
	xs, err := rt.triggerValue(n)
	if err != nil {
		return nil, err
	}
	return e.plan.ordinary(rt, xs)
}

func (c *vmCompiler) compileConsume(e *irConsume, dst int) {
	src := c.allocReg()
	c.compileExpr(e.target, src, false)
	i := len(c.fn.consumers)
	c.fn.consumers = append(c.fn.consumers, e.plan)
	// On a guard miss, trigger the same node. In particular, a callback
	// that failed numeric specialization still uses the ordinary VM stack.
	j := c.emit(vmInst{op: opConsume, a: uint16(dst), b: uint16(src), c: uint16(i)}, e.pos)
	c.emit(vmInst{op: opTrigger, a: uint16(src), b: uint16(src)}, e.pos)
	b := &BuiltinDef{Name: "$consumeFallback", ParamCount: 1, FastCall: func(rt *Runtime, args []Value) (Value, error) {
		return e.plan.ordinary(rt, args[0])
	}}
	bi := c.addBuiltin(b)
	c.emit(vmInst{op: opCallBuiltin, a: uint16(dst), b: uint16(src), c: 1, imm: int32(bi)}, e.pos)
	c.fn.code[j].imm = int32(len(c.fn.code))
}
