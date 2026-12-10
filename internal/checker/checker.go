package checker

import (
	"fmt"
	"sort"
	"strings"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
	"github.com/JDK8u341/soli/std"
)

// Error represents a static effect, purity, or semantic check failure.
type Error struct {
	Pos token.Pos
	Msg string
}

func (e Error) Error() string {
	return fmt.Sprintf("%s: %s", e.Pos, e.Msg)
}

// Errors aggregates all static errors found in a Program.
type Errors []Error

func (es Errors) Error() string {
	parts := make([]string, len(es))
	for i, e := range es {
		parts[i] = e.Error()
	}
	return strings.Join(parts, "\n")
}

// EffectSet represents a set of named effect types.
type EffectSet map[string]bool

func newEffectSet(names ...string) EffectSet {
	s := make(EffectSet, len(names))
	for _, n := range names {
		s[n] = true
	}
	return s
}

func cloneEffectSet(in EffectSet) EffectSet {
	out := make(EffectSet, len(in))
	for k, v := range in {
		if v {
			out[k] = true
		}
	}
	return out
}

func unionEffectSet(a, b EffectSet) EffectSet {
	out := cloneEffectSet(a)
	for k, v := range b {
		if v {
			out[k] = true
		}
	}
	return out
}

func missingEffects(need, have EffectSet) []string {
	var miss []string
	for k, v := range need {
		if v && !have[k] {
			miss = append(miss, k)
		}
	}
	sort.Strings(miss)
	return miss
}

// BuiltinEffectTypes lists all built-in host/language effect type names.
var BuiltinEffectTypes = map[string]bool{
	"IO":    true,
	"FS":    true,
	"Env":   true,
	"Clock": true,
	"Sys":   true,
	"State": true,
	"ST":    true,
}

// BuiltinEffectDefs maps host-provided effect def names to their exact effect sets.
var BuiltinEffectDefs = map[string]EffectSet{
	"io":    {"IO": true},
	"fs":    {"FS": true},
	"env":   {"Env": true},
	"clock": {"Clock": true},
	"sys":   {"Sys": true},
	"st":    {"ST": true},
}

// BuiltinPures lists built-in pure defs.
var BuiltinPures = map[string]bool{
	// Conversions & introspection
	"to_str":   true,
	"to_int":   true,
	"to_float": true,
	"to_bool":  true,
	"type_of":  true,
	"is_nil":   true,

	// Collections & HOFs
	"concat":     true,
	"len":        true,
	"range":      true,
	"repeat":     true,
	"map":        true,
	"filter":     true,
	"flat_map":   true,
	"fold":       true,
	"fold_right": true,
	"partition":  true,
	"zip":        true,
	"zip_with":   true,
	"any":        true,
	"all":        true,
	"find":       true,
	"count":      true,
	"take":       true,
	"drop":       true,
	"take_while": true,
	"drop_while": true,
	"reverse":    true,
	"sort_by":    true,
	"group_by":   true,
	"chunk":      true,
	"sum":        true,
	"product":    true,

	// Math primitives
	"abs":   true,
	"min":   true,
	"max":   true,
	"clamp": true,
	"pow":   true,
	"sqrt":  true,
	"floor": true,
	"ceil":  true,
	"round": true,

	// Functional & assertions
	"id":      true,
	"const":   true,
	"compose": true,
	"assert":  true,
	"panic":   true,

	// Bytes constructors & safe parsers
	"bytes_empty":     true,
	"bytes_from_str":  true,
	"bytes_from_list": true,
	"bytes_repeat":    true,
	"bytes_concat":    true,
	"parse_int":       true,
	"parse_float":     true,
}

type bindingInfo struct {
	effects EffectSet
	isState bool
}

type effectTypeInfo struct {
	decl *ast.EffectDecl
	ops  map[string]int // op name -> param count
}

type checker struct {
	topDefs     map[string]*ast.DefDecl
	defEffects  map[string]EffectSet
	effectDecls map[string]*effectTypeInfo
	errs        Errors
}

