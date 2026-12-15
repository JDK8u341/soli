package eval_test

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
)

// diffOutcome captures observable value (including exact float bits), structured error,
// per-def execution path counters, and VM compilation diagnostics.
type diffOutcome struct {
	val    eval.Value
	err    error
	counts map[string]eval.DefExecCounts
	rt     *eval.Runtime
}

func runMode(t *testing.T, src, mode string) diffOutcome {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("[%s] parse failed: %v\nsource:\n%s", mode, err, src)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatalf("[%s] check failed: %v\nsource:\n%s", mode, err, src)
	}
	rt := eval.New(prog)
	rt.TraceDefs = make(map[string]*eval.DefExecCounts)
	switch mode {
	case "VM":
		// default: full VM enabled
	case "IR":
		rt.DisableVM()
	case "AST":
		rt.DisableIR()
	default:
		t.Fatalf("unknown mode %q", mode)
	}
	v, err := rt.RunEntry("")
	counts := make(map[string]eval.DefExecCounts, len(rt.TraceDefs))
	for k, c := range rt.TraceDefs {
		if c != nil {
			counts[k] = *c
		}
	}
	return diffOutcome{val: v, err: err, counts: counts, rt: rt}
}

func strictValuesMatch(a, b eval.Value) (bool, string) {
	if a == nil && b == nil {
		return true, ""
	}
	if a == nil || b == nil {
		return false, fmt.Sprintf("nil mismatch: %v vs %v", a, b)
	}
	if a.TypeName() != b.TypeName() {
		return false, fmt.Sprintf("type mismatch: %s (%s) vs %s (%s)", a.TypeName(), a.Display(), b.TypeName(), b.Display())
	}
	switch x := a.(type) {
	case eval.FloatVal:
		y := b.(eval.FloatVal)
		if math.IsNaN(x.V) && math.IsNaN(y.V) {
			return true, ""
		}
		if math.Float64bits(x.V) != math.Float64bits(y.V) {
			return false, fmt.Sprintf("float bits mismatch: %g (0x%x) vs %g (0x%x)", x.V, math.Float64bits(x.V), y.V, math.Float64bits(y.V))
		}
		return true, ""
	case *eval.TupleVal:
		y := b.(*eval.TupleVal)
		if len(x.Elems) != len(y.Elems) {
			return false, fmt.Sprintf("tuple len mismatch: %d vs %d", len(x.Elems), len(y.Elems))
		}
		for i := range x.Elems {
			if ok, why := strictValuesMatch(x.Elems[i], y.Elems[i]); !ok {
				return false, fmt.Sprintf("tuple[%d]: %s", i, why)
			}
		}
		return true, ""
	case *eval.ListVal:
		y := b.(*eval.ListVal)
		if x.Len() != y.Len() {
			return false, fmt.Sprintf("list len mismatch: %d vs %d", x.Len(), y.Len())
		}
		for i := 0; i < x.Len(); i++ {
			if ok, why := strictValuesMatch(x.Get(i), y.Get(i)); !ok {
				return false, fmt.Sprintf("list[%d]: %s", i, why)
			}
		}
		return true, ""
	default:
		if !a.Equal(b) || a.Display() != b.Display() {
			return false, fmt.Sprintf("value mismatch: %s vs %s", a.Display(), b.Display())
		}
		return true, ""
	}
}

type tripleOutcome struct {
	vm  diffOutcome
	ir  diffOutcome
	ast diffOutcome
}

func assertAllModesMatch(t *testing.T, name, src string) tripleOutcome {
	t.Helper()
	outVM := runMode(t, src, "VM")
	outIR := runMode(t, src, "IR")
	outAST := runMode(t, src, "AST")

	compare := func(m1 string, o1 diffOutcome, m2 string, o2 diffOutcome) {
		if (o1.err == nil) != (o2.err == nil) {
			t.Errorf("%s: %s vs %s error mismatch:\n  %s: val=%v err=%v\n  %s: val=%v err=%v\nsource:\n%s",
				name, m1, m2, m1, o1.val, o1.err, m2, o2.val, o2.err, src)
			return
		}
		if o1.err != nil {
			c1, c2 := eval.ErrorCode(o1.err), eval.ErrorCode(o2.err)
			if c1 != c2 {
				t.Errorf("%s: %s vs %s error code mismatch: %q (%v) vs %q (%v)\nsource:\n%s",
					name, m1, m2, c1, o1.err, c2, o2.err, src)
				return
			}
			// Never silently hide unstructured errors under ErrOther: require exact message parity.
			if c1 == eval.ErrOther && o1.err.Error() != o2.err.Error() {
				t.Errorf("%s: %s vs %s unstructured ErrOther mismatch:\n  %s: %v\n  %s: %v\nsource:\n%s",
					name, m1, m2, m1, o1.err, m2, o2.err, src)
			}
			return
		}
		if ok, why := strictValuesMatch(o1.val, o2.val); !ok {
			t.Errorf("%s: %s vs %s value mismatch: %s\nsource:\n%s", name, m1, m2, why, src)
		}
	}

	compare("VM", outVM, "IR", outIR)
	compare("VM", outVM, "AST", outAST)
	return tripleOutcome{vm: outVM, ir: outIR, ast: outAST}
}

