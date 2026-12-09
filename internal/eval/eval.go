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
	MemoHits      int64
	MemoMisses    int64
	LocalNewNodes int64
	ThunksForced  int64
	EffectCalls   int64
}

// CycleError is returned when lazy evaluation detects a dependency cycle.
type CycleError struct {
	Chain []string
}

func (e *CycleError) Error() string {
	return fmt.Sprintf("CycleError: cyclic dependency detected: %s", strings.Join(e.Chain, " -> "))
}

// WiringCtx holds entry-level effect overrides and shared effect singletons.
type WiringCtx struct {
	Overrides  map[string]*NodeInstance
	Singletons map[string]*NodeInstance
}

func newWiringCtx() *WiringCtx {
	return &WiringCtx{
		Overrides:  make(map[string]*NodeInstance),
		Singletons: make(map[string]*NodeInstance),
	}
}

// Runtime executes a validated Soli AST Program.
type Runtime struct {
	Program   *ast.Program
	TopDefs   map[string]*ast.DefDecl
	Entries   []*ast.EntryDecl
	Builtins  map[string]*BuiltinDef
	Memo      map[string]*NodeInstance
	Stdout    io.Writer
	Stderr    io.Writer
	Stdin     io.Reader
	Args      []string
	Stats     Stats
	nextID    uint64
	evalStack []string
	stdinSrc     io.Reader
	stdinBuf     *bufio.Reader
	activeWiring *WiringCtx
	initErr      error
}

// New creates a new Soli Runtime for prog.
func New(prog *ast.Program) *Runtime {
	rt := &Runtime{
		Program:  prog,
		TopDefs:  make(map[string]*ast.DefDecl),
		Builtins: newBuiltins(),
		Memo:     make(map[string]*NodeInstance),
		Stdout:   os.Stdout,
		Stderr:   os.Stderr,
		Stdin:    os.Stdin,
	}
	if stdDefs, err := std.LoadDefs(); err != nil {
		rt.initErr = err
	} else {
		for _, d := range stdDefs {
			rt.TopDefs[d.Name] = d
		}
	}
	for _, decl := range prog.Decls {
		switch d := decl.(type) {
		case *ast.DefDecl:
			rt.TopDefs[d.Name] = d
		case *ast.EntryDecl:
			rt.Entries = append(rt.Entries, d)
		}
	}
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

func (rt *Runtime) getStdinReader() *bufio.Reader {
	src := rt.Stdin
	if src == nil {
		src = os.Stdin
	}
	if rt.stdinBuf == nil || rt.stdinSrc != src {
		rt.stdinSrc = src
		rt.stdinBuf = bufio.NewReader(src)
	}
	return rt.stdinBuf
}

func (rt *Runtime) effectiveWiring(nodeWiring *WiringCtx) *WiringCtx {
	if rt.activeWiring != nil {
		return rt.activeWiring
	}
	return nodeWiring
}

func (rt *Runtime) allocID() uint64 {
	rt.nextID++
	return rt.nextID
}

// RunEntry finds and runs the specified entry (or default/prod/first entry if empty).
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

	wiring := newWiringCtx()
	prevWiring := rt.activeWiring
	rt.activeWiring = wiring
	defer func() {
		rt.activeWiring = prevWiring
	}()

	// Evaluate wiring overrides (e.g. `io = mock_io`, `cnt = new cnt`)
	for _, w := range target.Wiring {
		inst, err := rt.evalWiringExpr(w.Value, wiring)
		if err != nil {
			return nil, fmt.Errorf("%s: wiring %q: %w", w.Pos, w.Key, err)
		}
		wiring.Overrides[w.Key] = inst
	}

	// Resolve and instantiate the entry target def
	rootNode, err := rt.resolveNamedNode(target.Target, false, nil, wiring)
	if err != nil {
		return nil, fmt.Errorf("%s: entry %q: %w", target.Pos, target.Name, err)
	}
	return rt.triggerNode(rootNode, nil)
}

func (rt *Runtime) evalWiringExpr(expr ast.Expr, wiring *WiringCtx) (*NodeInstance, error) {
	switch e := expr.(type) {
	case *ast.Ident:
		return rt.resolveNamedNode(e.Name, false, nil, wiring)
	case *ast.NewExpr:
		switch inner := e.Expr.(type) {
		case *ast.Ident:
			return rt.resolveNamedNode(inner.Name, true, nil, wiring)
		case *ast.CallExpr:
			id, ok := inner.Callee.(*ast.Ident)
			if !ok {
				return nil, fmt.Errorf("wiring `new` target must be a def name")
			}
			args, err := rt.evalExprList(inner.Args, nil, nil, wiring)
			if err != nil {
				return nil, err
			}
			return rt.resolveNamedNode(id.Name, true, args, wiring)
		case *ast.MemberExpr:
			val, err := rt.evalNewExpr(e, nil, nil, wiring)
			if err != nil {
				return nil, err
			}
			inst, ok := val.(*NodeInstance)
			if !ok {
				return nil, fmt.Errorf("wiring `new` target did not produce a Node")
			}
			return inst, nil
		default:
			return nil, fmt.Errorf("invalid `new` expression in entry wiring")
		}
	case *ast.CallExpr:
		id, ok := e.Callee.(*ast.Ident)
		if !ok {
			return nil, fmt.Errorf("wiring target must be a def name")
		}
		args, err := rt.evalExprList(e.Args, nil, nil, wiring)
		if err != nil {
			return nil, err
		}
		return rt.resolveNamedNode(id.Name, false, args, wiring)
	default:
		return nil, fmt.Errorf("entry wiring value must be a def reference or `new def`")
	}
}

