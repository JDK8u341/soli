package eval

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// BuiltinDef defines a host-provided pure or effect def.
type BuiltinDef struct {
	Name       string
	IsEffect   bool
	ParamCount int // -1 means variadic / flexible
	OnTrigger  func(rt *Runtime, self *NodeInstance, args []Value) (Value, error)
	Nested     map[string]*BuiltinDef
	Methods    map[string]func(rt *Runtime, self *NodeInstance, args []Value) (Value, error)
}

func newBuiltins() map[string]*BuiltinDef {
	m := map[string]*BuiltinDef{
		// Conversions & introspection
		"to_str":   builtinToStr(),
		"to_int":   builtinToInt(),
		"to_float": builtinToFloat(),
		"to_bool":  builtinToBool(),
		"type_of":  builtinTypeOf(),
		"is_nil":   builtinIsNil(),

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

		// Bytes constructors & safe numeric parsers
		"bytes_empty":     builtinBytesEmpty(),
		"bytes_from_str":  builtinBytesFromStr(),
		"bytes_from_list": builtinBytesFromList(),
		"bytes_repeat":    builtinBytesRepeat(),
		"bytes_concat":    builtinBytesConcat(),
		"parse_int":       builtinParseInt(),
		"parse_float":     builtinParseFloat(),
	}

	registerEffectBuiltins(m)
	return m
}

// --- Argument extraction helpers ---

func unaryArg(name string, self *NodeInstance, args []Value) (Value, error) {
	if len(self.ArgList) == 0 && len(args) == 1 {
		return args[0], nil
	}
	if len(self.ArgList) == 1 && len(args) == 0 {
		return self.ArgList[0], nil
	}
	return nil, fmt.Errorf("%s: expects 1 argument, got %d", name, len(self.ArgList)+len(args))
}

func binaryArgs(name string, self *NodeInstance, args []Value) (Value, Value, error) {
	if len(self.ArgList) == 0 && len(args) == 2 {
		return args[0], args[1], nil
	}
	if len(self.ArgList) == 2 && len(args) == 0 {
		return self.ArgList[0], self.ArgList[1], nil
	}
	if len(self.ArgList) == 1 && len(args) == 1 {
		// Piped / curried form: `a |> op(b)` === `op(b):(a)`
		return args[0], self.ArgList[0], nil
	}
	return nil, nil, fmt.Errorf("%s: expects 2 arguments (use `%s:(a, b)` or `a |> %s(b)`)", name, name, name)
}

func listAndArg(name, argName string, self *NodeInstance, args []Value) (*ListVal, Value, error) {
	if len(self.ArgList) == 1 && len(args) == 1 {
		lv, ok := args[0].(*ListVal)
		if !ok {
			return nil, nil, fmt.Errorf("%s: expected List, got %s", name, args[0].TypeName())
		}
		return lv, self.ArgList[0], nil
	}
	if len(self.ArgList) == 0 && len(args) == 2 {
		lv, ok := args[0].(*ListVal)
		if !ok {
			return nil, nil, fmt.Errorf("%s: expected List as first argument, got %s", name, args[0].TypeName())
		}
		return lv, args[1], nil
	}
	return nil, nil, fmt.Errorf("%s: use `%s(%s):(list)` or `%s:(list, %s)`", name, name, argName, name, argName)
}

