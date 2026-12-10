package eval

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// compareNums compares two Soli values (Int, Float, Str, Bool, List, Tuple).
// Used by eval.go comparison operators and pure builtins.
func compareNums(a, b Value) (int, error) {
	return Compare(a, b)
}

// evalValueMethod dispatches built-in immutable methods on all Soli value types.
func evalValueMethod(target Value, name string, args []Value) (Value, error) {
	if target == nil {
		target = NilVal{}
	}

	var (
		res Value
		err error
		ok  bool
	)

	switch v := target.(type) {
	case IntVal:
		res, ok, err = evalIntMethod(v, name, args)
	case FloatVal:
		res, ok, err = evalFloatMethod(v, name, args)
	case BoolVal:
		res, ok, err = evalBoolMethod(v, name, args)
	case StrVal:
		res, ok, err = evalStrMethod(v, name, args)
	case *BytesVal:
		res, ok, err = evalBytesMethod(v, name, args)
	case *ByteBufVal:
		res, ok, err = evalByteBufMethod(v, name, args)
	case *MutListVal:
		res, ok, err = evalMutListMethod(v, name, args)
	case *STRefVal:
		res, ok, err = evalSTRefMethod(v, name, args)
	case *FileHandleVal:
		res, ok, err = evalFileHandleMethod(v, name, args)
	case *ListVal:
		res, ok, err = evalListMethod(v, name, args)
	case *TupleVal:
		res, ok, err = evalTupleMethod(v, name, args)
	case *RecordVal:
		res, ok, err = evalRecordMethod(v, name, args)
	case NilVal:
		// Nil-specific methods (is_nil, to_str) are handled by the universal fallback below.
	}
	if ok {
		return res, err
	}

	// Universal fallback methods available on any Value.
	switch name {
	case "type_name":
		if err := requireArgs(target.TypeName(), name, args, 0); err != nil {
			return nil, err
		}
		return StrVal{V: target.TypeName()}, nil
	case "is_nil":
		if err := requireArgs(target.TypeName(), name, args, 0); err != nil {
			return nil, err
		}
		_, isNil := target.(NilVal)
		return BoolVal{V: isNil}, nil
	case "to_str":
		if err := requireArgs(target.TypeName(), name, args, 0); err != nil {
			return nil, err
		}
		return StrVal{V: target.Display()}, nil
	}

	return nil, fmt.Errorf("%s has no method %q", target.TypeName(), name)
}

