package eval

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/JDK8u341/soli/internal/token"
)

// compareNums compares two Soli values (Int, Float, Str, Bool, List, Tuple).
// Used by eval.go comparison operators and pure builtins.
func compareNums(a, b Value) (int, error) {
	return Compare(a, b)
}

func isNumVal(v Value) bool {
	switch v.(type) {
	case IntVal, FloatVal:
		return true
	default:
		return false
	}
}

func numToFloat(v Value) (float64, bool) {
	switch x := v.(type) {
	case IntVal:
		return float64(x.V), true
	case FloatVal:
		return x.V, true
	default:
		return 0, false
	}
}

func intPow(base, exp int64) int64 {
	result := int64(1)
	b := base
	e := exp
	for e > 0 {
		if e&1 == 1 {
			result *= b
		}
		e >>= 1
		if e > 0 {
			b *= b
		}
	}
	return result
}

func clampSliceBounds(n int, start, end int64) (int, int) {
	n64 := int64(n)
	if start < 0 {
		start += n64
	}
	if end < 0 {
		end += n64
	}
	if start < 0 {
		start = 0
	}
	if start > n64 {
		start = n64
	}
	if end < 0 {
		end = 0
	}
	if end > n64 {
		end = n64
	}
	if end < start {
		return int(start), int(start)
	}
	return int(start), int(end)
}

func normalizeIndex(n int, i int64) (int, bool) {
	n64 := int64(n)
	if i < 0 {
		if i < -n64 {
			return 0, false
		}
		i += n64
	}
	if i < 0 || i >= n64 {
		return 0, false
	}
	return int(i), true
}

// distinctKey returns a canonical equality key aligned with Value.Equal (so 1 and 1.0,
// and A(1) and A(1.0), share a key, while NaN returns ok=false and falls back to linear Equal).
func distinctKey(v Value) (string, bool) {
	switch x := v.(type) {
	case FloatVal:
		if math.IsNaN(x.V) {
			return "", false
		}
		if !math.IsInf(x.V, 0) && x.V >= minInt64Float && x.V < maxInt64PlusOneFloat && math.Trunc(x.V) == x.V {
			return "I:" + strconv.FormatInt(int64(x.V), 10), true
		}
		return x.CanonicalKey()
	case *ListVal:
		var sb strings.Builder
		fmt.Fprintf(&sb, "L:%d:[", x.Len())
		okAll := true
		x.ForEach(func(i int, e Value) bool {
			if i > 0 {
				sb.WriteByte(',')
			}
			k, ok := distinctKey(e)
			if !ok {
				okAll = false
				return false
			}
			sb.WriteString(k)
			return true
		})
		if !okAll {
			return "", false
		}
		sb.WriteByte(']')
		return sb.String(), true
	case *TupleVal:
		var sb strings.Builder
		fmt.Fprintf(&sb, "T:%d:(", len(x.Elems))
		for i, e := range x.Elems {
			if i > 0 {
				sb.WriteByte(',')
			}
			k, ok := distinctKey(e)
			if !ok {
				return "", false
			}
			sb.WriteString(k)
		}
		sb.WriteByte(')')
		return sb.String(), true
	case *NodeInstance:
		var sb strings.Builder
		fmt.Fprintf(&sb, "N:%p:", x.Compiled)
		if x.Builtin != nil {
			fmt.Fprintf(&sb, "B:%p:", x.Builtin)
		}
		if x.Parent != nil {
			pk, ok := distinctKey(x.Parent)
			if !ok {
				return "", false
			}
			sb.WriteString(pk)
			sb.WriteByte(':')
		}
		sb.WriteString(x.Name)
		sb.WriteByte('(')
		for i, a := range x.ArgList {
			if i > 0 {
				sb.WriteByte(',')
			}
			ak, ok := distinctKey(a)
			if !ok {
				return "", false
			}
			sb.WriteString(ak)
		}
		sb.WriteByte(')')
		return sb.String(), true
	case *DefRefVal:
		var sb strings.Builder
		if x.Builtin != nil {
			fmt.Fprintf(&sb, "BDEF:B:%p", x.Builtin)
		} else {
			fmt.Fprintf(&sb, "BDEF:C:%p", x.Compiled)
		}
		if x.Parent != nil {
			pk, ok := distinctKey(x.Parent)
			if !ok {
				return "", false
			}
			sb.WriteByte(':')
			sb.WriteString(pk)
		}
		return sb.String(), true
	default:
		return v.CanonicalKey()
	}
}