func assertDefEnteredVM(t *testing.T, name string, tr tripleOutcome, defName string) {
	t.Helper()
	if reason := tr.vm.rt.VMFallbackReason(defName); reason != "" {
		t.Errorf("%s: expected def %q to compile to VM, fallback reason: %q", name, defName, reason)
		return
	}
	if tr.vm.counts[defName].VM == 0 {
		t.Errorf("%s: expected def %q to execute in VM, got counts=%+v", name, defName, tr.vm.counts[defName])
	}
	if tr.ir.counts[defName].IR == 0 {
		t.Errorf("%s: expected def %q to execute in IR mode, got counts=%+v", name, defName, tr.ir.counts[defName])
	}
	if tr.ast.counts[defName].AST == 0 {
		t.Errorf("%s: expected def %q to execute in AST mode, got counts=%+v", name, defName, tr.ast.counts[defName])
	}
}

func assertDefRetainedInIR(t *testing.T, name string, tr tripleOutcome, defName string) {
	t.Helper()
	if tr.vm.counts[defName].VM != 0 || tr.vm.counts[defName].IR == 0 {
		t.Errorf("%s: expected retained def %q to run in IR (not VM) in default mode, got counts=%+v", name, defName, tr.vm.counts[defName])
	}
	if tr.ir.counts[defName].IR == 0 {
		t.Errorf("%s: expected retained def %q to run in IR mode, got counts=%+v", name, defName, tr.ir.counts[defName])
	}
	if tr.ast.counts[defName].AST == 0 {
		t.Errorf("%s: expected retained def %q to run in AST mode, got counts=%+v", name, defName, tr.ast.counts[defName])
	}
}

