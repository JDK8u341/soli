package eval_test

import (
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/eval"
)

const collectionDefs = `
def inc(x) { x+1 }
def odd(x) { x%2 != 0 }
def parity(x) { x%2 }
def pair(x) { [x,-x] }
def sub(x,y) { x-y }
def plus(x,y) { x+y }
`

// Run the operation inside a compiled caller. An entry alone exercises
// the ordinary builtin instead of the VM suspension and resume path.
func TestVMCollectionCallbacks(t *testing.T) {
	for _, tc := range []struct{ op, expr, expected, empty string }{
		{"map", "map(xs,inc):", "[3, 4, 5, 2]", "[]"},
		{"filter", "filter(xs,odd):", "[3, 1]", "[]"},
		{"flat_map", "flat_map(xs,pair):", "[2, -2, 3, -3, 4, -4, 1, -1]", "[]"},
		{"any", "any(xs,odd):", "true", "false"},
		{"all", "all(xs,odd):", "false", "true"},
		{"count", "count(xs,odd):", "2", "0"},
		{"find", "find(xs,odd):", "3", "nil"},
		{"partition", "partition(xs,odd):", "([3, 1], [2, 4])", "([], [])"},
		{"take_while", "take_while(xs,odd):", "[]", "[]"},
		{"drop_while", "drop_while(xs,odd):", "[2, 3, 4, 1]", "[]"},
		{"sort_by", "sort_by(xs,parity):", "[2, 4, 3, 1]", "[]"},
		{"group_by", "group_by(xs,parity):", `[("0", [2, 4]), ("1", [3, 1])]`, "[]"},
		{"fold", "fold(xs,10,sub):", "0", "10"},
		{"fold_right", "fold_right(xs,10,sub):", "12", "10"},
		{"zip_with", "zip_with(xs,[10,20],sub):", "[-8, -17]", "[]"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			src := collectionDefs + "def run(xs) { " + tc.expr + " }\nentry (run([2,3,4,1]):, run([]):)"
			tr := assertAllModesMatch(t, tc.op, src)
			assertDefEnteredVM(t, tc.op, tr, "run")
			if tr.vm.err != nil || tr.vm.val.Display() != "("+tc.expected+", "+tc.empty+")" {
				t.Fatalf("got %v (%v)", tr.vm.val, tr.vm.err)
			}
			s := tr.vm.rt.Stats
			if s.FusedPipelines != 0 || s.PeakHostDepth != 1 || s.PeakFrames < 2 {
				t.Fatalf("expected VM suspension, got %+v", s)
			}
		})
	}
}

func TestVMCollectionResume(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"short circuit", `
def pred(x){x==0 ? panic("visited after stop"): : x>0}
def run(xs,ys){
 (any(xs,pred):, all(ys,pred):, find(xs,pred):,
  take_while(ys,pred):, drop_while(ys,pred):)
}
entry run([1,0],[1,-1,0]):`, "(true, false, 1, [1], [-1, 0])"},
		{"exhausted", `
def run(xs,ys){
 (any(xs,odd):, all(ys,odd):, find(xs,odd):,
  take_while(ys,odd):, drop_while(ys,odd):)
}
entry run([2,4],[1,3]):`, "(false, true, nil, [1, 3], [])"},
		{"zip lengths", `
def run(xs){ (zip_with(xs,[],plus):, zip_with(xs,[10,20,30],plus):) }
entry run([1,2]):`, "([], [11, 22])"},
		{"nested fold", `
def row(xs) { xs |> fold(0,plus) }
def run(xss) { xss |> map(row) }
entry run([[4,5],[],[1,2,3]]):`, "[9, 0, 6]"},
		{"escaping closures", `
def mk(x) { def offset(y) { y + x }
 offset }
def apply(f) { f(7): }
def run(xs) { map(xs,mk): |> map(apply) }
entry run([10,20,30]):`, "[17, 27, 37]"},
		{"escaped self", `
def mk(x) {
 using x+1 -> y
 self
}
def read(n){n.y}
def run(xs) { map(xs,mk): |> map(read) }
entry run([10,20,30]):`, "[11, 21, 31]"},
		{"data constructors", `
def Box(x)
def wrap(x){Box(x)}
def read(box){box.x}
def run(xs){xs |> map(wrap) |> map(read)}
entry run([41,42]):`, "[41, 42]"},
		{"same node", `
def run(xs){
 using map(xs,inc) -> m
 (m:,m:)
}
entry run([1,2,3]):`, "([2, 3, 4], [2, 3, 4])"},
		{"mixed fallback", `
def run(xs){xs |> map(inc) |> fold(1,plus)}
entry run([1,2.25]):`, "6.25"},
		{"other primitives", `def run(op,xs){op(xs,2):}
entry (run(list.push,[1]):,run(take,[1,2,3]):)`, "([1, 2], [1, 2])"},
		{"defaults", `
def offset(x,k=3){x+k}
def run(xs){ xs |> map(offset) }
entry run([1,2]):`, "[4, 5]"},
		{"cache hits", `
def run(xs){map(xs,inc):}
entry run([2,2,3,3,2]):`, "[3, 3, 4, 4, 3]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := assertAllModesMatch(t, tc.name, collectionDefs+tc.src)
			assertDefEnteredVM(t, tc.name, tr, "run")
			if tr.vm.err != nil || tr.vm.val.Display() != tc.want {
				t.Fatalf("got %v (%v), want %s", tr.vm.val, tr.vm.err, tc.want)
			}
			if tr.vm.rt.Stats.FusedPipelines != 0 {
				t.Fatal("unexpected integer specialization")
			}
			if tc.name == "same node" && tr.vm.counts["inc"].VM != 3 {
				t.Fatalf("repeated node executed twice: %+v", tr.vm.counts["inc"])
			}
			if tc.name == "cache hits" && tr.vm.rt.Stats.AutoHits < 2 {
				t.Fatalf("missed equivalent callbacks: %+v", tr.vm.rt.Stats)
			}
		})
	}
}

