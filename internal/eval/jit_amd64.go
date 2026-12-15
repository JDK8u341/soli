package eval

import "encoding/binary"

// Lower a small, straight-line loop guarded by a signed integer comparison.
// The only loop edge is a tail jump back to the same def. Stop at operations
// that might throw (including division and variable shifts), call, or force
// data. Even dead instructions must pass this check before they can disappear.
const (
	jitMaxOps   = 96
	jitMaxBytes = 1024
)

// Each bytecode register points to its most recent immutable expression.
// opMove leaves refer to input parameters, opLoadInt leaves to literals.
type loopExpr struct {
	op   vmOp
	fp   bool
	val  int64
	l, r *loopExpr
}

func compileNumericLoop(fn *vmFunc) []byte {
	n := fn.numParams
	if n < 1 || n > jitMaxArgs || fn.numSlots != 0 || fn.needsOwner || fn.numRegs < n || fn.numRegs > jitMaxOps || len(fn.code) > jitMaxOps {
		return nil
	}
	regs := make([]*loopExpr, fn.numRegs)
	for i := 0; i < n; i++ {
		regs[i] = &loopExpr{op: opMove, val: int64(i), fp: fn.jit.floats&(1<<i) != 0}
	}
	// This loop must contain a comparison immediately followed by a branch.
	// The branch with the self jump is compiled and the VM runs the other.
	var cond *loopExpr
	var exit byte
	for pc := 0; pc < len(fn.code); pc++ {
		i := fn.code[pc]
		if i.op == opTailSelf {
			end := int(i.b) + n
			if cond == nil || int(i.c) != n || end > len(regs) {
				return nil
			}
			next := regs[i.b:end]
			for j, arg := range next {
				// Every native iteration must preserve the input signature.
				if arg == nil || arg.fp != regs[j].fp {
					return nil
				}
			}
			return emitNumericLoop(cond, exit, next)
		}
		if int(i.a) < n || int(i.a) >= len(regs) {
			return nil
		}
		node := &loopExpr{op: i.op, val: int64(i.imm)}
		if int(i.b) < len(regs) {
			node.l = regs[i.b]
		}
		if int(i.c) < len(regs) {
			node.r = regs[i.c]
		}
		switch i.op {
		case opLoadInt:
		case opLoadConst:
			if int(i.b) >= len(fn.consts) {
				return nil
			}
			v := fn.consts[i.b]
			if v.tag != vmInt && (v.tag != vmFloat || nonfiniteBits(v.i)) {
				return nil
			}
			node.op, node.val, node.fp = opLoadInt, v.i, v.tag == vmFloat
		case opMove:
			node = node.l
			if node == nil {
				return nil
			}
		case opNeg, opBnot, opShlImm, opShrImm, opUshrImm:
			if node.l == nil || node.l.fp {
				return nil
			}
		case opAddImm, opSubImm, opBandImm:
			if node.l == nil || (node.l.fp && i.op == opBandImm) {
				return nil
			}
			node.fp = node.l.fp
			switch i.op {
			case opAddImm:
				node.op = opAdd
			case opSubImm:
				node.op = opSub
			case opBandImm:
				node.op = opBand
			}
			node.r = &loopExpr{op: opLoadInt, val: node.val}
		case opAdd, opSub, opMul, opBand, opBor, opBxor:
			if node.l == nil || node.r == nil {
				return nil
			}
			node.fp = node.l.fp || node.r.fp
			if node.fp && i.op != opAdd && i.op != opSub && i.op != opMul {
				return nil
			}
		case opEq, opNeq, opLt, opLte, opGt, opGte:
			if cond != nil || node.l == nil || node.r == nil || node.l.fp || node.r.fp || pc+1 >= len(fn.code) {
				return nil
			}
			pc++
			j := fn.code[pc]
			target := int(j.imm)
			if (j.op != opJmpFalse && j.op != opJmpTrue) || j.a != i.a || target <= pc || target >= len(fn.code) {
				return nil
			}
			cond = node
			exit = jitCompare[i.op]
			bodyAtTarget := true
			for _, op := range fn.code[pc+1 : target] {
				if op.op == opTailSelf {
					bodyAtTarget = false
					break
				}
			}
			if bodyAtTarget {
				pc = target - 1
			}
			if bodyAtTarget == (j.op == opJmpTrue) {
				exit ^= 1
			}
			node = nil // The comparison produces Bool and cannot feed arithmetic.
		default:
			return nil
		}
		regs[i.a] = node
	}
	return nil
}

