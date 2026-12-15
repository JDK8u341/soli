package eval

import (
	"math"
	"math/rand"
	"testing"
)

func TestScalarDifferenceWraparound(t *testing.T) {
	random := rand.New(rand.NewSource(1002))
	for range 300 {
		word := func() int64 { return int64(random.Uint64()) }
		p := scalarPolynomial{word(), word(), word()}
		r := intRange{start: word(), step: word(), count: 43}
		v, d, dd := p.differences(r)
		x := r.start
		for range r.count {
			if want := p.q*x*x + p.m*x + p.b; v != want {
				t.Fatalf("polynomial %+v at %d, got %d want %d", p, x, v, want)
			}
			v += d
			d += dd
			x += r.step
		}
	}
}

func TestScalarGuardBounds(t *testing.T) {
	limits := []int64{math.MinInt64, math.MinInt64 + 1, -3, -1, 0, 1, 7, math.MaxInt64}
	for i, lo := range limits {
		for _, hi := range limits[i:] {
			for _, x := range limits {
				for _, mask := range limits {
					for _, invert := range []bool{false, true} {
						g := scalarGuard{mask: mask, lo: lo, hi: hi, invert: invert}
						if g.accepts(x) != ((x&mask >= lo && x&mask <= hi) != invert) {
							t.Fatalf("bad guard %+v at %d", g, x)
						}
					}
				}
			}
		}
	}
}

// Compare to complete AST evaluation, including the progressions that
// wrap if advanced one step past the final element. Zero expected steps
// also covers cases for which the generic execution must be retained.
func TestScalarPipelines(t *testing.T) {
	const defs = `
def sqr(x){ x*x }
def add(x){ x+3 }
def masked(x){ (x*7 - 11) & 255 }
def poly(x){ ~((x-3)*(x-2)*17 + x) }
def flip(x){ -x }
def odd(x){ x % -4 != 0 }
def sign(x){ !((x & -16) < -1) }
def count_up(a,x){ a*17 - x }
def cubic(x){ x*x*x }
def third(x){ x%3==0 }
def r1(x){ x%2==1 }
def neg(x){ x<0 }
def keep(x){ (x & 7) <= 2 }
def pos(x){ x>0 }
def quotient(x){ 100/x }
`
	for _, tc := range []struct {
		name, expr string
		steps      uint64
	}{
		{"map", "range(-18,45,3): |> map(poly)", 21},
		{"pages", "range(8300): |> map(add) |> map(sqr) |> map(masked)", 8300},
		{"mask/negative", "range(-9,13): |> filter(sign)", 22},
		{"signed-remainder", "range(97,-2,-3): |> filter(odd) |> map(flip) |> sum", 33},
		{"negative-product", "range(-17,0): |> map(flip) |> filter(pos) |> product", 17},
		{"order", "range(-18,18): |> map(masked) |> filter(keep) |> fold(-1,count_up)", 36},
		{"negate", "range(-7,5): |> map(flip) |> filter(neg) |> map(masked)", 12},
		{"filter-only", "range(25): |> filter(int.is_odd)", 25},
		{"empty-output", "range(200): |> filter(neg) |> product", 200},
		{"empty-input", "range(-13): |> map(masked) |> sum", 0},
		{"hi-wrap", "range(9223372036854775785,9223372036854775807,9): |> map(poly) |> filter(int.is_even) |> sum", 3},
		{"lo-wrap", "range(-9223372036854775785,-9223372036854775807-1,-9): |> map(sqr) |> map(add)", 3},
		{"wide-step", "range(1,-9223372036854775807-1,-9223372036854775807-1): |> map(flip) |> sum", 2},
		{"higher-degree", "range(-12,12): |> map(cubic) |> filter(keep) |> sum", 0},
		{"masked-then-add", "range(-12,12): |> map(masked) |> map(add) |> sum", 0},
		{"double-filter", "range(-12,12): |> filter(keep) |> filter(neg) |> sum", 0},
		{"non-power", "range(-12,12): |> filter(third) |> sum", 0},
		{"signed-one", "range(-12,12): |> filter(r1) |> sum", 0},
		{"division", "range(2,12): |> map(quotient) |> sum", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := runtimeFor(t, defs+"entry "+tc.expr)
			control := New(rt.Program)
			control.DisableIR()
			got, err := rt.RunEntry("")
			want, refErr := control.RunEntry("")
			if err != nil || refErr != nil || !got.Equal(want) || rt.Stats.ScalarSteps != tc.steps {
				t.Fatalf("got %v / %v, want %v / %v, scalar steps %d vs %d", got, err, want, refErr, rt.Stats.ScalarSteps, tc.steps)
			}
		})
	}
}

// Use independent loops for the expected answers. The entry wraps a
// builtin directly so repeated trials cannot hit a memoized def result.
func BenchmarkScalarReductions(b *testing.B) {
	const defs = `
def lift(x) { (x*3+7) & 2147483647 }
def keep(x) { (x&7)<3 }
def sqr(x){x*x}
def even(x){x%2 == 0}
def dbl(x){ x*2 }
def step(a,x){ a*13 + x }
`
	const n = 500000
	var masked, quadratic, sum int64
	fold := int64(1)
	for x := int64(0); x < n; x++ {
		y := (3*(123456789+x) + 7) & 2147483647
		if y%8 < 3 {
			masked += y
		}
		if x%2 == 0 {
			quadratic += x * x * 2
			fold = fold*13 + x*x
		}
		sum += x
	}
	for _, tc := range []struct {
		name, expr string
		want       int64
	}{
		{"masked", `range(123456789,123956789): |> map(lift) |> filter(keep) |> sum`, masked},
		{"quadratic", `range(500000): |> map(sqr) |> filter(even) |> map(dbl) |> sum`, quadratic},
		{"fold", `range(500000): |> map(sqr) |> filter(even) |> fold(1,step)`, fold},
		{"sum", `range(500000): |> sum`, sum},
	} {
		b.Run(tc.name, func(b *testing.B) {
			rt := runtimeFor(b, defs+"entry "+tc.expr)
			b.ReportAllocs()
			for b.Loop() {
				got, err := rt.RunEntry("")
				if err != nil || got != (IntVal{V: tc.want}) {
					b.Fatal(got, err)
				}
			}
		})
	}
}
