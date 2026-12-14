package eval_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
)

func TestRemovedKeywordsAndImpureSyntaxRejected(t *testing.T) {
	badPrograms := []struct {
		name string
		src  string
	}{
		{"effect decl", `effect Fail { fn fail(msg) }`},
		{"effect def", `effect[IO] def main(using io;) { : { 0 } }`},
		{"state decl", `def main { state x = 1; : { x } }`},
		{"let stmt", `def main { : { let x = 1; x } }`},
		{"return stmt", `def main { : { return 1 } }`},
		{"assign stmt", `def main { : { x = 1 } }`},
		{"perform expr", `def main { : { perform IO:read() } }`},
		{"handle expr", `def main { : { handle { 1 } with { Fail:fail(m) -> 0 } } }`},
		{"run_st expr", `def main { : { run_st { 1 } } }`},
		{"if else syntax removed", `def main { if true { 1 } else { 2 } }`},
		{"if without else", `def main { if true { 1 } }`},
		{"empty brace block", `def main { : {} }`},
		{"multi expr brace block", `def main { : { 1; 2 } }`},
	}
	for _, tc := range badPrograms {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parser.Parse(tc.src); err == nil {
				t.Fatalf("expected parse failure for %s, got nil", tc.name)
			}
		})
	}
}

func TestPersistentVector100kAndStructuralSharing(t *testing.T) {
	// Direct Go unit test covering 100k pushes, random sets, pops, immutability, and list_filled.
	v := eval.EmptyListVal()
	const N = 100000
	for i := 0; i < N; i++ {
		v = v.Push(eval.IntVal{V: int64(i)})
	}
	if v.Len() != N {
		t.Fatalf("Len() = %d, want %d", v.Len(), N)
	}
	for i := 0; i < N; i += 137 {
		if got := v.Get(i); !got.Equal(eval.IntVal{V: int64(i)}) {
			t.Fatalf("Get(%d) = %s, want %d", i, got.Display(), i)
		}
	}

	// Persistent Set preserves old version untouched
	v2 := v.Set(12345, eval.IntVal{V: -999})
	v2 = v2.Set(99999, eval.IntVal{V: -888})
	if !v.Get(12345).Equal(eval.IntVal{V: 12345}) || !v.Get(99999).Equal(eval.IntVal{V: 99999}) {
		t.Fatalf("original persistent List was mutated by Set")
	}
	if !v2.Get(12345).Equal(eval.IntVal{V: -999}) || !v2.Get(99999).Equal(eval.IntVal{V: -888}) {
		t.Fatalf("updated persistent List missed Set values")
	}

	// Pop down across tree boundary (17 -> 16 -> 0 on a 40-elem list)
	p := eval.EmptyListVal()
	for i := 0; i < 40; i++ {
		p = p.Push(eval.IntVal{V: int64(i)})
	}
	snap40 := p
	for i := 39; i >= 0; i-- {
		if got := p.Get(p.Len() - 1); !got.Equal(eval.IntVal{V: int64(i)}) {
			t.Fatalf("before Pop: last=%s, want %d", got.Display(), i)
		}
		p = p.Pop()
		if p.Len() != i {
			t.Fatalf("after Pop: Len=%d, want %d", p.Len(), i)
		}
	}
	if snap40.Len() != 40 || !snap40.Get(39).Equal(eval.IntVal{V: 39}) {
		t.Fatalf("snap40 mutated after pops")
	}

	// list_filled structural sharing + Set isolation (131072 slots)
	filled := eval.NewFilledListVal(131072, eval.NilVal{})
	if filled.Len() != 131072 {
		t.Fatalf("filled Len = %d, want 131072", filled.Len())
	}
	updated := filled.Set(50000, eval.IntVal{V: 77})
	updated = updated.Set(131071, eval.IntVal{V: 88})
	if !filled.Get(50000).Equal(eval.NilVal{}) || !filled.Get(131071).Equal(eval.NilVal{}) {
		t.Fatalf("canonical shared filled nodes mutated on Set!")
	}
	if !updated.Get(50000).Equal(eval.IntVal{V: 77}) || !updated.Get(131071).Equal(eval.IntVal{V: 88}) || !updated.Get(50001).Equal(eval.NilVal{}) {
		t.Fatalf("updated filled List mismatch")
	}

	// Soli syntax integration: list.filled, list.set, list.pop
	src := `
def Out(orig500, b500, blast, clen, clast)
def main(
    using list.filled(1000, 0): -> a;
    using a |> list.set(500, 42) |> list.set(-1, 99) -> b;
    using list.pop(b): -> c;
) {
    Out(
            orig500 = list.get(a, 500):,
            b500 = list.get(b, 500):,
            blast = list.last(b):,
            clen = list.len(c):,
            clast = list.last(c):
        )
}
entry main():
`
	_, _, val := runSource(t, src, "")
	node := val.(*eval.NodeInstance)
	fieldStr := func(k string) string {
		v, ok := node.Field(k)
		if !ok {
			t.Fatalf("missing field %q", k)
		}
		return v.Display()
	}
	if fieldStr("orig500") != "0" ||
		fieldStr("b500") != "42" ||
		fieldStr("blast") != "99" ||
		fieldStr("clen") != "999" ||
		fieldStr("clast") != "0" {
		t.Fatalf("unexpected list_filled/set/pop node: %s", node.Display())
	}
}

