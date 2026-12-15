package eval

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"strings"

	"github.com/JDK8u341/soli/internal/token"
)

const (
	vmUnforced   uint8 = 0
	vmEvaluating uint8 = 1
	vmNil        uint8 = 2
	vmBool       uint8 = 3
	vmInt        uint8 = 4
	vmFloat      uint8 = 5
	vmObj        uint8 = 6
	vmData       uint8 = 7
)

const (
	vmMaxFrames    = 1 << 17
	vmMaxRegisters = 1 << 22
)

// vmVal holds an unboxed scalar (Int, Float, Bool, Nil) or boxed Value object
// in a flat stack-allocated register slice with zero heap allocation for numeric ops.
type vmVal struct {
	tag uint8
	i   int64
	obj Value
}

func toVMVal(v Value) vmVal {
	if v == nil {
		return vmVal{tag: vmNil}
	}
	switch x := v.(type) {
	case IntVal:
		return vmVal{tag: vmInt, i: x.V}
	case BoolVal:
		if x.V {
			return vmVal{tag: vmBool, i: 1}
		}
		return vmVal{tag: vmBool, i: 0}
	case FloatVal:
		return vmVal{tag: vmFloat, i: int64(math.Float64bits(x.V))}
	case NilVal:
		return vmVal{tag: vmNil}
	default:
		return vmVal{tag: vmObj, obj: v}
	}
}

func fromVMVal(v vmVal) Value {
	switch v.tag {
	case vmInt:
		return boxInt(v.i)
	case vmBool:
		return boxBool(v.i != 0)
	case vmFloat:
		return FloatVal{V: math.Float64frombits(uint64(v.i))}
	case vmNil:
		return nilVal
	case vmData:
		return v.obj.(*vmRecord).publish()
	default:
		return v.obj
	}
}

func vmTruthy(v vmVal) bool {
	switch v.tag {
	case vmBool:
		return v.i != 0
	case vmNil, vmUnforced:
		return false
	default:
		return true
	}
}

type vmOp uint8

const (
	opLoadNil vmOp = iota
	opLoadBool
	opLoadInt
	opLoadConst
	opMove
	opForceSlot
	opSlotRet
	opLoadUpParam
	opLoadUpSlot
	opLoadTopDef
	opLoadTopNested
	opLoadUpNested

	opAdd
	opAddImm
	opSubImm
	opSub
	opMul
	opDiv
	opMod
	opBand
	opBandImm
	opBor
	opBxor
	opShl
	opShlImm
	opShr
	opShrImm
	opUshr
	opUshrImm
	opNeg
	opNot
	opToBool
	opBnot

	opEq
	opNeq
	opLt
	opLte
	opGt
	opGte

	opJmp
	opJmpFalse
	opJmpTrue
	opRet

	opMakeList
	opMakeTuple
	opInterpStr
	opField

	opTrigger
	opMakeNode
	opCallBuiltin
	opCallDyn
	opCallVM
	opTailSelf
	opTailCallVM

	// Unboxed general-purpose builtin fast opcodes
	opBytesGet
	opBytesLen
	opBytesPushByte
	opBytesGetWord
	opIArrGet
	opIArrSet
	opIArrPush
	opIArrLen
	opListGet
	opListLen
	opTupleGet
	opTupleFixed
	opBitsOp
	opSelf
	opCallNamed
	opMissing
	opBound
	opConstruct
	opSelectRule
	opCondRet
	opRuleRet
	opBranchImm
	opProduce
	opConsume
	opTestType
	opFastBuiltin
	opTryInvoke
	opTryTailInvoke
)

// Bits sub-opcodes for opBitsOp.
const (
	bitsOpRotl32 int32 = iota
	bitsOpRotr32
	bitsOpRotl64
	bitsOpRotr64
	bitsOpClz32
	bitsOpClz64
	bitsOpCtz64
	bitsOpPopcnt64
	bitsOpBitrev
	bitsOpMul64Hi
	bitsOpU64Lt
	bitsOpU64Lte
	bitsOpU64Div
	bitsOpU64Mod
)

// Word read sub-opcodes for opBytesGetWord.
const (
	wordU16BE int32 = iota
	wordU16LE
	wordU32BE
	wordU32LE
	wordU64BE
	wordU64LE
)

type vmInst struct {
	op  vmOp
	a   uint16
	b   uint16
	c   uint16
	imm int32
}

type vmCallSite struct {
	up       int // -1 top-level, -2 topCD singleton, >=0 ancestor hops from current parent
	targetCD *compiledDef
	subCD    *compiledDef
	pos      token.Pos
}

type vmInterpDesc struct {
	parts []vmInterpPart
}

type vmInterpPart struct {
	isExpr bool
	text   string
	regOff uint16
}

type vmFunc struct {
	guard          *vmGuard
	primitives     []vmPrimitive
	projections    []vmProjection
	consumers      []*fusionPlan
	scan           *listScan
	warm           uint8
	inline         bool
	hot            []vmInst
	entry          bool
	listLoop       *listLoop
	defaultsPC     int
	rulePC, condPC []int
	namedSites     [][]irNamedArg
	slotEntry      []int
	needsOwner     bool
	jit            jitLoop
	cd             *compiledDef
	numParams      int
	numSlots       int
	numRegs        int
	code           []vmInst
	slotPC         []int
	consts         []vmVal
	defs           []*compiledDef
	builtins       []*BuiltinDef
	callSites      []vmCallSite
	strs           []string
	interps        []vmInterpDesc
	positions      []token.Pos
}

type vmFrame struct {
	triggerConstructed bool
	callPos            token.Pos
	hof                *vmHOF
	// owner is the lexical activation. publish survives tail jumps and owns
	// the call-by-need result of a retained node, if there is one.
	owner, publish *NodeInstance
	fn             *vmFunc
	parent         *NodeInstance
	base           int
	pc             int
	dstReg         uint16
	memoPending    bool
	memoKey        resultKey
}

type vmSlotRet struct {
	selection *vmSelection
	retPC     int
	dstReg    uint16
	slotReg   uint16
}

// compileAllVM compiles all eligible compiledDefs into unboxed register bytecode.
func (rt *Runtime) compileAllVM() {
	// Pass 1: reserve vmFunc stubs for every eligible def so mutual/direct calls resolve directly.
	var eligible []*compiledDef
	var collect func(cd *compiledDef)
	collect = func(cd *compiledDef) {
		if cd == nil {
			return
		}
		if reason := rt.vmEligibilityReason(cd); reason == "" {
			cd.vm = &vmFunc{
				cd:        cd,
				numParams: len(cd.Params),
				numSlots:  cd.SlotCount,
			}
			cd.vmRejectReason = ""
			eligible = append(eligible, cd)
		} else {
			cd.vmRejectReason = reason
		}
		for _, sub := range cd.NestedDefs {
			collect(sub)
		}
	}
	for _, cd := range rt.TopDefs {
		collect(cd)
	}
	// Pass 2: compile bytecode for every reserved def. If any def uses unsupported IR, clear cd.vm.
	for _, cd := range eligible {
		if reason := rt.compileDefToVM(cd); reason != "" {
			cd.vm = nil
			cd.vmRejectReason = reason
		}
	}
}

func (rt *Runtime) vmEligibilityReason(cd *compiledDef) string {
	if cd == nil || cd.OutputIR == nil && cd.SlotCount == 0 && !cd.HasDefaults {
		return "no_output"
	}

	return ""
}

// VMFallbackReason uses the same qualified lexical paths as TraceDefs.
// An empty reason means the definition compiled successfully.
func (rt *Runtime) VMFallbackReason(name string) string {
	defs := rt.TopDefs
	for {
		part, rest, more := strings.Cut(name, ".")
		cd := defs[part]
		if cd == nil {
			return "not_found"
		}
		if more {
			defs = cd.NestedDefs
			name = rest
			continue
		}
		if cd.vm != nil {
			return ""
		}
		if cd.vmRejectReason != "" {
			return cd.vmRejectReason
		}
		return "vm_disabled"
	}
}

type vmCompiler struct {
	rt         *Runtime
	fn         *vmFunc
	nextReg    int
	maxReg     int
	failed     bool
	failReason string
	bytesMod   *BuiltinDef
	iarrayMod  *BuiltinDef
	listPrims  map[string]*BuiltinDef
	tupleMod   *BuiltinDef
	bitsMod    *BuiltinDef
}

func (rt *Runtime) compileDefToVM(cd *compiledDef) string {
	fn := cd.vm
	c := &vmCompiler{
		rt:        rt,
		fn:        fn,
		nextReg:   fn.numParams + fn.numSlots,
		maxReg:    fn.numParams + fn.numSlots,
		bytesMod:  rt.Builtins["bytes"],
		iarrayMod: rt.Builtins["iarray"],
		tupleMod:  rt.Builtins["tuple"],
		bitsMod:   rt.Builtins["bits"],
	}
	if listCD := rt.TopDefs["list"]; listCD != nil {
		c.listPrims = listCD.BuiltinNested
	}

	fn.needsOwner = cd.UsesSelf || len(cd.NestedDefs) > 0
	resReg := c.allocReg()
	if cd.OutputIR != nil {
		if cd.producer != nil {
			c.emit(vmInst{op: opProduce, a: uint16(resReg)}, cd.Decl.Pos)
			c.emit(vmInst{op: opRet, a: uint16(resReg)}, cd.Decl.Pos)
		}
		c.compileExpr(cd.OutputIR, resReg, true)
		if !c.failed {
			c.emit(vmInst{op: opRet, a: uint16(resReg)}, cd.Decl.Pos)
		}
	}
	// Each slot runs in a separate temporary window. A reentrant force of
	// the same owner must observe the owner's evaluating sentinel.
	if fn.numSlots > 0 {
		fn.slotPC = make([]int, fn.numSlots)
		fn.slotEntry = make([]int, fn.numSlots)
		for si := range fn.numSlots {
			fn.slotEntry[si] = len(fn.code)
			c.emit(vmInst{op: opForceSlot, a: uint16(resReg), b: uint16(si)}, cd.Decl.Pos)
			c.emit(vmInst{op: opRet, a: uint16(resReg)}, cd.Decl.Pos)
			if cd.FastSlotIR == nil || cd.FastSlotIR[si] == nil {
				fn.needsOwner = true
				fn.slotPC[si] = len(fn.code)
				c.emit(vmInst{op: opSelectRule, b: uint16(si)}, cd.Decl.Pos)
				continue
			}
			c.nextReg = c.maxReg
			fn.slotPC[si] = len(fn.code)
			slotRes := c.allocReg()
			c.compileExpr(cd.FastSlotIR[si], slotRes, false)
			c.emit(vmInst{op: opSlotRet, a: uint16(slotRes)}, cd.Decl.Pos)
		}
	}
	c.compileSuspensions(resReg)
	if c.failed {
		if c.failReason != "" {
			return c.failReason
		}
		return "unsupported_ir"
	}
	if c.maxReg > 60000 {
		return "too_many_regs"
	}
	fn.numRegs = c.maxReg
	fn.listLoop = c.compileListLoop()
	fn.scan = c.compileScan()
	return ""
}

func (c *vmCompiler) allocReg() int {
	r := c.nextReg
	c.nextReg++
	if c.nextReg > c.maxReg {
		c.maxReg = c.nextReg
	}
	return r
}

func (c *vmCompiler) allocRegs(n int) int {
	base := c.nextReg
	c.nextReg += n
	if c.nextReg > c.maxReg {
		c.maxReg = c.nextReg
	}
	return base
}

func (c *vmCompiler) emit(inst vmInst, pos token.Pos) int {
	idx := len(c.fn.code)
	c.fn.code = append(c.fn.code, inst)
	c.fn.positions = append(c.fn.positions, pos)
	return idx
}

func (c *vmCompiler) addConst(v vmVal) uint16 {
	idx := len(c.fn.consts)
	c.fn.consts = append(c.fn.consts, v)
	return uint16(idx)
}

func (c *vmCompiler) addDef(cd *compiledDef) uint16 {
	for i, existing := range c.fn.defs {
		if existing == cd {
			return uint16(i)
		}
	}
	idx := len(c.fn.defs)
	c.fn.defs = append(c.fn.defs, cd)
	return uint16(idx)
}