func listAndTwoArgs(name, a1Name, a2Name string, self *NodeInstance, args []Value) (*ListVal, Value, Value, error) {
	if len(self.ArgList) == 2 && len(args) == 1 {
		lv, ok := args[0].(*ListVal)
		if !ok {
			return nil, nil, nil, fmt.Errorf("%s: expected List, got %s", name, args[0].TypeName())
		}
		return lv, self.ArgList[0], self.ArgList[1], nil
	}
	if len(self.ArgList) == 0 && len(args) == 3 {
		lv, ok := args[0].(*ListVal)
		if !ok {
			return nil, nil, nil, fmt.Errorf("%s: expected List as first argument, got %s", name, args[0].TypeName())
		}
		return lv, args[1], args[2], nil
	}
	return nil, nil, nil, fmt.Errorf("%s: use `%s(%s, %s):(list)` or `%s:(list, %s, %s)`", name, name, a1Name, a2Name, name, a1Name, a2Name)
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
	return &BuiltinDef{
		Name:       "parse_int",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("parse_int", self, args)
			if err != nil {
				return nil, err
			}
			var raw string
			switch x := v.(type) {
			case StrVal:
				raw = x.V
			case *BytesVal:
				raw = string(x.Data)
			default:
				return &RecordVal{Fields: map[string]Value{
					"tag":   StrVal{V: "err"},
					"error": StrVal{V: fmt.Sprintf("parse_int: expected Str or Bytes, got %s", v.TypeName())},
				}}, nil
			}
			s := strings.Trim(raw, " \t\r\n")
			if s == "" || strings.ContainsRune(s, '_') {
				return &RecordVal{Fields: map[string]Value{
					"tag":   StrVal{V: "err"},
					"error": StrVal{V: fmt.Sprintf("invalid integer: %q", raw)},
				}}, nil
			}
			n, err := strconv.ParseInt(s, 10, 64)
			if err != nil {
				return &RecordVal{Fields: map[string]Value{
					"tag":   StrVal{V: "err"},
					"error": StrVal{V: err.Error()},
				}}, nil
			}
			return &RecordVal{Fields: map[string]Value{
				"tag":   StrVal{V: "ok"},
				"value": IntVal{V: n},
			}}, nil
		},
	}
}

func builtinParseFloat() *BuiltinDef {
	return &BuiltinDef{
		Name:       "parse_float",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("parse_float", self, args)
			if err != nil {
				return nil, err
			}
			var raw string
			switch x := v.(type) {
			case StrVal:
				raw = x.V
			case *BytesVal:
				raw = string(x.Data)
			default:
				return &RecordVal{Fields: map[string]Value{
					"tag":   StrVal{V: "err"},
					"error": StrVal{V: fmt.Sprintf("parse_float: expected Str or Bytes, got %s", v.TypeName())},
				}}, nil
			}
			s := strings.Trim(raw, " \t\r\n")
			if s == "" || strings.ContainsRune(s, '_') {
				return &RecordVal{Fields: map[string]Value{
					"tag":   StrVal{V: "err"},
					"error": StrVal{V: fmt.Sprintf("invalid float: %q", raw)},
				}}, nil
			}
			lower := strings.ToLower(s)
			if strings.HasPrefix(lower, "0x") || strings.HasPrefix(lower, "+0x") || strings.HasPrefix(lower, "-0x") {
				return &RecordVal{Fields: map[string]Value{
					"tag":   StrVal{V: "err"},
					"error": StrVal{V: fmt.Sprintf("invalid decimal float: %q", raw)},
				}}, nil
			}
			f, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return &RecordVal{Fields: map[string]Value{
					"tag":   StrVal{V: "err"},
					"error": StrVal{V: err.Error()},
				}}, nil
			}
			return &RecordVal{Fields: map[string]Value{
				"tag":   StrVal{V: "ok"},
				"value": FloatVal{V: f},
			}}, nil
		},
	}
}

func builtinToStr() *BuiltinDef {
	return &BuiltinDef{
		Name:       "to_str",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("to_str", self, args)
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("to_int", self, args)
			if err != nil {
				return nil, err
			}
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("to_float", self, args)
			if err != nil {
				return nil, err
			}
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("to_bool", self, args)
			if err != nil {
				return nil, err
			}
			return BoolVal{V: IsTruthy(v)}, nil
		},
	}
}

func builtinTypeOf() *BuiltinDef {
	return &BuiltinDef{
		Name:       "type_of",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("type_of", self, args)
			if err != nil {
				return nil, err
			}
			return StrVal{V: v.TypeName()}, nil
		},
	}
}

func builtinIsNil() *BuiltinDef {
	return &BuiltinDef{
		Name:       "is_nil",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("is_nil", self, args)
			if err != nil {
				return nil, err
			}
			_, ok := v.(NilVal)
			return BoolVal{V: ok}, nil
		},
	}
}

// --- Collections & HOFs ---

