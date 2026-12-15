package eval

import (
	"fmt"
	"strings"

	"github.com/JDK8u341/soli/internal/token"
)

type arrNode struct {
	data []int64  // non-nil iff this node is the current root
	idx  int      // >= 0: Set diff (old val at idx); -1: Push diff (child has +1 elem); -2: Pop diff (this node had extra val)
	val  int64
	next *arrNode // points toward the current root
}

// IArrayVal is an immutable persistent unboxed int64 array backed by Conchon-Filliâtre rerooting.
// Linear updates (`set`, `push`, `pop`) and reads (`get`) execute in O(1) time with zero slice copies,
// while arbitrary historical snapshots remain 100% immutable.
type IArrayVal struct {
	node   *arrNode
	length int
}

var emptyIArrayVal = &IArrayVal{node: &arrNode{data: []int64{}}, length: 0}

// EmptyIArrayVal returns an empty persistent IArrayVal.
func EmptyIArrayVal() *IArrayVal {
	return &IArrayVal{node: &arrNode{data: nil}, length: 0}
}

// NewIArrayVal wraps a fresh owned int64 slice as a persistent IArrayVal.
func NewIArrayVal(data []int64) *IArrayVal {
	if len(data) == 0 {
		return EmptyIArrayVal()
	}
	return &IArrayVal{
		node:   &arrNode{data: data},
		length: len(data),
	}
}

// reroot iteratively moves the backing slice to a.node so a.node.data != nil.
func (a *IArrayVal) reroot() []int64 {
	if a == nil || a.node == nil {
		return nil
	}
	if a.node.data != nil || a.node.next == nil {
		return a.node.data
	}
	// Collect chain from a.node to current root.
	var path []*arrNode
	cur := a.node
	for cur.next != nil {
		path = append(path, cur)
		cur = cur.next
	}
	root := cur
	data := root.data
	for i := len(path) - 1; i >= 0; i-- {
		n := path[i]
		switch n.idx {
		case -1: // n -> root was a Push: shrink data by 1; root becomes Pop diff storing popped val
			lastIdx := len(data) - 1
			popped := data[lastIdx]
			root.data = nil
			root.idx = -2
			root.val = popped
			root.next = n
			data = data[:lastIdx]
		case -2: // n -> root was a Pop: restore n.val at end; root becomes Push diff
			data = append(data, n.val)
			root.data = nil
			root.idx = -1
			root.val = 0
			root.next = n
		default: // Set diff at n.idx
			oldAtRoot := data[n.idx]
			data[n.idx] = n.val
			root.data = nil
			root.idx = n.idx
			root.val = oldAtRoot
			root.next = n
		}
		n.data = data
		n.idx = 0
		n.val = 0
		n.next = nil
		root = n
	}
	return a.node.data
}

func (a *IArrayVal) Len() int {
	if a == nil {
		return 0
	}
	return a.length
}

func (a *IArrayVal) Get(i int) int64 {
	if a.node.data != nil {
		return a.node.data[i]
	}
	return a.reroot()[i]
}

func (a *IArrayVal) Set(i int, v int64) *IArrayVal {
	data := a.node.data
	if data == nil {
		data = a.reroot()
	}
	oldVal := data[i]
	if oldVal == v {
		return a
	}
	data[i] = v
	newNode := &arrNode{data: data}
	a.node.data = nil
	a.node.idx = i
	a.node.val = oldVal
	a.node.next = newNode
	return &IArrayVal{node: newNode, length: a.length}
}

func (a *IArrayVal) Push(v int64) *IArrayVal {
	if a == nil || a.length == 0 {
		buf := make([]int64, 1, 16)
		buf[0] = v
		return &IArrayVal{node: &arrNode{data: buf}, length: 1}
	}
	data := a.node.data
	if data == nil {
		data = a.reroot()
	}
	data = append(data, v)
	newNode := &arrNode{data: data}
	a.node.data = nil
	a.node.idx = -1
	a.node.val = 0
	a.node.next = newNode
	return &IArrayVal{node: newNode, length: a.length + 1}
}

func (a *IArrayVal) Pop() *IArrayVal {
	if a == nil || a.length <= 1 {
		return EmptyIArrayVal()
	}
	data := a.node.data
	if data == nil {
		data = a.reroot()
	}
	lastIdx := len(data) - 1
	oldTail := data[lastIdx]
	newData := data[:lastIdx]
	newNode := &arrNode{data: newData}
	a.node.data = nil
	a.node.idx = -2
	a.node.val = oldTail
	a.node.next = newNode
	return &IArrayVal{node: newNode, length: a.length - 1}
}