func (c *vmCompiler) addBuiltin(b *BuiltinDef) uint16 {
	for i, existing := range c.fn.builtins {
		if existing == b {
			return uint16(i)
		}
	}
	idx := len(c.fn.builtins)
	c.fn.builtins = append(c.fn.builtins, b)
	return uint16(idx)
}

func (c *vmCompiler) addCallSite(cs vmCallSite) int32 {
	idx := len(c.fn.callSites)
	c.fn.callSites = append(c.fn.callSites, cs)
	return int32(idx)
}

func (c *vmCompiler) addStr(s string) uint16 {
	for i, existing := range c.fn.strs {
		if existing == s {
			return uint16(i)
		}
	}
	idx := len(c.fn.strs)
	c.fn.strs = append(c.fn.strs, s)
	return uint16(idx)
}

func (c *vmCompiler) isFastBuiltin(b *BuiltinDef, mod *BuiltinDef, name string) bool {
	return mod != nil && mod.Nested[name] == b
}

// Use a single mapping for instruction selection and diagnostics.
var vmBitsNames = [...]string{
	bitsOpRotl32:   "rotl32",
	bitsOpRotr32:   "rotr32",
	bitsOpRotl64:   "rotl64",
	bitsOpRotr64:   "rotr64",
	bitsOpClz32:    "clz32",
	bitsOpClz64:    "clz64",
	bitsOpCtz64:    "ctz64",
	bitsOpPopcnt64: "popcnt64",
	bitsOpBitrev:   "bitrev",
	bitsOpMul64Hi:  "mul64_hi",
	bitsOpU64Lt:    "u64_lt",
	bitsOpU64Lte:   "u64_lte",
	bitsOpU64Div:   "u64_div",
	bitsOpU64Mod:   "u64_mod",
}

func (c *vmCompiler) matchBitsOp(b *BuiltinDef) (int32, bool) {
	if c.isFastBuiltin(b, c.bitsMod, b.Name) {
		for op, name := range vmBitsNames {
			if name == b.Name {
				return int32(op), true
			}
		}
	}
	return 0, false
}

func (c *vmCompiler) matchBytesWordOp(b *BuiltinDef) (int32, bool) {
	if c.bytesMod == nil {
		return 0, false
	}
	switch b {
	case c.bytesMod.Nested["get_u16_be"]:
		return wordU16BE, true
	case c.bytesMod.Nested["get_u16_le"]:
		return wordU16LE, true
	case c.bytesMod.Nested["get_u32_be"]:
		return wordU32BE, true
	case c.bytesMod.Nested["get_u32_le"]:
		return wordU32LE, true
	case c.bytesMod.Nested["get_u64_be"]:
		return wordU64BE, true
	case c.bytesMod.Nested["get_u64_le"]:
		return wordU64LE, true
	}
	return 0, false
}

func (c *vmCompiler) trySmallIntLit(expr fastExpr) (int32, bool) {
	lit, ok := expr.(*irLit)
	if !ok {
		return 0, false
	}
	iv, ok := lit.val.(IntVal)
	if !ok || iv.V < math.MinInt32 || iv.V > math.MaxInt32 {
		return 0, false
	}
	return int32(iv.V), true
}

func (c *vmCompiler) compileToReg(expr fastExpr) int {
	if p, ok := expr.(*irDefParam); ok && p.up == 0 {
		return p.idx
	}
	r := c.allocReg()
	c.compileExpr(expr, r, false)
	return r
}

func (c *vmCompiler) compileExpr(expr fastExpr, dst int, tail bool) {
	if c.failed {
		return
	}
	savedTop := c.nextReg
	defer func() {
		// Reclaim temporary registers allocated strictly above dst.
		if savedTop > dst {
			c.nextReg = savedTop
		} else {
			c.nextReg = dst + 1
		}
	}()

	switch e := expr.(type) {
	case *irLit:
		v := toVMVal(e.val)
		switch v.tag {
		case vmNil:
			c.emit(vmInst{op: opLoadNil, a: uint16(dst)}, token.Pos{})
		case vmBool:
			c.emit(vmInst{op: opLoadBool, a: uint16(dst), imm: int32(v.i)}, token.Pos{})
		case vmInt:
			if v.i >= math.MinInt32 && v.i <= math.MaxInt32 {
				c.emit(vmInst{op: opLoadInt, a: uint16(dst), imm: int32(v.i)}, token.Pos{})
			} else {
				ci := c.addConst(v)
				c.emit(vmInst{op: opLoadConst, a: uint16(dst), b: ci}, token.Pos{})
			}
		default:
			ci := c.addConst(v)
			c.emit(vmInst{op: opLoadConst, a: uint16(dst), b: ci}, token.Pos{})
		}

	case *irDefParam:
		if e.up == 0 {
			if dst != e.idx {
				c.emit(vmInst{op: opMove, a: uint16(dst), b: uint16(e.idx)}, token.Pos{})
			}
		} else {
			c.emit(vmInst{op: opLoadUpParam, a: uint16(dst), b: uint16(e.up), c: uint16(e.idx)}, token.Pos{})
		}

	case *irDefSlot:
		if e.up == 0 {
			c.emit(vmInst{op: opForceSlot, a: uint16(dst), b: uint16(e.slotIdx)}, token.Pos{})
		} else {
			c.emit(vmInst{op: opLoadUpSlot, a: uint16(dst), b: uint16(e.up), c: uint16(e.slotIdx)}, token.Pos{})
		}

	case *irTopDef:
		di := c.addDef(e.cd)
		c.emit(vmInst{op: opLoadTopDef, a: uint16(dst), b: di}, token.Pos{})

	case *irTopNestedDef:
		ti := c.addDef(e.targetCD)
		si := c.addDef(e.subCD)
		c.emit(vmInst{op: opLoadTopNested, a: uint16(dst), b: ti, c: si}, token.Pos{})

	case *irSelf:
		c.emit(vmInst{op: opSelf, a: uint16(dst), b: uint16(e.up)}, token.Pos{})
	case *irNestedDef:
		di := c.addDef(e.cd)
		c.emit(vmInst{op: opLoadUpNested, a: uint16(dst), b: uint16(e.up), c: di}, token.Pos{})

	case *irBuiltinDef:
		ci := c.addConst(vmVal{tag: vmObj, obj: e.ref})
		c.emit(vmInst{op: opLoadConst, a: uint16(dst), b: ci}, token.Pos{})

	case *irUnary:
		r := c.compileToReg(e.right)
		switch e.op {
		case token.MINUS:
			c.emit(vmInst{op: opNeg, a: uint16(dst), b: uint16(r)}, e.pos)
		case token.BANG:
			c.emit(vmInst{op: opNot, a: uint16(dst), b: uint16(r)}, e.pos)
		case token.TILDE:
			c.emit(vmInst{op: opBnot, a: uint16(dst), b: uint16(r)}, e.pos)
		default:
			c.failed = true
		}

	case *irBinary:
		if c.compileTypeTest(e, dst) {
			return
		}
		if lit := foldConstants(e); lit != nil {
			c.compileExpr(lit, dst, tail)
			return
		}
		if e.op == token.AND {
			c.compileExpr(e.left, dst, false)
			jIdx := c.emit(vmInst{op: opJmpFalse, a: uint16(dst)}, e.pos)
			c.compileExpr(e.right, dst, false)
			c.fn.code[jIdx].imm = int32(len(c.fn.code))
			c.emit(vmInst{op: opToBool, a: uint16(dst)}, e.pos)
			return
		}
		if e.op == token.OR {
			c.compileExpr(e.left, dst, false)
			jIdx := c.emit(vmInst{op: opJmpTrue, a: uint16(dst)}, e.pos)
			c.compileExpr(e.right, dst, false)
			c.fn.code[jIdx].imm = int32(len(c.fn.code))
			c.emit(vmInst{op: opToBool, a: uint16(dst)}, e.pos)
			return
		}
		// Immediate-operand specializations for hot arithmetic/bitwise ops.
		if imm, ok := c.trySmallIntLit(e.right); ok {
			switch e.op {
			case token.PLUS:
				lr := c.compileToReg(e.left)
				c.emit(vmInst{op: opAddImm, a: uint16(dst), b: uint16(lr), imm: imm}, e.pos)
				return
			case token.MINUS:
				// The left operand may be Float. Subtracting integer zero
				// preserves -0.0, whereas adding integer zero changes its sign.
				lr := c.compileToReg(e.left)
				c.emit(vmInst{op: opSubImm, a: uint16(dst), b: uint16(lr), imm: imm}, e.pos)
				return
			case token.BIT_AND:
				lr := c.compileToReg(e.left)
				c.emit(vmInst{op: opBandImm, a: uint16(dst), b: uint16(lr), imm: imm}, e.pos)
				return
			case token.SHL:
				if imm >= 0 {
					lr := c.compileToReg(e.left)
					c.emit(vmInst{op: opShlImm, a: uint16(dst), b: uint16(lr), imm: imm}, e.pos)
					return
				}
			case token.SHR:
				if imm >= 0 {
					lr := c.compileToReg(e.left)
					c.emit(vmInst{op: opShrImm, a: uint16(dst), b: uint16(lr), imm: imm}, e.pos)
					return
				}
			case token.USHR:
				if imm >= 0 {
					lr := c.compileToReg(e.left)
					c.emit(vmInst{op: opUshrImm, a: uint16(dst), b: uint16(lr), imm: imm}, e.pos)
					return
				}
			}
		}
		lr := c.compileToReg(e.left)
		rr := c.compileToReg(e.right)
		var op vmOp
		switch e.op {
		case token.PLUS:
			op = opAdd
		case token.MINUS:
			op = opSub
		case token.STAR:
			op = opMul
		case token.SLASH:
			op = opDiv
		case token.PERCENT:
			op = opMod
		case token.BIT_AND:
			op = opBand
		case token.BIT_OR:
			op = opBor
		case token.BIT_XOR:
			op = opBxor
		case token.SHL:
			op = opShl
		case token.SHR:
			op = opShr
		case token.USHR:
			op = opUshr
		case token.EQ:
			op = opEq
		case token.NEQ:
			op = opNeq
		case token.LT:
			op = opLt
		case token.LTE:
			op = opLte
		case token.GT:
			op = opGt
		case token.GTE:
			op = opGte
		default:
			c.failed = true
			return
		}
		c.emit(vmInst{op: op, a: uint16(dst), b: uint16(lr), c: uint16(rr)}, e.pos)

	case *irTernary:
		if lit, ok := e.cond.(*irLit); ok {
			branch := e.els
			if IsTruthy(lit.val) {
				branch = e.then
			}
			c.compileExpr(branch, dst, tail)
			return
		}
		condReg := c.compileToReg(e.cond)
		jElse := c.emit(vmInst{op: opJmpFalse, a: uint16(condReg)}, token.Pos{})
		c.compileExpr(e.then, dst, tail)
		var jEnd int
		if !tail {
			jEnd = c.emit(vmInst{op: opJmp}, token.Pos{})
		} else {
			// If the `then` branch emitted a tail jump, no extra ret/jmp is needed,
			// otherwise emit ret directly so tail branches don't fall into else.
			lastOp := c.fn.code[len(c.fn.code)-1].op
			if lastOp != opTailSelf && lastOp != opTailCallVM && lastOp != opRet {
				c.emit(vmInst{op: opRet, a: uint16(dst)}, token.Pos{})
			}
		}
		c.fn.code[jElse].imm = int32(len(c.fn.code))
		c.compileExpr(e.els, dst, tail)
		if !tail {
			c.fn.code[jEnd].imm = int32(len(c.fn.code))
		}

	case *irListLit:
		n := len(e.elems)
		base := c.allocRegs(n)
		for i, el := range e.elems {
			c.compileExpr(el, base+i, false)
		}
		c.emit(vmInst{op: opMakeList, a: uint16(dst), b: uint16(base), c: uint16(n)}, token.Pos{})

	case *irTupleLit:
		n := len(e.elems)
		base := c.allocRegs(n)
		for i, el := range e.elems {
			c.compileExpr(el, base+i, false)
		}
		c.emit(vmInst{op: opMakeTuple, a: uint16(dst), b: uint16(base), c: uint16(n)}, token.Pos{})

	case *irInterpStr:
		var exprCount int
		for _, p := range e.parts {
			if p.expr != nil {
				exprCount++
			}
		}
		base := c.allocRegs(exprCount)
		desc := vmInterpDesc{parts: make([]vmInterpPart, len(e.parts))}
		ei := 0
		for i, p := range e.parts {
			if p.expr == nil {
				desc.parts[i] = vmInterpPart{text: p.text}
			} else {
				c.compileExpr(p.expr, base+ei, false)
				desc.parts[i] = vmInterpPart{isExpr: true, regOff: uint16(ei)}
				ei++
			}
		}
		idx := len(c.fn.interps)
		c.fn.interps = append(c.fn.interps, desc)
		c.emit(vmInst{op: opInterpStr, a: uint16(dst), b: uint16(idx), c: uint16(base)}, token.Pos{})

	case *irField:
		objReg := c.compileToReg(e.object)
		si := uint16(len(c.fn.projections))
		c.fn.projections = append(c.fn.projections, vmProjection{name: e.field})
		if len(c.fn.projections) > 65535 {
			c.failed = true
			return
		}
		c.emit(vmInst{op: opField, a: uint16(dst), b: uint16(objReg), c: si}, e.pos)

	case *irConsume:
		c.compileConsume(e, dst)
	case *irDirectBuiltinCall:
		c.compileBuiltinCall(e, dst)

	case *irDirectDefCall:
		// Constructing a node without triggering `:`
		n := len(e.args)
		base := c.allocRegs(n)
		for i, a := range e.args {
			c.compileExpr(a, base+i, false)
		}
		csIdx := c.addCallSite(vmCallSite{up: e.up, targetCD: e.targetCD, subCD: e.subCD, pos: e.pos})
		c.emit(vmInst{op: opMakeNode, a: uint16(dst), b: uint16(base), c: uint16(n), imm: csIdx}, e.pos)

	case *irTrigger:
		c.compileTrigger(e, dst, tail)

	case *irCall:
		c.compileDynamic(nil, e.callee, e.args, e.namedArgs, e.pos, dst, opCallDyn)
	case *irPipe:
		c.compileDynamic(e.left, e.right, e.restArgs, e.namedArgs, e.pos, dst, invokeMode(tail))
		c.emit(vmInst{op: opTrigger, a: uint16(dst), b: uint16(dst)}, e.pos)
	case *irUnresolved:
		c.emit(vmInst{op: opMissing, a: uint16(dst), b: c.addStr(e.name)}, e.pos)
	default:
		c.failed = true
		c.failReason = fmt.Sprintf("unsupported_ir:%T", expr)
	}
}