// Check validates Soli's fine-grained typed effect system, algebraic effect handlers,
// `run_st` discharge boundaries, `memo` purity, and `entry` wiring invariants.
func Check(prog *ast.Program) error {
	stdDefs, err := std.LoadDefs()
	if err != nil {
		return err
	}

	c := &checker{
		topDefs:     make(map[string]*ast.DefDecl),
		defEffects:  make(map[string]EffectSet),
		effectDecls: make(map[string]*effectTypeInfo),
	}
	for k, effs := range BuiltinEffectDefs {
		c.defEffects[k] = cloneEffectSet(effs)
	}
	for k := range BuiltinPures {
		c.defEffects[k] = nil
	}

	// Pass 0: register user-declared algebraic effect types first.
	for _, decl := range prog.Decls {
		ed, ok := decl.(*ast.EffectDecl)
		if !ok {
			continue
		}
		if BuiltinEffectTypes[ed.Name] {
			c.addErr(ed.Pos, "cannot redefine built-in effect type %q", ed.Name)
			continue
		}
		if _, dup := c.effectDecls[ed.Name]; dup {
			c.addErr(ed.Pos, "duplicate effect type %q", ed.Name)
			continue
		}
		ops := make(map[string]int, len(ed.Ops))
		for _, op := range ed.Ops {
			if _, dup := ops[op.Name]; dup {
				c.addErr(op.Pos, "duplicate operation %q in effect %q", op.Name, ed.Name)
				continue
			}
			ops[op.Name] = len(op.Params)
		}
		c.effectDecls[ed.Name] = &effectTypeInfo{decl: ed, ops: ops}
	}

	// Pass 1: preload embedded stdlib defs before user defs.
	stdSeen := make(map[string]bool, len(stdDefs))
	for _, d := range stdDefs {
		if stdSeen[d.Name] {
			c.addErr(d.Pos, "duplicate stdlib def %q", d.Name)
			continue
		}
		if _, exists := BuiltinEffectDefs[d.Name]; exists {
			c.addErr(d.Pos, "stdlib cannot redefine built-in effect def %q", d.Name)
			continue
		}
		stdSeen[d.Name] = true
		c.topDefs[d.Name] = d
		c.defEffects[d.Name] = c.validateDefEffects(d)
	}
	for _, d := range stdDefs {
		c.checkDef(d, nil, nil, nil)
	}

	// Pass 2: register user top-level defs and entries.
	userDefs := make(map[string]bool)
	entries := make(map[string]bool)
	for _, decl := range prog.Decls {
		switch d := decl.(type) {
		case *ast.DefDecl:
			if userDefs[d.Name] {
				c.addErr(d.Pos, "duplicate top-level def %q", d.Name)
				continue
			}
			if _, exists := BuiltinEffectDefs[d.Name]; exists {
				c.addErr(d.Pos, "cannot redefine built-in effect def %q", d.Name)
				continue
			}
			userDefs[d.Name] = true
			c.topDefs[d.Name] = d
			c.defEffects[d.Name] = c.validateDefEffects(d)
		case *ast.EntryDecl:
			if entries[d.Name] {
				c.addErr(d.Pos, "duplicate entry %q", d.Name)
			}
			entries[d.Name] = true
		}
	}

	// Pass 3: check all user defs and entries.
	for _, decl := range prog.Decls {
		switch d := decl.(type) {
		case *ast.DefDecl:
			c.checkDef(d, nil, nil, nil)
		case *ast.EntryDecl:
			c.checkEntry(d)
		}
	}

	if len(c.errs) > 0 {
		return c.errs
	}
	return nil
}

func (c *checker) addErr(pos token.Pos, format string, args ...any) {
	c.errs = append(c.errs, Error{Pos: pos, Msg: fmt.Sprintf(format, args...)})
}

func (c *checker) isKnownEffectType(name string) bool {
	if BuiltinEffectTypes[name] {
		return true
	}
	_, ok := c.effectDecls[name]
	return ok
}

