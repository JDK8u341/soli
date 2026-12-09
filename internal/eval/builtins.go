package eval

import (
	"fmt"
	"math"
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
	ioPrint := &BuiltinDef{
		Name:       "io:print",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("io:print: takes 0 trigger arguments, got %d", len(args))
			}
			v := self.ArgList[0]
			_, err := fmt.Fprint(rt.Stdout, v.Display())
			return NilVal{}, err
		},
	}

	ioPrintln := &BuiltinDef{
		Name:       "io:println",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("io:println: takes 0 trigger arguments, got %d", len(args))
			}
			v := self.ArgList[0]
			_, err := fmt.Fprintln(rt.Stdout, v.Display())
			return NilVal{}, err
		},
	}

	ioDef := &BuiltinDef{
		Name:       "io",
		IsEffect:   true,
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"print":   ioPrint,
			"println": ioPrintln,
		},
	}

	toStrDef := &BuiltinDef{
		Name:       "to_str",
		IsEffect:   false,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 1 {
				return nil, fmt.Errorf("to_str: expects 1 argument, got %d", len(args))
			}
			return StrVal{V: args[0].Display()}, nil
		},
	}

	concatDef := &BuiltinDef{
		Name:       "concat",
		IsEffect:   false,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) == 0 {
				return &ListVal{}, nil
			}
			// If first argument is Str, concatenate strings.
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
			var out []Value
			for _, a := range args {
				l, ok := a.(*ListVal)
				if !ok {
					return nil, fmt.Errorf("concat: expected List, got %s", a.TypeName())
				}
				out = append(out, l.Elems...)
			}
			return &ListVal{Elems: out}, nil
		},
	}

	partitionDef := &BuiltinDef{
		Name:       "partition",
		IsEffect:   false,
		ParamCount: -1, // 0 args (`partition:(xs, pred)`) or 1 arg (`partition(pred):(xs)`)
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			var listVal *ListVal
			var pred Value
			if len(self.ArgList) == 1 && len(args) == 1 {
				pred = self.ArgList[0]
				lv, ok := args[0].(*ListVal)
				if !ok {
					return nil, fmt.Errorf("partition: expected List, got %s", args[0].TypeName())
				}
				listVal = lv
			} else if len(self.ArgList) == 0 && len(args) == 2 {
				lv, ok := args[0].(*ListVal)
				if !ok {
					return nil, fmt.Errorf("partition: expected List as first argument, got %s", args[0].TypeName())
				}
				listVal = lv
				pred = args[1]
			} else {
				return nil, fmt.Errorf("partition: use `partition(pred):(list)` or `partition:(list, pred)`")
			}

			var yes, no []Value
			for _, el := range listVal.Elems {
				res, err := rt.triggerValue(pred, []Value{el})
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

	filterDef := &BuiltinDef{
		Name:       "filter",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			var listVal *ListVal
			var pred Value
			if len(self.ArgList) == 1 && len(args) == 1 {
				pred = self.ArgList[0]
				lv, ok := args[0].(*ListVal)
				if !ok {
					return nil, fmt.Errorf("filter: expected List, got %s", args[0].TypeName())
				}
				listVal = lv
			} else if len(self.ArgList) == 0 && len(args) == 2 {
				lv, ok := args[0].(*ListVal)
				if !ok {
					return nil, fmt.Errorf("filter: expected List as first argument, got %s", args[0].TypeName())
				}
				listVal = lv
				pred = args[1]
			} else {
				return nil, fmt.Errorf("filter: use `filter(pred):(list)` or `filter:(list, pred)`")
			}

			var out []Value
			for _, el := range listVal.Elems {
				res, err := rt.triggerValue(pred, []Value{el})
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

	mapDef := &BuiltinDef{
		Name:       "map",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			var listVal *ListVal
			var fn Value
			if len(self.ArgList) == 1 && len(args) == 1 {
				fn = self.ArgList[0]
				lv, ok := args[0].(*ListVal)
				if !ok {
					return nil, fmt.Errorf("map: expected List, got %s", args[0].TypeName())
				}
				listVal = lv
			} else if len(self.ArgList) == 0 && len(args) == 2 {
				lv, ok := args[0].(*ListVal)
				if !ok {
					return nil, fmt.Errorf("map: expected List as first argument, got %s", args[0].TypeName())
				}
				listVal = lv
				fn = args[1]
			} else {
				return nil, fmt.Errorf("map: use `map(f):(list)` or `map:(list, f)`")
			}

			out := make([]Value, len(listVal.Elems))
			for i, el := range listVal.Elems {
				res, err := rt.triggerValue(fn, []Value{el})
				if err != nil {
					return nil, err
				}
				out[i] = res
			}
			return &ListVal{Elems: out}, nil
		},
	}

	foldDef := &BuiltinDef{
		Name:       "fold",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			var listVal *ListVal
			var acc Value
			var fn Value
			if len(self.ArgList) == 2 && len(args) == 1 {
				acc = self.ArgList[0]
				fn = self.ArgList[1]
				lv, ok := args[0].(*ListVal)
				if !ok {
					return nil, fmt.Errorf("fold: expected List, got %s", args[0].TypeName())
				}
				listVal = lv
			} else if len(self.ArgList) == 0 && len(args) == 3 {
				lv, ok := args[0].(*ListVal)
				if !ok {
					return nil, fmt.Errorf("fold: expected List as first argument, got %s", args[0].TypeName())
				}
				listVal = lv
				acc = args[1]
				fn = args[2]
			} else {
				return nil, fmt.Errorf("fold: use `fold(init, f):(list)` or `fold:(list, init, f)`")
			}

			var err error
			for _, el := range listVal.Elems {
				acc, err = rt.triggerValue(fn, []Value{acc, el})
				if err != nil {
					return nil, err
				}
			}
			return acc, nil
		},
	}

	rangeDef := &BuiltinDef{
		Name:       "range",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			params := self.ArgList
			if len(params) == 0 {
				params = args
			}
			if len(params) != 2 {
				return nil, fmt.Errorf("range: expects (start, end), got %d args", len(params))
			}
			start, ok1 := params[0].(IntVal)
			end, ok2 := params[1].(IntVal)
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("range: start and end must be Int")
			}
			if end.V <= start.V {
				return &ListVal{}, nil
			}
			out := make([]Value, 0, end.V-start.V)
			for i := start.V; i < end.V; i++ {
				out = append(out, IntVal{V: i})
			}
			return &ListVal{Elems: out}, nil
		},
	}

	lenDef := &BuiltinDef{
		Name:       "len",
		IsEffect:   false,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 1 {
				return nil, fmt.Errorf("len: expects 1 argument, got %d", len(args))
			}
			switch v := args[0].(type) {
			case *ListVal:
				return IntVal{V: int64(len(v.Elems))}, nil
			case *TupleVal:
				return IntVal{V: int64(len(v.Elems))}, nil
			case StrVal:
				return IntVal{V: int64(utf8.RuneCountInString(v.V))}, nil
			default:
				return nil, fmt.Errorf("len: unsupported type %s", args[0].TypeName())
			}
		},
	}

	absDef := &BuiltinDef{
		Name:       "abs",
		IsEffect:   false,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 1 {
				return nil, fmt.Errorf("abs: expects 1 argument, got %d", len(args))
			}
			switch v := args[0].(type) {
			case IntVal:
				if v.V < 0 {
					return IntVal{V: -v.V}, nil
				}
				return v, nil
			case FloatVal:
				return FloatVal{V: math.Abs(v.V)}, nil
			default:
				return nil, fmt.Errorf("abs: expected number, got %s", args[0].TypeName())
			}
		},
	}

	minDef := &BuiltinDef{
		Name:       "min",
		IsEffect:   false,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 2 {
				return nil, fmt.Errorf("min: expects 2 arguments, got %d", len(args))
			}
			cmp, err := compareNums(args[0], args[1])
			if err != nil {
				return nil, err
			}
			if cmp <= 0 {
				return args[0], nil
			}
			return args[1], nil
		},
	}

	maxDef := &BuiltinDef{
		Name:       "max",
		IsEffect:   false,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 2 {
				return nil, fmt.Errorf("max: expects 2 arguments, got %d", len(args))
			}
			cmp, err := compareNums(args[0], args[1])
			if err != nil {
				return nil, err
			}
			if cmp >= 0 {
				return args[0], nil
			}
			return args[1], nil
		},
	}

	return map[string]*BuiltinDef{
		"io":        ioDef,
		"to_str":    toStrDef,
		"concat":    concatDef,
		"partition": partitionDef,
		"filter":    filterDef,
		"map":       mapDef,
		"fold":      foldDef,
		"range":     rangeDef,
		"len":       lenDef,
		"abs":       absDef,
		"min":       minDef,
		"max":       maxDef,
	}
}