func TestRopeBytesDeepConcatAndStreaming(t *testing.T) {
	// Build 50k left-skewed and right-skewed ropes; verify iterative flatten & WriteTo don't overflow stack.
	rLeft := eval.EmptyBytesVal()
	rRight := eval.EmptyBytesVal()
	var wantBuf bytes.Buffer
	for i := 0; i < 50000; i++ {
		piece := []byte{byte('A' + (i % 26))}
		bv := eval.NewBytesVal(piece)
		rLeft = eval.ConcatBytes(rLeft, bv)
		rRight = eval.ConcatBytes(bv, rRight)
		wantBuf.Write(piece)
	}
	want := wantBuf.Bytes()
	if rLeft.Len() != len(want) {
		t.Fatalf("rLeft.Len = %d, want %d", rLeft.Len(), len(want))
	}
	var streamed bytes.Buffer
	if _, err := rLeft.WriteTo(&streamed); err != nil {
		t.Fatalf("WriteTo error: %v", err)
	}
	if !bytes.Equal(streamed.Bytes(), want) {
		t.Fatalf("WriteTo mismatch")
	}
	if !bytes.Equal(rLeft.Bytes(), want) {
		t.Fatalf("Bytes() flatten mismatch")
	}
	if rRight.Len() != len(want) || len(rRight.Bytes()) != len(want) {
		t.Fatalf("rRight flatten len mismatch")
	}
}

func TestPureTCO200kTopAndNestedDef(t *testing.T) {
	src := `
def def_loop(i, acc) {
    i <= 0 ? acc : def_loop(i - 1, acc + 1):
}

def fn_mod {
    def go(i, acc) {
        i <= 0 ? acc : go(i - 1, acc + 2):
    }
}

def main {
    (def_loop(200000, 0):, fn_mod.go(200000, 0):)
}
entry main():
`
	_, rt, val := runSource(t, src, "")
	if val.Display() != "(200000, 400000)" {
		t.Fatalf("got %s, want (200000, 400000)", val.Display())
	}
	if len(rt.Memo) > 10 {
		t.Fatalf("unbounded memo retention during TCO: len=%d", len(rt.Memo))
	}
}

func TestDialoguePureInspectionWithoutRunningIO(t *testing.T) {
	// Pure Soli unit testing advantage: inspect the emitted Dialogue command Node directly without executing I/O!
	src := `
def greeter(name) {
    host.write_stdout("hi {name}\n", host.done_val("ok"):)
}

def Inspected(is_write, cmd_data, next_is_done, next_val)

def inspect(using greeter("Soli"): -> cmd;) {
    Inspected(
            is_write = is(cmd, host.write_stdout):,
            cmd_data = cmd.data,
            next_is_done = is(cmd.then, host.done):,
            next_val = cmd.then.value
        )
}

entry prod greeter("pure"):
entry test inspect():
`
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatalf("check: %v", err)
	}

	rtTest := eval.New(prog)
	var testOut bytes.Buffer
	rtTest.Stdout = &testOut
	ival, err := rtTest.RunEntry("test")
	if err != nil {
		t.Fatalf("RunEntry(test) error: %v", err)
	}
	if testOut.Len() != 0 {
		t.Fatalf("expected 0 stdout during pure command inspection, got %q", testOut.String())
	}
	node := ival.(*eval.NodeInstance)
	getF := func(k string) string {
		v, ok := node.Field(k)
		if !ok {
			t.Fatalf("missing field %q", k)
		}
		return v.Display()
	}
	if getF("is_write") != "true" ||
		getF("cmd_data") != "hi Soli\n" ||
		getF("next_is_done") != "true" ||
		getF("next_val") != "ok" {
		t.Fatalf("unexpected inspected command: %s", node.Display())
	}

	rt := eval.New(prog)
	var out bytes.Buffer
	rt.Stdout = &out
	val, err := rt.RunEntry("prod")
	if err != nil {
		t.Fatalf("RunEntry error: %v", err)
	}
	if out.String() != "hi pure\n" || val.Display() != "ok" {
		t.Fatalf("got out=%q val=%s", out.String(), val.Display())
	}

	// Direct command chaining (host.write_stderr(..., host.exit(2)))
	failSrc := `entry host.write_stderr("fatal: {1 + 1}\n", host.exit(3))`
	fprog, err := parser.Parse(failSrc)
	if err != nil {
		t.Fatalf("parse failSrc: %v", err)
	}
	frt := eval.New(fprog)
	var ferr bytes.Buffer
	frt.Stderr = &ferr
	_, err = frt.RunEntry("")
	var ex *eval.ExitError
	if !errors.As(err, &ex) || ex.Code != 3 {
		t.Fatalf("expected ExitError(3), got %v", err)
	}
	if ferr.String() != "fatal: 2\n" {
		t.Fatalf("stderr = %q, want %q", ferr.String(), "fatal: 2\n")
	}
}

