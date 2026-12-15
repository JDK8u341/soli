package eval

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/JDK8u341/soli/internal/token"
)

// BuiltinDef defines a host-provided pure def with 0-arg `__getvalue__` (`:`).
type BuiltinDef struct {
	Name          string
	ParamCount    int // -1 means variadic / flexible
	OnTrigger     func(rt *Runtime, self *NodeInstance) (Value, error)
	FastCall      func(rt *Runtime, args []Value) (Value, error) // optional zero-NodeInstance fast path
	Nested        map[string]*BuiltinDef
	SingletonNode *NodeInstance // cached 0-arg global instance for fast `name:` / module triggers
}

func fastBuiltin(name string, paramCount int, fn func(rt *Runtime, args []Value) (Value, error)) *BuiltinDef {
	return &BuiltinDef{
		Name:       name,
		ParamCount: paramCount,
		FastCall:   fn,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			return fn(rt, self.ArgList)
		},
	}
}

func newBuiltins() map[string]*BuiltinDef {
	return map[string]*BuiltinDef{
		// Conversions & introspection
		"to_str":   builtinToStr(),
		"to_int":   builtinToInt(),
		"to_float": builtinToFloat(),
		"to_bool":  builtinToBool(),
		"type_of":  builtinTypeOf(),
		"is_nil":   builtinIsNil(),
		"is":       builtinIs(),

		// Built-in primitive modules (`list` and `str` primitives merge onto stdlib defs)
		"bytes":  builtinBytesModule(),
		"tuple":  builtinTupleModule(),
		"float":  builtinFloatModule(),
		"int":    builtinIntModule(),
		"bits":   builtinBitsModule(),
		"iarray": builtinIArrayModule(),

		// Collections & HOFs
		"concat":     builtinConcat(),
		"len":        builtinLen(),
		"range":      builtinRange(),
		"repeat":     builtinRepeat(),
		"map":        builtinMap(),
		"filter":     builtinFilter(),
		"flat_map":   builtinFlatMap(),
		"fold":       builtinFold(),
		"fold_right": builtinFoldRight(),
		"partition":  builtinPartition(),
		"zip":        builtinZip(),
		"zip_with":   builtinZipWith(),
		"any":        builtinAny(),
		"all":        builtinAll(),
		"find":       builtinFind(),
		"count":      builtinCount(),
		"take":       builtinTake(),
		"drop":       builtinDrop(),
		"take_while": builtinTakeWhile(),
		"drop_while": builtinDropWhile(),
		"reverse":    builtinReverse(),
		"sort_by":    builtinSortBy(),
		"group_by":   builtinGroupBy(),
		"chunk":      builtinChunk(),
		"sum":        builtinSum(),
		"product":    builtinProduct(),

		// Math primitives
		"abs":   builtinAbs(),
		"min":   builtinMin(),
		"max":   builtinMax(),
		"clamp": builtinClamp(),
		"pow":   builtinPow(),
		"sqrt":  builtinSqrt(),
		"floor": builtinFloor(),
		"ceil":  builtinCeil(),
		"round": builtinRound(),

		// Functional & assertions
		"id":      builtinID(),
		"const":   builtinConst(),
		"compose": builtinCompose(),
		"assert":  builtinAssert(),
		"panic":   builtinPanic(),

		// Safe numeric parsers
		"parse_int":   builtinParseInt(),
		"parse_float": builtinParseFloat(),
	}
}

// --- Argument extraction helpers (all parameters live on def `self.ArgList`) ---

func listAndArg(name string, self *NodeInstance) (*ListVal, Value, error) {
	if len(self.ArgList) != 2 {
		return nil, nil, fmt.Errorf("%s: expects 2 arguments (list, arg), got %d", name, len(self.ArgList))
	}
	lv, ok := self.ArgList[0].(*ListVal)
	if !ok {
		return nil, nil, fmt.Errorf("%s: expected List as first argument, got %s", name, self.ArgList[0].TypeName())
	}
	return lv, self.ArgList[1], nil
}

func listAndTwoArgs(name string, self *NodeInstance) (*ListVal, Value, Value, error) {
	if len(self.ArgList) != 3 {
		return nil, nil, nil, fmt.Errorf("%s: expects 3 arguments (list, init, f), got %d", name, len(self.ArgList))
	}
	lv, ok := self.ArgList[0].(*ListVal)
	if !ok {
		return nil, nil, nil, fmt.Errorf("%s: expected List as first argument, got %s", name, self.ArgList[0].TypeName())
	}
	return lv, self.ArgList[1], self.ArgList[2], nil
}

func floatToInt64(name string, f float64) (int64, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%s: cannot convert %v to Int", name, f)
	}
	if f < -9223372036854775808.0 || f >= 9223372036854775808.0 {
		return 0, fmt.Errorf("%s: float %g overflows Int", name, f)
	}
	return int64(f), nil
}

