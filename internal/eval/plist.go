package eval

import (
	"fmt"
	"strings"
	"sync/atomic"
)

const (
	pvecBits  = 4
	pvecWidth = 1 << pvecBits // 16
	pvecMask  = pvecWidth - 1 // 15
)

type pvecNode interface {
	isPvecNode()
}

type pvecBranch struct {
	children [pvecWidth]pvecNode
}

func (*pvecBranch) isPvecNode() {}

type pvecLeaf [pvecWidth]Value

func (*pvecLeaf) isPvecNode() {}

// ListVal is an immutable deque of two 16-way persistent vectors. Its
// optional front is a plain vector in reverse order (never another deque).
// cnt counts the forward part only. Most lists need just the forward part.
type ListVal struct {
	cnt   int
	root  pvecNode
	tail  []Value
	front *ListVal
	shift uint8
	// Exactly one successor may write past len(tail), never into a visible
	// cell. Other branches of a snapshot copy the tail. Truncating capacity
	// is mandatory when sharing a tail without transferring its write right.
	appended atomic.Bool
}

var emptyListVal = &ListVal{}

// EmptyListVal returns the canonical empty persistent List.
func EmptyListVal() *ListVal {
	return emptyListVal
}

// NewListVal builds a persistent ListVal from elems (does not retain caller's slice).
func NewListVal(elems []Value) *ListVal {
	b := newListBuilder(len(elems))
	b.appendSlice(elems)
	return b.finish()
}

// NewFilledListVal builds a persistent ListVal of length n where every element is v,
// using O(log_16 n) canonical structural sharing. Safe because Set/Push/Pop always path-copy.
func NewFilledListVal(n int, v Value) *ListVal {
	if n <= 0 {
		return emptyListVal
	}
	if v == nil {
		v = NilVal{}
	}
	tailLen := ((n - 1) & pvecMask) + 1
	tail := make([]Value, tailLen)
	for i := range tail {
		tail[i] = v
	}
	treeCnt := n - tailLen
	if treeCnt == 0 {
		return &ListVal{cnt: n, tail: tail}
	}

	var shift uint8
	lvlCount := 1
	for (treeCnt >> pvecBits) > 1<<shift {
		shift += pvecBits
		lvlCount++
	}

	canon := make([]pvecNode, lvlCount)
	leaf := &pvecLeaf{}
	for i := 0; i < pvecWidth; i++ {
		leaf[i] = v
	}
	canon[0] = leaf
	for k := 1; k < lvlCount; k++ {
		br := &pvecBranch{}
		prev := canon[k-1]
		for j := 0; j < pvecWidth; j++ {
			br.children[j] = prev
		}
		canon[k] = br
	}

	var buildPartial func(lvlIdx, spanLeaves, remLeaves int) pvecNode
	buildPartial = func(lvlIdx, spanLeaves, remLeaves int) pvecNode {
		if remLeaves == spanLeaves {
			return canon[lvlIdx]
		}
		br := &pvecBranch{}
		childSpan := spanLeaves >> pvecBits
		full := remLeaves / childSpan
		for i := 0; i < full; i++ {
			br.children[i] = canon[lvlIdx-1]
		}
		if rem := remLeaves % childSpan; rem > 0 {
			br.children[full] = buildPartial(lvlIdx-1, childSpan, rem)
		}
		return br
	}

	totalLeaves := treeCnt >> pvecBits
	spanLeaves := 1 << shift
	root := buildPartial(lvlCount-1, spanLeaves, totalLeaves)
	return &ListVal{
		cnt:   n,
		shift: shift,
		root:  root,
		tail:  tail,
	}
}

func (*ListVal) TypeName() string { return "List" }

func (l *ListVal) Len() int {
	if l == nil {
		return 0
	}
	if l.front != nil {
		return l.front.cnt + l.cnt
	}
	return l.cnt
}

func (l *ListVal) tailOffset() int {
	if l == nil || l.cnt < pvecWidth {
		return 0
	}
	return (l.cnt - 1) &^ pvecMask
}