func TestDialogueChunkedStdinToStdout(t *testing.T) {
	src := `
def loop(total) {
    def on_chunk(chunk) {
        bytes.len(chunk): == 0
            ? host.flush(host.done_val(total):)
            : host.write_stdout(chunk, loop(total + bytes.len(chunk):))
    }

    host.read_stdin(17, on_chunk)
}

entry loop(0):
`
	payload := strings.Repeat("hello-dialogue-", 500)
	stdout, _, _, val, err := runWithConfig(t, src, "", func(rt *eval.Runtime) {
		rt.Stdin = strings.NewReader(payload)
	})
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	if stdout != payload {
		t.Fatalf("stdout len=%d, want %d", len(stdout), len(payload))
	}
	if val.Display() != fmt.Sprintf("%d", len(payload)) {
		t.Fatalf("total = %s, want %d", val.Display(), len(payload))
	}
}

func TestNestedDefInEphemeralParentDoesNotLeakMemo(t *testing.T) {
	src := `
def step(i, acc) {
    def cont {
        i <= 0 ? acc : step(i - 1, acc + 1):
    }
    cont:
}

entry step(2000, 0):
`
	_, rt, val := runSource(t, src, "")
	if val.Display() != "2000" {
		t.Fatalf("got %s, want 2000", val.Display())
	}
	if len(rt.Memo) >= 20 {
		t.Fatalf("nested def in ephemeral parent leaked into rt.Memo: len=%d", len(rt.Memo))
	}
}

