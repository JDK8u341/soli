package eval

import (
	"cmp"
	"slices"
)

// A packed list is still a List. Its core stores ints without interfaces,
// in separately allocated 32 KiB pages so a small surviving branch cannot
// keep the entire list alive. One page covers three radix-16 levels.
const (
	intPageShift = 3 * pvecBits
	intPageSize  = 1 << intPageShift
	intPageMask  = intPageSize - 1
)

type intListBuilder struct {
	full [][]int64
	page []int64
	hint int
}

func newIntListBuilder(sizeHint int) intListBuilder {
	return intListBuilder{hint: max(sizeHint, 0)}
}

// The hint can be untrusted or an overestimate (e.g. prior to a filter).
// Allocate data only after seeing a value. Grow underestimated partial
// pages until full. This keeps all non-final pages a power of two.
func (b *intListBuilder) grow(n int) {
	if len(b.page) == intPageSize {
		b.full = append(b.full, b.page)
		b.page = nil
	}
	remaining := b.hint - len(b.full)*intPageSize
	if remaining <= len(b.page) {
		// An underestimate can happen in any page, including the last.
		remaining = max(2*len(b.page), pvecWidth)
		if len(b.full) > 0 {
			remaining = intPageSize
		}
	}
	size := min(intPageSize, max(len(b.page)+min(n, intPageSize), remaining))
	page := make([]int64, len(b.page), size)
	copy(page, b.page)
	b.page = page
}

// reserve hands an integer producer contiguous, uninitialized storage. The
// caller fills every returned element and must not retain it across calls.
func (b *intListBuilder) reserve(n int) []int64 {
	if n <= 0 {
		return nil
	}
	if len(b.page) == cap(b.page) {
		b.grow(n)
	}
	start := len(b.page)
	end := start + min(cap(b.page)-start, n)
	b.page = b.page[:end]
	return b.page[start:end:end]
}

func (b *intListBuilder) append(x int64) {
	if len(b.page) == cap(b.page) {
		b.grow(1)
	}
	b.page = append(b.page, x)
}

// pvecInts stands for an unedited piece of a persistent vector. Its
// contents span at most one page and may end on a partial subtree.
type pvecInts []int64

func (*pvecInts) isPvecNode() {}

// intPages supports constant-time indexed reads until the first edit.
// tree indexes the same pages as vector subtrees. Edits can switch to
// the persistent vector by boxing at most one tail, then path-copying.
type intPages struct {
	pages [][]int64
	tree  pvecNode
	shift uint8
}

func (*intPages) isPvecNode()       {}
func (p *intPages) get(i int) int64 { return p.pages[i>>intPageShift][i&intPageMask] }

// Only aligned, fully occupied pages can be shared. At most the last
// page of the result is partial; unlike a subslice of a monolithic array,
// it cannot retain unrelated pages.
func (b *intListBuilder) appendPages(p *intPages, start, end int) {
	for start < end {
		page := p.pages[start>>intPageShift]
		offset := start & intPageMask
		data := page[offset : offset+min(end-start, len(page)-offset)]
		if len(data) == intPageSize && len(b.page)%intPageSize == 0 {
			if len(b.page) != 0 {
				b.full = append(b.full, b.page)
			}
			b.page = data[:intPageSize:intPageSize]
			start += intPageSize
		} else {
			start += copy(b.reserve(len(data)), data)
		}
	}
}

func (p *intPages) compare(q *intPages) int {
	for i := range min(len(p.pages), len(q.pages)) {
		if c := slices.Compare(p.pages[i], q.pages[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(p.pages), len(q.pages))
}

func (b *intListBuilder) finish() *ListVal {
	if len(b.page) == 0 {
		*b = intListBuilder{}
		return emptyListVal
	}
	n := len(b.full)*intPageSize + len(b.page)
	// A sparse filter might have retained just one element of a large
	// estimate. Avoid keeping an entire data page for that short output.
	if len(b.page)*4 < cap(b.page) && cap(b.page) > pvecWidth {
		b.page = append([]int64(nil), b.page...)
	}
	p := &intPages{pages: append(b.full, b.page[:len(b.page):len(b.page)])}
	*b = intListBuilder{}

	// Leave the last (potentially full) vector tail out of the trie.
	prefix := (n - 1) &^ pvecMask
	if prefix > 0 {
		count := 1 + (prefix-1)/intPageSize
		nodes := make([]pvecNode, count)
		for i := range nodes {
			size := min(prefix-i*intPageSize, intPageSize)
			v := pvecInts(p.pages[i][:size:size])
			nodes[i] = &v
		}
		p.shift = intPageShift - pvecBits
		if count == 1 {
			for p.shift > 0 && prefix <= 1<<p.shift {
				p.shift -= pvecBits
			}
		}
		p.tree, p.shift = packListNodes(nodes, p.shift)
	}
	return &ListVal{root: p, cnt: n}
}

func (l *ListVal) packedInts() bool {
	if l == nil || l.front != nil {
		return false
	}
	_, ok := l.root.(*intPages)
	return ok
}

// forEachInt either visits the entire packed input, or visits nothing and
// reports false so the caller can keep the general list path.
func (l *ListVal) forEachInt(fn func(int64)) bool {
	if !l.packedInts() {
		return false
	}
	for _, page := range l.root.(*intPages).pages {
		for _, v := range page {
			fn(v)
		}
	}
	return true
}

func (p *intPages) vector(l *ListVal) *ListVal {
	offset := l.tailOffset()
	tail := make([]Value, l.cnt-offset)
	for i := range tail {
		tail[i] = boxInt(p.get(offset + i))
	}
	return &ListVal{cnt: l.cnt, root: p.tree, shift: p.shift, tail: tail, front: l.front}
}

// Expand just one touched branch. Unmodified siblings remain unboxed and
// share their immutable backing page with the original list.
func copyBranch(node pvecNode, level uint8, index int) *pvecBranch {
	if data, ok := node.(*pvecInts); ok {
		br := &pvecBranch{}
		stride := 1 << level
		for i := 0; i < len(*data); i += stride {
			end := min(i+stride, len(*data))
			sub := (*data)[i:end:end]
			br.put(i>>level, &sub)
		}
		return br
	}
	br := *node.(*pvecBranch)
	if g := br.groups[index>>groupBits]; g != nil {
		fork := *g
		br.groups[index>>groupBits] = &fork
	}
	return &br
}

func copyLeaf(node pvecNode) *pvecLeaf {
	if data, ok := node.(*pvecInts); ok {
		leaf := &pvecLeaf{}
		for i, x := range *data {
			leaf[i] = boxInt(x)
		}
		return leaf
	}
	leaf := *node.(*pvecLeaf)
	return &leaf
}
