package eval_test

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

const fusionCallbacks = `
def square(x) { x*x }
def even(x) { x%2 == 0 }
def twice(x) { x*2 }
def plus(a,x) { a+x }
`

func TestFusedPipelines(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"callback param", `def via(xs,f) { xs |> map(f) |> sum }
entry via([1,2],twice):`, "6"},
		{"upstream expression", `def foo(x) { square(x): + 1 }
entry [1,2] |> map(foo) |> sum`, "7"},
		{"negated call", `def neg(x) { -square(x): }
entry [1,2] |> map(neg) |> sum`, "-5"},
		{"predicate call", `def test(x) { int.is_even(square(x):): }
entry [1,2] |> filter(test) |> sum`, "2"},
		{"predicate compare", `def test(x) { square(x): > 1 }
entry [1,2] |> filter(test) |> sum`, "2"},
		{"range", `entry range(10): |> map(square) |> filter(even) |> map(twice) |> sum`, "240"},
		{"nested", `entry sum(map(filter(range(1,5):, int.is_odd):, twice):):`, "8"},
		{"fold", `def step(a,v) { a*10 + v }
entry [1,2,3] |> map(square) |> fold(-1,step)`, "-851"},
		{"empty product", `entry range(0): |> product`, "1"},
		{"product", `entry range(1,7): |> filter(int.is_even) |> product`, "48"},
		{"signed division", `def halve(x) { x / -2 }
entry [6,-4,3] |> map(halve) |> sum`, "-2"},
		{"empty list", `entry [] |> map(twice) |> sum`, "0"},
		{"odd", `entry range(5,-4,-2): |> filter(int.is_odd) |> map(square)`, "[25, 9, 1, 1, 9]"},
		{"pred", `def keep(x) { !int.is_odd(x): && (x > 0 || x == -2) }
entry range(-4,5): |> filter(keep) |> sum`, "4"},
		{"slot", `def get(n) {
    using range(n): |> filter(even) |> fold(9, plus) -> total
    total + total
}
entry get(5):`, "30"},
		{"forward", `def run(xs) { xs |> map(inc) |> filter(even) }
def inc(x) { x+1 }
entry run([1,2,3]):`, "[2, 4]"},
		{"big", `entry [9223372036854775807,1] |> map(square) |> sum`, "2"},
		{"max", `entry range(9223372036854775806,9223372036854775807,2): |> map(square)`, "[4]"},
		{"min", `entry range(-9223372036854775807,-9223372036854775807-1,-2): |> map(square)`, "[1]"},
		{"huge stride", `entry range(1,-9223372036854775807-1,-9223372036854775807-1): |> sum`, "-9223372036854775806"},
		{"templated", `entry "sum={range(5): |> map(twice) |> sum}"`, "sum=20"},
		{"mixed prefix", `def nontrivial(x) { x == 0 ? 5 : 3 }
entry [0,1] |> map(nontrivial) |> map(twice) |> sum`, "16"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := assertAllModesMatch(t, tc.name, fusionCallbacks+tc.src)
			if tr.vm.err != nil || tr.vm.val.Display() != tc.want {
				t.Fatalf("got %v (%v), want %s", tr.vm.val, tr.vm.err, tc.want)
			}
			if tr.vm.rt.Stats.FusedPipelines != 1 || tr.ir.rt.Stats.FusedPipelines != 1 || tr.ast.rt.Stats.FusedPipelines != 0 {
				t.Fatalf("fusion counts VM=%d IR=%d AST=%d", tr.vm.rt.Stats.FusedPipelines, tr.ir.rt.Stats.FusedPipelines, tr.ast.rt.Stats.FusedPipelines)
			}
		})
	}
}

func TestFusionBarriers(t *testing.T) {
	for _, tc := range []struct{ name, src, err string }{
		{"map shadowed", `def run {
 def map(xs, f) { [100] }
 [1] |> map(twice) |> sum
}
entry run:`, ""},
		{"range shadowed", `def run {
 def range(n) { [n] }
 range(7): |> map(square)
}
entry run:`, ""},
		{"closure", `def via(k) {
 def add(x) { x+k }
 [1,2,3] |> map(add) |> sum
}
entry via(1):`, ""},
		{"mixed", `entry [1,2.5] |> map(square) |> sum`, ""},
		{"mixed fold", `entry [1,2.5] |> map(twice) |> fold(3,plus)`, ""},
		{"fallback", `entry [1,2,"bad"] |> map(square) |> sum`, "*"},
		{"non-list", `entry 11 |> map(twice) |> sum`, "expected List"},
		{"unforced", `def get { using range(4): |> map(square) |> sum -> unused
 123 }
entry get:`, ""},
		{"zero step", `entry range(1,2,0): |> sum`, "step cannot be 0"},
		{"oversize", `entry range(16777217): |> map(twice) |> sum`, "exceeds limit"},
		{"oversize plain", `entry range(-9223372036854775807-1,9223372036854775807):`, "exceeds limit"},
		{"wrong step", `entry range(1,2,nil): |> map(square)`, "must be Int"},
		{"early error", `def early(x) { x == 2 ? panic("first-stage"): : x }
def later(x) { x == 1 ? panic("second-stage"): : x }
entry [1,2] |> map(early) |> map(later) |> sum`, "first-stage"},
		{"partial operation", `def bad(x){1/x}
entry [1,0] |> map(bad) |> sum`, "division by zero"},
		{"dynamic predicate", `def pred(x) { x>1 || is_nil(x): }
entry [1,2] |> filter(pred) |> sum`, ""},
		{"seed", `entry [1,2] |> fold(panic("bad seed"):,plus)`, "bad seed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := assertAllModesMatch(t, tc.name, fusionCallbacks+tc.src)
			if tc.err == "" && tr.vm.err != nil || tc.err != "" && (tr.vm.err == nil || !strings.Contains(tr.vm.err.Error(), tc.err)) {
				t.Fatalf("error=%v, want %q", tr.vm.err, tc.err)
			}
			if tr.vm.rt.Stats.FusedPipelines != 0 || tr.ir.rt.Stats.FusedPipelines != 0 {
				t.Fatal("unexpected speculative fusion")
			}
		})
	}
}

func TestFusionDifferential(t *testing.T) {
	r := rand.New(rand.NewSource(24))
	for n := 0; n < 40; n++ {
		op := []string{"+", "-", "*", "/", "%", "&", "|", "^"}[r.Intn(8)]
		cmp := []string{"==", "!=", "<", "<=", ">", ">="}[r.Intn(6)]
		stride := r.Intn(13) - 6
		if stride == 0 {
			stride = 1
		}
		src := fmt.Sprintf(`def bump(x){ (~x %s %d) + -x }
def test(x){ x %s %d }
def add(a,x){a*3+x}
def run(n) { range(%d,n,%d): |> map(bump) |> filter(test) |> fold(7,add) }
entry run(%d):`, op, 1+r.Intn(31), cmp, r.Intn(100)-50, r.Intn(160)-80, stride, r.Intn(160)-80)
		tr := assertAllModesMatch(t, "fusion", src)
		if tr.vm.err != nil || tr.vm.rt.Stats.FusedPipelines != 1 {
			t.Fatalf("iteration %d: %v, %d fused\n%s", n, tr.vm.err, tr.vm.rt.Stats.FusedPipelines, src)
		}
	}
}