// Pipelines evaluate their first argument before looking up the callee.
func (c *vmCompiler) compileDynamic(first, callee fastExpr, args []fastExpr, named []irNamedArg, pos token.Pos, dst int, mode vmOp) {
	n := len(args)
	if first != nil {
		n++
	}
	base := c.allocRegs(n + len(named))
	idx := base
	if first != nil {
		c.compileExpr(first, idx, false)
		idx++
	}
	calleeReg := c.compileToReg(callee)
	for _, a := range args {
		c.compileExpr(a, idx, false)
		idx++
	}
	in := vmInst{op: opCallDyn, a: uint16(dst), b: uint16(calleeReg), c: uint16(base), imm: int32(n)}
	if len(named) > 0 {
		for _, a := range named {
			c.compileExpr(a.value, idx, false)
			idx++
		}
		c.fn.namedSites = append(c.fn.namedSites, named)
		if len(c.fn.namedSites) > 65535 {
			c.failed = true
			return
		}
		in.op = opCallNamed
		in.imm |= int32(len(c.fn.namedSites)-1) << 16
	}
	// Guard only a fresh call immediately under a trigger. The next two
	// instructions are its original constructor and trigger. Failure
	// executes both with the registers we just filled, without replaying
	// any argument, callee expression or side effect.
	if mode != opCallDyn && in.op == opCallDyn && n > 0 {
		c.emit(vmInst{op: mode, a: uint16(dst), b: uint16(base), c: uint16(n), imm: int32(calleeReg)}, pos)
	}
	c.emit(in, pos)
}

func invokeMode(tail bool) vmOp {
	if tail {
		return opTryTailInvoke
	}
	return opTryInvoke
}

// A data constructor, callable instance, unbound default, singleton or
// self reference needs the full node path. Preserve the actual closure's
// parent even if a previous call used another instance of the same def.
func directCallback(v vmVal, n int) *DefRefVal {
	ref, ok := v.obj.(*DefRefVal)
	if !ok || ref.Compiled == nil {
		return nil
	}
	d := ref.Compiled
	if d.vm == nil || d.OutputIR == nil || d.UsesSelf || len(d.Params) != n {
		return nil
	}
	return ref
}

func (c *vmCompiler) compileBuiltinCall(e *irDirectBuiltinCall, dst int) {
	b := e.b
	n := len(e.args)

	// Unboxed specialized opcodes for hot general-purpose builtins.
	if n == 2 && c.isFastBuiltin(b, c.bytesMod, "get") {
		r0 := c.compileToReg(e.args[0])
		r1 := c.compileToReg(e.args[1])
		c.emit(vmInst{op: opBytesGet, a: uint16(dst), b: uint16(r0), c: uint16(r1)}, e.pos)
		return
	}
	if n == 1 && c.isFastBuiltin(b, c.bytesMod, "len") {
		r0 := c.compileToReg(e.args[0])
		c.emit(vmInst{op: opBytesLen, a: uint16(dst), b: uint16(r0)}, e.pos)
		return
	}
	if n == 2 && c.isFastBuiltin(b, c.bytesMod, "push_byte") {
		r0 := c.compileToReg(e.args[0])
		r1 := c.compileToReg(e.args[1])
		c.emit(vmInst{op: opBytesPushByte, a: uint16(dst), b: uint16(r0), c: uint16(r1)}, e.pos)
		return
	}
	if n == 2 {
		if wop, ok := c.matchBytesWordOp(b); ok {
			r0 := c.compileToReg(e.args[0])
			r1 := c.compileToReg(e.args[1])
			c.emit(vmInst{op: opBytesGetWord, a: uint16(dst), b: uint16(r0), c: uint16(r1), imm: wop}, e.pos)
			return
		}
	}
	if n == 2 && c.isFastBuiltin(b, c.iarrayMod, "get") {
		r0 := c.compileToReg(e.args[0])
		r1 := c.compileToReg(e.args[1])
		c.emit(vmInst{op: opIArrGet, a: uint16(dst), b: uint16(r0), c: uint16(r1)}, e.pos)
		return
	}
	if n == 3 && c.isFastBuiltin(b, c.iarrayMod, "set") {
		r0 := c.compileToReg(e.args[0])
		r1 := c.compileToReg(e.args[1])
		r2 := c.compileToReg(e.args[2])
		c.emit(vmInst{op: opIArrSet, a: uint16(dst), b: uint16(r0), c: uint16(r1), imm: int32(r2)}, e.pos)
		return
	}
	if n == 2 && c.isFastBuiltin(b, c.iarrayMod, "push") {
		r0 := c.compileToReg(e.args[0])
		r1 := c.compileToReg(e.args[1])
		c.emit(vmInst{op: opIArrPush, a: uint16(dst), b: uint16(r0), c: uint16(r1)}, e.pos)
		return
	}
	if n == 1 && c.isFastBuiltin(b, c.iarrayMod, "len") {
		r0 := c.compileToReg(e.args[0])
		c.emit(vmInst{op: opIArrLen, a: uint16(dst), b: uint16(r0)}, e.pos)
		return
	}
	if c.listPrims != nil {
		if n == 2 && b == c.listPrims["get"] {
			r0 := c.compileToReg(e.args[0])
			r1 := c.compileToReg(e.args[1])
			c.emit(vmInst{op: opListGet, a: uint16(dst), b: uint16(r0), c: uint16(r1)}, e.pos)
			return
		}
		if n == 1 && b == c.listPrims["len"] {
			r0 := c.compileToReg(e.args[0])
			c.emit(vmInst{op: opListLen, a: uint16(dst), b: uint16(r0)}, e.pos)
			return
		}
	}
	if n == 2 && c.isFastBuiltin(b, c.tupleMod, "get") {
		r0 := c.compileToReg(e.args[0])
		r1 := c.compileToReg(e.args[1])
		c.emit(vmInst{op: opTupleGet, a: uint16(dst), b: uint16(r0), c: uint16(r1)}, e.pos)
		return
	}
	if n == 1 && (c.isFastBuiltin(b, c.tupleMod, "first") || c.isFastBuiltin(b, c.tupleMod, "second")) {
		r0 := c.compileToReg(e.args[0])
		var idx uint16
		if b.Name == "second" {
			idx = 1
		}
		c.emit(vmInst{op: opTupleFixed, a: uint16(dst), b: uint16(r0), c: idx, imm: int32(c.addBuiltin(b))}, e.pos)
		return
	}
	if bop, ok := c.matchBitsOp(b); ok && n == b.ParamCount {
		r0 := c.compileToReg(e.args[0])
		var r1 int
		if n == 2 {
			r1 = c.compileToReg(e.args[1])
		}
		c.emit(vmInst{op: opBitsOp, a: uint16(dst), b: uint16(r0), c: uint16(r1), imm: bop}, e.pos)
		return
	}

	base := c.allocRegs(n)
	for i, a := range e.args {
		c.compileExpr(a, base+i, false)
	}
	bi := c.addBuiltin(b)
	if kind := c.fastPrimitive(b, n); kind != 0 {
		c.emit(vmInst{op: opFastBuiltin, a: uint16(dst), b: uint16(base), c: uint16(n), imm: int32(bi)}, e.pos)
		for len(c.fn.primitives) <= int(bi) {
			c.fn.primitives = append(c.fn.primitives, 0)
		}
		c.fn.primitives[bi] = kind
		return
	}
	c.emit(vmInst{op: opCallBuiltin, a: uint16(dst), b: uint16(base), c: uint16(n), imm: int32(bi)}, e.pos)
}

func (c *vmCompiler) compileTrigger(e *irTrigger, dst int, tail bool) {
	// An irDirectBuiltinCall already includes one trigger. If it is
	// itself the target, keep the outer colon for the returned value.
	// Zero-argument defs must go through `opMakeNode` + `opTrigger` so global singletons
	// share their cached `defaultVal` and trigger `CycleError` on re-entry.
	if dc, ok := e.target.(*irDirectDefCall); ok && !c.fn.entry && dc.subCD.vm != nil && dc.subCD.OutputIR != nil && !dc.subCD.UsesSelf && len(dc.args) > 0 && len(dc.args) == len(dc.subCD.Params) {
		n := len(dc.args)
		base := c.allocRegs(n)
		for i, a := range dc.args {
			c.compileExpr(a, base+i, false)
		}
		if tail {
			// Direct self-recursion with identical lexical parent (top-level or sibling in same parent).
			if dc.subCD == c.fn.cd && (dc.up == -1 || dc.up == 1) {
				c.emit(vmInst{op: opTailSelf, b: uint16(base), c: uint16(n)}, e.pos)
				return
			}
			csIdx := c.addCallSite(vmCallSite{up: dc.up, targetCD: dc.targetCD, subCD: dc.subCD, pos: e.pos})
			c.emit(vmInst{op: opTailCallVM, b: uint16(base), c: uint16(n), imm: csIdx}, e.pos)
			return
		}
		csIdx := c.addCallSite(vmCallSite{up: dc.up, targetCD: dc.targetCD, subCD: dc.subCD, pos: e.pos})
		c.emit(vmInst{op: opCallVM, a: uint16(dst), b: uint16(base), c: uint16(n), imm: csIdx}, e.pos)
		return
	}
	if call, ok := e.target.(*irCall); ok && len(call.args) > 0 && len(call.namedArgs) == 0 {
		c.compileDynamic(nil, call.callee, call.args, nil, call.pos, dst, invokeMode(tail))
		c.emit(vmInst{op: opTrigger, a: uint16(dst), b: uint16(dst)}, e.pos)
		return
	}
	// General trigger `target:`
	tr := c.compileToReg(e.target)
	c.emit(vmInst{op: opTrigger, a: uint16(dst), b: uint16(tr)}, e.pos)
}

