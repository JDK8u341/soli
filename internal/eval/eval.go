package eval

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
	"github.com/JDK8u341/soli/std"
)

// Stats records runtime graph & memoization telemetry.
type Stats struct {
	DirectCallbacks                                                       uint64
	SmallRecords, TypeTests, FastPrimitives, ByteScanSteps, InlinedGuards uint64
	ScalarSteps, CrossDefFusions, StreamLoops, StreamSteps, ElidedLists   uint64
	ListScanSteps                                                         int64
	Specialized, InlineCalls, FastBranches                                uint64
	ListBuildSteps                                                        int64
	PeakFrames, PeakRegisters, PeakHostDepth                              int
	VMCalls, IRCalls                                                      uint64
	JITCompiles, JITIterations                                            int64
	FusedPipelines                                                        uint64
	// Memo counters include singletons and automatic result reuse.
	MemoHits      int64
	MemoMisses    int64
	AutoHits      int64
	AutoMisses    int64
	AutoEvictions int64
	LocalNewNodes int64
	ThunksForced  int64
	DialogueSteps int64
}

// CycleError is returned when lazy evaluation detects a dependency cycle.
type CycleError struct {
	Chain []string
}

func (e *CycleError) Error() string {
	return fmt.Sprintf("CycleError: cyclic dependency detected: %s", strings.Join(e.Chain, " -> "))
}

type evalFrame struct {
	node    *NodeInstance
	slotIdx int // >=0 for named using slot, -1 for default `:`
}

func (rt *Runtime) popEvalFrame() {
	i := len(rt.evalStack) - 1
	rt.evalStack[i] = evalFrame{}
	rt.evalStack = rt.evalStack[:i]
}

func frameLabel(f evalFrame) string {
	if f.node == nil {
		return "<nil>"
	}
	if f.slotIdx >= 0 && f.node.Compiled != nil && f.slotIdx < len(f.node.Compiled.SlotNames) {
		return fmt.Sprintf("%s.%s", f.node.Display(), f.node.Compiled.SlotNames[f.slotIdx])
	}
	return f.node.Display()
}

type ioBuffers struct {
	stdinSrc  io.Reader
	stdinBuf  *bufio.Reader
	stdoutSrc io.Writer
	stdoutBuf *bufio.Writer
}

// Only global zero-argument nodes are interned. Neither their definitions
// nor their lexical parents can be reclaimed while the runtime is live.
type singletonKey struct {
	def     *compiledDef
	builtin *BuiltinDef
	parent  *NodeInstance
}

// DefExecCounts records how many times a compiled def entered each execution engine.
// Populated only when Runtime.TraceDefs is non-nil (for testing/differential verification).
type DefExecCounts struct {
	VM  int64
	IR  int64
	AST int64
}

// Runtime executes a validated pure Soli AST Program.
type Runtime struct {
	entryCode       map[*ast.EntryDecl]*compiledDef
	hostDepth       int
	jit             jitRuntime
	fusedEntries    map[*ast.EntryDecl]fastExpr
	Program         *ast.Program
	TopDefs         map[string]*compiledDef
	hostCD          *compiledDef // std/host identity (cannot be spoofed by user `def host`)
	resultCD        *compiledDef // std/result identity
	Entries         []*ast.EntryDecl
	Builtins        map[string]*BuiltinDef
	Memo            map[singletonKey]*NodeInstance // global zero-argument singletons only
	results         resultCache
	Stdout          io.Writer
	Stderr          io.Writer
	Stdin           io.Reader
	Args            []string
	EnvLookup       func(string) (string, bool)
	EnvAll          func() []string
	Stats           Stats
	TraceDefs       map[string]*DefExecCounts // keyed by lexical path, e.g. M.Inner.F
	nextID          uint64
	evalStack       []evalFrame
	nodePool        []*NodeInstance
	outputFramePool []*outputFrame
	argStack        []Value
	ioBufs          *ioBuffers
	openFDs         map[int64]*openFile
	nextFD          int64
	strIntern       [1024]string
	vmRegs          []vmVal
	vmRegTop        int
	vmFrames        []vmFrame
	vmSlotStack     []vmSlotRet
	initErr         error
}

// New creates a new Pure Soli Runtime for prog.
func New(prog *ast.Program) *Runtime {
	rt := &Runtime{
		Program:  prog,
		TopDefs:  make(map[string]*compiledDef),
		Builtins: newBuiltins(),
		Memo:     make(map[singletonKey]*NodeInstance),
		Stdout:   os.Stdout,
		Stderr:   os.Stderr,
		Stdin:    os.Stdin,
		argStack: make([]Value, 0, 256),
		ioBufs:   &ioBuffers{},
	}
	if stdDefs, err := std.LoadDefs(); err != nil {
		rt.initErr = err
	} else {
		for _, d := range stdDefs {
			rt.TopDefs[d.Name] = compileDef(d, d.Name)
		}
		rt.hostCD = rt.TopDefs["host"]
		rt.resultCD = rt.TopDefs["result"]
		if listCD := rt.TopDefs["list"]; listCD != nil {
			listCD.BuiltinNested = builtinListPrimitives()
		}
		if strCD := rt.TopDefs["str"]; strCD != nil {
			strCD.BuiltinNested = builtinStrPrimitives()
		}
	}
	for _, decl := range prog.Decls {
		switch d := decl.(type) {
		case *ast.DefDecl:
			rt.TopDefs[d.Name] = compileDef(d, d.Name)
		case *ast.EntryDecl:
			rt.Entries = append(rt.Entries, d)
		}
	}
	rt.compileAllIR()
	return rt
}

func (rt *Runtime) stdout() io.Writer {
	if rt.Stdout == nil {
		return os.Stdout
	}
	return rt.Stdout
}

func (rt *Runtime) stderr() io.Writer {
	if rt.Stderr == nil {
		return os.Stderr
	}
	return rt.Stderr
}

func (rt *Runtime) stdoutWriter() *bufio.Writer {
	dst := rt.stdout()
	if rt.ioBufs.stdoutBuf == nil || rt.ioBufs.stdoutSrc != dst {
		rt.ioBufs.stdoutSrc = dst
		rt.ioBufs.stdoutBuf = bufio.NewWriterSize(dst, 64*1024)
	}
	return rt.ioBufs.stdoutBuf
}

// Flush flushes any buffered stdout bytes.
func (rt *Runtime) Flush() error {
	if rt.ioBufs != nil && rt.ioBufs.stdoutBuf != nil {
		return rt.ioBufs.stdoutBuf.Flush()
	}
	return nil
}

func (rt *Runtime) getStdinReader() *bufio.Reader {
	src := rt.Stdin
	if src == nil {
		src = os.Stdin
	}
	if rt.ioBufs.stdinBuf == nil || rt.ioBufs.stdinSrc != src {
		rt.ioBufs.stdinSrc = src
		rt.ioBufs.stdinBuf = bufio.NewReaderSize(src, 64*1024)
	}
	return rt.ioBufs.stdinBuf
}

func (rt *Runtime) allocID() uint64 {
	rt.nextID++
	return rt.nextID
}

// RunEntry finds and runs the specified entry (or prod/default/first entry if empty),
// executing any returned Dialogue commands on the host trampoline.
func (rt *Runtime) RunEntry(entryName string) (Value, error) {
	if rt.initErr != nil {
		return nil, rt.initErr
	}
	if len(rt.Entries) == 0 {
		return nil, fmt.Errorf("program has no `entry` declaration")
	}

	var target *ast.EntryDecl
	if entryName == "" {
		for _, e := range rt.Entries {
			if e.Name == "prod" || e.Name == "default" {
				target = e
				break
			}
		}
		if target == nil {
			target = rt.Entries[0]
		}
	} else {
		for _, e := range rt.Entries {
			if e.Name == entryName {
				target = e
				break
			}
		}
		if target == nil {
			names := make([]string, len(rt.Entries))
			for i, e := range rt.Entries {
				names[i] = e.Name
			}
			return nil, fmt.Errorf("entry %q not found (available: %s)", entryName, strings.Join(names, ", "))
		}
	}

	defer rt.trimStacks()
	defer rt.closeAllFDs()
	defer rt.releaseJIT()

	var val Value
	var err error
	if entry := rt.entryCode[target]; entry != nil {
		val, err = rt.computeOutput(&NodeInstance{Compiled: entry, Name: entry.Decl.Name})
	} else {
		val, err = rt.evalEntryFused(target)
	}
	if err != nil {
		_ = rt.Flush()
		return nil, fmt.Errorf("%s: entry %q: %w", target.Pos, target.Name, err)
	}
	return rt.runDialogue(val)
}