func (c *checker) validateDefEffects(d *ast.DefDecl) EffectSet {
	if d.IsMemo && d.HasEffects() {
		c.addErr(d.Pos, "memo def %q cannot declare effects (only pure defs may be globally memoized)", d.Name)
	}
	if !d.HasEffects() {
		return nil
	}
	effs := make(EffectSet, len(d.Effects))
	for _, name := range d.Effects {
		if !c.isKnownEffectType(name) {
			c.addErr(d.Pos, "unknown effect type %q on def %q", name, d.Name)
			continue
		}
		if effs[name] {
			c.addErr(d.Pos, "duplicate effect type %q on def %q", name, d.Name)
			continue
		}
		effs[name] = true
	}
	return effs
}

func (c *checker) checkDef(d *ast.DefDecl, outerEnv map[string]bindingInfo, outerStates map[string]bool, parentEffects EffectSet) {
	defEffs := c.validateDefEffects(d)
	// For nested defs, ensure nested def effects are subset of parent def effects so accessing
	// a member on a pure def can never leak unhandled effects.
	if parentEffects != nil || outerEnv != nil {
		if miss := missingEffects(defEffs, parentEffects); len(miss) > 0 {
			c.addErr(d.Pos, "nested def %q declares effect(s) [%s] not present on enclosing def", d.Name, strings.Join(miss, ", "))
		}
	}

	activeEffects := cloneEffectSet(defEffs)
	env := copyEnv(outerEnv)
	states := copySet(outerStates)
	env["self"] = bindingInfo{effects: defEffs}

	// Params (always pure values)
	seenParams := make(map[string]bool)
	for _, p := range d.Params {
		if seenParams[p] {
			c.addErr(d.Pos, "duplicate parameter %q in def %q", p, d.Name)
		}
		seenParams[p] = true
		env[p] = bindingInfo{}
	}

	// Build environment for checking `using` headers that knows this def's states and nested defs.
	usingEnv := copyEnv(env)
	for _, m := range d.Members {
		switch mem := m.(type) {
		case *ast.StateDecl:
			if !seenParams[mem.Name] {
				usingEnv[mem.Name] = bindingInfo{effects: newEffectSet("State"), isState: true}
			}
		case *ast.DefDecl:
			if !seenParams[mem.Name] {
				usingEnv[mem.Name] = bindingInfo{effects: newEffectSet(mem.Effects...)}
			}
		}
	}

	// Usings: check expressions under activeEffects, then bind slots with their inferred effect sets.
	seenSlots := make(map[string]bool)
	for _, u := range d.Usings {
		c.checkExpr(u.Expr, d, usingEnv, states, activeEffects)
		slotEffs := c.exprEffects(u.Expr, usingEnv)
		for _, name := range u.Names {
			if seenSlots[name] {
				c.addErr(u.Pos, "duplicate using binding %q in def %q", name, d.Name)
			}
			seenSlots[name] = true
			env[name] = bindingInfo{effects: slotEffs}
			usingEnv[name] = bindingInfo{effects: slotEffs}
		}
	}

	// Register states and nested defs first so sibling members can reference each other.
	seenStates := make(map[string]bool)
	for _, m := range d.Members {
		switch mem := m.(type) {
		case *ast.StateDecl:
			if !activeEffects["State"] {
				c.addErr(mem.Pos, "def %q cannot declare mutable state %q without `State` effect (annotate `effect[State] def %s`)", d.Name, mem.Name, d.Name)
			}
			if seenStates[mem.Name] {
				c.addErr(mem.Pos, "duplicate state %q in def %q", mem.Name, d.Name)
			}
			seenStates[mem.Name] = true
			states[mem.Name] = true
			env[mem.Name] = bindingInfo{effects: newEffectSet("State"), isState: true}
		case *ast.DefDecl:
			env[mem.Name] = bindingInfo{effects: newEffectSet(mem.Effects...)}
		}
	}

	// Validate member bodies.
	seenFns := make(map[string]bool)
	for _, m := range d.Members {
		switch mem := m.(type) {
		case *ast.StateDecl:
			c.checkExpr(mem.Init, d, env, states, activeEffects)
		case *ast.DefDecl:
			c.checkDef(mem, env, states, defEffs)
		case *ast.FnDecl:
			key := mem.Name
			if mem.IsDefault {
				key = ":"
			}
			if seenFns[key] {
				c.addErr(mem.Pos, "duplicate fn %q in def %q", key, d.Name)
			}
			seenFns[key] = true
			fnEnv := copyEnv(env)
			for _, p := range mem.Params {
				fnEnv[p] = bindingInfo{}
			}
			c.checkBlock(mem.Body, d, fnEnv, states, activeEffects)
		}
	}
}