func (l *ListVal) leafFor(i int) *pvecLeaf {
	if i >= l.tailOffset() {
		return nil // caller reads l.tail
	}
	node := l.root
	for level := l.shift; level > 0; level -= pvecBits {
		node = node.(*pvecBranch).children[(i>>level)&pvecMask]
	}
	return node.(*pvecLeaf)
}

// Get returns the element at 0-based index i (must satisfy 0 <= i < l.Len()).
func (l *ListVal) Get(i int) Value {
	if f := l.front; f != nil {
		if i < f.cnt {
			l, i = f, f.cnt-1-i
		} else {
			i -= f.cnt
		}
	}
	toff := l.tailOffset()
	if i >= toff {
		return l.tail[i-toff]
	}
	node := l.root
	for level := l.shift; level > 0; level -= pvecBits {
		node = node.(*pvecBranch).children[(i>>level)&pvecMask]
	}
	return node.(*pvecLeaf)[i&pvecMask]
}

// Set returns a new ListVal with index i replaced by v (0 <= i < l.Len()).
func (l *ListVal) Set(i int, v Value) *ListVal {
	if f := l.front; f != nil {
		if i < f.cnt {
			return l.withFront(f.Set(f.cnt-1-i, v))
		}
		i -= f.cnt
	}
	toff := l.tailOffset()
	if i >= toff {
		newTail := make([]Value, len(l.tail))
		copy(newTail, l.tail)
		newTail[i-toff] = v
		return &ListVal{
			cnt:   l.cnt,
			front: l.front,
			shift: l.shift,
			root:  l.root,
			tail:  newTail,
		}
	}
	return &ListVal{
		cnt:   l.cnt,
		shift: l.shift,
		root:  pvecSet(l.shift, l.root, i, v),
		tail:  l.tail[:len(l.tail):len(l.tail)],
		front: l.front,
	}
}

func pvecSet(level uint8, node pvecNode, i int, v Value) pvecNode {
	if level == 0 {
		leafCopy := *node.(*pvecLeaf)
		leafCopy[i&pvecMask] = v
		return &leafCopy
	}
	brCopy := *node.(*pvecBranch)
	subIdx := (i >> level) & pvecMask
	brCopy.children[subIdx] = pvecSet(level-pvecBits, brCopy.children[subIdx], i, v)
	return &brCopy
}

// A front edit shares the forward tree. A clipped slice cannot obtain an
// independent right to append to the same spare capacity.
func (l *ListVal) withFront(front *ListVal) *ListVal {
	if front.Len() == 0 {
		front = nil
	}
	return &ListVal{cnt: l.cnt, root: l.root, shift: l.shift, tail: l.tail[:len(l.tail):len(l.tail)], front: front}
}

func (l *ListVal) Prepend(v Value) *ListVal {
	if l.Len() == 0 {
		return emptyListVal.Push(v)
	}
	return l.withFront(l.front.Push(v))
}

// Scalars can be stored past an older snapshot's length without transitively
// pinning a newer graph through the old snapshot. Never append a reference
// to an arbitrary object, string backing store or lexical parent this way.
func scalarCell(v Value) bool {
	switch v.(type) {
	case IntVal, FloatVal, BoolVal, NilVal:
		return true
	}
	return false
}

func (l *ListVal) extendTail(v Value) []Value {
	n := len(l.tail)
	size := n + 1
	if scalarCell(v) {
		if n < cap(l.tail) && l.appended.CompareAndSwap(false, true) {
			return append(l.tail, v)
		}
		size = pvecWidth
	}
	tail := make([]Value, n+1, size)
	copy(tail, l.tail)
	tail[n] = v
	return tail
}

// Push appends v to the end and returns a new immutable ListVal.
func (l *ListVal) Push(v Value) *ListVal {
	if l == nil || l.Len() == 0 {
		return &ListVal{cnt: 1, tail: []Value{v}}
	}
	if len(l.tail) < pvecWidth {
		return &ListVal{cnt: l.cnt + 1, front: l.front, shift: l.shift, root: l.root, tail: l.extendTail(v)}
	}

	newRoot, newShift := l.promoteTail(false)
	return &ListVal{
		cnt:   l.cnt + 1,
		shift: newShift,
		root:  newRoot,
		front: l.front,
		tail:  emptyListVal.extendTail(v),
	}
}

