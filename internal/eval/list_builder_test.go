package eval

import (
	"fmt"
	"math/rand"
	"slices"
	"sync"
	"testing"
)

func assertListContents(t *testing.T, l *ListVal, want []Value) {
	t.Helper()
	if l.Len() != len(want) {
		t.Fatalf("length %d, expected %d", l.Len(), len(want))
	}
	if l.front != nil && (l.front.front != nil || l.front.cnt == 0) {
		t.Fatal("non-canonical reverse vector")
	}
	for i, v := range want {
		if got := l.Get(i); got != v {
			t.Fatalf("index %d: got %v, expected %v", i, got, v)
		}
	}
	if !slices.Equal(l.ToSlice(), want) {
		t.Fatal("iteration order or count mismatch")
	}
}

func TestPrivateListBuilder(t *testing.T) {
	for _, n := range []int{0, 1, 2, 15, 16, 17, 31, 32, 33, 255, 256, 257, 272, 273, 4096, 4097, 65537} {
		data := make([]Value, n)
		for i := range data {
			data[i] = IntVal{int64(i)}
		}
		v := NewListVal(data)
		for _, hint := range []int{0, 3, n / 3, n, n + 50000} {
			b := newListBuilder(hint)
			b.appendSlice(data[:n/2])
			for _, x := range data[n/2:] {
				b.append(x)
			}
			got := b.finish()
			if b.tail != nil || b.nodes != nil {
				t.Fatal("published storage still reachable from builder")
			}
			assertListContents(t, got, data)
			if !got.Equal(v) {
				t.Fatalf("length %d: builder mismatch", n)
			}
		}
		clear(data)
		if n > 0 && v.Get(n-1) == nil {
			t.Fatal("retained caller storage")
		}
	}
}

func TestListAppendOwnership(t *testing.T) {
	a := EmptyListVal().Push(boxInt(1)).Push(boxInt(2))
	b := a.Push(boxInt(3))
	if &b.tail[0] != &a.tail[0] {
		t.Fatal("linear scalar append failed to reuse tail")
	}
	c := a.Push(boxInt(4))
	if &b.tail[0] == &c.tail[0] {
		t.Fatal("both append branches took the same tail")
	}
	d := b.Push(&TupleVal{Elems: []Value{b}})
	if &d.tail[0] == &b.tail[0] {
		t.Fatal("older snapshot would retain future object graph")
	}
	if a.Len() != 2 || b.Get(2) != boxInt(3) || c.Get(2) != boxInt(4) {
		t.Fatal("append changed a snapshot")
	}

	// A copied prefix, tree edit or pop must not duplicate the right to
	// append to the same address. Exercise concurrently under go test -race.
	for i := 4; i <= 35; i++ {
		b = b.Push(boxInt(int64(i)))
	}
	old := b.ToSlice()
	versions := []*ListVal{b, b.Prepend(boxInt(0)), b.Set(2, boxInt(0)), b.Pop()}
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v := versions[i%len(versions)]
			x := boxInt(int64(1000 + i))
			p := v.Push(x).Push(x)
			if p.Get(v.Len()) != x || p.Get(v.Len()+1) != x {
				t.Errorf("fork %d mutated", i)
			}
		}()
	}
	wg.Wait()
	assertListContents(t, b, old)
}

func TestListDequeSnapshots(t *testing.T) {
	rng := rand.New(rand.NewSource(623))
	type snapshot struct {
		list   *ListVal
		values []Value
	}
	var saved []snapshot
	var items []Value
	l := EmptyListVal()
	for i := 0; i < 10000; i++ {
		x := boxInt(int64(i))
		n := len(items)
		switch rng.Intn(8) {
		case 0, 1:
			l = l.Prepend(x)
			items = slices.Insert(items, 0, x)
		case 2, 3, 4:
			l = l.Push(x)
			items = append(items, x)
		case 5:
			if n > 0 {
				j := rng.Intn(n)
				l = l.Set(j, x)
				items[j] = x
			}
		case 6:
			if n > 0 {
				l = l.Pop()
				items = items[:n-1]
			}
		case 7:
			if n > 0 {
				l = l.Slice(1, n)
				items = items[1:]
			}
		}
		if i%227 == 0 {
			assertListContents(t, l, items)
			saved = append(saved, snapshot{l, slices.Clone(items)})
		}
	}
	for _, s := range saved {
		assertListContents(t, s.list, s.values)
	}
	// Exhaust either side, rebalance, and continue removing values.
	for _, first := range []bool{true, false} {
		v := l
		for i := 0; i < len(items); i++ {
			pos := len(items) - i - 1
			got := v.Get(v.Len() - 1)
			if first {
				pos = i
				got = v.Get(0)
				v = v.Slice(1, v.Len())
			} else {
				v = v.Pop()
			}
			if got != items[pos] {
				t.Fatalf("after %d removals: position %d", i, pos)
			}
		}
		if v != emptyListVal {
			t.Fatal("expected canonical empty list")
		}
	}
}