func (a *IArrayVal) CopySlice(start, end int) *IArrayVal {
	if start >= end {
		return EmptyIArrayVal()
	}
	data := a.reroot()
	out := make([]int64, end-start)
	copy(out, data[start:end])
	return &IArrayVal{node: &arrNode{data: out}, length: len(out)}
}

func (*IArrayVal) TypeName() string { return "IArray" }

func (a *IArrayVal) Display() string {
	n := a.Len()
	if n == 0 {
		return "iarray[]"
	}
	data := a.reroot()
	var sb strings.Builder
	sb.WriteString("iarray[")
	for i, v := range data {
		if i > 0 {
			sb.WriteString(", ")
		}
		fmt.Fprintf(&sb, "%d", v)
	}
	sb.WriteByte(']')
	return sb.String()
}

func (a *IArrayVal) CanonicalKey() (string, bool) {
	n := a.Len()
	if n == 0 {
		return "IA:0:[]", true
	}
	data := a.reroot()
	var sb strings.Builder
	fmt.Fprintf(&sb, "IA:%d:[", n)
	for i, v := range data {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, "%d", v)
	}
	sb.WriteByte(']')
	return sb.String(), true
}

func (a *IArrayVal) Equal(o Value) bool {
	ov, ok := o.(*IArrayVal)
	if !ok {
		return false
	}
	if a == ov {
		return true
	}
	if a.Len() != ov.Len() {
		return false
	}
	if a.Len() == 0 {
		return true
	}
	ad := a.reroot()
	// If ov is in the same rerooting component, ov.node.data is now nil; copy ad before rerooting ov.
	if ov.node.data == nil {
		cp := make([]int64, len(ad))
		copy(cp, ad)
		ad = cp
	}
	bd := ov.reroot()
	for i := range ad {
		if ad[i] != bd[i] {
			return false
		}
	}
	return true
}