func evalValueMethod(target Value, name string, args []Value) (Value, error) {
	switch v := target.(type) {
	case *ListVal:
		switch name {
		case "len":
			if len(args) != 0 {
				return nil, fmt.Errorf("List:len() takes 0 arguments")
			}
			return IntVal{V: int64(len(v.Elems))}, nil
		case "is_empty":
			if len(args) != 0 {
				return nil, fmt.Errorf("List:is_empty() takes 0 arguments")
			}
			return BoolVal{V: len(v.Elems) == 0}, nil
		case "head":
			if len(args) != 0 {
				return nil, fmt.Errorf("List:head() takes 0 arguments")
			}
			if len(v.Elems) == 0 {
				return nil, fmt.Errorf("List:head() called on empty list")
			}
			return v.Elems[0], nil
		case "tail":
			if len(args) != 0 {
				return nil, fmt.Errorf("List:tail() takes 0 arguments")
			}
			if len(v.Elems) == 0 {
				return nil, fmt.Errorf("List:tail() called on empty list")
			}
			tail := make([]Value, len(v.Elems)-1)
			copy(tail, v.Elems[1:])
			return &ListVal{Elems: tail}, nil
		case "uncons":
			if len(args) != 0 {
				return nil, fmt.Errorf("List:uncons() takes 0 arguments")
			}
			if len(v.Elems) == 0 {
				return nil, fmt.Errorf("List:uncons() called on empty list")
			}
			tail := make([]Value, len(v.Elems)-1)
			copy(tail, v.Elems[1:])
			return &TupleVal{Elems: []Value{v.Elems[0], &ListVal{Elems: tail}}}, nil
		case "get":
			if len(args) != 1 {
				return nil, fmt.Errorf("List:get(i) takes 1 argument")
			}
			idx, ok := args[0].(IntVal)
			if !ok {
				return nil, fmt.Errorf("List:get(i) index must be Int")
			}
			if idx.V < 0 || int(idx.V) >= len(v.Elems) {
				return nil, fmt.Errorf("List:get(%d) out of range [0, %d)", idx.V, len(v.Elems))
			}
			return v.Elems[idx.V], nil
		case "push":
			if len(args) != 1 {
				return nil, fmt.Errorf("List:push(v) takes 1 argument")
			}
			next := make([]Value, len(v.Elems)+1)
			copy(next, v.Elems)
			next[len(v.Elems)] = args[0]
			return &ListVal{Elems: next}, nil
		}

	case *TupleVal:
		switch name {
		case "len":
			return IntVal{V: int64(len(v.Elems))}, nil
		case "get":
			if len(args) != 1 {
				return nil, fmt.Errorf("Tuple:get(i) takes 1 argument")
			}
			idx, ok := args[0].(IntVal)
			if !ok {
				return nil, fmt.Errorf("Tuple:get(i) index must be Int")
			}
			if idx.V < 0 || int(idx.V) >= len(v.Elems) {
				return nil, fmt.Errorf("Tuple:get(%d) out of range [0, %d)", idx.V, len(v.Elems))
			}
			return v.Elems[idx.V], nil
		}

	case StrVal:
		switch name {
		case "len":
			return IntVal{V: int64(utf8.RuneCountInString(v.V))}, nil
		case "is_empty":
			return BoolVal{V: len(v.V) == 0}, nil
		case "upper":
			return StrVal{V: strings.ToUpper(v.V)}, nil
		case "lower":
			return StrVal{V: strings.ToLower(v.V)}, nil
		case "trim":
			return StrVal{V: strings.TrimSpace(v.V)}, nil
		case "contains":
			if len(args) != 1 {
				return nil, fmt.Errorf("Str:contains(sub) takes 1 argument")
			}
			sub, ok := args[0].(StrVal)
			if !ok {
				return nil, fmt.Errorf("Str:contains(sub) expects Str")
			}
			return BoolVal{V: strings.Contains(v.V, sub.V)}, nil
		case "split":
			if len(args) != 1 {
				return nil, fmt.Errorf("Str:split(sep) takes 1 argument")
			}
			sep, ok := args[0].(StrVal)
			if !ok {
				return nil, fmt.Errorf("Str:split(sep) expects Str")
			}
			parts := strings.Split(v.V, sep.V)
			elems := make([]Value, len(parts))
			for i, p := range parts {
				elems[i] = StrVal{V: p}
			}
			return &ListVal{Elems: elems}, nil
		}

	case *RecordVal:
		switch name {
		case "keys":
			keys := v.SortedKeys()
			elems := make([]Value, len(keys))
			for i, k := range keys {
				elems[i] = StrVal{V: k}
			}
			return &ListVal{Elems: elems}, nil
		case "has":
			if len(args) != 1 {
				return nil, fmt.Errorf("Record:has(k) takes 1 argument")
			}
			k, ok := args[0].(StrVal)
			if !ok {
				return nil, fmt.Errorf("Record:has(k) expects Str")
			}
			_, exists := v.Fields[k.V]
			return BoolVal{V: exists}, nil
		}
	}

	return nil, fmt.Errorf("%s has no method %q", target.TypeName(), name)
}

func compareNums(a, b Value) (int, error) {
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
			af := float64(av.V)
			if af < bv.V {
				return -1, nil
			}
			if af > bv.V {
				return 1, nil
			}
			return 0, nil
		}
	case FloatVal:
		switch bv := b.(type) {
		case IntVal:
			bf := float64(bv.V)
			if av.V < bf {
				return -1, nil
			}
			if av.V > bf {
				return 1, nil
			}
			return 0, nil
		case FloatVal:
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
	}
	return 0, fmt.Errorf("cannot compare %s and %s", a.TypeName(), b.TypeName())
}
