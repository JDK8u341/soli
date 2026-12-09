package checker

import (
	"fmt"
	"strings"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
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
	"io": true,
}

// BuiltinPures lists built-in pure defs.
var BuiltinPures = map[string]bool{
	"concat":    true,
	"filter":    true,
	"map":       true,
	"fold":      true,
	"partition": true,
	"to_str":    true,
	"range":     true,
	"len":       true,
	"abs":       true,
	"min":       true,
	"max":       true,
}

type checker struct {
	topDefs   map[string]*ast.DefDecl
	effectMap map[string]bool // top-level def name -> isEffect
	errs      Errors
}

// Check validates Soli's explicit effect membrane and basic static invariants.
func Check(prog *ast.Program) error {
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

	entries := make(map[string]bool)
	for _, decl := range prog.Decls {
		switch d := decl.(type) {
		case *ast.DefDecl:
			if _, exists := c.topDefs[d.Name]; exists {
				c.addErr(d.Pos, "duplicate top-level def %q", d.Name)
				continue
			}
			if _, exists := BuiltinEffects[d.Name]; exists {
				c.addErr(d.Pos, "cannot redefine built-in effect def %q", d.Name)
				continue
			}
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

func (c *checker) checkDef(d *ast.DefDecl, outerLocals map[string]bool, outerStates map[string]bool) {
	locals := copySet(outerLocals)
	states := copySet(outerStates)

	// Params
	seenParams := make(map[string]bool)
	for _, p := range d.Params {
		if seenParams[p] {
			c.addErr(d.Pos, "duplicate parameter %q in def %q", p, d.Name)
		}
		seenParams[p] = true
		locals[p] = true
	}

	// Usings: check expressions, then register bound names
	seenSlots := make(map[string]bool)
	for _, u := range d.Usings {
		c.checkExpr(u.Expr, d, locals, states)
		for _, name := range u.Names {
			if seenSlots[name] {
				c.addErr(u.Pos, "duplicate using binding %q in def %q", name, d.Name)
			}
			seenSlots[name] = true
			locals[name] = true
		}
	}

	// Register states and nested defs first so members can reference each other
	for _, m := range d.Members {
		switch mem := m.(type) {
		case *ast.StateDecl:
			if !d.IsEffect {
				c.addErr(mem.Pos, "pure def %q cannot declare mutable state %q (mark as `effect def`)", d.Name, mem.Name)
			}
			if states[mem.Name] && !outerStates[mem.Name] {
				c.addErr(mem.Pos, "duplicate state %q in def %q", mem.Name, d.Name)
			}
			states[mem.Name] = true
			locals[mem.Name] = true
		case *ast.DefDecl:
			if !d.IsEffect && mem.IsEffect {
				c.addErr(mem.Pos, "pure def %q cannot contain nested `effect def %s`", d.Name, mem.Name)
			}
			locals[mem.Name] = true
		}
	}

	// Validate member bodies
	seenFns := make(map[string]bool)
	for _, m := range d.Members {
		switch mem := m.(type) {
		case *ast.StateDecl:
			c.checkExpr(mem.Init, d, locals, states)
		case *ast.DefDecl:
			c.checkDef(mem, locals, states)
		case *ast.FnDecl:
			key := mem.Name
			if mem.IsDefault {
				key = ":"
			}
			if seenFns[key] {
				c.addErr(mem.Pos, "duplicate fn %q in def %q", key, d.Name)
			}
			seenFns[key] = true
			fnLocals := copySet(locals)
			for _, p := range mem.Params {
				fnLocals[p] = true
			}
			c.checkBlock(mem.Body, d, fnLocals, states)
		}
	}
}

func (c *checker) checkEntry(e *ast.EntryDecl) {
	if _, ok := c.topDefs[e.Target]; !ok {
		c.addErr(e.Pos, "entry %q references unknown def %q", e.Name, e.Target)
	}
	seen := make(map[string]bool)
	for _, w := range e.Wiring {
		if seen[w.Key] {
			c.addErr(w.Pos, "duplicate wiring key %q in entry %q", w.Key, e.Name)
		}
		seen[w.Key] = true
	}
}

func (c *checker) checkBlock(blk *ast.Block, owner *ast.DefDecl, locals map[string]bool, states map[string]bool) {
	if blk == nil {
		return
	}
	for _, st := range blk.Stmts {
		switch s := st.(type) {
		case *ast.ReturnStmt:
			if s.Value != nil {
				c.checkExpr(s.Value, owner, locals, states)
			}
		case *ast.AssignStmt:
			if !owner.IsEffect {
				c.addErr(s.Pos, "pure def %q cannot perform state assignment to %q", owner.Name, s.Target)
			} else if !states[s.Target] {
				c.addErr(s.Pos, "assignment target %q is not a declared `state` in effect def %q", s.Target, owner.Name)
			}
			c.checkExpr(s.Value, owner, locals, states)
		case *ast.ExprStmt:
			c.checkExpr(s.Expr, owner, locals, states)
		}
	}
}

func (c *checker) checkExpr(expr ast.Expr, owner *ast.DefDecl, locals map[string]bool, states map[string]bool) {
	if expr == nil {
		return
	}
	switch e := expr.(type) {
	case *ast.Ident:
		if !owner.IsEffect && !locals[e.Name] {
			if isEff, exists := c.effectMap[e.Name]; exists && isEff {
				c.addErr(e.Pos, "pure def %q cannot depend on effect def %q (explicit effect boundary violation)", owner.Name, e.Name)
			}
		}
	case *ast.InterpStr:
		for _, part := range e.Parts {
			if part.Expr != nil {
				c.checkExpr(part.Expr, owner, locals, states)
			}
		}
	case *ast.ListLit:
		for _, el := range e.Elems {
			c.checkExpr(el, owner, locals, states)
		}
	case *ast.TupleLit:
		for _, el := range e.Elems {
			c.checkExpr(el, owner, locals, states)
		}
	case *ast.RecordLit:
		for _, f := range e.Fields {
			c.checkExpr(f.Value, owner, locals, states)
		}
	case *ast.RecordUpdate:
		c.checkExpr(e.Base, owner, locals, states)
		for _, f := range e.Fields {
			c.checkExpr(f.Value, owner, locals, states)
		}
	case *ast.UnaryExpr:
		c.checkExpr(e.Right, owner, locals, states)
	case *ast.BinaryExpr:
		c.checkExpr(e.Left, owner, locals, states)
		c.checkExpr(e.Right, owner, locals, states)
	case *ast.PipeExpr:
		c.checkExpr(e.Left, owner, locals, states)
		c.checkExpr(e.Right, owner, locals, states)
	case *ast.NewExpr:
		c.checkExpr(e.Expr, owner, locals, states)
	case *ast.IfExpr:
		c.checkExpr(e.Cond, owner, locals, states)
		c.checkBlock(e.Then, owner, locals, states)
		if e.Else != nil {
			switch el := e.Else.(type) {
			case *ast.Block:
				c.checkBlock(el, owner, locals, states)
			default:
				c.checkExpr(el, owner, locals, states)
			}
		}
	case *ast.CallExpr:
		c.checkExpr(e.Callee, owner, locals, states)
		for _, a := range e.Args {
			c.checkExpr(a, owner, locals, states)
		}
	case *ast.FieldExpr:
		c.checkExpr(e.Object, owner, locals, states)
	case *ast.TriggerExpr:
		c.checkExpr(e.Target, owner, locals, states)
		for _, a := range e.Args {
			c.checkExpr(a, owner, locals, states)
		}
	case *ast.MemberExpr:
		c.checkExpr(e.Target, owner, locals, states)
		for _, a := range e.Args {
			c.checkExpr(a, owner, locals, states)
		}
	}
}

func copySet(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