// builtinListPrimitives returns the Go-implemented built-in nested defs merged onto `list`.
func builtinListPrimitives() map[string]*BuiltinDef {
	asList := func(name string, v Value) (*ListVal, error) {
		lv, ok := v.(*ListVal)
		if !ok {
			return nil, newRuntimeErr(ErrType, token.Pos{}, "list.%s: expected List, got %s", name, v.TypeName())
		}
		return lv, nil
	}

	return map[string]*BuiltinDef{
		"len": fastBuiltin("len", 1, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("len", args[0])
			if err != nil {
				return nil, err
			}
			return boxInt(int64(lv.Len())), nil
		}),
		"is_empty": fastBuiltin("is_empty", 1, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("is_empty", args[0])
			if err != nil {
				return nil, err
			}
			return boxBool(lv.Len() == 0), nil
		}),
		"head": fastBuiltin("head", 1, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("head", args[0])
			if err != nil {
				return nil, err
			}
			if lv.Len() == 0 {
				return nil, fmt.Errorf("list.head: called on empty list")
			}
			return lv.Get(0), nil
		}),
		"tail": fastBuiltin("tail", 1, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("tail", args[0])
			if err != nil {
				return nil, err
			}
			if lv.Len() == 0 {
				return nil, fmt.Errorf("list.tail: called on empty list")
			}
			return lv.Slice(1, lv.Len()), nil
		}),
		"uncons": fastBuiltin("uncons", 1, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("uncons", args[0])
			if err != nil {
				return nil, err
			}
			if lv.Len() == 0 {
				return nil, fmt.Errorf("list.uncons: called on empty list")
			}
			return &TupleVal{Elems: []Value{lv.Get(0), lv.Slice(1, lv.Len())}}, nil
		}),
		"last": fastBuiltin("last", 1, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("last", args[0])
			if err != nil {
				return nil, err
			}
			if lv.Len() == 0 {
				return nil, fmt.Errorf("list.last: called on empty list")
			}
			return lv.Get(lv.Len() - 1), nil
		}),
		"init": fastBuiltin("init", 1, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("init", args[0])
			if err != nil {
				return nil, err
			}
			if lv.Len() == 0 {
				return nil, fmt.Errorf("list.init: called on empty list")
			}
			return lv.Pop(), nil
		}),
		"pop": fastBuiltin("pop", 1, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("pop", args[0])
			if err != nil {
				return nil, err
			}
			if lv.Len() == 0 {
				return nil, fmt.Errorf("list.pop: called on empty list")
			}
			return lv.Pop(), nil
		}),
		"get": fastBuiltin("get", 2, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("get", args[0])
			if err != nil {
				return nil, err
			}
			idxVal, ok := args[1].(IntVal)
			if !ok {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "list.get(xs, i): index must be Int, got %s", args[1].TypeName())
			}
			idx, inBounds := normalizeIndex(lv.Len(), idxVal.V)
			if !inBounds {
				return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "list.get(%d) out of range for list of length %d", idxVal.V, lv.Len())
			}
			return lv.Get(idx), nil
		}),
		"get_or": fastBuiltin("get_or", 3, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("get_or", args[0])
			if err != nil {
				return nil, err
			}
			idxVal, ok := args[1].(IntVal)
			if !ok {
				return nil, fmt.Errorf("list.get_or(xs, i, def): index must be Int, got %s", args[1].TypeName())
			}
			idx, inBounds := normalizeIndex(lv.Len(), idxVal.V)
			if !inBounds {
				return args[2], nil
			}
			return lv.Get(idx), nil
		}),
		"set": fastBuiltin("set", 3, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("set", args[0])
			if err != nil {
				return nil, err
			}
			idxVal, ok := args[1].(IntVal)
			if !ok {
				return nil, fmt.Errorf("list.set(xs, i, v): index must be Int, got %s", args[1].TypeName())
			}
			idx, inBounds := normalizeIndex(lv.Len(), idxVal.V)
			if !inBounds {
				return nil, fmt.Errorf("list.set(%d, v) out of range for list of length %d", idxVal.V, lv.Len())
			}
			return lv.Set(idx, unwrapOrMarkEscape(args[2])), nil
		}),
		"push": fastBuiltin("push", 2, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("push", args[0])
			if err != nil {
				return nil, err
			}
			if lv.Len() == int(^uint(0)>>1) {
				return nil, newRuntimeErr(ErrInvalidArg, token.Pos{}, "list.push: list length overflow")
			}
			return lv.Push(unwrapOrMarkEscape(args[1])), nil
		}),
		"prepend": fastBuiltin("prepend", 2, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("prepend", args[0])
			if err != nil {
				return nil, err
			}
			if lv.Len() == int(^uint(0)>>1) {
				return nil, newRuntimeErr(ErrInvalidArg, token.Pos{}, "list.prepend: list length overflow")
			}
			return lv.Prepend(unwrapOrMarkEscape(args[1])), nil
		}),
		"slice": fastBuiltin("slice", 3, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("slice", args[0])
			if err != nil {
				return nil, err
			}
			start, ok1 := args[1].(IntVal)
			end, ok2 := args[2].(IntVal)
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("list.slice(xs, start, end): expects Int bounds")
			}
			s, e := clampSliceBounds(lv.Len(), start.V, end.V)
			return lv.Slice(s, e), nil
		}),
		"concat": fastBuiltin("concat", -1, func(rt *Runtime, args []Value) (Value, error) {
			return concatLists(args, true)
		}),
		"reverse": fastBuiltin("reverse", 1, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("reverse", args[0])
			if err != nil {
				return nil, err
			}
			n := lv.Len()
			out := make([]Value, n)
			lv.ForEach(func(i int, el Value) bool {
				out[n-1-i] = el
				return true
			})
			return NewListVal(out), nil
		}),
		"contains": fastBuiltin("contains", 2, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("contains", args[0])
			if err != nil {
				return nil, err
			}
			found := false
			lv.ForEach(func(_ int, el Value) bool {
				if el.Equal(args[1]) {
					found = true
					return false
				}
				return true
			})
			return boxBool(found), nil
		}),
		"index_of": fastBuiltin("index_of", 2, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("index_of", args[0])
			if err != nil {
				return nil, err
			}
			foundIdx := int64(-1)
			lv.ForEach(func(i int, el Value) bool {
				if el.Equal(args[1]) {
					foundIdx = int64(i)
					return false
				}
				return true
			})
			return boxInt(foundIdx), nil
		}),
		"take": fastBuiltin("take", 2, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("take", args[0])
			if err != nil {
				return nil, err
			}
			cnt, ok := args[1].(IntVal)
			if !ok {
				return nil, fmt.Errorf("list.take(xs, n): expects Int, got %s", args[1].TypeName())
			}
			n := lv.Len()
			if cnt.V <= 0 || n == 0 {
				return emptyListVal, nil
			}
			k := n
			if cnt.V < int64(n) {
				k = int(cnt.V)
			}
			return lv.Slice(0, k), nil
		}),
		"drop": fastBuiltin("drop", 2, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("drop", args[0])
			if err != nil {
				return nil, err
			}
			cnt, ok := args[1].(IntVal)
			if !ok {
				return nil, fmt.Errorf("list.drop(xs, n): expects Int, got %s", args[1].TypeName())
			}
			n := lv.Len()
			if cnt.V <= 0 {
				return lv, nil
			}
			if cnt.V >= int64(n) {
				return emptyListVal, nil
			}
			return lv.Slice(int(cnt.V), n), nil
		}),
		"join": fastBuiltin("join", 2, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("join", args[0])
			if err != nil {
				return nil, err
			}
			sep, ok := args[1].(StrVal)
			if !ok {
				return nil, fmt.Errorf("list.join(xs, sep): expects Str, got %s", args[1].TypeName())
			}
			parts := make([]string, lv.Len())
			lv.ForEach(func(i int, el Value) bool {
				parts[i] = el.Display()
				return true
			})
			return StrVal{V: strings.Join(parts, sep.V)}, nil
		}),
		"zip": fastBuiltin("zip", 2, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("zip", args[0])
			if err != nil {
				return nil, err
			}
			other, err := asList("zip", args[1])
			if err != nil {
				return nil, err
			}
			zn := lv.Len()
			if other.Len() < zn {
				zn = other.Len()
			}
			out := newListBuilder(zn)
			for i := 0; i < zn; i++ {
				out.append(&TupleVal{Elems: []Value{lv.Get(i), other.Get(i)}})
			}
			return out.finish(), nil
		}),
		"enumerate": fastBuiltin("enumerate", 1, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("enumerate", args[0])
			if err != nil {
				return nil, err
			}
			out := newListBuilder(lv.Len())
			lv.ForEach(func(i int, el Value) bool { out.append(&TupleVal{Elems: []Value{boxInt(int64(i)), el}}); return true })
			return out.finish(), nil
		}),
		"distinct": fastBuiltin("distinct", 1, func(rt *Runtime, args []Value) (Value, error) {
			lv, err := asList("distinct", args[0])
			if err != nil {
				return nil, err
			}
			n := lv.Len()
			seen := make(map[string]struct{}, n)
			out := make([]Value, 0, n)
			lv.ForEach(func(_ int, el Value) bool {
				if k, ok := distinctKey(el); ok {
					if _, dup := seen[k]; dup {
						return true
					}
					seen[k] = struct{}{}
					out = append(out, el)
					return true
				}
				dup := false
				for _, prev := range out {
					if prev.Equal(el) {
						dup = true
						break
					}
				}
				if !dup {
					out = append(out, el)
				}
				return true
			})
			return NewListVal(out), nil
		}),
		"filled": fastBuiltin("filled", 2, func(rt *Runtime, args []Value) (Value, error) {
			nv, ok := args[0].(IntVal)
			if !ok {
				return nil, fmt.Errorf("list.filled(n, val): count must be Int, got %s", args[0].TypeName())
			}
			if nv.V < 0 {
				return nil, fmt.Errorf("list.filled(n, val): count cannot be negative (%d)", nv.V)
			}
			return NewFilledListVal(int(nv.V), unwrapOrMarkEscape(args[1])), nil
		}),
	}
}

