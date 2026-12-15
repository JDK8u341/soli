package eval

import (
	"fmt"
	"testing"

	"github.com/JDK8u341/soli/internal/ast"
)

func TestSpecializationIsAHint(t *testing.T) {
	rt := runtimeFor(t, `def add(x,y){x+y}
 def worker(a,b){add(a,b):+add(a,b):}
 entry (worker(1,2):,worker("s","o"):)`)
	rt.Specialize(map[*ast.DefDecl]bool{rt.TopDefs["add"].Decl: true})
	v, err := rt.RunEntry("")
	if err != nil || v.Display() != `(6, "soso")` || rt.Stats.InlineCalls == 0 {
		t.Fatalf("mixed add: %v %v %+v", v, err, rt.Stats)
	}
	rt = runtimeFor(t, `def F(n,x){n<=0 ? x : F(n-1,x+1):}
 entry (F(200,0):,F(3.0,0.0):)`)
	rt.DisableJIT()
	v, err = rt.RunEntry("")
	if err != nil || rt.Stats.FastBranches == 0 || v.(*TupleVal).Elems[1] != (FloatVal{V: 3}) {
		t.Fatalf("mixed branch: %v %v %+v", v, err, rt.Stats)
	}
}

func TestListScanParity(t *testing.T) {
	for _, tc := range []struct {
		name, def, args string
		min             int64
	}{
		{"stride", `using list.get(xs, (i*17)&(n-1)): -> x
   i==0 ? a : visit(xs,n,i-1, ((a+x)^i)&2147483647):`, "range(0,16384):,16384,16384,0", 16000},
		{"ascending", `i<n ? visit(xs,n,i+1, a+list.get(xs,i):): : a`, "range(1,102):,101,0,0", 90},
		{"float-element", `i>=n ? a : visit(xs,n,i+1, a+list.get(xs,i):):`, "[1,2,3,4,5.0,6],6,0,0", 2},
		{"float-acc", `i>=n ? a : visit(xs,n,i+1, a+list.get(xs,i):):`, "[1,2,3,4],4,0,0.5", 0},
		{"bounds-error", `i>=n ? a : visit(xs,n,i+1, a+list.get(xs,i):):`, "[1,2,3,4],6,0,0", 2},
		{"mixed-error", `i>=n ? a : visit(xs,n,i+1, a+list.get(xs,i):):`, `[1,2,3,4,true],5,0,0`, 2},
		{"changing-limit", `i>=n ? a : visit(xs,n-1,i+1, a+list.get(xs,i):):`, "[1,2,3,4],6,0,0", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := runtimeFor(t, "def visit(xs,n,i,a){"+tc.def+"}\nentry visit("+tc.args+"):")
			ctl := New(rt.Program)
			ctl.TopDefs["visit"].vm.scan = nil
			got, e := rt.RunEntry("")
			want, we := ctl.RunEntry("")
			if fmt.Sprint(e) != fmt.Sprint(we) || e == nil && got != want || rt.Stats.ListScanSteps < tc.min {
				t.Fatalf("got %v/%v want %v/%v %+v", got, e, want, we, rt.Stats)
			}
		})
	}
}

func TestVMComposedAndDefaultCallbacks(t *testing.T) {
	for _, src := range []string{
		`def depth(n,v=1){n<=0 ? 0 : list.head(map([n-1],depth):): + v}`,
		`def inc(x){x+1}
  def depth(n){using compose(inc,depth): -> f
 n<=0 ? 0 : f(n-1):}`,
	} {
		rt := runtimeFor(t, src+"\nentry depth(4000):")
		v, e := rt.RunEntry("")
		if e != nil || v != (IntVal{V: 4000}) || rt.Stats.PeakHostDepth > 3 {
			t.Fatalf("got %v/%v %+v", v, e, rt.Stats)
		}
	}
	rt := runtimeFor(t, `def A{42}
 entry list.last([A])::`)
	v, e := rt.RunEntry("")
	if e != nil || v != (IntVal{V: 42}) {
		t.Fatalf("double trigger: %v/%v", v, e)
	}
}

func TestVMRefParentLifetime(t *testing.T) {
	rt := runtimeFor(t, `def module {def incr(x) {x+1}}
 def make(k){def incr(x){x+k}
 incr}
 def test {
 using make(2): -> a
 using make(3): -> b
 using module.incr -> c
 (a(40):, b(40):, c(40):, a(40):, c(40):)
 }
 entry test:`)
	for range 3 {
		v, err := rt.RunEntry("")
		if err != nil || v.Display() != "(42, 43, 41, 42, 41)" {
			t.Fatalf("%v %v", v, err)
		}
	}
	if rt.TopDefs["make"].NestedDefs["incr"].globalRef != nil {
		t.Fatal("retained lexical parent")
	}
	if rt.TopDefs["module"].NestedDefs["incr"].globalRef == nil {
		t.Fatal("missed singleton reference")
	}
}