// promoteTail moves a full immutable leaf into the trie. The first
// promotion of a private batch still path-copies every existing branch.
// After that the entire right spine belongs to this batch, and subsequent
// ascending inserts can only follow that spine or allocate fresh children.
func (l *ListVal) promoteTail(privateSpine bool) (pvecNode, uint8) {
	tailLeaf := (*pvecLeaf)(l.tail)

	var newRoot pvecNode
	newShift := l.shift
	if l.root == nil {
		newRoot = tailLeaf
		newShift = 0
	} else if (l.cnt >> pvecBits) > (1 << l.shift) {
		br := &pvecBranch{}
		br.children[0] = l.root
		br.children[1] = pvecNewPath(l.shift, tailLeaf)
		newRoot = br
		newShift = l.shift + pvecBits
	} else {
		newRoot = pvecPushTail(l.shift, l.root, tailLeaf, l.cnt-1, privateSpine)
	}

	return newRoot, newShift
}

func pvecNewPath(level uint8, node pvecNode) pvecNode {
	if level == 0 {
		return node
	}
	br := &pvecBranch{}
	br.children[0] = pvecNewPath(level-pvecBits, node)
	return br
}

func pvecPushTail(level uint8, parent pvecNode, tailNode *pvecLeaf, lastIdx int, privateSpine bool) pvecNode {
	subIdx := (lastIdx >> level) & pvecMask
	if level == 0 {
		return tailNode
	}
	var br *pvecBranch
	if parent != nil && privateSpine {
		br = parent.(*pvecBranch)
	} else {
		br = &pvecBranch{}
		if parent != nil {
			*br = *parent.(*pvecBranch)
		}
	}
	if level == pvecBits {
		br.children[subIdx] = tailNode
	} else {
		br.children[subIdx] = pvecPushTail(level-pvecBits, br.children[subIdx], tailNode, lastIdx, privateSpine)
	}
	return br
}

// Pop removes the last element without copying the prefix.
func (l *ListVal) Pop() *ListVal {
	if l.Len() <= 1 {
		return emptyListVal
	}
	if l.cnt == 0 {
		return l.splitSlice(0, l.Len()-1)
	}
	if l.cnt == 1 {
		return &ListVal{front: l.front}
	}
	if n := len(l.tail) - 1; n > 0 {
		tail := l.tail[:n:n]
		if !scalarCell(l.tail[n]) {
			// A dropped value may be the last reference to a large graph.
			tail = append([]Value(nil), tail...)
		}
		return &ListVal{cnt: l.cnt - 1, front: l.front, shift: l.shift, root: l.root, tail: tail}
	}
	if l.cnt == pvecWidth+1 {
		return &ListVal{cnt: pvecWidth, front: l.front, tail: l.root.(*pvecLeaf)[:]}
	}
	newTail := l.leafFor(l.cnt - 2)[:]
	newRoot := pvecPopTail(l.shift, l.root, l.cnt-2)
	newShift := l.shift
	if br, ok := newRoot.(*pvecBranch); ok && newShift > 0 && br.children[1] == nil {
		newRoot = br.children[0]
		newShift -= pvecBits
	}

	return &ListVal{
		cnt:   l.cnt - 1,
		front: l.front,
		shift: newShift,
		root:  newRoot,
		tail:  newTail,
	}
}

func pvecPopTail(level uint8, node pvecNode, lastTreeIdx int) pvecNode {
	subIdx := (lastTreeIdx >> level) & pvecMask
	if level > pvecBits {
		newChild := pvecPopTail(level-pvecBits, node.(*pvecBranch).children[subIdx], lastTreeIdx)
		if newChild == nil && subIdx == 0 {
			return nil
		}
		brCopy := *node.(*pvecBranch)
		brCopy.children[subIdx] = newChild
		return &brCopy
	}
	if subIdx == 0 {
		return nil
	}
	brCopy := *node.(*pvecBranch)
	brCopy.children[subIdx] = nil
	return &brCopy
}