func TestUsingChainsConditionalAndTernarySemantics(t *testing.T) {
	// 1) `using a -> cond?b` + `using b -> c` ("will wait b created")
	src1 := `
def flow(flag, x) {
    using x * 2 -> a
    using a -> flag ? b
    using b -> c
    flag ? c + 1 : -1
}
entry (flow(true, 20):, flow(false, 20):)
`
	_, _, v1 := runSource(t, src1, "")
	if v1.Display() != "(41, -1)" {
		t.Fatalf("flow mismatch: got %s, want (41, -1)", v1.Display())
	}

	// Verify forcing uncreated target when guard is false raises clear error
	badSrc1 := `
def bad(flag, x) {
    using x * 2 -> a
    using a -> flag ? b
    using b -> c
    c + 1
}
entry bad(false, 5):
`
	prog1, err := parser.Parse(badSrc1)
	if err != nil {
		t.Fatalf("parse badSrc1: %v", err)
	}
	if err := checker.Check(prog1); err != nil {
		t.Fatalf("check badSrc1: %v", err)
	}
	if _, err := eval.New(prog1).RunEntry(""); err == nil || !strings.Contains(err.Error(), "was not created") {
		t.Fatalf("expected not-created error, got %v", err)
	}

	// 2) `using a -> cond?b:c`, `using b -> d`, `using c -> e`
	src2 := `
def route(flag, x) {
    using x + 100 -> a
    using a -> flag ? b : c
    using b -> d
    using c -> e
    flag ? d + 1 : e + 2
}
entry (route(true, 5):, route(false, 5):)
`
	_, _, v2 := runSource(t, src2, "")
	if v2.Display() != "(106, 107)" {
		t.Fatalf("route mismatch: got %s, want (106, 107)", v2.Display())
	}

	// 3) `using cond?a:b -> c`, `using c -> x` (spaceless ternary!)
	src3 := `
def pick(flag, a, b) {
    using flag?a:b -> c
    using c -> x
    x * 10
}
entry (pick(true, 3, 7):, pick(false, 3, 7):)
`
	_, _, v3 := runSource(t, src3, "")
	if v3.Display() != "(30, 70)" {
		t.Fatalf("pick mismatch: got %s, want (30, 70)", v3.Display())
	}

	// 4) Mixed: `using cond1?a:b -> cond2?c:d` + multi-rule guard on same slot
	src4 := `
def mixed(c1, c2, a, b) {
    using c1?a:b -> c2?c:d
    using -999 -> !c2 ? c
    using c2 ? c + 1 : d + 2 -> out
    (c, out)
}
entry (mixed(true, true, 10, 20):, mixed(false, false, 10, 20):)
`
	_, _, v4 := runSource(t, src4, "")
	if v4.Display() != "((10, 11), (-999, 22))" {
		t.Fatalf("mixed mismatch: got %s, want ((10, 11), (-999, 22))", v4.Display())
	}

	// 5) Lazy `using c(b) -> d`: skipped completely when `d` is unused (even if `a` divides by zero);
	//    blocks/stops on uncreated `b` as soon as `c(b)` is constructed because def fields are strictly evaluated!
	src5 := `
def outer(flag, denom) {
    using 100 / denom -> a
    using a -> flag ? b
    def consumer(arg) {
        using arg * 3 -> doubled
        doubled
    }
    using consumer(b) -> d
    flag ? d: : 42
}
entry (outer(true, 4):, outer(false, 0):)
`
	_, _, v5 := runSource(t, src5, "")
	if v5.Display() != "(75, 42)" {
		t.Fatalf("lazy c(b) mismatch: got %s, want (75, 42)", v5.Display())
	}

	// 6) Demanding `d:` when `b` was not created MUST block/fail at `c(b)` field construction (never bypass undef `b`)
	src6 := `
def must_block(flag, denom) {
    using 100 / denom -> a
    using a -> flag ? b
    def worker(p) {
        flag ? p + 1 : 42
    }
    using worker(b) -> d
    d:
}
entry must_block(false, 0):
`
	prog6, err := parser.Parse(src6)
	if err != nil {
		t.Fatalf("parse src6: %v", err)
	}
	if err := checker.Check(prog6); err != nil {
		t.Fatalf("check src6: %v", err)
	}
	if _, err := eval.New(prog6).RunEntry(""); err == nil || !strings.Contains(err.Error(), "was not created") {
		t.Fatalf("expected c(b) construction to block on uncreated b, got %v", err)
	}

	// 6b) Passing an untriggered Node as a field stays unexecuted until triggered via `:`
	src6b := `
def boom_task(x) { 100 / x }
def holder(flag, task) {
    flag ? task: : 99
}
def check_node_field(flag) {
    using boom_task(0) -> t
    using holder(flag, t) -> h
    h:
}
entry check_node_field(false):
`
	_, _, v6b := runSource(t, src6b, "")
	if v6b.Display() != "99" {
		t.Fatalf("untriggered node field got %s, want 99", v6b.Display())
	}

	// 6c) Reject parameterized `:(x)`, `f:(x)`, and bare `using x` without `->`
	for _, bad := range []struct {
		src, want string
	}{
		{`def f { :(x) { x } }; entry f:`, "not supported"},
		{`def f(x) { x }; entry f:(1)`, "does not accept arguments"},
		{`def a { 1 }; def b(using a;) { a: }; entry b:`, "must specify `-> target`"},
	} {
		if _, err := parser.Parse(bad.src); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Fatalf("expected parse error containing %q for %q, got %v", bad.want, bad.src, err)
		}
	}

	// 7) Ternary + `:` trigger disambiguation in expressions
	src7 := `
def box(v) {
    def mul(k) { v * k }
    v + 1
}
def expr_cases(flag) {
    using box(5) -> b1
    using box(9) -> b2
    using flag ? b1.mul(2): : b2.mul(3): -> r1
    using flag ? b1: : b2: -> r2
    using flag ? (b1.mul(4):) : b2.mul(5): -> r3
    (r1, r2, r3)
}
entry (expr_cases(true):, expr_cases(false):)
`
	_, _, v7 := runSource(t, src7, "")
	if v7.Display() != "((10, 6, 20), (27, 10, 45))" {
		t.Fatalf("ternary + colon disambiguation mismatch: got %s, want ((10, 6, 20), (27, 10, 45))", v7.Display())
	}
}

