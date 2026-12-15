package eval_test

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

const foldDefs = `
def total(xs) {
    list.is_empty(xs): ? 0 : list.head(xs): + total(list.tail(xs):):
}
def digest(xs, acc) {
    using list.head(xs): -> x
    list.is_empty(xs): ? acc : digest(list.tail(xs):, acc*31+x):
}
`

func TestDeforestation(t *testing.T) {
	for _, tc := range []struct {
		name, src, want string
		steps, lists    uint64
	}{
		{"natural", `entry sum(stream.take(10,stream.nats(1)):):`, "55", 10, 1},
		{"view", `entry sum(stream.take(10,stream.fibs()):):`, "88", 10, 1},
		{"nested maps", `entry sum(stream.take(3,stream.map(twice,stream.map(square,stream.nats(1)))):):`, "28", 3, 1},
		{"custom names", `def Gen(v){using Gen(v-2) -> more}
def pull(st,k){using pull(st.more,k-1) -> rest; k>0 ? concat([st.v],rest:): : []}
entry pull(Gen(5),4):`, "[5, 3, 1, -1]", 4, 0},
		{"direct sum", `def walk(n,s){n<=0?0:s.head + walk(n-1,s.tail):}
entry walk(10,stream.nats(1)):`, "55", 10, 0},
		{"direct product", `def fac(n,x){n==0?1:x*fac(n-1,x+1):}
entry fac(7,1):`, "5040", 7, 0},
		{"two state", `def gen(a,b,n){n<1 ? [] : concat([a],gen(b,a+b,n-1):):}
entry gen(1,2,6): |> map(twice) |> sum`, "64", 6, 2},
		{"constant", `entry stream.take(4,stream.const_stream(3)): |> product`, "81", 4, 1},
		{"overflow", `entry stream.take(3,stream.nats(9223372036854775807)):`, "[9223372036854775807, -9223372036854775808, -9223372036854775807]", 3, 0},
		{"empty", `def Bad { using panic("bad"): -> tail }
entry sum(stream.take(-1,Bad()):):`, "0", 0, 1},
		{"higher order", `def src(n) { range(n): }
def transform(xs,f){map(xs,f):}
def keep(xs){filter(xs,even):}
def finish(xs){sum(xs):}
entry src(6): |> transform(square) |> keep |> finish`, "20", 0, 3},
		{"using chain", `def run(n){using range(n): -> xs; using map(xs,twice): -> ys; sum(ys):}
entry run(6):`, "30", 0, 2},
		{"list length", `entry list.len(stream.take(6,stream.nats(1)):):`, "6", 6, 1},
		{"length", `entry range(8): |> filter(even) |> len`, "4", 0, 2},
		{"count", `entry stream.take(8,stream.nats(1)): |> count(even)`, "4", 8, 1},
		{"user right fold", `entry stream.take(5,stream.nats(1)): |> map(square) |> total`, "55", 5, 2},
		{"user left fold", `entry range(1,4): |> digest(7)`, "209563", 0, 1},
		{"both recursive", `def gen(n,x){n<=0?[]:concat([x],gen(n-1,x+1):):}
entry digest(gen(3,1):,7):`, "209563", 3, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := assertAllModesMatch(t, tc.name, fusionCallbacks+foldDefs+tc.src)
			for _, r := range []diffOutcome{tr.vm, tr.ir} {
				if r.err != nil || r.val.Display() != tc.want {
					t.Fatalf("got %v, %v, want %s", r.val, r.err, tc.want)
				}
				s := r.rt.Stats
				if s.StreamSteps != tc.steps || s.ElidedLists != tc.lists {
					t.Fatalf("got %+v, want %d steps and %d eliminated lists", s, tc.steps, tc.lists)
				}
				if (tc.steps > 0 && s.StreamLoops != 1) || (tc.name == "higher order" && s.CrossDefFusions != 1) {
					t.Fatalf("did not lower to a single loop: %+v", s)
				}
			}
			if s := tr.ast.rt.Stats; s.StreamLoops != 0 || s.FusedPipelines != 0 {
				t.Fatalf("oracle optimized: %+v", s)
			}
		})
	}
}