func requireArgs(typeName, method string, args []Value, want int) error {
	if len(args) != want {
		return fmt.Errorf("%s:%s() takes %d argument(s), got %d", typeName, method, want, len(args))
	}
	return nil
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

func floatToIntChecked(f float64, ctx string) (IntVal, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return IntVal{}, fmt.Errorf("%s: cannot convert %v to Int", ctx, f)
	}
	if f < minInt64Float || f >= maxInt64PlusOneFloat {
		return IntVal{}, fmt.Errorf("%s: float %g out of Int range", ctx, f)
	}
	return IntVal{V: int64(f)}, nil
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

func evalIntMethod(v IntVal, name string, args []Value) (Value, bool, error) {
	switch name {
	case "abs":
		if err := requireArgs("Int", name, args, 0); err != nil {
			return nil, true, err
		}
		if v.V == math.MinInt64 {
			return nil, true, fmt.Errorf("Int:abs() overflow for MinInt64")
		}
		if v.V < 0 {
			return IntVal{V: -v.V}, true, nil
		}
		return v, true, nil

	case "neg":
		if err := requireArgs("Int", name, args, 0); err != nil {
			return nil, true, err
		}
		return IntVal{V: -v.V}, true, nil

	case "sign":
		if err := requireArgs("Int", name, args, 0); err != nil {
			return nil, true, err
		}
		if v.V < 0 {
			return IntVal{V: -1}, true, nil
		}
		if v.V > 0 {
			return IntVal{V: 1}, true, nil
		}
		return IntVal{V: 0}, true, nil

	case "is_even":
		if err := requireArgs("Int", name, args, 0); err != nil {
			return nil, true, err
		}
		return BoolVal{V: v.V%2 == 0}, true, nil

	case "is_odd":
		if err := requireArgs("Int", name, args, 0); err != nil {
			return nil, true, err
		}
		return BoolVal{V: v.V%2 != 0}, true, nil

	case "pow":
		if err := requireArgs("Int", name, args, 1); err != nil {
			return nil, true, err
		}
		switch e := args[0].(type) {
		case IntVal:
			if e.V >= 0 {
				return IntVal{V: intPow(v.V, e.V)}, true, nil
			}
			return FloatVal{V: math.Pow(float64(v.V), float64(e.V))}, true, nil
		case FloatVal:
			return FloatVal{V: math.Pow(float64(v.V), e.V)}, true, nil
		default:
			return nil, true, fmt.Errorf("Int:pow(e) expects Int or Float, got %s", args[0].TypeName())
		}

	case "clamp":
		if err := requireArgs("Int", name, args, 2); err != nil {
			return nil, true, err
		}
		lo, hi := args[0], args[1]
		if !isNumVal(lo) || !isNumVal(hi) {
			return nil, true, fmt.Errorf("Int:clamp(lo, hi) expects numeric bounds, got %s and %s", lo.TypeName(), hi.TypeName())
		}
		boundCmp, err := Compare(lo, hi)
		if err != nil {
			return nil, true, fmt.Errorf("Int:clamp(lo, hi): %w", err)
		}
		if boundCmp > 0 {
			return nil, true, fmt.Errorf("Int:clamp(lo, hi): lo (%s) must be <= hi (%s)", lo.Display(), hi.Display())
		}
		loCmp, err := Compare(v, lo)
		if err != nil {
			return nil, true, err
		}
		if loCmp < 0 {
			return lo, true, nil
		}
		hiCmp, err := Compare(v, hi)
		if err != nil {
			return nil, true, err
		}
		if hiCmp > 0 {
			return hi, true, nil
		}
		return v, true, nil

	case "min":
		if err := requireArgs("Int", name, args, 1); err != nil {
			return nil, true, err
		}
		if !isNumVal(args[0]) {
			return nil, true, fmt.Errorf("Int:min(o) expects Int or Float, got %s", args[0].TypeName())
		}
		cmp, err := Compare(v, args[0])
		if err != nil {
			return nil, true, err
		}
		if cmp <= 0 {
			return v, true, nil
		}
		return args[0], true, nil

	case "max":
		if err := requireArgs("Int", name, args, 1); err != nil {
			return nil, true, err
		}
		if !isNumVal(args[0]) {
			return nil, true, fmt.Errorf("Int:max(o) expects Int or Float, got %s", args[0].TypeName())
		}
		cmp, err := Compare(v, args[0])
		if err != nil {
			return nil, true, err
		}
		if cmp >= 0 {
			return v, true, nil
		}
		return args[0], true, nil

	case "to_float":
		if err := requireArgs("Int", name, args, 0); err != nil {
			return nil, true, err
		}
		return FloatVal{V: float64(v.V)}, true, nil

	case "to_int":
		if err := requireArgs("Int", name, args, 0); err != nil {
			return nil, true, err
		}
		return v, true, nil
	}
	return nil, false, nil
}

func evalFloatMethod(v FloatVal, name string, args []Value) (Value, bool, error) {
	switch name {
	case "abs":
		if err := requireArgs("Float", name, args, 0); err != nil {
			return nil, true, err
		}
		return FloatVal{V: math.Abs(v.V)}, true, nil

	case "neg":
		if err := requireArgs("Float", name, args, 0); err != nil {
			return nil, true, err
		}
		return FloatVal{V: -v.V}, true, nil

	case "sign":
		if err := requireArgs("Float", name, args, 0); err != nil {
			return nil, true, err
		}
		if math.IsNaN(v.V) {
			return FloatVal{V: math.NaN()}, true, nil
		}
		if v.V < 0 {
			return IntVal{V: -1}, true, nil
		}
		if v.V > 0 {
			return IntVal{V: 1}, true, nil
		}
		return IntVal{V: 0}, true, nil

	case "floor":
		if err := requireArgs("Float", name, args, 0); err != nil {
			return nil, true, err
		}
		iv, err := floatToIntChecked(math.Floor(v.V), "Float:floor()")
		return iv, true, err

	case "ceil":
		if err := requireArgs("Float", name, args, 0); err != nil {
			return nil, true, err
		}
		iv, err := floatToIntChecked(math.Ceil(v.V), "Float:ceil()")
		return iv, true, err

	case "round":
		if err := requireArgs("Float", name, args, 0); err != nil {
			return nil, true, err
		}
		iv, err := floatToIntChecked(math.Round(v.V), "Float:round()")
		return iv, true, err

	case "sqrt":
		if err := requireArgs("Float", name, args, 0); err != nil {
			return nil, true, err
		}
		return FloatVal{V: math.Sqrt(v.V)}, true, nil

	case "pow":
		if err := requireArgs("Float", name, args, 1); err != nil {
			return nil, true, err
		}
		ef, ok := numToFloat(args[0])
		if !ok {
			return nil, true, fmt.Errorf("Float:pow(e) expects Int or Float, got %s", args[0].TypeName())
		}
		return FloatVal{V: math.Pow(v.V, ef)}, true, nil

	case "clamp":
		if err := requireArgs("Float", name, args, 2); err != nil {
			return nil, true, err
		}
		lo, hi := args[0], args[1]
		loF, ok1 := numToFloat(lo)
		hiF, ok2 := numToFloat(hi)
		if !ok1 || !ok2 {
			return nil, true, fmt.Errorf("Float:clamp(lo, hi) expects numeric bounds, got %s and %s", lo.TypeName(), hi.TypeName())
		}
		boundCmp, err := Compare(lo, hi)
		if err != nil {
			return nil, true, fmt.Errorf("Float:clamp(lo, hi): %w", err)
		}
		if boundCmp > 0 {
			return nil, true, fmt.Errorf("Float:clamp(lo, hi): lo (%s) must be <= hi (%s)", lo.Display(), hi.Display())
		}
		if math.IsNaN(v.V) {
			return FloatVal{V: math.NaN()}, true, nil
		}
		loCmp, err := Compare(v, lo)
		if err != nil {
			return nil, true, err
		}
		if loCmp < 0 {
			return FloatVal{V: loF}, true, nil
		}
		hiCmp, err := Compare(v, hi)
		if err != nil {
			return nil, true, err
		}
		if hiCmp > 0 {
			return FloatVal{V: hiF}, true, nil
		}
		return v, true, nil

	case "min":
		if err := requireArgs("Float", name, args, 1); err != nil {
			return nil, true, err
		}
		if !isNumVal(args[0]) {
			return nil, true, fmt.Errorf("Float:min(o) expects Int or Float, got %s", args[0].TypeName())
		}
		cmp, err := Compare(v, args[0])
		if err != nil {
			return nil, true, err
		}
		if cmp <= 0 {
			return v, true, nil
		}
		return args[0], true, nil

	case "max":
		if err := requireArgs("Float", name, args, 1); err != nil {
			return nil, true, err
		}
		if !isNumVal(args[0]) {
			return nil, true, fmt.Errorf("Float:max(o) expects Int or Float, got %s", args[0].TypeName())
		}
		cmp, err := Compare(v, args[0])
		if err != nil {
			return nil, true, err
		}
		if cmp >= 0 {
			return v, true, nil
		}
		return args[0], true, nil

	case "is_nan":
		if err := requireArgs("Float", name, args, 0); err != nil {
			return nil, true, err
		}
		return BoolVal{V: math.IsNaN(v.V)}, true, nil

	case "is_inf":
		if err := requireArgs("Float", name, args, 0); err != nil {
			return nil, true, err
		}
		return BoolVal{V: math.IsInf(v.V, 0)}, true, nil

	case "to_int":
		if err := requireArgs("Float", name, args, 0); err != nil {
			return nil, true, err
		}
		iv, err := floatToIntChecked(v.V, "Float:to_int()")
		return iv, true, err

	case "to_float":
		if err := requireArgs("Float", name, args, 0); err != nil {
			return nil, true, err
		}
		return v, true, nil
	}
	return nil, false, nil
}

func evalBoolMethod(v BoolVal, name string, args []Value) (Value, bool, error) {
	switch name {
	case "not":
		if err := requireArgs("Bool", name, args, 0); err != nil {
			return nil, true, err
		}
		return BoolVal{V: !v.V}, true, nil

	case "to_int":
		if err := requireArgs("Bool", name, args, 0); err != nil {
			return nil, true, err
		}
		if v.V {
			return IntVal{V: 1}, true, nil
		}
		return IntVal{V: 0}, true, nil
	}
	return nil, false, nil
}

func clampSliceBounds(n int, start64, end64 int64) (int, int) {
	n64 := int64(n)
	var s, e int64
	if start64 < 0 {
		if start64 < -n64 {
			s = 0
		} else {
			s = n64 + start64
		}
	} else if start64 > n64 {
		s = n64
	} else {
		s = start64
	}
	if end64 < 0 {
		if end64 < -n64 {
			e = 0
		} else {
			e = n64 + end64
		}
	} else if end64 > n64 {
		e = n64
	} else {
		e = end64
	}
	if s >= e {
		return 0, 0
	}
	return int(s), int(e)
}

func parseStrToInt(raw string) (int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, fmt.Errorf("cannot parse empty string as Int")
	}
	body := trimmed
	if body[0] == '+' || body[0] == '-' {
		body = body[1:]
	}
	base := 10
	if len(body) >= 2 && body[0] == '0' {
		switch body[1] {
		case 'x', 'X', 'b', 'B', 'o', 'O':
			base = 0
		}
	}
	return strconv.ParseInt(trimmed, base, 64)
}

