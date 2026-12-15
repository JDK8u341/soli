package eval

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/token"
)

const (
	smallIntMin = -64
	smallIntMax = 4096
)

var (
	smallIntVals [smallIntMax - smallIntMin + 1]Value
	trueVal      Value = BoolVal{V: true}
	falseVal     Value = BoolVal{V: false}
	nilVal       Value = NilVal{}
)

func init() {
	for i := smallIntMin; i <= smallIntMax; i++ {
		smallIntVals[i-smallIntMin] = IntVal{V: int64(i)}
	}
}

func boxInt(v int64) Value {
	if v >= smallIntMin && v <= smallIntMax {
		return smallIntVals[v-smallIntMin]
	}
	return IntVal{V: v}
}

func boxBool(b bool) Value {
	if b {
		return trueVal
	}
	return falseVal
}

// Value represents any runtime value in Soli.
type Value interface {
	TypeName() string
	Display() string
	CanonicalKey() (string, bool)
	Equal(Value) bool
}

// NilVal represents `nil`.
type NilVal struct{}

func (NilVal) TypeName() string             { return "Nil" }
func (NilVal) Display() string              { return "nil" }
func (NilVal) CanonicalKey() (string, bool) { return "N", true }
func (NilVal) Equal(o Value) bool           { _, ok := o.(NilVal); return ok }

// BoolVal represents `true` or `false`.
type BoolVal struct{ V bool }

func (BoolVal) TypeName() string { return "Bool" }
func (b BoolVal) Display() string {
	if b.V {
		return "true"
	}
	return "false"
}
func (b BoolVal) CanonicalKey() (string, bool) {
	if b.V {
		return "B:1", true
	}
	return "B:0", true
}
func (b BoolVal) Equal(o Value) bool {
	ov, ok := o.(BoolVal)
	return ok && b.V == ov.V
}

// IntVal represents a 64-bit signed integer.
type IntVal struct{ V int64 }

func (IntVal) TypeName() string               { return "Int" }
func (i IntVal) Display() string              { return strconv.FormatInt(i.V, 10) }
func (i IntVal) CanonicalKey() (string, bool) { return "I:" + strconv.FormatInt(i.V, 10), true }
func (i IntVal) Equal(o Value) bool {
	switch ov := o.(type) {
	case IntVal:
		return i.V == ov.V
	case FloatVal:
		return intEqualFloat(i.V, ov.V)
	}
	return false
}

// FloatVal represents a 64-bit IEEE-754 floating-point number.
type FloatVal struct{ V float64 }

func (FloatVal) TypeName() string  { return "Float" }
func (f FloatVal) Display() string { return strconv.FormatFloat(f.V, 'g', -1, 64) }
func (f FloatVal) CanonicalKey() (string, bool) {
	if math.IsNaN(f.V) {
		return "F:nan", true
	}
	// Preserve exact IEEE-754 sign bit so +0.0 and -0.0 never pollute each other in memo caches.
	return fmt.Sprintf("F:%016x", math.Float64bits(f.V)), true
}
func (f FloatVal) Equal(o Value) bool {
	switch ov := o.(type) {
	case FloatVal:
		return f.V == ov.V
	case IntVal:
		return intEqualFloat(ov.V, f.V)
	}
	return false
}

// StrVal represents an immutable UTF-8 string.
type StrVal struct{ V string }

func (StrVal) TypeName() string  { return "Str" }
func (s StrVal) Display() string { return s.V }
func (s StrVal) CanonicalKey() (string, bool) {
	return fmt.Sprintf("S:%d:%s", len(s.V), s.V), true
}
func (s StrVal) Equal(o Value) bool {
	ov, ok := o.(StrVal)
	return ok && s.V == ov.V
}

// TupleVal represents an immutable tuple `(a, b)`.
type TupleVal struct{ Elems []Value }