// A string slice is indexed by rune. Positive positions count from the
// left, negative ones from the right. Stay in the original UTF-8 bytes
// until both bounds have been found, even for a very small suffix.
func runeOffset(s string, index int64) int {
	if index < 0 {
		i := len(s)
		for index < 0 && i > 0 {
			_, n := utf8.DecodeLastRuneInString(s[:i])
			i -= n
			index++
		}
		return i
	}
	for i := range s {
		if index == 0 {
			return i
		}
		index--
	}
	return len(s)
}

func sliceString(s string, start, end int64) string {
	var lo, hi int
	switch {
	case start >= 0 && end >= 0:
		if end <= start {
			return ""
		}
		lo = runeOffset(s, start)
		hi = lo + runeOffset(s[lo:], end-start)
	case start < 0 && end < 0:
		if end <= start {
			return ""
		}
		hi = runeOffset(s, end)
		lo = runeOffset(s[:hi], start-end)
	default:
		lo, hi = runeOffset(s, start), runeOffset(s, end)
	}
	if lo >= hi {
		return ""
	}
	part := s[lo:hi]
	// bytes.to_str can supply arbitrary bytes. Preserve one replacement
	// character per malformed byte as in string([]rune(s)[start:end]).
	if !utf8.ValidString(part) {
		return string([]rune(part))
	}
	if len(part) == len(s) {
		return s
	}
	return strings.Clone(part)
}