func TestVMDifferentialSemantics(t *testing.T) {
	cases := []struct {
		name           string
		src            string
		wantVal        string       // optional expected Display() when wantErr == ErrNone
		wantErr        eval.ErrCode // optional expected structured error code
		wantErrSub     string       // optional substring required in all 3 modes' error messages
		expectVM       string       // def name that MUST execute in VM bytecode
		expectRetained string       // def name that MUST stay on retained IR path
	}{
		// --- Group 01: Lazy slot self/mutual cycles & short-circuit ---
		{
			name:     "slot_cycle_and_true",
			src:      `def A(p) { using true && x -> x; x }; def F(p) { A(p): }; entry F(1):`,
			wantErr:  eval.ErrCycle,
			expectVM: "A",
		},
		{
			name:     "slot_shortcircuit_and_false",
			src:      `def A(p) { using false && x -> x; x }; def F(p) { A(p): }; entry F(1):`,
			wantVal:  "false",
			expectVM: "A",
		},
		{
			name:     "slot_cycle_or_false",
			src:      `def A(p) { using false || x -> x; x }; def F(p) { A(p): }; entry F(1):`,
			wantErr:  eval.ErrCycle,
			expectVM: "A",
		},
		{
			name:     "slot_shortcircuit_or_true",
			src:      `def A(p) { using true || x -> x; x }; def F(p) { A(p): }; entry F(1):`,
			wantVal:  "true",
			expectVM: "A",
		},
		{
			name:     "slot_cycle_indirect",
			src:      `def A(p) { using true && y -> x; using x -> y; x }; def F(p) { A(p): }; entry F(1):`,
			wantErr:  eval.ErrCycle,
			expectVM: "A",
		},
		{
			name:     "slot_unused_cycle_stays_lazy",
			src:      `def A(p) { using true && x -> x; p + 1 }; def F(p) { A(p): }; entry F(41):`,
			wantVal:  "42",
			expectVM: "A",
		},
		{
			name:     "slot_unused_divzero_stays_lazy",
			src:      `def A(p) { using 1 / 0 -> bad; using p * 2 -> ok; p > 0 ? ok : bad }; def F(p) { A(p): }; entry F(21):`,
			wantVal:  "42",
			expectVM: "A",
		},

		// --- Group 02: Zero-arg global singletons & cycle detection ---
		{
			name:     "singleton_nan_sharing",
			src:      `def A { [to_float("NaN"):] }; def F { (A: == A:, A(): == A():, A: == A():) }; entry F:`,
			wantVal:  "(true, true, true)",
			expectVM: "F",
		},
		{
			name:     "nested_singleton_nan_sharing",
			src:      `def M { def A { [to_float("NaN"):] } }; def F { (M.A: == M.A:, M.A(): == M.A():, M.A: == M.A():) }; entry F:`,
			wantVal:  "(true, true, true)",
			expectVM: "F",
		},
		{
			name:     "singleton_cycle_direct_delimited",
			src:      `def A { A: }; entry A:`,
			wantErr:  eval.ErrCycle,
			expectVM: "A",
		},
		{
			name:     "singleton_cycle_direct_tail_call",
			src:      `def A { A(): }; entry A:`,
			wantErr:  eval.ErrCycle,
			expectVM: "A",
		},
		{
			name:     "singleton_cycle_nontail_add",
			src:      `def A { A(): + 1 }; entry A:`,
			wantErr:  eval.ErrCycle,
			expectVM: "A",
		},
		{
			name:     "singleton_cycle_mutual_tail",
			src:      `def A { B(): }; def B { A(): }; entry A:`,
			wantErr:  eval.ErrCycle,
			expectVM: "A",
		},
		{
			name:           "singleton_cycle_via_ref",
			src:            `def A { using A -> r; r(): }; entry A:`,
			wantErr:        eval.ErrCycle,
			expectRetained: "A",
		},

		// --- Group 03: LazySlot field resolution without leaking LazySlot or auto-triggering ---
		{
			name:     "field_slot_in_ternary",
			src:      `def Box(x) { using x -> flag }; def F(b) { b.flag ? 1 : 2 }; entry (F(Box(false)):, F(Box(true)):, F(Box(nil)):, F(Box(0)):)`,
			wantVal:  "(2, 1, 2, 1)",
			expectVM: "F",
		},
		{
			name:     "field_slot_in_arith_eq_typeof_interp",
			src:      `def Box(x) { using x + 1 -> y }; def F(b) { (b.y + 5, b.y == 4, b.y > 3, type_of(b.y):, "v={b.y}") }; entry F(Box(3)):`,
			wantVal:  `(9, true, true, "Int", "v=4")`,
			expectVM: "F",
		},
		{
			name:     "field_slot_divzero_in_ternary",
			src:      `def Box(x) { using 1 / x -> y }; def F(b) { b.y ? 1 : 2 }; entry F(Box(0)):`,
			wantErr:  eval.ErrDivZero,
			expectVM: "F",
		},
		{
			name:     "field_slot_divzero_in_list",
			src:      `def Box(x) { using 1 / x -> y }; def F(b) { list.len([b.y]): }; entry F(Box(0)):`,
			wantErr:  eval.ErrDivZero,
			expectVM: "F",
		},
		{
			name:     "field_slot_divzero_in_tuple",
			src:      `def Box(x) { using 1 / x -> y }; def F(b) { tuple.len((b.y, 1)): }; entry F(Box(0)):`,
			wantErr:  eval.ErrDivZero,
			expectVM: "F",
		},
		{
			name:     "field_slot_divzero_in_call_arg",
			src:      `def Box(x) { using 1 / x -> y }; def K(z) { 7 }; def F(b) { K(b.y): }; entry F(Box(0)):`,
			wantErr:  eval.ErrDivZero,
			expectVM: "F",
		},
		{
			name:     "field_slot_unchosen_branch_stays_lazy",
			src:      `def Box(x) { using 1 / x -> y }; def F(b, c) { c ? 99 : b.y }; entry F(Box(0), true):`,
			wantVal:  "99",
			expectVM: "F",
		},
		{
			name:           "field_slot_unused_local_slot_stays_lazy_retained",
			src:            `def Box(x) { using 1 / x -> y }; def F(b) { using b.y -> z; 42 }; entry F(Box(0)):`,
			wantVal:        "42",
			expectRetained: "F",
		},
		{
			name:     "field_slot_unused_local_slot_stays_lazy_vm",
			src:      `def Box(x) { using 1 / x -> y }; def F(b) { using b.y -> z; 42 }; def Wrap { F(Box(0)): }; entry Wrap:`,
			wantVal:  "42",
			expectVM: "F",
		},
		{
			name:     "field_slot_returns_node_without_auto_trigger",
			src:      `def Boom(x) { 1 / x }; def Box(x) { using Boom(x) -> n }; def F(b) { type_of(b.n): }; entry F(Box(0)):`,
			wantVal:  "Node",
			expectVM: "F",
		},
		{
			name:     "field_slot_chained_alias",
			src:      `def Inner(x) { using x * 3 -> v }; def Outer(i) { using i.v -> w }; def F(o) { o.w + 1 }; entry F(Outer(Inner(7))):`,
			wantVal:  "22",
			expectVM: "F",
		},

		// --- Group 04: Logical && / || / ! Bool normalization & short-circuit ---
		{
			name:     "logical_bool_normalization",
			src:      `def F(a, b) { (a && b, a || b, !a) }; entry (F(true, 2):, F(false, 3):, F(nil, 7):, F(0, 0):, F(true, nil):, F(nil, false):, F("", "x"):)`,
			expectVM: "F",
		},
		{
			name:     "logical_shortcircuit_avoids_errors",
			src:      `def F(x) { (false && (1 / x), nil && (1 / x), true || (1 / x), 0 || (1 / x), "" || (1 / x)) }; entry F(0):`,
			wantVal:  "(false, false, true, true, true)",
			expectVM: "F",
		},

		// --- Group 05: Fixed-width Bytes & IArray bounds (no signed overflow panic) ---
		{
			name:     "bytes_get_u32_le_max_i64",
			src:      `def F { bytes.get_u32_le(bytes.empty:, 9223372036854775807): }; entry F:`,
			wantErr:  eval.ErrOutOfRange,
			expectVM: "F",
		},
		{
			name:     "bytes_get_u16_be_max_i64",
			src:      `def F { bytes.get_u16_be(bytes.from_list([1, 2]):, 9223372036854775807): }; entry F:`,
			wantErr:  eval.ErrOutOfRange,
			expectVM: "F",
		},
		{
			name:     "bytes_get_u64_be_max_i64",
			src:      `def F { bytes.get_u64_be(bytes.from_list([1, 2, 3, 4, 5, 6, 7, 8]):, 9223372036854775806): }; entry F:`,
			wantErr:  eval.ErrOutOfRange,
			expectVM: "F",
		},
		{
			name:     "bytes_starts_with_at_max_i64",
			src:      `def F { (bytes.starts_with_at(bytes.from_str("abc"):, 9223372036854775807, "a"):, bytes.starts_with_at(bytes.from_str("abc"):, -1, "a"):) }; entry F:`,
			wantVal:  "(false, false)",
			expectVM: "F",
		},

		// --- Group 06: Numeric, signed-zero, NaN, shifts, bitwise, auto_memo, persistence ---
		{
			name: "float_signed_zero_and_nan_eq",
			src: `
def sign_bits(f) { float.to_bits(f): }
def eq_nan(f) { (f == f, f != f) }
def F { (sign_bits(0.0):, sign_bits(-0.0):, 0.0 == -0.0, 1 == 1.0, eq_nan(to_float("NaN"):):) }
entry F:
`,
			expectVM: "F",
		},
		{
			name:     "float_nan_compare_error",
			src:      `def cmp_nan(f) { f < 1.0 }; entry cmp_nan(to_float("NaN"):):`,
			wantErr:  eval.ErrCompare,
			expectVM: "cmp_nan",
		},
		{
			name: "bitwise_and_shifts",
			src: `
def F(x) { (x << 0, x << 63, x << 64, x >> 1, x >> 64, x >>> 1, x >>> 64, ~x, x & 255, x | 15, x ^ 7) }
entry (F(1):, F(-1):, F(0x12345678):)
`,
			expectVM: "F",
		},
		{
			name:     "negative_shift_error",
			src:      `def F(s) { 1 << s }; entry F(-1):`,
			wantErr:  eval.ErrNegShift,
			expectVM: "F",
		},
		{
			name: "auto_memo_tail_and_mutual_calls",
			src: `
def fib(n) { n <= 1 ? n : fib(n - 1): + fib(n - 2): }
def step_a(n, acc) { n <= 0 ? acc : step_b(n - 1, acc + n): }
def step_b(n, acc) { n <= 0 ? acc : step_a(n - 1, acc + n * 2): }
def caller(x) { x == 0 ? 0 : step_a(x, 0): }
entry (fib(18):, caller(20):, caller(20):, caller(15):)
`,
			expectVM: "fib",
		},
		{
			name: "auto_memo_distinct_parents",
			src: `
def Maker(k) {
    def add(x) { x + k }
}
def F {
    using Maker(10) -> m1
    using Maker(100) -> m2
    (m1.add(5):, m2.add(5):, m1.add(5):)
}
entry F:
`,
			wantVal:        "(15, 105, 15)",
			expectRetained: "F",
		},
		{
			name: "vm_upslot_growth_and_nested_escape",
			src: `
def sum_rec(n) { n <= 0 ? 0 : n + sum_rec(n - 1): }
def outer(k) {
    using sum_rec(k): -> total
    def inner(x) { total + x }
    inner(9):
}
def chain_escape(x) {
    def mid(y) {
        def leaf(z) { x + y + z }
        leaf
    }
    def bridge(y) { mid(y): }
    bridge(20):
}
def F {
    using chain_escape(100): -> fn
    (outer(80):, fn(5):)
}
entry F:
`,
			wantVal:  "(3249, 125)",
			expectVM: "sum_rec",
		},
		{
			name: "iarray_and_bytes_branching_persistence_retained",
			src: `
def F {
    using iarray.from_list([1, 2, 3]): -> a0
    using iarray.set(a0, 1, 99): -> a1
    using iarray.set(a0, 1, 77): -> a2
    using bytes.push_byte(bytes.empty:, 10): -> b0
    using bytes.push_byte(b0, 20): -> b1
    using bytes.push_byte(b0, 30): -> b2
    (iarray.to_list(a0):, iarray.to_list(a1):, iarray.to_list(a2):, bytes.to_list(b0):, bytes.to_list(b1):, bytes.to_list(b2):)
}
entry F:
`,
			expectRetained: "F",
		},
		{
			name: "iarray_and_bytes_branching_persistence_vm",
			src: `
def Run(seed) {
    using iarray.from_list([seed, 2, 3]): -> a0
    using iarray.set(a0, 1, 99): -> a1
    using iarray.set(a0, 1, 77): -> a2
    using bytes.push_byte(bytes.empty:, 10): -> b0
    using bytes.push_byte(b0, 20): -> b1
    using bytes.push_byte(b0, 30): -> b2
    (iarray.to_list(a0):, iarray.to_list(a1):, iarray.to_list(a2):, bytes.to_list(b0):, bytes.to_list(b1):, bytes.to_list(b2):)
}
def Wrap { Run(1): }
entry Wrap:
`,
			expectVM: "Run",
		},

		// --- Group 07: Task 2 — Strict left-to-right WHNF order & minimized rand_059/100/105 ---
		{
			name:     "eval_order_binary_field_vs_divzero",
			src:      `def B { using 1 % 0 -> bad }; def F(b) { b.bad + 2 / 0 }; entry F(B()):`,
			wantErr:  eval.ErrModZero,
			expectVM: "F",
		},
		{
			name:     "eval_order_binary_field_with_nested_def",
			src:      `def B { using 1 % 0 -> bad }; def F(b) { def D; b.bad + 2 / 0 }; entry F(B()):`,
			wantErr:  eval.ErrModZero,
		},
		{
			name:     "eval_order_call_arg_field_vs_divzero",
			src:      `def B { using 1 % 0 -> bad }; def K(x, y) { x }; def F(b) { K(b.bad, 2 / 0): }; entry F(B()):`,
			wantErr:  eval.ErrModZero,
			expectVM: "F",
		},
		{
			name:     "eval_order_call_arg_slot_vs_divzero_vm",
			src:      `def B { using 1 % 0 -> bad }; def K(x, y) { x }; def F(b) { using b.bad -> x; K(x, 2 / 0): }; def Wrap { F(B()): }; entry Wrap:`,
			wantErr:  eval.ErrModZero,
			expectVM: "F",
		},
		{
			name:           "eval_order_call_arg_slot_vs_divzero_retained",
			src:            `def B { using 1 % 0 -> bad }; def K(x, y) { x }; def F(b) { using b.bad -> x; K(x, 2 / 0): }; entry F(B()):`,
			wantErr:        eval.ErrModZero,
			expectRetained: "F",
		},
		{
			name:     "eval_order_call_callee_before_args",
			src:      `def B { using 1 % 0 -> bad }; def F(b) { b.bad(2 / 0): }; entry F(B()):`,
			wantErr:  eval.ErrModZero,
			expectVM: "F",
		},
		{
			name:    "eval_order_named_args_left_to_right",
			src:     `def B { using 1 % 0 -> bad }; def K(x, y) { x + y }; def F(b) { K(y = b.bad, x = 2 / 0): }; entry F(B()):`,
			wantErr: eval.ErrModZero,
		},
		{
			name:     "eval_order_builtin_args_left_to_right",
			src:      `def B { using 1 % 0 -> bad }; def F(b) { bytes.get_u32_le(b.bad, 2 / 0): }; entry F(B()):`,
			wantErr:  eval.ErrModZero,
			expectVM: "F",
		},
		{
			name:     "eval_order_list_literal_left_to_right",
			src:      `def B { using 1 % 0 -> bad }; def F(b) { [b.bad, 2 / 0] }; entry F(B()):`,
			wantErr:  eval.ErrModZero,
			expectVM: "F",
		},
		{
			name:     "eval_order_tuple_literal_left_to_right",
			src:      `def B { using 1 % 0 -> bad }; def F(b) { (b.bad, 2 / 0) }; entry F(B()):`,
			wantErr:  eval.ErrModZero,
			expectVM: "F",
		},
		{
			name:     "eval_order_interp_str_left_to_right",
			src:      `def B { using 1 % 0 -> bad }; def F(b) { "{b.bad}-{2 / 0}" }; entry F(B()):`,
			wantErr:  eval.ErrModZero,
			expectVM: "F",
		},
		{
			name:    "eval_order_pipe_left_before_dynamic_callee",
			src:     `def B { using 1 % 0 -> bad }; def F(b) { b.bad |> (2 / 0)(1 / 0) }; entry F(B()):`,
			wantErr: eval.ErrModZero,
		},
		{
			name:    "eval_order_pipe_callee_before_rest_args",
			src:     `def B { using 1 % 0 -> bad }; def F(b) { 1 |> b.bad(2 / 0) }; entry F(B()):`,
			wantErr: eval.ErrModZero,
		},
		{
			name:     "eval_order_slot_vs_divzero_vm",
			src:      `def F(p) { using 1 % 0 -> v; v + 1 / 0 }; def W { F(1): }; entry W:`,
			wantErr:  eval.ErrModZero,
			expectVM: "F",
		},
		{
			name:           "eval_order_slot_vs_divzero_retained",
			src:            `def F(p) { using 1 % 0 -> v; v + 1 / 0 }; entry F(1):`,
			wantErr:        eval.ErrModZero,
			expectRetained: "F",
		},
		{
			name:     "eval_order_cycle_alias_left_of_divzero",
			src:      `def B { using y -> x; using x -> y }; def F(b) { b.x + 1 / 0 }; entry F(B()):`,
			wantErr:  eval.ErrCycle,
			expectVM: "F",
		},
		{
			name:     "eval_order_undef_self_left_of_divzero",
			src:      `def B { using x -> x }; def F(b) { b.x + 1 / 0 }; entry F(B()):`,
			wantErr:  eval.ErrUndefined,
			expectVM: "F",
		},
		{
			name:     "eval_order_shortcircuit_and_lazy_preserved",
			src:      `def B { using 1 % 0 -> bad }; def F(b) { (false && b.bad, true || b.bad, true ? 7 : b.bad) }; entry F(B()):`,
			wantVal:  "(false, true, 7)",
			expectVM: "F",
		},
		{
			name: "eval_order_guard_priority_preserved",
			src: `
def A {
    using 1 -> (1 / 0) ? x
    using 2 -> true ? x
    using 3 -> true ? x
    x
}
entry A:
`,
			wantErr: eval.ErrGuardConflict,
		},
		// Minimized standalone regressions from rand_059, rand_100, rand_105:
		{
			name: "rand_059_minimized_vm",
			src: `
def Target(b) {
    using (s2 + nil) -> s1
    using bytes.get_u32_le(bytes.from_list([1, 2, 3, 4]):, 30): -> s2
    s1 < ((b - 1) && (0.0 + ""))
}
def Wrap { Target(nil): }
entry Wrap:
`,
			wantErr:  eval.ErrOutOfRange,
			expectVM: "Target",
		},
		{
			name: "rand_100_minimized_vm",
			src: `
def Box(x) { using x -> v }
def Target(bx) {
    using iarray.get(iarray.from_list([10, 20, 30]):, 7): -> s1
    using 2 -> s2
    s1 % ((7 >= 64) << (s2 | bx.v))
}
def Wrap { Target(Box("x")): }
entry Wrap:
`,
			wantErr:  eval.ErrOutOfRange,
			expectVM: "Target",
		},
		{
			name: "rand_105_minimized_vm",
			src: `
def Box(x) {
    using x -> v
    using x == 0 ? false : x -> flag
}
def Target(a, c, bx) {
    using ((c <= a) && (bx.v >>> bx.flag)) -> s1
    using (1 % 0) -> s2
    iarray.get(iarray.from_list([10, 20, 30]):, tuple.first((s2, (false > s1))):):
}
def Wrap { Target(1, -0.0, Box(-0.0)): }
entry Wrap:
`,
			wantErr:  eval.ErrModZero,
			expectVM: "Target",
		},
		{
			name: "rand_105_exact_vm",
			src: `
def Box(x) {
    using x -> v
    using x == 0 ? false : x -> flag
}
def H(p, q) {
    using p -> u
    u ? q : p
}
def Target(a, b, c, bx) {
    using ((c <= a) && (bx.v >>> bx.flag)) -> s1
    using ((!16) % H(bx.v, bx.v):) -> s2
    iarray.get(iarray.from_list([10, 20, 30]):, tuple.first((s2, (false > s1))):):
}
def Wrap { Target(1, true, -0.0, Box(-0.0)): }
entry Wrap:
`,
			wantErr:    eval.ErrType,
			wantErrSub: "operator %",
			expectVM:   "Target",
		},
		{
			name:     "vm_builtin_err_iarray_get_bad_index_type",
			src:      `def F { iarray.get(iarray.from_list([1]):, true): }; entry F:`,
			wantErr:  eval.ErrType,
			expectVM: "F",
		},
		{
			name:     "vm_builtin_err_bytes_get_u32_bad_offset_type",
			src:      `def F { bytes.get_u32_le(bytes.from_list([1, 2, 3, 4]):, "x"): }; entry F:`,
			wantErr:  eval.ErrType,
			expectVM: "F",
		},
		{
			name:     "vm_builtin_err_bytes_push_byte_range",
			src:      `def F { bytes.push_byte(bytes.empty:, 300): }; entry F:`,
			wantErr:  eval.ErrOutOfRange,
			expectVM: "F",
		},
		{
			name:     "vm_builtin_err_bits_rotl32_type",
			src:      `def F { bits.rotl32("x", 1): }; entry F:`,
			wantErr:  eval.ErrType,
			expectVM: "F",
		},

		// --- Group 08: Task 3 — Unified same-name `using` lexical binding ---
		{
			name:           "same_name_using_ident_top",
			src:            `def F(x) { x + 1 }; def A { using F -> F; F(2): }; entry A:`,
			wantVal:        "3",
			expectRetained: "A",
		},
		{
			name:           "same_name_using_call_top",
			src:            `def F(x) { x + 1 }; def A { using F(2) -> F; F: }; entry A:`,
			wantVal:        "3",
			expectRetained: "A",
		},
		{
			name:           "same_name_using_call_parens",
			src:            `def F(x) { x + 1 }; def A { using (F(2)) -> F; F: }; entry A:`,
			wantVal:        "3",
			expectRetained: "A",
		},
		{
			name:     "same_name_using_call_vm",
			src:      `def F(x) { x + 1 }; def A(x) { using F(x) -> F; F: }; def W { A(2): }; entry W:`,
			wantVal:  "3",
			expectVM: "A",
		},
		{
			name:           "same_name_using_call_trigger_retained",
			src:            `def F(x) { x + 1 }; def A { using F(2): -> F; F }; entry A:`,
			wantVal:        "3",
			expectRetained: "A",
		},
		{
			name:     "same_name_using_call_trigger_vm",
			src:      `def F(x) { x + 1 }; def A(x) { using F(x): -> F; F }; def W { A(2): }; entry W:`,
			wantVal:  "3",
			expectVM: "A",
		},
		{
			name:           "same_name_using_ident_trigger_retained",
			src:            `def F { 42 }; def A { using F: -> F; F }; entry A:`,
			wantVal:        "42",
			expectRetained: "A",
		},
		{
			name:     "same_name_using_ident_trigger_vm",
			src:      `def F { 42 }; def A(p) { using F: -> F; F + p }; def W { A(1): }; entry W:`,
			wantVal:  "43",
			expectVM: "A",
		},
		{
			name:    "same_name_using_nested_def",
			src:     `def A { def F(x) { x + 1 }; def W { using F(2) -> F; F: }; W: }; entry A:`,
			wantVal: "3",
		},
		{
			name:     "same_name_using_builtin_node",
			src:      `def A(xs) { using len(xs) -> len; len: }; def W { A([1, 2, 3]): }; entry W:`,
			wantVal:  "3",
			expectVM: "A",
		},
		{
			name:     "same_name_using_builtin_trigger",
			src:      `def A(xs) { using len(xs): -> len; len }; def W { A([1, 2, 3]): }; entry W:`,
			wantVal:  "3",
			expectVM: "A",
		},
		{
			name:    "same_name_using_default_param",
			src:     `def F(x = 2) { x + 1 }; def A { using F() -> F; F: }; entry A:`,
			wantVal: "3",
		},
		{
			name:    "same_name_using_named_arg",
			src:     `def F(x) { x + 1 }; def A { using F(x = 2) -> F; F: }; entry A:`,
			wantVal: "3",
		},
		{
			name:           "same_name_using_recursive_node_retained",
			src:            `def S(n) { using S(n - 1) -> S; n == 0 ? 0 : n + S: }; entry S(5):`,
			wantVal:        "15",
			expectRetained: "S",
		},
		{
			name:     "same_name_using_recursive_node_vm",
			src:      `def S(n) { using S(n - 1) -> S; n == 0 ? 0 : n + S: }; def W { S(5): }; entry W:`,
			wantVal:  "15",
			expectVM: "S",
		},
		{
			name:     "same_name_using_recursive_trigger_retained",
			src:      `def S(n) { using S(n - 1): -> S; n == 0 ? 0 : n + S }; entry S(5):`,
			wantVal:  "15",
			expectVM: "S", // entry S(5) runs retained in IR (IR=1), inner S(4)..S(0) calls run transient in VM (VM=5)
		},
		{
			name:     "same_name_using_recursive_trigger_vm",
			src:      `def S(n) { using S(n - 1): -> S; n == 0 ? 0 : n + S }; def W { S(5): }; entry W:`,
			wantVal:  "15",
			expectVM: "S",
		},
		{
			name:    "same_name_using_nested_recursive",
			src:     `def M { def S(n) { using S(n - 1) -> S; n == 0 ? 0 : n + S: } }; entry M.S(6):`,
			wantVal: "21",
		},
		{
			name:     "same_name_using_arg_still_cycles",
			src:      `def S(x) { using S(S) -> S; S }; def W { S(1): }; entry W:`,
			wantErr:  eval.ErrCycle,
			expectVM: "S",
		},
		{
			name:     "same_name_using_compound_still_cycles",
			src:      `def A(p) { using 1 + x -> x; x }; def W { A(1): }; entry W:`,
			wantErr:  eval.ErrCycle,
			expectVM: "A",
		},
		{
			name:    "same_name_using_undef_no_outer",
			src:     `def B { using x -> x; x }; entry B:`,
			wantErr: eval.ErrUndefined,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tr := assertAllModesMatch(t, tc.name, tc.src)
			if tc.wantErr != eval.ErrNone {
				if tr.vm.err == nil {
					t.Errorf("%s: expected error code %q, got value %v", tc.name, tc.wantErr, tr.vm.val)
				} else if got := eval.ErrorCode(tr.vm.err); got != tc.wantErr {
					t.Errorf("%s: expected error code %q, got %q (%v)", tc.name, tc.wantErr, got, tr.vm.err)
				}
				if tc.wantErrSub != "" {
					for _, pair := range []struct {
						mode string
						err  error
					}{{"VM", tr.vm.err}, {"IR", tr.ir.err}, {"AST", tr.ast.err}} {
						if pair.err == nil || !strings.Contains(pair.err.Error(), tc.wantErrSub) {
							t.Errorf("%s [%s]: expected error containing %q, got %v", tc.name, pair.mode, tc.wantErrSub, pair.err)
						}
					}
				}
			} else {
				if tr.vm.err != nil {
					t.Errorf("%s: unexpected error: %v", tc.name, tr.vm.err)
				} else if tc.wantVal != "" && tr.vm.val.Display() != tc.wantVal {
					t.Errorf("%s: expected value %q, got %q", tc.name, tc.wantVal, tr.vm.val.Display())
				}
			}
			if tc.expectVM != "" {
				assertDefEnteredVM(t, tc.name, tr, tc.expectVM)
			}
			if tc.expectRetained != "" {
				assertDefRetainedInIR(t, tc.name, tr, tc.expectRetained)
			}
		})
	}
}