func (*TupleVal) TypeName() string { return "Tuple" }
func (t *TupleVal) Display() string {
	parts := make([]string, len(t.Elems))
	for i, e := range t.Elems {
		parts[i] = formatElem(e)
	}
	return "(" + strings.Join(parts, ", ") + ")"
}
func (t *TupleVal) CanonicalKey() (string, bool) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "T:%d:(", len(t.Elems))
	for i, e := range t.Elems {
		if i > 0 {
			sb.WriteByte(',')
		}
		k, ok := e.CanonicalKey()
		if !ok {
			return "", false
		}
		sb.WriteString(k)
	}
	sb.WriteByte(')')
	return sb.String(), true
}
func (t *TupleVal) Equal(o Value) bool {
	ov, ok := o.(*TupleVal)
	if !ok {
		return false
	}
	if t == nil || ov == nil {
		return t == ov
	}
	if len(t.Elems) != len(ov.Elems) {
		return false
	}
	for i := range t.Elems {
		if t.Elems[i] == nil || ov.Elems[i] == nil {
			if t.Elems[i] != ov.Elems[i] {
				return false
			}
			continue
		}
		if !t.Elems[i].Equal(ov.Elems[i]) {
			return false
		}
	}
	return true
}

func formatElem(v Value) string {
	if s, ok := v.(StrVal); ok {
		return strconv.Quote(s.V)
	}
	return v.Display()
}

// --- Precompiled blueprint & lightweight pure lazy graph runtime values ---

type thunkState uint8

const (
	stateUnforced thunkState = iota
	stateEvaluating
	stateDone
)

type condCheck struct {
	condID   int
	condExpr ast.Expr
	wantTrue bool
}

type slotCandidate struct {
	ruleIdx    int
	rule       *ast.UsingItem
	condChecks []condCheck
	tupleIdx   int // -1 for single binding, >=0 for tuple destructuring
	tupleArity int // expected tuple length when tupleIdx >= 0
}

type compiledDef struct {
	producer      *listProducer
	stream        *streamShape
	element       fusedInt
	qualifiedName string // lexical path, independent of runtime activations
	memo          memoProfile
	Decl          *ast.DefDecl
	Output        ast.Expr

	NestedDefs      map[string]*compiledDef
	BuiltinNested   map[string]*BuiltinDef
	Params          []string
	ParamMap        map[string]int
	ParamDefaults   []ast.Expr
	ParamDefaultIRs []fastExpr
	HasDefaults     bool
	IsDataDef       bool
	UsesSelf        bool
	SlotNames       []string
	SlotMap         map[string]int
	SlotRules       [][]slotCandidate
	SlotCount       int
	RuleCount       int
	CondCount       int
	OutputIR        fastExpr

	RuleExprIRs    []fastExpr
	FastSlotIR     []fastExpr
	CondExprIRs    map[int]fastExpr
	SingletonRef   *DefRefVal
	globalRef      *DefRefVal
	SingletonNode  *NodeInstance
	vm             *vmFunc
	vmRejectReason string
}

func compileDef(d *ast.DefDecl, qualifiedName string) *compiledDef {
	cd := &compiledDef{
		qualifiedName: qualifiedName,
		Decl:          d,

		NestedDefs:    make(map[string]*compiledDef),
		Params:        d.Params,
		ParamDefaults: d.ParamDefaults,
		HasDefaults:   len(d.ParamDefaults) > 0,
		RuleCount:     len(d.Usings),
	}
	if len(d.Params) > 8 {
		cd.ParamMap = make(map[string]int, len(d.Params))
		for i, p := range d.Params {
			cd.ParamMap[p] = i
		}
	}
	for ri, u := range d.Usings {
		cd.compileUsingTarget(ri, u, u.Target, nil)
	}
	cd.SlotCount = len(cd.SlotNames)
	if len(cd.SlotNames) > 8 {
		cd.SlotMap = make(map[string]int, len(cd.SlotNames))
		for i, nm := range cd.SlotNames {
			cd.SlotMap[nm] = i
		}
	}
	for _, child := range d.Members {
		cd.NestedDefs[child.Name] = compileDef(child, qualifiedName+"."+child.Name)
	}
	cd.Output = d.Result
	cd.IsDataDef = cd.Output == nil && len(cd.NestedDefs) == 0
	return cd
}