func TestVMCollectionErrors(t *testing.T) {
	for _, tc := range []struct{ name, src, why string }{
		{"flat map kind", `def run(xs) { flat_map(xs,inc): }`, "callback must return List"},
		{"comparator", `def key(x){ x == 1 ? "a" : x }
def run(xs) { sort_by(xs,key): }`, "sort_by"},
		{"callback error", `def bad(x){ 1/(x-2) }
def run(xs){ map(xs,bad): }`, "division by zero"},
		{"inner error", `def bad(x){ 1/(x-2) }
def row(x){map([x],bad):}
def run(xs){ map(xs,row): }`, "division by zero"},
		{"constructor as callback", `def Box(x)
def run(xs){ map(xs,Box): }`, "Box"},
		{"arity", `def run(xs){ map(xs,plus): }`, "plus"},
		{"bad zip input", `def run(xs){ zip_with(xs,1,plus): }`, "zip_with"},
		{"cycle", `def run(xs){
 using map(xs,inner) -> m
 def inner(x){m:}
 m:
}`, "CycleError"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := assertAllModesMatch(t, tc.name, collectionDefs+tc.src+"\nentry run([1,2,3]):")
			if tr.vm.err == nil || !strings.Contains(tr.vm.err.Error(), tc.why) {
				t.Fatalf("got %v, want error containing %q", tr.vm.err, tc.why)
			}
			assertDefEnteredVM(t, tc.name, tr, "run")
		})
	}
}

func TestVMCollectionRetry(t *testing.T) {
	tr := runMode(t, `
def work {
 using map([1,2,3],step) -> shared
 def step(x){1/(x-2)}
 shared:
}
entry work:
entry good id(42):`, "VM")
	if eval.ErrorCode(tr.err) != eval.ErrDivZero {
		t.Fatal(tr.err)
	}
	if _, err := tr.rt.RunEntry(""); eval.ErrorCode(err) != eval.ErrDivZero {
		t.Fatalf("failed callback left a running node: %v", err)
	}
	if v, err := tr.rt.RunEntry("good"); err != nil || v.Display() != "42" {
		t.Fatalf("later entry: %v, %v", v, err)
	}
}

func TestVMDeepCollectionRecursion(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"map", `def depth(n){
   n<=0 ? 0 : 1 + list.head(map([n-1],depth):):
}
entry depth(10000):`},
		{"fold", `def depth(acc,n){
   n<=0 ? acc : fold([n-1],acc+1,depth):
}
entry depth(0,10000):`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, rt, v := runSource(t, tc.src, "")
			if v != (eval.IntVal{V: 10000}) || rt.Stats.PeakFrames < 10001 || rt.Stats.PeakHostDepth != 1 {
				t.Fatalf("result=%v, stats=%+v", v, rt.Stats)
			}
		})
	}
}
