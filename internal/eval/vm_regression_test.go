package eval_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/eval"
)

func TestVMImmediateSubtraction(t *testing.T) {
	// Float equality alone cannot distinguish the two zeros.
	tr := assertAllModesMatch(t, "subtract", `def F(x,z) { (x - 0, x - z, x - 0.0, x + 0, x - 2) }
entry F(-0.0,0):`)
	assertDefEnteredVM(t, "subtract", tr, "F")
	if tr.vm.err != nil {
		t.Fatal(tr.vm.err)
	}
	elems := tr.vm.val.(*eval.TupleVal).Elems
	negZero := math.Copysign(0, -1)
	for i, want := range []float64{negZero, negZero, negZero, 0, -2} {
		if got := elems[i].(eval.FloatVal).V; math.Float64bits(got) != math.Float64bits(want) {
			t.Errorf("element %d: got %g, want %g", i, got, want)
		}
	}
	ints := assertAllModesMatch(t, "integer subtraction", `def F(x) { (x - 0, x - 1, x - 2147483647, x - 2147483648) }
entry F(1):`)
	if ints.vm.err != nil || ints.vm.val.Display() != "(1, 0, -2147483646, -2147483647)" {
		t.Fatalf("integer subtraction: %v, %v", ints.vm.val, ints.vm.err)
	}
}

func TestVMSourceDiagnostics(t *testing.T) {
	check := func(expr, operation string, code eval.ErrCode) {
		t.Helper()
		tr := assertAllModesMatch(t, expr, fmt.Sprintf("def F(x) { %s }\nentry F(false):", expr))
		assertDefEnteredVM(t, expr, tr, "F")
		err := tr.vm.err
		if eval.ErrorCode(err) != code || !strings.Contains(err.Error(), operation) {
			t.Errorf("%s: expected %s mentioning %q, got %v", expr, code, operation, err)
		}
		if err != nil && tr.ir.err != nil && tr.ast.err != nil && (err.Error() != tr.ir.err.Error() || err.Error() != tr.ast.err.Error()) {
			t.Errorf("%s: inconsistent diagnostics: VM %v / IR %v / AST %v", expr, err, tr.ir.err, tr.ast.err)
		}
	}
	check("x - 1", "operator -", eval.ErrType)
	check("tuple.get(x,0):", "tuple.get:", eval.ErrType)
	check("tuple.first(x):", "tuple.first:", eval.ErrType)
	check("tuple.second(x):", "tuple.second:", eval.ErrType)
	check("tuple.first(()):", "tuple.first:", eval.ErrOutOfRange)
	check("tuple.second((x,)):", "tuple.second:", eval.ErrOutOfRange)
	for _, name := range []string{"clz32", "clz64", "ctz64", "popcnt64"} {
		check("bits."+name+"(x):", "bits."+name+":", eval.ErrType)
	}
	for _, name := range []string{"rotl32", "rotr32", "rotl64", "rotr64", "bitrev", "mul64_hi", "u64_lt", "u64_lte", "u64_div", "u64_mod"} {
		check("bits."+name+"(x,1):", "bits."+name+":", eval.ErrType)
		check("bits."+name+"(1,x):", "bits."+name+":", eval.ErrType)
	}
}

func TestVMQualifiedTrace(t *testing.T) {
	tr := assertAllModesMatch(t, "qualified paths", `
def F(n) { n+1 }
def M {
    def F(n=0) { n+2 }
    def Inner { def F(n) { n+3 } }
}
def N { def F(n) { n+4 } }
entry (F(1):, M.F(2):, M.Inner.F(3):, N.F(4):)`)
	if tr.vm.err != nil || tr.vm.val.Display() != "(2, 4, 6, 8)" {
		t.Fatalf("got %v, %v", tr.vm.val, tr.vm.err)
	}
	for _, name := range []string{"F", "M.F", "M.Inner.F", "N.F"} {
		want := eval.DefExecCounts{VM: 1}
		reason := ""
		if name == "M.F" {
			want = eval.DefExecCounts{IR: 1}
			reason = "has_defaults"
		}
		if got := tr.vm.counts[name]; got != want {
			t.Errorf("%s: counts %+v, want %+v", name, got, want)
		}
		if tr.ir.counts[name] != (eval.DefExecCounts{IR: 1}) || tr.ast.counts[name] != (eval.DefExecCounts{AST: 1}) {
			t.Errorf("%s: IR %+v, AST %+v", name, tr.ir.counts[name], tr.ast.counts[name])
		}
		if got := tr.vm.rt.VMFallbackReason(name); got != reason {
			t.Errorf("%s: fallback %q, want %q", name, got, reason)
		}
	}
	for _, name := range []string{"Inner.F", "M.Missing.F", "N.F.", "M..F"} {
		if got := tr.vm.rt.VMFallbackReason(name); got != "not_found" {
			t.Errorf("unexpected resolution %q: %q", name, got)
		}
	}
}