func builtinParseIntString(s string) (int64, error) {
	trimmed := strings.TrimSpace(s)
	body := trimmed
	if strings.HasPrefix(body, "+") || strings.HasPrefix(body, "-") {
		body = body[1:]
	}
	if strings.HasPrefix(body, "0x") || strings.HasPrefix(body, "0X") ||
		strings.HasPrefix(body, "0b") || strings.HasPrefix(body, "0B") ||
		strings.HasPrefix(body, "0o") || strings.HasPrefix(body, "0O") {
		return strconv.ParseInt(trimmed, 0, 64)
	}
	return strconv.ParseInt(trimmed, 10, 64)
}

// --- Conversions & introspection ---

func builtinParseInt() *BuiltinDef {
	return fastBuiltin("parse_int", 1, func(rt *Runtime, args []Value) (Value, error) {
		v := args[0]
		var raw string
		switch x := v.(type) {
		case StrVal:
			raw = x.V
		case *BytesVal:
			raw = string(x.Bytes())
		default:
			return rt.makeResultNode("err", StrVal{V: fmt.Sprintf("parse_int: expected Str or Bytes, got %s", v.TypeName())})
		}
		s := strings.Trim(raw, " \t\r\n")
		if s == "" || strings.ContainsRune(s, '_') {
			return rt.makeResultNode("err", StrVal{V: fmt.Sprintf("invalid integer: %q", raw)})
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return rt.makeResultNode("err", StrVal{V: err.Error()})
		}
		return rt.makeResultNode("ok", boxInt(n))
	})
}

func builtinParseFloat() *BuiltinDef {
	return fastBuiltin("parse_float", 1, func(rt *Runtime, args []Value) (Value, error) {
		v := args[0]
		var raw string
		switch x := v.(type) {
		case StrVal:
			raw = x.V
		case *BytesVal:
			raw = string(x.Bytes())
		default:
			return rt.makeResultNode("err", StrVal{V: fmt.Sprintf("parse_float: expected Str or Bytes, got %s", v.TypeName())})
		}
		s := strings.Trim(raw, " \t\r\n")
		if s == "" || strings.ContainsRune(s, '_') {
			return rt.makeResultNode("err", StrVal{V: fmt.Sprintf("invalid float: %q", raw)})
		}
		lower := strings.ToLower(s)
		if strings.HasPrefix(lower, "0x") || strings.HasPrefix(lower, "+0x") || strings.HasPrefix(lower, "-0x") {
			return rt.makeResultNode("err", StrVal{V: fmt.Sprintf("invalid decimal float: %q", raw)})
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return rt.makeResultNode("err", StrVal{V: err.Error()})
		}
		return rt.makeResultNode("ok", FloatVal{V: f})
	})
}

func builtinToStr() *BuiltinDef {
	return &BuiltinDef{
		Name:       "to_str",
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			v, err := rt.deepResolveValue(self.ArgList[0])
			if err != nil {
				return nil, err
			}
			return StrVal{V: v.Display()}, nil
		},
	}
}

func builtinToInt() *BuiltinDef {
	return &BuiltinDef{
		Name:       "to_int",
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			v := self.ArgList[0]
			switch x := v.(type) {
			case IntVal:
				return x, nil
			case FloatVal:
				n, err := floatToInt64("to_int", x.V)
				if err != nil {
					return nil, err
				}
				return IntVal{V: n}, nil
			case BoolVal:
				if x.V {
					return IntVal{V: 1}, nil
				}
				return IntVal{V: 0}, nil
			case StrVal:
				n, err := builtinParseIntString(x.V)
				if err != nil {
					return nil, fmt.Errorf("to_int: invalid integer string %q", x.V)
				}
				return IntVal{V: n}, nil
			default:
				return nil, fmt.Errorf("to_int: cannot convert %s to Int", v.TypeName())
			}
		},
	}
}

func builtinToFloat() *BuiltinDef {
	return &BuiltinDef{
		Name:       "to_float",
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			v := self.ArgList[0]
			switch x := v.(type) {
			case FloatVal:
				return x, nil
			case IntVal:
				return FloatVal{V: float64(x.V)}, nil
			case BoolVal:
				if x.V {
					return FloatVal{V: 1}, nil
				}
				return FloatVal{V: 0}, nil
			case StrVal:
				f, err := strconv.ParseFloat(strings.TrimSpace(x.V), 64)
				if err != nil {
					return nil, fmt.Errorf("to_float: invalid float string %q", x.V)
				}
				return FloatVal{V: f}, nil
			default:
				return nil, fmt.Errorf("to_float: cannot convert %s to Float", v.TypeName())
			}
		},
	}
}

func builtinToBool() *BuiltinDef {
	return &BuiltinDef{
		Name:       "to_bool",
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			return BoolVal{V: IsTruthy(self.ArgList[0])}, nil
		},
	}
}

func builtinTypeOf() *BuiltinDef {
	return fastBuiltin("type_of", 1, func(rt *Runtime, args []Value) (Value, error) {
		return StrVal{V: args[0].TypeName()}, nil
	})
}

func builtinIsNil() *BuiltinDef {
	return fastBuiltin("is_nil", 1, func(rt *Runtime, args []Value) (Value, error) {
		_, ok := args[0].(NilVal)
		return boxBool(ok), nil
	})
}

