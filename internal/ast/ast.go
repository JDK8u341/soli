package ast

import "github.com/JDK8u341/soli/internal/token"

// Program is the root AST node of a Soli source file.
type Program struct {
	Decls []Decl
	// Sources maps loaded top-level declarations to their files. It is nil for Parse.
	Sources map[Decl]string
}

// Decl is a top-level declaration (ImportDecl, DefDecl, or EntryDecl).
type Decl interface {
	declNode()
	Position() token.Pos
}

// Expr is a pure expression node.
type Expr interface {
	exprNode()
	Position() token.Pos
}

// DefDecl represents `def Name(params [= defaults]?)(using ...)? ({ members... result? })?`.
type DefDecl struct {
	Pos           token.Pos
	Name          string
	Params        []string
	ParamDefaults []Expr // nil when no defaults; otherwise len == len(Params), nil entry means required
	Usings        []*UsingItem
	Members       []*DefDecl
	Result        Expr // optional trailing expression (anonymous lazy `using` output for `:`)
}

func (*DefDecl) declNode()             {}
func (d *DefDecl) Position() token.Pos { return d.Pos }

// UsingPattern represents a concrete binding target (`name` or `(n1, n2, ...)`).
type UsingPattern struct {
	Pos     token.Pos
	Names   []string
	IsTuple bool
}

// UsingTarget represents the RHS of `using ... -> ...`:
// either an unconditional Pattern leaf, or `Cond ? ThenTarget (: ElseTarget)?`.
type UsingTarget struct {
	Pos        token.Pos
	Cond       Expr          // nil if Pattern leaf
	Pattern    *UsingPattern // non-nil when Cond == nil
	ThenTarget *UsingTarget  // non-nil when Cond != nil
	ElseTarget *UsingTarget  // optional when Cond != nil (`cond?b` has nil ElseTarget)
}

// CollectNames appends all target variable names bound anywhere in t.
func (t *UsingTarget) CollectNames(out []string) []string {
	if t == nil {
		return out
	}
	if t.Pattern != nil {
		return append(out, t.Pattern.Names...)
	}
	out = t.ThenTarget.CollectNames(out)
	return t.ElseTarget.CollectNames(out)
}

// UsingItem represents `using expr -> target;?`.
type UsingItem struct {
	Pos    token.Pos
	Expr   Expr
	Target *UsingTarget
}

// TargetNames returns every slot name targeted by this using rule.
func (u *UsingItem) TargetNames() []string {
	if u == nil || u.Target == nil {
		return nil
	}
	return u.Target.CollectNames(nil)
}

// ImportDecl represents `import "rel/path.soli"`.
type ImportDecl struct {
	Pos  token.Pos
	Path string
}

func (*ImportDecl) declNode()             {}
func (i *ImportDecl) Position() token.Pos { return i.Pos }

// EntryDecl represents `entry name? expr`.
type EntryDecl struct {
	Pos  token.Pos
	Name string
	Expr Expr
}

func (*EntryDecl) declNode()             {}
func (e *EntryDecl) Position() token.Pos { return e.Pos }

// --- Expressions ---

type IntLit struct {
	Pos   token.Pos
	Value int64
}

func (*IntLit) exprNode()             {}
func (i *IntLit) Position() token.Pos { return i.Pos }

type FloatLit struct {
	Pos   token.Pos
	Value float64
}

func (*FloatLit) exprNode()             {}
func (f *FloatLit) Position() token.Pos { return f.Pos }

type BoolLit struct {
	Pos   token.Pos
	Value bool
}

func (*BoolLit) exprNode()             {}
func (b *BoolLit) Position() token.Pos { return b.Pos }

type StrLit struct {
	Pos   token.Pos
	Value string
}

func (*StrLit) exprNode()             {}
func (s *StrLit) Position() token.Pos { return s.Pos }

type NilLit struct {
	Pos token.Pos
}

func (*NilLit) exprNode()             {}
func (n *NilLit) Position() token.Pos { return n.Pos }

// InterpPart is either literal text (Expr == nil) or an embedded expression.
type InterpPart struct {
	Text string
	Expr Expr
}

// InterpStr represents an interpolated string like `"fib(40) = {ans:}"`.
type InterpStr struct {
	Pos   token.Pos
	Parts []InterpPart
}

func (*InterpStr) exprNode()             {}
func (s *InterpStr) Position() token.Pos { return s.Pos }

type Ident struct {
	Pos  token.Pos
	Name string
}

func (*Ident) exprNode()             {}
func (i *Ident) Position() token.Pos { return i.Pos }

type ListLit struct {
	Pos   token.Pos
	Elems []Expr
}

func (*ListLit) exprNode()             {}
func (l *ListLit) Position() token.Pos { return l.Pos }

type TupleLit struct {
	Pos   token.Pos
	Elems []Expr
}

func (*TupleLit) exprNode()             {}
func (t *TupleLit) Position() token.Pos { return t.Pos }

// NamedArg represents `name = expr` in a call or copy-update argument list.
type NamedArg struct {
	Pos   token.Pos
	Name  string
	Value Expr
}

type UnaryExpr struct {
	Pos   token.Pos
	Op    token.Type
	Right Expr
}

func (*UnaryExpr) exprNode()             {}
func (u *UnaryExpr) Position() token.Pos { return u.Pos }

type BinaryExpr struct {
	Pos   token.Pos
	Left  Expr
	Op    token.Type
	Right Expr
}

func (*BinaryExpr) exprNode()             {}
func (b *BinaryExpr) Position() token.Pos { return b.Pos }

// PipeExpr represents `Left |> Right`, passing Left as the first argument to Right and triggering `:`.
type PipeExpr struct {
	Pos   token.Pos
	Left  Expr
	Right Expr
}

func (*PipeExpr) exprNode()             {}
func (p *PipeExpr) Position() token.Pos { return p.Pos }

// TernaryExpr represents right-associative conditional `Cond ? Then : Else`.
type TernaryExpr struct {
	Pos  token.Pos
	Cond Expr
	Then Expr
	Else Expr
}

func (*TernaryExpr) exprNode()             {}
func (t *TernaryExpr) Position() token.Pos { return t.Pos }

// CallExpr represents `Callee(Args..., NamedArgs...)` (def instantiation or Node copy-update).
type CallExpr struct {
	Pos       token.Pos
	Callee    Expr
	Args      []Expr
	NamedArgs []NamedArg
}

func (*CallExpr) exprNode()             {}
func (c *CallExpr) Position() token.Pos { return c.Pos }

// FieldExpr represents `Object.Field` (parameter field, lazy using slot, or nested def lookup).
type FieldExpr struct {
	Pos    token.Pos
	Object Expr
	Field  string
}

func (*FieldExpr) exprNode()             {}
func (f *FieldExpr) Position() token.Pos { return f.Pos }

// TriggerExpr represents `Target:` (0-arg `__getvalue__` trigger).
type TriggerExpr struct {
	Pos    token.Pos
	Target Expr
}

func (*TriggerExpr) exprNode()             {}
func (t *TriggerExpr) Position() token.Pos { return t.Pos }