// makeResultKeyVM builds an auto_memo resultKey directly from unboxed VM argument registers.
func makeResultKeyVM(cd *compiledDef, parent *NodeInstance, args []vmVal) (resultKey, bool) {
	if len(args) == 0 {
		return resultKey{}, false
	}
	k := resultKey{def: cd}
	if parent != nil {
		k.parent = parent.ID
		if k.parent == 0 {
			return resultKey{}, false
		}
	}
	if len(args) == 1 && (args[0].tag == vmObj || args[0].tag == vmData) {
		if r, ok := args[0].obj.(*vmRecord); ok && r.parent != nil {
			return resultKey{}, false
		}
		if r, ok := fromVMVal(args[0]).(*NodeInstance); ok {
			if r.Compiled == nil || r.Parent != nil || !r.Compiled.IsDataDef || r.Compiled.SlotCount != 0 {
				return resultKey{}, false
			}
			k.record = r.Compiled
			i := 0
			for _, arg := range r.ArgList {
				if i == len(k.data) {
					return resultKey{}, false
				}
				switch x := arg.(type) {
				case NilVal:
					k.data[i] = 'n'
					i++
				case BoolVal:
					if x.V {
						k.data[i] = 't'
					} else {
						k.data[i] = 'f'
					}
					i++
				case IntVal:
					if i+9 > len(k.data) {
						return resultKey{}, false
					}
					k.data[i] = 'i'
					binary.LittleEndian.PutUint64(k.data[i+1:], uint64(x.V))
					i += 9
				case FloatVal:
					if i+9 > len(k.data) || math.IsNaN(x.V) {
						return resultKey{}, false
					}
					k.data[i] = 'd'
					binary.LittleEndian.PutUint64(k.data[i+1:], math.Float64bits(x.V))
					i += 9
				case StrVal:
					if len(x.V) > len(k.data)-i-2 {
						return resultKey{}, false
					}
					k.data[i], k.data[i+1] = 's', byte(len(x.V))
					i += 2
					i += copy(k.data[i:], x.V)
				default:
					return resultKey{}, false
				}
			}
			return k, true
		}
	}
	i := 0
	for _, arg := range args {
		if i == len(k.data) {
			return resultKey{}, false
		}
		switch arg.tag {
		case vmNil:
			k.data[i] = 'n'
			i++
		case vmBool:
			if arg.i != 0 {
				k.data[i] = 't'
			} else {
				k.data[i] = 'f'
			}
			i++
		case vmInt:
			if i+9 > len(k.data) {
				return resultKey{}, false
			}
			k.data[i] = 'i'
			binary.LittleEndian.PutUint64(k.data[i+1:], uint64(arg.i))
			i += 9
		case vmFloat:
			f := math.Float64frombits(uint64(arg.i))
			if i+9 > len(k.data) || math.IsNaN(f) {
				return resultKey{}, false
			}
			k.data[i] = 'd'
			binary.LittleEndian.PutUint64(k.data[i+1:], uint64(arg.i))
			i += 9
		case vmObj:
			sv, ok := arg.obj.(StrVal)
			if !ok || len(sv.V) > len(k.data)-i-2 {
				return resultKey{}, false
			}
			k.data[i], k.data[i+1] = 's', byte(len(sv.V))
			i += 2
			i += copy(k.data[i:], sv.V)
		default:
			return resultKey{}, false
		}
	}
	return k, true
}

func (rt *Runtime) storeAutoMemoVM(cd *compiledDef, key resultKey, res vmVal) {
	var val Value
	switch res.tag {
	case vmInt:
		val = boxInt(res.i)
	case vmBool:
		val = boxBool(res.i != 0)
	case vmNil:
		val = nilVal
	case vmFloat:
		f := math.Float64frombits(uint64(res.i))
		if math.IsNaN(f) {
			return
		}
		val = FloatVal{V: f}
	case vmObj:
		sv, ok := res.obj.(StrVal)
		if !ok || len(sv.V) > 64 {
			return
		}
		val = StrVal{V: strings.Clone(sv.V)}
	default:
		return
	}
	p := &cd.memo
	if p.recursive {
		rt.remember(key, val)
	} else {
		if p.last == nil {
			p.last = &memoEntry{}
		}
		*p.last = memoEntry{key, val}
	}
}

func (rt *Runtime) ensureVMRegs(need int) {
	if need <= len(rt.vmRegs) {
		return
	}
	newCap := len(rt.vmRegs) * 2
	if newCap < need {
		newCap = need + 256
	}
	if need <= vmMaxRegisters {
		newCap = min(newCap, vmMaxRegisters)
	}
	grown := make([]vmVal, newCap)
	copy(grown, rt.vmRegs[:rt.vmRegTop])
	rt.vmRegs = grown
}

func (rt *Runtime) resolveCallSiteParent(cs *vmCallSite, curParent *NodeInstance) (*NodeInstance, error) {
	switch cs.up {
	case -1:
		return nil, nil
	case -2:
		return rt.resolveTopSingleton(cs.targetCD)
	case 0:
		return rt.vmFrames[len(rt.vmFrames)-1].owner, nil
	default:
		p := curParent
		for i := 1; i < cs.up && p != nil; i++ {
			p = p.Parent
		}
		return p, nil
	}
}

// runVM executes fn(args) on the unboxed register VM. Re-entrant safe for HOF callbacks.
func (rt *Runtime) runVM(fn *vmFunc, node *NodeInstance) (Value, error) {
	parent, args := node.Parent, node.ArgList
	mark := rt.vmMark()
	if !rt.roomVM(fn) {
		return nil, depthError(fn.cd.Decl.Name)
	}
	base := mark.reg
	need := base + fn.numRegs
	rt.ensureVMRegs(need)
	rt.vmRegTop = need

	regs := rt.vmRegs
	for i := 0; i < fn.numParams; i++ {
		a := args[i]
		if _, isLazy := a.(LazySlot); isLazy {
			var err error
			a, err = rt.resolveValue(a)
			if err != nil {
				rt.unwindVM(mark)
				return nil, err
			}
			regs = rt.vmRegs
		}
		regs[base+i] = toVMVal(a)
	}
	for i := 0; i < fn.numSlots; i++ {
		regs[base+fn.numParams+i] = vmVal{}
	}

	rt.vmFrames = append(rt.vmFrames, vmFrame{
		owner:  node,
		fn:     fn,
		parent: parent,
		base:   base,
		pc:     0,
	})

	rt.countVM()
	if rt.TraceDefs != nil {
		rt.recordExec(fn.cd, 0)
	}
	for {
		v, err := rt.dispatch(mark.frame, mark.slot)
		if err == nil {
			return v, nil
		}
		if !rt.catchGuard(mark.slot, err) {
			rt.unwindVM(mark)
			return nil, err
		}
	}
}