func TestCheckerRejectsConflictingUsingRules(t *testing.T) {
	bad := []string{
		`def f(x) { using x -> a; using x + 1 -> a; a }`,
		`def f(x) { using x -> a; using x + 1 -> x > 0 ? a; a }`,
		`def f(x) { using x -> (a, a); a }`,
	}
	for _, src := range bad {
		prog, err := parser.Parse(src)
		if err != nil {
			t.Fatalf("unexpected parse err on %s: %v", src, err)
		}
		if err := checker.Check(prog); err == nil {
			t.Fatalf("expected checker error for %s, got nil", src)
		}
	}
}

func TestDefUsingInPlaceTailReuse100k(t *testing.T) {
	src := `
def loop(i, acc) {
    using i * 2 -> step
    using i % 2 == 0 -> even
    using step -> even ? chosen
    using step + 1 -> !even ? chosen
    i <= 0 ? acc : loop(i - 1, acc + chosen):
}
entry loop(100000, 0):
`
	_, rt, val := runSource(t, src, "")
	// sum_{i=1..100000} (2*i + (i%2==1 ? 1 : 0)) = 100000*100001 + 50000 = 10000150000
	if val.Display() != "10000150000" {
		t.Fatalf("got %s, want 10000150000", val.Display())
	}
	if len(rt.Memo) > 10 {
		t.Fatalf("memo grew unexpectedly: %d", len(rt.Memo))
	}
}

func TestDefDataConstructorsAndCopyUpdate(t *testing.T) {
	src := `
def Point(x, y = 0)
def Rect(w, h = w) {
    using w * h -> area
    def scale(k) { Rect(w * k, h * k) }
}
def shape {
    def circle(r)
    def unit
}
memo def memo_sum(pt) {
    pt.x + pt.y
}

def main {
    using Point(3, 4) -> p1
    using Point(x = 10) -> p2
    using p1(y = 20) -> p3
    using Rect(5) -> sq
    using sq.scale(2): -> sq2
    using shape.circle(7) -> c
    using shape.unit -> u
    [
            p1.x == 3 && p1.y == 4,
            p2.x == 10 && p2.y == 0,
            p3.x == 3 && p3.y == 20 && p1.y == 4,
            p1 == Point(3, 4) && p1 != p3,
            Point(3, 4) == Point(3.0, 4.0),
            sq.w == 5 && sq.h == 5 && sq.area == 25,
            sq2.area == 100,
            is(c, shape.circle): && !is(c, shape.unit): && is(u, shape.unit): && !is(42, shape.circle):,
            u == shape.unit && u == shape.unit(),
            memo_sum(Point(3, 4)): == 7 && memo_sum(Point(x = 3, y = 4)): == 7,
            list.len(list.distinct([Point(1, 2), Point(1, 2), Point(2, 1)]):): == 2
        ]
}
entry main():
`
	_, rt, val := runSource(t, src, "")
	want := "[true, true, true, true, true, true, true, true, true, true, true]"
	if val.Display() != want {
		t.Fatalf("got %s, want %s", val.Display(), want)
	}
	if rt.Stats.MemoHits < 1 {
		t.Fatalf("expected structural Point key to hit memo_sum cache, MemoHits=%d", rt.Stats.MemoHits)
	}

	// Typo in copy-update or unknown named arg must fail loudly (unlike open maps!)
	badCases := []struct {
		src     string
		wantErr string
	}{
		{`def P(x, y); entry P(1, 2)(z = 3)`, `has no parameter "z"`},
		{`def P(x, y); entry P(1, 2)(3)`, `cannot call Node`},
		{`def P(x, y); entry P(x = 1)`, `missing required parameter "y"`},
		{`def P(x, y); entry P(1, x = 2)`, `specified more than once`},
		{`def P(x, y); entry P(1, 2).z`, `has no field, slot, or nested def "z"`},
	}
	for _, bc := range badCases {
		prog, err := parser.Parse(bc.src)
		if err != nil {
			t.Fatalf("parse %s: %v", bc.src, err)
		}
		if err := checker.Check(prog); err != nil {
			t.Fatalf("check %s: %v", bc.src, err)
		}
		rt := eval.New(prog)
		_, err = rt.RunEntry("")
		if err == nil || !strings.Contains(err.Error(), bc.wantErr) {
			t.Fatalf("src %q: got err %v, want substring %q", bc.src, err, bc.wantErr)
		}
	}
}