func (c *compiledDef) ensureSlot(name string) int {
	for i, existing := range c.SlotNames {
		if existing == name {
			return i
		}
	}
	idx := len(c.SlotNames)
	c.SlotNames = append(c.SlotNames, name)
	c.SlotRules = append(c.SlotRules, nil)
	return idx
}

func (c *compiledDef) compileUsingTarget(ruleIdx int, u *ast.UsingItem, t *ast.UsingTarget, checks []condCheck) {
	if t == nil {
		return
	}
	if t.Cond != nil {
		condID := c.CondCount
		c.CondCount++
		thenChecks := make([]condCheck, len(checks)+1)
		copy(thenChecks, checks)
		thenChecks[len(checks)] = condCheck{condID: condID, condExpr: t.Cond, wantTrue: true}
		c.compileUsingTarget(ruleIdx, u, t.ThenTarget, thenChecks)
		if t.ElseTarget != nil {
			elseChecks := make([]condCheck, len(checks)+1)
			copy(elseChecks, checks)
			elseChecks[len(checks)] = condCheck{condID: condID, condExpr: t.Cond, wantTrue: false}
			c.compileUsingTarget(ruleIdx, u, t.ElseTarget, elseChecks)
		}
		return
	}
	if t.Pattern == nil {
		return
	}
	arity := -1
	if t.Pattern.IsTuple {
		arity = len(t.Pattern.Names)
	}
	for i, nm := range t.Pattern.Names {
		slotIdx := c.ensureSlot(nm)
		tupleIdx := -1
		if t.Pattern.IsTuple {
			tupleIdx = i
		}
		c.SlotRules[slotIdx] = append(c.SlotRules[slotIdx], slotCandidate{
			ruleIdx:    ruleIdx,
			rule:       u,
			condChecks: checks,
			tupleIdx:   tupleIdx,
			tupleArity: arity,
		})
	}
}

func (c *compiledDef) paramIndex(name string) (int, bool) {
	if c == nil || len(c.Params) == 0 {
		return 0, false
	}
	if c.ParamMap != nil {
		idx, ok := c.ParamMap[name]
		return idx, ok
	}
	for i, p := range c.Params {
		if p == name {
			return i, true
		}
	}
	return 0, false
}

func (c *compiledDef) lookupSlot(name string) (int, bool) {
	if c == nil || len(c.SlotNames) == 0 {
		return 0, false
	}
	if c.SlotMap != nil {
		idx, ok := c.SlotMap[name]
		return idx, ok
	}
	for i, nm := range c.SlotNames {
		if nm == name {
			return i, true
		}
	}
	return 0, false
}

// LazyThunk holds the 3-state deferred computation for a `using` slot or rule on NodeInstance.
type LazyThunk struct {
	State thunkState
	Val   Value
}

// NodeInstance represents a pure instantiated `def` (data value, lazy graph node, or module).
type NodeInstance struct {
	ID        uint64
	Name      string
	Compiled  *compiledDef
	Builtin   *BuiltinDef
	IsGlobal  bool
	Escaped   bool
	transient bool // private execution node, eligible for tail-call reuse until it escapes

	Parent  *NodeInstance
	ArgList []Value
	Slots   []LazyThunk
	Rules   []LazyThunk
	Conds   []LazyThunk

	defaultState thunkState
	defaultVal   Value
}

func (*NodeInstance) TypeName() string { return "Node" }