func builtinIs() *BuiltinDef {
	return fastBuiltin("is", 2, func(rt *Runtime, args []Value) (Value, error) {
		target := args[0]
		if target == nil {
			target = NilVal{}
		}
		var wantCD *compiledDef
		var wantB *BuiltinDef
		switch w := args[1].(type) {
		case *DefRefVal:
			wantCD = w.Compiled
			wantB = w.Builtin
		case *NodeInstance:
			wantCD = w.Compiled
			wantB = w.Builtin
		default:
			return nil, fmt.Errorf("is(val, Def): second argument must be a Def or Node blueprint, got %s", args[1].TypeName())
		}
		switch t := target.(type) {
		case *NodeInstance:
			return boxBool(t.Compiled == wantCD && t.Builtin == wantB), nil
		case *DefRefVal:
			return boxBool(t.Compiled == wantCD && t.Builtin == wantB), nil
		default:
			return falseVal, nil
		}
	})
}

// --- Collections & HOFs ---

func builtinConcat() *BuiltinDef {
	return &BuiltinDef{
		Name:       "concat",
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			args := self.ArgList
			if len(args) == 0 {
				return emptyListVal, nil
			}
			if _, isStr := args[0].(StrVal); isStr {
				var sb strings.Builder
				for _, a := range args {
					s, ok := a.(StrVal)
					if !ok {
						return nil, fmt.Errorf("concat: cannot mix Str with %s", a.TypeName())
					}
					sb.WriteString(s.V)
				}
				return StrVal{V: sb.String()}, nil
			}
			if _, isBytes := args[0].(*BytesVal); isBytes {
				res := emptyBytesVal
				for _, a := range args {
					b, ok := a.(*BytesVal)
					if !ok {
						return nil, fmt.Errorf("concat: cannot mix Bytes with %s", a.TypeName())
					}
					res = ConcatBytes(res, b)
				}
				return res, nil
			}
			return concatLists(args, false)
		},
	}
}

func builtinLen() *BuiltinDef {
	return fastBuiltin("len", 1, func(rt *Runtime, args []Value) (Value, error) {
		v := args[0]
		switch x := v.(type) {
		case *ListVal:
			return boxInt(int64(x.Len())), nil
		case *TupleVal:
			return boxInt(int64(len(x.Elems))), nil
		case StrVal:
			return boxInt(int64(utf8.RuneCountInString(x.V))), nil
		case *BytesVal:
			return boxInt(int64(x.Len())), nil
		case *IArrayVal:
			return boxInt(int64(x.Len())), nil
		default:
			return nil, fmt.Errorf("len: unsupported type %s", v.TypeName())
		}
	})
}

// Both ordinary and fused ranges use the same input checks and work limit.
// This bounds an eager range to 256 MiB of Value slots on 64-bit targets.
// Count the elements explicitly so stepping across MaxInt64/MinInt64 cannot
// re-enter the range after signed wraparound.
const maxRangeCount = 1 << 24

type intRange struct {
	start, step int64
	count       int
}

func rangeArgs(args []Value) (intRange, error) {
	var start, end int64
	step := int64(1)
	switch len(args) {
	case 1:
		e, ok := args[0].(IntVal)
		if !ok {
			return intRange{}, fmt.Errorf("range: end must be Int, got %s", args[0].TypeName())
		}
		end = e.V
	case 2, 3:
		s, ok1 := args[0].(IntVal)
		e, ok2 := args[1].(IntVal)
		if len(args) == 3 {
			st, ok3 := args[2].(IntVal)
			if !ok1 || !ok2 || !ok3 {
				return intRange{}, fmt.Errorf("range: start, end, step must be Int")
			}
			step = st.V
			if step == 0 {
				return intRange{}, fmt.Errorf("range: step cannot be 0")
			}
		} else if !ok1 || !ok2 {
			return intRange{}, fmt.Errorf("range: start and end must be Int")
		}
		start, end = s.V, e.V
	default:
		return intRange{}, fmt.Errorf("range: expects 1, 2, or 3 arguments, got %d", len(args))
	}
	if step > 0 && start >= end || step < 0 && start <= end {
		return intRange{}, nil
	}
	// The unsigned distance and the magnitude of MinInt64 both fit uint64.
	distance, stride := uint64(end)-uint64(start), uint64(step)
	if step < 0 {
		distance, stride = -distance, -stride
	}
	count := (distance-1)/stride + 1
	if count > maxRangeCount {
		return intRange{}, fmt.Errorf("range: element count %d exceeds limit %d", count, maxRangeCount)
	}
	return intRange{start, step, int(count)}, nil
}

func builtinRange() *BuiltinDef {
	return &BuiltinDef{
		Name:       "range",
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			r, err := rangeArgs(self.ArgList)
			if err != nil {
				return nil, err
			}
			out := newIntListBuilder(r.count)
			x := r.start
			for range r.count {
				out.append(x)
				x += r.step
			}
			return out.finish(), nil
		},
	}
}

