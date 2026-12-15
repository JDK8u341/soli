package eval

import (
	"fmt"
	"sort"
)

// A suspended collection operation. Each callback returns to the same
// opTrigger. The cursor and partial result live in the caller, so a recursive
// map/fold callback never needs another Go call just to resume iteration.
type vmHOF struct {
	chain       []*DefRefVal
	stage       int
	mid         Value
	node        *NodeInstance
	fn          *DefRefVal
	xs, ys      *ListVal
	acc         Value
	i, n, count int
	out, other  listBuilder
	keys        []Value
	current     *NodeInstance
}

// Flatten nested compose calls in application order. Unsupported callbacks
// keep their original builtin path, including original argument diagnostics.
func (h *vmHOF) callbacks(fn *DefRefVal, arity int) bool {
	stack := []*DefRefVal{fn}
	for len(stack) > 0 {
		top := len(stack) - 1
		f := stack[top]
		stack = stack[:top]
		if f.Builtin == builtinComposeApplyDef {
			if f.Parent == nil || len(f.Parent.ArgList)+len(stack)+len(h.chain) > 256 {
				return false
			}
			for _, v := range f.Parent.ArgList {
				b, ok := v.(*DefRefVal)
				if !ok {
					return false
				}
				stack = append(stack, b)
			}
			continue
		}
		if f.Compiled == nil || f.Compiled.vm == nil || f.Compiled.OutputIR == nil || arity < 1 || arity > len(f.Compiled.Params) || arity < len(f.Compiled.Params) && !f.Compiled.HasDefaults {
			return false
		}
		if h.fn == nil {
			h.fn = f
		} else {
			h.chain = append(h.chain, f)
		}
		arity = 1
	}
	return h.fn != nil
}

func (rt *Runtime) beginHOF(n *NodeInstance) *vmHOF {
	if n.defaultState != stateUnforced || n.Builtin == nil {
		return nil
	}
	if n.Builtin == builtinComposeApplyDef {
		h := &vmHOF{node: n}
		if !h.callbacks(&DefRefVal{Builtin: n.Builtin, Parent: n.Parent}, len(n.ArgList)) {
			return nil
		}
		n.defaultState = stateEvaluating
		rt.evalStack = append(rt.evalStack, evalFrame{n, -1})
		return h
	}
	name := n.Builtin.Name
	if rt.Builtins[name] != n.Builtin || len(n.ArgList) < 2 {
		return nil
	}
	switch name {
	case "map", "filter", "flat_map", "any", "all", "count", "find", "partition", "take_while", "drop_while", "sort_by", "group_by", "fold", "fold_right", "zip_with":
	default:
		return nil
	}
	h := &vmHOF{node: n}
	a := n.ArgList
	fn, ok := a[len(a)-1].(*DefRefVal)
	if !ok || !h.callbacks(fn, len(a)-1) {
		return nil
	}
	xs, ok := a[0].(*ListVal)
	if !ok || xs.Len() == 0 {
		return nil
	}
	h.xs = xs
	h.n = xs.Len()
	switch name {
	case "zip_with":
		h.ys, ok = a[1].(*ListVal)
		if !ok || h.ys.Len() == 0 {
			return nil
		}
		h.n = min(h.n, h.ys.Len())
	case "fold", "fold_right":
		h.acc = a[1]
	case "sort_by", "group_by":
		h.keys = make([]Value, h.n)
	}
	h.out = newListBuilder(h.n)
	h.other = newListBuilder(h.n)
	n.defaultState = stateEvaluating
	rt.evalStack = append(rt.evalStack, evalFrame{n, -1})
	return h
}

