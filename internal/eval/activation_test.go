package eval

import (
	"fmt"
	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/parser"
	"strings"
	"testing"
)

func runtimeFor(t testing.TB, src string) *Runtime {
	t.Helper()
	p, err := parser.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if err = checker.Check(p); err != nil {
		t.Fatal(err)
	}
	return New(p)
}
func TestStackIndependentVM(t *testing.T) {
	const n = 10000
	for _, tc := range []struct{ name, src string }{
		{"retained", `def F(n) {using F(n-1) -> r
 n<=0 ? 0 : r: + 1}`},
		{"default", `def F(n, step=1){n<=0 ? 0 : F(n=n-step):+step}`},
		{"in-default", `def F(n, v=n<=0 ? 0 : F(n-1): + 1){v}`},
		{"mutual", `def F(n){n<=0 ? 0 : G(n-1): + 1}
 def G(n){n<=0 ? 0 : F(n-1): + 1}`},
		{"nested", `def F(n) {def G(i) {F(i):+n-n}
 n<=0 ? 0 : G(n-1):+1}`},
		{"self", `def F(n) {n<=0 ? 0 : F(self.n-1): + 1}`},
		{"tuple", `def F(n){using (F(n-1):,1) -> (x,y)
 n<=0 ? 0 : x + y}`},
		{"guard", `def F(n){using n -> (F(n-1):>=0) ? x
 n<=0 ? 0 : x}`},
		{"slot-only", `def L(n){using n<=0 ? 0 : L(n-1).x + 1 -> x}
 def F(n){L(n).x}`},
		{"pipe", `def F(n){n<=0 ? 0 : apply(F,n-1): + 1}
 def apply(cb,x){x |> cb}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := runtimeFor(t, tc.src+fmt.Sprintf("\nentry F(%d):", n))
			got, err := rt.RunEntry("")
			if err != nil || got != (IntVal{V: n}) {
				t.Fatalf("got %v, %v", got, err)
			}
			if rt.Stats.PeakHostDepth > 3 || rt.Stats.IRCalls != 0 || rt.Stats.PeakFrames < n/2 {
				t.Fatalf("unexpected stack: %+v", rt.Stats)
			}
			if len(rt.evalStack)+len(rt.vmFrames)+len(rt.vmSlotStack)+rt.vmRegTop != 0 {
				t.Fatal("stack leak")
			}
		})
	}
}

func TestVMGuardUnwind(t *testing.T) {
	for _, tc := range []struct{ name, extra, want string }{
		{"first error", "", "division by zero"},
		{"conflict", "using 3 -> true ? x", "matched multiple branches"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := runtimeFor(t, `def bad(n){ n<=0 ? 1 / n : bad(n-1):+1}
 def F {
 using 2 -> (bad(200):>0) ? x
 using 1 -> true ? x
 `+tc.extra+`
 x}
 entry F:`)
			for range 2 {
				_, err := rt.RunEntry("")
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("got %v", err)
				}
				if len(rt.evalStack)+len(rt.vmFrames)+len(rt.vmSlotStack)+rt.vmRegTop != 0 {
					t.Fatal("stack leak")
				}
			}
		})
	}
}

func TestVMStackLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("depth stress")
	}
	rt := runtimeFor(t, `def F(n){F(n+1):+1}
 entry deep F(0):
 entry ok id(42):`)
	_, err := rt.RunEntry("deep")
	if err == nil || !strings.Contains(err.Error(), "stack budget") {
		t.Fatalf("error %v", err)
	}
	if len(rt.vmRegs) != 0 || cap(rt.vmFrames) != 0 || rt.TopDefs["F"].memo.active {
		t.Fatal("stack not released")
	}
	if v, e := rt.RunEntry("ok"); e != nil || v != (IntVal{V: 42}) {
		t.Fatalf("restart: %v %v", v, e)
	}
}

func BenchmarkNats(b *testing.B) {
	for _, n := range []int{1000, 4000, 100000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			rt := runtimeFor(b, fmt.Sprintf(`def nats(head){using nats(head+1) -> tail}
 def read(k,s){using read(k-1,s.tail) -> rest
 k<=0 ? [] : concat([s.head],rest:):}
 entry read(%d,nats(1)):`, n))
			b.ReportAllocs()
			for b.Loop() {
				v, err := rt.RunEntry("")
				if err != nil || v.(*ListVal).Len() != n || v.(*ListVal).Get(n-1) != (IntVal{V: int64(n)}) {
					b.Fatal("bad stream", err)
				}
			}
		})
	}
}
