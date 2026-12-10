package eval

import (
	"bytes"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/JDK8u341/soli/internal/ast"
)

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

func (IntVal) TypeName() string             { return "Int" }
func (i IntVal) Display() string            { return strconv.FormatInt(i.V, 10) }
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
	if f.V == 0 {
		// Normalize -0.0 and +0.0 to the same canonical key.
		return "F:0000000000000000", true
	}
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

// ListVal represents an immutable list `[a, b, c]`.
type ListVal struct{ Elems []Value }

func (*ListVal) TypeName() string { return "List" }
func (l *ListVal) Display() string {
	parts := make([]string, len(l.Elems))
	for i, e := range l.Elems {
		parts[i] = formatElem(e)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}
func (l *ListVal) CanonicalKey() (string, bool) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "L:%d:[", len(l.Elems))
	for i, e := range l.Elems {
		if i > 0 {
			sb.WriteByte(',')
		}
		k, ok := e.CanonicalKey()
		if !ok {
			return "", false
		}
		sb.WriteString(k)
	}
	sb.WriteByte(']')
	return sb.String(), true
}
func (l *ListVal) Equal(o Value) bool {
	ov, ok := o.(*ListVal)
	if !ok {
		return false
	}
	if l == nil || ov == nil {
		return l == ov
	}
	if len(l.Elems) != len(ov.Elems) {
		return false
	}
	for i := range l.Elems {
		if l.Elems[i] == nil || ov.Elems[i] == nil {
			if l.Elems[i] != ov.Elems[i] {
				return false
			}
			continue
		}
		if !l.Elems[i].Equal(ov.Elems[i]) {
			return false
		}
	}
	return true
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

// RecordVal represents an immutable record `#{ k = v }`.
type RecordVal struct{ Fields map[string]Value }

func (*RecordVal) TypeName() string { return "Record" }
func (r *RecordVal) Display() string {
	keys := r.SortedKeys()
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s = %s", k, formatElem(r.Fields[k]))
	}
	return "#{" + strings.Join(parts, ", ") + "}"
}
func (r *RecordVal) SortedKeys() []string {
	keys := make([]string, 0, len(r.Fields))
	for k := range r.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
func (r *RecordVal) CanonicalKey() (string, bool) {
	keys := r.SortedKeys()
	var sb strings.Builder
	fmt.Fprintf(&sb, "R:%d:{", len(keys))
	for i, k := range keys {
		if i > 0 {
			sb.WriteByte(',')
		}
		vk, ok := r.Fields[k].CanonicalKey()
		if !ok {
			return "", false
		}
		fmt.Fprintf(&sb, "%d:%s=%s", len(k), k, vk)
	}
	sb.WriteByte('}')
	return sb.String(), true
}
func (r *RecordVal) Equal(o Value) bool {
	ov, ok := o.(*RecordVal)
	if !ok {
		return false
	}
	if r == nil || ov == nil {
		return r == ov
	}
	if len(r.Fields) != len(ov.Fields) {
		return false
	}
	for k, v := range r.Fields {
		ovv, exists := ov.Fields[k]
		if !exists {
			return false
		}
		if v == nil || ovv == nil {
			if v != ovv {
				return false
			}
			continue
		}
		if !v.Equal(ovv) {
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

// --- Graph / Node / Thunk runtime values ---

type thunkState uint8

const (
	stateUnforced thunkState = iota
	stateEvaluating
	stateDone
)

// StateCell stores a mutable state variable inside an `effect def`.
type StateCell struct {
	Val Value
}

// callMemoEntry caches the result of triggering a pure node's fn with args.
type callMemoEntry struct {
	state thunkState
	val   Value
}

// NodeInstance represents an instantiated `def` (user-defined or built-in).
type NodeInstance struct {
	ID       uint64
	Name     string
	Def      *ast.DefDecl
	Builtin  *BuiltinDef
	IsEffect bool
	IsGlobal bool
	CanonKey string

	Parent     *NodeInstance
	Wiring     *WiringCtx
	Params     map[string]Value
	ArgList    []Value
	Slots      map[string]*LazySlot
	States     map[string]*StateCell
	Methods    map[string]*ast.FnDecl
	DefaultFn  *ast.FnDecl
	NestedDefs map[string]*ast.DefDecl

	// Memoization for pure nodes (fn : and pure methods)
	defaultState thunkState
	defaultVal   Value
	callMemo     map[string]*callMemoEntry
}

func (*NodeInstance) TypeName() string { return "Node" }
func (n *NodeInstance) Display() string {
	if len(n.ArgList) == 0 {
		return fmt.Sprintf("<def %s>", n.Name)
	}
	parts := make([]string, len(n.ArgList))
	for i, a := range n.ArgList {
		parts[i] = formatElem(a)
	}
	return fmt.Sprintf("<def %s(%s)>", n.Name, strings.Join(parts, ", "))
}
func (n *NodeInstance) CanonicalKey() (string, bool) {
	if !n.IsEffect && n.CanonKey != "" {
		return "D:" + n.CanonKey, true
	}
	return fmt.Sprintf("U:%d", n.ID), true
}
func (n *NodeInstance) Equal(o Value) bool {
	ov, ok := o.(*NodeInstance)
	if !ok {
		return false
	}
	if !n.IsEffect && !ov.IsEffect && n.CanonKey != "" && ov.CanonKey != "" {
		return n.CanonKey == ov.CanonKey
	}
	return n.ID == ov.ID
}

// LazyThunk holds the shared 3-state deferred computation for a `using` item.
type LazyThunk struct {
	Label string
	State thunkState
	Val   Value
	Owner *NodeInstance
	Item  *ast.UsingItem
}

// LazySlot represents a named `using` binding (either full thunk or tuple element).
type LazySlot struct {
	ID       uint64
	Name     string
	Shared   *LazyThunk
	TupleIdx int // -1 for non-tuple binding, >=0 for destructured element
}

func (*LazySlot) TypeName() string  { return "LazySlot" }
func (s *LazySlot) Display() string { return fmt.Sprintf("<lazy %s>", s.Shared.Label) }
func (s *LazySlot) CanonicalKey() (string, bool) {
	return fmt.Sprintf("Z:%d", s.ID), true
}
func (s *LazySlot) Equal(o Value) bool {
	ov, ok := o.(*LazySlot)
	return ok && s.ID == ov.ID
}

// DefRefVal refers to an uninstantiated def blueprint (e.g., `fib`, `io`).
type DefRefVal struct {
	Name    string
	Def     *ast.DefDecl
	Builtin *BuiltinDef
	Parent  *NodeInstance
}

func (*DefRefVal) TypeName() string  { return "Def" }
func (d *DefRefVal) Display() string { return fmt.Sprintf("<blueprint %s>", d.Name) }
func (d *DefRefVal) CanonicalKey() (string, bool) {
	if d.Parent != nil {
		pk, ok := d.Parent.CanonicalKey()
		if !ok {
			return "", false
		}
		return "BDEF:" + pk + ":" + d.Name, true
	}
	return "BDEF:" + d.Name, true
}
func (d *DefRefVal) Equal(o Value) bool {
	ov, ok := o.(*DefRefVal)
	if !ok || d.Name != ov.Name || d.Def != ov.Def || d.Builtin != ov.Builtin {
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
		return 0, fmt.Errorf("cannot compare NaN")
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
// Supports Int, Float (including exact cross-comparison), Str, Bool (false < true),
// and lexicographical ordering of List and Tuple values.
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
				return 0, fmt.Errorf("cannot compare NaN")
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
			return bytes.Compare(av.Data, bv.Data), nil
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
			return compareSlice(av.Elems, bv.Elems)
		}
	case *TupleVal:
		if bv, ok := b.(*TupleVal); ok {
			return compareSlice(av.Elems, bv.Elems)
		}
	}
	return 0, fmt.Errorf("cannot compare %s and %s", a.TypeName(), b.TypeName())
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