// ForEach visits elements in order, one leaf at a time. Reverse only the
// front vector. Never inspect slots beyond an older snapshot's visible tail.
func (l *ListVal) ForEach(fn func(idx int, v Value) bool) {
	if l == nil {
		return
	}
	idx := 0
	if f := l.front; f != nil {
		for i := len(f.tail) - 1; i >= 0; i-- {
			if !fn(idx, f.tail[i]) {
				return
			}
			idx++
		}
		for pos := f.tailOffset() - pvecWidth; pos >= 0; pos -= pvecWidth {
			leaf := f.leafFor(pos)
			for i := pvecWidth - 1; i >= 0; i-- {
				if !fn(idx, leaf[i]) {
					return
				}
				idx++
			}
		}
	}
	end := l.tailOffset()
	for pos := 0; pos < end; pos += pvecWidth {
		leaf := l.leafFor(pos)
		for _, v := range leaf[:] {
			if !fn(idx, v) {
				return
			}
			idx++
		}
	}
	for _, v := range l.tail {
		if !fn(idx, v) {
			return
		}
		idx++
	}
}

// splitSlice rebalances a deque after one side is exhausted. Subsequent
// head/tail removals use path copying until another side runs out.
func (l *ListVal) splitSlice(start, end int) *ListVal {
	mid := start + (end-start)/2
	back := newListBuilder(end - mid)
	for i := mid; i < end; i++ {
		back.append(l.Get(i))
	}
	out := back.finish()
	if mid > start {
		front := newListBuilder(mid - start)
		for i := mid - 1; i >= start; i-- {
			front.append(l.Get(i))
		}
		out.front = front.finish()
	}
	return out
}

// Slice returns a sub-list [s, e) assuming 0 <= s <= e <= l.Len().
func (l *ListVal) Slice(s, e int) *ListVal {
	n := l.Len()
	if s >= e || n == 0 {
		return emptyListVal
	}
	if s == 0 && e == n {
		return l
	}
	if s == 0 && e == n-1 {
		return l.Pop()
	}
	if s == 1 && e == n {
		if l.front != nil {
			return l.withFront(l.front.Pop())
		}
		return l.splitSlice(s, e)
	}
	b := newListBuilder(e - s)
	for i := s; i < e; i++ {
		b.append(l.Get(i))
	}
	return b.finish()
}

// ToSlice materializes elements into a fresh Go slice.
func (l *ListVal) ToSlice() []Value {
	n := l.Len()
	if n == 0 {
		return nil
	}
	out := make([]Value, n)
	l.ForEach(func(i int, v Value) bool {
		out[i] = v
		return true
	})
	return out
}

func (l *ListVal) Display() string {
	n := l.Len()
	if n == 0 {
		return "[]"
	}
	parts := make([]string, n)
	l.ForEach(func(i int, e Value) bool {
		parts[i] = formatElem(e)
		return true
	})
	return "[" + strings.Join(parts, ", ") + "]"
}

func (l *ListVal) CanonicalKey() (string, bool) {
	n := l.Len()
	var sb strings.Builder
	fmt.Fprintf(&sb, "L:%d:[", n)
	okAll := true
	l.ForEach(func(i int, e Value) bool {
		if i > 0 {
			sb.WriteByte(',')
		}
		k, ok := e.CanonicalKey()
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
}

func (l *ListVal) Equal(o Value) bool {
	ov, ok := o.(*ListVal)
	if !ok {
		return false
	}
	if l == nil || ov == nil {
		return l == ov || (l.Len() == 0 && ov.Len() == 0)
	}
	if l == ov {
		return true
	}
	if l.Len() != ov.Len() {
		return false
	}
	for i := 0; i < l.Len(); i++ {
		a := l.Get(i)
		b := ov.Get(i)
		if a == nil || b == nil {
			if a != b {
				return false
			}
			continue
		}
		if !a.Equal(b) {
			return false
		}
	}
	return true
}

func compareList(a, b *ListVal) (int, error) {
	na := a.Len()
	nb := b.Len()
	n := na
	if nb < n {
		n = nb
	}
	for i := 0; i < n; i++ {
		c, err := Compare(a.Get(i), b.Get(i))
		if err != nil {
			return 0, err
		}
		if c != 0 {
			return c, nil
		}
	}
	if na < nb {
		return -1, nil
	}
	if na > nb {
		return 1, nil
	}
	return 0, nil
}