func (rt *Runtime) resolveNamedNode(name string, isNew bool, args []Value, wiring *WiringCtx) (*NodeInstance, error) {
	// Entry overrides apply to 0-arg non-new lookups (e.g. `using io` -> `mock_io`)
	if !isNew && len(args) == 0 && wiring != nil {
		if ov, ok := wiring.Overrides[name]; ok {
			return ov, nil
		}
	}

	if d, ok := rt.TopDefs[name]; ok {
		return rt.instantiateUserDef(d, nil, args, isNew, wiring)
	}
	if b, ok := rt.Builtins[name]; ok {
		return rt.instantiateBuiltinDef(b, nil, args, isNew, wiring)
	}
	return nil, fmt.Errorf("unknown def %q", name)
}

func (rt *Runtime) instantiateUserDef(d *ast.DefDecl, parent *NodeInstance, args []Value, isNew bool, wiring *WiringCtx) (*NodeInstance, error) {
	if len(args) != len(d.Params) {
		return nil, fmt.Errorf("def %q expects %d parameter(s), got %d", d.Name, len(d.Params), len(args))
	}

	// Effect singletons (0-arg, top-level, non-new): share per-entry singleton
	if d.IsEffect && !isNew && parent == nil && len(args) == 0 && wiring != nil {
		if existing, ok := wiring.Singletons[d.Name]; ok {
			return existing, nil
		}
	}

	// Pure global parameterized singleton memoization
	var canonKey string
	if !d.IsEffect && !isNew {
		key, ok := buildDefKey(d.Name, parent, args)
		if ok {
			canonKey = key
			if cached, exists := rt.Memo[canonKey]; exists {
				rt.Stats.MemoHits++
				return cached, nil
			}
			rt.Stats.MemoMisses++
		}
	} else if isNew {
		rt.Stats.LocalNewNodes++
	}

	node := &NodeInstance{
		ID:         rt.allocID(),
		Name:       d.Name,
		Def:        d,
		IsEffect:   d.IsEffect,
		IsGlobal:   !d.IsEffect && !isNew && canonKey != "",
		CanonKey:   canonKey,
		Parent:     parent,
		Wiring:     wiring,
		Params:     make(map[string]Value, len(d.Params)),
		ArgList:    args,
		Slots:      make(map[string]*LazySlot),
		States:     make(map[string]*StateCell),
		Methods:    make(map[string]*ast.FnDecl),
		NestedDefs: make(map[string]*ast.DefDecl),
		callMemo:   make(map[string]*callMemoEntry),
	}

	for i, p := range d.Params {
		node.Params[p] = args[i]
	}

	// Register lazy `using` slots (UNFORCED!)
	for _, u := range d.Usings {
		thunk := &LazyThunk{
			Label: fmt.Sprintf("%s.%s", node.Display(), strings.Join(u.Names, ",")),
			State: stateUnforced,
			Owner: node,
			Item:  u,
		}
		if u.IsTuple {
			for idx, nm := range u.Names {
				node.Slots[nm] = &LazySlot{
					ID:       rt.allocID(),
					Name:     nm,
					Shared:   thunk,
					TupleIdx: idx,
				}
			}
		} else {
			nm := u.Names[0]
			node.Slots[nm] = &LazySlot{
				ID:       rt.allocID(),
				Name:     nm,
				Shared:   thunk,
				TupleIdx: -1,
			}
		}
	}

	// Register members (fn, nested def)
	for _, m := range d.Members {
		switch mem := m.(type) {
		case *ast.FnDecl:
			if mem.IsDefault {
				node.DefaultFn = mem
			} else {
				node.Methods[mem.Name] = mem
			}
		case *ast.DefDecl:
			node.NestedDefs[mem.Name] = mem
		}
	}

	// Store in singleton/memo registry BEFORE state init so recursive/shared refs see it.
	if node.IsGlobal {
		rt.Memo[canonKey] = node
	} else if d.IsEffect && !isNew && parent == nil && len(args) == 0 && wiring != nil {
		wiring.Singletons[d.Name] = node
	}

	// Initialize `state` slots in source order (effect def only).
	for _, m := range d.Members {
		if st, ok := m.(*ast.StateDecl); ok {
			val, err := rt.evalExpr(st.Init, node, nil, wiring)
			if err != nil {
				return nil, fmt.Errorf("%s: initializing state %q: %w", st.Pos, st.Name, err)
			}
			node.States[st.Name] = &StateCell{Val: val}
		}
	}

	return node, nil
}