func builtinIArrayModule() *BuiltinDef {
	asIArr := func(fn string, v Value) (*IArrayVal, error) {
		a, ok := v.(*IArrayVal)
		if !ok {
			return nil, newRuntimeErr(ErrType, token.Pos{}, "iarray.%s: expected IArray, got %s", fn, v.TypeName())
		}
		return a, nil
	}
	return &BuiltinDef{
		Name:       "iarray",
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"empty": fastBuiltin("empty", 0, func(rt *Runtime, args []Value) (Value, error) {
				return EmptyIArrayVal(), nil
			}),
			"make": fastBuiltin("make", 2, func(rt *Runtime, args []Value) (Value, error) {
				nv, ok1 := args[0].(IntVal)
				fv, ok2 := args[1].(IntVal)
				if !ok1 || !ok2 {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "iarray.make(n, fill): expects (Int, Int)")
				}
				if nv.V < 0 {
					return nil, newRuntimeErr(ErrInvalidArg, token.Pos{}, "iarray.make: negative length %d", nv.V)
				}
				if nv.V == 0 {
					return EmptyIArrayVal(), nil
				}
				buf := make([]int64, int(nv.V))
				if fv.V != 0 {
					for i := range buf {
						buf[i] = fv.V
					}
				}
				return NewIArrayVal(buf), nil
			}),
			"len": fastBuiltin("len", 1, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asIArr("len", args[0])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(a.Len())), nil
			}),
			"get": fastBuiltin("get", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asIArr("get", args[0])
				if err != nil {
					return nil, err
				}
				iv, ok := args[1].(IntVal)
				if !ok {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "iarray.get(arr, i): index must be Int, got %s", args[1].TypeName())
				}
				idx := iv.V
				n := int64(a.Len())
				if idx < 0 {
					idx += n
				}
				if idx < 0 || idx >= n {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "iarray.get(%d) out of range [0, %d)", iv.V, n)
				}
				return boxInt(a.Get(int(idx))), nil
			}),
			"set": fastBuiltin("set", 3, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asIArr("set", args[0])
				if err != nil {
					return nil, err
				}
				iv, ok1 := args[1].(IntVal)
				vv, ok2 := args[2].(IntVal)
				if !ok1 || !ok2 {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "iarray.set(arr, i, v): expects (IArray, Int, Int)")
				}
				idx := iv.V
				n := int64(a.Len())
				if idx < 0 {
					idx += n
				}
				if idx < 0 || idx >= n {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "iarray.set(%d) out of range [0, %d)", iv.V, n)
				}
				return a.Set(int(idx), vv.V), nil
			}),
			"push": fastBuiltin("push", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asIArr("push", args[0])
				if err != nil {
					return nil, err
				}
				vv, ok := args[1].(IntVal)
				if !ok {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "iarray.push(arr, v): value must be Int, got %s", args[1].TypeName())
				}
				return a.Push(vv.V), nil
			}),
			"pop": fastBuiltin("pop", 1, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asIArr("pop", args[0])
				if err != nil {
					return nil, err
				}
				if a.Len() == 0 {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "iarray.pop: empty array")
				}
				return a.Pop(), nil
			}),
			"slice": fastBuiltin("slice", 3, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asIArr("slice", args[0])
				if err != nil {
					return nil, err
				}
				sv, ok1 := args[1].(IntVal)
				ev, ok2 := args[2].(IntVal)
				if !ok1 || !ok2 {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "iarray.slice(arr, start, end): expects Int bounds")
				}
				s, e := clampByteBounds(sv.V, ev.V, int64(a.Len()))
				return a.CopySlice(int(s), int(e)), nil
			}),
			"concat": fastBuiltin("concat", -1, func(rt *Runtime, args []Value) (Value, error) {
				total := 0
				arrs := make([]*IArrayVal, len(args))
				for i, arg := range args {
					a, err := asIArr("concat", arg)
					if err != nil {
						return nil, err
					}
					arrs[i] = a
					total += a.Len()
				}
				if total == 0 {
					return EmptyIArrayVal(), nil
				}
				out := make([]int64, total)
				pos := 0
				for _, a := range arrs {
					if a.Len() == 0 {
						continue
					}
					d := a.reroot()
					copy(out[pos:], d)
					pos += len(d)
				}
				return NewIArrayVal(out), nil
			}),
			"from_list": fastBuiltin("from_list", 1, func(rt *Runtime, args []Value) (Value, error) {
				lv, ok := args[0].(*ListVal)
				if !ok {
					return nil, fmt.Errorf("iarray.from_list: expected List, got %s", args[0].TypeName())
				}
				n := lv.Len()
				if n == 0 {
					return EmptyIArrayVal(), nil
				}
				out := make([]int64, n)
				var convErr error
				lv.ForEach(func(i int, el Value) bool {
					iv, ok := el.(IntVal)
					if !ok {
						convErr = fmt.Errorf("iarray.from_list: element %d must be Int, got %s", i, el.TypeName())
						return false
					}
					out[i] = iv.V
					return true
				})
				if convErr != nil {
					return nil, convErr
				}
				return NewIArrayVal(out), nil
			}),
			"to_list": fastBuiltin("to_list", 1, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asIArr("to_list", args[0])
				if err != nil {
					return nil, err
				}
				if a.Len() == 0 {
					return emptyListVal, nil
				}
				data := a.reroot()
				elems := make([]Value, len(data))
				for i, v := range data {
					elems[i] = boxInt(v)
				}
				return NewListVal(elems), nil
			}),
			"from_bytes": fastBuiltin("from_bytes", 1, func(rt *Runtime, args []Value) (Value, error) {
				bs, err := asRawBytes(args[0], "iarray.from_bytes")
				if err != nil {
					return nil, err
				}
				if len(bs) == 0 {
					return EmptyIArrayVal(), nil
				}
				out := make([]int64, len(bs))
				for i, b := range bs {
					out[i] = int64(b)
				}
				return NewIArrayVal(out), nil
			}),
			"to_bytes": fastBuiltin("to_bytes", -1, func(rt *Runtime, args []Value) (Value, error) {
				if len(args) != 1 && len(args) != 3 {
					return nil, fmt.Errorf("iarray.to_bytes(arr[, start, end]) expects 1 or 3 arguments, got %d", len(args))
				}
				a, err := asIArr("to_bytes", args[0])
				if err != nil {
					return nil, err
				}
				n := int64(a.Len())
				s, e := int64(0), n
				if len(args) == 3 {
					sv, ok1 := args[1].(IntVal)
					ev, ok2 := args[2].(IntVal)
					if !ok1 || !ok2 {
						return nil, fmt.Errorf("iarray.to_bytes: start and end must be Int")
					}
					s, e = clampByteBounds(sv.V, ev.V, n)
				}
				if s >= e {
					return emptyBytesVal, nil
				}
				data := a.reroot()
				out := make([]byte, int(e-s))
				for i := int(s); i < int(e); i++ {
					v := data[i]
					if v < 0 || v > 255 {
						return nil, fmt.Errorf("iarray.to_bytes: element %d (%d) out of byte range 0..255", i, v)
					}
					out[i-int(s)] = byte(v)
				}
				return NewBytesVal(out), nil
			}),
		},
	}
}