// Field returns the value of parameter `name` on this NodeInstance, if present.
func (n *NodeInstance) Field(name string) (Value, bool) {
	if n == nil || n.Compiled == nil {
		return nil, false
	}
	if pi, ok := n.Compiled.paramIndex(name); ok && pi < len(n.ArgList) {
		return n.ArgList[pi], true
	}
	return nil, false
}
func (n *NodeInstance) Display() string {
	if len(n.ArgList) == 0 {
		if n.Compiled != nil && n.Compiled.IsDataDef {
			return n.Name
		}
		return fmt.Sprintf("<def %s>", n.Name)
	}
	parts := make([]string, len(n.ArgList))
	for i, a := range n.ArgList {
		parts[i] = formatElem(a)
	}
	if n.Compiled != nil && n.Compiled.IsDataDef {
		return fmt.Sprintf("%s(%s)", n.Name, strings.Join(parts, ", "))
	}
	return fmt.Sprintf("<def %s(%s)>", n.Name, strings.Join(parts, ", "))
}
func (n *NodeInstance) CanonicalKey() (string, bool) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "N:%p:", n.Compiled)
	if n.Builtin != nil {
		fmt.Fprintf(&sb, "B:%p:", n.Builtin)
	}
	if n.Parent != nil {
		pk, ok := n.Parent.CanonicalKey()
		if !ok {
			return "", false
		}
		sb.WriteString(pk)
		sb.WriteByte(':')
	}
	sb.WriteString(n.Name)
	sb.WriteByte('(')
	for i, a := range n.ArgList {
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
func (n *NodeInstance) Equal(o Value) bool {
	ov, ok := o.(*NodeInstance)
	if !ok {
		return false
	}
	if n == ov {
		return true
	}
	if n == nil || ov == nil {
		return false
	}
	if n.Compiled != ov.Compiled || n.Builtin != ov.Builtin || len(n.ArgList) != len(ov.ArgList) {
		return false
	}
	if n.Parent != ov.Parent {
		if n.Parent == nil || ov.Parent == nil || !n.Parent.Equal(ov.Parent) {
			return false
		}
	}
	for i := range n.ArgList {
		if n.ArgList[i] == nil || ov.ArgList[i] == nil {
			if n.ArgList[i] != ov.ArgList[i] {
				return false
			}
			continue
		}
		if !n.ArgList[i].Equal(ov.ArgList[i]) {
			return false
		}
	}
	return true
}

// LazySlot is a lightweight value descriptor pointing to a NodeInstance's using target slot.
type LazySlot struct {
	Owner   *NodeInstance
	SlotIdx int
}

func (LazySlot) TypeName() string { return "LazySlot" }
func (s LazySlot) Display() string {
	return fmt.Sprintf("<lazy %s>", frameLabel(evalFrame{node: s.Owner, slotIdx: s.SlotIdx}))
}
func (s LazySlot) CanonicalKey() (string, bool) {
	return fmt.Sprintf("Z:%d:%d", s.Owner.ID, s.SlotIdx), true
}
func (s LazySlot) Equal(o Value) bool {
	ov, ok := o.(LazySlot)
	return ok && s.Owner == ov.Owner && s.SlotIdx == ov.SlotIdx
}

// DefRefVal refers to an uninstantiated def blueprint (e.g., `fib`, `host`).
type DefRefVal struct {
	Name     string
	Compiled *compiledDef
	Builtin  *BuiltinDef
	Parent   *NodeInstance
}

func (*DefRefVal) TypeName() string  { return "Def" }
func (d *DefRefVal) Display() string { return fmt.Sprintf("<blueprint %s>", d.Name) }
func (d *DefRefVal) CanonicalKey() (string, bool) {
	var sb strings.Builder
	if d.Builtin != nil {
		fmt.Fprintf(&sb, "BDEF:B:%p", d.Builtin)
	} else {
		fmt.Fprintf(&sb, "BDEF:C:%p", d.Compiled)
	}
	if d.Parent != nil {
		pk, ok := d.Parent.CanonicalKey()
		if !ok {
			return "", false
		}
		sb.WriteByte(':')
		sb.WriteString(pk)
	}
	return sb.String(), true
}
func (d *DefRefVal) Equal(o Value) bool {
	ov, ok := o.(*DefRefVal)
	if !ok || d.Name != ov.Name || d.Compiled != ov.Compiled || d.Builtin != ov.Builtin {
		return false
	}
	if d.Parent == nil && ov.Parent == nil {
		return true
	}
	if d.Parent == nil || ov.Parent == nil {
		return false
	}
	return d.Parent.Equal(ov.Parent)
}

// IsTruthy defines Soli's truthiness (strict: only Bool false and Nil are false).
func IsTruthy(v Value) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case BoolVal:
		return x.V
	case NilVal:
		return false
	default:
		return true
	}
}