func (c *checker) checkEntry(e *ast.EntryDecl) {
	targetDef, ok := c.topDefs[e.Target]
	if !ok {
		c.addErr(e.Pos, "entry %q references unknown def %q", e.Name, e.Target)
	}
	var targetEffs EffectSet
	if targetDef != nil {
		targetEffs = c.defEffects[targetDef.Name]
		for eff := range targetEffs {
			if !BuiltinEffectTypes[eff] {
				c.addErr(e.Pos, "entry %q target def %q has unhandled algebraic effect %q (must be handled with `handle`)", e.Name, e.Target, eff)
			}
		}
	}

	seen := make(map[string]bool)
	for _, w := range e.Wiring {
		if seen[w.Key] {
			c.addErr(w.Pos, "duplicate wiring key %q in entry %q", w.Key, e.Name)
		}
		seen[w.Key] = true

		valEffs := c.exprEffects(w.Value, nil)
		keyEffs := c.defEffects[w.Key]

		for eff := range valEffs {
			if !BuiltinEffectTypes[eff] {
				c.addErr(w.Pos, "entry %q wiring %q uses unhandled algebraic effect %q", e.Name, w.Key, eff)
			}
		}

		valHasEff := len(valEffs) > 0
		keyHasEff := len(keyEffs) > 0
		targetPure := targetDef != nil && len(targetEffs) == 0

		if valHasEff {
			if targetPure {
				c.addErr(w.Pos, "entry %q cannot wire effect %q into pure target def %q (explicit effect boundary violation)", e.Name, w.Key, e.Target)
			} else if !keyHasEff {
				c.addErr(w.Pos, "entry %q cannot wire effect value to pure key %q (explicit effect boundary violation)", e.Name, w.Key)
			}
		} else if keyHasEff && targetPure {
			c.addErr(w.Pos, "entry %q cannot wire effect key %q into pure target def %q (explicit effect boundary violation)", e.Name, w.Key, e.Target)
		}
	}
}

func (c *checker) checkBlock(blk *ast.Block, owner *ast.DefDecl, env map[string]bindingInfo, states map[string]bool, activeEffects EffectSet) {
	if blk == nil {
		return
	}
	blockEnv := copyEnv(env)
	for _, st := range blk.Stmts {
		switch s := st.(type) {
		case *ast.ReturnStmt:
			if s.Value != nil {
				c.checkExpr(s.Value, owner, blockEnv, states, activeEffects)
			}
		case *ast.LetStmt:
			c.checkExpr(s.Value, owner, blockEnv, states, activeEffects)
			// Note: once `s.Value` is checked in activeEffects, the bound immutable value
			// itself only carries effects if it aliases an effectful def/node reference.
			blockEnv[s.Name] = bindingInfo{effects: c.valRefEffects(s.Value, blockEnv)}
		case *ast.AssignStmt:
			if !activeEffects["State"] {
				c.addErr(s.Pos, "def %q cannot perform state assignment to %q without `State` effect", owner.Name, s.Target)
			} else if !states[s.Target] {
				c.addErr(s.Pos, "assignment target %q is not a declared `state` in def %q", s.Target, owner.Name)
			}
			c.checkExpr(s.Value, owner, blockEnv, states, activeEffects)
		case *ast.ExprStmt:
			c.checkExpr(s.Expr, owner, blockEnv, states, activeEffects)
		}
	}
}