func TestListConcatBothEnds(t *testing.T) {
	seed := NewFilledListVal(1000000, boxInt(7))
	one := NewListVal([]Value{boxInt(1)})
	joined, err := concatLists([]Value{one, one, seed, one}, true)
	if err != nil {
		t.Fatal(err)
	}
	both := joined.(*ListVal)
	if both.Len() != 1000003 || both.Get(1) != boxInt(1) || both.Get(2) != boxInt(7) || both.Get(1000002) != boxInt(1) {
		t.Fatal("concat order")
	}
	if both.leafFor(0) != seed.leafFor(0) {
		t.Fatal("concat copied entire tree")
	}
	calls := 0
	both.ForEach(func(i int, v Value) bool { calls++; return i < 1 })
	if calls != 2 {
		t.Fatal("failed to stop during prefix traversal")
	}
	out, err := concatLists([]Value{one, both, StrVal{"bad"}}, false)
	if err == nil || out != nil {
		t.Fatal("skewed join skipped validation")
	}
}

func TestSharedListSizeBound(t *testing.T) {
	// A filled list needs only one canonical subtree per level, so even
	// the largest addressable length should not overflow the height loop.
	n := int(^uint(0) >> 1)
	v := NewFilledListVal(n, boxInt(7))
	if v.Len() != n || v.Get(n-16) != boxInt(7) || v.Get(n-1) != boxInt(7) {
		t.Fatal("large shared vector is not indexed correctly")
	}
	if result, err := concatLists([]Value{v, EmptyListVal().Push(boxInt(1))}, false); err == nil || result != nil {
		t.Fatal("concat accepted oversized result")
	}
	module := builtinListPrimitives()
	for _, name := range []string{"push", "prepend"} {
		if result, err := module[name].FastCall(nil, []Value{v, boxInt(42)}); err == nil || result != nil {
			t.Fatalf("%s accepted oversized result", name)
		}
	}
}

func TestIArrayBranchedReroot(t *testing.T) {
	rng := rand.New(rand.NewSource(218))
	arrays := []*IArrayVal{NewIArrayVal([]int64{0})}
	plain := [][]int64{{0}}
	for i := 1; i <= 1000; i++ {
		j := rng.Intn(len(arrays))
		v := arrays[j]
		ref := slices.Clone(plain[j])
		val := int64(i)
		switch rng.Intn(4) {
		case 0, 1:
			v = v.Push(val)
			ref = append(ref, val)
		case 2:
			if len(ref) > 0 {
				k := rng.Intn(len(ref))
				v = v.Set(k, val)
				ref[k] = val
			}
		case 3:
			if len(ref) > 0 {
				v = v.Pop()
				ref = ref[:len(ref)-1]
			}
		}
		arrays = append(arrays, v)
		plain = append(plain, ref)
	}
	for _, k := range rng.Perm(len(arrays)) {
		if got := arrays[k].reroot(); !slices.Equal(got, plain[k]) || arrays[k].Len() != len(plain[k]) {
			t.Fatalf("snapshot %d: got %v, expected %v", k, got, plain[k])
		}
	}
	a := arrays[0]
	end := a
	for i := 1; i <= 10000; i++ {
		end = end.Set(0, int64(i))
	}
	if n := testing.AllocsPerRun(5, func() {
		if a.Get(0) != 0 || end.Get(0) != 10000 {
			t.Fatal("reroot mismatch")
		}
	}); n != 0 {
		t.Fatalf("reroot used %.0f allocations", n)
	}
}

func BenchmarkListConstruction(b *testing.B) {
	for _, n := range []int{1000, 4000} {
		b.Run(fmt.Sprintf("concat-head/%d", n), func(b *testing.B) {
			concat := builtinConcat()
			one := NewListVal([]Value{boxInt(1)})
			node := &NodeInstance{ArgList: []Value{one, nil}}
			b.ReportAllocs()
			for b.Loop() {
				node.ArgList[1] = emptyListVal
				for i := 0; i < n; i++ {
					joined, err := concat.OnTrigger(nil, node)
					if err != nil {
						b.Fatal(err)
					}
					node.ArgList[1] = joined
				}
				if node.ArgList[1].(*ListVal).Len() != n {
					b.Fatal("length")
				}
			}
		})
	}
	b.Run("push/100000", func(b *testing.B) {
		v := boxInt(42)
		b.ReportAllocs()
		for b.Loop() {
			l := EmptyListVal()
			for i := 0; i < 100000; i++ {
				l = l.Push(v)
			}
			if l.Len() != 100000 {
				b.Fatal("length")
			}
		}
	})
	b.Run("reroot/10000", func(b *testing.B) {
		root := NewIArrayVal([]int64{0})
		end := root
		for i := 1; i <= 10000; i++ {
			end = end.Set(0, int64(i))
		}
		b.ReportAllocs()
		for b.Loop() {
			if root.Get(0) != 0 || end.Get(0) != 10000 {
				b.Fatal("reroot")
			}
		}
	})
}