func TestDeforestationGuards(t *testing.T) {
	const view = `
def W {using State(1) -> s; using s.x -> head; using s.y -> tail}
entry sum(stream.take(3,W()):):`
	for _, tc := range []struct{ name, src, want, fail string }{
		{"field rename", `def State(x){using State(x+1) -> y; using 42 -> head; using State(x+1) -> tail}` + view, "85", ""},
		{"missing field", `def State(x){using State(x+1) -> y; using State(x+1) -> tail}` + view, "", "head"},
		{"last tail demanded", `def Bad(head){using panic("last"): -> tail}
entry sum(stream.take(1,Bad(1)):):`, "", "last"},
		{"partial callback", `def bad(x){1/x}
entry sum(stream.take(3,stream.map(bad,stream.nats(-1))):):`, "", "zero"},
		{"strict unused", `def f(xs,unused){sum(xs):}
entry f(range(4):,panic("strict"):):`, "", "strict"},
		{"argument order", `def f(x){range(panic("second"):,x): |> sum}
entry f(panic("first"):):`, "", "first"},
		{"float", `entry sum(stream.take(3,stream.nats(1.25)):):`, "6.75", ""},
		{"mixed right fold", `entry [1,2.5] |> map(twice) |> total`, "7", ""},
		{"mixed left fold", `entry digest(stream.take(2,stream.nats(1.25)):,3):`, "2924", ""},
		{"shared prefix", `def main {using stream.take(3,stream.nats(1)) -> s; (sum(s:):,s:)}
entry main:`, "(6, [1, 2, 3])", ""},
		{"closure", `def run(k){def f(x){x+k}; sum(stream.take(3,stream.map(f,stream.nats(1))):):}
entry run(2):`, "12", ""},
		{"not associative", `def sub(xs){list.is_empty(xs): ? 0 : list.head(xs): - sub(list.tail(xs):):}
entry sub(range(1,5):):`, "-2", ""},
		{"wrong recursion", `def skip(xs){list.is_empty(xs): ? 0 : list.head(xs): + skip(list.tail(list.tail(xs):):):}
entry skip(range(1,5):):`, "4", ""},
		{"unused bad slot", `def run(n){using panic("not demanded"): -> bad; range(n): |> sum}
entry run(4):`, "6", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := assertAllModesMatch(t, tc.name, fusionCallbacks+foldDefs+tc.src)
			for _, r := range []diffOutcome{tr.vm, tr.ir, tr.ast} {
				if tc.fail != "" {
					if r.err == nil || !strings.Contains(strings.ToLower(r.err.Error()), tc.fail) {
						t.Fatalf("expected %s, got %v, %v", tc.fail, r.val, r.err)
					}
				} else if r.err != nil || r.val.Display() != tc.want {
					t.Fatalf("want %q, got %v, %v", tc.want, r.val, r.err)
				}
				if tc.name == "shared prefix" && r.rt.Stats.ElidedLists != 0 {
					t.Fatal("shared value was not published")
				}
			}
		})
	}
}

func TestDeforestationRandomRecurrences(t *testing.T) {
	rng := rand.New(rand.NewSource(452))
	for i := range 48 {
		src := fmt.Sprintf(`
def gen(n,a,b){n<=0 ? [] : concat([a*b+%d],gen(n-1,b,a*%d+b):):}
def keep(x){(x&7)<%d}
def step(a,x){a*31+x}
entry gen(%d,%d,%d): |> filter(keep) |> fold(1,step)`, rng.Intn(9), rng.Intn(16), rng.Intn(9), rng.Intn(30)+1, rng.Int63(), rng.Int63())
		tr := assertAllModesMatch(t, fmt.Sprint(i), src)
		if tr.vm.err != nil || tr.vm.rt.Stats.ElidedLists != 2 {
			t.Fatalf("case %d: %v, %+v", i, tr.vm.err, tr.vm.rt.Stats)
		}
	}
}

func TestDeforestationSpace(t *testing.T) {
	measure := func(n int64) float64 {
		src := fmt.Sprintf(`entry sum(stream.take(%d,stream.nats(1)):):`, n)
		one := runMode(t, src, "VM")
		s := one.rt.Stats
		if one.err != nil || one.val.Display() != fmt.Sprint(n*(n+1)/2) || s.StreamSteps != uint64(n) || s.PeakFrames > 3 || s.ElidedLists != 1 {
			t.Fatalf("n=%d: %v, %v, %+v", n, one.val, one.err, s)
		}
		return testing.AllocsPerRun(5, func() {
			v, err := one.rt.RunEntry("")
			if err != nil || !one.val.Equal(v) {
				t.Fatalf("got %v (%v)", v, err)
			}
		})
	}
	small, large := measure(4000), measure(1_000_000)
	if large > small+5 {
		t.Fatalf("allocations grew from %g to %g", small, large)
	}
}
