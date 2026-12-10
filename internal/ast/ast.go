package ast

import "github.com/JDK8u341/soli/internal/token"

// Program is the root AST node of a Soli source file.
type Program struct {
	Decls []Decl
}

// Decl is a top-level declaration (DefDecl or EntryDecl).
type Decl interface {
	declNode()
	Position() token.Pos
}

// Member is a declaration inside a def body (DefDecl, FnDecl, or StateDecl).
type Member interface {
	memberNode()
	Position() token.Pos
}

// Stmt is a statement inside a block.
type Stmt interface {
	stmtNode()
	Position() token.Pos
}

// Expr is an expression node.
type Expr interface {
	exprNode()
	Position() token.Pos
}

// EffectOpDecl represents a single operation signature inside `effect Name { fn op(a, b) }`.
type EffectOpDecl struct {
	Pos    token.Pos
	Name   string
	Params []string
}

// EffectDecl represents a top-level algebraic effect type declaration:
// `effect Name { fn op(args...) ... }` or nominal `effect Name`.
type EffectDecl struct {
	Pos  token.Pos
	Name string
	Ops  []*EffectOpDecl
}

func (*EffectDecl) declNode()           {}
func (e *EffectDecl) Position() token.Pos { return e.Pos }

// DefDecl represents `(memo | effect[E1, E2])? def Name(params)(using ...) { members }`.
type DefDecl struct {
	Pos     token.Pos
	Effects []string
	IsMemo  bool
	Name    string
	Params  []string
	Usings  []*UsingItem
	Members []Member
}

func (d *DefDecl) HasEffects() bool { return len(d.Effects) > 0 }

func (*DefDecl) declNode()           {}
func (*DefDecl) memberNode()         {}
func (d *DefDecl) Position() token.Pos { return d.Pos }

// UsingItem represents `using new? expr (-> pattern)?;?`.
type UsingItem struct {
	Pos     token.Pos
	IsNew   bool
	Expr    Expr
	Names   []string
	IsTuple bool
}

// FnDecl represents `fn name(params) { ... }` or `fn :(params) { ... }`.
type FnDecl struct {
	Pos       token.Pos
	Name      string
	IsDefault bool
	Params    []string
	Body      *Block
}

func (*FnDecl) memberNode()         {}
func (f *FnDecl) Position() token.Pos { return f.Pos }

// StateDecl represents `state name = expr` inside an `effect def`.
type StateDecl struct {
	Pos  token.Pos
	Name string
	Init Expr
}

func (*StateDecl) memberNode()         {}
func (s *StateDecl) Position() token.Pos { return s.Pos }

// ImportDecl represents `import "rel/path.soli"`.
type ImportDecl struct {
	Pos  token.Pos
	Path string
}

func (*ImportDecl) declNode()           {}
func (i *ImportDecl) Position() token.Pos { return i.Pos }

// EntryDecl represents `entry name? Target(k = v, ...):`.
type EntryDecl struct {
	Pos    token.Pos
	Name   string
	Target string
	Wiring []*WiringItem
}

func (*EntryDecl) declNode()           {}
func (e *EntryDecl) Position() token.Pos { return e.Pos }

// WiringItem represents `key = expr` in an entry declaration.
type WiringItem struct {
	Pos   token.Pos
	Key   string
	Value Expr
}

// Block represents `{ stmt* }`.
type Block struct {
	Pos   token.Pos
	Stmts []Stmt
}

func (*Block) exprNode()           {}
func (b *Block) Position() token.Pos { return b.Pos }

// ReturnStmt represents `return expr?`.
type ReturnStmt struct {
	Pos   token.Pos
	Value Expr
}

func (*ReturnStmt) stmtNode()           {}
func (r *ReturnStmt) Position() token.Pos { return r.Pos }

// AssignStmt represents `ident = expr` (state or local var mutation).
type AssignStmt struct {
	Pos    token.Pos
	Target string
	Value  Expr
}

func (*AssignStmt) stmtNode()           {}
func (a *AssignStmt) Position() token.Pos { return a.Pos }

// LetStmt represents `let name = expr` (immutable local binding).
type LetStmt struct {
	Pos   token.Pos
	Name  string
	Value Expr
}

func (*LetStmt) stmtNode()           {}
func (l *LetStmt) Position() token.Pos { return l.Pos }

// ExprStmt wraps an expression as a statement.
type ExprStmt struct {
	Pos  token.Pos
	Expr Expr
}

func (*ExprStmt) stmtNode()           {}
func (e *ExprStmt) Position() token.Pos { return e.Pos }

// --- Expressions ---

type IntLit struct {
	Pos   token.Pos
	Value int64
}

func (*IntLit) exprNode()           {}
func (i *IntLit) Position() token.Pos { return i.Pos }

type FloatLit struct {
	Pos   token.Pos
	Value float64
}

func (*FloatLit) exprNode()           {}
func (f *FloatLit) Position() token.Pos { return f.Pos }

type BoolLit struct {
	Pos   token.Pos
	Value bool
}

func (*BoolLit) exprNode()           {}
func (b *BoolLit) Position() token.Pos { return b.Pos }

