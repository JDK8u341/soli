package eval

import (
	"fmt"

	"github.com/JDK8u341/soli/internal/token"
)

// listBuilder owns all of the leaves it writes. Like a slice being filled
// before publication, it stays private to one builtin or literal. It never
// writes into a ListVal. The size hint may be loose or zero.
type listBuilder struct {
	nodes []pvecNode
	tail  []Value
	hint  int
}

func newListBuilder(size int) listBuilder {
	// An estimate can be very loose. Bound reservation of leaf pointers and
	// grow the scratch space on demand. No Value storage is allocated yet.
	return listBuilder{hint: size}
}

func (b *listBuilder) nextLeaf() {
	if len(b.tail) == pvecWidth {
		// The last leaf is full and we're starting another one. No copies.
		if b.nodes == nil {
			b.nodes = make([]pvecNode, 0, min(4096, max(1, (b.hint-1)/pvecWidth)))
		}
		b.nodes = append(b.nodes, (*pvecLeaf)(b.tail))
		b.tail = nil
	}
	size := b.hint - len(b.nodes)*pvecWidth
	if size <= len(b.tail) || size > pvecWidth {
		size = pvecWidth
	}
	// Only an underestimate can leave a partial leaf to grow here.
	tail := make([]Value, len(b.tail), size)
	copy(tail, b.tail)
	b.tail = tail
}

func (b *listBuilder) append(v Value) {
	if len(b.tail) == cap(b.tail) {
		b.nextLeaf()
	}
	b.tail = append(b.tail, v)
}

func (b *listBuilder) appendSlice(v []Value) {
	for len(v) > 0 {
		if len(b.tail) == cap(b.tail) {
			b.nextLeaf()
		}
		n := min(len(v), cap(b.tail)-len(b.tail))
		b.tail = append(b.tail, v[:n]...)
		v = v[n:]
	}
}

// finish consumes the builder. Pack branches bottom-up, overwriting the
// scratch pointers only after their children have been assigned.
func (b *listBuilder) finish() *ListVal {
	nodes, tail := b.nodes, b.tail
	*b = listBuilder{}
	n := len(nodes)*pvecWidth + len(tail)
	if n == 0 {
		return emptyListVal
	}
	root, shift := packListNodes(nodes, 0)
	return &ListVal{cnt: n, tail: tail, root: root, shift: shift}
}

func packListNodes(nodes []pvecNode, shift uint8) (pvecNode, uint8) {
	for len(nodes) > 1 {
		width := 0
		for i := 0; i < len(nodes); i += pvecWidth {
			br := &pvecBranch{}
			for j, child := range nodes[i:min(i+pvecWidth, len(nodes))] {
				br.put(j, child)
			}
			nodes[width] = br
			width++
		}
		nodes = nodes[:width]
		shift += pvecBits
	}
	if len(nodes) != 0 {
		return nodes[0], shift
	}
	return nil, 0
}

// newOwnedList consumes an unaliased, filled slice. Only the caller that
// allocated the slice may use this entry point. Borrowed slices, including
// argument stacks, must go through NewListVal.
func newOwnedList(elems []Value) *ListVal {
	if len(elems) == 0 {
		return emptyListVal
	}
	if len(elems) <= pvecWidth && cap(elems) <= pvecWidth {
		return &ListVal{cnt: len(elems), tail: elems[:len(elems):len(elems)]}
	}
	return NewListVal(elems)
}

// concatLists implements both concat and list.concat. Keep their original
// diagnostics distinct. If a long argument dominates the join, share its
// tree and edit the two ends. Repeated concat([head], rest) then allocates
// only the new front path, instead of walking every suffix of the stream.
func concatLists(args []Value, module bool) (Value, error) {
	total, largest, at := 0, 0, -1
	packed := true
	for i, arg := range args {
		l, ok := arg.(*ListVal)
		if !ok {
			if module {
				return nil, newRuntimeErr(ErrType, token.Pos{}, "list.concat: expected List, got %s", arg.TypeName())
			}
			return nil, fmt.Errorf("concat: expected List, got %s", arg.TypeName())
		}
		n := l.Len()
		if n > 0 && !l.packedInts() {
			packed = false
		}
		if n > int(^uint(0)>>1)-total {
			return nil, newRuntimeErr(ErrInvalidArg, token.Pos{}, "concat: list length overflow")
		}
		total += n
		if n > largest {
			largest, at = n, i
		}
	}
	if at < 0 {
		return emptyListVal, nil
	}
	if total-largest <= max(1, largest/8) {
		out := args[at].(*ListVal)
		for i := at - 1; i >= 0; i-- {
			part := args[i].(*ListVal)
			for j := part.Len() - 1; j >= 0; j-- {
				out = out.Prepend(part.Get(j))
			}
		}
		for _, arg := range args[at+1:] {
			arg.(*ListVal).ForEach(func(_ int, v Value) bool {
				out = out.Push(v)
				return true
			})
		}
		return out, nil
	}
	if packed {
		b := newIntListBuilder(total)
		for _, arg := range args {
			part := arg.(*ListVal)
			if part.Len() > 0 {
				b.appendPages(part.root.(*intPages), 0, part.Len())
			}
		}
		return b.finish(), nil
	}
	b := newListBuilder(total)
	for _, arg := range args {
		arg.(*ListVal).ForEach(func(_ int, v Value) bool {
			b.append(v)
			return true
		})
	}
	return b.finish(), nil
}
