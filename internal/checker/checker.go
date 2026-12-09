package checker

import (
	"fmt"
	"strings"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
	"github.com/JDK8u341/soli/std"
)

// Error represents a static purity or semantic check failure.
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

// BuiltinEffects lists host-provided effect defs.
var BuiltinEffects = map[string]bool{
	"io":    true,
	"clock": true,
	"env":   true,
	"fs":    true,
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
}

type bindingKind uint8

const (
	bindPure bindingKind = iota + 1
	bindState
	bindEffect
)

type checker struct {
	topDefs   map[string]*ast.DefDecl
	effectMap map[string]bool // top-level def name -> isEffect
	errs      Errors
}

// Check validates Soli's explicit effect membrane and basic static invariants.
func Check(prog *ast.Program) error {
	stdDefs, err := std.LoadDefs()
	if err != nil {
		return err
	}

	c := &checker{
		topDefs:   make(map[string]*ast.DefDecl),
		effectMap: make(map[string]bool),
	}
	for k := range BuiltinEffects {
		c.effectMap[k] = true
	}
	for k := range BuiltinPures {
		c.effectMap[k] = false
	}

	// Preload embedded stdlib defs before user defs and statically check stdlib purity.
	stdSeen := make(map[string]bool, len(stdDefs))
	for _, d := range stdDefs {
		if stdSeen[d.Name] {
			c.addErr(d.Pos, "duplicate stdlib def %q", d.Name)
			continue
		}
		if _, exists := BuiltinEffects[d.Name]; exists {
			c.addErr(d.Pos, "stdlib cannot redefine built-in effect def %q", d.Name)
			continue
		}
		stdSeen[d.Name] = true
		c.topDefs[d.Name] = d
		c.effectMap[d.Name] = d.IsEffect
	}
	for _, d := range stdDefs {
		c.checkDef(d, nil, nil)
	}

	userDefs := make(map[string]bool)
	entries := make(map[string]bool)
	for _, decl := range prog.Decls {
		switch d := decl.(type) {
		case *ast.DefDecl:
			if userDefs[d.Name] {
				c.addErr(d.Pos, "duplicate top-level def %q", d.Name)
				continue
			}
			if _, exists := BuiltinEffects[d.Name]; exists {
				c.addErr(d.Pos, "cannot redefine built-in effect def %q", d.Name)
				continue
			}
			userDefs[d.Name] = true
			c.topDefs[d.Name] = d
			c.effectMap[d.Name] = d.IsEffect
		case *ast.EntryDecl:
			if entries[d.Name] {
				c.addErr(d.Pos, "duplicate entry %q", d.Name)
			}
			entries[d.Name] = true
		}
	}

	for _, decl := range prog.Decls {
		switch d := decl.(type) {
		case *ast.DefDecl:
			c.checkDef(d, nil, nil)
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

func (c *checker) checkDef(d *ast.DefDecl, outerEnv map[string]bindingKind, outerStates map[string]bool) {
	env := copyEnv(outerEnv)
	states := copySet(outerStates)
	if d.IsEffect {
		env["self"] = bindEffect
	} else {
		env["self"] = bindPure
	}

	// Params
	seenParams := make(map[string]bool)
	for _, p := range d.Params {
		if seenParams[p] {
			c.addErr(d.Pos, "duplicate parameter %q in def %q", p, d.Name)
		}
		seenParams[p] = true
		env[p] = bindPure
	}

	// Build an environment for checking `using` headers that also knows about
	// this def's own `state` and nested `def` declarations (unless shadowed by params).
	usingEnv := copyEnv(env)
	for _, m := range d.Members {
		switch mem := m.(type) {
		case *ast.StateDecl:
			if !seenParams[mem.Name] {
				usingEnv[mem.Name] = bindState
			}
		case *ast.DefDecl:
			if !seenParams[mem.Name] {
				if mem.IsEffect {
					usingEnv[mem.Name] = bindEffect
				} else {
					usingEnv[mem.Name] = bindPure
				}
			}
		}
	}

	// Usings: check expressions, then register bound names with their purity/effect kind.
	seenSlots := make(map[string]bool)
	for _, u := range d.Usings {
		c.checkExpr(u.Expr, d, usingEnv, states)
		kind := bindPure
		if c.exprUsesEffectOrState(u.Expr, usingEnv) {
			kind = bindEffect
		}
		for _, name := range u.Names {
			if seenSlots[name] {
				c.addErr(u.Pos, "duplicate using binding %q in def %q", name, d.Name)
			}
			seenSlots[name] = true
			env[name] = kind
			usingEnv[name] = kind
		}
	}

	// Register states and nested defs first so members can reference each other.
	seenStates := make(map[string]bool)
	for _, m := range d.Members {
		switch mem := m.(type) {
		case *ast.StateDecl:
			if !d.IsEffect {
				c.addErr(mem.Pos, "pure def %q cannot declare mutable state %q (mark as `effect def`)", d.Name, mem.Name)
			}
			if seenStates[mem.Name] {
				c.addErr(mem.Pos, "duplicate state %q in def %q", mem.Name, d.Name)
			}
			seenStates[mem.Name] = true
			states[mem.Name] = true
			env[mem.Name] = bindState
		case *ast.DefDecl:
			if !d.IsEffect && mem.IsEffect {
				c.addErr(mem.Pos, "pure def %q cannot contain nested `effect def %s`", d.Name, mem.Name)
			}
			if mem.IsEffect {
				env[mem.Name] = bindEffect
			} else {
				env[mem.Name] = bindPure
			}
		}
	}

	// Validate member bodies
	seenFns := make(map[string]bool)
	for _, m := range d.Members {
		switch mem := m.(type) {
		case *ast.StateDecl:
			c.checkExpr(mem.Init, d, env, states)
		case *ast.DefDecl:
			c.checkDef(mem, env, states)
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
				fnEnv[p] = bindPure
			}
			c.checkBlock(mem.Body, d, fnEnv, states)
		}
	}
}

func (c *checker) checkEntry(e *ast.EntryDecl) {
	targetDef, ok := c.topDefs[e.Target]
	if !ok {
		c.addErr(e.Pos, "entry %q references unknown def %q", e.Name, e.Target)
	}
	seen := make(map[string]bool)
	for _, w := range e.Wiring {
		if seen[w.Key] {
			c.addErr(w.Pos, "duplicate wiring key %q in entry %q", w.Key, e.Name)
		}
		seen[w.Key] = true

		valIsEffect := c.exprUsesEffectOrState(w.Value, nil)
		keyIsEffect := c.effectMap[w.Key]
		if valIsEffect {
			if targetDef != nil && !targetDef.IsEffect {
				c.addErr(w.Pos, "entry %q cannot wire effect %q into pure target def %q (explicit effect boundary violation)", e.Name, w.Key, e.Target)
			} else if !keyIsEffect {
				c.addErr(w.Pos, "entry %q cannot wire effect value to non-effect key %q (explicit effect boundary violation)", e.Name, w.Key)
			}
		} else if keyIsEffect && targetDef != nil && !targetDef.IsEffect {
			c.addErr(w.Pos, "entry %q cannot wire effect key %q into pure target def %q (explicit effect boundary violation)", e.Name, w.Key, e.Target)
		}
	}
}

func (c *checker) checkBlock(blk *ast.Block, owner *ast.DefDecl, env map[string]bindingKind, states map[string]bool) {
	if blk == nil {
		return
	}
	for _, st := range blk.Stmts {
		switch s := st.(type) {
		case *ast.ReturnStmt:
			if s.Value != nil {
				c.checkExpr(s.Value, owner, env, states)
			}
		case *ast.AssignStmt:
			if !owner.IsEffect {
				c.addErr(s.Pos, "pure def %q cannot perform state assignment to %q", owner.Name, s.Target)
			} else if !states[s.Target] {
				c.addErr(s.Pos, "assignment target %q is not a declared `state` in effect def %q", s.Target, owner.Name)
			}
			c.checkExpr(s.Value, owner, env, states)
		case *ast.ExprStmt:
			c.checkExpr(s.Expr, owner, env, states)
		}
	}
}

func (c *checker) checkExpr(expr ast.Expr, owner *ast.DefDecl, env map[string]bindingKind, states map[string]bool) {
	if expr == nil {
		return
	}
	switch e := expr.(type) {
	case *ast.Ident:
		if !owner.IsEffect {
			if kind, inEnv := env[e.Name]; inEnv {
				switch kind {
				case bindState:
					c.addErr(e.Pos, "pure def %q cannot read mutable state %q (explicit effect boundary violation)", owner.Name, e.Name)
				case bindEffect:
					c.addErr(e.Pos, "pure def %q cannot depend on effectful binding %q (explicit effect boundary violation)", owner.Name, e.Name)
				}
			} else if isEff, exists := c.effectMap[e.Name]; exists && isEff {
				c.addErr(e.Pos, "pure def %q cannot depend on effect def %q (explicit effect boundary violation)", owner.Name, e.Name)
			}
		}
	case *ast.InterpStr:
		for _, part := range e.Parts {
			if part.Expr != nil {
				c.checkExpr(part.Expr, owner, env, states)
			}
		}
	case *ast.ListLit:
		for _, el := range e.Elems {
			c.checkExpr(el, owner, env, states)
		}
	case *ast.TupleLit:
		for _, el := range e.Elems {
			c.checkExpr(el, owner, env, states)
		}
	case *ast.RecordLit:
		for _, f := range e.Fields {
			c.checkExpr(f.Value, owner, env, states)
		}
	case *ast.RecordUpdate:
		c.checkExpr(e.Base, owner, env, states)
		for _, f := range e.Fields {
			c.checkExpr(f.Value, owner, env, states)
		}
	case *ast.UnaryExpr:
		c.checkExpr(e.Right, owner, env, states)
	case *ast.BinaryExpr:
		c.checkExpr(e.Left, owner, env, states)
		c.checkExpr(e.Right, owner, env, states)
	case *ast.PipeExpr:
		c.checkExpr(e.Left, owner, env, states)
		c.checkExpr(e.Right, owner, env, states)
	case *ast.NewExpr:
		c.checkExpr(e.Expr, owner, env, states)
	case *ast.IfExpr:
		c.checkExpr(e.Cond, owner, env, states)
		c.checkBlock(e.Then, owner, env, states)
		if e.Else != nil {
			switch el := e.Else.(type) {
			case *ast.Block:
				c.checkBlock(el, owner, env, states)
			default:
				c.checkExpr(el, owner, env, states)
			}
		}
	case *ast.CallExpr:
		c.checkExpr(e.Callee, owner, env, states)
		for _, a := range e.Args {
			c.checkExpr(a, owner, env, states)
		}
	case *ast.FieldExpr:
		c.checkExpr(e.Object, owner, env, states)
	case *ast.TriggerExpr:
		c.checkExpr(e.Target, owner, env, states)
		for _, a := range e.Args {
			c.checkExpr(a, owner, env, states)
		}
	case *ast.MemberExpr:
		c.checkExpr(e.Target, owner, env, states)
		for _, a := range e.Args {
			c.checkExpr(a, owner, env, states)
		}
	}
}

func (c *checker) exprUsesEffectOrState(expr ast.Expr, env map[string]bindingKind) bool {
	if expr == nil {
		return false
	}
	switch e := expr.(type) {
	case *ast.Ident:
		if kind, inEnv := env[e.Name]; inEnv {
			return kind == bindEffect || kind == bindState
		}
		return c.effectMap[e.Name]
	case *ast.InterpStr:
		for _, part := range e.Parts {
			if part.Expr != nil && c.exprUsesEffectOrState(part.Expr, env) {
				return true
			}
		}
	case *ast.ListLit:
		for _, el := range e.Elems {
			if c.exprUsesEffectOrState(el, env) {
				return true
			}
		}
	case *ast.TupleLit:
		for _, el := range e.Elems {
			if c.exprUsesEffectOrState(el, env) {
				return true
			}
		}
	case *ast.RecordLit:
		for _, f := range e.Fields {
			if c.exprUsesEffectOrState(f.Value, env) {
				return true
			}
		}
	case *ast.RecordUpdate:
		if c.exprUsesEffectOrState(e.Base, env) {
			return true
		}
		for _, f := range e.Fields {
			if c.exprUsesEffectOrState(f.Value, env) {
				return true
			}
		}
	case *ast.UnaryExpr:
		return c.exprUsesEffectOrState(e.Right, env)
	case *ast.BinaryExpr:
		return c.exprUsesEffectOrState(e.Left, env) || c.exprUsesEffectOrState(e.Right, env)
	case *ast.PipeExpr:
		return c.exprUsesEffectOrState(e.Left, env) || c.exprUsesEffectOrState(e.Right, env)
	case *ast.NewExpr:
		return c.exprUsesEffectOrState(e.Expr, env)
	case *ast.IfExpr:
		if c.exprUsesEffectOrState(e.Cond, env) || c.blockUsesEffectOrState(e.Then, env) {
			return true
		}
		if e.Else != nil {
			switch el := e.Else.(type) {
			case *ast.Block:
				return c.blockUsesEffectOrState(el, env)
			default:
				return c.exprUsesEffectOrState(el, env)
			}
		}
	case *ast.Block:
		return c.blockUsesEffectOrState(e, env)
	case *ast.CallExpr:
		if c.exprUsesEffectOrState(e.Callee, env) {
			return true
		}
		for _, a := range e.Args {
			if c.exprUsesEffectOrState(a, env) {
				return true
			}
		}
	case *ast.FieldExpr:
		return c.exprUsesEffectOrState(e.Object, env)
	case *ast.TriggerExpr:
		if c.exprUsesEffectOrState(e.Target, env) {
			return true
		}
		for _, a := range e.Args {
			if c.exprUsesEffectOrState(a, env) {
				return true
			}
		}
	case *ast.MemberExpr:
		if c.exprUsesEffectOrState(e.Target, env) {
			return true
		}
		for _, a := range e.Args {
			if c.exprUsesEffectOrState(a, env) {
				return true
			}
		}
	}
	return false
}

func (c *checker) blockUsesEffectOrState(blk *ast.Block, env map[string]bindingKind) bool {
	if blk == nil {
		return false
	}
	for _, st := range blk.Stmts {
		switch s := st.(type) {
		case *ast.ReturnStmt:
			if c.exprUsesEffectOrState(s.Value, env) {
				return true
			}
		case *ast.AssignStmt:
			return true
		case *ast.ExprStmt:
			if c.exprUsesEffectOrState(s.Expr, env) {
				return true
			}
		}
	}
	return false
}

func copyEnv(in map[string]bindingKind) map[string]bindingKind {
	out := make(map[string]bindingKind, len(in))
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