func builtinRepeat() *BuiltinDef {
	return &BuiltinDef{
		Name:       "repeat",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			val, countVal := self.ArgList[0], self.ArgList[1]
			n, ok := countVal.(IntVal)
			if !ok {
				return nil, fmt.Errorf("repeat: count must be Int, got %s", countVal.TypeName())
			}
			if n.V <= 0 {
				return emptyListVal, nil
			}
			return NewFilledListVal(int(n.V), val), nil
		},
	}
}

func builtinMap() *BuiltinDef {
	return &BuiltinDef{
		Name:       "map",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, fn, err := listAndArg("map", self)
			if err != nil {
				return nil, err
			}
			out := newListBuilder(listVal.Len())
			var callErr error
			listVal.ForEach(func(_ int, el Value) bool {
				res, err := rt.callCallback(fn, []Value{el}, token.Pos{})
				if err != nil {
					callErr = err
					return false
				}
				out.append(res)
				return true
			})
			if callErr != nil {
				return nil, callErr
			}
			return out.finish(), nil
		},
	}
}

func builtinFilter() *BuiltinDef {
	return &BuiltinDef{
		Name:       "filter",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, pred, err := listAndArg("filter", self)
			if err != nil {
				return nil, err
			}
			out := newListBuilder(listVal.Len())
			var callErr error
			listVal.ForEach(func(_ int, el Value) bool {
				res, err := rt.callCallback(pred, []Value{el}, token.Pos{})
				if err != nil {
					callErr = err
					return false
				}
				if IsTruthy(res) {
					out.append(el)
				}
				return true
			})
			if callErr != nil {
				return nil, callErr
			}
			return out.finish(), nil
		},
	}
}

func builtinFlatMap() *BuiltinDef {
	return &BuiltinDef{
		Name:       "flat_map",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, fn, err := listAndArg("flat_map", self)
			if err != nil {
				return nil, err
			}
			var out []Value
			var callErr error
			listVal.ForEach(func(_ int, el Value) bool {
				res, err := rt.callCallback(fn, []Value{el}, token.Pos{})
				if err != nil {
					callErr = err
					return false
				}
				sub, ok := res.(*ListVal)
				if !ok {
					callErr = fmt.Errorf("flat_map: callback must return List, got %s", res.TypeName())
					return false
				}
				sub.ForEach(func(_ int, sel Value) bool {
					out = append(out, sel)
					return true
				})
				return true
			})
			if callErr != nil {
				return nil, callErr
			}
			return NewListVal(out), nil
		},
	}
}

func builtinFold() *BuiltinDef {
	return &BuiltinDef{
		Name:       "fold",
		ParamCount: 3,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, acc, fn, err := listAndTwoArgs("fold", self)
			if err != nil {
				return nil, err
			}
			var callErr error
			listVal.ForEach(func(_ int, el Value) bool {
				acc, callErr = rt.callCallback(fn, []Value{acc, el}, token.Pos{})
				return callErr == nil
			})
			if callErr != nil {
				return nil, callErr
			}
			return acc, nil
		},
	}
}

func builtinFoldRight() *BuiltinDef {
	return &BuiltinDef{
		Name:       "fold_right",
		ParamCount: 3,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, acc, fn, err := listAndTwoArgs("fold_right", self)
			if err != nil {
				return nil, err
			}
			for i := listVal.Len() - 1; i >= 0; i-- {
				acc, err = rt.callCallback(fn, []Value{listVal.Get(i), acc}, token.Pos{})
				if err != nil {
					return nil, err
				}
			}
			return acc, nil
		},
	}
}

func builtinPartition() *BuiltinDef {
	return &BuiltinDef{
		Name:       "partition",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, pred, err := listAndArg("partition", self)
			if err != nil {
				return nil, err
			}
			yes, no := newListBuilder(listVal.Len()), newListBuilder(listVal.Len())
			var callErr error
			listVal.ForEach(func(_ int, el Value) bool {
				res, err := rt.callCallback(pred, []Value{el}, token.Pos{})
				if err != nil {
					callErr = err
					return false
				}
				if IsTruthy(res) {
					yes.append(el)
				} else {
					no.append(el)
				}
				return true
			})
			if callErr != nil {
				return nil, callErr
			}
			return &TupleVal{Elems: []Value{yes.finish(), no.finish()}}, nil
		},
	}
}

func builtinZip() *BuiltinDef {
	return &BuiltinDef{
		Name:       "zip",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			aVal, bVal := self.ArgList[0], self.ArgList[1]
			xs, ok1 := aVal.(*ListVal)
			ys, ok2 := bVal.(*ListVal)
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("zip: expected two Lists, got %s and %s", aVal.TypeName(), bVal.TypeName())
			}
			n := xs.Len()
			if ys.Len() < n {
				n = ys.Len()
			}
			out := newListBuilder(n)
			for i := 0; i < n; i++ {
				out.append(&TupleVal{Elems: []Value{xs.Get(i), ys.Get(i)}})
			}
			return out.finish(), nil
		},
	}
}

