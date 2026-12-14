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
		{"if without else", `def main { : { if true { 1 } } }`},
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
    if i <= 0 { acc } else { def_loop(i - 1, acc + 1): }
}

def fn_mod {
    def go(i, acc) {
        if i <= 0 { acc } else { go(i - 1, acc + 2): }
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
        if bytes.len(chunk): == 0 {
                host.flush(host.done_val(total):)
            } else {
                host.write_stdout(chunk, loop(total + bytes.len(chunk):))
            }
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
        if i <= 0 { acc } else { step(i - 1, acc + 1): }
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
    if flag { c + 1 } else { -1 }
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
