package eval

import (
	"math/rand"
	"slices"
	"sync"
	"testing"
)

func TestListRepeatedSet(t *testing.T) {
	base := NewFilledListVal(65536, nilVal)
	first := &TupleVal{Elems: []Value{boxInt(1)}}
	last := &TupleVal{Elems: []Value{boxInt(2)}}
	a := base.Set(35, first)
	b := a.Set(35, last)
	if a.Get(35) != first || b.Get(35) != last || base.Get(35) != nilVal {
		t.Fatal("a later overwrite changed a saved value")
	}
	if e, ok := b.root.(*pvecEdit); !ok || e.base != base.root {
		t.Fatal("repeated writes must share the original tree, without a chain")
	}
	c := b.Set(36, first)
	if c.Get(35) != last || c.Get(36) != first || b.Get(36) != nilVal {
		t.Fatal("writing a different cell must preserve the pending update")
	}
	d := c.Set(35, nilVal)
	if _, pending := d.root.(*pvecEdit); pending || d.Get(35) != nilVal || d.Get(36) != first {
		t.Fatal("overwriting a stored object must release it on this path")
	}
	if start := d.Slice(34, 38); !start.Equal(NewListVal([]Value{nilVal, nilVal, first, nilVal})) {
		t.Fatal("slice applied the wrong version")
	}
}

func TestListSetBatchedGrowth(t *testing.T) {
	// Starting from a partial tree, cross both a branch and a root boundary
	// during a private batch. A sibling borrowing the same tree sees none
	// of the appended data.
	rt := listLoopRuntime(t, `def f(i,xs) { i==0 ? xs : f(i-1,list.push(xs,i):): }
def both(xs) { (f(9000,xs):, f(3000,xs):, xs) }
entry both(list.set(list.filled(4051,0):, 31, 77):):`)
	got, err := rt.RunEntry("")
	if err != nil || rt.Stats.ListBuildSteps == 0 {
		t.Fatalf("batched growth not reached: %v", err)
	}
	for j, n := range []int{9000, 3000, 0} {
		xs := got.(*TupleVal).Elems[j].(*ListVal)
		if xs.Len() != 4051+n || xs.Get(31) != boxInt(77) {
			t.Fatal("original overwritten during growth")
		}
		for i := range n {
			if xs.Get(4051+i) != boxInt(int64(n-i)) {
				t.Fatalf("wrong appended value in branch %d at %d", j, i)
			}
		}
	}
}

func TestListSetSnapshots(t *testing.T) {
	for _, initial := range []*ListVal{
		NewFilledListVal(4097, nilVal),
		packedSequence(4097, 4097),
	} {
		origin := initial.ToSlice()
		// An edited leaf must survive promotion to or from a tail.
		last := initial.Set(4095, StrVal{"last"})
		expected := slices.Clone(origin)
		expected[4095] = StrVal{"last"}
		assertListContents(t, last.Pop(), expected[:4096])
		xs := last
		for range pvecWidth {
			xs = xs.Push(nilVal)
			expected = append(expected, nilVal)
		}
		assertListContents(t, xs, expected)

		// Force a large front vector so edits also occur in reverse order.
		base := xs.Slice(1, xs.Len()).Set(12, boxInt(-1)).Set(3000, boxInt(-2))
		want := slices.Clone(expected[1:])
		want[12], want[3000] = boxInt(-1), boxInt(-2)
		assertListContents(t, base, want)
		var wg sync.WaitGroup
		for seed := range 6 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rng := rand.New(rand.NewSource(int64(seed)))
				v, ref := base, slices.Clone(want)
				for step := range 300 {
					i := rng.Intn(len(ref))
					for range 3 {
						x := boxInt(rng.Int63())
						v, ref[i] = v.Set(i, x), x
					}
					switch step % 4 {
					case 0:
						v, ref = v.Pop(), ref[:len(ref)-1]
					case 1:
						v, ref = v.Push(nilVal), append(ref, nilVal)
					case 2:
						v, ref = v.Prepend(nilVal), slices.Insert(ref, 0, nilVal)
					case 3:
						v, ref = v.Slice(1, v.Len()), ref[1:]
					}
				}
				if !slices.Equal(v.ToSlice(), ref) {
					t.Errorf("incorrect branch %d", seed)
				}
			}()
		}
		wg.Wait()
		assertListContents(t, base, want)
		assertListContents(t, initial, origin)
	}
}

func TestListGroupSnapshots(t *testing.T) {
	// A pop at a group boundary must not leave a shared, empty group
	// writable by a later promotion, including at the next tree level.
	for _, n := range []int{81, 145, 1297, 2065, 4113, 16401} {
		for _, base := range []*ListVal{NewFilledListVal(n, boxInt(0)), packedSequence(n, n)} {
			want := base.ToSlice()
			a := base.Pop()
			b, c := a.Push(boxInt(-1)), a.Push(boxInt(-2))
			for i := range 2 * pvecWidth {
				b = b.Push(boxInt(int64(-3 - i)))
				c = c.Push(boxInt(int64(-100 - i)))
			}
			for i := 0; i < n-1; i++ {
				if b.Get(i) != want[i] || c.Get(i) != want[i] {
					t.Fatalf("n=%d changed shared prefix at %d", n, i)
				}
			}
			if b.Get(n-1) != boxInt(-1) || c.Get(n-1) != boxInt(-2) {
				t.Fatalf("n=%d mixed branches at promotion", n)
			}
			assertListContents(t, a, want[:n-1])
			assertListContents(t, base, want)
		}
	}
}