func builtinZipWith() *BuiltinDef {
	return &BuiltinDef{
		Name:       "zip_with",
		ParamCount: 3,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			xsVal, ysVal, fn := self.ArgList[0], self.ArgList[1], self.ArgList[2]
			xs, ok1 := xsVal.(*ListVal)
			ys, ok2 := ysVal.(*ListVal)
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("zip_with: expected two Lists, got %s and %s", xsVal.TypeName(), ysVal.TypeName())
			}
			n := xs.Len()
			if ys.Len() < n {
				n = ys.Len()
			}
			out := newListBuilder(n)
			for i := 0; i < n; i++ {
				res, err := rt.callCallback(fn, []Value{xs.Get(i), ys.Get(i)}, token.Pos{})
				if err != nil {
					return nil, err
				}
				out.append(res)
			}
			return out.finish(), nil
		},
	}
}

func builtinAny() *BuiltinDef {
	return &BuiltinDef{
		Name:       "any",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, pred, err := listAndArg("any", self)
			if err != nil {
				return nil, err
			}
			found := false
			var callErr error
			listVal.ForEach(func(_ int, el Value) bool {
				res, err := rt.callCallback(pred, []Value{el}, token.Pos{})
				if err != nil {
					callErr = err
					return false
				}
				if IsTruthy(res) {
					found = true
					return false
				}
				return true
			})
			if callErr != nil {
				return nil, callErr
			}
			return BoolVal{V: found}, nil
		},
	}
}

func builtinAll() *BuiltinDef {
	return &BuiltinDef{
		Name:       "all",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, pred, err := listAndArg("all", self)
			if err != nil {
				return nil, err
			}
			okAll := true
			var callErr error
			listVal.ForEach(func(_ int, el Value) bool {
				res, err := rt.callCallback(pred, []Value{el}, token.Pos{})
				if err != nil {
					callErr = err
					return false
				}
				if !IsTruthy(res) {
					okAll = false
					return false
				}
				return true
			})
			if callErr != nil {
				return nil, callErr
			}
			return BoolVal{V: okAll}, nil
		},
	}
}

func builtinFind() *BuiltinDef {
	return &BuiltinDef{
		Name:       "find",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, pred, err := listAndArg("find", self)
			if err != nil {
				return nil, err
			}
			var found Value = NilVal{}
			var callErr error
			listVal.ForEach(func(_ int, el Value) bool {
				res, err := rt.callCallback(pred, []Value{el}, token.Pos{})
				if err != nil {
					callErr = err
					return false
				}
				if IsTruthy(res) {
					found = el
					return false
				}
				return true
			})
			if callErr != nil {
				return nil, callErr
			}
			return found, nil
		},
	}
}

func builtinCount() *BuiltinDef {
	return &BuiltinDef{
		Name:       "count",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, pred, err := listAndArg("count", self)
			if err != nil {
				return nil, err
			}
			var n int64
			var callErr error
			listVal.ForEach(func(_ int, el Value) bool {
				res, err := rt.callCallback(pred, []Value{el}, token.Pos{})
				if err != nil {
					callErr = err
					return false
				}
				if IsTruthy(res) {
					n++
				}
				return true
			})
			if callErr != nil {
				return nil, callErr
			}
			return IntVal{V: n}, nil
		},
	}
}

func builtinTake() *BuiltinDef {
	return &BuiltinDef{
		Name:       "take",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, nVal, err := listAndArg("take", self)
			if err != nil {
				return nil, err
			}
			n, ok := nVal.(IntVal)
			if !ok {
				return nil, fmt.Errorf("take: count must be Int, got %s", nVal.TypeName())
			}
			ln := listVal.Len()
			if n.V <= 0 || ln == 0 {
				return emptyListVal, nil
			}
			k := int(n.V)
			if int64(k) != n.V || k > ln {
				k = ln
			}
			return listVal.Slice(0, k), nil
		},
	}
}

func builtinDrop() *BuiltinDef {
	return &BuiltinDef{
		Name:       "drop",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, nVal, err := listAndArg("drop", self)
			if err != nil {
				return nil, err
			}
			n, ok := nVal.(IntVal)
			if !ok {
				return nil, fmt.Errorf("drop: count must be Int, got %s", nVal.TypeName())
			}
			ln := listVal.Len()
			if n.V <= 0 {
				return listVal, nil
			}
			if n.V >= int64(ln) {
				return emptyListVal, nil
			}
			return listVal.Slice(int(n.V), ln), nil
		},
	}
}

func builtinTakeWhile() *BuiltinDef {
	return &BuiltinDef{
		Name:       "take_while",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, pred, err := listAndArg("take_while", self)
			if err != nil {
				return nil, err
			}
			var out []Value
			var callErr error
			listVal.ForEach(func(_ int, el Value) bool {
				res, err := rt.callCallback(pred, []Value{el}, token.Pos{})
				if err != nil {
					callErr = err
					return false
				}
				if !IsTruthy(res) {
					return false
				}
				out = append(out, el)
				return true
			})
			if callErr != nil {
				return nil, callErr
			}
			return NewListVal(out), nil
		},
	}
}