func evalStrMethod(v StrVal, name string, args []Value) (Value, bool, error) {
	switch name {
	case "len":
		if err := requireArgs("Str", name, args, 0); err != nil {
			return nil, true, err
		}
		return IntVal{V: int64(utf8.RuneCountInString(v.V))}, true, nil

	case "byte_len":
		if err := requireArgs("Str", name, args, 0); err != nil {
			return nil, true, err
		}
		return IntVal{V: int64(len(v.V))}, true, nil

	case "is_empty":
		if err := requireArgs("Str", name, args, 0); err != nil {
			return nil, true, err
		}
		return BoolVal{V: len(v.V) == 0}, true, nil

	case "upper":
		if err := requireArgs("Str", name, args, 0); err != nil {
			return nil, true, err
		}
		return StrVal{V: strings.ToUpper(v.V)}, true, nil

	case "lower":
		if err := requireArgs("Str", name, args, 0); err != nil {
			return nil, true, err
		}
		return StrVal{V: strings.ToLower(v.V)}, true, nil

	case "trim":
		if err := requireArgs("Str", name, args, 0); err != nil {
			return nil, true, err
		}
		return StrVal{V: strings.TrimSpace(v.V)}, true, nil

	case "trim_prefix":
		if err := requireArgs("Str", name, args, 1); err != nil {
			return nil, true, err
		}
		p, ok := args[0].(StrVal)
		if !ok {
			return nil, true, fmt.Errorf("Str:trim_prefix(p) expects Str, got %s", args[0].TypeName())
		}
		return StrVal{V: strings.TrimPrefix(v.V, p.V)}, true, nil

	case "trim_suffix":
		if err := requireArgs("Str", name, args, 1); err != nil {
			return nil, true, err
		}
		s, ok := args[0].(StrVal)
		if !ok {
			return nil, true, fmt.Errorf("Str:trim_suffix(s) expects Str, got %s", args[0].TypeName())
		}
		return StrVal{V: strings.TrimSuffix(v.V, s.V)}, true, nil

	case "contains":
		if err := requireArgs("Str", name, args, 1); err != nil {
			return nil, true, err
		}
		sub, ok := args[0].(StrVal)
		if !ok {
			return nil, true, fmt.Errorf("Str:contains(sub) expects Str, got %s", args[0].TypeName())
		}
		return BoolVal{V: strings.Contains(v.V, sub.V)}, true, nil

	case "starts_with":
		if err := requireArgs("Str", name, args, 1); err != nil {
			return nil, true, err
		}
		p, ok := args[0].(StrVal)
		if !ok {
			return nil, true, fmt.Errorf("Str:starts_with(p) expects Str, got %s", args[0].TypeName())
		}
		return BoolVal{V: strings.HasPrefix(v.V, p.V)}, true, nil

	case "ends_with":
		if err := requireArgs("Str", name, args, 1); err != nil {
			return nil, true, err
		}
		s, ok := args[0].(StrVal)
		if !ok {
			return nil, true, fmt.Errorf("Str:ends_with(s) expects Str, got %s", args[0].TypeName())
		}
		return BoolVal{V: strings.HasSuffix(v.V, s.V)}, true, nil

	case "split":
		if err := requireArgs("Str", name, args, 1); err != nil {
			return nil, true, err
		}
		sep, ok := args[0].(StrVal)
		if !ok {
			return nil, true, fmt.Errorf("Str:split(sep) expects Str, got %s", args[0].TypeName())
		}
		parts := strings.Split(v.V, sep.V)
		elems := make([]Value, len(parts))
		for i, p := range parts {
			elems[i] = StrVal{V: p}
		}
		return &ListVal{Elems: elems}, true, nil

	case "replace":
		if err := requireArgs("Str", name, args, 2); err != nil {
			return nil, true, err
		}
		oldS, ok1 := args[0].(StrVal)
		newS, ok2 := args[1].(StrVal)
		if !ok1 || !ok2 {
			return nil, true, fmt.Errorf("Str:replace(old, new) expects Str arguments, got %s and %s", args[0].TypeName(), args[1].TypeName())
		}
		return StrVal{V: strings.ReplaceAll(v.V, oldS.V, newS.V)}, true, nil

	case "slice":
		if err := requireArgs("Str", name, args, 2); err != nil {
			return nil, true, err
		}
		start, ok1 := args[0].(IntVal)
		end, ok2 := args[1].(IntVal)
		if !ok1 || !ok2 {
			return nil, true, fmt.Errorf("Str:slice(start, end) expects Int arguments, got %s and %s", args[0].TypeName(), args[1].TypeName())
		}
		runes := []rune(v.V)
		s, e := clampSliceBounds(len(runes), start.V, end.V)
		return StrVal{V: string(runes[s:e])}, true, nil

	case "chars":
		if err := requireArgs("Str", name, args, 0); err != nil {
			return nil, true, err
		}
		runes := []rune(v.V)
		elems := make([]Value, len(runes))
		for i, r := range runes {
			elems[i] = StrVal{V: string(r)}
		}
		return &ListVal{Elems: elems}, true, nil

	case "index_of":
		if err := requireArgs("Str", name, args, 1); err != nil {
			return nil, true, err
		}
		sub, ok := args[0].(StrVal)
		if !ok {
			return nil, true, fmt.Errorf("Str:index_of(sub) expects Str, got %s", args[0].TypeName())
		}
		byteIdx := strings.Index(v.V, sub.V)
		if byteIdx < 0 {
			return IntVal{V: -1}, true, nil
		}
		return IntVal{V: int64(utf8.RuneCountInString(v.V[:byteIdx]))}, true, nil

	case "repeat":
		if err := requireArgs("Str", name, args, 1); err != nil {
			return nil, true, err
		}
		cnt, ok := args[0].(IntVal)
		if !ok {
			return nil, true, fmt.Errorf("Str:repeat(n) expects Int, got %s", args[0].TypeName())
		}
		if cnt.V < 0 {
			return nil, true, fmt.Errorf("Str:repeat(n) count must be non-negative, got %d", cnt.V)
		}
		if cnt.V == 0 || len(v.V) == 0 {
			return StrVal{V: ""}, true, nil
		}
		if cnt.V > int64(math.MaxInt/len(v.V)) {
			return nil, true, fmt.Errorf("Str:repeat(%d) result length overflow", cnt.V)
		}
		return StrVal{V: strings.Repeat(v.V, int(cnt.V))}, true, nil

	case "to_int":
		if err := requireArgs("Str", name, args, 0); err != nil {
			return nil, true, err
		}
		n, err := parseStrToInt(v.V)
		if err != nil {
			return nil, true, fmt.Errorf("Str:to_int(): cannot parse %q as Int: %w", v.V, err)
		}
		return IntVal{V: n}, true, nil

	case "to_float":
		if err := requireArgs("Str", name, args, 0); err != nil {
			return nil, true, err
		}
		trimmed := strings.TrimSpace(v.V)
		f, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return nil, true, fmt.Errorf("Str:to_float(): cannot parse %q as Float: %w", v.V, err)
		}
		return FloatVal{V: f}, true, nil
	}
	return nil, false, nil
}

