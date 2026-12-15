package eval

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"sync"
	"testing"
)

func packedSequence(n, hint int) *ListVal {
	b := newIntListBuilder(hint)
	for i := range n {
		b.append(int64(i))
	}
	return b.finish()
}

func TestPackedBuilder(t *testing.T) {
	// An underestimated partial page must grow geometrically even when
	// the builder already owns some full pages.
	b := newIntListBuilder(intPageSize + 1)
	grows := 0
	for i := range 2 * intPageSize {
		if len(b.page) == cap(b.page) {
			grows++
		}
		b.append(int64(i))
	}
	if grows > 2+intPageShift || b.finish().Len() != 2*intPageSize {
		t.Fatalf("underestimated page required %d allocations", grows)
	}
	for _, n := range []int{0, 1, 15, 16, 17, 31, 32, 33, 255, 256, 257, 272, 273, 4095, 4096, 4097, 4112, 4113, 65535, 65536, 65537, 65553} {
		for _, hint := range []int{-1, 0, n / 2, n, math.MaxInt} {
			b := newIntListBuilder(hint)
			if len(b.reserve(0)) != 0 || len(b.reserve(-1)) != 0 {
				t.Fatal("unexpected empty reservation")
			}
			var expected []Value
			for len(expected) < n {
				if len(expected)%5 == 0 {
					x := math.MinInt64 + int64(len(expected))
					b.append(x)
					expected = append(expected, IntVal{x})
					continue
				}
				buf := b.reserve(min(n-len(expected), 301))
				if len(buf) == 0 || len(buf) > n-len(expected) || len(buf) > 301 || cap(buf) != len(buf) {
					t.Fatal("invalid reservation")
				}
				for i := range buf {
					x := math.MaxInt64 - int64(len(expected))
					buf[i] = x
					expected = append(expected, IntVal{x})
				}
			}
			xs := b.finish()
			if b.full != nil || b.page != nil {
				t.Fatal("builder retained data")
			}
			if n == 0 && xs != EmptyListVal() {
				t.Fatal("non-canonical empty list")
			}
			b.append(999)
			assertListContents(t, xs, expected)
			count := 0
			fast := xs.forEachInt(func(v int64) {
				if (IntVal{v}) != expected[count] {
					t.Fatalf("index %d", count)
				}
				count++
			})
			if fast != (n > 0) || count != n {
				t.Fatalf("bad integer iteration n=%d, count=%d", n, count)
			}
			stopAt := min(n, 17)
			count = 0
			xs.ForEach(func(i int, v Value) bool { count++; return count < stopAt })
			if count != stopAt {
				t.Fatal("did not stop")
			}
			if n <= 33 {
				plain := NewListVal(expected)
				key, ok := xs.CanonicalKey()
				a, bok := plain.CanonicalKey()
				if !ok || !bok || key != a || !plain.Equal(xs) || !xs.Equal(plain) || plain.Display() != xs.Display() {
					t.Fatal("boxed and unboxed representation differ")
				}
			}
		}
	}
}

func TestPackedEdits(t *testing.T) {
	for _, n := range []int{1, 2, 15, 16, 17, 31, 32, 33, 255, 256, 257, 272, 273, 4095, 4096, 4097, 4112, 4113, 65535, 65536, 65537, 65553} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			original := packedSequence(n, n)
			ref := original.ToSlice()
			for _, k := range []int{0, n / 2, n - 1} {
				ed := original.Set(k, StrVal{"x"})
				expect := slices.Clone(ref)
				expect[k] = StrVal{"x"}
				assertListContents(t, ed, expect)
				assertListContents(t, ed.Pop(), expect[:n-1])
				assertListContents(t, ed.Push(nilVal), append(expect, nilVal))
			}
			pre := original.Prepend(StrVal{"front"})
			assertListContents(t, pre, append([]Value{StrVal{"front"}}, ref...))
			if pre.packedInts() || pre.forEachInt(func(int64) { t.Fatal("unexpected integer callback") }) {
				t.Fatal("front ignored")
			}
			for _, xs := range []*ListVal{original, pre} {
				y := xs.Push(boxInt(100)).Push(nilVal)
				for i := 0; i < xs.Len(); i++ {
					if y.Get(i) != xs.Get(i) {
						t.Fatal("losing elements on append")
					}
				}
				y = y.Pop().Pop()
				if !y.Equal(xs) {
					t.Fatal("append/pop mismatch")
				}
				for i := xs.Len() - 1; i >= 0; i-- {
					if y.Get(i) != xs.Get(i) {
						t.Fatalf("pop lost index %d", i)
					}
					y = y.Pop()
				}
				if y != emptyListVal {
					t.Fatal("expected empty")
				}
			}
			assertListContents(t, original, ref)
		})
	}
}

func TestPackedForks(t *testing.T) {
	a := packedSequence(8193, 8193)
	plain := a.ToSlice()
	var wg sync.WaitGroup
	for k := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := rand.New(rand.NewSource(int64(k)))
			v := a
			xs := slices.Clone(plain)
			for i := 0; i < 500; i++ {
				var x Value = IntVal{int64(i)}
				if i&1 == 0 {
					x = StrVal{fmt.Sprint(i)}
				}
				switch r.Intn(5) {
				case 0:
					v = v.Push(x)
					xs = append(xs, x)
				case 1:
					v = v.Prepend(x)
					xs = slices.Insert(xs, 0, x)
				case 2:
					v = v.Pop()
					xs = xs[:len(xs)-1]
				case 3:
					j := r.Intn(len(xs))
					v = v.Set(j, x)
					xs[j] = x
				case 4:
					v = v.Slice(1, v.Len())
					xs = xs[1:]
				}
			}
			if !slices.Equal(v.ToSlice(), xs) {
				t.Errorf("fork %d changed values", k)
			}
		}()
	}
	wg.Wait()
	assertListContents(t, a, plain)
}