func builtinDropWhile() *BuiltinDef {
	return &BuiltinDef{
		Name:       "drop_while",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, pred, err := listAndArg("drop_while", self)
			if err != nil {
				return nil, err
			}
			idx := 0
			ln := listVal.Len()
			for idx < ln {
				res, err := rt.callCallback(pred, []Value{listVal.Get(idx)}, token.Pos{})
				if err != nil {
					return nil, err
				}
				if !IsTruthy(res) {
					break
				}
				idx++
			}
			return listVal.Slice(idx, ln), nil
		},
	}
}

func builtinReverse() *BuiltinDef {
	return &BuiltinDef{
		Name:       "reverse",
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			v := self.ArgList[0]
			switch x := v.(type) {
			case *ListVal:
				n := x.Len()
				out := make([]Value, n)
				x.ForEach(func(i int, el Value) bool {
					out[n-1-i] = el
					return true
				})
				return NewListVal(out), nil
			case StrVal:
				runes := []rune(x.V)
				for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
					runes[i], runes[j] = runes[j], runes[i]
				}
				return StrVal{V: string(runes)}, nil
			default:
				return nil, fmt.Errorf("reverse: expected List or Str, got %s", v.TypeName())
			}
		},
	}
}

func isIdentityKeyFn(v Value) bool {
	switch k := v.(type) {
	case *DefRefVal:
		return k.Builtin != nil && k.Builtin.Name == "id"
	case *NodeInstance:
		return k.Builtin != nil && k.Builtin.Name == "id" && len(k.ArgList) == 0
	default:
		return false
	}
}

func builtinSortBy() *BuiltinDef {
	return &BuiltinDef{
		Name:       "sort_by",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, keyFn, err := listAndArg("sort_by", self)
			if err != nil {
				return nil, err
			}
			if isIdentityKeyFn(keyFn) {
				out := listVal.ToSlice()
				var cmpErr error
				sort.SliceStable(out, func(i, j int) bool {
					if cmpErr != nil {
						return false
					}
					c, err := compareNums(out[i], out[j])
					if err != nil {
						cmpErr = err
						return false
					}
					return c < 0
				})
				if cmpErr != nil {
					return nil, fmt.Errorf("sort_by: %w", cmpErr)
				}
				return NewListVal(out), nil
			}
			type keyed struct {
				elem Value
				key  Value
			}
			items := make([]keyed, listVal.Len())
			var callErr error
			listVal.ForEach(func(i int, el Value) bool {
				k, err := rt.callCallback(keyFn, []Value{el}, token.Pos{})
				if err != nil {
					callErr = err
					return false
				}
				items[i] = keyed{elem: el, key: k}
				return true
			})
			if callErr != nil {
				return nil, callErr
			}
			var cmpErr error
			sort.SliceStable(items, func(i, j int) bool {
				if cmpErr != nil {
					return false
				}
				c, err := compareNums(items[i].key, items[j].key)
				if err != nil {
					cmpErr = err
					return false
				}
				return c < 0
			})
			if cmpErr != nil {
				return nil, fmt.Errorf("sort_by: %w", cmpErr)
			}
			out := make([]Value, len(items))
			for i, it := range items {
				out[i] = it.elem
			}
			return NewListVal(out), nil
		},
	}
}

func builtinGroupBy() *BuiltinDef {
	return &BuiltinDef{
		Name:       "group_by",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, keyFn, err := listAndArg("group_by", self)
			if err != nil {
				return nil, err
			}
			var order []string
			groups := make(map[string][]Value)
			var callErr error
			listVal.ForEach(func(_ int, el Value) bool {
				k, err := rt.callCallback(keyFn, []Value{el}, token.Pos{})
				if err != nil {
					callErr = err
					return false
				}
				keyStr := k.Display()
				if _, exists := groups[keyStr]; !exists {
					order = append(order, keyStr)
				}
				groups[keyStr] = append(groups[keyStr], el)
				return true
			})
			if callErr != nil {
				return nil, callErr
			}
			out := make([]Value, len(order))
			for i, k := range order {
				out[i] = &TupleVal{Elems: []Value{StrVal{V: k}, NewListVal(groups[k])}}
			}
			return NewListVal(out), nil
		},
	}
}

func builtinChunk() *BuiltinDef {
	return &BuiltinDef{
		Name:       "chunk",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			listVal, sizeVal, err := listAndArg("chunk", self)
			if err != nil {
				return nil, err
			}
			sz, ok := sizeVal.(IntVal)
			if !ok {
				return nil, fmt.Errorf("chunk: size must be Int, got %s", sizeVal.TypeName())
			}
			if sz.V <= 0 {
				return nil, fmt.Errorf("chunk: size must be positive, got %d", sz.V)
			}
			n := listVal.Len()
			if n == 0 {
				return emptyListVal, nil
			}
			step := int(sz.V)
			if int64(step) != sz.V || step > n {
				step = n
			}
			var out []Value
			for i := 0; i < n; i += step {
				end := i + step
				if end > n {
					end = n
				}
				out = append(out, listVal.Slice(i, end))
			}
			return NewListVal(out), nil
		},
	}
}