type StrLit struct {
	Pos   token.Pos
	Value string
}

func (*StrLit) exprNode()           {}
func (s *StrLit) Position() token.Pos { return s.Pos }

type NilLit struct {
	Pos token.Pos
}

func (*NilLit) exprNode()           {}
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

func (*InterpStr) exprNode()           {}
func (s *InterpStr) Position() token.Pos { return s.Pos }

type Ident struct {
	Pos  token.Pos
	Name string
}

func (*Ident) exprNode()           {}
func (i *Ident) Position() token.Pos { return i.Pos }

type ListLit struct {
	Pos   token.Pos
	Elems []Expr
}

func (*ListLit) exprNode()           {}
func (l *ListLit) Position() token.Pos { return l.Pos }

type TupleLit struct {
	Pos   token.Pos
	Elems []Expr
}

func (*TupleLit) exprNode()           {}
func (t *TupleLit) Position() token.Pos { return t.Pos }

type RecordField struct {
	Pos   token.Pos
	Key   string
	Value Expr
}

type RecordLit struct {
	Pos    token.Pos
	Fields []RecordField
}

func (*RecordLit) exprNode()           {}
func (r *RecordLit) Position() token.Pos { return r.Pos }

type RecordUpdate struct {
	Pos    token.Pos
	Base   Expr
	Fields []RecordField
}

func (*RecordUpdate) exprNode()           {}
func (r *RecordUpdate) Position() token.Pos { return r.Pos }

type UnaryExpr struct {
	Pos   token.Pos
	Op    token.Type
	Right Expr
}

func (*UnaryExpr) exprNode()           {}
func (u *UnaryExpr) Position() token.Pos { return u.Pos }

type BinaryExpr struct {
	Pos   token.Pos
	Left  Expr
	Op    token.Type
	Right Expr
}

func (*BinaryExpr) exprNode()           {}
func (b *BinaryExpr) Position() token.Pos { return b.Pos }

// PipeExpr represents `Left |> Right`, desugaring semantically to `(Right):(Left)`.
type PipeExpr struct {
	Pos   token.Pos
	Left  Expr
	Right Expr
}

func (*PipeExpr) exprNode()           {}
func (p *PipeExpr) Position() token.Pos { return p.Pos }

// NewExpr represents `new Expr` (local non-global instantiation).
type NewExpr struct {
	Pos  token.Pos
	Expr Expr
}

func (*NewExpr) exprNode()           {}
func (n *NewExpr) Position() token.Pos { return n.Pos }

// IfExpr represents `if Cond { Then } (else Else)?`.
type IfExpr struct {
	Pos  token.Pos
	Cond Expr
	Then *Block
	Else Expr // *Block, *IfExpr, or nil
}

func (*IfExpr) exprNode()           {}
func (i *IfExpr) Position() token.Pos { return i.Pos }

// CallExpr represents `Callee(Args...)` (parameterized def instantiation).
type CallExpr struct {
	Pos    token.Pos
	Callee Expr
	Args   []Expr
}

func (*CallExpr) exprNode()           {}
func (c *CallExpr) Position() token.Pos { return c.Pos }

// FieldExpr represents `Object.Field` (record field lookup).
type FieldExpr struct {
	Pos    token.Pos
	Object Expr
	Field  string
}

func (*FieldExpr) exprNode()           {}
func (f *FieldExpr) Position() token.Pos { return f.Pos }

// TriggerExpr represents `Target:` or `Target:(Args...)`.
type TriggerExpr struct {
	Pos    token.Pos
	Target Expr
	Args   []Expr
}

func (*TriggerExpr) exprNode()           {}
func (t *TriggerExpr) Position() token.Pos { return t.Pos }

// MemberExpr represents `Target:Name` or `Target:Name(Args...)`.
type MemberExpr struct {
	Pos     token.Pos
	Target  Expr
	Name    string
	Args    []Expr
	HasCall bool
}

func (*MemberExpr) exprNode()           {}
func (m *MemberExpr) Position() token.Pos { return m.Pos }

// PerformExpr represents `perform Effect:op(args...)`.
type PerformExpr struct {
	Pos    token.Pos
	Effect string
	Op     string
	Args   []Expr
}

func (*PerformExpr) exprNode()           {}
func (p *PerformExpr) Position() token.Pos { return p.Pos }

// HandleArm represents `Effect:op(params...) -> expr` inside `handle ... with { ... }`.
type HandleArm struct {
	Pos    token.Pos
	Effect string
	Op     string
	Params []string
	Body   Expr
}

// HandleExpr represents `handle { body } with { arms... (return(v) -> expr)? }`.
type HandleExpr struct {
	Pos        token.Pos
	Body       *Block
	Arms       []*HandleArm
	ReturnVar  string
	ReturnBody Expr
}

func (*HandleExpr) exprNode()           {}
func (h *HandleExpr) Position() token.Pos { return h.Pos }

// RunSTExpr represents `run_st { body }` which discharges the ST effect back to pure.
type RunSTExpr struct {
	Pos  token.Pos
	Body *Block
}

func (*RunSTExpr) exprNode()           {}
func (r *RunSTExpr) Position() token.Pos { return r.Pos }