func (rt *Runtime) instantiateBuiltinDef(b *BuiltinDef, parent *NodeInstance, args []Value, isNew bool, wiring *WiringCtx) (*NodeInstance, error) {
	if b.ParamCount >= 0 && len(args) != b.ParamCount {
		return nil, fmt.Errorf("built-in def %q expects %d parameter(s), got %d", b.Name, b.ParamCount, len(args))
	}

	if b.IsEffect && !isNew && parent == nil && len(args) == 0 && wiring != nil {
		if existing, ok := wiring.Singletons[b.Name]; ok {
			return existing, nil
		}
	}

	var canonKey string
	if !b.IsEffect && !isNew {
		key, ok := buildDefKey(b.Name, parent, args)
		if ok {
			canonKey = key
			if cached, exists := rt.Memo[canonKey]; exists {
				rt.Stats.MemoHits++
				return cached, nil
			}
			rt.Stats.MemoMisses++
		}
	}

	node := &NodeInstance{
		ID:       rt.allocID(),
		Name:     b.Name,
		Builtin:  b,
		IsEffect: b.IsEffect,
		IsGlobal: !b.IsEffect && !isNew && canonKey != "",
		CanonKey: canonKey,
		Parent:   parent,
		Wiring:   wiring,
		ArgList:  args,
		callMemo: make(map[string]*callMemoEntry),
	}
	if node.IsGlobal {
		rt.Memo[canonKey] = node
	} else if b.IsEffect && !isNew && parent == nil && len(args) == 0 && wiring != nil {
		wiring.Singletons[b.Name] = node
	}
	return node, nil
}

func buildDefKey(name string, parent *NodeInstance, args []Value) (string, bool) {
	var sb strings.Builder
	if parent != nil {
		pk, ok := parent.CanonicalKey()
		if !ok {
			return "", false
		}
		sb.WriteString(pk)
		sb.WriteByte(':')
	}
	sb.WriteString(name)
	sb.WriteByte('(')
	for i, a := range args {
		if i > 0 {
			sb.WriteByte(',')
		}
		ak, ok := a.CanonicalKey()
		if !ok {
			return "", false
		}
		sb.WriteString(ak)
	}
	sb.WriteByte(')')
	return sb.String(), true
}

// forceSlot evaluates a LazySlot (Call-by-Need with 3-state cycle detection).
func (rt *Runtime) forceSlot(slot *LazySlot) (Value, error) {
	th := slot.Shared
	switch th.State {
	case stateDone:
		return extractSlotValue(th.Val, slot)
	case stateEvaluating:
		return nil, rt.makeCycleError(th.Label)
	}

	th.State = stateEvaluating
	rt.evalStack = append(rt.evalStack, th.Label)
	defer func() {
		rt.evalStack = rt.evalStack[:len(rt.evalStack)-1]
	}()

	rt.Stats.ThunksForced++
	val, err := rt.evalUsingItem(th.Item, th.Owner)
	if err != nil {
		th.State = stateUnforced
		return nil, err
	}

	if th.Item.IsTuple {
		tv, ok := val.(*TupleVal)
		if !ok {
			th.State = stateUnforced
			return nil, fmt.Errorf("%s: tuple destructuring expected Tuple, got %s", th.Item.Pos, val.TypeName())
		}
		if len(tv.Elems) != len(th.Item.Names) {
			th.State = stateUnforced
			return nil, fmt.Errorf("%s: tuple destructuring expected %d elements, got %d", th.Item.Pos, len(th.Item.Names), len(tv.Elems))
		}
	}

	th.Val = val
	th.State = stateDone
	return extractSlotValue(val, slot)
}

func extractSlotValue(val Value, slot *LazySlot) (Value, error) {
	if slot.TupleIdx >= 0 {
		tv := val.(*TupleVal)
		return tv.Elems[slot.TupleIdx], nil
	}
	return val, nil
}

func (rt *Runtime) evalUsingItem(u *ast.UsingItem, owner *NodeInstance) (Value, error) {
	// Special handling when `using` directly instantiates a named def (respects `isNew` & `entry` wiring).
	w := rt.effectiveWiring(owner.Wiring)
	switch e := u.Expr.(type) {
	case *ast.Ident:
		skipOwnerSlot := isSelfBinding(u, e.Name)
		if !hasLexicalBinding(owner, e.Name, skipOwnerSlot) {
			if isKnownDefOrOverride(rt, e.Name, w) {
				return rt.resolveNamedNode(e.Name, u.IsNew, nil, w)
			}
		} else if skipOwnerSlot {
			if nested, parent := lookupLexicalNestedDef(owner, e.Name, true); nested != nil {
				return rt.instantiateUserDef(nested, parent, nil, u.IsNew, w)
			}
		}
	case *ast.CallExpr:
		if id, ok := e.Callee.(*ast.Ident); ok {
			skipOwnerSlot := isSelfBinding(u, id.Name)
			if !hasLexicalBinding(owner, id.Name, skipOwnerSlot) {
				if isKnownDefOrOverride(rt, id.Name, w) {
					args, err := rt.evalExprList(e.Args, owner, nil, w)
					if err != nil {
						return nil, err
					}
					return rt.resolveNamedNode(id.Name, u.IsNew, args, w)
				}
			} else if skipOwnerSlot {
				if nested, parent := lookupLexicalNestedDef(owner, id.Name, true); nested != nil {
					args, err := rt.evalExprList(e.Args, owner, nil, w)
					if err != nil {
						return nil, err
					}
					return rt.instantiateUserDef(nested, parent, args, u.IsNew, w)
				}
			}
		}
	}

	if u.IsNew {
		return rt.evalExpr(&ast.NewExpr{Pos: u.Pos, Expr: u.Expr}, owner, nil, w)
	}
	return rt.evalExpr(u.Expr, owner, nil, w)
}