var asciiStrings = func() (items [utf8.RuneSelf]Value) {
	for i := range items {
		items[i] = StrVal{V: string(rune(i))}
	}
	return
}()

// builtinStrPrimitives returns the Go-implemented built-in nested defs merged onto `str`.
func builtinStrPrimitives() map[string]*BuiltinDef {
	asStr := func(name string, v Value) (string, error) {
		sv, ok := v.(StrVal)
		if !ok {
			return "", fmt.Errorf("str.%s: expected Str, got %s", name, v.TypeName())
		}
		return sv.V, nil
	}

	return map[string]*BuiltinDef{
		"len": fastBuiltin("len", 1, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("len", args[0])
			if err != nil {
				return nil, err
			}
			return boxInt(int64(utf8.RuneCountInString(s))), nil
		}),
		"byte_len": fastBuiltin("byte_len", 1, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("byte_len", args[0])
			if err != nil {
				return nil, err
			}
			return boxInt(int64(len(s))), nil
		}),
		"is_empty": fastBuiltin("is_empty", 1, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("is_empty", args[0])
			if err != nil {
				return nil, err
			}
			return boxBool(len(s) == 0), nil
		}),
		"upper": fastBuiltin("upper", 1, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("upper", args[0])
			if err != nil {
				return nil, err
			}
			return StrVal{V: strings.ToUpper(s)}, nil
		}),
		"lower": fastBuiltin("lower", 1, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("lower", args[0])
			if err != nil {
				return nil, err
			}
			return StrVal{V: strings.ToLower(s)}, nil
		}),
		"trim": fastBuiltin("trim", 1, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("trim", args[0])
			if err != nil {
				return nil, err
			}
			return StrVal{V: strings.TrimSpace(s)}, nil
		}),
		"trim_prefix": fastBuiltin("trim_prefix", 2, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("trim_prefix", args[0])
			if err != nil {
				return nil, err
			}
			pre, err := asStr("trim_prefix", args[1])
			if err != nil {
				return nil, err
			}
			return StrVal{V: strings.TrimPrefix(s, pre)}, nil
		}),
		"trim_suffix": fastBuiltin("trim_suffix", 2, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("trim_suffix", args[0])
			if err != nil {
				return nil, err
			}
			suf, err := asStr("trim_suffix", args[1])
			if err != nil {
				return nil, err
			}
			return StrVal{V: strings.TrimSuffix(s, suf)}, nil
		}),
		"contains": fastBuiltin("contains", 2, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("contains", args[0])
			if err != nil {
				return nil, err
			}
			sub, err := asStr("contains", args[1])
			if err != nil {
				return nil, err
			}
			return boxBool(strings.Contains(s, sub)), nil
		}),
		"starts_with": fastBuiltin("starts_with", 2, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("starts_with", args[0])
			if err != nil {
				return nil, err
			}
			pre, err := asStr("starts_with", args[1])
			if err != nil {
				return nil, err
			}
			return boxBool(strings.HasPrefix(s, pre)), nil
		}),
		"ends_with": fastBuiltin("ends_with", 2, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("ends_with", args[0])
			if err != nil {
				return nil, err
			}
			suf, err := asStr("ends_with", args[1])
			if err != nil {
				return nil, err
			}
			return boxBool(strings.HasSuffix(s, suf)), nil
		}),
		"split": fastBuiltin("split", 2, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("split", args[0])
			if err != nil {
				return nil, err
			}
			sep, err := asStr("split", args[1])
			if err != nil {
				return nil, err
			}
			parts := strings.SplitSeq(s, sep)
			if sep == "" {
				parts = strings.FieldsSeq(s)
			}
			out := newListBuilder(1)
			for p := range parts {
				out.append(StrVal{V: p})
			}
			return out.finish(), nil
		}),
		"replace": fastBuiltin("replace", 3, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("replace", args[0])
			if err != nil {
				return nil, err
			}
			oldS, err := asStr("replace", args[1])
			if err != nil {
				return nil, err
			}
			newS, err := asStr("replace", args[2])
			if err != nil {
				return nil, err
			}
			return StrVal{V: strings.ReplaceAll(s, oldS, newS)}, nil
		}),
		"slice": fastBuiltin("slice", 3, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("slice", args[0])
			if err != nil {
				return nil, err
			}
			start, ok1 := args[1].(IntVal)
			end, ok2 := args[2].(IntVal)
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("str.slice(s, start, end): expects Int bounds")
			}
			return StrVal{V: sliceString(s, start.V, end.V)}, nil
		}),
		"chars": fastBuiltin("chars", 1, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("chars", args[0])
			if err != nil {
				return nil, err
			}
			out := newListBuilder(len(s))
			for _, r := range s {
				if r < utf8.RuneSelf {
					out.append(asciiStrings[r])
				} else {
					out.append(StrVal{V: string(r)})
				}
			}
			return out.finish(), nil
		}),
		"index_of": fastBuiltin("index_of", 2, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("index_of", args[0])
			if err != nil {
				return nil, err
			}
			sub, err := asStr("index_of", args[1])
			if err != nil {
				return nil, err
			}
			byteIdx := strings.Index(s, sub)
			if byteIdx < 0 {
				return boxInt(-1), nil
			}
			return boxInt(int64(utf8.RuneCountInString(s[:byteIdx]))), nil
		}),
		"repeat": fastBuiltin("repeat", 2, func(rt *Runtime, args []Value) (Value, error) {
			s, err := asStr("repeat", args[0])
			if err != nil {
				return nil, err
			}
			cnt, ok := args[1].(IntVal)
			if !ok {
				return nil, fmt.Errorf("str.repeat(s, n): count must be Int, got %s", args[1].TypeName())
			}
			if cnt.V < 0 {
				return nil, fmt.Errorf("str.repeat(s, n): count cannot be negative (%d)", cnt.V)
			}
			if cnt.V == 0 || s == "" {
				return StrVal{V: ""}, nil
			}
			const maxRepeatBytes = 16 * 1024 * 1024
			if int64(len(s)) > maxRepeatBytes/cnt.V {
				return nil, fmt.Errorf("str.repeat: result exceeds max size")
			}
			return StrVal{V: strings.Repeat(s, int(cnt.V))}, nil
		}),
	}
}