func TestInterpInsideTernaryAndStrictDataNoLeak(t *testing.T) {
	// 1) Method calls (`self:tag():`) inside string interpolation inside ternary branches must parse cleanly.
	src1 := `
def fmt {
    def tag(ok) { ok ? "OK" : "ERR" }
    def render(ok, x) {
        ok
            ? "{tag(true):}:{x}"
            : "{tag(false):}:{x}"
    }
}
entry (fmt.render(true, 1):, fmt.render(false, 2):)
`
	_, _, v1 := runSource(t, src1, "")
	if v1.Display() != `("OK:1", "ERR:2")` {
		t.Fatalf("interp-in-ternary got %s, want (\"OK:1\", \"ERR:2\")", v1.Display())
	}

	// 2) StrictData (`def Acc(total)`) + transient tail-def wrapper (`def helper(x) { helper_op(x): }`)
	//    must accumulate in O(1) space without retaining thunk chains across 20,000 iterations.
	src2 := `
def Acc(total = 0)
def bump_op(x) {
    using x + 1 -> y
    y
}
def util {
    def bump(x) { bump_op(x): }
}
def loop(i, acc) {
    using util.bump(acc.total): -> next_tot
    i <= 0 ? acc : loop(i - 1, acc(total = next_tot)):
}
entry loop(20000, Acc()):.total
`
	_, _, v2 := runSource(t, src2, "")
	if v2.Display() != "20000" {
		t.Fatalf("strict-data loop got %s, want 20000", v2.Display())
	}
}

func TestRightAssociativeAndNestedTernary(t *testing.T) {
	src := `
def Grade(score) {
    score >= 90 ? "A" :
    score >= 80 ? "B" :
    score >= 70 ? "C" :
    score >= 60 ? "D" :
                  "F"
}

def A(x) { x + 1 }
def B(x) { A(x) }

def NestedParen(a, b, c) {
    a ? (
        b ? B(10):: :
            A(20):
    ) : (
        c ? 30 : 40
    )
}

def NestedUnparen(a, b) {
    a ? b ? 1 : 2 : 3
}

def TriggerChain(k) {
    k == 1 ? A(10): :
    k == 2 ? B(20):: :
             A(30):
}

def NoSpaceLitColon(k) {
    k == 1 ? "A":
    k == 2 ? "B":
             to_str(A(41):):
}

def IdentsOk(if, else) {
    if ? else : 0
}

def main {
    (
        Grade(95):, Grade(85):, Grade(75):, Grade(65):, Grade(55):,
        NestedParen(true, true, false):,
        NestedParen(true, false, false):,
        NestedParen(false, false, true):,
        NestedParen(false, false, false):,
        NestedUnparen(true, true):,
        NestedUnparen(true, false):,
        NestedUnparen(false, true):,
        TriggerChain(1):, TriggerChain(2):, TriggerChain(3):,
        NoSpaceLitColon(1):, NoSpaceLitColon(2):, NoSpaceLitColon(3):,
        IdentsOk(true, 99):
    )
}
entry main():
`
	_, _, v := runSource(t, src, "")
	want := `("A", "B", "C", "D", "F", 11, 21, 30, 40, 1, 2, 3, 11, 21, 31, "A", "B", "42", 99)`
	if v.Display() != want {
		t.Fatalf("got %s, want %s", v.Display(), want)
	}
}