// Windows x64 leaf function. RCX addresses exactly n input/output words,
// EDX holds the remaining step budget, R8..R11 cache the current parameters.
// Only volatile registers are used. There is no stack or pointer arithmetic.
var jitCompare = [...]byte{opEq: 0x84, opNeq: 0x85, opLt: 0x8c, opLte: 0x8e, opGt: 0x8f, opGte: 0x8d}

type loopCode []byte

func (c *loopCode) emit(bs ...byte) { *c = append(*c, bs...) }
func (c *loopCode) imm32(v int64)   { *c = binary.LittleEndian.AppendUint32(*c, uint32(v)) }

// 64-bit register addressing, with the reg field also used for /digit ops.
func (c *loopCode) regOp(op byte, reg, rm byte) {
	c.emit(0x48 | (reg>>3)<<2 | (rm >> 3))
	if op == 0xaf { // two-operand IMUL
		c.emit(0x0f)
	}
	c.emit(op, 0xc0|((reg&7)<<3)|(rm&7))
}

func (c *loopCode) move(dst, src byte) {
	if dst != src {
		c.regOp(0x89, src, dst)
	}
}

// Integer operations have a register opcode and a signed imm32 group index.
// All six comparisons set flags with CMP and branch using jitCompare.
var jitBin = [...]struct{ opcode, group byte }{
	opAdd: {0x01, 0}, opSub: {0x29, 5}, opBand: {0x21, 4}, opBor: {0x09, 1}, opBxor: {0x31, 6},
	opEq: {0x39, 7}, opNeq: {0x39, 7}, opLt: {0x39, 7}, opLte: {0x39, 7}, opGt: {0x39, 7}, opGte: {0x39, 7},
}

func (c *loopCode) expr(e *loopExpr, free []byte) bool {
	if e == nil || len(free) == 0 || len(*c) > jitMaxBytes {
		return false
	}
	dst := free[0]
	if e.fp {
		if !c.floatExpr(e, 0, free) {
			return false
		}
		c.emit(0x66, 0x48|(dst>>3), 0x0f, 0x7e, 0xc0|(dst&7)) // MOVQ dst, XMM0
		return true
	}
	switch e.op {
	case opMove:
		c.move(dst, 8+byte(e.val))
		return true
	case opLoadInt:
		c.emit(0x48|(dst>>3), 0xb8|(dst&7))
		*c = binary.LittleEndian.AppendUint64(*c, uint64(e.val))
		return true
	case opNeg, opBnot, opShlImm, opShrImm, opUshrImm:
		if !c.expr(e.l, free) {
			return false
		}
		switch e.op {
		case opNeg:
			c.regOp(0xf7, 3, dst)
		case opBnot:
			c.regOp(0xf7, 2, dst)
		default:
			// x86 masks the shift count, whereas Soli defines wide shifts.
			if e.val < 0 || e.val >= 64 {
				return false
			}
			group := byte(4)
			if e.op == opShrImm {
				group = 7
			} else if e.op == opUshrImm {
				group = 5
			}
			c.regOp(0xc1, group, dst)
			c.emit(byte(e.val))
		}
		return true
	}
	r := e.r
	if r.op == opLoadInt && int64(int32(r.val)) == r.val {
		if !c.expr(e.l, free) {
			return false
		}
		if e.op == opMul {
			c.regOp(0x69, dst, dst)
		} else {
			c.regOp(0x81, jitBin[e.op].group, dst)
		}
		c.imm32(r.val)
		return true
	}
	var src byte
	if r.op == opMove {
		src = 8 + byte(r.val)
	} else {
		// Keep the right operand in a scratch register while evaluating
		// the left. Decline traces that would require stack spills.
		if len(free) < 2 {
			return false
		}
		src = free[len(free)-1]
		if !c.expr(r, free[len(free)-1:]) {
			return false
		}
		free = free[:len(free)-1]
	}
	if !c.expr(e.l, free) {
		return false
	}
	if e.op == opMul {
		c.regOp(0xaf, dst, src)
	} else {
		c.regOp(jitBin[e.op].opcode, src, dst)
	}
	return true
}