// Return errors to the boundary of this dispatch. A guarded expression
// can resume at its saved selection point after a failed candidate.
func (rt *Runtime) dispatch(entryFrameTop, entrySlotTop int) (Value, error) {
	top := &rt.vmFrames[len(rt.vmFrames)-1]
	curFn, curParent, base, pc := top.fn, top.parent, top.base, top.pc
	curCode := rt.instructions(curFn)
	regs := rt.vmRegs

	for {
		var request *NodeInstance
		requestedSlot := -1
		inst := curCode[pc]
		pc++

		switch inst.op {
		case opLoadNil:
			regs[base+int(inst.a)] = vmVal{tag: vmNil}

		case opLoadBool:
			regs[base+int(inst.a)] = vmVal{tag: vmBool, i: int64(inst.imm)}

		case opBranchImm:
			a := regs[base+int(inst.b)]
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(inst.imm)}
			if a.tag == vmInt {
				c, j := curCode[pc], curCode[pc+1]
				v := vmVal{tag: vmBool}
				if intRelation(c.op, a.i, int64(inst.imm)) {
					v.i = 1
					pc += 2
				} else {
					pc = int(j.imm)
				}
				regs[base+int(c.a)] = v
				rt.Stats.FastBranches++
			}
		case opLoadInt:
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(inst.imm)}

		case opLoadConst:
			regs[base+int(inst.a)] = curFn.consts[inst.b]

		case opMove:
			regs[base+int(inst.a)] = regs[base+int(inst.b)]

		case opMissing:
			return nil, newRuntimeErr(ErrUndefined, curFn.positions[pc-1], "undefined identifier %q", curFn.strs[inst.b])
		case opSelf:
			p := rt.vmFrames[len(rt.vmFrames)-1].owner
			for i := 0; i < int(inst.b); i++ {
				p = p.Parent
			}
			markEscaped(p)
			regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: p}
		case opForceSlot:
			slotReg := curFn.numParams + int(inst.b)
			owner := rt.vmFrames[len(rt.vmFrames)-1].owner
			if owner != nil {
				idx := int(inst.b)
				th := &owner.Slots[idx]
				switch th.State {
				case stateDone:
					regs[base+int(inst.a)] = toVMVal(th.Val)
					continue
				case stateEvaluating:
					return nil, rt.makeCycleError(evalFrame{owner, idx})
				}
				// A failed guard can have unwound an in-flight read of this
				// slot. The owner's unforced state takes precedence over its mirror.
				regs[base+slotReg] = vmVal{}
				th.State = stateEvaluating
				rt.evalStack = append(rt.evalStack, evalFrame{owner, idx})
			}
			sv := regs[base+slotReg]
			if sv.tag >= vmNil {
				regs[base+int(inst.a)] = sv
				continue
			}
			if sv.tag == vmEvaluating {
				name := fmt.Sprintf("%s.%s", curFn.cd.Decl.Name, curFn.cd.SlotNames[inst.b])
				return nil, &CycleError{
					Chain: []string{name, name},
				}
			}
			regs[base+slotReg].tag = vmEvaluating
			if curCode[curFn.slotPC[inst.b]].op != opSelectRule {
				rt.Stats.ThunksForced++
			}
			rt.vmSlotStack = append(rt.vmSlotStack, vmSlotRet{
				retPC:   pc,
				dstReg:  inst.a,
				slotReg: uint16(slotReg),
			})
			pc = curFn.slotPC[inst.b]

		case opSlotRet:
			val := regs[base+int(inst.a)]
			if rt.vmFrames[len(rt.vmFrames)-1].owner != nil {
				rt.finishVMSlot(curFn, base, &pc, val)
				continue
			}
			// Only a materialized owner can run a guarded selection. A
			// private slot has no heap state or selection to publish.
			last := len(rt.vmSlotStack) - 1
			sr := rt.vmSlotStack[last]
			rt.vmSlotStack = rt.vmSlotStack[:last]
			regs[base+int(sr.slotReg)] = val
			regs[base+int(sr.dstReg)] = val
			pc = sr.retPC
		case opSelectRule:
			err := rt.selectVMRule(curFn, base, &pc, int(inst.b))
			if err != nil {
				return nil, err
			}
		case opCondRet, opRuleRet:
			sr := &rt.vmSlotStack[len(rt.vmSlotStack)-1]
			sel := sr.selection
			v := unwrapOrMarkEscape(fromVMVal(regs[base+int(inst.a)]))
			sel.pending.Val = v
			sel.pending.State = stateDone
			sel.pending = nil
			pc = sel.pc
			if inst.op == opRuleRet {
				val, err := projectRule(sel.chosen, v)
				if err != nil {
					return nil, err
				}
				rt.finishVMSlot(curFn, base, &pc, toVMVal(val))
			}
		case opBound:
			if regs[base+int(inst.a)].tag != vmUnforced {
				pc = int(inst.imm)
			} else if inst.b == 0 {
				return nil, fmt.Errorf("%s: def %q missing required parameter %q", rt.vmFrames[len(rt.vmFrames)-1].callPos, curFn.cd.Decl.Name, curFn.cd.Params[inst.a])
			}
		case opConstruct:
			f := &rt.vmFrames[len(rt.vmFrames)-1]
			n := f.owner
			for i := range n.ArgList {
				n.ArgList[i] = unwrapOrMarkEscape(fromVMVal(regs[base+i]))
			}
			regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: n}
			if !f.triggerConstructed {
				pc++
			}

		case opLoadUpParam:
			p := curParent
			for i := 1; i < int(inst.b) && p != nil; i++ {
				p = p.Parent
			}
			v := p.ArgList[inst.c]
			if v == nil {
				return nil, fmt.Errorf("parameter %q referenced before initialization", p.Compiled.Params[inst.c])
			}
			if _, isLazy := v.(LazySlot); isLazy {
				var err error
				v, err = rt.resolveValue(v)
				if err != nil {
					return nil, err
				}
				regs = rt.vmRegs
			}
			regs[base+int(inst.a)] = toVMVal(v)

		case opLoadUpSlot:
			p := curParent
			for i := 1; i < int(inst.b) && p != nil; i++ {
				p = p.Parent
			}
			request = p
			requestedSlot = int(inst.c)

		case opLoadTopDef:
			cd := curFn.defs[inst.b]
			if isZeroArgDataDef(cd) {
				v, err := rt.resolveTopSingleton(cd)
				if err != nil {
					return nil, err
				}
				regs = rt.vmRegs
				regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: v}
			} else if cd.SingletonRef != nil {
				regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: cd.SingletonRef}
			} else {
				regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: &DefRefVal{Name: cd.Decl.Name, Compiled: cd}}
			}

		case opLoadTopNested:
			tcd := curFn.defs[inst.b]
			scd := curFn.defs[inst.c]
			p, err := rt.resolveTopSingleton(tcd)
			if err != nil {
				return nil, err
			}
			if isZeroArgDataDef(scd) {
				v, err := rt.instantiateUserDef(scd, p, nil)
				if err != nil {
					return nil, err
				}
				regs = rt.vmRegs
				regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: v}
			} else {
				regs = rt.vmRegs
				regs[base+int(inst.a)] = nestedVMRef(scd, p)
			}

		case opLoadUpNested:
			p := curParent
			if inst.b == 0 {
				p = rt.vmFrames[len(rt.vmFrames)-1].owner
			}
			for i := 1; i < int(inst.b) && p != nil; i++ {
				p = p.Parent
			}
			markEscaped(p)
			scd := curFn.defs[inst.c]
			if isZeroArgDataDef(scd) {
				v, err := rt.instantiateUserDef(scd, p, nil)
				if err != nil {
					return nil, err
				}
				regs = rt.vmRegs
				regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: v}
			} else {
				regs[base+int(inst.a)] = nestedVMRef(scd, p)
			}

		case opAddImm:
			lv := regs[base+int(inst.b)]
			if lv.tag == vmInt {
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i + int64(inst.imm)}
			} else if lv.tag == vmFloat {
				regs[base+int(inst.a)] = floatVM(scalarFloat(lv) + float64(inst.imm))
			} else {
				v, err := evalArith(fromVMVal(lv), boxInt(int64(inst.imm)), token.PLUS, curFn.positions[pc-1])
				if err != nil {
					return nil, err
				}
				regs[base+int(inst.a)] = toVMVal(v)
			}

		case opSubImm:
			lv := regs[base+int(inst.b)]
			if lv.tag == vmInt {
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i - int64(inst.imm)}
			} else if lv.tag == vmFloat {
				regs[base+int(inst.a)] = floatVM(scalarFloat(lv) - float64(inst.imm))
			} else {
				v, err := evalArith(fromVMVal(lv), boxInt(int64(inst.imm)), token.MINUS, curFn.positions[pc-1])
				if err != nil {
					return nil, err
				}
				regs[base+int(inst.a)] = toVMVal(v)
			}

		case opAdd:
			lv := regs[base+int(inst.b)]
			rv := regs[base+int(inst.c)]
			if lv.tag == vmInt && rv.tag == vmInt {
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i + rv.i}
			} else if numericPair(lv, rv) {
				f := scalarFloat(lv) + scalarFloat(rv)
				regs[base+int(inst.a)] = vmVal{tag: vmFloat, i: int64(math.Float64bits(f))}
			} else {
				lb, rb := fromVMVal(lv), fromVMVal(rv)
				if ls, ok1 := lb.(StrVal); ok1 {
					if rs, ok2 := rb.(StrVal); ok2 {
						regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: StrVal{V: ls.V + rs.V}}
						continue
					}
				}
				v, err := evalArith(lb, rb, token.PLUS, curFn.positions[pc-1])
				if err != nil {
					return nil, err
				}
				regs[base+int(inst.a)] = toVMVal(v)
			}

		case opSub:
			lv := regs[base+int(inst.b)]
			rv := regs[base+int(inst.c)]
			if lv.tag == vmInt && rv.tag == vmInt {
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i - rv.i}
			} else if numericPair(lv, rv) {
				f := scalarFloat(lv) - scalarFloat(rv)
				regs[base+int(inst.a)] = vmVal{tag: vmFloat, i: int64(math.Float64bits(f))}
			} else {
				v, err := evalArith(fromVMVal(lv), fromVMVal(rv), token.MINUS, curFn.positions[pc-1])
				if err != nil {
					return nil, err
				}
				regs[base+int(inst.a)] = toVMVal(v)
			}

		case opMul:
			lv := regs[base+int(inst.b)]
			rv := regs[base+int(inst.c)]
			if lv.tag == vmInt && rv.tag == vmInt {
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i * rv.i}
			} else if numericPair(lv, rv) {
				f := scalarFloat(lv) * scalarFloat(rv)
				regs[base+int(inst.a)] = vmVal{tag: vmFloat, i: int64(math.Float64bits(f))}
			} else {
				v, err := evalArith(fromVMVal(lv), fromVMVal(rv), token.STAR, curFn.positions[pc-1])
				if err != nil {
					return nil, err
				}
				regs[base+int(inst.a)] = toVMVal(v)
			}

		case opDiv:
			lv := regs[base+int(inst.b)]
			rv := regs[base+int(inst.c)]
			if lv.tag == vmInt && rv.tag == vmInt {
				if rv.i == 0 {
					return nil, newRuntimeErr(ErrDivZero, curFn.positions[pc-1], "division by zero")
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i / rv.i}
			} else if numericPair(lv, rv) {
				if scalarFloat(rv) == 0 {
					return nil, newRuntimeErr(ErrDivZero, curFn.positions[pc-1], "division by zero")
				}
				regs[base+int(inst.a)] = floatVM(scalarFloat(lv) / scalarFloat(rv))
			} else {
				v, err := evalArith(fromVMVal(lv), fromVMVal(rv), token.SLASH, curFn.positions[pc-1])
				if err != nil {
					return nil, err
				}
				regs[base+int(inst.a)] = toVMVal(v)
			}

		case opMod:
			lv := regs[base+int(inst.b)]
			rv := regs[base+int(inst.c)]
			if lv.tag == vmInt && rv.tag == vmInt {
				if rv.i == 0 {
					return nil, newRuntimeErr(ErrModZero, curFn.positions[pc-1], "modulo by zero")
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i % rv.i}
			} else {
				v, err := evalArith(fromVMVal(lv), fromVMVal(rv), token.PERCENT, curFn.positions[pc-1])
				if err != nil {
					return nil, err
				}
				regs[base+int(inst.a)] = toVMVal(v)
			}

		case opBandImm:
			lv := regs[base+int(inst.b)]
			if lv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, curFn.positions[pc-1], "bitwise operator & requires Int operands, got %s and Int", fromVMVal(lv).TypeName())
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i & int64(inst.imm)}

		case opBand:
			lv, rv := regs[base+int(inst.b)], regs[base+int(inst.c)]
			if lv.tag != vmInt || rv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, curFn.positions[pc-1], "bitwise operator & requires Int operands, got %s and %s", fromVMVal(lv).TypeName(), fromVMVal(rv).TypeName())
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i & rv.i}

		case opBor:
			lv, rv := regs[base+int(inst.b)], regs[base+int(inst.c)]
			if lv.tag != vmInt || rv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, curFn.positions[pc-1], "bitwise operator | requires Int operands, got %s and %s", fromVMVal(lv).TypeName(), fromVMVal(rv).TypeName())
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i | rv.i}

		case opBxor:
			lv, rv := regs[base+int(inst.b)], regs[base+int(inst.c)]
			if lv.tag != vmInt || rv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, curFn.positions[pc-1], "bitwise operator ^ requires Int operands, got %s and %s", fromVMVal(lv).TypeName(), fromVMVal(rv).TypeName())
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i ^ rv.i}

		case opShlImm:
			lv := regs[base+int(inst.b)]
			if lv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, curFn.positions[pc-1], "bitwise operator << requires Int operands, got %s and Int", fromVMVal(lv).TypeName())
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i << uint(inst.imm)}

		case opShl:
			lv, rv := regs[base+int(inst.b)], regs[base+int(inst.c)]
			if lv.tag != vmInt || rv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, curFn.positions[pc-1], "bitwise operator << requires Int operands, got %s and %s", fromVMVal(lv).TypeName(), fromVMVal(rv).TypeName())
			}
			if rv.i < 0 {
				return nil, newRuntimeErr(ErrNegShift, curFn.positions[pc-1], "negative shift count %d", rv.i)
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i << uint(rv.i)}

		case opShrImm:
			lv := regs[base+int(inst.b)]
			if lv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, curFn.positions[pc-1], "bitwise operator >> requires Int operands, got %s and Int", fromVMVal(lv).TypeName())
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i >> uint(inst.imm)}

		case opShr:
			lv, rv := regs[base+int(inst.b)], regs[base+int(inst.c)]
			if lv.tag != vmInt || rv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, curFn.positions[pc-1], "bitwise operator >> requires Int operands, got %s and %s", fromVMVal(lv).TypeName(), fromVMVal(rv).TypeName())
			}
			if rv.i < 0 {
				return nil, newRuntimeErr(ErrNegShift, curFn.positions[pc-1], "negative shift count %d", rv.i)
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.i >> uint(rv.i)}

		case opUshrImm:
			lv := regs[base+int(inst.b)]
			if lv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, curFn.positions[pc-1], "bitwise operator >>> requires Int operands, got %s and Int", fromVMVal(lv).TypeName())
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(uint64(lv.i) >> uint(inst.imm))}

		case opUshr:
			lv, rv := regs[base+int(inst.b)], regs[base+int(inst.c)]
			if lv.tag != vmInt || rv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, curFn.positions[pc-1], "bitwise operator >>> requires Int operands, got %s and %s", fromVMVal(lv).TypeName(), fromVMVal(rv).TypeName())
			}
			if rv.i < 0 {
				return nil, newRuntimeErr(ErrNegShift, curFn.positions[pc-1], "negative shift count %d", rv.i)
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(uint64(lv.i) >> uint(rv.i))}

		case opNeg:
			rv := regs[base+int(inst.b)]
			if rv.tag == vmInt {
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: -rv.i}
			} else if rv.tag == vmFloat {
				f := -math.Float64frombits(uint64(rv.i))
				regs[base+int(inst.a)] = vmVal{tag: vmFloat, i: int64(math.Float64bits(f))}
			} else {
				return nil, newRuntimeErr(ErrType, curFn.positions[pc-1], "unary `-` expects number, got %s", fromVMVal(rv).TypeName())
			}

		case opNot:
			if vmTruthy(regs[base+int(inst.b)]) {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 0}
			} else {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 1}
			}

		case opToBool:
			if vmTruthy(regs[base+int(inst.a)]) {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 1}
			} else {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 0}
			}

		case opBnot:
			rv := regs[base+int(inst.b)]
			if rv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, curFn.positions[pc-1], "unary `~` expects Int, got %s", fromVMVal(rv).TypeName())
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: ^rv.i}

		case opEq:
			lv, rv := regs[base+int(inst.b)], regs[base+int(inst.c)]
			var eq bool
			if lv.tag == vmInt && rv.tag == vmInt {
				eq = lv.i == rv.i
			} else if lv.tag == vmBool && rv.tag == vmBool {
				eq = lv.i == rv.i
			} else if lv.tag == vmNil && rv.tag == vmNil {
				eq = true
			} else {
				eq = fromVMVal(lv).Equal(fromVMVal(rv))
			}
			if eq {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 1}
			} else {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 0}
			}

		case opNeq:
			lv, rv := regs[base+int(inst.b)], regs[base+int(inst.c)]
			var eq bool
			if lv.tag == vmInt && rv.tag == vmInt {
				eq = lv.i == rv.i
			} else if lv.tag == vmBool && rv.tag == vmBool {
				eq = lv.i == rv.i
			} else if lv.tag == vmNil && rv.tag == vmNil {
				eq = true
			} else {
				eq = fromVMVal(lv).Equal(fromVMVal(rv))
			}
			if !eq {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 1}
			} else {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 0}
			}

		case opLt:
			lv, rv := regs[base+int(inst.b)], regs[base+int(inst.c)]
			var res bool
			if lv.tag == vmInt && rv.tag == vmInt {
				res = lv.i < rv.i
			} else {
				cmp, err := Compare(fromVMVal(lv), fromVMVal(rv))
				if err != nil {
					return nil, wrapRuntimePos(curFn.positions[pc-1], err)
				}
				res = cmp < 0
			}
			if res {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 1}
			} else {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 0}
			}

		case opLte:
			lv, rv := regs[base+int(inst.b)], regs[base+int(inst.c)]
			var res bool
			if lv.tag == vmInt && rv.tag == vmInt {
				res = lv.i <= rv.i
			} else {
				cmp, err := Compare(fromVMVal(lv), fromVMVal(rv))
				if err != nil {
					return nil, wrapRuntimePos(curFn.positions[pc-1], err)
				}
				res = cmp <= 0
			}
			if res {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 1}
			} else {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 0}
			}

		case opGt:
			lv, rv := regs[base+int(inst.b)], regs[base+int(inst.c)]
			var res bool
			if lv.tag == vmInt && rv.tag == vmInt {
				res = lv.i > rv.i
			} else {
				cmp, err := Compare(fromVMVal(lv), fromVMVal(rv))
				if err != nil {
					return nil, wrapRuntimePos(curFn.positions[pc-1], err)
				}
				res = cmp > 0
			}
			if res {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 1}
			} else {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 0}
			}

		case opGte:
			lv, rv := regs[base+int(inst.b)], regs[base+int(inst.c)]
			var res bool
			if lv.tag == vmInt && rv.tag == vmInt {
				res = lv.i >= rv.i
			} else {
				cmp, err := Compare(fromVMVal(lv), fromVMVal(rv))
				if err != nil {
					return nil, wrapRuntimePos(curFn.positions[pc-1], err)
				}
				res = cmp >= 0
			}
			if res {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 1}
			} else {
				regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 0}
			}

		case opJmp:
			pc = int(inst.imm)

		case opJmpFalse:
			if !vmTruthy(regs[base+int(inst.a)]) {
				pc = int(inst.imm)
			}

		case opJmpTrue:
			if vmTruthy(regs[base+int(inst.a)]) {
				pc = int(inst.imm)
			}

		case opMakeList:
			n := int(inst.c)
			if n == 0 {
				regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: emptyListVal}
			} else {
				elems := make([]Value, n)
				for i := 0; i < n; i++ {
					elems[i] = unwrapOrMarkEscape(fromVMVal(regs[base+int(inst.b)+i]))
				}
				regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: newOwnedList(elems)}
			}

		case opMakeTuple:
			n := int(inst.c)
			elems := make([]Value, n)
			for i := 0; i < n; i++ {
				elems[i] = unwrapOrMarkEscape(fromVMVal(regs[base+int(inst.b)+i]))
			}
			regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: &TupleVal{Elems: elems}}

		case opInterpStr:
			desc := curFn.interps[inst.b]
			var sb strings.Builder
			for _, p := range desc.parts {
				if !p.isExpr {
					sb.WriteString(p.text)
				} else {
					v := fromVMVal(regs[base+int(inst.c)+int(p.regOff)])
					if hasLazySlot(v) {
						var err error
						v, err = rt.deepResolveValue(v)
						if err != nil {
							return nil, err
						}
						regs = rt.vmRegs
					}
					sb.WriteString(v.Display())
				}
			}
			regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: StrVal{V: sb.String()}}

		case opTestType:
			x := regs[base+int(inst.b)]
			eq := x.typeName() == curFn.strs[inst.c]
			regs[base+int(inst.a)] = vmBoolVal(eq != (inst.imm != 0))
			rt.Stats.TypeTests++
		case opField:
			x := regs[base+int(inst.b)]
			site := &curFn.projections[inst.c]
			if v, ok := site.read(x); ok {
				regs[base+int(inst.a)] = v
				continue
			}
			v, err := rt.evalFieldAccess(fromVMVal(x), site.name, curFn.positions[pc-1])
			if err != nil {
				return nil, err
			}
			regs = rt.vmRegs
			if slot, ok := v.(LazySlot); ok {
				request = slot.Owner
				requestedSlot = slot.SlotIdx
				break
			}
			regs[base+int(inst.a)] = toVMVal(v)
		case opTrigger:
			frame := &rt.vmFrames[len(rt.vmFrames)-1]
			if h := frame.hof; h != nil {
				val, err := h.receive(rt, fromVMVal(regs[base+int(inst.a)]))
				if err != nil {
					return nil, err
				}
				if val == nil {
					request, requestedSlot = h.next(rt)
					pc--
					break
				}
				h.node.defaultVal = val
				h.node.defaultState = stateDone
				rt.popEvalFrame()
				frame.hof = nil
				regs[base+int(inst.a)] = toVMVal(val)
				continue
			}
			v := fromVMVal(regs[base+int(inst.b)])
			if n, ok := v.(*NodeInstance); ok && n.Builtin != nil {
				if h := rt.beginHOF(n); h != nil {
					frame.hof = h
					request, requestedSlot = h.next(rt)
					pc--
					break
				}
			}
			if ref, ok := v.(*DefRefVal); ok && ref.Compiled != nil {
				if ref.Compiled.HasDefaults && ref.Compiled.vm != nil {
					request = rt.acquireNode(ref.Compiled, ref.Parent, make([]Value, len(ref.Compiled.Params)), false)
					requestedSlot = vmBind
					break
				}
				var err error
				v, err = rt.instantiateZeroArgRef(ref, token.Pos{})
				if err != nil {
					return nil, err
				}
				regs = rt.vmRegs
			}
			if n, ok := v.(*NodeInstance); ok && n.Compiled != nil && n.Compiled.vm != nil && n.Compiled.OutputIR != nil {
				request = n
				break
			}
			val, err := rt.triggerValue(v)
			if err != nil {
				return nil, err
			}
			regs = rt.vmRegs
			regs[base+int(inst.a)] = toVMVal(val)

		case opMakeNode:
			cs := &curFn.callSites[inst.imm]
			p, err := rt.resolveCallSiteParent(cs, curParent)
			if err != nil {
				return nil, err
			}
			regs = rt.vmRegs
			n := int(inst.c)
			if d := cs.subCD; n > 0 && n <= 3 && d.IsDataDef && d.SlotCount == 0 {
				start := base + int(inst.b)
				if r := rt.smallRecord(d, p, regs[start:start+n]); r != nil {
					regs[base+int(inst.a)] = vmVal{tag: vmData, obj: r}
					continue
				}
			}
			argBase := len(rt.argStack)
			for i := 0; i < n; i++ {
				rt.argStack = append(rt.argStack, fromVMVal(regs[base+int(inst.b)+i]))
			}
			instNode, err := rt.instantiateUserDef(cs.subCD, p, rt.argStack[argBase:])
			rt.popArgStack(argBase)
			if err != nil {
				return nil, err
			}
			regs = rt.vmRegs
			regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: instNode}

		case opProduce:
			var buf [3]Value
			for i := range curFn.numParams {
				buf[i] = fromVMVal(regs[base+i])
			}
			if out := curFn.cd.producer.run(rt, buf[:curFn.numParams], nil); out != nil {
				regs[base+int(inst.a)] = toVMVal(out)
			} else {
				pc++
			} // Skip the fast return and execute the original body.
		case opConsume:
			n := regs[base+int(inst.b)].obj.(*NodeInstance)
			if out := n.Compiled.producer.run(rt, n.ArgList, curFn.consumers[inst.c]); out != nil {
				regs[base+int(inst.a)] = toVMVal(out)
				pc = int(inst.imm)
			}
		case opFastBuiltin:
			start := base + int(inst.b)
			if v, ok := runPrimitive(curFn.primitives[inst.imm], regs[start:start+int(inst.c)]); ok {
				regs[base+int(inst.a)] = v
				rt.Stats.FastPrimitives++
				continue
			}
			// Delegate all invalid arguments to the original builtin. Its
			// arity, error message and the evaluation order stay identical.
			fallthrough
		case opCallBuiltin:
			b := curFn.builtins[inst.imm]
			n := int(inst.c)
			argBase := len(rt.argStack)
			for i := 0; i < n; i++ {
				rt.argStack = append(rt.argStack, fromVMVal(regs[base+int(inst.b)+i]))
			}
			res, err := b.FastCall(rt, rt.argStack[argBase:])
			rt.popArgStack(argBase)
			if err != nil {
				return nil, err
			}
			regs = rt.vmRegs
			regs[base+int(inst.a)] = toVMVal(res)

		case opCallDyn, opCallNamed:
			callee := fromVMVal(regs[base+int(inst.b)])
			n := int(uint16(inst.imm))
			start := base + int(inst.c)
			var named []namedArgVal
			if inst.op == opCallNamed {
				names := curFn.namedSites[uint16(inst.imm>>16)]
				named = make([]namedArgVal, len(names))
				for i, x := range names {
					named[i] = namedArgVal{Name: x.name, Pos: x.pos, Val: fromVMVal(regs[start+n+i])}
				}
			}
			args := make([]Value, n)
			for i, v := range regs[start : start+n] {
				args[i] = fromVMVal(v)
			}
			if ref, ok := callee.(*DefRefVal); ok && ref.Compiled != nil && ref.Compiled.HasDefaults && ref.Compiled.vm != nil && n+len(named) < len(ref.Compiled.Params) {
				args, err := bindExplicit(ref.Compiled, args, named, curFn.positions[pc-1])
				if err != nil {
					return nil, err
				}
				request = rt.acquireNode(ref.Compiled, ref.Parent, args, false)
				requestedSlot = vmBind
				break
			}
			res, err := rt.evalCallValue(callee, args, named, curFn.positions[pc-1])
			if err != nil {
				return nil, err
			}
			regs = rt.vmRegs
			regs[base+int(inst.a)] = toVMVal(res)

		case opBytesGet:
			rb := regs[base+int(inst.b)]
			bv, ok := rb.obj.(*BytesVal)
			if !ok || rb.tag != vmObj {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.get: expected Bytes, got %s", fromVMVal(rb).TypeName())
			}
			iv := regs[base+int(inst.c)]
			if iv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.get(b, i): index must be Int, got %s", fromVMVal(iv).TypeName())
			}
			bs := bv.Bytes()
			idx := iv.i
			if idx < 0 {
				idx += int64(len(bs))
			}
			if idx < 0 || idx >= int64(len(bs)) {
				return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get(%d) out of range [0, %d)", iv.i, len(bs))
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(bs[idx])}

		case opBytesLen:
			rb := regs[base+int(inst.b)]
			bv, ok := rb.obj.(*BytesVal)
			if !ok || rb.tag != vmObj {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.len: expected Bytes, got %s", fromVMVal(rb).TypeName())
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(bv.Len())}

		case opBytesPushByte:
			rb := regs[base+int(inst.b)]
			bv, ok := rb.obj.(*BytesVal)
			if !ok || rb.tag != vmObj {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.push_byte: expected Bytes, got %s", fromVMVal(rb).TypeName())
			}
			vv := regs[base+int(inst.c)]
			if vv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.push_byte: byte must be Int, got %s", fromVMVal(vv).TypeName())
			}
			if vv.i < 0 || vv.i > 255 {
				return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.push_byte: byte must be in 0..255, got %d", vv.i)
			}
			regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: ConcatBytes(bv, singleByteVals[byte(vv.i)])}

		case opBytesGetWord:
			wordName := func(op int32) string {
				switch op {
				case wordU16BE:
					return "get_u16_be"
				case wordU16LE:
					return "get_u16_le"
				case wordU32BE:
					return "get_u32_be"
				case wordU32LE:
					return "get_u32_le"
				case wordU64BE:
					return "get_u64_be"
				default:
					return "get_u64_le"
				}
			}
			rb := regs[base+int(inst.b)]
			bv, ok := rb.obj.(*BytesVal)
			if !ok || rb.tag != vmObj {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.%s: expected Bytes, got %s", wordName(inst.imm), fromVMVal(rb).TypeName())
			}
			ov := regs[base+int(inst.c)]
			if ov.tag != vmInt {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.%s: offset must be Int, got %s", wordName(inst.imm), fromVMVal(ov).TypeName())
			}
			bs := bv.Bytes()
			off := ov.i
			switch inst.imm {
			case wordU16BE:
				if !checkBytesWordBounds(len(bs), off, 2) {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get_u16_be(%d) out of range [0, %d]", off, len(bs)-2)
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(binary.BigEndian.Uint16(bs[off:]))}
			case wordU16LE:
				if !checkBytesWordBounds(len(bs), off, 2) {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get_u16_le(%d) out of range [0, %d]", off, len(bs)-2)
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(binary.LittleEndian.Uint16(bs[off:]))}
			case wordU32BE:
				if !checkBytesWordBounds(len(bs), off, 4) {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get_u32_be(%d) out of range [0, %d]", off, len(bs)-4)
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(binary.BigEndian.Uint32(bs[off:]))}
			case wordU32LE:
				if !checkBytesWordBounds(len(bs), off, 4) {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get_u32_le(%d) out of range [0, %d]", off, len(bs)-4)
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(binary.LittleEndian.Uint32(bs[off:]))}
			case wordU64BE:
				if !checkBytesWordBounds(len(bs), off, 8) {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get_u64_be(%d) out of range [0, %d]", off, len(bs)-8)
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(binary.BigEndian.Uint64(bs[off:]))}
			case wordU64LE:
				if !checkBytesWordBounds(len(bs), off, 8) {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get_u64_le(%d) out of range [0, %d]", off, len(bs)-8)
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(binary.LittleEndian.Uint64(bs[off:]))}
			}

		case opIArrGet:
			ra := regs[base+int(inst.b)]
			av, ok := ra.obj.(*IArrayVal)
			if !ok || ra.tag != vmObj {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "iarray.get: expected IArray, got %s", fromVMVal(ra).TypeName())
			}
			iv := regs[base+int(inst.c)]
			if iv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "iarray.get(arr, i): index must be Int, got %s", fromVMVal(iv).TypeName())
			}
			idx := iv.i
			n := int64(av.length)
			if idx < 0 {
				idx += n
			}
			if idx < 0 || idx >= n {
				return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "iarray.get(%d) out of range [0, %d)", iv.i, n)
			}
			if d := av.node.data; d != nil {
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: d[idx]}
			} else {
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: av.reroot()[idx]}
			}

		case opIArrSet:
			ra := regs[base+int(inst.b)]
			av, ok := ra.obj.(*IArrayVal)
			if !ok || ra.tag != vmObj {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "iarray.set: expected IArray, got %s", fromVMVal(ra).TypeName())
			}
			iv := regs[base+int(inst.c)]
			vv := regs[base+int(inst.imm)]
			if iv.tag != vmInt || vv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "iarray.set(arr, i, v): expects (IArray, Int, Int)")
			}
			idx := iv.i
			n := int64(av.length)
			if idx < 0 {
				idx += n
			}
			if idx < 0 || idx >= n {
				return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "iarray.set(%d) out of range [0, %d)", iv.i, n)
			}
			regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: av.Set(int(idx), vv.i)}

		case opIArrPush:
			ra := regs[base+int(inst.b)]
			av, ok := ra.obj.(*IArrayVal)
			if !ok || ra.tag != vmObj {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "iarray.push: expected IArray, got %s", fromVMVal(ra).TypeName())
			}
			vv := regs[base+int(inst.c)]
			if vv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "iarray.push(arr, v): value must be Int, got %s", fromVMVal(vv).TypeName())
			}
			regs[base+int(inst.a)] = vmVal{tag: vmObj, obj: av.Push(vv.i)}

		case opIArrLen:
			ra := regs[base+int(inst.b)]
			av, ok := ra.obj.(*IArrayVal)
			if !ok || ra.tag != vmObj {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "iarray.len: expected IArray, got %s", fromVMVal(ra).TypeName())
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(av.length)}

		case opListGet:
			rl := regs[base+int(inst.b)]
			lv, ok := rl.obj.(*ListVal)
			if !ok || rl.tag != vmObj {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "list.get: expected List, got %s", fromVMVal(rl).TypeName())
			}
			iv := regs[base+int(inst.c)]
			if iv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "list.get(xs, i): index must be Int, got %s", fromVMVal(iv).TypeName())
			}
			idx := iv.i
			n := int64(lv.Len())
			if idx < 0 {
				idx += n
			}
			if idx < 0 || idx >= n {
				return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "list.get(%d) out of range for list of length %d", iv.i, n)
			}
			if lv.packedInts() {
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: lv.root.(*intPages).get(int(idx))}
			} else {
				regs[base+int(inst.a)] = toVMVal(lv.Get(int(idx)))
			}

		case opListLen:
			rl := regs[base+int(inst.b)]
			lv, ok := rl.obj.(*ListVal)
			if !ok || rl.tag != vmObj {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "list.len: expected List, got %s", fromVMVal(rl).TypeName())
			}
			regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(lv.Len())}

		case opTupleFixed:
			arg := regs[base+int(inst.b)]
			if tv, ok := arg.obj.(*TupleVal); arg.tag == vmObj && ok && int(inst.c) < len(tv.Elems) {
				regs[base+int(inst.a)] = toVMVal(tv.Elems[inst.c])
				continue
			}
			// Delegate invalid inputs to the original tuple.first/second
			// builtin so type and bounds errors keep the source operation.
			v, err := curFn.builtins[inst.imm].FastCall(rt, []Value{fromVMVal(arg)})
			if err != nil {
				return nil, err
			}
			regs[base+int(inst.a)] = toVMVal(v)

		case opTupleGet:
			rtv := regs[base+int(inst.b)]
			tv, ok := rtv.obj.(*TupleVal)
			if !ok || rtv.tag != vmObj {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "tuple.get: expected Tuple, got %s", fromVMVal(rtv).TypeName())
			}
			iv := regs[base+int(inst.c)]
			if iv.tag != vmInt {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "tuple.get(t, i): index must be Int, got %s", fromVMVal(iv).TypeName())
			}
			idx := iv.i
			n := int64(len(tv.Elems))
			if idx < 0 {
				idx += n
			}
			if idx < 0 || idx >= n {
				return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "tuple.get(%d) out of range for tuple of length %d", iv.i, n)
			}
			regs[base+int(inst.a)] = toVMVal(tv.Elems[idx])

		case opBitsOp:
			r0 := regs[base+int(inst.b)]
			if r0.tag != vmInt {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "bits.%s: expected Int, got %s", vmBitsNames[inst.imm], fromVMVal(r0).TypeName())
			}
			switch inst.imm {
			case bitsOpRotl32:
				r1 := regs[base+int(inst.c)]
				if r1.tag != vmInt {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bits.rotl32: expected Int, got %s", fromVMVal(r1).TypeName())
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(bits.RotateLeft32(uint32(r0.i), int(r1.i)))}
			case bitsOpRotr32:
				r1 := regs[base+int(inst.c)]
				if r1.tag != vmInt {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bits.rotr32: expected Int, got %s", fromVMVal(r1).TypeName())
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(bits.RotateLeft32(uint32(r0.i), -int(r1.i)))}
			case bitsOpRotl64:
				r1 := regs[base+int(inst.c)]
				if r1.tag != vmInt {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bits.rotl64: expected Int, got %s", fromVMVal(r1).TypeName())
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(bits.RotateLeft64(uint64(r0.i), int(r1.i)))}
			case bitsOpRotr64:
				r1 := regs[base+int(inst.c)]
				if r1.tag != vmInt {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bits.rotr64: expected Int, got %s", fromVMVal(r1).TypeName())
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(bits.RotateLeft64(uint64(r0.i), -int(r1.i)))}
			case bitsOpClz32:
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(bits.LeadingZeros32(uint32(r0.i)))}
			case bitsOpClz64:
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(bits.LeadingZeros64(uint64(r0.i)))}
			case bitsOpCtz64:
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(bits.TrailingZeros64(uint64(r0.i)))}
			case bitsOpPopcnt64:
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(bits.OnesCount64(uint64(r0.i)))}
			case bitsOpBitrev:
				r1 := regs[base+int(inst.c)]
				if r1.tag != vmInt {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bits.bitrev: expected Int, got %s", fromVMVal(r1).TypeName())
				}
				if r1.i < 0 || r1.i > 64 {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bits.bitrev: width must be in 0..64, got %d", r1.i)
				}
				if r1.i == 0 {
					regs[base+int(inst.a)] = vmVal{tag: vmInt, i: 0}
				} else {
					regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(bits.Reverse64(uint64(r0.i)) >> uint(64-r1.i))}
				}
			case bitsOpMul64Hi:
				r1 := regs[base+int(inst.c)]
				if r1.tag != vmInt {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bits.mul64_hi: expected Int, got %s", fromVMVal(r1).TypeName())
				}
				hi, _ := bits.Mul64(uint64(r0.i), uint64(r1.i))
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(hi)}
			case bitsOpU64Lt:
				r1 := regs[base+int(inst.c)]
				if r1.tag != vmInt {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bits.u64_lt: expected Int, got %s", fromVMVal(r1).TypeName())
				}
				if uint64(r0.i) < uint64(r1.i) {
					regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 1}
				} else {
					regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 0}
				}
			case bitsOpU64Lte:
				r1 := regs[base+int(inst.c)]
				if r1.tag != vmInt {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bits.u64_lte: expected Int, got %s", fromVMVal(r1).TypeName())
				}
				if uint64(r0.i) <= uint64(r1.i) {
					regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 1}
				} else {
					regs[base+int(inst.a)] = vmVal{tag: vmBool, i: 0}
				}
			case bitsOpU64Div:
				r1 := regs[base+int(inst.c)]
				if r1.tag != vmInt {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bits.u64_div: expected Int, got %s", fromVMVal(r1).TypeName())
				}
				if r1.i == 0 {
					return nil, newRuntimeErr(ErrDivZero, token.Pos{}, "bits.u64_div: division by zero")
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(uint64(r0.i) / uint64(r1.i))}
			case bitsOpU64Mod:
				r1 := regs[base+int(inst.c)]
				if r1.tag != vmInt {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bits.u64_mod: expected Int, got %s", fromVMVal(r1).TypeName())
				}
				if r1.i == 0 {
					return nil, newRuntimeErr(ErrModZero, token.Pos{}, "bits.u64_mod: modulo by zero")
				}
				regs[base+int(inst.a)] = vmVal{tag: vmInt, i: int64(uint64(r0.i) % uint64(r1.i))}
			}

		case opTailSelf:
			srcBase := base + int(inst.b)
			n := int(inst.c)
			copy(regs[base:base+n], regs[srcBase:srcBase+n])
			clear(regs[base+n : base+curFn.numRegs])
			rt.vmFrames[len(rt.vmFrames)-1].owner = rt.materialize(curFn, curParent, base)
			rt.Stats.VMCalls++
			if curFn.hot == nil {
				curCode = rt.instructions(curFn)
			}
			pc = 0
			if rt.TraceDefs != nil {
				rt.recordExec(curFn.cd, 0)
			} else if curFn.listLoop != nil {
				n := curFn.listLoop.run(regs[base : base+curFn.numParams])
				rt.Stats.VMCalls += uint64(n)
				rt.Stats.ListBuildSteps += int64(n)
			} else if p := curFn.scan; p != nil {
				n := p.run(regs[base : base+curFn.numParams])
				rt.Stats.VMCalls += uint64(n)
				if p.bytes {
					rt.Stats.ByteScanSteps += uint64(n)
				} else {
					rt.Stats.ListScanSteps += int64(n)
				}
				if p.slot {
					rt.Stats.ThunksForced += int64(n)
				}
			} else if jitSupported && !curFn.jit.rejected && !rt.jit.disabled {
				rt.runJIT(curFn, regs[base:base+curFn.numParams])
			}

		case opTailCallVM, opTryTailInvoke:
			var cd *compiledDef
			var p *NodeInstance
			if inst.op == opTryTailInvoke {
				ref := directCallback(regs[base+int(inst.imm)], int(inst.c))
				if ref == nil {
					continue
				}
				rt.Stats.DirectCallbacks++
				cd, p = ref.Compiled, ref.Parent
				pc += 2
			} else {
				cs := &curFn.callSites[inst.imm]
				cd = cs.subCD
				var err error
				p, err = rt.resolveCallSiteParent(cs, curParent)
				if err != nil {
					return nil, err
				}
			}
			calleeVM := cd.vm
			regs = rt.vmRegs
			n := int(inst.c)
			srcBase := base + int(inst.b)
			if calleeVM == nil {
				argBase := len(rt.argStack)
				for i := 0; i < n; i++ {
					rt.argStack = append(rt.argStack, fromVMVal(regs[srcBase+i]))
				}
				instNode := rt.acquireNode(cd, p, rt.argStack[argBase:], true)
				rt.popArgStack(argBase)
				val, err := rt.evalOutput(instNode)
				if instNode.Escaped {
					markNodeEscapedDeps(instNode)
				} else {
					rt.releaseNode(instNode)
				}
				if err != nil {
					return nil, err
				}
				regs = rt.vmRegs
				topIdx := len(rt.vmFrames) - 1
				fr := rt.vmFrames[topIdx]
				rt.vmFrames[topIdx] = vmFrame{}
				rt.vmFrames = rt.vmFrames[:topIdx]
				res := toVMVal(val)
				rt.publishVM(&fr, res)
				clear(regs[base : base+curFn.numRegs])
				rt.vmRegTop = base
				if topIdx == entryFrameTop {
					rt.vmSlotStack = rt.vmSlotStack[:entrySlotTop]
					return val, nil
				}
				caller := &rt.vmFrames[topIdx-1]
				base = caller.base
				curFn = caller.fn
				curCode = rt.instructions(curFn)
				curParent = caller.parent
				pc = caller.pc
				regs[base+int(fr.dstReg)] = res
				continue
			}
			if calleeVM.numRegs > curFn.numRegs {
				need := base + calleeVM.numRegs
				if need > vmMaxRegisters {
					return nil, depthError(calleeVM.cd.Decl.Name)
				}
				rt.ensureVMRegs(need)
				regs = rt.vmRegs
				rt.vmRegTop = need
			}
			copy(regs[base:base+n], regs[srcBase:srcBase+n])
			clearEnd := curFn.numRegs
			if calleeVM.numRegs > clearEnd {
				clearEnd = calleeVM.numRegs
			}
			clear(regs[base+n : base+clearEnd])
			rt.vmRegTop = base + calleeVM.numRegs
			curFn = calleeVM
			curCode = rt.instructions(calleeVM)
			curParent = p
			topIdx := len(rt.vmFrames) - 1
			rt.vmFrames[topIdx].fn = curFn
			rt.vmFrames[topIdx].parent = curParent
			rt.vmFrames[topIdx].owner = rt.materialize(curFn, curParent, base)
			rt.countVM()
			pc = 0
			if rt.TraceDefs != nil {
				rt.recordExec(curFn.cd, 0)
			}

		case opCallVM, opTryInvoke:
			var calleeCD *compiledDef
			var p *NodeInstance
			if inst.op == opTryInvoke {
				ref := directCallback(regs[base+int(inst.imm)], int(inst.c))
				if ref == nil {
					continue
				}
				rt.Stats.DirectCallbacks++
				calleeCD, p = ref.Compiled, ref.Parent
				pc += 2
			} else {
				cs := &curFn.callSites[inst.imm]
				calleeCD = cs.subCD
				var err error
				p, err = rt.resolveCallSiteParent(cs, curParent)
				if err != nil {
					return nil, err
				}
			}
			calleeVM := calleeCD.vm
			regs = rt.vmRegs
			n := int(inst.c)
			if calleeVM == nil {
				argBase := len(rt.argStack)
				for i := 0; i < n; i++ {
					rt.argStack = append(rt.argStack, fromVMVal(regs[base+int(inst.b)+i]))
				}
				instNode := rt.acquireNode(calleeCD, p, rt.argStack[argBase:], true)
				rt.popArgStack(argBase)
				val, err := rt.evalOutput(instNode)
				if instNode.Escaped {
					markNodeEscapedDeps(instNode)
				} else {
					rt.releaseNode(instNode)
				}
				if err != nil {
					return nil, err
				}
				regs = rt.vmRegs
				regs[base+int(inst.a)] = toVMVal(val)
				continue
			}
			argSlice := regs[base+int(inst.b) : base+int(inst.b)+n]

			if !rt.roomVM(calleeVM) {
				return nil, depthError(calleeCD.Decl.Name)
			}
			// Reserve the zeroed next frame in place. A memo hit never
			// writes it. No reentrant operation is allowed before commit.
			top := len(rt.vmFrames)
			if cap(rt.vmFrames) == top {
				rt.vmFrames = append(rt.vmFrames, vmFrame{})[:top]
			}
			fr := &rt.vmFrames[:top+1][top]
			if n > 0 {
				if key, ok := makeResultKeyVM(calleeCD, p, argSlice); ok {
					if hit := rt.startMemo(fr, key); hit != nil {
						regs[base+int(inst.a)] = toVMVal(hit)
						continue
					}
				}
			}
			if (calleeVM.inline || calleeVM.guard != nil) && rt.TraceDefs == nil {
				var val vmVal
				var ok bool
				if calleeVM.guard != nil {
					val, ok = calleeVM.guard.eval(argSlice[0])
					if ok {
						rt.Stats.InlinedGuards++
					}
				} else {
					val, ok = inlineInt(calleeVM.code[0], argSlice)
				}
				if ok {
					rt.Stats.InlineCalls++
					rt.Stats.VMCalls++
					if fr.memoPending {
						rt.publishVM(fr, val)
						*fr = vmFrame{}
					}
					clear(argSlice)
					regs[base+int(inst.a)] = val
					continue
				}
			}
			// Save caller PC and push callee frame.
			rt.vmFrames[len(rt.vmFrames)-1].pc = pc
			newBase := base + curFn.numRegs
			need := newBase + calleeVM.numRegs
			rt.ensureVMRegs(need)
			regs = rt.vmRegs
			rt.vmRegTop = need

			for i := 0; i < n; i++ {
				regs[newBase+i] = regs[base+int(inst.b)+i]
			}
			// Release dead caller argument temp registers immediately so GC does not retain
			// prior IArrayVal/BytesVal snapshots across a long-running callee loop.
			clear(regs[base+int(inst.b) : base+int(inst.b)+n])
			for i := 0; i < calleeVM.numSlots; i++ {
				regs[newBase+n+i] = vmVal{}
			}
			fr.fn, fr.parent, fr.dstReg, fr.base = calleeVM, p, inst.a, newBase
			if calleeVM.needsOwner {
				fr.owner = rt.materialize(calleeVM, p, newBase)
			}
			rt.vmFrames = rt.vmFrames[:top+1]
			rt.countVM()
			base = newBase
			curFn = calleeVM
			curCode = rt.instructions(calleeVM)
			curParent = p
			pc = 0
			if rt.TraceDefs != nil {
				rt.recordExec(curFn.cd, 0)
			}

		case opRet:
			res := regs[base+int(inst.a)]
			topIdx := len(rt.vmFrames) - 1
			fr := &rt.vmFrames[topIdx]
			dst := fr.dstReg
			if fr.publish != nil || fr.memoPending {
				rt.publishVM(fr, res)
			}
			*fr = vmFrame{}
			rt.vmFrames = rt.vmFrames[:topIdx]

			// Clear popped frame registers so dead frames never retain GC objects.
			clear(regs[base : base+curFn.numRegs])
			rt.vmRegTop = base

			if topIdx == entryFrameTop {
				rt.vmSlotStack = rt.vmSlotStack[:entrySlotTop]
				return fromVMVal(res), nil
			}

			caller := &rt.vmFrames[topIdx-1]
			base = caller.base
			curFn = caller.fn
			curCode = rt.instructions(curFn)
			curParent = caller.parent
			pc = caller.pc
			regs[base+int(dst)] = res
		}
		if request == nil {
			continue
		}

		// An external field or retained output needs its own activation. Preserve
		// the caller PC, and resume it directly on return, even across closures.
		n := request
		callee := n.Compiled.vm
		fr := vmFrame{fn: callee, owner: n, parent: n.Parent, dstReg: inst.a, base: rt.vmRegTop}
		if requestedSlot >= 0 {
			th := &n.Slots[requestedSlot]
			if th.State == stateDone {
				regs[base+int(inst.a)] = toVMVal(th.Val)
				continue
			}
			if callee == nil {
				v, err := rt.forceSlot(LazySlot{Owner: n, SlotIdx: requestedSlot})
				if err != nil {
					return nil, err
				}
				regs = rt.vmRegs
				regs[base+int(inst.a)] = toVMVal(v)
				continue
			}
		} else {
			switch n.defaultState {
			case stateDone:
				regs[base+int(inst.a)] = toVMVal(n.defaultVal)
				continue
			case stateEvaluating:
				return nil, rt.makeCycleError(evalFrame{n, -1})
			}
		}
		if !rt.roomVM(callee) {
			return nil, depthError(n.Name)
		}
		start := 0
		if requestedSlot == vmBind {
			start = callee.defaultsPC
			fr.triggerConstructed = inst.op == opTrigger
			fr.callPos = curFn.positions[pc-1]
		} else if requestedSlot >= 0 {
			start = callee.slotEntry[requestedSlot]
		} else {
			if len(n.ArgList) > 0 {
				if key, ok := makeResultKey(n); ok {
					if hit := rt.startMemo(&fr, key); hit != nil {
						n.defaultState = stateDone
						n.defaultVal = hit
						regs[base+int(inst.a)] = toVMVal(hit)
						continue
					}
				}
			}
			n.defaultState = stateEvaluating
			rt.evalStack = append(rt.evalStack, evalFrame{n, -1})
			fr.publish = n
		}
		rt.vmFrames[len(rt.vmFrames)-1].pc = pc
		base = fr.base
		rt.ensureVMRegs(base + callee.numRegs)
		rt.vmRegTop = base + callee.numRegs
		regs = rt.vmRegs
		for i, v := range n.ArgList {
			if v == nil {
				regs[base+i] = vmVal{}
			} else {
				regs[base+i] = toVMVal(v)
			}
		}
		clear(regs[base+callee.numParams : base+callee.numParams+callee.numSlots])
		rt.vmFrames = append(rt.vmFrames, fr)
		rt.countVM()
		curFn, curParent, curCode, pc = callee, n.Parent, rt.instructions(callee), start
		if requestedSlot == -1 && rt.TraceDefs != nil {
			rt.recordExec(callee.cd, 0)
		}
	}
}

