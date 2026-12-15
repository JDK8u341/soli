package eval

import (
	"fmt"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/parser"
)

func listLoopRuntime(t testing.TB, src string) *Runtime {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatal(err)
	}
	return New(prog)
}

func TestPrivateListLoop(t *testing.T) {
	for _, test := range []struct {
		name, src       string
		optimized, fail bool
	}{
		{"counter", `def f(i,a) {i<=0 ? a : f(i-1,list.push(a,i):):}
 entry f(9000,[]):`, true, false},
		{"snapshots", `def f(i,a) {i==0 ? a : f(i-1,list.push(a,i):):}
 def check(seed) {(f(12000,seed):,f(700,seed):,seed)}
 entry check(list.filled(4101,0):):`, true, false},
		{"reversed prefix", `def f(a,i) {i>0 ? f(list.push(a,i):,i-3): : a}
 entry f(list.prepend([0,1],-1):,9000):`, true, false},
		{"parameter bound", `def f(i,end,a) {i<end ? f(i+2,end,list.push(a,i):): : a}
 entry f(-10,1234,[]):`, true, false},
		{"wraparound", `def f(i,a) {i>0 ? f(i+1,list.push(a,i):): : a}
 entry f(9223372036854775806,[]):`, true, false},
		{"float fallback", `def f(i,a) {i<=0 ? a : f(i-1,list.push(a,i):):}
 entry f(10.0,[]):`, false, false},
		{"early return", `def f(i,a) {i<=0 ? a : f(i-1,list.push(a,i):):}
 entry f(0,nil):`, false, false},
		{"error", `def f(i,a) {i<=0 ? a : f(i-1,list.push(a,i):):}
 entry f(5,42):`, false, true},
		{"alias", `def f(i,a) {i<=0 ? a : f(i-1,list.push(a,a):):}
 entry f(6,[]):`, false, false},
		{"captured", `def f(i,a) {
  def read {a}
  i<=0 ? a : f(i-1,list.push(a,read):):
 }
 entry list.len(list.last(f(3,[]):): :):`, false, false},
		{"late error", `def f(i,a) {i<=0 ? a : f(i-1,list.push(a,1/(i-4)):):}
 entry f(6,[]):`, false, true},
		{"shadowed", `def list {def push(a,i) {i}}
 def f(i,a) {i<=0 ? a : f(i-1,list.push(a,i):):}
 entry f(12,[]):`, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			rt := listLoopRuntime(t, test.src)
			control := New(rt.Program)
			if f := control.TopDefs["f"].vm; f != nil {
				f.listLoop = nil
			}
			got, err := rt.RunEntry("")
			want, refErr := control.RunEntry("")
			if (err != nil) != test.fail || fmt.Sprint(err) != fmt.Sprint(refErr) {
				t.Fatalf("wrong errors %v vs %v", err, refErr)
			}
			if err == nil && !got.Equal(want) {
				t.Fatal("list builder differs from normal VM")
			}
			if (rt.Stats.ListBuildSteps > 0) != test.optimized {
				t.Fatalf("unexpected optimized step count %d", rt.Stats.ListBuildSteps)
			}
			if rt.Stats.VMCalls != control.Stats.VMCalls {
				t.Fatalf("call accounting %d vs %d", rt.Stats.VMCalls, control.Stats.VMCalls)
			}
		})
	}
}

func BenchmarkListPushLoop(b *testing.B) {
	for _, private := range []bool{false, true} {
		b.Run(fmt.Sprintf("private=%t", private), func(b *testing.B) {
			rt := listLoopRuntime(b, `def f(i,a) {i<=0 ? a : f(i-1,list.push(a,i):):}
 entry f(100000,[]):`)
			if !private {
				rt.TopDefs["f"].vm.listLoop = nil
			}
			b.ReportAllocs()
			for b.Loop() {
				got, err := rt.RunEntry("")
				if err != nil || got.(*ListVal).Len() != 100000 {
					b.Fatal("incorrect result", err)
				}
			}
			if (rt.Stats.ListBuildSteps > 0) != private {
				b.Fatal("wrong execution path")
			}
		})
	}
}