// builtinTupleModule exposes immutable Tuple operations as pure built-in defs (`tuple.*`).
func builtinTupleModule() *BuiltinDef {
	asTuple := func(name string, v Value) (*TupleVal, error) {
		tv, ok := v.(*TupleVal)
		if !ok {
			return nil, newRuntimeErr(ErrType, token.Pos{}, "tuple.%s: expected Tuple, got %s", name, v.TypeName())
		}
		return tv, nil
	}

	return &BuiltinDef{
		Name:       "tuple",
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"len": fastBuiltin("len", 1, func(rt *Runtime, args []Value) (Value, error) {
				tv, err := asTuple("len", args[0])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(len(tv.Elems))), nil
			}),
			"get": fastBuiltin("get", 2, func(rt *Runtime, args []Value) (Value, error) {
				tv, err := asTuple("get", args[0])
				if err != nil {
					return nil, err
				}
				idxVal, ok := args[1].(IntVal)
				if !ok {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "tuple.get(t, i): index must be Int, got %s", args[1].TypeName())
				}
				idx, inBounds := normalizeIndex(len(tv.Elems), idxVal.V)
				if !inBounds {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "tuple.get(%d) out of range for tuple of length %d", idxVal.V, len(tv.Elems))
				}
				return tv.Elems[idx], nil
			}),
			"first": fastBuiltin("first", 1, func(rt *Runtime, args []Value) (Value, error) {
				tv, err := asTuple("first", args[0])
				if err != nil {
					return nil, err
				}
				if len(tv.Elems) < 1 {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "tuple.first: called on empty tuple")
				}
				return tv.Elems[0], nil
			}),
			"second": fastBuiltin("second", 1, func(rt *Runtime, args []Value) (Value, error) {
				tv, err := asTuple("second", args[0])
				if err != nil {
					return nil, err
				}
				if len(tv.Elems) < 2 {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "tuple.second: called on tuple of length %d", len(tv.Elems))
				}
				return tv.Elems[1], nil
			}),
			"to_list": fastBuiltin("to_list", 1, func(rt *Runtime, args []Value) (Value, error) {
				tv, err := asTuple("to_list", args[0])
				if err != nil {
					return nil, err
				}
				return NewListVal(tv.Elems), nil
			}),
		},
	}
}