const (
	minInt64Float        = -9223372036854775808.0 // -2^63 (exact in float64)
	maxInt64PlusOneFloat = 9223372036854775808.0  // +2^63 (exact in float64)
)

func intEqualFloat(i int64, f float64) bool {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return false
	}
	if f < minInt64Float || f >= maxInt64PlusOneFloat {
		return false
	}
	if math.Trunc(f) != f {
		return false
	}
	return i == int64(f)
}

func intCompareFloat(i int64, f float64) (int, error) {
	if math.IsNaN(f) {
		return 0, newRuntimeErr(ErrCompare, token.Pos{}, "cannot compare NaN")
	}
	if math.IsInf(f, 1) {
		return -1, nil
	}
	if math.IsInf(f, -1) {
		return 1, nil
	}
	if f < minInt64Float {
		return 1, nil
	}
	if f >= maxInt64PlusOneFloat {
		return -1, nil
	}
	tf := math.Trunc(f)
	fi := int64(tf)
	if i < fi {
		return -1, nil
	}
	if i > fi {
		return 1, nil
	}
	if f > tf {
		return -1, nil
	}
	if f < tf {
		return 1, nil
	}
	return 0, nil
}

// Compare orders two Soli values (-1, 0, or 1).
func Compare(a, b Value) (int, error) {
	if a == nil {
		a = NilVal{}
	}
	if b == nil {
		b = NilVal{}
	}
	switch av := a.(type) {
	case IntVal:
		switch bv := b.(type) {
		case IntVal:
			if av.V < bv.V {
				return -1, nil
			}
			if av.V > bv.V {
				return 1, nil
			}
			return 0, nil
		case FloatVal:
			return intCompareFloat(av.V, bv.V)
		}
	case FloatVal:
		switch bv := b.(type) {
		case IntVal:
			c, err := intCompareFloat(bv.V, av.V)
			return -c, err
		case FloatVal:
			if math.IsNaN(av.V) || math.IsNaN(bv.V) {
				return 0, newRuntimeErr(ErrCompare, token.Pos{}, "cannot compare NaN")
			}
			if av.V < bv.V {
				return -1, nil
			}
			if av.V > bv.V {
				return 1, nil
			}
			return 0, nil
		}
	case StrVal:
		if bv, ok := b.(StrVal); ok {
			return strings.Compare(av.V, bv.V), nil
		}
	case *BytesVal:
		if bv, ok := b.(*BytesVal); ok {
			return bytes.Compare(av.Bytes(), bv.Bytes()), nil
		}
	case BoolVal:
		if bv, ok := b.(BoolVal); ok {
			if !av.V && bv.V {
				return -1, nil
			}
			if av.V && !bv.V {
				return 1, nil
			}
			return 0, nil
		}
	case *ListVal:
		if bv, ok := b.(*ListVal); ok {
			return compareList(av, bv)
		}
	case *TupleVal:
		if bv, ok := b.(*TupleVal); ok {
			return compareSlice(av.Elems, bv.Elems)
		}
	}
	return 0, newRuntimeErr(ErrCompare, token.Pos{}, "cannot compare %s and %s", a.TypeName(), b.TypeName())
}

func compareSlice(a, b []Value) (int, error) {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		c, err := Compare(a[i], b[i])
		if err != nil {
			return 0, err
		}
		if c != 0 {
			return c, nil
		}
	}
	if len(a) < len(b) {
		return -1, nil
	}
	if len(a) > len(b) {
		return 1, nil
	}
	return 0, nil
}