func TestColonAmbiguityRequiresParensAndMultilineUniform(t *testing.T) {
	// Genuinely ambiguous `:` before same-line `-` must be rejected regardless of spaces or operand type.
	ambiguous := []struct {
		name string
		src  string
	}{
		{"literal compact", `def F { 1 }; def A(c) { c?0:-F:-1 }; entry A(false):`},
		{"var compact", `def F { 1 }; def B(c, x) { c?x:-F:-1 }; entry B(false, 0):`},
		{"var spaced", `def F { 1 }; def C(c, x) { c ? x : -F: - 1 }; entry C(false, 0):`},
		{"nested colon minus", `def F { 1 }; def G { 2 }; def T(a, b) { a ? b ? F: : G: : -G: - 1 }; entry T(true, true):`},
		{"guard context", `def F { 1 }; def T(c, x) { using 42 -> (c?x:-F:-1) == -2 ? yes : no; yes }; entry T(false, 0):`},
		{"using value context", `def F { 1 }; def T(c, x) { using c?x:-F:-1 -> y; y }; entry T(false, 0):`},
		{"default param context", `def F { 1 }; def T(c, x, y=c?x:-F:-1) { y }; entry T(false, 0):`},
		{"interpolation context", `def F { 1 }; def B(c, x) { "{c?x:-F:-1}" }; entry B(false, 0):`},
		{"field access context", `def P(x); def F { 1 }; def T(c) { c?P(0).x:-F:-1 }; entry T(false):`},
	}
	for _, tc := range ambiguous {
		t.Run("ambiguous/"+tc.name, func(t *testing.T) {
			if _, err := parser.Parse(tc.src); err == nil || !strings.Contains(err.Error(), "ambiguous") {
				t.Fatalf("expected ambiguous `:` error for %s, got %v", tc.name, err)
			}
		})
	}

	// Unambiguous forms (parenthesized, identifier after `:`, newline before `-`, multiline using `?`) must pass.
	okCases := []struct {
		name string
		src  string
		want string
	}{
		{"explicit parens false branch", `def F { 1 }; def D(c, x) { c?x:-(F:)-1 }; entry (D(true, 0):, D(false, 0):)`, `(0, -2)`},
		{"explicit parens true branch", `def F { 1 }; def D(c, x, y) { c?(x:)-y:-1 }; entry (D(true, F, 1):, D(false, F, 1):)`, `(0, -1)`},
		{"spaced explicit parens", `def F { 1 }; def G(c, x) { c ? x : -(F:) - 1 }; entry (G(true, 0):, G(false, 0):)`, `(0, -2)`},
		{"nested explicit parens", `def F { 1 }; def G { 2 }; def T(a, b) { a ? b ? F: : G: : -(G:) - 1 }; entry (T(true, true):, T(false, false):, T(true, false):)`, `(1, -3, 2)`},
		{"ident after colon compact", `def B(x) { x }; def T(p, x) { p?x:B(1):-1 }; entry (T(true, 7):, T(false, 0):)`, `(7, 0)`},
		{"multiline false branch minus", "def F { 1 }\ndef T(a, x) {\n a ? x:\n -F: - 1\n}\nentry (T(true, 9):, T(false, 0):)", `(9, -2)`},
		{"multiline trigger then colon", "def F { 1 }\ndef G { 2 }\ndef T(a) {\n a ? F:\n : -G: - 1\n}\nentry (T(true):, T(false):)", `(1, -3)`},
		{"multiline using target question", "def A(p, q) {\n using p ? 1 : 2 -> q\n  ? x : y\n q ? x : y\n}\nentry (A(false, true):, A(true, false):)", `(2, 1)`},
		{"compact trigger on else", `def F(x) { x }; def T(c) { c?0:F(1): }; entry (T(true):, T(false):)`, `(0, 1)`},
	}
	for _, tc := range okCases {
		t.Run("ok/"+tc.name, func(t *testing.T) {
			_, _, v := runSource(t, tc.src, "")
			if v.Display() != tc.want {
				t.Fatalf("got %s, want %s", v.Display(), tc.want)
			}
		})
	}
}