func (c *checker) checkExpr(expr ast.Expr, owner *ast.DefDecl, env map[string]bindingInfo, states map[string]bool, activeEffects EffectSet) {
	if expr == nil {
		return
	}
	switch e := expr.(type) {
	case *ast.Ident:
		var need EffectSet
		if info, inEnv := env[e.Name]; inEnv {
			if info.isState && !activeEffects["State"] {
				c.addErr(e.Pos, "def %q cannot read mutable state %q without `State` effect (explicit effect boundary violation)", owner.Name, e.Name)
				return
			}
			need = info.effects
		} else if effs, exists := c.defEffects[e.Name]; exists {
			need = effs
		}
		if miss := missingEffects(need, activeEffects); len(miss) > 0 {
			c.addErr(e.Pos, "def %q cannot depend on %q: missing effect(s) [%s] (explicit effect boundary violation)", owner.Name, e.Name, strings.Join(miss, ", "))
		}

	case *ast.PerformExpr:
		ed, ok := c.effectDecls[e.Effect]
		if !ok {
			if BuiltinEffectTypes[e.Effect] {
				c.addErr(e.Pos, "built-in effect %q has no algebraic `perform` operations (use its host def)", e.Effect)
			} else {
				c.addErr(e.Pos, "unknown effect type %q in `perform %s:%s`", e.Effect, e.Effect, e.Op)
			}
		} else {
			arity, opOK := ed.ops[e.Op]
			if !opOK {
				c.addErr(e.Pos, "effect %q has no operation %q", e.Effect, e.Op)
			} else if len(e.Args) != arity {
				c.addErr(e.Pos, "perform %s:%s expects %d argument(s), got %d", e.Effect, e.Op, arity, len(e.Args))
			}
			if !activeEffects[e.Effect] {
				c.addErr(e.Pos, "def %q cannot perform %s:%s: missing effect %q (annotate `effect[%s] def` or handle it)", owner.Name, e.Effect, e.Op, e.Effect, e.Effect)
			}
		}
		for _, a := range e.Args {
			c.checkExpr(a, owner, env, states, activeEffects)
		}

	case *ast.HandleExpr:
		handled := make(EffectSet)
		covered := make(map[string]map[string]bool)
		for _, arm := range e.Arms {
			ed, ok := c.effectDecls[arm.Effect]
			if !ok {
				if BuiltinEffectTypes[arm.Effect] {
					c.addErr(arm.Pos, "cannot algebraically handle built-in host effect %q (use `run_st` for ST or `entry` wiring for host effects)", arm.Effect)
				} else {
					c.addErr(arm.Pos, "unknown effect type %q in `handle`", arm.Effect)
				}
				continue
			}
			arity, opOK := ed.ops[arm.Op]
			if !opOK {
				c.addErr(arm.Pos, "effect %q has no operation %q", arm.Effect, arm.Op)
				continue
			}
			if len(arm.Params) != arity {
				c.addErr(arm.Pos, "handler arm %s:%s expects %d parameter(s), got %d", arm.Effect, arm.Op, arity, len(arm.Params))
			}
			if covered[arm.Effect] == nil {
				covered[arm.Effect] = make(map[string]bool)
			}
			if covered[arm.Effect][arm.Op] {
				c.addErr(arm.Pos, "duplicate handler arm for %s:%s", arm.Effect, arm.Op)
			}
			covered[arm.Effect][arm.Op] = true
			handled[arm.Effect] = true

			// Deep handler: arm body executes in OUTER activeEffects!
			armEnv := copyEnv(env)
			armEnv["resume"] = bindingInfo{}
			for _, p := range arm.Params {
				armEnv[p] = bindingInfo{}
			}
			if blk, isBlk := arm.Body.(*ast.Block); isBlk {
				c.checkBlock(blk, owner, armEnv, states, activeEffects)
			} else {
				c.checkExpr(arm.Body, owner, armEnv, states, activeEffects)
			}
		}

		// Exhaustiveness check for every handled effect type.
		for effName := range handled {
			ed := c.effectDecls[effName]
			for opName := range ed.ops {
				if !covered[effName][opName] {
					c.addErr(e.Pos, "handle for effect %q is missing operation %q", effName, opName)
				}
			}
		}

		// Optional return clause runs in outer activeEffects.
		if e.ReturnBody != nil {
			retEnv := copyEnv(env)
			retEnv[e.ReturnVar] = bindingInfo{}
			if blk, isBlk := e.ReturnBody.(*ast.Block); isBlk {
				c.checkBlock(blk, owner, retEnv, states, activeEffects)
			} else {
				c.checkExpr(e.ReturnBody, owner, retEnv, states, activeEffects)
			}
		}

		// Body runs with handled effects discharged (added to activeEffects).
		bodyEffects := unionEffectSet(activeEffects, handled)
		c.checkBlock(e.Body, owner, env, states, bodyEffects)

	case *ast.RunSTExpr:
		stEffects := unionEffectSet(activeEffects, newEffectSet("ST"))
		c.checkBlock(e.Body, owner, env, states, stEffects)

	case *ast.Block:
		c.checkBlock(e, owner, env, states, activeEffects)
	case *ast.InterpStr:
		for _, part := range e.Parts {
			if part.Expr != nil {
				c.checkExpr(part.Expr, owner, env, states, activeEffects)
			}
		}
	case *ast.ListLit:
		for _, el := range e.Elems {
			c.checkExpr(el, owner, env, states, activeEffects)
		}
	case *ast.TupleLit:
		for _, el := range e.Elems {
			c.checkExpr(el, owner, env, states, activeEffects)
		}
	case *ast.RecordLit:
		for _, f := range e.Fields {
			c.checkExpr(f.Value, owner, env, states, activeEffects)
		}
	case *ast.RecordUpdate:
		c.checkExpr(e.Base, owner, env, states, activeEffects)
		for _, f := range e.Fields {
			c.checkExpr(f.Value, owner, env, states, activeEffects)
		}
	case *ast.UnaryExpr:
		c.checkExpr(e.Right, owner, env, states, activeEffects)
	case *ast.BinaryExpr:
		c.checkExpr(e.Left, owner, env, states, activeEffects)
		c.checkExpr(e.Right, owner, env, states, activeEffects)
	case *ast.PipeExpr:
		c.checkExpr(e.Left, owner, env, states, activeEffects)
		c.checkExpr(e.Right, owner, env, states, activeEffects)
	case *ast.NewExpr:
		c.checkExpr(e.Expr, owner, env, states, activeEffects)
	case *ast.IfExpr:
		c.checkExpr(e.Cond, owner, env, states, activeEffects)
		c.checkBlock(e.Then, owner, env, states, activeEffects)
		if e.Else != nil {
			switch el := e.Else.(type) {
			case *ast.Block:
				c.checkBlock(el, owner, env, states, activeEffects)
			default:
				c.checkExpr(el, owner, env, states, activeEffects)
			}
		}
	case *ast.CallExpr:
		c.checkExpr(e.Callee, owner, env, states, activeEffects)
		for _, a := range e.Args {
			c.checkExpr(a, owner, env, states, activeEffects)
		}
	case *ast.FieldExpr:
		c.checkExpr(e.Object, owner, env, states, activeEffects)
	case *ast.TriggerExpr:
		c.checkExpr(e.Target, owner, env, states, activeEffects)
		for _, a := range e.Args {
			c.checkExpr(a, owner, env, states, activeEffects)
		}
	case *ast.MemberExpr:
		c.checkExpr(e.Target, owner, env, states, activeEffects)
		for _, a := range e.Args {
			c.checkExpr(a, owner, env, states, activeEffects)
		}
	}
}