// builtinFloatModule exposes Float operations as pure built-in defs (`float.*`).
func builtinFloatModule() *BuiltinDef {
	asFloat := func(name string, v Value) (float64, error) {
		f, ok := numToFloat(v)
		if !ok {
			return 0, fmt.Errorf("float.%s: expected Float or Int, got %s", name, v.TypeName())
		}
		return f, nil
	}

	return &BuiltinDef{
		Name:       "float",
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"is_nan": fastBuiltin("is_nan", 1, func(rt *Runtime, args []Value) (Value, error) {
				f, err := asFloat("is_nan", args[0])
				if err != nil {
					return nil, err
				}
				return boxBool(math.IsNaN(f)), nil
			}),
			"is_inf": fastBuiltin("is_inf", 1, func(rt *Runtime, args []Value) (Value, error) {
				f, err := asFloat("is_inf", args[0])
				if err != nil {
					return nil, err
				}
				return boxBool(math.IsInf(f, 0)), nil
			}),
			"is_finite": fastBuiltin("is_finite", 1, func(rt *Runtime, args []Value) (Value, error) {
				f, err := asFloat("is_finite", args[0])
				if err != nil {
					return nil, err
				}
				return boxBool(!math.IsNaN(f) && !math.IsInf(f, 0)), nil
			}),
			"abs": fastBuiltin("abs", 1, func(rt *Runtime, args []Value) (Value, error) {
				f, err := asFloat("abs", args[0])
				if err != nil {
					return nil, err
				}
				return FloatVal{V: math.Abs(f)}, nil
			}),
			"neg": fastBuiltin("neg", 1, func(rt *Runtime, args []Value) (Value, error) {
				f, err := asFloat("neg", args[0])
				if err != nil {
					return nil, err
				}
				return FloatVal{V: -f}, nil
			}),
			"sign": fastBuiltin("sign", 1, func(rt *Runtime, args []Value) (Value, error) {
				f, err := asFloat("sign", args[0])
				if err != nil {
					return nil, err
				}
				if math.IsNaN(f) {
					return FloatVal{V: math.NaN()}, nil
				}
				if f < 0 {
					return boxInt(-1), nil
				}
				if f > 0 {
					return boxInt(1), nil
				}
				return boxInt(0), nil
			}),
			"floor": fastBuiltin("floor", 1, func(rt *Runtime, args []Value) (Value, error) {
				f, err := asFloat("floor", args[0])
				if err != nil {
					return nil, err
				}
				n, err := floatToInt64("float.floor", math.Floor(f))
				if err != nil {
					return nil, err
				}
				return boxInt(n), nil
			}),
			"ceil": fastBuiltin("ceil", 1, func(rt *Runtime, args []Value) (Value, error) {
				f, err := asFloat("ceil", args[0])
				if err != nil {
					return nil, err
				}
				n, err := floatToInt64("float.ceil", math.Ceil(f))
				if err != nil {
					return nil, err
				}
				return boxInt(n), nil
			}),
			"round": fastBuiltin("round", 1, func(rt *Runtime, args []Value) (Value, error) {
				f, err := asFloat("round", args[0])
				if err != nil {
					return nil, err
				}
				n, err := floatToInt64("float.round", math.Round(f))
				if err != nil {
					return nil, err
				}
				return boxInt(n), nil
			}),
			"sqrt": fastBuiltin("sqrt", 1, func(rt *Runtime, args []Value) (Value, error) {
				f, err := asFloat("sqrt", args[0])
				if err != nil {
					return nil, err
				}
				if f < 0 {
					return nil, fmt.Errorf("float.sqrt: cannot take sqrt of negative number %g", f)
				}
				return FloatVal{V: math.Sqrt(f)}, nil
			}),
			"pow": fastBuiltin("pow", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asFloat("pow", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asFloat("pow", args[1])
				if err != nil {
					return nil, err
				}
				return FloatVal{V: math.Pow(a, b)}, nil
			}),
			"clamp": fastBuiltin("clamp", 3, func(rt *Runtime, args []Value) (Value, error) {
				x, err := asFloat("clamp", args[0])
				if err != nil {
					return nil, err
				}
				lo, err := asFloat("clamp", args[1])
				if err != nil {
					return nil, err
				}
				hi, err := asFloat("clamp", args[2])
				if err != nil {
					return nil, err
				}
				if lo > hi {
					return nil, fmt.Errorf("float.clamp: lo (%g) > hi (%g)", lo, hi)
				}
				if x < lo {
					return FloatVal{V: lo}, nil
				}
				if x > hi {
					return FloatVal{V: hi}, nil
				}
				return FloatVal{V: x}, nil
			}),
			"min": fastBuiltin("min", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asFloat("min", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asFloat("min", args[1])
				if err != nil {
					return nil, err
				}
				return FloatVal{V: math.Min(a, b)}, nil
			}),
			"max": fastBuiltin("max", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asFloat("max", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asFloat("max", args[1])
				if err != nil {
					return nil, err
				}
				return FloatVal{V: math.Max(a, b)}, nil
			}),
			"format_jcs": fastBuiltin("format_jcs", 1, func(rt *Runtime, args []Value) (Value, error) {
				f, err := asFloat("format_jcs", args[0])
				if err != nil {
					return nil, err
				}
				s, err := formatFloatJCS(f)
				if err != nil {
					return nil, err
				}
				return StrVal{V: s}, nil
			}),
			"to_bits": fastBuiltin("to_bits", 1, func(rt *Runtime, args []Value) (Value, error) {
				f, err := asFloat("to_bits", args[0])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(math.Float64bits(f))), nil
			}),
			"from_bits": fastBuiltin("from_bits", 1, func(rt *Runtime, args []Value) (Value, error) {
				iv, ok := args[0].(IntVal)
				if !ok {
					return nil, fmt.Errorf("float.from_bits: expected Int, got %s", args[0].TypeName())
				}
				return FloatVal{V: math.Float64frombits(uint64(iv.V))}, nil
			}),
			"to_bits32": fastBuiltin("to_bits32", 1, func(rt *Runtime, args []Value) (Value, error) {
				f, err := asFloat("to_bits32", args[0])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(math.Float32bits(float32(f)))), nil
			}),
			"from_bits32": fastBuiltin("from_bits32", 1, func(rt *Runtime, args []Value) (Value, error) {
				iv, ok := args[0].(IntVal)
				if !ok {
					return nil, fmt.Errorf("float.from_bits32: expected Int, got %s", args[0].TypeName())
				}
				return FloatVal{V: float64(math.Float32frombits(uint32(iv.V)))}, nil
			}),
		},
	}
}