// TestVMDifferentialRandom generates 300 deterministic random Pure Soli programs (seed 20261215)
// and verifies VM === IR === AST along BOTH:
//   1. Direct retained-node entry (`entry Target(...):`) covering retained slot sharing;
//   2. Wrapped transient entry (`def Wrap { Target(...): }\nentry Wrap:`) covering VM bytecode execution.
// Execution-path counters assert that every VM-eligible wrapped Target genuinely enters VM bytecode,
// and record VM compilation fallback reasons separately for non-VM-eligible targets.
func TestVMDifferentialRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(20261215))

	atoms := []string{
		"a", "b", "c", "s1", "s2", "bx.v", "bx.flag",
		"0", "1", "-1", "2", "7", "16", "64", "9223372036854775807",
		"0.0", "-0.0", "1.5", `to_float("NaN"):`,
		"true", "false", "nil", `"hi"`, `""`,
	}

	var genExpr func(depth int) string
	genExpr = func(depth int) string {
		if depth <= 0 {
			return atoms[rng.Intn(len(atoms))]
		}
		switch rng.Intn(16) {
		case 0, 1, 2:
			return atoms[rng.Intn(len(atoms))]
		case 3:
			op := []string{"+", "-", "*", "/", "%"}[rng.Intn(5)]
			return fmt.Sprintf("(%s %s %s)", genExpr(depth-1), op, genExpr(depth-1))
		case 4:
			op := []string{"&", "|", "^", "<<", ">>", ">>>"}[rng.Intn(6)]
			return fmt.Sprintf("(%s %s %s)", genExpr(depth-1), op, genExpr(depth-1))
		case 5:
			op := []string{"==", "!=", "<", "<=", ">", ">="}[rng.Intn(6)]
			return fmt.Sprintf("(%s %s %s)", genExpr(depth-1), op, genExpr(depth-1))
		case 6:
			op := []string{"&&", "||"}[rng.Intn(2)]
			return fmt.Sprintf("(%s %s %s)", genExpr(depth-1), op, genExpr(depth-1))
		case 7:
			return fmt.Sprintf("(%s ? %s : %s)", genExpr(depth-1), genExpr(depth-1), genExpr(depth-1))
		case 8:
			op := []string{"!", "-", "~"}[rng.Intn(3)]
			return fmt.Sprintf("(%s%s)", op, genExpr(depth-1))
		case 9:
			return fmt.Sprintf("type_of(%s):", genExpr(depth-1))
		case 10:
			return fmt.Sprintf("list.len([%s, %s]):", genExpr(depth-1), genExpr(depth-1))
		case 11:
			return fmt.Sprintf("tuple.first((%s, %s)):", genExpr(depth-1), genExpr(depth-1))
		case 12:
			return fmt.Sprintf("H(%s, %s):", genExpr(depth-1), genExpr(depth-1))
		case 13:
			return fmt.Sprintf("bytes.get_u32_le(bytes.from_list([1, 2, 3, 4]):, %s):", genExpr(depth-1))
		case 14:
			return fmt.Sprintf("iarray.get(iarray.from_list([10, 20, 30]):, %s):", genExpr(depth-1))
		default:
			return fmt.Sprintf("(%s)", genExpr(depth-1))
		}
	}

	argPool := []string{"0", "1", "-2", "3", "false", "true", "nil", "1.5", "-0.0", `"x"`}

	const total = 300
	var (
		directTargetVM   int
		directTargetIR   int
		wrappedEligible  int
		wrappedTargetVM  int
		wrappedTargetIR  int
		wrappedTotalExec int64
		directOK         int
		directErr        int
		wrappedOK        int
		wrappedErr       int
		fallbackReasons  = make(map[string]int)
		errCodeCounts    = make(map[eval.ErrCode]int)
	)

	for i := 0; i < total; i++ {
		s1Expr := genExpr(2)
		s2Expr := genExpr(2)
		bodyExpr := genExpr(3)
		aVal := argPool[rng.Intn(len(argPool))]
		bVal := argPool[rng.Intn(len(argPool))]
		cVal := argPool[rng.Intn(len(argPool))]
		bxVal := argPool[rng.Intn(len(argPool))]

		defs := fmt.Sprintf(`
def Box(x) {
    using x -> v
    using x == 0 ? false : x -> flag
}
def H(p, q) {
    using p -> u
    u ? q : p
}
def Target(a, b, c, bx) {
    using %s -> s1
    using %s -> s2
    %s
}
`, s1Expr, s2Expr, bodyExpr)

		// 1. Direct retained-node entry
		directSrc := defs + fmt.Sprintf("entry Target(%s, %s, %s, Box(%s)):\n", aVal, bVal, cVal, bxVal)
		trDirect := assertAllModesMatch(t, fmt.Sprintf("rand_%03d_direct", i), directSrc)
		if trDirect.vm.err == nil {
			directOK++
		} else {
			directErr++
		}
		dc := trDirect.vm.counts["Target"]
		if dc.VM > 0 {
			directTargetVM++
		}
		if dc.IR > 0 {
			directTargetIR++
		}
		if dc.VM != 0 || dc.IR == 0 {
			t.Errorf("rand_%03d_direct: retained Target with 2 slots must run in IR (not VM); got counts=%+v", i, dc)
		}

		// 2. Wrapped transient-node entry (exercises VM bytecode path)
		wrappedSrc := defs + fmt.Sprintf("def Wrap { Target(%s, %s, %s, Box(%s)): }\nentry Wrap:\n", aVal, bVal, cVal, bxVal)
		trWrapped := assertAllModesMatch(t, fmt.Sprintf("rand_%03d_wrapped", i), wrappedSrc)
		if trWrapped.vm.err == nil {
			wrappedOK++
		} else {
			wrappedErr++
			errCodeCounts[eval.ErrorCode(trWrapped.vm.err)]++
		}
		// Direct and wrapped must also produce the exact same observable result!
		if (trDirect.vm.err == nil) != (trWrapped.vm.err == nil) {
			t.Errorf("rand_%03d: direct vs wrapped error mismatch: direct=%v wrapped=%v", i, trDirect.vm.err, trWrapped.vm.err)
		} else if trDirect.vm.err != nil {
			if eval.ErrorCode(trDirect.vm.err) != eval.ErrorCode(trWrapped.vm.err) {
				t.Errorf("rand_%03d: direct vs wrapped error code mismatch: %q vs %q", i, eval.ErrorCode(trDirect.vm.err), eval.ErrorCode(trWrapped.vm.err))
			}
		} else if ok, why := strictValuesMatch(trDirect.vm.val, trWrapped.vm.val); !ok {
			t.Errorf("rand_%03d: direct vs wrapped value mismatch: %s", i, why)
		}

		reason := trWrapped.vm.rt.VMFallbackReason("Target")
		wc := trWrapped.vm.counts["Target"]
		if reason == "" {
			wrappedEligible++
			if wc.VM == 0 {
				t.Errorf("rand_%03d_wrapped: VM-eligible Target did not execute in VM; counts=%+v\nsource:\n%s", i, wc, wrappedSrc)
			} else {
				wrappedTargetVM++
				wrappedTotalExec += wc.VM
			}
		} else {
			fallbackReasons[reason]++
			if wc.IR > 0 {
				wrappedTargetIR++
			} else {
				t.Errorf("rand_%03d_wrapped: non-VM Target (%s) did not execute in IR; counts=%+v", i, reason, wc)
			}
		}
	}

	if directTargetIR != total || directTargetVM != 0 {
		t.Errorf("direct retained path coverage unexpected: IR=%d/%d, VM=%d (expected IR=%d, VM=0)", directTargetIR, total, directTargetVM, total)
	}
	if wrappedTargetVM != wrappedEligible || wrappedTargetVM < 290 {
		t.Errorf("wrapped VM path coverage unexpected: VM=%d, eligible=%d, IR_fallback=%d (expected VM==eligible >= 290)", wrappedTargetVM, wrappedEligible, wrappedTargetIR)
	}

	var fbParts []string
	for k, v := range fallbackReasons {
		fbParts = append(fbParts, fmt.Sprintf("%s=%d", k, v))
	}
	sort.Strings(fbParts)
	var ecParts []string
	for k, v := range errCodeCounts {
		ecParts = append(ecParts, fmt.Sprintf("%s=%d", k, v))
	}
	sort.Strings(ecParts)
	t.Logf("TestVMDifferentialRandom (seed=20261215, N=%d):", total)
	t.Logf("  Direct retained path : Target VM=%d, IR=%d (ok=%d, err=%d)", directTargetVM, directTargetIR, directOK, directErr)
	t.Logf("  Wrapped transient    : eligible=%d, Target VM=%d (entries=%d), IR_fallback=%d (ok=%d, err=%d)", wrappedEligible, wrappedTargetVM, wrappedTotalExec, wrappedTargetIR, wrappedOK, wrappedErr)
	t.Logf("  VM fallback reasons  : [%s]", strings.Join(fbParts, ", "))
	t.Logf("  Error code breakdown : [%s]", strings.Join(ecParts, ", "))
}