func builtinSum() *BuiltinDef {
	return &BuiltinDef{
		Name:       "sum",
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			v := self.ArgList[0]
			lv, ok := v.(*ListVal)
			if !ok {
				return nil, fmt.Errorf("sum: expected List, got %s", v.TypeName())
			}
			var intAcc int64
			if lv.forEachInt(func(x int64) { intAcc += x }) {
				return boxInt(intAcc), nil
			}
			var floatAcc float64
			isFloat := false
			var typeErr error
			lv.ForEach(func(_ int, el Value) bool {
				switch n := el.(type) {
				case IntVal:
					if isFloat {
						floatAcc += float64(n.V)
					} else {
						intAcc += n.V
					}
				case FloatVal:
					if !isFloat {
						isFloat = true
						floatAcc = float64(intAcc)
					}
					floatAcc += n.V
				default:
					typeErr = fmt.Errorf("sum: expected Int or Float, got %s", el.TypeName())
					return false
				}
				return true
			})
			if typeErr != nil {
				return nil, typeErr
			}
			if isFloat {
				return FloatVal{V: floatAcc}, nil
			}
			return IntVal{V: intAcc}, nil
		},
	}
}

func builtinProduct() *BuiltinDef {
	return &BuiltinDef{
		Name:       "product",
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			v := self.ArgList[0]
			lv, ok := v.(*ListVal)
			if !ok {
				return nil, fmt.Errorf("product: expected List, got %s", v.TypeName())
			}
			var intAcc int64 = 1
			if lv.forEachInt(func(x int64) { intAcc *= x }) {
				return boxInt(intAcc), nil
			}
			var floatAcc float64 = 1
			isFloat := false
			var typeErr error
			lv.ForEach(func(_ int, el Value) bool {
				switch n := el.(type) {
				case IntVal:
					if isFloat {
						floatAcc *= float64(n.V)
					} else {
						intAcc *= n.V
					}
				case FloatVal:
					if !isFloat {
						isFloat = true
						floatAcc = float64(intAcc)
					}
					floatAcc *= n.V
				default:
					typeErr = fmt.Errorf("product: expected Int or Float, got %s", el.TypeName())
					return false
				}
				return true
			})
			if typeErr != nil {
				return nil, typeErr
			}
			if isFloat {
				return FloatVal{V: floatAcc}, nil
			}
			return IntVal{V: intAcc}, nil
		},
	}
}

// --- Math primitives ---

func builtinAbs() *BuiltinDef {
	return &BuiltinDef{
		Name:       "abs",
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			v := self.ArgList[0]
			switch x := v.(type) {
			case IntVal:
				if x.V < 0 {
					return IntVal{V: -x.V}, nil
				}
				return x, nil
			case FloatVal:
				return FloatVal{V: math.Abs(x.V)}, nil
			default:
				return nil, fmt.Errorf("abs: expected number, got %s", v.TypeName())
			}
		},
	}
}

func builtinMin() *BuiltinDef {
	return &BuiltinDef{
		Name:       "min",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			a, b := self.ArgList[0], self.ArgList[1]
			cmp, err := compareNums(a, b)
			if err != nil {
				return nil, err
			}
			if cmp <= 0 {
				return a, nil
			}
			return b, nil
		},
	}
}

func builtinMax() *BuiltinDef {
	return &BuiltinDef{
		Name:       "max",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			a, b := self.ArgList[0], self.ArgList[1]
			cmp, err := compareNums(a, b)
			if err != nil {
				return nil, err
			}
			if cmp >= 0 {
				return a, nil
			}
			return b, nil
		},
	}
}

func builtinClamp() *BuiltinDef {
	return &BuiltinDef{
		Name:       "clamp",
		ParamCount: 3,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			x, lo, hi := self.ArgList[0], self.ArgList[1], self.ArgList[2]
			boundCmp, err := compareNums(lo, hi)
			if err != nil {
				return nil, fmt.Errorf("clamp: %w", err)
			}
			if boundCmp > 0 {
				return nil, fmt.Errorf("clamp: lower bound %s > upper bound %s", lo.Display(), hi.Display())
			}
			loCmp, err := compareNums(x, lo)
			if err != nil {
				return nil, fmt.Errorf("clamp: %w", err)
			}
			if loCmp < 0 {
				return lo, nil
			}
			hiCmp, err := compareNums(x, hi)
			if err != nil {
				return nil, fmt.Errorf("clamp: %w", err)
			}
			if hiCmp > 0 {
				return hi, nil
			}
			return x, nil
		},
	}
}

func builtinPow() *BuiltinDef {
	return &BuiltinDef{
		Name:       "pow",
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			base, exp := self.ArgList[0], self.ArgList[1]
			if bi, ok1 := base.(IntVal); ok1 {
				if ei, ok2 := exp.(IntVal); ok2 {
					if ei.V >= 0 {
						var res int64 = 1
						b := bi.V
						e := ei.V
						for e > 0 {
							if e&1 == 1 {
								res *= b
							}
							e >>= 1
							if e > 0 {
								b *= b
							}
						}
						return IntVal{V: res}, nil
					}
					return FloatVal{V: math.Pow(float64(bi.V), float64(ei.V))}, nil
				}
			}
			bf, ok1 := toFloat(base)
			ef, ok2 := toFloat(exp)
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("pow: expected numbers, got %s and %s", base.TypeName(), exp.TypeName())
			}
			return FloatVal{V: math.Pow(bf, ef)}, nil
		},
	}
}