// formatFloatJCS formats a finite IEEE-754 float64 strictly per ECMAScript / RFC 8785 §3.2.2.3.
func formatFloatJCS(f float64) (string, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", fmt.Errorf("float.format_jcs: non-finite number %v", f)
	}
	if f == 0 {
		return "0", nil
	}
	neg := f < 0
	if neg {
		f = -f
	}
	raw := strconv.FormatFloat(f, 'e', -1, 64)
	eIdx := strings.IndexByte(raw, 'e')
	mant := raw[:eIdx]
	exp, err := strconv.Atoi(raw[eIdx+1:])
	if err != nil {
		return "", err
	}
	digits := strings.ReplaceAll(mant, ".", "")
	k := len(digits)
	n := exp + 1 // ES6 Number::toString n: 10^(n-1) <= f < 10^n

	var out string
	switch {
	case k <= n && n <= 21:
		out = digits + strings.Repeat("0", n-k)
	case 0 < n && n < k && n <= 21:
		out = digits[:n] + "." + digits[n:]
	case -5 <= n && n <= 0:
		out = "0." + strings.Repeat("0", -n) + digits
	default:
		head := digits[:1]
		if k > 1 {
			head += "." + digits[1:]
		}
		if exp >= 0 {
			out = head + "e+" + strconv.Itoa(exp)
		} else {
			out = head + "e-" + strconv.Itoa(-exp)
		}
	}
	if neg {
		return "-" + out, nil
	}
	return out, nil
}