// Use only volatile XMM0..XMM5. A mixed operation converts the complete
// integer operand using signed CVTSI2SD, preserving integer overflow in
// subexpressions. Each binary64 operation rounds separately, with no FMA.
func (c *loopCode) floatExpr(e *loopExpr, xmm byte, free []byte) bool {
	if xmm > 5 || len(*c) > jitMaxBytes {
		return false
	}
	src := free[0]
	if !e.fp {
		if !c.expr(e, free) {
			return false
		}
		c.emit(0xf2, 0x48|(src>>3), 0x0f, 0x2a, 0xc0|(xmm<<3)|(src&7))
		return true
	}
	switch e.op {
	case opMove, opLoadInt:
		if e.op == opMove {
			src = 8 + byte(e.val)
		} else {
			c.emit(0x48|(src>>3), 0xb8|(src&7))
			*c = binary.LittleEndian.AppendUint64(*c, uint64(e.val))
		}
		c.emit(0x66, 0x48|(src>>3), 0x0f, 0x6e, 0xc0|(xmm<<3)|(src&7)) // MOVQ xmm, src
	case opAdd, opSub, opMul:
		if !c.floatExpr(e.l, xmm, free) || !c.floatExpr(e.r, xmm+1, free) {
			return false
		}
		op := byte(0x58) // ADDSD
		if e.op == opSub {
			op = 0x5c
		} else if e.op == opMul {
			op = 0x59
		}
		c.emit(0xf2, 0x0f, op, 0xc0|(xmm<<3)|(xmm+1))
	default:
		return false
	}
	return true
}

func emitNumericLoop(cond *loopExpr, exit byte, next []*loopExpr) []byte {
	n := len(next)
	free := []byte{0, 11, 10, 9}[:5-n] // exclude R8..R(7+n)
	c := make(loopCode, 0, 128)
	load := func() {
		for i := 0; i < n; i++ {
			c.emit(0x4c, 0x8b, 0x41|byte(i<<3), byte(i*8)) // mov r8+i, [rcx+8*i]
		}
	}
	store := func(i int, reg byte) {
		c.emit(0x48|(reg>>3)<<2, 0x89, 0x41|((reg&7)<<3), byte(i*8))
	}
	load()
	head := len(c)
	if !c.expr(cond, free) {
		return nil
	}
	c.emit(0x0f, exit)
	fixup := len(c)
	c.imm32(0)

	// Evaluate all outputs against the old inputs before installing any.
	// For small states, even this parallel assignment stays in registers.
	cached := n <= len(free)
	for i, arg := range next {
		if cached {
			if !c.expr(arg, free[i:]) {
				return nil
			}
		} else {
			if !c.expr(arg, free) {
				return nil
			}
			store(i, free[0])
		}
	}
	if cached {
		for i := range next {
			c.move(8+byte(i), free[i])
		}
	} else {
		load()
	}

	c.emit(0xff, 0xca, 0x0f, 0x85) // dec edx; jnz head
	c.imm32(int64(head - len(c) - 4))
	binary.LittleEndian.PutUint32(c[fixup:], uint32(len(c)-fixup-4))
	if cached {
		for i := range next {
			store(i, 8+byte(i))
		}
	}
	c.emit(0x89, 0xd0, 0xc3) // mov eax, edx; ret
	if len(c) > jitMaxBytes {
		return nil
	}
	return c
}