func TestPackedJoinSliceAndCompare(t *testing.T) {
	base := packedSequence(20000, 20000)
	for _, span := range [][2]int{{0, 1}, {11, 78}, {25, 4120}, {234, 8198}, {4096, 16384}, {4096, 19999}} {
		s, e := span[0], span[1]
		view := base.Slice(s, e)
		if !view.packedInts() {
			t.Fatal("lost unboxed slice")
		}
		for i := range e - s {
			if view.Get(i) != (IntVal{int64(i + s)}) {
				t.Fatalf("slice %v at %d", span, i)
			}
		}
		if s == intPageSize && e-s >= intPageSize && &view.root.(*intPages).pages[0][0] != &base.root.(*intPages).pages[1][0] {
			t.Fatal("aligned slice copied a complete page")
		}
	}
	for _, n := range []int{64, 4096, 4097, 7000, 8192, 8193} {
		a, b := base.Slice(0, n), base.Slice(n, 2*n)
		got, err := concatLists([]Value{a, emptyListVal, b}, true)
		if err != nil {
			t.Fatal(err)
		}
		l := got.(*ListVal)
		if !l.packedInts() || !l.Equal(base.Slice(0, 2*n)) || a.Equal(b) {
			t.Fatal("wrong packed join/equality")
		}
		if c, err := compareList(a, b); err != nil || c != -1 {
			t.Fatal("lexical comparison")
		}
		if c, err := compareList(base, a); err != nil || c != 1 {
			t.Fatal("prefix comparison")
		}
		if l.Set(n, StrVal{"x"}).Get(n) != (StrVal{"x"}) || l.Get(n) != base.Get(n) {
			t.Fatal("modified source page")
		}
	}
}

// Counted list.push loops own only the successor produced by the first
// push. Observe the packed input after the VM has appended many leaves.
func TestPackedPushLoop(t *testing.T) {
	rt := runtimeFor(t, `def inc(x){x+1}
def add(i,xs){i==0 ? xs : add(i-1,list.push(xs,i):):}
def run(n){using range(0,n): |> map(inc) -> src
 (add(12000,src):,src)}
entry run(8192):`)
	v, err := rt.RunEntry("")
	if err != nil {
		t.Fatal(err)
	}
	pair := v.(*TupleVal)
	xs := pair.Elems[0].(*ListVal)
	src := pair.Elems[1].(*ListVal)
	if xs.Len() != 8192+12000 || src.Len() != 8192 || rt.Stats.ListBuildSteps == 0 {
		t.Fatal("incorrect private push loop")
	}
	for i := range 8192 {
		if xs.Get(i) != (IntVal{int64(i + 1)}) || src.Get(i) != xs.Get(i) {
			t.Fatalf("snapshot changed at %d", i)
		}
	}
	for i := range 12000 {
		if xs.Get(i+8192) != (IntVal{int64(12000 - i)}) {
			t.Fatalf("append at %d", i)
		}
	}
}

func TestPackedScanParity(t *testing.T) {
	for _, tc := range []struct {
		name, index, update string
		linear, fails       bool
	}{
		{"descending", "i-1", "a+x", true, false},
		{"invariant", "n-2", "a-x", true, false},
		{"masked", "(i*17)&(n-1)", "((a+x)^i)&2147483647", true, false},
		{"stride", "(n-1)&(i*(n-7)+3)", "(i|a)*x", true, false},
		{"wrap", "(i*9223372036854775807)&(n-1)", "(x*a)-i", true, false},
		{"cyclic", "(a+i)&(n-1)", "a+(i*x)", false, false},
		{"quadratic", "(i*i)&(n-1)", "((i^x)|a)&31", false, false},
		{"changing-mask", "i&(i-1)", "x^a", false, false},
		{"negative-indices", "i-17", "a*x", true, false},
		{"bounds", "i-n-17", "(a&x)+i", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := runtimeFor(t, fmt.Sprintf(`def project(x){x*21-100}
def scan(xs,n,i,a) {
  using list.get(xs,%s): -> x
  i<=0 ? a : scan(xs,n,i-1,%s):
}
entry scan(range(8192): |> map(project),8192,8192,1337):`, tc.index, tc.update))
			ctl := New(rt.Program)
			ctl.TopDefs["scan"].vm.scan = nil
			p := rt.TopDefs["scan"].vm.scan
			if p == nil || (p.linear != nil) != tc.linear {
				t.Fatalf("expected scan with linear=%v", tc.linear)
			}
			v, err := rt.RunEntry("")
			ref, want := ctl.RunEntry("")
			if (err != nil) != tc.fails || fmt.Sprint(err) != fmt.Sprint(want) || v != ref || !tc.fails && rt.Stats.ListScanSteps < 8000 {
				t.Fatalf("scan %v/%v, control %v/%v, steps %d", v, err, ref, want, rt.Stats.ListScanSteps)
			}
		})
	}

	// Both indexed reads are required. A computed first operand has no
	// parameter index and must not be mistaken for an absent source.
	rt := runtimeFor(t, `def scan(xs,i,a){i>=4 ? a : scan(xs,i+1,a+list.get([10],0):+list.get(xs,i):):}
entry scan([1,2,3,4],0,0):`)
	v, err := rt.RunEntry("")
	if err != nil || v != (IntVal{50}) || rt.Stats.ListScanSteps != 0 {
		t.Fatalf("two list reads were conflated: %v/%v steps=%d", v, err, rt.Stats.ListScanSteps)
	}
}