// builtinIntModule exposes Int operations as pure built-in defs (`int.*`).
func builtinIntModule() *BuiltinDef {
	asInt := func(name string, v Value) (int64, error) {
		iv, ok := v.(IntVal)
		if !ok {
			return 0, fmt.Errorf("int.%s: expected Int, got %s", name, v.TypeName())
		}
		return iv.V, nil
	}

	return &BuiltinDef{
		Name:       "int",
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"is_even": fastBuiltin("is_even", 1, func(rt *Runtime, args []Value) (Value, error) {
				n, err := asInt("is_even", args[0])
				if err != nil {
					return nil, err
				}
				return boxBool(n%2 == 0), nil
			}),
			"is_odd": fastBuiltin("is_odd", 1, func(rt *Runtime, args []Value) (Value, error) {
				n, err := asInt("is_odd", args[0])
				if err != nil {
					return nil, err
				}
				return boxBool(n%2 != 0), nil
			}),
			"abs": fastBuiltin("abs", 1, func(rt *Runtime, args []Value) (Value, error) {
				n, err := asInt("abs", args[0])
				if err != nil {
					return nil, err
				}
				if n == math.MinInt64 {
					return nil, fmt.Errorf("int.abs: overflow for MinInt64")
				}
				if n < 0 {
					return boxInt(-n), nil
				}
				return boxInt(n), nil
			}),
			"neg": fastBuiltin("neg", 1, func(rt *Runtime, args []Value) (Value, error) {
				n, err := asInt("neg", args[0])
				if err != nil {
					return nil, err
				}
				return boxInt(-n), nil
			}),
			"sign": fastBuiltin("sign", 1, func(rt *Runtime, args []Value) (Value, error) {
				n, err := asInt("sign", args[0])
				if err != nil {
					return nil, err
				}
				if n < 0 {
					return boxInt(-1), nil
				}
				if n > 0 {
					return boxInt(1), nil
				}
				return boxInt(0), nil
			}),
			"pow": fastBuiltin("pow", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("pow", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("pow", args[1])
				if err != nil {
					return nil, err
				}
				if b < 0 {
					return FloatVal{V: math.Pow(float64(a), float64(b))}, nil
				}
				return boxInt(intPow(a, b)), nil
			}),
			"clamp": fastBuiltin("clamp", 3, func(rt *Runtime, args []Value) (Value, error) {
				x, err := asInt("clamp", args[0])
				if err != nil {
					return nil, err
				}
				lo, err := asInt("clamp", args[1])
				if err != nil {
					return nil, err
				}
				hi, err := asInt("clamp", args[2])
				if err != nil {
					return nil, err
				}
				if lo > hi {
					return nil, fmt.Errorf("int.clamp: lo (%d) > hi (%d)", lo, hi)
				}
				if x < lo {
					return boxInt(lo), nil
				}
				if x > hi {
					return boxInt(hi), nil
				}
				return boxInt(x), nil
			}),
			"min": fastBuiltin("min", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("min", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("min", args[1])
				if err != nil {
					return nil, err
				}
				if a < b {
					return boxInt(a), nil
				}
				return boxInt(b), nil
			}),
			"max": fastBuiltin("max", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("max", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("max", args[1])
				if err != nil {
					return nil, err
				}
				if a > b {
					return boxInt(a), nil
				}
				return boxInt(b), nil
			}),
			"bit_and": fastBuiltin("bit_and", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("bit_and", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("bit_and", args[1])
				if err != nil {
					return nil, err
				}
				return boxInt(a & b), nil
			}),
			"bit_or": fastBuiltin("bit_or", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("bit_or", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("bit_or", args[1])
				if err != nil {
					return nil, err
				}
				return boxInt(a | b), nil
			}),
			"bit_xor": fastBuiltin("bit_xor", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("bit_xor", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("bit_xor", args[1])
				if err != nil {
					return nil, err
				}
				return boxInt(a ^ b), nil
			}),
			"bit_not": fastBuiltin("bit_not", 1, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("bit_not", args[0])
				if err != nil {
					return nil, err
				}
				return boxInt(^a), nil
			}),
			"shl": fastBuiltin("shl", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("shl", args[0])
				if err != nil {
					return nil, err
				}
				s, err := asInt("shl", args[1])
				if err != nil {
					return nil, err
				}
				if s < 0 || s >= 64 {
					return boxInt(0), nil
				}
				return boxInt(int64(uint64(a) << uint(s))), nil
			}),
			"shr": fastBuiltin("shr", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("shr", args[0])
				if err != nil {
					return nil, err
				}
				s, err := asInt("shr", args[1])
				if err != nil {
					return nil, err
				}
				if s < 0 {
					return boxInt(0), nil
				}
				if s >= 64 {
					if a < 0 {
						return boxInt(-1), nil
					}
					return boxInt(0), nil
				}
				return boxInt(a >> uint(s)), nil
			}),
			"ushr": fastBuiltin("ushr", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("ushr", args[0])
				if err != nil {
					return nil, err
				}
				s, err := asInt("ushr", args[1])
				if err != nil {
					return nil, err
				}
				if s < 0 || s >= 64 {
					return boxInt(0), nil
				}
				return boxInt(int64(uint64(a) >> uint(s))), nil
			}),
			"add_wrap": fastBuiltin("add_wrap", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("add_wrap", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("add_wrap", args[1])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(uint64(a) + uint64(b))), nil
			}),
			"mul_wrap": fastBuiltin("mul_wrap", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("mul_wrap", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("mul_wrap", args[1])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(uint64(a) * uint64(b))), nil
			}),
			"to_hex": fastBuiltin("to_hex", -1, func(rt *Runtime, args []Value) (Value, error) {
				if len(args) != 1 && len(args) != 2 {
					return nil, fmt.Errorf("int.to_hex(n[, width]) expects 1 or 2 arguments, got %d", len(args))
				}
				n, err := asInt("to_hex", args[0])
				if err != nil {
					return nil, err
				}
				w := 0
				if len(args) == 2 {
					wv, err := asInt("to_hex", args[1])
					if err != nil {
						return nil, err
					}
					if wv > 0 {
						w = int(wv)
					}
				}
				s := strconv.FormatUint(uint64(n), 16)
				if len(s) < w {
					s = strings.Repeat("0", w-len(s)) + s
				}
				return StrVal{V: s}, nil
			}),
			"to_hex_upper": fastBuiltin("to_hex_upper", -1, func(rt *Runtime, args []Value) (Value, error) {
				if len(args) != 1 && len(args) != 2 {
					return nil, fmt.Errorf("int.to_hex_upper(n[, width]) expects 1 or 2 arguments, got %d", len(args))
				}
				n, err := asInt("to_hex_upper", args[0])
				if err != nil {
					return nil, err
				}
				w := 0
				if len(args) == 2 {
					wv, err := asInt("to_hex_upper", args[1])
					if err != nil {
						return nil, err
					}
					if wv > 0 {
						w = int(wv)
					}
				}
				s := strings.ToUpper(strconv.FormatUint(uint64(n), 16))
				if len(s) < w {
					s = strings.Repeat("0", w-len(s)) + s
				}
				return StrVal{V: s}, nil
			}),
			"parse_u64_hex": fastBuiltin("parse_u64_hex", 1, func(rt *Runtime, args []Value) (Value, error) {
				var raw string
				switch x := args[0].(type) {
				case StrVal:
					raw = x.V
				case *BytesVal:
					raw = string(x.Bytes())
				default:
					return rt.makeResultNode("err", StrVal{V: fmt.Sprintf("int.parse_u64_hex: expected Str or Bytes, got %s", args[0].TypeName())})
				}
				if len(raw) == 0 || len(raw) > 16 {
					return rt.makeResultNode("err", StrVal{V: fmt.Sprintf("invalid u64 hex: %q", raw)})
				}
				for i := 0; i < len(raw); i++ {
					c := raw[i]
					if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
						return rt.makeResultNode("err", StrVal{V: fmt.Sprintf("invalid u64 hex: %q", raw)})
					}
				}
				u, err := strconv.ParseUint(raw, 16, 64)
				if err != nil {
					return rt.makeResultNode("err", StrVal{V: err.Error()})
				}
				return rt.makeResultNode("ok", boxInt(int64(u)))
			}),
			"parse_radix": fastBuiltin("parse_radix", 2, func(rt *Runtime, args []Value) (Value, error) {
				var raw string
				switch x := args[0].(type) {
				case StrVal:
					raw = x.V
				case *BytesVal:
					raw = string(x.Bytes())
				default:
					return rt.makeResultNode("err", StrVal{V: fmt.Sprintf("int.parse_radix: expected Str or Bytes, got %s", args[0].TypeName())})
				}
				base, err := asInt("parse_radix", args[1])
				if err != nil {
					return nil, err
				}
				if base < 2 || base > 36 {
					return rt.makeResultNode("err", StrVal{V: fmt.Sprintf("invalid radix: %d", base)})
				}
				n, err := strconv.ParseInt(raw, int(base), 64)
				if err != nil {
					return rt.makeResultNode("err", StrVal{V: err.Error()})
				}
				return rt.makeResultNode("ok", boxInt(n))
			}),
		},
	}
}
