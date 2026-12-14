package eval

import (
	"fmt"
	"strings"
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

type pvecLeaf struct {
	elems [pvecWidth]Value
}

func (*pvecLeaf) isPvecNode() {}

// ListVal represents an immutable persistent 16-way vector trie (`[a, b, c]`).
// All updates (`Push`, `Pop`, `Set`) use structural sharing with O(log_16 n) path copying
// and never mutate existing nodes in-place.
type ListVal struct {
	cnt   int
	shift uint
	root  pvecNode
	tail  []Value
}

var emptyListVal = &ListVal{}

// EmptyListVal returns the canonical empty persistent List.
func EmptyListVal() *ListVal {
	return emptyListVal
}

// NewListVal builds a persistent ListVal from elems (does not retain caller's slice).
func NewListVal(elems []Value) *ListVal {
	n := len(elems)
	if n == 0 {
		return emptyListVal
	}
	if n <= pvecWidth {
		t := make([]Value, n)
		copy(t, elems)
		return &ListVal{cnt: n, tail: t}
	}
	// Bulk bottom-up construction in chunks of 16 so large literals/builtins are fast.
	tailLen := ((n - 1) & pvecMask) + 1
	treeCnt := n - tailLen
	t := make([]Value, tailLen)
	copy(t, elems[treeCnt:])

	numLeaves := treeCnt >> pvecBits
	nodes := make([]pvecNode, numLeaves)
	for i := 0; i < numLeaves; i++ {
		leaf := &pvecLeaf{}
		off := i << pvecBits
		copy(leaf.elems[:], elems[off:off+pvecWidth])
		nodes[i] = leaf
	}

	var shift uint
	for len(nodes) > 1 {
		nextLen := (len(nodes) + pvecMask) >> pvecBits
		next := make([]pvecNode, nextLen)
		for i := 0; i < nextLen; i++ {
			br := &pvecBranch{}
			start := i << pvecBits
			end := start + pvecWidth
			if end > len(nodes) {
				end = len(nodes)
			}
			for j := start; j < end; j++ {
				br.children[j-start] = nodes[j]
			}
			next[i] = br
		}
		nodes = next
		shift += pvecBits
	}

	return &ListVal{
		cnt:   n,
		shift: shift,
		root:  nodes[0],
		tail:  t,
	}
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

	var shift uint
	lvlCount := 1
	for (pvecWidth << shift) < treeCnt {
		shift += pvecBits
		lvlCount++
	}

	canon := make([]pvecNode, lvlCount)
	leaf := &pvecLeaf{}
	for i := 0; i < pvecWidth; i++ {
		leaf.elems[i] = v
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
	return l.cnt
}

func (l *ListVal) tailOffset() int {
	if l == nil || l.cnt < pvecWidth {
		return 0
	}
	return (l.cnt - 1) &^ pvecMask
}

func (l *ListVal) leafFor(i int) *[pvecWidth]Value {
	if i >= l.tailOffset() {
		return nil // caller reads l.tail
	}
	node := l.root
	for level := l.shift; level > 0; level -= pvecBits {
		node = node.(*pvecBranch).children[(i>>level)&pvecMask]
	}
	return &node.(*pvecLeaf).elems
}

// Get returns the element at 0-based index i (must satisfy 0 <= i < l.Len()).
func (l *ListVal) Get(i int) Value {
	toff := l.tailOffset()
	if i >= toff {
		return l.tail[i-toff]
	}
	node := l.root
	for level := l.shift; level > 0; level -= pvecBits {
		node = node.(*pvecBranch).children[(i>>level)&pvecMask]
	}
	return node.(*pvecLeaf).elems[i&pvecMask]
}

// Set returns a new ListVal with index i replaced by v (0 <= i < l.Len()).
func (l *ListVal) Set(i int, v Value) *ListVal {
	toff := l.tailOffset()
	if i >= toff {
		newTail := make([]Value, len(l.tail))
		copy(newTail, l.tail)
		newTail[i-toff] = v
		return &ListVal{
			cnt:   l.cnt,
			shift: l.shift,
			root:  l.root,
			tail:  newTail,
		}
	}
	return &ListVal{
		cnt:   l.cnt,
		shift: l.shift,
		root:  pvecSet(l.shift, l.root, i, v),
		tail:  l.tail,
	}
}

func pvecSet(level uint, node pvecNode, i int, v Value) pvecNode {
	if level == 0 {
		leafCopy := *node.(*pvecLeaf)
		leafCopy.elems[i&pvecMask] = v
		return &leafCopy
	}
	brCopy := *node.(*pvecBranch)
	subIdx := (i >> level) & pvecMask
	brCopy.children[subIdx] = pvecSet(level-pvecBits, brCopy.children[subIdx], i, v)
	return &brCopy
}

// Push appends v to the end and returns a new immutable ListVal.
func (l *ListVal) Push(v Value) *ListVal {
	if l == nil || l.cnt == 0 {
		return &ListVal{cnt: 1, tail: []Value{v}}
	}
	if len(l.tail) < pvecWidth {
		newTail := make([]Value, len(l.tail)+1)
		copy(newTail, l.tail)
		newTail[len(l.tail)] = v
		return &ListVal{
			cnt:   l.cnt + 1,
			shift: l.shift,
			root:  l.root,
			tail:  newTail,
		}
	}

	tailLeaf := &pvecLeaf{}
	copy(tailLeaf.elems[:], l.tail)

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
		newRoot = pvecPushTail(l.shift, l.root, tailLeaf, l.cnt-1)
	}

	return &ListVal{
		cnt:   l.cnt + 1,
		shift: newShift,
		root:  newRoot,
		tail:  []Value{v},
	}
}

func pvecNewPath(level uint, node pvecNode) pvecNode {
	if level == 0 {
		return node
	}
	br := &pvecBranch{}
	br.children[0] = pvecNewPath(level-pvecBits, node)
	return br
}

func pvecPushTail(level uint, parent pvecNode, tailNode *pvecLeaf, lastIdx int) pvecNode {
	subIdx := (lastIdx >> level) & pvecMask
	if level == 0 {
		return tailNode
	}
	var brCopy pvecBranch
	if parent != nil {
		brCopy = *parent.(*pvecBranch)
	}
	if level == pvecBits {
		brCopy.children[subIdx] = tailNode
		return &brCopy
	}
	brCopy.children[subIdx] = pvecPushTail(level-pvecBits, brCopy.children[subIdx], tailNode, lastIdx)
	return &brCopy
}

// Pop removes the last element and returns a new immutable ListVal (must have Len() > 0).
func (l *ListVal) Pop() *ListVal {
	if l == nil || l.cnt <= 1 {
		return emptyListVal
	}
	if len(l.tail) > 1 {
		newTail := make([]Value, len(l.tail)-1)
		copy(newTail, l.tail[:len(l.tail)-1])
		return &ListVal{
			cnt:   l.cnt - 1,
			shift: l.shift,
			root:  l.root,
			tail:  newTail,
		}
	}

	if l.cnt == pvecWidth+1 {
		leaf := l.root.(*pvecLeaf)
		newTail := make([]Value, pvecWidth)
		copy(newTail, leaf.elems[:])
		return &ListVal{
			cnt:  pvecWidth,
			tail: newTail,
		}
	}

	prevLeafElems := l.leafFor(l.cnt - 2)
	newTail := make([]Value, pvecWidth)
	copy(newTail, prevLeafElems[:])

	newRoot := pvecPopTail(l.shift, l.root, l.cnt-2)
	newShift := l.shift
	if br, ok := newRoot.(*pvecBranch); ok && newShift > 0 && br.children[1] == nil {
		newRoot = br.children[0]
		newShift -= pvecBits
	}

	return &ListVal{
		cnt:   l.cnt - 1,
		shift: newShift,
		root:  newRoot,
		tail:  newTail,
	}
}

func pvecPopTail(level uint, node pvecNode, lastTreeIdx int) pvecNode {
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

// ForEach visits each element in order without allocating a slice; stops early if fn returns false.
func (l *ListVal) ForEach(fn func(idx int, v Value) bool) {
	if l == nil || l.cnt == 0 {
		return
	}
	toff := l.tailOffset()
	idx := 0
	if l.root != nil && toff > 0 {
		var walk func(node pvecNode, level uint) bool
		walk = func(node pvecNode, level uint) bool {
			if node == nil {
				return true
			}
			if level == 0 {
				leaf := node.(*pvecLeaf)
				for i := 0; i < pvecWidth && idx < toff; i++ {
					if !fn(idx, leaf.elems[i]) {
						return false
					}
					idx++
				}
				return true
			}
			br := node.(*pvecBranch)
			for i := 0; i < pvecWidth && idx < toff; i++ {
				if br.children[i] == nil {
					break
				}
				if !walk(br.children[i], level-pvecBits) {
					return false
				}
			}
			return true
		}
		if !walk(l.root, l.shift) {
			return
		}
	}
	for i, el := range l.tail {
		if !fn(toff+i, el) {
			return
		}
	}
}

// Slice returns a sub-list [s, e) assuming 0 <= s <= e <= l.Len().
func (l *ListVal) Slice(s, e int) *ListVal {
	if s >= e || l == nil || l.cnt == 0 {
		return emptyListVal
	}
	out := make([]Value, e-s)
	for i := s; i < e; i++ {
		out[i-s] = l.Get(i)
	}
	return NewListVal(out)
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
	if l.cnt != ov.cnt {
		return false
	}
	for i := 0; i < l.cnt; i++ {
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