func normalizeIndex(n int, idx int64) (int, bool) {
	n64 := int64(n)
	i := idx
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

// distinctKey returns a canonical equality key aligned with Value.Equal (so 1 and 1.0 share a key,
// while NaN returns ok=false and falls back to linear Value.Equal checks).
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
		fmt.Fprintf(&sb, "L:%d:[", len(x.Elems))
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
	case *RecordVal:
		keys := x.SortedKeys()
		var sb strings.Builder
		fmt.Fprintf(&sb, "R:%d:{", len(keys))
		for i, k := range keys {
			if i > 0 {
				sb.WriteByte(',')
			}
			vk, ok := distinctKey(x.Fields[k])
			if !ok {
				return "", false
			}
			fmt.Fprintf(&sb, "%d:%s=%s", len(k), k, vk)
		}
		sb.WriteByte('}')
		return sb.String(), true
	default:
		return v.CanonicalKey()
	}
}

func evalListMethod(v *ListVal, name string, args []Value) (Value, bool, error) {
	switch name {
	case "len":
		if err := requireArgs("List", name, args, 0); err != nil {
			return nil, true, err
		}
		return IntVal{V: int64(len(v.Elems))}, true, nil

	case "is_empty":
		if err := requireArgs("List", name, args, 0); err != nil {
			return nil, true, err
		}
		return BoolVal{V: len(v.Elems) == 0}, true, nil

	case "head":
		if err := requireArgs("List", name, args, 0); err != nil {
			return nil, true, err
		}
		if len(v.Elems) == 0 {
			return nil, true, fmt.Errorf("List:head() called on empty list")
		}
		return v.Elems[0], true, nil

	case "tail":
		if err := requireArgs("List", name, args, 0); err != nil {
			return nil, true, err
		}
		if len(v.Elems) == 0 {
			return nil, true, fmt.Errorf("List:tail() called on empty list")
		}
		tail := make([]Value, len(v.Elems)-1)
		copy(tail, v.Elems[1:])
		return &ListVal{Elems: tail}, true, nil

	case "uncons":
		if err := requireArgs("List", name, args, 0); err != nil {
			return nil, true, err
		}
		if len(v.Elems) == 0 {
			return nil, true, fmt.Errorf("List:uncons() called on empty list")
		}
		tail := make([]Value, len(v.Elems)-1)
		copy(tail, v.Elems[1:])
		return &TupleVal{Elems: []Value{v.Elems[0], &ListVal{Elems: tail}}}, true, nil

	case "last":
		if err := requireArgs("List", name, args, 0); err != nil {
			return nil, true, err
		}
		if len(v.Elems) == 0 {
			return nil, true, fmt.Errorf("List:last() called on empty list")
		}
		return v.Elems[len(v.Elems)-1], true, nil

	case "init":
		if err := requireArgs("List", name, args, 0); err != nil {
			return nil, true, err
		}
		if len(v.Elems) == 0 {
			return nil, true, fmt.Errorf("List:init() called on empty list")
		}
		initElems := make([]Value, len(v.Elems)-1)
		copy(initElems, v.Elems[:len(v.Elems)-1])
		return &ListVal{Elems: initElems}, true, nil

	case "get":
		if err := requireArgs("List", name, args, 1); err != nil {
			return nil, true, err
		}
		idxVal, ok := args[0].(IntVal)
		if !ok {
			return nil, true, fmt.Errorf("List:get(i) index must be Int, got %s", args[0].TypeName())
		}
		idx, inBounds := normalizeIndex(len(v.Elems), idxVal.V)
		if !inBounds {
			return nil, true, fmt.Errorf("List:get(%d) out of range for list of length %d", idxVal.V, len(v.Elems))
		}
		return v.Elems[idx], true, nil

	case "get_or":
		if err := requireArgs("List", name, args, 2); err != nil {
			return nil, true, err
		}
		idxVal, ok := args[0].(IntVal)
		if !ok {
			return nil, true, fmt.Errorf("List:get_or(i, def) index must be Int, got %s", args[0].TypeName())
		}
		idx, inBounds := normalizeIndex(len(v.Elems), idxVal.V)
		if !inBounds {
			return args[1], true, nil
		}
		return v.Elems[idx], true, nil

	case "push":
		if err := requireArgs("List", name, args, 1); err != nil {
			return nil, true, err
		}
		next := make([]Value, len(v.Elems)+1)
		copy(next, v.Elems)
		next[len(v.Elems)] = args[0]
		return &ListVal{Elems: next}, true, nil

	case "prepend":
		if err := requireArgs("List", name, args, 1); err != nil {
			return nil, true, err
		}
		next := make([]Value, len(v.Elems)+1)
		next[0] = args[0]
		copy(next[1:], v.Elems)
		return &ListVal{Elems: next}, true, nil

	case "slice":
		if err := requireArgs("List", name, args, 2); err != nil {
			return nil, true, err
		}
		start, ok1 := args[0].(IntVal)
		end, ok2 := args[1].(IntVal)
		if !ok1 || !ok2 {
			return nil, true, fmt.Errorf("List:slice(start, end) expects Int arguments, got %s and %s", args[0].TypeName(), args[1].TypeName())
		}
		s, e := clampSliceBounds(len(v.Elems), start.V, end.V)
		out := make([]Value, e-s)
		copy(out, v.Elems[s:e])
		return &ListVal{Elems: out}, true, nil

	case "reverse":
		if err := requireArgs("List", name, args, 0); err != nil {
			return nil, true, err
		}
		n := len(v.Elems)
		out := make([]Value, n)
		for i := 0; i < n; i++ {
			out[i] = v.Elems[n-1-i]
		}
		return &ListVal{Elems: out}, true, nil

	case "contains":
		if err := requireArgs("List", name, args, 1); err != nil {
			return nil, true, err
		}
		for _, el := range v.Elems {
			if el.Equal(args[0]) {
				return BoolVal{V: true}, true, nil
			}
		}
		return BoolVal{V: false}, true, nil

	case "index_of":
		if err := requireArgs("List", name, args, 1); err != nil {
			return nil, true, err
		}
		for i, el := range v.Elems {
			if el.Equal(args[0]) {
				return IntVal{V: int64(i)}, true, nil
			}
		}
		return IntVal{V: -1}, true, nil

	case "take":
		if err := requireArgs("List", name, args, 1); err != nil {
			return nil, true, err
		}
		cnt, ok := args[0].(IntVal)
		if !ok {
			return nil, true, fmt.Errorf("List:take(n) expects Int, got %s", args[0].TypeName())
		}
		if cnt.V <= 0 {
			return &ListVal{Elems: []Value{}}, true, nil
		}
		n := int64(len(v.Elems))
		if cnt.V < n {
			n = cnt.V
		}
		out := make([]Value, int(n))
		copy(out, v.Elems[:int(n)])
		return &ListVal{Elems: out}, true, nil

	case "drop":
		if err := requireArgs("List", name, args, 1); err != nil {
			return nil, true, err
		}
		cnt, ok := args[0].(IntVal)
		if !ok {
			return nil, true, fmt.Errorf("List:drop(n) expects Int, got %s", args[0].TypeName())
		}
		if cnt.V <= 0 {
			out := make([]Value, len(v.Elems))
			copy(out, v.Elems)
			return &ListVal{Elems: out}, true, nil
		}
		if cnt.V >= int64(len(v.Elems)) {
			return &ListVal{Elems: []Value{}}, true, nil
		}
		out := make([]Value, len(v.Elems)-int(cnt.V))
		copy(out, v.Elems[int(cnt.V):])
		return &ListVal{Elems: out}, true, nil

	case "flatten":
		if err := requireArgs("List", name, args, 0); err != nil {
			return nil, true, err
		}
		out := make([]Value, 0, len(v.Elems))
		for _, el := range v.Elems {
			if sub, isList := el.(*ListVal); isList {
				out = append(out, sub.Elems...)
			} else {
				out = append(out, el)
			}
		}
		return &ListVal{Elems: out}, true, nil

	case "join":
		if err := requireArgs("List", name, args, 1); err != nil {
			return nil, true, err
		}
		sep, ok := args[0].(StrVal)
		if !ok {
			return nil, true, fmt.Errorf("List:join(sep) expects Str, got %s", args[0].TypeName())
		}
		parts := make([]string, len(v.Elems))
		for i, el := range v.Elems {
			parts[i] = el.Display()
		}
		return StrVal{V: strings.Join(parts, sep.V)}, true, nil

	case "zip":
		if err := requireArgs("List", name, args, 1); err != nil {
			return nil, true, err
		}
		other, ok := args[0].(*ListVal)
		if !ok {
			return nil, true, fmt.Errorf("List:zip(other) expects List, got %s", args[0].TypeName())
		}
		n := len(v.Elems)
		if len(other.Elems) < n {
			n = len(other.Elems)
		}
		out := make([]Value, n)
		for i := 0; i < n; i++ {
			out[i] = &TupleVal{Elems: []Value{v.Elems[i], other.Elems[i]}}
		}
		return &ListVal{Elems: out}, true, nil

	case "enumerate":
		if err := requireArgs("List", name, args, 0); err != nil {
			return nil, true, err
		}
		out := make([]Value, len(v.Elems))
		for i, el := range v.Elems {
			out[i] = &TupleVal{Elems: []Value{IntVal{V: int64(i)}, el}}
		}
		return &ListVal{Elems: out}, true, nil

	case "distinct":
		if err := requireArgs("List", name, args, 0); err != nil {
			return nil, true, err
		}
		seen := make(map[string]struct{}, len(v.Elems))
		out := make([]Value, 0, len(v.Elems))
		for _, el := range v.Elems {
			if k, ok := distinctKey(el); ok {
				if _, dup := seen[k]; dup {
					continue
				}
				seen[k] = struct{}{}
				out = append(out, el)
				continue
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
		}
		return &ListVal{Elems: out}, true, nil
	}
	return nil, false, nil
}

func evalTupleMethod(v *TupleVal, name string, args []Value) (Value, bool, error) {
	switch name {
	case "len":
		if err := requireArgs("Tuple", name, args, 0); err != nil {
			return nil, true, err
		}
		return IntVal{V: int64(len(v.Elems))}, true, nil

	case "get":
		if err := requireArgs("Tuple", name, args, 1); err != nil {
			return nil, true, err
		}
		idxVal, ok := args[0].(IntVal)
		if !ok {
			return nil, true, fmt.Errorf("Tuple:get(i) index must be Int, got %s", args[0].TypeName())
		}
		idx, inBounds := normalizeIndex(len(v.Elems), idxVal.V)
		if !inBounds {
			return nil, true, fmt.Errorf("Tuple:get(%d) out of range for tuple of length %d", idxVal.V, len(v.Elems))
		}
		return v.Elems[idx], true, nil

	case "first":
		if err := requireArgs("Tuple", name, args, 0); err != nil {
			return nil, true, err
		}
		if len(v.Elems) < 1 {
			return nil, true, fmt.Errorf("Tuple:first() called on empty tuple")
		}
		return v.Elems[0], true, nil

	case "second":
		if err := requireArgs("Tuple", name, args, 0); err != nil {
			return nil, true, err
		}
		if len(v.Elems) < 2 {
			return nil, true, fmt.Errorf("Tuple:second() called on tuple of length %d", len(v.Elems))
		}
		return v.Elems[1], true, nil

	case "to_list":
		if err := requireArgs("Tuple", name, args, 0); err != nil {
			return nil, true, err
		}
		out := make([]Value, len(v.Elems))
		copy(out, v.Elems)
		return &ListVal{Elems: out}, true, nil
	}
	return nil, false, nil
}

func evalRecordMethod(v *RecordVal, name string, args []Value) (Value, bool, error) {
	switch name {
	case "keys":
		if err := requireArgs("Record", name, args, 0); err != nil {
			return nil, true, err
		}
		keys := v.SortedKeys()
		elems := make([]Value, len(keys))
		for i, k := range keys {
			elems[i] = StrVal{V: k}
		}
		return &ListVal{Elems: elems}, true, nil

	case "values":
		if err := requireArgs("Record", name, args, 0); err != nil {
			return nil, true, err
		}
		keys := v.SortedKeys()
		elems := make([]Value, len(keys))
		for i, k := range keys {
			elems[i] = v.Fields[k]
		}
		return &ListVal{Elems: elems}, true, nil

	case "entries":
		if err := requireArgs("Record", name, args, 0); err != nil {
			return nil, true, err
		}
		keys := v.SortedKeys()
		elems := make([]Value, len(keys))
		for i, k := range keys {
			elems[i] = &TupleVal{Elems: []Value{StrVal{V: k}, v.Fields[k]}}
		}
		return &ListVal{Elems: elems}, true, nil

	case "len":
		if err := requireArgs("Record", name, args, 0); err != nil {
			return nil, true, err
		}
		return IntVal{V: int64(len(v.Fields))}, true, nil

	case "is_empty":
		if err := requireArgs("Record", name, args, 0); err != nil {
			return nil, true, err
		}
		return BoolVal{V: len(v.Fields) == 0}, true, nil

	case "has":
		if err := requireArgs("Record", name, args, 1); err != nil {
			return nil, true, err
		}
		k, ok := args[0].(StrVal)
		if !ok {
			return nil, true, fmt.Errorf("Record:has(k) expects Str, got %s", args[0].TypeName())
		}
		_, exists := v.Fields[k.V]
		return BoolVal{V: exists}, true, nil

	case "get":
		if err := requireArgs("Record", name, args, 1); err != nil {
			return nil, true, err
		}
		k, ok := args[0].(StrVal)
		if !ok {
			return nil, true, fmt.Errorf("Record:get(k) expects Str, got %s", args[0].TypeName())
		}
		val, exists := v.Fields[k.V]
		if !exists {
			return nil, true, fmt.Errorf("Record:get(%q): key not found", k.V)
		}
		return val, true, nil

	case "get_or":
		if err := requireArgs("Record", name, args, 2); err != nil {
			return nil, true, err
		}
		k, ok := args[0].(StrVal)
		if !ok {
			return nil, true, fmt.Errorf("Record:get_or(k, def) expects Str key, got %s", args[0].TypeName())
		}
		val, exists := v.Fields[k.V]
		if !exists {
			return args[1], true, nil
		}
		return val, true, nil

	case "set":
		if err := requireArgs("Record", name, args, 2); err != nil {
			return nil, true, err
		}
		k, ok := args[0].(StrVal)
		if !ok {
			return nil, true, fmt.Errorf("Record:set(k, v) expects Str key, got %s", args[0].TypeName())
		}
		next := make(map[string]Value, len(v.Fields)+1)
		for ek, ev := range v.Fields {
			next[ek] = ev
		}
		next[k.V] = args[1]
		return &RecordVal{Fields: next}, true, nil

	case "delete":
		if err := requireArgs("Record", name, args, 1); err != nil {
			return nil, true, err
		}
		k, ok := args[0].(StrVal)
		if !ok {
			return nil, true, fmt.Errorf("Record:delete(k) expects Str key, got %s", args[0].TypeName())
		}
		next := make(map[string]Value, len(v.Fields))
		for ek, ev := range v.Fields {
			if ek == k.V {
				continue
			}
			next[ek] = ev
		}
		return &RecordVal{Fields: next}, true, nil

	case "merge":
		if err := requireArgs("Record", name, args, 1); err != nil {
			return nil, true, err
		}
		other, ok := args[0].(*RecordVal)
		if !ok {
			return nil, true, fmt.Errorf("Record:merge(other) expects Record, got %s", args[0].TypeName())
		}
		next := make(map[string]Value, len(v.Fields)+len(other.Fields))
		for ek, ev := range v.Fields {
			next[ek] = ev
		}
		for ek, ev := range other.Fields {
			next[ek] = ev
		}
		return &RecordVal{Fields: next}, true, nil
	}
	return nil, false, nil
}