func (rt *Runtime) resolveNamedNode(name string, args []Value) (*NodeInstance, error) {
	if cd, ok := rt.TopDefs[name]; ok {
		return rt.instantiateUserDef(cd, nil, args)
	}
	if b, ok := rt.Builtins[name]; ok {
		return rt.instantiateBuiltinDef(b, nil, args)
	}
	return nil, fmt.Errorf("unknown def %q", name)
}

func (rt *Runtime) instantiateUserDef(cd *compiledDef, parent *NodeInstance, args []Value) (*NodeInstance, error) {
	d := cd.Decl
	if len(args) != len(d.Params) {
		return nil, newRuntimeErr(ErrArity, token.Pos{}, "def %q expects %d parameter(s), got %d", d.Name, len(d.Params), len(args))
	}

	if len(args) > 0 {
		var err error
		args, err = rt.resolveArgsIfNeeded(args)
		if err != nil {
			return nil, err
		}
	}

	// Only stable zero-argument definitions are interned. Parameterized calls
	// share eligible output values at demand time, never node instances.
	if len(args) != 0 || (parent != nil && !parent.IsGlobal) {
		return rt.acquireNode(cd, parent, args, false), nil
	}
	key := singletonKey{def: cd, parent: parent}
	if cached := rt.Memo[key]; cached != nil {
		rt.Stats.MemoHits++
		return cached, nil
	}
	rt.Stats.MemoMisses++
	node := &NodeInstance{
		ID:       rt.allocID(),
		Name:     d.Name,
		Compiled: cd,
		IsGlobal: true,
		Parent:   parent,
		Slots:    make([]LazyThunk, cd.SlotCount),
	}
	rt.Memo[key] = node
	return node, nil
}

func unwrapDoneOnly(v Value) Value {
	if slot, ok := v.(LazySlot); ok && slot.Owner != nil {
		th := &slot.Owner.Slots[slot.SlotIdx]
		if th.State == stateDone {
			return unwrapDoneOnly(th.Val)
		}
	}
	return v
}

func markEscaped(node *NodeInstance) {
	if node == nil || node.Escaped {
		return
	}
	node.Escaped = true
	markNodeEscapedDeps(node)
}

func markNodeEscapedDeps(node *NodeInstance) {
	for cur := node; cur != nil; {
		for i, a := range cur.ArgList {
			cur.ArgList[i] = unwrapOrMarkEscape(a)
		}
		for i := range cur.Slots {
			if cur.Slots[i].State == stateDone {
				cur.Slots[i].Val = unwrapOrMarkEscape(cur.Slots[i].Val)
			}
		}
		p := cur.Parent
		if p == nil || p.Escaped {
			break
		}
		p.Escaped = true
		cur = p
	}
}

func (rt *Runtime) acquireNode(cd *compiledDef, parent *NodeInstance, args []Value, transient bool) *NodeInstance {
	var node *NodeInstance
	if n := len(rt.nodePool); n > 0 {
		node = rt.nodePool[n-1]
		rt.nodePool[n-1] = nil
		rt.nodePool = rt.nodePool[:n-1]
	} else {
		node = &NodeInstance{}
	}
	node.ID = rt.allocID()
	node.Name = cd.Decl.Name
	node.Compiled = cd
	node.Builtin = nil
	node.IsGlobal = false
	node.Escaped = false
	node.transient = transient
	node.Parent = parent
	if parent != nil && !transient {
		markEscaped(parent)
	}
	if len(args) > 0 {
		if cap(node.ArgList) >= len(args) {
			node.ArgList = node.ArgList[:len(args)]
		} else {
			node.ArgList = make([]Value, len(args))
		}
		if transient {
			for i, a := range args {
				node.ArgList[i] = unwrapDoneOnly(a)
			}
		} else {
			for i, a := range args {
				node.ArgList[i] = unwrapOrMarkEscape(a)
			}
		}
	} else {
		node.ArgList = node.ArgList[:0]
	}
	if cd.SlotCount > 0 {
		if cap(node.Slots) >= cd.SlotCount {
			node.Slots = node.Slots[:cd.SlotCount]
			clear(node.Slots)
		} else {
			node.Slots = make([]LazyThunk, cd.SlotCount)
		}
	} else {
		node.Slots = node.Slots[:0]
	}
	if node.Rules != nil {
		node.Rules = node.Rules[:0]
	}
	if node.Conds != nil {
		node.Conds = node.Conds[:0]
	}
	node.defaultState = stateUnforced
	node.defaultVal = nil
	return node
}

func (rt *Runtime) releaseNode(node *NodeInstance) {
	if node == nil || node.IsGlobal || node.Escaped || len(rt.nodePool) >= 64 {
		return
	}
	clear(node.ArgList)
	node.ArgList = node.ArgList[:0]
	clear(node.Slots)
	node.Slots = node.Slots[:0]
	if len(node.Rules) > 0 {
		clear(node.Rules)
		node.Rules = node.Rules[:0]
	}
	if len(node.Conds) > 0 {
		clear(node.Conds)
		node.Conds = node.Conds[:0]
	}
	node.Parent = nil
	node.Compiled = nil
	node.Builtin = nil
	node.defaultVal = nil
	node.defaultState = stateUnforced
	node.Escaped = false
	node.transient = false
	rt.nodePool = append(rt.nodePool, node)
}

func (rt *Runtime) acquireBuiltinNode(b *BuiltinDef, parent *NodeInstance, args []Value, transient bool) *NodeInstance {
	var node *NodeInstance
	if n := len(rt.nodePool); n > 0 {
		node = rt.nodePool[n-1]
		rt.nodePool[n-1] = nil
		rt.nodePool = rt.nodePool[:n-1]
	} else {
		node = &NodeInstance{}
	}
	node.ID = rt.allocID()
	node.Name = b.Name
	node.Compiled = nil
	node.Builtin = b
	node.IsGlobal = false
	node.Escaped = false
	node.transient = transient
	node.Parent = parent
	if parent != nil && !transient {
		markEscaped(parent)
	}
	if len(args) > 0 {
		if cap(node.ArgList) >= len(args) {
			node.ArgList = node.ArgList[:len(args)]
		} else {
			node.ArgList = make([]Value, len(args))
		}
		if transient {
			for i, a := range args {
				node.ArgList[i] = unwrapDoneOnly(a)
			}
		} else {
			for i, a := range args {
				node.ArgList[i] = unwrapOrMarkEscape(a)
			}
		}
	} else {
		node.ArgList = node.ArgList[:0]
	}
	node.Slots = node.Slots[:0]
	if node.Rules != nil {
		node.Rules = node.Rules[:0]
	}
	if node.Conds != nil {
		node.Conds = node.Conds[:0]
	}
	node.defaultState = stateUnforced
	node.defaultVal = nil
	return node
}

func (rt *Runtime) zeroBuiltinNode(b *BuiltinDef) *NodeInstance {
	if b.SingletonNode != nil {
		return b.SingletonNode
	}
	key := singletonKey{builtin: b}
	node := &NodeInstance{
		ID:       rt.allocID(),
		Name:     b.Name,
		Builtin:  b,
		IsGlobal: true,
	}
	rt.Memo[key] = node
	b.SingletonNode = node
	return node
}

func (rt *Runtime) instantiateBuiltinDef(b *BuiltinDef, parent *NodeInstance, args []Value) (*NodeInstance, error) {
	if b.ParamCount >= 0 && len(args) != b.ParamCount {
		return nil, newRuntimeErr(ErrArity, token.Pos{}, "built-in def %q expects %d parameter(s), got %d", b.Name, b.ParamCount, len(args))
	}
	if parent == nil && len(args) == 0 {
		if b.SingletonNode != nil {
			rt.Stats.MemoHits++
			return b.SingletonNode, nil
		}
		rt.Stats.MemoMisses++
		return rt.zeroBuiltinNode(b), nil
	}
	if len(args) > 0 {
		var err error
		args, err = rt.resolveArgsIfNeeded(args)
		if err != nil {
			return nil, err
		}
	}

	global := len(args) == 0 && parent != nil && parent.IsGlobal
	key := singletonKey{builtin: b, parent: parent}
	if global {
		if cached := rt.Memo[key]; cached != nil {
			rt.Stats.MemoHits++
			return cached, nil
		}
		rt.Stats.MemoMisses++
	}
	node := &NodeInstance{
		ID:       rt.allocID(),
		Name:     b.Name,
		Builtin:  b,
		IsGlobal: global,
		Parent:   parent,
		ArgList:  args,
	}
	for i, a := range node.ArgList {
		node.ArgList[i] = unwrapOrMarkEscape(a)
	}
	if parent != nil {
		markEscaped(parent)
	}
	if node.IsGlobal {
		rt.Memo[key] = node
	}
	return node, nil
}