// DisableVM disables the bytecode VM across all compiled definitions so the runtime executes
// purely via the IR/AST evaluators (used for differential equivalence testing).
func (rt *Runtime) DisableVM() {
	rt.entryCode = nil
	var clearVM func(cd *compiledDef)
	clearVM = func(cd *compiledDef) {
		if cd == nil {
			return
		}
		cd.vm = nil
		for _, sub := range cd.NestedDefs {
			clearVM(sub)
		}
	}
	for _, cd := range rt.TopDefs {
		clearVM(cd)
	}
}

// DisableIR disables both the bytecode VM and compiled IR so the runtime executes purely
// via the reference AST tree-walker (used for 3-way VM/IR/AST differential testing).
func (rt *Runtime) DisableIR() {
	rt.entryCode = nil
	rt.fusedEntries = nil
	var clearIR func(cd *compiledDef)
	clearIR = func(cd *compiledDef) {
		if cd == nil {
			return
		}
		cd.vm = nil
		cd.OutputIR = nil
		cd.producer = nil
		cd.FastSlotIR = nil
		cd.RuleExprIRs = nil
		cd.CondExprIRs = nil
		cd.ParamDefaultIRs = nil
		for _, sub := range cd.NestedDefs {
			clearIR(sub)
		}
	}
	for _, cd := range rt.TopDefs {
		clearIR(cd)
	}
}

// Only a singleton parent can be cached by a compiled definition.
// Retaining ordinary parents would keep closures and their graphs alive.
func nestedVMRef(cd *compiledDef, p *NodeInstance) vmVal {
	if p != nil && p.IsGlobal && cd.globalRef != nil && cd.globalRef.Parent == p {
		return vmVal{tag: vmObj, obj: cd.globalRef}
	}
	ref := &DefRefVal{Name: cd.Decl.Name, Compiled: cd, Parent: p}
	if p != nil && p.IsGlobal {
		cd.globalRef = ref
	}
	return vmVal{tag: vmObj, obj: ref}
}