func builtinConcat() *BuiltinDef {
	return &BuiltinDef{
		Name:       "concat",
		IsEffect:   false,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) == 0 {
				return &ListVal{}, nil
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
				total := 0
				for _, a := range args {
					b, ok := a.(*BytesVal)
					if !ok {
						return nil, fmt.Errorf("concat: cannot mix Bytes with %s", a.TypeName())
					}
					total += len(b.Data)
				}
				out := make([]byte, 0, total)
				for _, a := range args {
					out = append(out, a.(*BytesVal).Data...)
				}
				return &BytesVal{Data: out}, nil
			}
			total := 0
			for _, a := range args {
				l, ok := a.(*ListVal)
				if !ok {
					return nil, fmt.Errorf("concat: expected List, got %s", a.TypeName())
				}
				total += len(l.Elems)
			}
			out := make([]Value, 0, total)
			for _, a := range args {
				out = append(out, a.(*ListVal).Elems...)
			}
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinLen() *BuiltinDef {
	return &BuiltinDef{
		Name:       "len",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("len", self, args)
			if err != nil {
				return nil, err
			}
			switch x := v.(type) {
			case *ListVal:
				return IntVal{V: int64(len(x.Elems))}, nil
			case *TupleVal:
				return IntVal{V: int64(len(x.Elems))}, nil
			case *RecordVal:
				return IntVal{V: int64(len(x.Fields))}, nil
			case StrVal:
				return IntVal{V: int64(utf8.RuneCountInString(x.V))}, nil
			case *BytesVal:
				return IntVal{V: int64(len(x.Data))}, nil
			case *ByteBufVal:
				return IntVal{V: int64(len(x.Data))}, nil
			case *MutListVal:
				return IntVal{V: int64(len(x.Elems))}, nil
			default:
				return nil, fmt.Errorf("len: unsupported type %s", v.TypeName())
			}
		},
	}
}