func hasLexicalBinding(owner *NodeInstance, name string, skipOwnerSlot bool) bool {
	for cur := owner; cur != nil; cur = cur.Parent {
		if _, ok := cur.Params[name]; ok {
			return true
		}
		if !(skipOwnerSlot && cur == owner) {
			if _, ok := cur.Slots[name]; ok {
				return true
			}
		}
		if _, ok := cur.States[name]; ok {
			return true
		}
		if _, ok := cur.NestedDefs[name]; ok {
			return true
		}
		if cur == owner && name == "self" {
			return true
		}
	}
	return false
}

func lookupLexicalNestedDef(owner *NodeInstance, name string, skipOwnerSlot bool) (*ast.DefDecl, *NodeInstance) {
	for cur := owner; cur != nil; cur = cur.Parent {
		if _, ok := cur.Params[name]; ok {
			return nil, nil
		}
		if !(skipOwnerSlot && cur == owner) {
			if _, ok := cur.Slots[name]; ok {
				return nil, nil
			}
		}
		if _, ok := cur.States[name]; ok {
			return nil, nil
		}
		if nested, ok := cur.NestedDefs[name]; ok {
			return nested, cur
		}
	}
	return nil, nil
}

func isSelfBinding(u *ast.UsingItem, name string) bool {
	for _, n := range u.Names {
		if n == name {
			return true
		}
	}
	return false
}

func isKnownDefOrOverride(rt *Runtime, name string, wiring *WiringCtx) bool {
	if wiring != nil {
		if _, ok := wiring.Overrides[name]; ok {
			return true
		}
	}
	if _, ok := rt.TopDefs[name]; ok {
		return true
	}
	if _, ok := rt.Builtins[name]; ok {
		return true
	}
	return false
}

func (rt *Runtime) makeCycleError(target string) *CycleError {
	idx := -1
	for i, s := range rt.evalStack {
		if s == target {
			idx = i
			break
		}
	}
	var chain []string
	if idx >= 0 {
		chain = append(chain, rt.evalStack[idx:]...)
	} else {
		chain = append(chain, rt.evalStack...)
	}
	chain = append(chain, target)
	return &CycleError{Chain: chain}
}

// triggerValue applies `:` (or `:(args)`) to a LazySlot, DefRefVal, or NodeInstance.
func (rt *Runtime) triggerValue(v Value, args []Value) (Value, error) {
	return rt.triggerValueWithWiring(v, args, rt.activeWiring)
}

func (rt *Runtime) triggerValueWithWiring(v Value, args []Value, wiring *WiringCtx) (Value, error) {
	w := rt.effectiveWiring(wiring)
	// If it's a lazy slot, force it first!
	if slot, ok := v.(*LazySlot); ok {
		forced, err := rt.forceSlot(slot)
		if err != nil {
			return nil, err
		}
		// If forcing yielded a Node or DefRef, trigger its `fn :`; otherwise return the value directly!
		switch inner := forced.(type) {
		case *NodeInstance:
			return rt.triggerNode(inner, args)
		case *DefRefVal:
			sw := w
			if sw == nil {
				sw = slot.Shared.Owner.Wiring
			}
			node, err := rt.instantiateRef(inner, nil, false, sw)
			if err != nil {
				return nil, err
			}
			return rt.triggerNode(node, args)
		case *LazySlot:
			return rt.triggerValueWithWiring(inner, args, w)
		default:
			if len(args) > 0 {
				return nil, fmt.Errorf("cannot trigger %s with %d arguments", inner.TypeName(), len(args))
			}
			return inner, nil
		}
	}

	if ref, ok := v.(*DefRefVal); ok {
		node, err := rt.instantiateRef(ref, nil, false, w)
		if err != nil {
			return nil, err
		}
		return rt.triggerNode(node, args)
	}

	if node, ok := v.(*NodeInstance); ok {
		return rt.triggerNode(node, args)
	}

	return nil, fmt.Errorf("cannot apply `:` trigger to %s", v.TypeName())
}

func (rt *Runtime) instantiateRef(ref *DefRefVal, args []Value, isNew bool, wiring *WiringCtx) (*NodeInstance, error) {
	if wiring == nil && ref.Parent != nil {
		wiring = ref.Parent.Wiring
	}
	if !isNew && ref.Parent == nil && len(args) == 0 && wiring != nil {
		if ov, ok := wiring.Overrides[ref.Name]; ok {
			return ov, nil
		}
	}
	if ref.Def != nil {
		return rt.instantiateUserDef(ref.Def, ref.Parent, args, isNew, wiring)
	}
	if ref.Builtin != nil {
		return rt.instantiateBuiltinDef(ref.Builtin, ref.Parent, args, isNew, wiring)
	}
	return nil, fmt.Errorf("invalid def reference %q", ref.Name)
}