func hasLazySlot(v Value) bool {
	switch x := v.(type) {
	case LazySlot:
		return true
	case *TupleVal:
		for _, el := range x.Elems {
			if hasLazySlot(el) {
				return true
			}
		}
	case *ListVal:
		if x.packedInts() {
			return false
		}
		found := false
		x.ForEach(func(_ int, el Value) bool {
			if hasLazySlot(el) {
				found = true
				return false
			}
			return true
		})
		return found
	case *NodeInstance:
		for _, el := range x.ArgList {
			if hasLazySlot(el) {
				return true
			}
		}
	}
	return false
}

// resolveValue forces any outer LazySlot chain to a concrete/Node value.
func (rt *Runtime) resolveValue(v Value) (Value, error) {
	for {
		slot, ok := v.(LazySlot)
		if !ok {
			return v, nil
		}
		var err error
		v, err = rt.forceSlot(slot)
		if err != nil {
			return nil, err
		}
	}
}

// deepResolveValue forces outer LazySlots and recursively resolves LazySlots nested inside containers.
func (rt *Runtime) deepResolveValue(v Value) (Value, error) {
	v, err := rt.resolveValue(v)
	if err != nil {
		return nil, err
	}
	if !hasLazySlot(v) {
		return v, nil
	}
	switch x := v.(type) {
	case *TupleVal:
		elems := make([]Value, len(x.Elems))
		for i, el := range x.Elems {
			r, err := rt.deepResolveValue(el)
			if err != nil {
				return nil, err
			}
			elems[i] = r
		}
		return &TupleVal{Elems: elems}, nil
	case *ListVal:
		elems := make([]Value, x.Len())
		var resErr error
		x.ForEach(func(i int, el Value) bool {
			r, err := rt.deepResolveValue(el)
			if err != nil {
				resErr = err
				return false
			}
			elems[i] = r
			return true
		})
		if resErr != nil {
			return nil, resErr
		}
		return newOwnedList(elems), nil
	case *NodeInstance:
		resolvedArgs := make([]Value, len(x.ArgList))
		for i, el := range x.ArgList {
			r, err := rt.deepResolveValue(el)
			if err != nil {
				return nil, err
			}
			resolvedArgs[i] = r
		}
		clone := *x
		clone.ArgList = resolvedArgs
		return &clone, nil
	}
	return v, nil
}