// valRefEffects returns the effect set carried if `expr` produces an unforced node reference
// (e.g. `let x = io` or `let c = new counter`). Evaluating an effectful call like `let n = io:read_line():`
// produces a pure value `Str` (its effect was already checked at the `let` RHS!).
func (c *checker) valRefEffects(expr ast.Expr, env map[string]bindingInfo) EffectSet {
	switch e := expr.(type) {
	case *ast.Ident:
		if info, inEnv := env[e.Name]; inEnv {
			if info.isState {
				return nil // reading state produces a plain value
			}
			return cloneEffectSet(info.effects)
		}
		return cloneEffectSet(c.defEffects[e.Name])
	case *ast.NewExpr:
		return c.valRefEffects(e.Expr, env)
	case *ast.CallExpr:
		return c.valRefEffects(e.Callee, env)
	}
	return nil
}

// exprEffects computes the union of all effects referenced by `expr` (accounting for
// `handle` and `run_st` discharges). Used for `using` slot inference and `entry` wiring.
func (c *checker) exprEffects(expr ast.Expr, env map[string]bindingInfo) EffectSet {
	out := make(EffectSet)
	c.collectExprEffects(expr, env, out)
	if len(out) == 0 {
		return nil
	}
	return out
}

func (c *checker) collectExprEffects(expr ast.Expr, env map[string]bindingInfo, out EffectSet) {
	if expr == nil {
		return
	}
	switch e := expr.(type) {
	case *ast.Ident:
		if info, inEnv := env[e.Name]; inEnv {
			for k := range info.effects {
				out[k] = true
			}
			return
		}
		for k := range c.defEffects[e.Name] {
			out[k] = true
		}
	case *ast.PerformExpr:
		out[e.Effect] = true
		for _, a := range e.Args {
			c.collectExprEffects(a, env, out)
		}
	case *ast.HandleExpr:
		handled := make(EffectSet)
		for _, arm := range e.Arms {
			handled[arm.Effect] = true
			c.collectExprEffects(arm.Body, env, out)
		}
		if e.ReturnBody != nil {
			c.collectExprEffects(e.ReturnBody, env, out)
		}
		bodyOut := make(EffectSet)
		c.collectBlockEffects(e.Body, env, bodyOut)
		for k := range bodyOut {
			if !handled[k] {
				out[k] = true
			}
		}
	case *ast.RunSTExpr:
		bodyOut := make(EffectSet)
		c.collectBlockEffects(e.Body, env, bodyOut)
		for k := range bodyOut {
			if k != "ST" {
				out[k] = true
			}
		}
	case *ast.Block:
		c.collectBlockEffects(e, env, out)
	case *ast.InterpStr:
		for _, part := range e.Parts {
			c.collectExprEffects(part.Expr, env, out)
		}
	case *ast.ListLit:
		for _, el := range e.Elems {
			c.collectExprEffects(el, env, out)
		}
	case *ast.TupleLit:
		for _, el := range e.Elems {
			c.collectExprEffects(el, env, out)
		}
	case *ast.RecordLit:
		for _, f := range e.Fields {
			c.collectExprEffects(f.Value, env, out)
		}
	case *ast.RecordUpdate:
		c.collectExprEffects(e.Base, env, out)
		for _, f := range e.Fields {
			c.collectExprEffects(f.Value, env, out)
		}
	case *ast.UnaryExpr:
		c.collectExprEffects(e.Right, env, out)
	case *ast.BinaryExpr:
		c.collectExprEffects(e.Left, env, out)
		c.collectExprEffects(e.Right, env, out)
	case *ast.PipeExpr:
		c.collectExprEffects(e.Left, env, out)
		c.collectExprEffects(e.Right, env, out)
	case *ast.NewExpr:
		c.collectExprEffects(e.Expr, env, out)
	case *ast.IfExpr:
		c.collectExprEffects(e.Cond, env, out)
		c.collectBlockEffects(e.Then, env, out)
		c.collectExprEffects(e.Else, env, out)
	case *ast.CallExpr:
		c.collectExprEffects(e.Callee, env, out)
		for _, a := range e.Args {
			c.collectExprEffects(a, env, out)
		}
	case *ast.FieldExpr:
		c.collectExprEffects(e.Object, env, out)
	case *ast.TriggerExpr:
		c.collectExprEffects(e.Target, env, out)
		for _, a := range e.Args {
			c.collectExprEffects(a, env, out)
		}
	case *ast.MemberExpr:
		c.collectExprEffects(e.Target, env, out)
		for _, a := range e.Args {
			c.collectExprEffects(a, env, out)
		}
	}
}

func (c *checker) collectBlockEffects(blk *ast.Block, env map[string]bindingInfo, out EffectSet) {
	if blk == nil {
		return
	}
	for _, st := range blk.Stmts {
		switch s := st.(type) {
		case *ast.ReturnStmt:
			c.collectExprEffects(s.Value, env, out)
		case *ast.AssignStmt:
			out["State"] = true
			c.collectExprEffects(s.Value, env, out)
		case *ast.LetStmt:
			c.collectExprEffects(s.Value, env, out)
		case *ast.ExprStmt:
			c.collectExprEffects(s.Expr, env, out)
		}
	}
}

func copyEnv(in map[string]bindingInfo) map[string]bindingInfo {
	out := make(map[string]bindingInfo, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func copySet(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