func (rt *Runtime) triggerNode(node *NodeInstance, args []Value) (Value, error) {
	if node.Builtin != nil {
		if node.Builtin.OnTrigger == nil {
			return nil, fmt.Errorf("built-in def %q has no default `fn :` behavior", node.Name)
		}
		if node.IsEffect {
			rt.Stats.EffectCalls++
			return node.Builtin.OnTrigger(rt, node, args)
		}
		return node.Builtin.OnTrigger(rt, node, args)
	}

	if node.DefaultFn == nil {
		return nil, fmt.Errorf("def %q has no default `fn :`", node.Name)
	}
	if len(args) != len(node.DefaultFn.Params) {
		return nil, fmt.Errorf("def %q `fn :` expects %d argument(s), got %d", node.Name, len(node.DefaultFn.Params), len(args))
	}

	if node.IsEffect {
		rt.Stats.EffectCalls++
		return rt.execFn(node, node.DefaultFn, args)
	}

	// Pure node: 0-arg `fn :` memoizes directly on the node with 3-state cycle detection!
	if len(args) == 0 {
		switch node.defaultState {
		case stateDone:
			return node.defaultVal, nil
		case stateEvaluating:
			return nil, rt.makeCycleError(node.Display())
		}
		node.defaultState = stateEvaluating
		rt.evalStack = append(rt.evalStack, node.Display())
		defer func() {
			rt.evalStack = rt.evalStack[:len(rt.evalStack)-1]
		}()

		val, err := rt.execFn(node, node.DefaultFn, nil)
		if err != nil {
			node.defaultState = stateUnforced
			return nil, err
		}
		node.defaultVal = val
		node.defaultState = stateDone
		return val, nil
	}

	// Pure node with arguments on `fn :(args)`: memoize per (node, argKey)
	return rt.execPureMemoized(node, ":", node.DefaultFn, args)
}

func (rt *Runtime) execPureMemoized(node *NodeInstance, label string, fn *ast.FnDecl, args []Value) (Value, error) {
	key, ok := buildCallKey(label, args)
	if !ok {
		return rt.execFn(node, fn, args)
	}
	entry, exists := node.callMemo[key]
	if exists {
		switch entry.state {
		case stateDone:
			return entry.val, nil
		case stateEvaluating:
			return nil, rt.makeCycleError(fmt.Sprintf("%s:%s", node.Display(), label))
		}
	} else {
		entry = &callMemoEntry{state: stateUnforced}
		node.callMemo[key] = entry
	}

	entry.state = stateEvaluating
	frameLabel := fmt.Sprintf("%s:%s", node.Display(), label)
	rt.evalStack = append(rt.evalStack, frameLabel)
	defer func() {
		rt.evalStack = rt.evalStack[:len(rt.evalStack)-1]
	}()

	val, err := rt.execFn(node, fn, args)
	if err != nil {
		entry.state = stateUnforced
		return nil, err
	}
	entry.val = val
	entry.state = stateDone
	return val, nil
}

func buildCallKey(name string, args []Value) (string, bool) {
	var sb strings.Builder
	sb.WriteString(name)
	sb.WriteByte('(')
	for i, a := range args {
		if i > 0 {
			sb.WriteByte(',')
		}
		ak, ok := a.CanonicalKey()
		if !ok {
			return "", false
		}
		sb.WriteString(ak)
	}
	sb.WriteByte(')')
	return sb.String(), true
}

func (rt *Runtime) execFn(node *NodeInstance, fn *ast.FnDecl, args []Value) (Value, error) {
	fnEnv := make(map[string]Value, len(fn.Params))
	for i, p := range fn.Params {
		fnEnv[p] = args[i]
	}
	val, _, err := rt.evalBlock(fn.Body, node, fnEnv, rt.effectiveWiring(node.Wiring))
	return val, err
}

func (rt *Runtime) evalBlock(blk *ast.Block, node *NodeInstance, fnEnv map[string]Value, wiring *WiringCtx) (Value, bool, error) {
	var last Value = NilVal{}
	for _, st := range blk.Stmts {
		switch s := st.(type) {
		case *ast.ReturnStmt:
			if s.Value == nil {
				return NilVal{}, true, nil
			}
			v, err := rt.evalExpr(s.Value, node, fnEnv, wiring)
			if err != nil {
				return nil, false, err
			}
			return v, true, nil

		case *ast.AssignStmt:
			v, err := rt.evalExpr(s.Value, node, fnEnv, wiring)
			if err != nil {
				return nil, false, err
			}
			cell := lookupStateCell(node, s.Target)
			if cell == nil {
				return nil, false, fmt.Errorf("%s: unknown state %q", s.Pos, s.Target)
			}
			cell.Val = v
			last = v

		case *ast.ExprStmt:
			// Special case: if-expression as statement may propagate an early `return`!
			if ifExpr, ok := s.Expr.(*ast.IfExpr); ok {
				v, returned, err := rt.evalIfExpr(ifExpr, node, fnEnv, wiring)
				if err != nil {
					return nil, false, err
				}
				if returned {
					return v, true, nil
				}
				last = v
				continue
			}
			v, err := rt.evalExpr(s.Expr, node, fnEnv, wiring)
			if err != nil {
				return nil, false, err
			}
			last = v
		}
	}
	return last, false, nil
}