func builtinSqrt() *BuiltinDef {
	return &BuiltinDef{
		Name:       "sqrt",
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			v := self.ArgList[0]
			f, ok := toFloat(v)
			if !ok {
				return nil, fmt.Errorf("sqrt: expected number, got %s", v.TypeName())
			}
			if f < 0 {
				return nil, fmt.Errorf("sqrt: negative input %g", f)
			}
			return FloatVal{V: math.Sqrt(f)}, nil
		},
	}
}

func builtinFloor() *BuiltinDef {
	return &BuiltinDef{
		Name:       "floor",
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			v := self.ArgList[0]
			switch x := v.(type) {
			case IntVal:
				return x, nil
			case FloatVal:
				n, err := floatToInt64("floor", math.Floor(x.V))
				if err != nil {
					return nil, err
				}
				return IntVal{V: n}, nil
			default:
				return nil, fmt.Errorf("floor: expected number, got %s", v.TypeName())
			}
		},
	}
}

func builtinCeil() *BuiltinDef {
	return &BuiltinDef{
		Name:       "ceil",
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			v := self.ArgList[0]
			switch x := v.(type) {
			case IntVal:
				return x, nil
			case FloatVal:
				n, err := floatToInt64("ceil", math.Ceil(x.V))
				if err != nil {
					return nil, err
				}
				return IntVal{V: n}, nil
			default:
				return nil, fmt.Errorf("ceil: expected number, got %s", v.TypeName())
			}
		},
	}
}

func builtinRound() *BuiltinDef {
	return &BuiltinDef{
		Name:       "round",
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			v := self.ArgList[0]
			switch x := v.(type) {
			case IntVal:
				return x, nil
			case FloatVal:
				n, err := floatToInt64("round", math.Round(x.V))
				if err != nil {
					return nil, err
				}
				return IntVal{V: n}, nil
			default:
				return nil, fmt.Errorf("round: expected number, got %s", v.TypeName())
			}
		},
	}
}

// --- Functional & assertions ---

func builtinID() *BuiltinDef {
	return &BuiltinDef{
		Name:       "id",
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			return self.ArgList[0], nil
		},
	}
}

var builtinConstApplyDef = &BuiltinDef{
	Name:       "const_fn",
	ParamCount: 1,
	OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
		return self.Parent.ArgList[0], nil
	},
}

func builtinConst() *BuiltinDef {
	return &BuiltinDef{
		Name:       "const",
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			switch len(self.ArgList) {
			case 1:
				return &DefRefVal{Name: "const_fn", Builtin: builtinConstApplyDef, Parent: self}, nil
			case 2:
				return self.ArgList[0], nil
			default:
				return nil, fmt.Errorf("const: expects 1 argument (`const(v):` returning a callback) or 2 arguments (`const(v, ignored):`), got %d", len(self.ArgList))
			}
		},
	}
}

var builtinComposeApplyDef *BuiltinDef

func init() {
	builtinComposeApplyDef = &BuiltinDef{
		Name:       "composed",
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			fns := self.Parent.ArgList
			last := len(fns) - 1
			val, err := rt.callCallback(fns[last], self.ArgList, token.Pos{})
			if err != nil {
				return nil, err
			}
			for i := last - 1; i >= 0; i-- {
				val, err = rt.callCallback(fns[i], []Value{val}, token.Pos{})
				if err != nil {
					return nil, err
				}
			}
			return val, nil
		},
	}
}

func builtinCompose() *BuiltinDef {
	return &BuiltinDef{
		Name:       "compose",
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			if len(self.ArgList) < 2 {
				return nil, fmt.Errorf("compose: expects at least 2 def callbacks, got %d", len(self.ArgList))
			}
			return &DefRefVal{Name: "composed", Builtin: builtinComposeApplyDef, Parent: self}, nil
		},
	}
}

func builtinAssert() *BuiltinDef {
	return &BuiltinDef{
		Name:       "assert",
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			var cond, msg Value
			switch len(self.ArgList) {
			case 1:
				cond = self.ArgList[0]
			case 2:
				cond, msg = self.ArgList[0], self.ArgList[1]
			default:
				return nil, fmt.Errorf("assert: expects 1 or 2 arguments (cond [, msg]), got %d", len(self.ArgList))
			}
			if !IsTruthy(cond) {
				if msg != nil {
					return nil, fmt.Errorf("assertion failed: %s", msg.Display())
				}
				return nil, fmt.Errorf("assertion failed")
			}
			return NilVal{}, nil
		},
	}
}

func builtinPanic() *BuiltinDef {
	return &BuiltinDef{
		Name:       "panic",
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance) (Value, error) {
			switch len(self.ArgList) {
			case 0:
				return nil, fmt.Errorf("panic")
			case 1:
				return nil, fmt.Errorf("panic: %s", self.ArgList[0].Display())
			default:
				return nil, fmt.Errorf("panic: expects 0 or 1 argument, got %d", len(self.ArgList))
			}
		},
	}
}