func TestSemanticAuditFixes_MemoBuiltinTriggerDistinctAndGuards(t *testing.T) {
	// 1) memo parent environment preserved for nested child nodes in memo & distinct
	srcParent := `
memo def Env(k) {
    def Child(x) { k + x }
    Child(1)
}
memo def Get(n) { n: }
def M {
    using Env(10): -> a
    using Env(20): -> b
    (a:, b:, a == b, len(list.distinct([a, b]):):, Get(a):, Get(b):)
}
def MRev {
    using Env(10): -> a
    using Env(20): -> b
    (Get(b):, Get(a):)
}
entry (M:, MRev:)
`
	_, _, vp := runSource(t, srcParent, "")
	if vp.Display() != "((11, 21, false, 2, 11, 21), (21, 11))" {
		t.Fatalf("memo parent isolation failed: got %s", vp.Display())
	}

	// 2) Builtin module equality & memo key isolation (list.len vs str.len, static vs dynamic)
	srcBuiltin := `
def Echo(x) { x }
def F { list.len }
memo def Id(f) { f }
def M {
    using list -> l
    (
        list.len == l.len,
        list.len == Echo(list):.len,
        list.len([1]) == l.len([1]),
        F: == list.len,
        Id(list.len): == list.len,
        Id(str.len): == str.len,
        Id(str.len): == list.len,
        (Id(str.len):)("abc"):
    )
}
entry M:
`
	_, _, vb := runSource(t, srcBuiltin, "")
	if vb.Display() != "(true, true, true, true, true, true, false, 3)" {
		t.Fatalf("builtin identity/memo failed: got %s", vb.Display())
	}

	// 3) Builtin NodeInstance single-node trigger caching (no duplicate callback evaluation)
	srcCache := `
def Incr(x) { using x + 1 -> y; y }
def Once { using map([1, 2, 3], Incr) -> g; g: }
def Twice { using map([1, 2, 3], Incr) -> g; (g:, g:) }
entry once Once:
entry twice Twice:
`
	_, rt1, v1 := runSource(t, srcCache, "once")
	_, rt2, v2 := runSource(t, srcCache, "twice")
	if v1.Display() != "[2, 3, 4]" || v2.Display() != "([2, 3, 4], [2, 3, 4])" {
		t.Fatalf("builtin trigger values mismatch: %s / %s", v1.Display(), v2.Display())
	}
	if rt1.Stats.ThunksForced != 4 || rt2.Stats.ThunksForced != 4 {
		t.Fatalf("expected builtin trigger caching (thunks_forced=4 once & twice), got %d and %d",
			rt1.Stats.ThunksForced, rt2.Stats.ThunksForced)
	}

	// 4) Direct builtin NodeInstance callback re-entry raises CycleError instead of stack overflow
	srcCycle := `
def M {
    def F(x) { g: }
    using map([1], F) -> g
    g:
}
entry M:
`
	prog, err := parser.Parse(srcCycle)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatalf("check: %v", err)
	}
	rtCyc := eval.New(prog)
	_, err = rtCyc.RunEntry("")
	var cyc *eval.CycleError
	if !errors.As(err, &cyc) {
		t.Fatalf("expected CycleError on builtin re-entry, got %v", err)
	}

	// 5) Equal blueprints deduplicated by list.distinct
	srcBp := `
def Env(k) { def Child(x) { k + x } }
def M {
    using Env(1).Child -> a
    using Env(1.0).Child -> b
    (a == b, len(list.distinct([a, b]):):)
}
entry M:
`
	_, _, vbp := runSource(t, srcBp, "")
	if vbp.Display() != "(true, 1)" {
		t.Fatalf("blueprint distinct failed: got %s, want (true, 1)", vbp.Display())
	}

	// 6) +0.0 vs -0.0 preserved distinctly in memo regardless of order, while distinct still deduplicates
	srcZero := `
memo def Id(x) { x }
def PosFirst { (to_str(-0.0):, to_str(Id(0.0):):, to_str(Id(-0.0):):) }
def NegFirst { (to_str(0.0):, to_str(Id(-0.0):):, to_str(Id(0.0):):) }
def DistZero { len(list.distinct([0.0, -0.0, 0]):): }
entry pos PosFirst:
entry neg NegFirst:
entry dist DistZero:
`
	_, _, vz1 := runSource(t, srcZero, "pos")
	_, _, vz2 := runSource(t, srcZero, "neg")
	_, _, vz3 := runSource(t, srcZero, "dist")
	if vz1.Display() != `("-0", "0", "-0")` || vz2.Display() != `("0", "-0", "0")` || vz3.Display() != "1" {
		t.Fatalf("signed zero memo/distinct failed: %s / %s / %s", vz1.Display(), vz2.Display(), vz3.Display())
	}

	// 7) Guard Hit Checker order independence: multi-hit conflict takes priority over guard error in any order
	guardCases := []string{
		"def X { using 1 -> true ? y\nusing 2 -> true ? y\nusing 3 -> 1/0 ? y\ny }\nentry X:",
		"def X { using 3 -> 1/0 ? y\nusing 1 -> true ? y\nusing 2 -> true ? y\ny }\nentry X:",
	}
	for i, gsrc := range guardCases {
		p, err := parser.Parse(gsrc)
		if err != nil {
			t.Fatalf("guard case %d parse: %v", i, err)
		}
		if err := checker.Check(p); err != nil {
			t.Fatalf("guard case %d check: %v", i, err)
		}
		_, err = eval.New(p).RunEntry("")
		if err == nil || !strings.Contains(err.Error(), "matched multiple branches") {
			t.Fatalf("guard case %d: expected matched multiple branches, got %v", i, err)
		}
	}
}
