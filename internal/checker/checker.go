package checker

import (
	"fmt"
	"strings"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
	"github.com/JDK8u341/soli/std"
)

// Error represents a static semantic check failure.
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

// BuiltinPures lists built-in pure defs provided by the runtime.
var BuiltinPures = map[string]bool{
	// Conversions & introspection
	"to_str":   true,
	"to_int":   true,
	"to_float": true,
	"to_bool":  true,
	"type_of":  true,
	"is_nil":   true,
	"is":       true,

	// Built-in primitive modules (list & str are merged onto stdlib defs)
	"bytes":  true,
	"tuple":  true,
	"float":  true,
	"int":    true,
	"bits":   true,
	"iarray": true,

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

	// Safe numeric parsers
	"parse_int":   true,
	"parse_float": true,
}

type checker struct {
	topDefs map[string]*ast.DefDecl
	errs    Errors
}

// Check validates structural invariants on a pure Soli AST Program.
func Check(prog *ast.Program) error {
	stdDefs, err := std.LoadDefs()
	if err != nil {
		return err
	}

	c := &checker{
		topDefs: make(map[string]*ast.DefDecl),
	}

	// Pass 1: preload embedded stdlib defs before user defs.
	stdSeen := make(map[string]bool, len(stdDefs))
	for _, d := range stdDefs {
		if stdSeen[d.Name] {
			c.addErr(d.Pos, "duplicate stdlib def %q", d.Name)
			continue
		}
		if BuiltinPures[d.Name] {
			c.addErr(d.Pos, "stdlib cannot redefine built-in def %q", d.Name)
			continue
		}
		stdSeen[d.Name] = true
		c.topDefs[d.Name] = d
	}
	for _, d := range stdDefs {
		c.checkDef(d)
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
			if BuiltinPures[d.Name] {
				c.addErr(d.Pos, "cannot redefine built-in def %q", d.Name)
				continue
			}
			userDefs[d.Name] = true
			c.topDefs[d.Name] = d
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
			c.checkDef(d)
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

func (c *checker) checkDef(d *ast.DefDecl) {
	seenParams := make(map[string]bool, len(d.Params))
	for _, p := range d.Params {
		if seenParams[p] {
			c.addErr(d.Pos, "duplicate parameter %q in def %q", p, d.Name)
		}
		seenParams[p] = true
	}

	seenUncond := make(map[string]bool, len(d.Usings))
	seenAny := make(map[string]bool, len(d.Usings))
	for _, u := range d.Usings {
		c.checkExpr(u.Expr)
		c.checkUsingTarget(u.Target, d.Name, false, seenParams, seenUncond, seenAny)
	}

	seenNested := make(map[string]bool, len(d.Members))
	for _, mem := range d.Members {
		if seenNested[mem.Name] {
			c.addErr(mem.Pos, "duplicate nested def %q in def %q", mem.Name, d.Name)
		}
		if seenParams[mem.Name] {
			c.addErr(mem.Pos, "nested def %q conflicts with parameter %q in def %q", mem.Name, mem.Name, d.Name)
		}
		if seenAny[mem.Name] {
			c.addErr(mem.Pos, "nested def %q conflicts with using target %q in def %q", mem.Name, mem.Name, d.Name)
		}
		seenNested[mem.Name] = true
		c.checkDef(mem)
	}

	// Default parameter expressions are evaluated during construction before the node exists:
	// they may only reference preceding parameters and outer scope, never `self`, later/current params,
	// own `using` slots, or own nested defs.
	for i, p := range d.Params {
		if i < len(d.ParamDefaults) && d.ParamDefaults[i] != nil {
			c.checkExpr(d.ParamDefaults[i])
			forbidden := make(map[string]string, len(d.Params)-i+len(seenAny)+len(seenNested)+1)
			forbidden["self"] = fmt.Sprintf("cannot reference `self` in default value of parameter %q in def %q", p, d.Name)
			for j := i; j < len(d.Params); j++ {
				forbidden[d.Params[j]] = fmt.Sprintf("cannot reference parameter %q in default value of %q before initialization in def %q", d.Params[j], p, d.Name)
			}
			for name := range seenAny {
				forbidden[name] = fmt.Sprintf("cannot reference using slot %q in default value of parameter %q in def %q", name, p, d.Name)
			}
			for name := range seenNested {
				forbidden[name] = fmt.Sprintf("cannot reference nested def %q in default value of parameter %q in def %q", name, p, d.Name)
			}
			c.checkDefaultExpr(d.ParamDefaults[i], forbidden)
		}
	}

	if d.Result != nil {
		c.checkExpr(d.Result)
	}
}

func (c *checker) checkDefaultExpr(expr ast.Expr, forbidden map[string]string) {
	if expr == nil {
		return
	}
	switch e := expr.(type) {
	case *ast.Ident:
		if msg, bad := forbidden[e.Name]; bad {
			c.addErr(e.Pos, "%s", msg)
		}
	case *ast.InterpStr:
		for _, part := range e.Parts {
			if part.Expr != nil {
				c.checkDefaultExpr(part.Expr, forbidden)
			}
		}
	case *ast.ListLit:
		for _, el := range e.Elems {
			c.checkDefaultExpr(el, forbidden)
		}
	case *ast.TupleLit:
		for _, el := range e.Elems {
			c.checkDefaultExpr(el, forbidden)
		}
	case *ast.UnaryExpr:
		c.checkDefaultExpr(e.Right, forbidden)
	case *ast.BinaryExpr:
		c.checkDefaultExpr(e.Left, forbidden)
		c.checkDefaultExpr(e.Right, forbidden)
	case *ast.PipeExpr:
		c.checkDefaultExpr(e.Left, forbidden)
		c.checkDefaultExpr(e.Right, forbidden)
	case *ast.TernaryExpr:
		c.checkDefaultExpr(e.Cond, forbidden)
		c.checkDefaultExpr(e.Then, forbidden)
		c.checkDefaultExpr(e.Else, forbidden)
	case *ast.CallExpr:
		c.checkDefaultExpr(e.Callee, forbidden)
		for _, a := range e.Args {
			c.checkDefaultExpr(a, forbidden)
		}
		for _, na := range e.NamedArgs {
			c.checkDefaultExpr(na.Value, forbidden)
		}
	case *ast.FieldExpr:
		c.checkDefaultExpr(e.Object, forbidden)
	case *ast.TriggerExpr:
		c.checkDefaultExpr(e.Target, forbidden)
	}
}

func (c *checker) checkUsingTarget(t *ast.UsingTarget, defName string, conditional bool, seenParams, seenUncond, seenAny map[string]bool) {
	if t == nil {
		return
	}
	if t.Cond != nil {
		c.checkExpr(t.Cond)
		c.checkUsingTarget(t.ThenTarget, defName, true, seenParams, seenUncond, seenAny)
		c.checkUsingTarget(t.ElseTarget, defName, true, seenParams, seenUncond, seenAny)
		return
	}
	if t.Pattern == nil {
		return
	}
	seenInPat := make(map[string]bool, len(t.Pattern.Names))
	for _, name := range t.Pattern.Names {
		if seenInPat[name] {
			c.addErr(t.Pattern.Pos, "duplicate name %q in tuple pattern in def %q", name, defName)
		}
		seenInPat[name] = true
		if seenParams[name] {
			c.addErr(t.Pattern.Pos, "using target %q conflicts with parameter %q in def %q", name, name, defName)
		}
		if conditional {
			if seenUncond[name] {
				c.addErr(t.Pattern.Pos, "using binding %q in def %q conflicts with an unconditional binding", name, defName)
			}
			seenAny[name] = true
		} else {
			if seenAny[name] {
				c.addErr(t.Pattern.Pos, "duplicate using binding %q in def %q", name, defName)
			}
			seenAny[name] = true
			seenUncond[name] = true
		}
	}
}

func (c *checker) checkEntry(e *ast.EntryDecl) {
	c.checkExpr(e.Expr)
}

func (c *checker) checkExpr(expr ast.Expr) {
	if expr == nil {
		return
	}
	switch e := expr.(type) {
	case *ast.InterpStr:
		for _, part := range e.Parts {
			if part.Expr != nil {
				c.checkExpr(part.Expr)
			}
		}
	case *ast.ListLit:
		for _, el := range e.Elems {
			c.checkExpr(el)
		}
	case *ast.TupleLit:
		for _, el := range e.Elems {
			c.checkExpr(el)
		}
	case *ast.UnaryExpr:
		c.checkExpr(e.Right)
	case *ast.BinaryExpr:
		c.checkExpr(e.Left)
		c.checkExpr(e.Right)
	case *ast.PipeExpr:
		c.checkExpr(e.Left)
		c.checkExpr(e.Right)
	case *ast.TernaryExpr:
		c.checkExpr(e.Cond)
		c.checkExpr(e.Then)
		c.checkExpr(e.Else)
	case *ast.CallExpr:
		c.checkExpr(e.Callee)
		for _, a := range e.Args {
			c.checkExpr(a)
		}
		c.checkNamedArgs(e.NamedArgs)
	case *ast.FieldExpr:
		c.checkExpr(e.Object)
	case *ast.TriggerExpr:
		c.checkExpr(e.Target)
	}
}

func (c *checker) checkNamedArgs(named []ast.NamedArg) {
	if len(named) == 0 {
		return
	}
	seen := make(map[string]bool, len(named))
	for _, na := range named {
		if seen[na.Name] {
			c.addErr(na.Pos, "duplicate named argument %q", na.Name)
		}
		seen[na.Name] = true
		c.checkExpr(na.Value)
	}
}