// forceSlot evaluates a named using target slot (Call-by-Need with 3-state cycle detection
// and an exclusive Hit Checker ensuring at most one guarded branch hits any target).
func (rt *Runtime) forceSlot(slot LazySlot) (Value, error) {
	owner := slot.Owner
	if owner == nil || slot.SlotIdx < 0 || slot.SlotIdx >= len(owner.Slots) {
		return nil, fmt.Errorf("using slot referenced before node construction completed")
	}
	th := &owner.Slots[slot.SlotIdx]
	switch th.State {
	case stateDone:
		return th.Val, nil
	case stateEvaluating:
		return nil, rt.makeCycleError(evalFrame{node: owner, slotIdx: slot.SlotIdx})
	}

	th.State = stateEvaluating
	frame := evalFrame{node: owner, slotIdx: slot.SlotIdx}
	rt.evalStack = append(rt.evalStack, frame)
	defer rt.popEvalFrame()

	if owner.Compiled.FastSlotIR != nil {
		if fastIR := owner.Compiled.FastSlotIR[slot.SlotIdx]; fastIR != nil {
			rt.Stats.ThunksForced++
			val, err := rt.evalIR(fastIR, owner, nil)
			if err == nil {
				if _, isSlot := val.(LazySlot); isSlot {
					val, err = rt.resolveValue(val)
				}
			}
			if err != nil {
				th.State = stateUnforced
				return nil, err
			}
			th.Val = val
			th.State = stateDone
			return val, nil
		}
	}

	// Hit Checker: evaluate ALL candidate guards for this slot to ensure exclusive matching
	// and order-independent conflict reporting:
	//   - >= 2 matching branches => ambiguous target conflict (takes priority over other guard errors)
	//   - else any guard error   => propagate first guard error
	//   - else 0 matches         => uncreated target error
	//   - else 1 match           => evaluate its source expression
	candidates := owner.Compiled.SlotRules[slot.SlotIdx]
	var matchedCand *slotCandidate
	var firstMatchPos token.Pos
	var secondMatchPos token.Pos
	var firstGuardErr error
	hitCount := 0
	for i := range candidates {
		cand := &candidates[i]
		matched := true
		for _, cc := range cand.condChecks {
			cv, err := rt.forceRuleCond(owner, cc.condID, cc.condExpr)
			if err != nil {
				if firstGuardErr == nil {
					firstGuardErr = err
				}
				matched = false
				break
			}
			if IsTruthy(cv) != cc.wantTrue {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		hitCount++
		if hitCount == 1 {
			matchedCand = cand
			firstMatchPos = cand.rule.Pos
		} else if hitCount == 2 {
			secondMatchPos = cand.rule.Pos
		}
	}

	if hitCount >= 2 {
		th.State = stateUnforced
		slotName := owner.Compiled.SlotNames[slot.SlotIdx]
		return nil, newRuntimeErr(ErrGuardConflict, secondMatchPos, "using target %q in %s matched multiple branches (%s and %s)",
			slotName, owner.Display(), firstMatchPos, secondMatchPos)
	}
	if firstGuardErr != nil {
		th.State = stateUnforced
		return nil, firstGuardErr
	}
	if matchedCand == nil {
		th.State = stateUnforced
		slotName := owner.Compiled.SlotNames[slot.SlotIdx]
		return nil, newRuntimeErr(ErrGuardUncreated, owner.Compiled.Decl.Pos, "using target %q in %s was not created (guard condition not met)", slotName, owner.Display())
	}

	rt.Stats.ThunksForced++
	var val Value
	var err error
	if matchedCand.rule.Target != nil && matchedCand.rule.Target.Cond == nil && (matchedCand.rule.Target.Pattern == nil || !matchedCand.rule.Target.Pattern.IsTuple) {
		val, err = rt.evalUsingRuleIdx(matchedCand.ruleIdx, matchedCand.rule, owner)
	} else {
		val, err = rt.forceRuleExpr(owner, matchedCand.ruleIdx, matchedCand.rule)
	}
	if err != nil {
		th.State = stateUnforced
		return nil, err
	}

	if matchedCand.tupleIdx >= 0 {
		forced, err := rt.resolveValue(val)
		if err != nil {
			th.State = stateUnforced
			return nil, err
		}
		tv, ok := forced.(*TupleVal)
		if !ok {
			th.State = stateUnforced
			return nil, fmt.Errorf("%s: tuple destructuring expected Tuple, got %s", matchedCand.rule.Pos, forced.TypeName())
		}
		if len(tv.Elems) != matchedCand.tupleArity {
			th.State = stateUnforced
			return nil, fmt.Errorf("%s: tuple destructuring expected %d elements, got %d", matchedCand.rule.Pos, matchedCand.tupleArity, len(tv.Elems))
		}
		val = tv.Elems[matchedCand.tupleIdx]
	}

	// Resolve alias chains (e.g. `using b -> a; using a -> b`) while `th.State == stateEvaluating`
	// so cyclic aliases immediately raise CycleError while unused cycles remain lazy.
	if _, isSlot := val.(LazySlot); isSlot {
		val, err = rt.resolveValue(val)
		if err != nil {
			th.State = stateUnforced
			return nil, err
		}
	}

	th.Val = val
	th.State = stateDone
	return val, nil
}

func (rt *Runtime) forceRuleCond(owner *NodeInstance, condID int, condExpr ast.Expr) (Value, error) {
	if cap(owner.Conds) < owner.Compiled.CondCount {
		owner.Conds = make([]LazyThunk, owner.Compiled.CondCount)
	} else if len(owner.Conds) < owner.Compiled.CondCount {
		owner.Conds = owner.Conds[:owner.Compiled.CondCount]
		clear(owner.Conds)
	}
	th := &owner.Conds[condID]
	switch th.State {
	case stateDone:
		return th.Val, nil
	case stateEvaluating:
		return nil, fmt.Errorf("%s: cyclic condition detected in using guard of %s", condExpr.Position(), owner.Display())
	}
	th.State = stateEvaluating
	var (
		v   Value
		err error
	)
	if owner.Compiled != nil && owner.Compiled.CondExprIRs != nil {
		if condIR := owner.Compiled.CondExprIRs[condID]; condIR != nil {
			v, err = rt.evalIR(condIR, owner, nil)
		} else {
			v, err = rt.evalExpr(condExpr, owner, nil)
		}
	} else {
		v, err = rt.evalExpr(condExpr, owner, nil)
	}
	if err == nil {
		v, err = rt.resolveValue(v)
	}
	if err != nil {
		th.State = stateUnforced
		return nil, err
	}
	th.Val = v
	th.State = stateDone
	return v, nil
}

func (rt *Runtime) forceRuleExpr(owner *NodeInstance, ruleIdx int, u *ast.UsingItem) (Value, error) {
	if cap(owner.Rules) < owner.Compiled.RuleCount {
		owner.Rules = make([]LazyThunk, owner.Compiled.RuleCount)
	} else if len(owner.Rules) < owner.Compiled.RuleCount {
		owner.Rules = owner.Rules[:owner.Compiled.RuleCount]
		clear(owner.Rules)
	}
	th := &owner.Rules[ruleIdx]
	switch th.State {
	case stateDone:
		return th.Val, nil
	case stateEvaluating:
		return nil, rt.makeCycleError(evalFrame{node: owner, slotIdx: -1})
	}
	th.State = stateEvaluating
	val, err := rt.evalUsingRuleIdx(ruleIdx, u, owner)
	if err != nil {
		th.State = stateUnforced
		return nil, err
	}
	th.Val = val
	th.State = stateDone
	return val, nil
}

func (rt *Runtime) evalDirectSelfCallAST(call *ast.CallExpr, owner *NodeInstance) (Value, error) {
	id := call.Callee.(*ast.Ident)
	calleeVal, err := rt.lookupIdentWithSkip(id.Name, owner, nil, true, id.Pos)
	if err != nil {
		return nil, err
	}
	if _, isSlot := calleeVal.(LazySlot); isSlot {
		calleeVal, err = rt.resolveValue(calleeVal)
		if err != nil {
			return nil, err
		}
	}
	args, err := rt.evalExprList(call.Args, owner, nil)
	if err != nil {
		return nil, err
	}
	named, err := rt.evalNamedArgs(call.NamedArgs, owner, nil)
	if err != nil {
		return nil, err
	}
	return rt.evalCallValue(calleeVal, args, named, call.Pos)
}

func (rt *Runtime) evalUsingRuleIdx(ruleIdx int, u *ast.UsingItem, owner *NodeInstance) (Value, error) {
	if owner.Compiled != nil && ruleIdx >= 0 && ruleIdx < len(owner.Compiled.RuleExprIRs) && owner.Compiled.RuleExprIRs[ruleIdx] != nil {
		return rt.evalIR(owner.Compiled.RuleExprIRs[ruleIdx], owner, nil)
	}
	switch ex := u.Expr.(type) {
	case *ast.Ident:
		if isSelfBinding(u, ex.Name) {
			return rt.lookupIdentWithSkip(ex.Name, owner, nil, true, ex.Pos)
		}
	case *ast.CallExpr:
		if id, ok := ex.Callee.(*ast.Ident); ok && isSelfBinding(u, id.Name) {
			return rt.evalDirectSelfCallAST(ex, owner)
		}
	case *ast.TriggerExpr:
		switch inner := ex.Target.(type) {
		case *ast.Ident:
			if isSelfBinding(u, inner.Name) {
				v, err := rt.lookupIdentWithSkip(inner.Name, owner, nil, true, inner.Pos)
				if err != nil {
					return nil, err
				}
				return rt.triggerValue(v)
			}
		case *ast.CallExpr:
			if id, ok := inner.Callee.(*ast.Ident); ok && isSelfBinding(u, id.Name) {
				v, err := rt.evalDirectSelfCallAST(inner, owner)
				if err != nil {
					return nil, err
				}
				return rt.triggerValue(v)
			}
		}
	}
	return rt.evalExpr(u.Expr, owner, nil)
}

func (rt *Runtime) evalUsingItem(u *ast.UsingItem, owner *NodeInstance) (Value, error) {
	return rt.evalUsingRuleIdx(-1, u, owner)
}

func hasLexicalBinding(owner *NodeInstance, name string, skipOwnerSlot bool) bool {
	for cur := owner; cur != nil; cur = cur.Parent {
		if cur.Compiled != nil {
			if _, ok := cur.Compiled.paramIndex(name); ok {
				return true
			}
			if !(skipOwnerSlot && cur == owner) {
				if _, ok := cur.Compiled.lookupSlot(name); ok {
					return true
				}
			}
			if _, ok := cur.Compiled.NestedDefs[name]; ok {
				return true
			}
		}
		if cur == owner && name == "self" {
			return true
		}
	}
	return false
}

func lookupLexicalNestedDef(owner *NodeInstance, name string, skipOwnerSlot bool) (*compiledDef, *NodeInstance) {
	for cur := owner; cur != nil; cur = cur.Parent {
		if cur.Compiled == nil {
			continue
		}
		if _, ok := cur.Compiled.paramIndex(name); ok {
			return nil, nil
		}
		if !(skipOwnerSlot && cur == owner) {
			if _, ok := cur.Compiled.lookupSlot(name); ok {
				return nil, nil
			}
		}
		if nested, ok := cur.Compiled.NestedDefs[name]; ok {
			return nested, cur
		}
	}
	return nil, nil
}

func isSelfBinding(u *ast.UsingItem, name string) bool {
	for _, n := range u.TargetNames() {
		if n == name {
			return true
		}
	}
	return false
}

func isKnownDef(rt *Runtime, name string) bool {
	if _, ok := rt.TopDefs[name]; ok {
		return true
	}
	if _, ok := rt.Builtins[name]; ok {
		return true
	}
	return false
}

func (rt *Runtime) makeCycleError(target evalFrame) *CycleError {
	idx := -1
	for i, s := range rt.evalStack {
		if s == target {
			idx = i
			break
		}
	}
	var frames []evalFrame
	if idx >= 0 {
		frames = append(frames, rt.evalStack[idx:]...)
	} else {
		frames = append(frames, rt.evalStack...)
	}
	chain := make([]string, len(frames)+1)
	for i, f := range frames {
		chain[i] = frameLabel(f)
	}
	chain[len(frames)] = frameLabel(target)
	return &CycleError{Chain: chain}
}

// triggerValue applies 0-arg `:` (__getvalue__) strictly to a DefRefVal or NodeInstance
// (resolving any LazySlot first; primitive values are always rejected).
func (rt *Runtime) triggerValue(v Value) (Value, error) {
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
		node, err := rt.instantiateZeroArgRef(ref, token.Pos{})
		if err != nil {
			return nil, err
		}
		return rt.triggerNode(node)
	}

	if node, ok := v.(*NodeInstance); ok {
		return rt.triggerNode(node)
	}

	return nil, newRuntimeErr(ErrBadTrigger, token.Pos{}, "cannot apply `:` (__getvalue__) to %s", v.TypeName())
}

func (rt *Runtime) instantiateZeroArgRef(ref *DefRefVal, pos token.Pos) (*NodeInstance, error) {
	if ref.Compiled != nil {
		if ref.Compiled.HasDefaults {
			return rt.instantiateDefWithNamed(ref.Compiled, ref.Parent, nil, nil, pos)
		}
		return rt.instantiateUserDef(ref.Compiled, ref.Parent, nil)
	}
	if ref.Builtin != nil {
		return rt.instantiateBuiltinDef(ref.Builtin, ref.Parent, nil)
	}
	return nil, fmt.Errorf("invalid def reference %q", ref.Name)
}

// callCallback invokes a def blueprint (or 0-arg NodeInstance) with positional args and triggers 0-arg `:`.
func (rt *Runtime) callCallback(cb Value, args []Value, pos token.Pos) (Value, error) {
	if _, ok := cb.(LazySlot); ok {
		var err error
		cb, err = rt.resolveValue(cb)
		if err != nil {
			return nil, err
		}
	}
	if len(args) == 0 {
		return rt.triggerValue(cb)
	}
	// Fast pooled path for user & builtin DefRefVal callbacks (HOFs & Dialogue continuations)
	if ref, ok := cb.(*DefRefVal); ok {
		if ref.Compiled != nil && !ref.Compiled.HasDefaults && !ref.Compiled.UsesSelf && ref.Compiled.Output != nil && len(args) == len(ref.Compiled.Decl.Params) {
			resolved, err := rt.resolveArgsIfNeeded(args)
			if err != nil {
				return nil, err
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
	return rt.triggerValue(instVal)
}

func (rt *Runtime) instantiateRef(ref *DefRefVal, args []Value) (*NodeInstance, error) {
	if ref.Compiled != nil {
		return rt.instantiateUserDef(ref.Compiled, ref.Parent, args)
	}
	if ref.Builtin != nil {
		return rt.instantiateBuiltinDef(ref.Builtin, ref.Parent, args)
	}
	return nil, fmt.Errorf("invalid def reference %q", ref.Name)
}

func (rt *Runtime) triggerNode(node *NodeInstance) (Value, error) {
	if node.Builtin != nil {
		if node.Builtin.OnTrigger == nil {
			return nil, newRuntimeErr(ErrBadTrigger, token.Pos{}, "built-in def %q has no default `:` behavior", node.Name)
		}
	} else if node.Compiled.Output == nil {
		return nil, newRuntimeErr(ErrBadTrigger, token.Pos{}, "def %q has no default `:`", node.Name)
	}

	// 0-arg `:` (__getvalue__) memoizes directly on the node with 3-state cycle detection
	// for both user-defined and built-in NodeInstances.
	switch node.defaultState {
	case stateDone:
		return node.defaultVal, nil
	case stateEvaluating:
		return nil, rt.makeCycleError(evalFrame{node: node, slotIdx: -1})
	}
	node.defaultState = stateEvaluating
	rt.evalStack = append(rt.evalStack, evalFrame{node: node, slotIdx: -1})
	defer rt.popEvalFrame()

	var (
		val Value
		err error
	)
	if node.Builtin != nil {
		val, err = node.Builtin.OnTrigger(rt, node)
	} else {
		val, err = rt.evalOutput(node)
	}
	if err != nil {
		node.defaultState = stateUnforced
		return nil, err
	}
	node.defaultVal = val
	node.defaultState = stateDone
	return val, nil
}

func (rt *Runtime) resolveArgsIfNeeded(args []Value) ([]Value, error) {
	hasSlot := false
	for _, a := range args {
		if _, ok := a.(LazySlot); ok {
			hasSlot = true
			break
		}
	}
	if !hasSlot {
		return args, nil
	}
	out := make([]Value, len(args))
	for i, a := range args {
		v, err := rt.resolveValue(a)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// resolveArgsInPlace resolves any LazySlot elements directly in an owned scratch slice.
func (rt *Runtime) resolveArgsInPlace(args []Value) error {
	for i, a := range args {
		if _, ok := a.(LazySlot); ok {
			v, err := rt.resolveValue(a)
			if err != nil {
				return err
			}
			args[i] = v
		}
	}
	return nil
}

type tailCallSignal struct{ node *NodeInstance }

func (*tailCallSignal) Error() string { return "internal: tail call" }

// Execution state for a chain of parameterless output blocks.
type outputFrame struct {
	tailNode       *NodeInstance
	transientNodes [4]*NodeInstance
	transientCount int
}

func (rt *Runtime) acquireOutputFrame() *outputFrame {
	if n := len(rt.outputFramePool); n > 0 {
		s := rt.outputFramePool[n-1]
		rt.outputFramePool[n-1] = nil
		rt.outputFramePool = rt.outputFramePool[:n-1]
		return s
	}
	return &outputFrame{}
}

func (rt *Runtime) releaseOutputFrame(s *outputFrame) {
	if s == nil || len(rt.outputFramePool) >= 64 {
		return
	}
	s.tailNode = nil
	if s.transientCount > 0 {
		clear(s.transientNodes[:s.transientCount])
		s.transientCount = 0
	}
	rt.outputFramePool = append(rt.outputFramePool, s)
}

func (rt *Runtime) recordExec(cd *compiledDef, engine int) {
	if rt.TraceDefs == nil {
		return
	}
	name := cd.qualifiedName
	c := rt.TraceDefs[name]
	if c == nil {
		c = &DefExecCounts{}
		rt.TraceDefs[name] = c
	}
	switch engine {
	case 0:
		c.VM++
	case 1:
		c.IR++
	case 2:
		c.AST++
	}
}

func (rt *Runtime) computeOutput(node *NodeInstance) (Value, error) {
	if rt.hostDepth >= maxHostDepth {
		return nil, depthError(node.Name)
	}
	rt.hostDepth++
	defer func() { rt.hostDepth-- }()
	rt.Stats.PeakHostDepth = max(rt.Stats.PeakHostDepth, rt.hostDepth)
	if node.Compiled != nil && node.Compiled.vm != nil && node.Compiled.OutputIR != nil {
		return rt.runVM(node.Compiled.vm, node)
	}
	if p := node.Compiled.producer; p != nil {
		if result := p.run(rt, node.ArgList, nil); result != nil {
			return result, nil
		}
	}
	scope := rt.acquireOutputFrame()
	for {
		var val Value
		var err error
		if ir := node.Compiled.OutputIR; ir != nil {
			rt.Stats.IRCalls++
			if rt.TraceDefs != nil {
				rt.recordExec(node.Compiled, 1)
			}
			val, err = rt.evalIRTail(ir, node, scope)
		} else {
			if rt.TraceDefs != nil {
				rt.recordExec(node.Compiled, 2)
			}
			val, err = rt.evalExprTail(node.Compiled.Output, node, scope, true)
		}
		if err != nil {
			if tc, ok := err.(*tailCallSignal); ok {
				node = tc.node
				continue
			}
			for i := scope.transientCount - 1; i >= 0; i-- {
				tn := scope.transientNodes[i]
				if !tn.Escaped {
					rt.releaseNode(tn)
				}
			}
			rt.releaseOutputFrame(scope)
			return nil, err
		}
		if scope.tailNode != nil {
			node = scope.tailNode
			scope.tailNode = nil
			continue
		}
		// Trailing def expression behaves as an anonymous lazy `using` slot:
		// resolve any outer LazySlot alias to its value, without ever auto-triggering a returned Node.
		if _, isSlot := val.(LazySlot); isSlot {
			val, err = rt.resolveValue(val)
			if err != nil {
				for i := scope.transientCount - 1; i >= 0; i-- {
					tn := scope.transientNodes[i]
					if !tn.Escaped {
						rt.releaseNode(tn)
					}
				}
				rt.releaseOutputFrame(scope)
				return nil, err
			}
		}
		if scope.transientCount > 0 {
			val = unwrapOrMarkEscape(val)
			for i := scope.transientCount - 1; i >= 0; i-- {
				tn := scope.transientNodes[i]
				if tn.Escaped {
					markNodeEscapedDeps(tn)
				} else {
					rt.releaseNode(tn)
				}
			}
		}
		rt.releaseOutputFrame(scope)
		return val, nil
	}
}

func (rt *Runtime) evalTernaryExprTail(e *ast.TernaryExpr, node *NodeInstance, frame *outputFrame, tail bool) (Value, error) {
	cond, err := rt.evalExpr(e.Cond, node, frame)
	if err != nil {
		return nil, err
	}
	cond, err = rt.resolveValue(cond)
	if err != nil {
		return nil, err
	}
	if IsTruthy(cond) {
		return rt.evalExprTail(e.Then, node, frame, tail)
	}
	return rt.evalExprTail(e.Else, node, frame, tail)
}

func (rt *Runtime) evalExprTail(expr ast.Expr, node *NodeInstance, frame *outputFrame, tail bool) (Value, error) {
	if !tail {
		return rt.evalExpr(expr, node, frame)
	}
	switch e := expr.(type) {
	case *ast.TernaryExpr:
		return rt.evalTernaryExprTail(e, node, frame, true)
	case *ast.TriggerExpr:
		targetVal, err := rt.evalExpr(e.Target, node, frame)
		if err != nil {
			return nil, err
		}
		return rt.triggerValueTail(targetVal)
	case *ast.PipeExpr:
		return rt.evalPipeExpr(e, node, frame, true)
	default:
		return rt.evalExpr(expr, node, frame)
	}
}

func (rt *Runtime) evalPipeExpr(e *ast.PipeExpr, node *NodeInstance, frame *outputFrame, tail bool) (Value, error) {
	leftVal, err := rt.evalExpr(e.Left, node, frame)
	if err != nil {
		return nil, err
	}
	if _, isSlot := leftVal.(LazySlot); isSlot {
		leftVal, err = rt.resolveValue(leftVal)
		if err != nil {
			return nil, err
		}
	}
	switch r := e.Right.(type) {
	case *ast.CallExpr:
		calleeVal, err := rt.evalExpr(r.Callee, node, frame)
		if err != nil {
			return nil, err
		}
		if _, isSlot := calleeVal.(LazySlot); isSlot {
			calleeVal, err = rt.resolveValue(calleeVal)
			if err != nil {
				return nil, err
			}
		}
		restArgs, err := rt.evalExprList(r.Args, node, frame)
		if err != nil {
			return nil, err
		}
		named, err := rt.evalNamedArgs(r.NamedArgs, node, frame)
		if err != nil {
			return nil, err
		}
		allArgs := make([]Value, 1+len(restArgs))
		allArgs[0] = leftVal
		copy(allArgs[1:], restArgs)
		inst, err := rt.evalCallValue(calleeVal, allArgs, named, e.Pos)
		if err != nil {
			return nil, err
		}
		if tail {
			return rt.triggerValueTail(inst)
		}
		return rt.triggerValue(inst)

	default:
		rightVal, err := rt.evalExpr(e.Right, node, frame)
		if err != nil {
			return nil, err
		}
		if _, isSlot := rightVal.(LazySlot); isSlot {
			rightVal, err = rt.resolveValue(rightVal)
			if err != nil {
				return nil, err
			}
		}
		if tail {
			instVal, err := rt.evalCallValue(rightVal, []Value{leftVal}, nil, e.Pos)
			if err != nil {
				return nil, err
			}
			return rt.triggerValueTail(instVal)
		}
		return rt.callCallback(rightVal, []Value{leftVal}, e.Pos)
	}
}

func (rt *Runtime) triggerValueTail(v Value) (Value, error) {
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
		node, err := rt.instantiateZeroArgRef(ref, token.Pos{})
		if err != nil {
			return nil, err
		}
		v = node
	}
	if inst, ok := v.(*NodeInstance); ok && inst.Builtin == nil && inst.Compiled != nil && inst.Compiled.Output != nil {
		if inst.transient && !inst.Compiled.UsesSelf {
			return nil, &tailCallSignal{node: inst}
		}
		return rt.triggerNode(inst)
	}
	return rt.triggerValue(v)
}

func (rt *Runtime) evalExprList(exprs []ast.Expr, node *NodeInstance, frame *outputFrame) ([]Value, error) {
	if len(exprs) == 0 {
		return nil, nil
	}
	out := make([]Value, len(exprs))
	for i, ex := range exprs {
		v, err := rt.evalExpr(ex, node, frame)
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

func (rt *Runtime) evalExpr(expr ast.Expr, node *NodeInstance, frame *outputFrame) (Value, error) {
	switch e := expr.(type) {
	case *ast.IntLit:
		return IntVal{V: e.Value}, nil
	case *ast.FloatLit:
		return FloatVal{V: e.Value}, nil
	case *ast.BoolLit:
		return BoolVal{V: e.Value}, nil
	case *ast.StrLit:
		return StrVal{V: e.Value}, nil
	case *ast.NilLit:
		return NilVal{}, nil

	case *ast.InterpStr:
		var sb strings.Builder
		for _, part := range e.Parts {
			if part.Expr == nil {
				sb.WriteString(part.Text)
			} else {
				v, err := rt.evalExpr(part.Expr, node, frame)
				if err != nil {
					return nil, err
				}
				v, err = rt.deepResolveValue(v)
				if err != nil {
					return nil, err
				}
				sb.WriteString(v.Display())
			}
		}
		return StrVal{V: sb.String()}, nil

	case *ast.Ident:
		return rt.lookupIdent(e.Name, node, frame, e.Pos)

	case *ast.ListLit:
		elems, err := rt.evalExprList(e.Elems, node, frame)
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
		return newOwnedList(elems), nil

	case *ast.TupleLit:
		elems, err := rt.evalExprList(e.Elems, node, frame)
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

	case *ast.FieldExpr:
		obj, err := rt.evalExpr(e.Object, node, frame)
		if err != nil {
			return nil, err
		}
		return rt.evalFieldAccess(obj, e.Field, e.Pos)

	case *ast.UnaryExpr:
		rv, err := rt.evalExpr(e.Right, node, frame)
		if err != nil {
			return nil, err
		}
		rv, err = rt.resolveValue(rv)
		if err != nil {
			return nil, err
		}
		switch e.Op {
		case token.MINUS:
			switch n := rv.(type) {
			case IntVal:
				return IntVal{V: -n.V}, nil
			case FloatVal:
				return FloatVal{V: -n.V}, nil
			default:
				return nil, newRuntimeErr(ErrType, e.Pos, "unary `-` expects number, got %s", rv.TypeName())
			}
		case token.BANG:
			return BoolVal{V: !IsTruthy(rv)}, nil
		case token.TILDE:
			if n, ok := rv.(IntVal); ok {
				return IntVal{V: ^n.V}, nil
			}
			return nil, newRuntimeErr(ErrType, e.Pos, "unary `~` expects Int, got %s", rv.TypeName())
		default:
			return nil, newRuntimeErr(ErrType, e.Pos, "unknown unary op %s", e.Op)
		}

	case *ast.BinaryExpr:
		return rt.evalBinary(e, node, frame)

	case *ast.PipeExpr:
		return rt.evalPipeExpr(e, node, frame, false)

	case *ast.TernaryExpr:
		return rt.evalTernaryExprTail(e, node, frame, false)

	case *ast.CallExpr:
		calleeVal, err := rt.evalExpr(e.Callee, node, frame)
		if err != nil {
			return nil, err
		}
		if _, isSlot := calleeVal.(LazySlot); isSlot {
			calleeVal, err = rt.resolveValue(calleeVal)
			if err != nil {
				return nil, err
			}
		}
		args, err := rt.evalExprList(e.Args, node, frame)
		if err != nil {
			return nil, err
		}
		named, err := rt.evalNamedArgs(e.NamedArgs, node, frame)
		if err != nil {
			return nil, err
		}
		return rt.evalCallValue(calleeVal, args, named, e.Pos)

	case *ast.TriggerExpr:
		targetVal, err := rt.evalExpr(e.Target, node, frame)
		if err != nil {
			return nil, err
		}
		return rt.triggerValue(targetVal)

	default:
		return nil, fmt.Errorf("%s: unsupported expression %T", expr.Position(), expr)
	}
}

type namedArgVal struct {
	Name string
	Val  Value
	Pos  token.Pos
}

func isZeroArgDataDef(cd *compiledDef) bool {
	return cd != nil && cd.IsDataDef && len(cd.Params) == 0 && len(cd.Decl.Usings) == 0 && len(cd.BuiltinNested) == 0
}

func (rt *Runtime) evalNamedArgs(named []ast.NamedArg, node *NodeInstance, frame *outputFrame) ([]namedArgVal, error) {
	if len(named) == 0 {
		return nil, nil
	}
	out := make([]namedArgVal, len(named))
	for i, na := range named {
		v, err := rt.evalExpr(na.Value, node, frame)
		if err != nil {
			return nil, err
		}
		if _, isSlot := v.(LazySlot); isSlot {
			v, err = rt.resolveValue(v)
			if err != nil {
				return nil, err
			}
		}
		out[i] = namedArgVal{Name: na.Name, Val: v, Pos: na.Pos}
	}
	return out, nil
}

func bindExplicit(cd *compiledDef, posArgs []Value, namedArgs []namedArgVal, pos token.Pos) ([]Value, error) {
	n := len(cd.Params)
	if len(namedArgs) == 0 && len(posArgs) == n {
		return posArgs, nil
	}
	if len(posArgs) > n {
		return nil, fmt.Errorf("%s: def %q expects at most %d parameter(s), got %d", pos, cd.Decl.Name, n, len(posArgs))
	}
	args := make([]Value, n)
	copy(args, posArgs)
	for _, na := range namedArgs {
		pi, ok := cd.paramIndex(na.Name)
		if !ok {
			return nil, fmt.Errorf("%s: def %q has no parameter %q", na.Pos, cd.Decl.Name, na.Name)
		}
		if args[pi] != nil {
			return nil, fmt.Errorf("%s: parameter %q of def %q specified more than once", na.Pos, na.Name, cd.Decl.Name)
		}
		args[pi] = na.Val
	}
	return args, nil
}

func (rt *Runtime) resolveDefArgs(cd *compiledDef, parent *NodeInstance, posArgs []Value, namedArgs []namedArgVal, pos token.Pos) ([]Value, error) {
	args, err := bindExplicit(cd, posArgs, namedArgs, pos)
	if err != nil {
		return nil, err
	}
	n := len(args)
	var tmpNode *NodeInstance
	for i := 0; i < n; i++ {
		if args[i] != nil {
			continue
		}
		if !cd.HasDefaults || i >= len(cd.ParamDefaults) || cd.ParamDefaults[i] == nil {
			return nil, fmt.Errorf("%s: def %q missing required parameter %q", pos, cd.Decl.Name, cd.Params[i])
		}
		if tmpNode == nil {
			tmpNode = &NodeInstance{
				Name:     cd.Decl.Name,
				Compiled: cd,
				Parent:   parent,
				ArgList:  args,
			}
		}
		var dv Value
		var err error
		if i < len(cd.ParamDefaultIRs) && cd.ParamDefaultIRs[i] != nil {
			dv, err = rt.evalIR(cd.ParamDefaultIRs[i], tmpNode, nil)
		} else {
			dv, err = rt.evalExpr(cd.ParamDefaults[i], tmpNode, nil)
		}
		if err != nil {
			return nil, err
		}
		if _, isSlot := dv.(LazySlot); isSlot {
			dv, err = rt.resolveValue(dv)
			if err != nil {
				return nil, err
			}
		}
		args[i] = dv

	}
	return args, nil
}

func (rt *Runtime) instantiateDefWithNamed(cd *compiledDef, parent *NodeInstance, posArgs []Value, namedArgs []namedArgVal, pos token.Pos) (*NodeInstance, error) {
	args, err := rt.resolveDefArgs(cd, parent, posArgs, namedArgs, pos)
	if err != nil {
		return nil, err
	}
	return rt.instantiateUserDef(cd, parent, args)
}

func (rt *Runtime) updateNodeInstance(inst *NodeInstance, namedArgs []namedArgVal, pos token.Pos) (*NodeInstance, error) {
	if inst.Compiled == nil {
		return nil, fmt.Errorf("%s: cannot copy-update built-in Node %q", pos, inst.Name)
	}
	cd := inst.Compiled
	nextArgs := dupValueSlice(inst.ArgList)
	for _, na := range namedArgs {
		pi, ok := cd.paramIndex(na.Name)
		if !ok {
			return nil, fmt.Errorf("%s: def %q has no parameter %q", na.Pos, cd.Decl.Name, na.Name)
		}
		nextArgs[pi] = na.Val
	}
	return rt.instantiateUserDef(cd, inst.Parent, nextArgs)
}

func (rt *Runtime) evalCallValue(calleeVal Value, posArgs []Value, namedArgs []namedArgVal, pos token.Pos) (Value, error) {
	var err error
	calleeVal, err = rt.resolveValue(calleeVal)
	if err != nil {
		return nil, err
	}
	switch c := calleeVal.(type) {
	case *DefRefVal:
		if c.Compiled != nil {
			return rt.instantiateDefWithNamed(c.Compiled, c.Parent, posArgs, namedArgs, pos)
		}
		if len(namedArgs) > 0 {
			return nil, newRuntimeErr(ErrInvalidArg, pos, "built-in def %q does not accept named arguments", c.Name)
		}
		return rt.instantiateRef(c, posArgs)
	case *NodeInstance:
		if len(posArgs) == 0 && len(namedArgs) > 0 {
			return rt.updateNodeInstance(c, namedArgs, pos)
		}
		if len(posArgs) == 0 && len(namedArgs) == 0 && isZeroArgDataDef(c.Compiled) {
			return c, nil
		}
		return nil, newRuntimeErr(ErrType, pos, "cannot call Node %q with positional args (use `:` to trigger or `(field = val)` to copy-update)", c.Name)
	default:
		return nil, newRuntimeErr(ErrType, pos, "cannot instantiate %s", calleeVal.TypeName())
	}
}

func (rt *Runtime) evalFieldAccess(obj Value, field string, pos token.Pos) (Value, error) {
	if _, ok := obj.(LazySlot); ok {
		var err error
		obj, err = rt.resolveValue(obj)
		if err != nil {
			return nil, err
		}
	}
	if ref, ok := obj.(*DefRefVal); ok {
		if ref.Compiled != nil && len(ref.Compiled.Params) == 0 {
			inst, err := rt.instantiateRef(ref, nil)
			if err != nil {
				return nil, err
			}
			obj = inst
		} else if ref.Builtin != nil && ref.Builtin.ParamCount == 0 {
			inst, err := rt.instantiateRef(ref, nil)
			if err != nil {
				return nil, err
			}
			obj = inst
		}
	}
	inst, ok := obj.(*NodeInstance)
	if !ok {
		return nil, newRuntimeErr(ErrType, pos, "member access `.%s` expects Node or module def, got %s", field, obj.TypeName())
	}
	if inst.Builtin != nil {
		if sub, ok := inst.Builtin.Nested[field]; ok {
			return &DefRefVal{Name: sub.Name, Builtin: sub}, nil
		}
		return nil, newRuntimeErr(ErrUndefined, pos, "built-in module %q has no member %q", inst.Name, field)
	}
	if pi, ok := inst.Compiled.paramIndex(field); ok {
		return inst.ArgList[pi], nil
	}
	if si, ok := inst.Compiled.lookupSlot(field); ok {
		return LazySlot{Owner: inst, SlotIdx: si}, nil
	}
	if nested, ok := inst.Compiled.NestedDefs[field]; ok {
		if isZeroArgDataDef(nested) {
			return rt.instantiateUserDef(nested, inst, nil)
		}
		return &DefRefVal{Name: nested.Decl.Name, Compiled: nested, Parent: inst}, nil
	}
	if sub, ok := inst.Compiled.BuiltinNested[field]; ok {
		return &DefRefVal{Name: sub.Name, Builtin: sub}, nil
	}
	return nil, newRuntimeErr(ErrUndefined, pos, "def %q has no field, slot, or nested def %q", inst.Name, field)
}

func (rt *Runtime) lookupIdent(name string, node *NodeInstance, frame *outputFrame, pos token.Pos) (Value, error) {
	return rt.lookupIdentWithSkip(name, node, frame, false, pos)
}

func (rt *Runtime) lookupIdentWithSkip(name string, node *NodeInstance, frame *outputFrame, skipOwnerSlot bool, pos token.Pos) (Value, error) {
	for cur := node; cur != nil; cur = cur.Parent {
		if cur.Compiled != nil {
			if pi, ok := cur.Compiled.paramIndex(name); ok {
				v := cur.ArgList[pi]
				if v == nil {
					return nil, fmt.Errorf("%s: parameter %q referenced before initialization in default expression", pos, name)
				}
				return v, nil
			}
			if !(skipOwnerSlot && cur == node) {
				if slotIdx, ok := cur.Compiled.lookupSlot(name); ok {
					return LazySlot{Owner: cur, SlotIdx: slotIdx}, nil
				}
			}
			if nested, ok := cur.Compiled.NestedDefs[name]; ok {
				if isZeroArgDataDef(nested) {
					return rt.instantiateUserDef(nested, cur, nil)
				}
				return &DefRefVal{Name: nested.Decl.Name, Compiled: nested, Parent: cur}, nil
			}
			if sub, ok := cur.Compiled.BuiltinNested[name]; ok {
				return &DefRefVal{Name: sub.Name, Builtin: sub}, nil
			}
		}
		if name == "self" {
			return cur, nil
		}
	}

	if cd, ok := rt.TopDefs[name]; ok {
		if isZeroArgDataDef(cd) {
			return rt.resolveTopSingleton(cd)
		}
		return &DefRefVal{Name: cd.Decl.Name, Compiled: cd}, nil
	}
	if b, ok := rt.Builtins[name]; ok {
		return &DefRefVal{Name: b.Name, Builtin: b}, nil
	}

	return nil, newRuntimeErr(ErrUndefined, pos, "undefined identifier %q", name)
}

func (rt *Runtime) evalBinary(e *ast.BinaryExpr, node *NodeInstance, frame *outputFrame) (Value, error) {
	if e.Op == token.AND {
		lv, err := rt.evalExpr(e.Left, node, frame)
		if err != nil {
			return nil, err
		}
		lv, err = rt.resolveValue(lv)
		if err != nil {
			return nil, err
		}
		if !IsTruthy(lv) {
			return BoolVal{V: false}, nil
		}
		rv, err := rt.evalExpr(e.Right, node, frame)
		if err != nil {
			return nil, err
		}
		rv, err = rt.resolveValue(rv)
		if err != nil {
			return nil, err
		}
		return BoolVal{V: IsTruthy(rv)}, nil
	}
	if e.Op == token.OR {
		lv, err := rt.evalExpr(e.Left, node, frame)
		if err != nil {
			return nil, err
		}
		lv, err = rt.resolveValue(lv)
		if err != nil {
			return nil, err
		}
		if IsTruthy(lv) {
			return BoolVal{V: true}, nil
		}
		rv, err := rt.evalExpr(e.Right, node, frame)
		if err != nil {
			return nil, err
		}
		rv, err = rt.resolveValue(rv)
		if err != nil {
			return nil, err
		}
		return BoolVal{V: IsTruthy(rv)}, nil
	}

	lv, err := rt.evalExpr(e.Left, node, frame)
	if err != nil {
		return nil, err
	}
	if _, isSlot := lv.(LazySlot); isSlot {
		lv, err = rt.resolveValue(lv)
		if err != nil {
			return nil, err
		}
	}
	rv, err := rt.evalExpr(e.Right, node, frame)
	if err != nil {
		return nil, err
	}
	if _, isSlot := rv.(LazySlot); isSlot {
		rv, err = rt.resolveValue(rv)
		if err != nil {
			return nil, err
		}
	}

	switch e.Op {
	case token.EQ:
		if li, ok1 := lv.(IntVal); ok1 {
			if ri, ok2 := rv.(IntVal); ok2 {
				return BoolVal{V: li.V == ri.V}, nil
			}
		}
		lv, err = rt.deepResolveValue(lv)
		if err != nil {
			return nil, err
		}
		rv, err = rt.deepResolveValue(rv)
		if err != nil {
			return nil, err
		}
		return BoolVal{V: lv.Equal(rv)}, nil
	case token.NEQ:
		if li, ok1 := lv.(IntVal); ok1 {
			if ri, ok2 := rv.(IntVal); ok2 {
				return BoolVal{V: li.V != ri.V}, nil
			}
		}
		lv, err = rt.deepResolveValue(lv)
		if err != nil {
			return nil, err
		}
		rv, err = rt.deepResolveValue(rv)
		if err != nil {
			return nil, err
		}
		return BoolVal{V: !lv.Equal(rv)}, nil
	case token.LT, token.LTE, token.GT, token.GTE:
		if li, ok1 := lv.(IntVal); ok1 {
			if ri, ok2 := rv.(IntVal); ok2 {
				switch e.Op {
				case token.LT:
					return BoolVal{V: li.V < ri.V}, nil
				case token.LTE:
					return BoolVal{V: li.V <= ri.V}, nil
				case token.GT:
					return BoolVal{V: li.V > ri.V}, nil
				case token.GTE:
					return BoolVal{V: li.V >= ri.V}, nil
				}
			}
		}
		lv, err = rt.deepResolveValue(lv)
		if err != nil {
			return nil, err
		}
		rv, err = rt.deepResolveValue(rv)
		if err != nil {
			return nil, err
		}
		cmp, err := compareNums(lv, rv)
		if err != nil {
			return nil, wrapRuntimePos(e.Pos, err)
		}
		switch e.Op {
		case token.LT:
			return BoolVal{V: cmp < 0}, nil
		case token.LTE:
			return BoolVal{V: cmp <= 0}, nil
		case token.GT:
			return BoolVal{V: cmp > 0}, nil
		case token.GTE:
			return BoolVal{V: cmp >= 0}, nil
		}
	case token.PLUS:
		if ls, ok := lv.(StrVal); ok {
			if rs, ok := rv.(StrVal); ok {
				return StrVal{V: ls.V + rs.V}, nil
			}
		}
		lv, err = rt.resolveValue(lv)
		if err != nil {
			return nil, err
		}
		rv, err = rt.resolveValue(rv)
		if err != nil {
			return nil, err
		}
		if ls, ok := lv.(StrVal); ok {
			if rs, ok := rv.(StrVal); ok {
				return StrVal{V: ls.V + rs.V}, nil
			}
		}
		return evalArith(lv, rv, token.PLUS, e.Pos)
	case token.MINUS, token.STAR, token.SLASH, token.PERCENT:
		lv, err = rt.resolveValue(lv)
		if err != nil {
			return nil, err
		}
		rv, err = rt.resolveValue(rv)
		if err != nil {
			return nil, err
		}
		return evalArith(lv, rv, e.Op, e.Pos)
	case token.BIT_AND, token.BIT_OR, token.BIT_XOR, token.SHL, token.SHR, token.USHR:
		lv, err = rt.resolveValue(lv)
		if err != nil {
			return nil, err
		}
		rv, err = rt.resolveValue(rv)
		if err != nil {
			return nil, err
		}
		li, ok1 := lv.(IntVal)
		ri, ok2 := rv.(IntVal)
		if !ok1 || !ok2 {
			return nil, newRuntimeErr(ErrType, e.Pos, "bitwise operator %s requires Int operands, got %s and %s", e.Op, lv.TypeName(), rv.TypeName())
		}
		switch e.Op {
		case token.BIT_AND:
			return IntVal{V: li.V & ri.V}, nil
		case token.BIT_OR:
			return IntVal{V: li.V | ri.V}, nil
		case token.BIT_XOR:
			return IntVal{V: li.V ^ ri.V}, nil
		case token.SHL:
			if ri.V < 0 {
				return nil, newRuntimeErr(ErrNegShift, e.Pos, "negative shift count %d", ri.V)
			}
			return IntVal{V: li.V << uint(ri.V)}, nil
		case token.SHR:
			if ri.V < 0 {
				return nil, newRuntimeErr(ErrNegShift, e.Pos, "negative shift count %d", ri.V)
			}
			return IntVal{V: li.V >> uint(ri.V)}, nil
		case token.USHR:
			if ri.V < 0 {
				return nil, newRuntimeErr(ErrNegShift, e.Pos, "negative shift count %d", ri.V)
			}
			return IntVal{V: int64(uint64(li.V) >> uint(ri.V))}, nil
		}
	}
	return nil, newRuntimeErr(ErrType, e.Pos, "unsupported binary operator %s", e.Op)
}

func evalArith(lv, rv Value, op token.Type, pos token.Pos) (Value, error) {
	if li, ok1 := lv.(IntVal); ok1 {
		if ri, ok2 := rv.(IntVal); ok2 {
			switch op {
			case token.PLUS:
				return IntVal{V: li.V + ri.V}, nil
			case token.MINUS:
				return IntVal{V: li.V - ri.V}, nil
			case token.STAR:
				return IntVal{V: li.V * ri.V}, nil
			case token.SLASH:
				if ri.V == 0 {
					return nil, newRuntimeErr(ErrDivZero, pos, "division by zero")
				}
				return IntVal{V: li.V / ri.V}, nil
			case token.PERCENT:
				if ri.V == 0 {
					return nil, newRuntimeErr(ErrModZero, pos, "modulo by zero")
				}
				return IntVal{V: li.V % ri.V}, nil
			}
		}
	}

	lf, ok1 := toFloat(lv)
	rf, ok2 := toFloat(rv)
	if !ok1 || !ok2 {
		return nil, newRuntimeErr(ErrType, pos, "operator %s unsupported for %s and %s", op, lv.TypeName(), rv.TypeName())
	}
	switch op {
	case token.PLUS:
		return FloatVal{V: lf + rf}, nil
	case token.MINUS:
		return FloatVal{V: lf - rf}, nil
	case token.STAR:
		return FloatVal{V: lf * rf}, nil
	case token.SLASH:
		if rf == 0 {
			return nil, newRuntimeErr(ErrDivZero, pos, "division by zero")
		}
		return FloatVal{V: lf / rf}, nil
	default:
		return nil, newRuntimeErr(ErrType, pos, "operator %s requires Int operands", op)
	}
}

func toFloat(v Value) (float64, bool) {
	switch x := v.(type) {
	case IntVal:
		return float64(x.V), true
	case FloatVal:
		return x.V, true
	default:
		return 0, false
	}
}