func (h *vmHOF) next(rt *Runtime) (*NodeInstance, int) {
	k := h.i
	f := h.fn
	var buf [2]Value
	var args []Value
	switch {
	case h.stage > 0:
		f = h.chain[h.stage-1]
		buf[0] = h.mid
		args = buf[:1]
	case h.node.Builtin == builtinComposeApplyDef:
		args = h.node.ArgList
	default:
		buf[0] = h.xs.Get(k)
		switch h.node.Builtin.Name {
		case "fold":
			buf[1] = buf[0]
			buf[0] = h.acc
		case "fold_right":
			buf[0] = h.xs.Get(h.n - k - 1)
			buf[1] = h.acc
		case "zip_with":
			buf[1] = h.ys.Get(k)
		}
		args = buf[:len(h.node.ArgList)-1]
	}
	mode := -1
	if len(args) < len(f.Compiled.Params) {
		partial := make([]Value, len(f.Compiled.Params))
		copy(partial, args)
		args = partial
		mode = vmBind
	}
	h.current = rt.acquireNode(f.Compiled, f.Parent, args, true)
	return h.current, mode
}

func (h *vmHOF) receive(rt *Runtime, v Value) (Value, error) {
	if h.current.Escaped {
		markNodeEscapedDeps(h.current)
	} else {
		rt.releaseNode(h.current)
	}
	h.current = nil
	if h.stage < len(h.chain) {
		h.mid = v
		h.stage++
		return nil, nil
	}
	h.stage = 0
	h.mid = nil
	if h.node.Builtin == builtinComposeApplyDef {
		return v, nil
	}
	name := h.node.Builtin.Name
	i := h.i
	h.i++
	switch name {
	case "map", "zip_with":
		h.out.append(v)
	case "fold", "fold_right":
		h.acc = v
	case "count":
		if IsTruthy(v) {
			h.count++
		}
	case "filter", "partition":
		if IsTruthy(v) {
			h.out.append(h.xs.Get(i))
		} else if name == "partition" {
			h.other.append(h.xs.Get(i))
		}
	case "any":
		if IsTruthy(v) {
			return trueVal, nil
		}
	case "all":
		if !IsTruthy(v) {
			return falseVal, nil
		}
	case "find":
		if IsTruthy(v) {
			return h.xs.Get(i), nil
		}
	case "take_while":
		if !IsTruthy(v) {
			return h.xs.Slice(0, i), nil
		}
	case "drop_while":
		if !IsTruthy(v) {
			return h.xs.Slice(i, h.n), nil
		}
	case "flat_map":
		xs, ok := v.(*ListVal)
		if !ok {
			return nil, fmt.Errorf("flat_map: callback must return List, got %s", v.TypeName())
		}
		xs.ForEach(func(_ int, x Value) bool { h.keys = append(h.keys, x); return true })
	case "sort_by", "group_by":
		h.keys[i] = v
	}
	if h.i < h.n {
		return nil, nil
	}
	switch name {
	case "count":
		return boxInt(int64(h.count)), nil
	case "fold", "fold_right":
		return h.acc, nil
	case "partition":
		return &TupleVal{Elems: []Value{h.out.finish(), h.other.finish()}}, nil
	case "any":
		return falseVal, nil
	case "all":
		return trueVal, nil
	case "find":
		return nilVal, nil
	case "drop_while":
		return emptyListVal, nil
	case "take_while":
		return h.xs, nil
	case "flat_map":
		return newOwnedList(h.keys), nil
	case "sort_by":
		idx := make([]int, h.n)
		for i := range idx {
			idx[i] = i
		}
		var err error
		sort.SliceStable(idx, func(i, j int) bool {
			if err != nil {
				return false
			}
			var n int
			n, err = compareNums(h.keys[idx[i]], h.keys[idx[j]])
			return n < 0
		})
		if err != nil {
			return nil, fmt.Errorf("sort_by: %w", err)
		}
		for _, k := range idx {
			h.out.append(h.xs.Get(k))
		}
	case "group_by":
		var order []string
		groups := make(map[string][]Value)
		for k, v := range h.keys {
			key := v.Display()
			if _, found := groups[key]; !found {
				order = append(order, key)
			}
			groups[key] = append(groups[key], h.xs.Get(k))
		}
		for _, key := range order {
			h.out.append(&TupleVal{Elems: []Value{StrVal{V: key}, newOwnedList(groups[key])}})
		}
	}
	return h.out.finish(), nil
}