func (rt *Runtime) evalIfExpr(e *ast.IfExpr, node *NodeInstance, fnEnv map[string]Value, wiring *WiringCtx) (Value, bool, error) {
	cond, err := rt.evalExpr(e.Cond, node, fnEnv, wiring)
	if err != nil {
		return nil, false, err
	}
	if IsTruthy(cond) {
		return rt.evalBlock(e.Then, node, fnEnv, wiring)
	}
	if e.Else == nil {
		return NilVal{}, false, nil
	}
	switch el := e.Else.(type) {
	case *ast.Block:
		return rt.evalBlock(el, node, fnEnv, wiring)
	case *ast.IfExpr:
		return rt.evalIfExpr(el, node, fnEnv, wiring)
	default:
		v, err := rt.evalExpr(el, node, fnEnv, wiring)
		return v, false, err
	}
}

func (rt *Runtime) evalExprList(exprs []ast.Expr, node *NodeInstance, fnEnv map[string]Value, wiring *WiringCtx) ([]Value, error) {
	out := make([]Value, len(exprs))
	for i, ex := range exprs {
		v, err := rt.evalExpr(ex, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func (rt *Runtime) evalExpr(expr ast.Expr, node *NodeInstance, fnEnv map[string]Value, wiring *WiringCtx) (Value, error) {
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
				v, err := rt.evalExpr(part.Expr, node, fnEnv, wiring)
				if err != nil {
					return nil, err
				}
				sb.WriteString(v.Display())
			}
		}
		return StrVal{V: sb.String()}, nil

	case *ast.Ident:
		return rt.lookupIdent(e.Name, node, fnEnv, wiring, e.Pos)

	case *ast.ListLit:
		elems, err := rt.evalExprList(e.Elems, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		return &ListVal{Elems: elems}, nil

	case *ast.TupleLit:
		elems, err := rt.evalExprList(e.Elems, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		return &TupleVal{Elems: elems}, nil

	case *ast.RecordLit:
		fields := make(map[string]Value, len(e.Fields))
		for _, f := range e.Fields {
			v, err := rt.evalExpr(f.Value, node, fnEnv, wiring)
			if err != nil {
				return nil, err
			}
			fields[f.Key] = v
		}
		return &RecordVal{Fields: fields}, nil

	case *ast.RecordUpdate:
		base, err := rt.evalExpr(e.Base, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		rec, ok := base.(*RecordVal)
		if !ok {
			return nil, fmt.Errorf("%s: record update expects Record, got %s", e.Pos, base.TypeName())
		}
		next := make(map[string]Value, len(rec.Fields)+len(e.Fields))
		for k, v := range rec.Fields {
			next[k] = v
		}
		for _, f := range e.Fields {
			v, err := rt.evalExpr(f.Value, node, fnEnv, wiring)
			if err != nil {
				return nil, err
			}
			next[f.Key] = v
		}
		return &RecordVal{Fields: next}, nil

	case *ast.FieldExpr:
		obj, err := rt.evalExpr(e.Object, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		rec, ok := obj.(*RecordVal)
		if !ok {
			return nil, fmt.Errorf("%s: field access `.%s` expects Record, got %s", e.Pos, e.Field, obj.TypeName())
		}
		val, exists := rec.Fields[e.Field]
		if !exists {
			return nil, fmt.Errorf("%s: record has no field %q", e.Pos, e.Field)
		}
		return val, nil

	case *ast.UnaryExpr:
		rv, err := rt.evalExpr(e.Right, node, fnEnv, wiring)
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
				return nil, fmt.Errorf("%s: unary `-` expects number, got %s", e.Pos, rv.TypeName())
			}
		case token.BANG:
			return BoolVal{V: !IsTruthy(rv)}, nil
		default:
			return nil, fmt.Errorf("%s: unknown unary op %s", e.Pos, e.Op)
		}

	case *ast.BinaryExpr:
		return rt.evalBinary(e, node, fnEnv, wiring)

	case *ast.PipeExpr:
		// Universal pipe rule: `x |> expr` === `(expr):(x)`
		leftVal, err := rt.evalExpr(e.Left, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		rightVal, err := rt.evalExpr(e.Right, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		return rt.triggerValueWithWiring(rightVal, []Value{leftVal}, wiring)

	case *ast.IfExpr:
		val, _, err := rt.evalIfExpr(e, node, fnEnv, wiring)
		return val, err

	case *ast.NewExpr:
		return rt.evalNewExpr(e, node, fnEnv, wiring)

	case *ast.CallExpr:
		calleeVal, err := rt.evalExpr(e.Callee, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		args, err := rt.evalExprList(e.Args, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		ref, ok := calleeVal.(*DefRefVal)
		if !ok {
			return nil, fmt.Errorf("%s: cannot instantiate %s (did you mean `:(...)` to trigger?)", e.Pos, calleeVal.TypeName())
		}
		return rt.instantiateRef(ref, args, false, wiring)

	case *ast.TriggerExpr:
		targetVal, err := rt.evalExpr(e.Target, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		args, err := rt.evalExprList(e.Args, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		return rt.triggerValueWithWiring(targetVal, args, wiring)

	case *ast.MemberExpr:
		targetVal, err := rt.evalExpr(e.Target, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		args, err := rt.evalExprList(e.Args, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		return rt.evalMemberAccess(targetVal, e.Name, args, e.HasCall, e.Pos, wiring)

	default:
		return nil, fmt.Errorf("%s: unsupported expression %T", expr.Position(), expr)
	}
}

func (rt *Runtime) evalNewExpr(e *ast.NewExpr, node *NodeInstance, fnEnv map[string]Value, wiring *WiringCtx) (Value, error) {
	switch inner := e.Expr.(type) {
	case *ast.Ident:
		refVal, err := rt.lookupIdent(inner.Name, node, fnEnv, wiring, inner.Pos)
		if err != nil {
			return nil, err
		}
		if ref, ok := refVal.(*DefRefVal); ok {
			return rt.instantiateRef(ref, nil, true, wiring)
		}
		return nil, fmt.Errorf("%s: `new` expects a def blueprint, got %s", e.Pos, refVal.TypeName())
	case *ast.CallExpr:
		calleeVal, err := rt.evalExpr(inner.Callee, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		ref, ok := calleeVal.(*DefRefVal)
		if !ok {
			return nil, fmt.Errorf("%s: `new` expects a def blueprint, got %s", e.Pos, calleeVal.TypeName())
		}
		args, err := rt.evalExprList(inner.Args, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		return rt.instantiateRef(ref, args, true, wiring)
	case *ast.MemberExpr:
		targetVal, err := rt.evalExpr(inner.Target, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		args, err := rt.evalExprList(inner.Args, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		for {
			slot, ok := targetVal.(*LazySlot)
			if !ok {
				break
			}
			forced, err := rt.forceSlot(slot)
			if err != nil {
				return nil, err
			}
			targetVal = forced
		}
		if ref, ok := targetVal.(*DefRefVal); ok {
			inst, err := rt.instantiateRef(ref, nil, false, wiring)
			if err != nil {
				return nil, err
			}
			targetVal = inst
		}
		inst, ok := targetVal.(*NodeInstance)
		if !ok {
			return nil, fmt.Errorf("%s: `new` expects a def member on a Node, got %s", e.Pos, targetVal.TypeName())
		}
		w := inst.Wiring
		if w == nil {
			w = wiring
		}
		if inst.Builtin != nil {
			if sub, ok := inst.Builtin.Nested[inner.Name]; ok {
				return rt.instantiateBuiltinDef(sub, inst, args, true, w)
			}
			return nil, fmt.Errorf("%s: built-in def %q has no nested def %q for `new`", e.Pos, inst.Name, inner.Name)
		}
		if nestedDef, ok := inst.NestedDefs[inner.Name]; ok {
			return rt.instantiateUserDef(nestedDef, inst, args, true, w)
		}
		return nil, fmt.Errorf("%s: def %q has no nested def %q for `new`", e.Pos, inst.Name, inner.Name)
	default:
		return nil, fmt.Errorf("%s: `new` must be followed by a def instantiation", e.Pos)
	}
}

func (rt *Runtime) evalMemberAccess(target Value, name string, args []Value, hasCall bool, pos token.Pos, wiring *WiringCtx) (Value, error) {
	// If target is a LazySlot, force it to its underlying Node or Value first.
	for {
		slot, ok := target.(*LazySlot)
		if !ok {
			break
		}
		forced, err := rt.forceSlot(slot)
		if err != nil {
			return nil, err
		}
		target = forced
	}

	if ref, ok := target.(*DefRefVal); ok {
		inst, err := rt.instantiateRef(ref, nil, false, wiring)
		if err != nil {
			return nil, err
		}
		target = inst
	}

	if inst, ok := target.(*NodeInstance); ok {
		w := inst.Wiring
		if w == nil {
			w = wiring
		}
		w = rt.effectiveWiring(w)
		// 1. Built-in node nested def or method
		if inst.Builtin != nil {
			if sub, ok := inst.Builtin.Nested[name]; ok {
				return rt.instantiateBuiltinDef(sub, inst, args, false, w)
			}
			if m, ok := inst.Builtin.Methods[name]; ok {
				if inst.IsEffect {
					rt.Stats.EffectCalls++
				}
				return m(rt, inst, args)
			}
			return nil, fmt.Errorf("%s: built-in def %q has no member %q", pos, inst.Name, name)
		}

		// 2. User nested `def`: instantiates and returns UNFORCED node!
		if nestedDef, ok := inst.NestedDefs[name]; ok {
			return rt.instantiateUserDef(nestedDef, inst, args, false, w)
		}

		// 3. User `fn` method: executes immediately!
		if fnDecl, ok := inst.Methods[name]; ok {
			if len(args) != len(fnDecl.Params) {
				return nil, fmt.Errorf("%s: %s:%s expects %d argument(s), got %d", pos, inst.Name, name, len(fnDecl.Params), len(args))
			}
			if inst.IsEffect {
				rt.Stats.EffectCalls++
				return rt.execFn(inst, fnDecl, args)
			}
			return rt.execPureMemoized(inst, name, fnDecl, args)
		}

		return nil, fmt.Errorf("%s: def %q has no member %q", pos, inst.Name, name)
	}

	// Built-in methods on immutable values (List, Tuple, Str, Record)
	return evalValueMethod(target, name, args)
}

func (rt *Runtime) lookupIdent(name string, node *NodeInstance, fnEnv map[string]Value, wiring *WiringCtx, pos token.Pos) (Value, error) {
	// 1. Function local parameters
	if fnEnv != nil {
		if v, ok := fnEnv[name]; ok {
			return v, nil
		}
	}

	// 2. Walk lexical def instances (self -> parent -> ...)
	for cur := node; cur != nil; cur = cur.Parent {
		if v, ok := cur.Params[name]; ok {
			return v, nil
		}
		if slot, ok := cur.Slots[name]; ok {
			return slot, nil
		}
		if cell, ok := cur.States[name]; ok {
			return cell.Val, nil
		}
		if nested, ok := cur.NestedDefs[name]; ok {
			return &DefRefVal{Name: nested.Name, Def: nested, Parent: cur}, nil
		}
		if cur == node && name == "self" {
			return node, nil
		}
	}

	// 3. Top-level defs & built-ins (returned as DefRefVal blueprint)
	if d, ok := rt.TopDefs[name]; ok {
		return &DefRefVal{Name: d.Name, Def: d}, nil
	}
	if b, ok := rt.Builtins[name]; ok {
		return &DefRefVal{Name: b.Name, Builtin: b}, nil
	}

	return nil, fmt.Errorf("%s: undefined identifier %q", pos, name)
}

func lookupStateCell(node *NodeInstance, name string) *StateCell {
	for cur := node; cur != nil; cur = cur.Parent {
		if cell, ok := cur.States[name]; ok {
			return cell
		}
	}
	return nil
}

func (rt *Runtime) evalBinary(e *ast.BinaryExpr, node *NodeInstance, fnEnv map[string]Value, wiring *WiringCtx) (Value, error) {
	// Short-circuit boolean operators
	if e.Op == token.AND {
		lv, err := rt.evalExpr(e.Left, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		if !IsTruthy(lv) {
			return BoolVal{V: false}, nil
		}
		rv, err := rt.evalExpr(e.Right, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		return BoolVal{V: IsTruthy(rv)}, nil
	}
	if e.Op == token.OR {
		lv, err := rt.evalExpr(e.Left, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		if IsTruthy(lv) {
			return BoolVal{V: true}, nil
		}
		rv, err := rt.evalExpr(e.Right, node, fnEnv, wiring)
		if err != nil {
			return nil, err
		}
		return BoolVal{V: IsTruthy(rv)}, nil
	}

	lv, err := rt.evalExpr(e.Left, node, fnEnv, wiring)
	if err != nil {
		return nil, err
	}
	rv, err := rt.evalExpr(e.Right, node, fnEnv, wiring)
	if err != nil {
		return nil, err
	}

	switch e.Op {
	case token.EQ:
		return BoolVal{V: lv.Equal(rv)}, nil
	case token.NEQ:
		return BoolVal{V: !lv.Equal(rv)}, nil
	case token.LT, token.LTE, token.GT, token.GTE:
		cmp, err := compareNums(lv, rv)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Pos, err)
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
		return evalArith(lv, rv, token.PLUS, e.Pos)
	case token.MINUS, token.STAR, token.SLASH, token.PERCENT:
		return evalArith(lv, rv, e.Op, e.Pos)
	}
	return nil, fmt.Errorf("%s: unsupported binary operator %s", e.Pos, e.Op)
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
					return nil, fmt.Errorf("%s: division by zero", pos)
				}
				return IntVal{V: li.V / ri.V}, nil
			case token.PERCENT:
				if ri.V == 0 {
					return nil, fmt.Errorf("%s: modulo by zero", pos)
				}
				return IntVal{V: li.V % ri.V}, nil
			}
		}
	}

	lf, ok1 := toFloat(lv)
	rf, ok2 := toFloat(rv)
	if !ok1 || !ok2 {
		return nil, fmt.Errorf("%s: operator %s unsupported for %s and %s", pos, op, lv.TypeName(), rv.TypeName())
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
			return nil, fmt.Errorf("%s: division by zero", pos)
		}
		return FloatVal{V: lf / rf}, nil
	default:
		return nil, fmt.Errorf("%s: operator %s requires Int operands", pos, op)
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