func builtinRange() *BuiltinDef {
	return &BuiltinDef{
		Name:       "range",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			params := self.ArgList
			if len(params) == 0 {
				params = args
			} else if len(args) > 0 {
				return nil, fmt.Errorf("range: unexpected extra trigger arguments")
			}

			var start, end, step int64
			switch len(params) {
			case 1:
				e, ok := params[0].(IntVal)
				if !ok {
					return nil, fmt.Errorf("range: end must be Int, got %s", params[0].TypeName())
				}
				start, end, step = 0, e.V, 1
			case 2:
				s, ok1 := params[0].(IntVal)
				e, ok2 := params[1].(IntVal)
				if !ok1 || !ok2 {
					return nil, fmt.Errorf("range: start and end must be Int")
				}
				start, end, step = s.V, e.V, 1
			case 3:
				s, ok1 := params[0].(IntVal)
				e, ok2 := params[1].(IntVal)
				st, ok3 := params[2].(IntVal)
				if !ok1 || !ok2 || !ok3 {
					return nil, fmt.Errorf("range: start, end, and step must be Int")
				}
				if st.V == 0 {
					return nil, fmt.Errorf("range: step cannot be 0")
				}
				start, end, step = s.V, e.V, st.V
			default:
				return nil, fmt.Errorf("range: expects 1, 2, or 3 arguments, got %d", len(params))
			}

			var out []Value
			if step > 0 {
				if end <= start {
					return &ListVal{}, nil
				}
				out = make([]Value, 0, (end-start+step-1)/step)
				for i := start; i < end; i += step {
					out = append(out, IntVal{V: i})
				}
			} else {
				if end >= start {
					return &ListVal{}, nil
				}
				negStep := -step
				out = make([]Value, 0, (start-end+negStep-1)/negStep)
				for i := start; i > end; i += step {
					out = append(out, IntVal{V: i})
				}
			}
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinRepeat() *BuiltinDef {
	return &BuiltinDef{
		Name:       "repeat",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			val, countVal, err := binaryArgs("repeat", self, args)
			if err != nil {
				return nil, err
			}
			n, ok := countVal.(IntVal)
			if !ok {
				return nil, fmt.Errorf("repeat: count must be Int, got %s", countVal.TypeName())
			}
			if n.V <= 0 {
				return &ListVal{}, nil
			}
			out := make([]Value, n.V)
			for i := int64(0); i < n.V; i++ {
				out[i] = val
			}
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinMap() *BuiltinDef {
	return &BuiltinDef{
		Name:       "map",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, fn, err := listAndArg("map", "f", self, args)
			if err != nil {
				return nil, err
			}
			out := make([]Value, len(listVal.Elems))
			w := rt.effectiveWiring(self.Wiring)
			for i, el := range listVal.Elems {
				res, err := rt.triggerValueWithWiring(fn, []Value{el}, w)
				if err != nil {
					return nil, err
				}
				out[i] = res
			}
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinFilter() *BuiltinDef {
	return &BuiltinDef{
		Name:       "filter",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, pred, err := listAndArg("filter", "pred", self, args)
			if err != nil {
				return nil, err
			}
			var out []Value
			w := rt.effectiveWiring(self.Wiring)
			for _, el := range listVal.Elems {
				res, err := rt.triggerValueWithWiring(pred, []Value{el}, w)
				if err != nil {
					return nil, err
				}
				if IsTruthy(res) {
					out = append(out, el)
				}
			}
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinFlatMap() *BuiltinDef {
	return &BuiltinDef{
		Name:       "flat_map",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, fn, err := listAndArg("flat_map", "f", self, args)
			if err != nil {
				return nil, err
			}
			var out []Value
			w := rt.effectiveWiring(self.Wiring)
			for _, el := range listVal.Elems {
				res, err := rt.triggerValueWithWiring(fn, []Value{el}, w)
				if err != nil {
					return nil, err
				}
				sub, ok := res.(*ListVal)
				if !ok {
					return nil, fmt.Errorf("flat_map: callback must return List, got %s", res.TypeName())
				}
				out = append(out, sub.Elems...)
			}
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinFold() *BuiltinDef {
	return &BuiltinDef{
		Name:       "fold",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, acc, fn, err := listAndTwoArgs("fold", "init", "f", self, args)
			if err != nil {
				return nil, err
			}
			w := rt.effectiveWiring(self.Wiring)
			for _, el := range listVal.Elems {
				acc, err = rt.triggerValueWithWiring(fn, []Value{acc, el}, w)
				if err != nil {
					return nil, err
				}
			}
			return acc, nil
		},
	}
}

// builtinFoldRight evaluates a right fold: f:(x_0, f:(x_1, ... f:(x_{n-1}, init))).
func builtinFoldRight() *BuiltinDef {
	return &BuiltinDef{
		Name:       "fold_right",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, acc, fn, err := listAndTwoArgs("fold_right", "init", "f", self, args)
			if err != nil {
				return nil, err
			}
			w := rt.effectiveWiring(self.Wiring)
			for i := len(listVal.Elems) - 1; i >= 0; i-- {
				acc, err = rt.triggerValueWithWiring(fn, []Value{listVal.Elems[i], acc}, w)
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, pred, err := listAndArg("partition", "pred", self, args)
			if err != nil {
				return nil, err
			}
			var yes, no []Value
			w := rt.effectiveWiring(self.Wiring)
			for _, el := range listVal.Elems {
				res, err := rt.triggerValueWithWiring(pred, []Value{el}, w)
				if err != nil {
					return nil, err
				}
				if IsTruthy(res) {
					yes = append(yes, el)
				} else {
					no = append(no, el)
				}
			}
			return &TupleVal{Elems: []Value{&ListVal{Elems: yes}, &ListVal{Elems: no}}}, nil
		},
	}
}

func builtinZip() *BuiltinDef {
	return &BuiltinDef{
		Name:       "zip",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			aVal, bVal, err := binaryArgs("zip", self, args)
			if err != nil {
				return nil, err
			}
			xs, ok1 := aVal.(*ListVal)
			ys, ok2 := bVal.(*ListVal)
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("zip: expected two Lists, got %s and %s", aVal.TypeName(), bVal.TypeName())
			}
			n := len(xs.Elems)
			if len(ys.Elems) < n {
				n = len(ys.Elems)
			}
			out := make([]Value, n)
			for i := 0; i < n; i++ {
				out[i] = &TupleVal{Elems: []Value{xs.Elems[i], ys.Elems[i]}}
			}
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinZipWith() *BuiltinDef {
	return &BuiltinDef{
		Name:       "zip_with",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			var xsVal, ysVal, fn Value
			switch {
			case len(self.ArgList) == 2 && len(args) == 1:
				// xs |> zip_with(ys, f)
				xsVal = args[0]
				ysVal = self.ArgList[0]
				fn = self.ArgList[1]
			case len(self.ArgList) == 1 && len(args) == 2:
				// zip_with(f):(xs, ys)
				xsVal = args[0]
				ysVal = args[1]
				fn = self.ArgList[0]
			case len(self.ArgList) == 0 && len(args) == 3:
				// zip_with:(xs, ys, f)
				xsVal = args[0]
				ysVal = args[1]
				fn = args[2]
			default:
				return nil, fmt.Errorf("zip_with: use `xs |> zip_with(ys, f)`, `zip_with(f):(xs, ys)`, or `zip_with:(xs, ys, f)`")
			}

			xs, ok1 := xsVal.(*ListVal)
			ys, ok2 := ysVal.(*ListVal)
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("zip_with: expected two Lists, got %s and %s", xsVal.TypeName(), ysVal.TypeName())
			}
			n := len(xs.Elems)
			if len(ys.Elems) < n {
				n = len(ys.Elems)
			}
			out := make([]Value, n)
			w := rt.effectiveWiring(self.Wiring)
			for i := 0; i < n; i++ {
				res, err := rt.triggerValueWithWiring(fn, []Value{xs.Elems[i], ys.Elems[i]}, w)
				if err != nil {
					return nil, err
				}
				out[i] = res
			}
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinAny() *BuiltinDef {
	return &BuiltinDef{
		Name:       "any",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, pred, err := listAndArg("any", "pred", self, args)
			if err != nil {
				return nil, err
			}
			w := rt.effectiveWiring(self.Wiring)
			for _, el := range listVal.Elems {
				res, err := rt.triggerValueWithWiring(pred, []Value{el}, w)
				if err != nil {
					return nil, err
				}
				if IsTruthy(res) {
					return BoolVal{V: true}, nil
				}
			}
			return BoolVal{V: false}, nil
		},
	}
}

func builtinAll() *BuiltinDef {
	return &BuiltinDef{
		Name:       "all",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, pred, err := listAndArg("all", "pred", self, args)
			if err != nil {
				return nil, err
			}
			w := rt.effectiveWiring(self.Wiring)
			for _, el := range listVal.Elems {
				res, err := rt.triggerValueWithWiring(pred, []Value{el}, w)
				if err != nil {
					return nil, err
				}
				if !IsTruthy(res) {
					return BoolVal{V: false}, nil
				}
			}
			return BoolVal{V: true}, nil
		},
	}
}

func builtinFind() *BuiltinDef {
	return &BuiltinDef{
		Name:       "find",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, pred, err := listAndArg("find", "pred", self, args)
			if err != nil {
				return nil, err
			}
			w := rt.effectiveWiring(self.Wiring)
			for _, el := range listVal.Elems {
				res, err := rt.triggerValueWithWiring(pred, []Value{el}, w)
				if err != nil {
					return nil, err
				}
				if IsTruthy(res) {
					return el, nil
				}
			}
			return NilVal{}, nil
		},
	}
}

func builtinCount() *BuiltinDef {
	return &BuiltinDef{
		Name:       "count",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, pred, err := listAndArg("count", "pred", self, args)
			if err != nil {
				return nil, err
			}
			var n int64
			w := rt.effectiveWiring(self.Wiring)
			for _, el := range listVal.Elems {
				res, err := rt.triggerValueWithWiring(pred, []Value{el}, w)
				if err != nil {
					return nil, err
				}
				if IsTruthy(res) {
					n++
				}
			}
			return IntVal{V: n}, nil
		},
	}
}

func builtinTake() *BuiltinDef {
	return &BuiltinDef{
		Name:       "take",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, nVal, err := listAndArg("take", "n", self, args)
			if err != nil {
				return nil, err
			}
			n, ok := nVal.(IntVal)
			if !ok {
				return nil, fmt.Errorf("take: count must be Int, got %s", nVal.TypeName())
			}
			if n.V <= 0 || len(listVal.Elems) == 0 {
				return &ListVal{}, nil
			}
			k := int(n.V)
			if int64(k) != n.V || k > len(listVal.Elems) {
				k = len(listVal.Elems)
			}
			out := make([]Value, k)
			copy(out, listVal.Elems[:k])
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinDrop() *BuiltinDef {
	return &BuiltinDef{
		Name:       "drop",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, nVal, err := listAndArg("drop", "n", self, args)
			if err != nil {
				return nil, err
			}
			n, ok := nVal.(IntVal)
			if !ok {
				return nil, fmt.Errorf("drop: count must be Int, got %s", nVal.TypeName())
			}
			if n.V <= 0 {
				out := make([]Value, len(listVal.Elems))
				copy(out, listVal.Elems)
				return &ListVal{Elems: out}, nil
			}
			if n.V >= int64(len(listVal.Elems)) {
				return &ListVal{}, nil
			}
			k := int(n.V)
			out := make([]Value, len(listVal.Elems)-k)
			copy(out, listVal.Elems[k:])
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinTakeWhile() *BuiltinDef {
	return &BuiltinDef{
		Name:       "take_while",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, pred, err := listAndArg("take_while", "pred", self, args)
			if err != nil {
				return nil, err
			}
			var out []Value
			w := rt.effectiveWiring(self.Wiring)
			for _, el := range listVal.Elems {
				res, err := rt.triggerValueWithWiring(pred, []Value{el}, w)
				if err != nil {
					return nil, err
				}
				if !IsTruthy(res) {
					break
				}
				out = append(out, el)
			}
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinDropWhile() *BuiltinDef {
	return &BuiltinDef{
		Name:       "drop_while",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, pred, err := listAndArg("drop_while", "pred", self, args)
			if err != nil {
				return nil, err
			}
			idx := 0
			w := rt.effectiveWiring(self.Wiring)
			for idx < len(listVal.Elems) {
				res, err := rt.triggerValueWithWiring(pred, []Value{listVal.Elems[idx]}, w)
				if err != nil {
					return nil, err
				}
				if !IsTruthy(res) {
					break
				}
				idx++
			}
			out := make([]Value, len(listVal.Elems)-idx)
			copy(out, listVal.Elems[idx:])
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinReverse() *BuiltinDef {
	return &BuiltinDef{
		Name:       "reverse",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("reverse", self, args)
			if err != nil {
				return nil, err
			}
			switch x := v.(type) {
			case *ListVal:
				n := len(x.Elems)
				out := make([]Value, n)
				for i := 0; i < n; i++ {
					out[i] = x.Elems[n-1-i]
				}
				return &ListVal{Elems: out}, nil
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

func builtinSortBy() *BuiltinDef {
	return &BuiltinDef{
		Name:       "sort_by",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, keyFn, err := listAndArg("sort_by", "key_fn", self, args)
			if err != nil {
				return nil, err
			}
			type keyed struct {
				elem Value
				key  Value
			}
			items := make([]keyed, len(listVal.Elems))
			w := rt.effectiveWiring(self.Wiring)
			for i, el := range listVal.Elems {
				k, err := rt.triggerValueWithWiring(keyFn, []Value{el}, w)
				if err != nil {
					return nil, err
				}
				items[i] = keyed{elem: el, key: k}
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
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinGroupBy() *BuiltinDef {
	return &BuiltinDef{
		Name:       "group_by",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, keyFn, err := listAndArg("group_by", "key_fn", self, args)
			if err != nil {
				return nil, err
			}
			groups := make(map[string][]Value)
			w := rt.effectiveWiring(self.Wiring)
			for _, el := range listVal.Elems {
				k, err := rt.triggerValueWithWiring(keyFn, []Value{el}, w)
				if err != nil {
					return nil, err
				}
				keyStr := k.Display()
				groups[keyStr] = append(groups[keyStr], el)
			}
			fields := make(map[string]Value, len(groups))
			for k, elems := range groups {
				fields[k] = &ListVal{Elems: elems}
			}
			return &RecordVal{Fields: fields}, nil
		},
	}
}

func builtinChunk() *BuiltinDef {
	return &BuiltinDef{
		Name:       "chunk",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			listVal, sizeVal, err := listAndArg("chunk", "size", self, args)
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
			n := len(listVal.Elems)
			if n == 0 {
				return &ListVal{}, nil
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
				part := make([]Value, end-i)
				copy(part, listVal.Elems[i:end])
				out = append(out, &ListVal{Elems: part})
			}
			return &ListVal{Elems: out}, nil
		},
	}
}

func builtinSum() *BuiltinDef {
	return &BuiltinDef{
		Name:       "sum",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("sum", self, args)
			if err != nil {
				return nil, err
			}
			lv, ok := v.(*ListVal)
			if !ok {
				return nil, fmt.Errorf("sum: expected List, got %s", v.TypeName())
			}
			var intAcc int64
			var floatAcc float64
			isFloat := false
			for _, el := range lv.Elems {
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
					return nil, fmt.Errorf("sum: expected Int or Float, got %s", el.TypeName())
				}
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("product", self, args)
			if err != nil {
				return nil, err
			}
			lv, ok := v.(*ListVal)
			if !ok {
				return nil, fmt.Errorf("product: expected List, got %s", v.TypeName())
			}
			var intAcc int64 = 1
			var floatAcc float64 = 1
			isFloat := false
			for _, el := range lv.Elems {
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
					return nil, fmt.Errorf("product: expected Int or Float, got %s", el.TypeName())
				}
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("abs", self, args)
			if err != nil {
				return nil, err
			}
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			a, b, err := binaryArgs("min", self, args)
			if err != nil {
				return nil, err
			}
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			a, b, err := binaryArgs("max", self, args)
			if err != nil {
				return nil, err
			}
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			var x, lo, hi Value
			switch {
			case len(self.ArgList) == 2 && len(args) == 1:
				// x |> clamp(lo, hi) === clamp(lo, hi):(x)
				x, lo, hi = args[0], self.ArgList[0], self.ArgList[1]
			case len(self.ArgList) == 0 && len(args) == 3:
				// clamp:(x, lo, hi)
				x, lo, hi = args[0], args[1], args[2]
			case len(self.ArgList) == 3 && len(args) == 0:
				// clamp(x, lo, hi):
				x, lo, hi = self.ArgList[0], self.ArgList[1], self.ArgList[2]
			default:
				return nil, fmt.Errorf("clamp: use `clamp:(x, lo, hi)` or `x |> clamp(lo, hi)`")
			}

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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			base, exp, err := binaryArgs("pow", self, args)
			if err != nil {
				return nil, err
			}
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("sqrt", self, args)
			if err != nil {
				return nil, err
			}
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("floor", self, args)
			if err != nil {
				return nil, err
			}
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("ceil", self, args)
			if err != nil {
				return nil, err
			}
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("round", self, args)
			if err != nil {
				return nil, err
			}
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			return unaryArg("id", self, args)
		},
	}
}

func builtinConst() *BuiltinDef {
	return &BuiltinDef{
		Name:       "const",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(self.ArgList) == 1 {
				return self.ArgList[0], nil
			}
			if len(self.ArgList) == 0 && len(args) == 2 {
				return args[0], nil
			}
			return nil, fmt.Errorf("const: use `const(v):(ignored)` or `const:(v, ignored)`")
		},
	}
}

func builtinCompose() *BuiltinDef {
	return &BuiltinDef{
		Name:       "compose",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			w := rt.effectiveWiring(self.Wiring)
			// Curried form: compose(f, g):(x) -> f:(g:(x)) (supports 2+ functions)
			if len(self.ArgList) >= 2 {
				last := len(self.ArgList) - 1
				val, err := rt.triggerValueWithWiring(self.ArgList[last], args, w)
				if err != nil {
					return nil, err
				}
				for i := last - 1; i >= 0; i-- {
					val, err = rt.triggerValueWithWiring(self.ArgList[i], []Value{val}, w)
					if err != nil {
						return nil, err
					}
				}
				return val, nil
			}
			// Direct form: compose:(f, g, x) -> f:(g:(x))
			if len(self.ArgList) == 0 && len(args) == 3 {
				mid, err := rt.triggerValueWithWiring(args[1], []Value{args[2]}, w)
				if err != nil {
					return nil, err
				}
				return rt.triggerValueWithWiring(args[0], []Value{mid}, w)
			}
			return nil, fmt.Errorf("compose: use `compose(f, g):(x)` or `compose:(f, g, x)`")
		},
	}
}

func builtinAssert() *BuiltinDef {
	return &BuiltinDef{
		Name:       "assert",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			var cond Value
			var msg Value
			switch {
			case len(self.ArgList) == 0 && len(args) == 1:
				cond = args[0]
			case len(self.ArgList) == 0 && len(args) == 2:
				cond, msg = args[0], args[1]
			case len(self.ArgList) == 1 && len(args) == 0:
				cond = self.ArgList[0]
			case len(self.ArgList) == 2 && len(args) == 0:
				cond, msg = self.ArgList[0], self.ArgList[1]
			case len(self.ArgList) == 1 && len(args) == 1:
				// cond |> assert(msg)
				cond, msg = args[0], self.ArgList[0]
			default:
				return nil, fmt.Errorf("assert: expects (cond) or (cond, msg)")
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
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(self.ArgList) == 0 && len(args) == 0 {
				return nil, fmt.Errorf("panic")
			}
			msg, err := unaryArg("panic", self, args)
			if err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("panic: %s", msg.Display())
		},
	}
}
