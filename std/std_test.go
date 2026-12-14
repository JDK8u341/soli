package std_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
	"github.com/JDK8u341/soli/std"
)

func runSoli(t *testing.T, src string, entry string) (string, *eval.Runtime, eval.Value) {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatalf("check error: %v", err)
	}
	rt := eval.New(prog)
	var buf bytes.Buffer
	rt.Stdout = &buf
	val, err := rt.RunEntry(entry)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	return buf.String(), rt, val
}

func TestLoadDefs(t *testing.T) {
	defs1, err := std.LoadDefs()
	if err != nil {
		t.Fatalf("LoadDefs failed: %v", err)
	}

	wantOrder := []string{
		"dict",
		"host",
		"io",
		"list",
		"math",
		"option",
		"result",
		"str",
		"stream",
	}

	if len(defs1) != len(wantOrder) {
		t.Fatalf("got %d std defs, want %d", len(defs1), len(wantOrder))
	}
	for i, w := range wantOrder {
		if defs1[i].Name != w {
			t.Fatalf("defs[%d].Name = %q, want %q (deterministic sorted filename order)", i, defs1[i].Name, w)
		}
	}

	// Mutating returned slice must not affect cached result.
	defs1[0] = nil
	defs2, err := std.LoadDefs()
	if err != nil {
		t.Fatalf("second LoadDefs failed: %v", err)
	}
	if defs2[0] == nil || defs2[0].Name != "dict" {
		t.Fatalf("LoadDefs cache was mutated by caller")
	}

	// Concurrent safety check.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := std.LoadDefs()
			if err != nil {
				t.Errorf("concurrent LoadDefs error: %v", err)
				return
			}
			if len(d) != len(wantOrder) {
				t.Errorf("concurrent LoadDefs len = %d, want %d", len(d), len(wantOrder))
			}
		}()
	}
	wg.Wait()
}

func TestStdMath(t *testing.T) {
	src := `
def main(
    using math.gcd(48, 18)   -> g1;
    using math.gcd(18, 48)   -> g2;
    using math.gcd(0, 7)     -> g3;
    using math.gcd(7, 0)     -> g4;
    using math.gcd(0, 0)     -> g5;
    using math.gcd(-12, 18)  -> g6;
    using math.gcd(12, -18)  -> g7;
    using math.lcm(12, 18)   -> l1;
    using math.lcm(0, 5)     -> l2;
    using math.lcm(5, 0)     -> l3;
    using math.lcm(-4, 6)    -> l4;
    using math.fact(0)       -> f0;
    using math.fact(1)       -> f1;
    using math.fact(5)       -> f5;
    using math.fact(10)      -> f10;
    using math.fib(0)        -> fib0;
    using math.fib(1)        -> fib1;
    using math.fib(10)       -> fib10;
    using math.fib(40)       -> fib40;
    using math.fib(-3)       -> fib_neg;
    using math.is_prime(-5)  -> p_neg;
    using math.is_prime(0)   -> p0;
    using math.is_prime(1)   -> p1;
    using math.is_prime(2)   -> p2;
    using math.is_prime(3)   -> p3;
    using math.is_prime(4)   -> p4;
    using math.is_prime(5)   -> p5;
    using math.is_prime(9)   -> p9;
    using math.is_prime(25)  -> p25;
    using math.is_prime(49)  -> p49;
    using math.is_prime(97)  -> p97;
    using math.is_prime(121) -> p121;
    using math.is_prime(7919) -> p7919;
) {
    [
            ("pi_ok",   math.pi(): > 3.14159 && math.pi(): < 3.1416),
            ("e_ok",    math.e(): > 2.71828 && math.e(): < 2.71829),
            ("tau_ok",  math.tau(): == 2.0 * math.pi():),
            ("gcds",    [g1:, g2:, g3:, g4:, g5:, g6:, g7:]),
            ("lcms",    [l1:, l2:, l3:, l4:]),
            ("facts",   [f0:, f1:, f5:, f10:]),
            ("fibs",    [fib0:, fib1:, fib10:, fib40:, fib_neg:]),
            ("primes",  [p_neg:, p0:, p1:, p2:, p3:, p4:, p5:, p9:, p25:, p49:, p97:, p121:, p7919:]),
            ("signs",   [math.sign(5):, math.sign(-3):, math.sign(0):, math.sign(2.5):, math.sign(-0.1):, math.sign(0.0):]),
            ("lerps",   [math.lerp(0.0, 10.0, 0.0):, math.lerp(0.0, 10.0, 0.5):, math.lerp(0.0, 10.0, 1.0):, math.lerp(10.0, 20.0, 0.25):]),
            ("sums",    [math.sum_to(-5):, math.sum_to(0):, math.sum_to(1):, math.sum_to(10):, math.sum_to(100):])
        ]
}
entry main():
`
	_, rt, val := runSoli(t, src, "")
	rec := pairsMap(t, val)
	assertField(t, rec, "pi_ok", "true")
	assertField(t, rec, "e_ok", "true")
	assertField(t, rec, "tau_ok", "true")
	assertField(t, rec, "gcds", "[6, 6, 7, 7, 0, 6, 6]")
	assertField(t, rec, "lcms", "[36, 0, 0, 12]")
	assertField(t, rec, "facts", "[1, 1, 120, 3628800]")
	assertField(t, rec, "fibs", "[0, 1, 55, 102334155, 0]")
	assertField(t, rec, "primes", "[false, false, false, true, true, false, true, false, false, false, true, false, true]")
	assertField(t, rec, "signs", "[1, -1, 0, 1, -1, 0]")
	assertField(t, rec, "lerps", "[0, 5, 10, 12.5]")
	assertField(t, rec, "sums", "[0, 0, 1, 55, 5050]")

	if rt.Stats.MemoHits < 35 {
		t.Fatalf("expected strong memoization from math.fib(40), got MemoHits=%d", rt.Stats.MemoHits)
	}
}

func TestStdList(t *testing.T) {
	src := `
def main(
    using list.qsort([])                         -> q0;
    using list.qsort([42])                       -> q1;
    using list.qsort([3, 1, 4, 1, 5, 9, 2, 6])   -> q2;
    using list.qsort([2, 2, 2])                  -> q3;
    using list.qsort(["c", "a", "b"])            -> q4;
    using list.unique([])                        -> u0;
    using list.unique([3, 1, 3, 2, 1, 4])        -> u1;
    using list.unique(["b", "a", "b"])           -> u2;
    using list.flatten([])                       -> fl0;
    using list.flatten([[1, 2], [], [3], [4, 5]]) -> fl1;
    using list.flatten([1, [2, 3], 4])           -> fl2;
    using list.flatten([[[1]], [2]])             -> fl3;
    using list.intersperse(0, [])                -> in0;
    using list.intersperse(0, [1])               -> in1;
    using list.intersperse(0, [1, 2, 3])         -> in2;
    using list.range_step(0, 10, 2)              -> rs1;
    using list.range_step(10, 0, -3)             -> rs2;
    using list.range_step(5, 5, 1)               -> rs3;
    using list.range_step(0, 5, -1)              -> rs4;
    using list.range_step(0, 5, 0)               -> rs5;
    using list.zip_index([])                     -> zi0;
    using list.zip_index(["a", "b", "c"])        -> zi1;
    using list.frequencies([])                   -> fr0;
    using list.frequencies(["a", "b", "a", "c", "a"]) -> fr1;
    using list.frequencies([1, 2, 1])            -> fr2;
) {
    [
            ("q0", q0:), ("q1", q1:), ("q2", q2:), ("q3", q3:), ("q4", q4:),
            ("u0", u0:), ("u1", u1:), ("u2", u2:),
            ("fl0", fl0:), ("fl1", fl1:), ("fl2", fl2:), ("fl3", fl3:),
            ("in0", in0:), ("in1", in1:), ("in2", in2:),
            ("rs1", rs1:), ("rs2", rs2:), ("rs3", rs3:), ("rs4", rs4:), ("rs5", rs5:),
            ("zi0", zi0:), ("zi1", zi1:),
            ("fr0", dict.entries(fr0:):), ("fr1", dict.entries(fr1:):), ("fr2", dict.entries(fr2:):)
        ]
}
entry main():
`
	_, _, val := runSoli(t, src, "")
	rec := pairsMap(t, val)
	assertField(t, rec, "q0", "[]")
	assertField(t, rec, "q1", "[42]")
	assertField(t, rec, "q2", "[1, 1, 2, 3, 4, 5, 6, 9]")
	assertField(t, rec, "q3", "[2, 2, 2]")
	assertField(t, rec, "q4", `["a", "b", "c"]`)
	assertField(t, rec, "u0", "[]")
	assertField(t, rec, "u1", "[3, 1, 2, 4]")
	assertField(t, rec, "u2", `["b", "a"]`)
	assertField(t, rec, "fl0", "[]")
	assertField(t, rec, "fl1", "[1, 2, 3, 4, 5]")
	assertField(t, rec, "fl2", "[1, 2, 3, 4]")
	assertField(t, rec, "fl3", "[[1], 2]")
	assertField(t, rec, "in0", "[]")
	assertField(t, rec, "in1", "[1]")
	assertField(t, rec, "in2", "[1, 0, 2, 0, 3]")
	assertField(t, rec, "rs1", "[0, 2, 4, 6, 8]")
	assertField(t, rec, "rs2", "[10, 7, 4, 1]")
	assertField(t, rec, "rs3", "[]")
	assertField(t, rec, "rs4", "[]")
	assertField(t, rec, "rs5", "[]")
	assertField(t, rec, "zi0", "[]")
	assertField(t, rec, "zi1", `[(0, "a"), (1, "b"), (2, "c")]`)
	assertField(t, rec, "fr0", "[]")
	assertField(t, rec, "fr1", `[("a", 3), ("b", 1), ("c", 1)]`)
	assertField(t, rec, "fr2", `[("1", 2), ("2", 1)]`)
}

func TestStdStr(t *testing.T) {
	src := `
def main(
    using str.pad_left("42", 5, "0")       -> pl1;
    using str.pad_left("hello", 3, "0")    -> pl2;
    using str.pad_left("你好", 4, "*")     -> pl3;
    using str.pad_left("a", 4, "")         -> pl4;
    using str.pad_left("x", 5, "ab")       -> pl5;
    using str.pad_right("hi", 5, ".")      -> pr1;
    using str.pad_right("hello", 2, ".")   -> pr2;
    using str.pad_right("你好", 4, "!")    -> pr3;
    using str.pad_right("a", 4, "")        -> pr4;
    using str.reverse("")                  -> r0;
    using str.reverse("soli")              -> r1;
    using str.reverse("你好世界")          -> r2;
    using str.capitalize("")               -> c0;
    using str.capitalize("a")              -> c1;
    using str.capitalize("sOLI wORLD")     -> c2;
    using str.capitalize("élan")           -> c3;
) {
    [
            ("j0",  str.join(", ", []):),
            ("j1",  str.join(", ", ["a", "b", "c"]):),
            ("j2",  str.join("-", [1, 2, 3]):),
            ("l0",  str.lines(""):),
            ("l1",  str.lines("hello"):),
            ("l2",  str.lines("a\nb\nc"):),
            ("l3",  str.lines("a\r\nb\r\n"):),
            ("l4",  str.lines("a\n\nb"):),
            ("w0",  str.words(""):),
            ("w1",  str.words("   \t\n  "):),
            ("w2",  str.words("  hello   world\tfoo\nbar  "):),
            ("w3",  str.words("你好  世界"):),
            ("b0",  str.is_blank(""):),
            ("b1",  str.is_blank(" \t\r\n "):),
            ("b2",  str.is_blank(" x "):),
            ("pl1", pl1:), ("pl2", pl2:), ("pl3", pl3:), ("pl4", pl4:), ("pl5", pl5:),
            ("pr1", pr1:), ("pr2", pr2:), ("pr3", pr3:), ("pr4", pr4:),
            ("r0",  r0:),  ("r1",  r1:),  ("r2",  r2:),
            ("c0",  c0:),  ("c1",  c1:),  ("c2",  c2:),  ("c3",  c3:)
        ]
}
entry main():
`
	_, _, val := runSoli(t, src, "")
	rec := pairsMap(t, val)
	assertField(t, rec, "j0", "")
	assertField(t, rec, "j1", "a, b, c")
	assertField(t, rec, "j2", "1-2-3")
	assertField(t, rec, "l0", "[]")
	assertField(t, rec, "l1", `["hello"]`)
	assertField(t, rec, "l2", `["a", "b", "c"]`)
	assertField(t, rec, "l3", `["a", "b"]`)
	assertField(t, rec, "l4", `["a", "", "b"]`)
	assertField(t, rec, "w0", "[]")
	assertField(t, rec, "w1", "[]")
	assertField(t, rec, "w2", `["hello", "world", "foo", "bar"]`)
	assertField(t, rec, "w3", `["你好", "世界"]`)
	assertField(t, rec, "b0", "true")
	assertField(t, rec, "b1", "true")
	assertField(t, rec, "b2", "false")
	assertField(t, rec, "pl1", "00042")
	assertField(t, rec, "pl2", "hello")
	assertField(t, rec, "pl3", "**你好")
	assertField(t, rec, "pl4", "a")
	assertField(t, rec, "pl5", "ababx")
	assertField(t, rec, "pr1", "hi...")
	assertField(t, rec, "pr2", "hello")
	assertField(t, rec, "pr3", "你好!!")
	assertField(t, rec, "pr4", "a")
	assertField(t, rec, "r0", "")
	assertField(t, rec, "r1", "ilos")
	assertField(t, rec, "r2", "界世好你")
	assertField(t, rec, "c0", "")
	assertField(t, rec, "c1", "A")
	assertField(t, rec, "c2", "Soli world")
	assertField(t, rec, "c3", "Élan")
}

func TestStdStream(t *testing.T) {
	src := `
def double(x) { x * 2 }
def is_even(x) { x % 2 == 0 }
def mult3(x) { x % 3 == 0 }
def never(x) { false }

def main(
    using stream.nats(1)                             -> n1;
    using stream.nats(0)                             -> n0;
    using stream.const_stream("ok")                  -> cs;
    using stream.fibs()                              -> fibs;
    using stream.take(0, n1)                         -> t0;
    using stream.take(-2, n1)                        -> tneg;
    using stream.take(5, n1)                         -> t5;
    using stream.take(4, n0)                         -> t0_4;
    using stream.take(3, cs)                         -> cs3;
    using stream.take(10, fibs)                      -> fib10;
    using stream.take(5, stream.drop(10, n1))        -> drop10;
    using stream.drop(5, n1)                         -> dropped_node;
    using stream.take(3, dropped_node:)              -> drop_trig;
    using stream.take(3, stream.drop(0, n1))         -> drop0;
    using stream.take(5, stream.map(double, n1))     -> mapped;
    using stream.take(5, stream.filter(is_even, n1)) -> filtered;
    using stream.take(4, stream.filter(mult3, stream.filter(is_even, n1))) -> mult6;
    using stream.take(5, stream.map(double, stream.filter(is_even, stream.drop(4, n1)))) -> composed;
    using stream.take(0, stream.filter(never, n1))   -> lazy_never;
) {
    [
            ("t0",         t0:),
            ("tneg",       tneg:),
            ("t5",         t5:),
            ("t0_4",       t0_4:),
            ("cs3",        cs3:),
            ("fib10",      fib10:),
            ("drop10",     drop10:),
            ("drop_trig",  drop_trig:),
            ("drop0",      drop0:),
            ("mapped",     mapped:),
            ("filtered",   filtered:),
            ("mult6",      mult6:),
            ("composed",   composed:),
            ("lazy_never", lazy_never:)
        ]
}
entry main():
`
	_, _, val := runSoli(t, src, "")
	rec := pairsMap(t, val)
	assertField(t, rec, "t0", "[]")
	assertField(t, rec, "tneg", "[]")
	assertField(t, rec, "t5", "[1, 2, 3, 4, 5]")
	assertField(t, rec, "t0_4", "[0, 1, 2, 3]")
	assertField(t, rec, "cs3", `["ok", "ok", "ok"]`)
	assertField(t, rec, "fib10", "[0, 1, 1, 2, 3, 5, 8, 13, 21, 34]")
	assertField(t, rec, "drop10", "[11, 12, 13, 14, 15]")
	assertField(t, rec, "drop_trig", "[6, 7, 8]")
	assertField(t, rec, "drop0", "[1, 2, 3]")
	assertField(t, rec, "mapped", "[2, 4, 6, 8, 10]")
	assertField(t, rec, "filtered", "[2, 4, 6, 8, 10]")
	assertField(t, rec, "mult6", "[6, 12, 18, 24]")
	assertField(t, rec, "composed", "[12, 16, 20, 24, 28]")
	assertField(t, rec, "lazy_never", "[]")
}

func TestStdOption(t *testing.T) {
	src := `
def inc(x) { x + 1 }
def boom(x) { panic("should not be called"): }
def half_even(x) {
    if x % 2 == 0 { option.some(x / 2) } else { option.none }
}

def main(
    using option.some(10)    -> s10;
    using option.some(false) -> sfalse;
    using option.some(nil)   -> snil;
    using option.none        -> n;
) {
    [
            ("is_some_s",   option.is_some(s10):),
            ("is_none_s",   option.is_none(s10):),
            ("is_some_n",   option.is_some(n):),
            ("is_none_n",   option.is_none(n):),
            ("unwrap_s",    option.unwrap_or(s10, 99):),
            ("unwrap_f",    option.unwrap_or(sfalse, true):),
            ("unwrap_nil",  option.unwrap_or(snil, 99):),
            ("unwrap_n",    option.unwrap_or(n, 99):),
            ("map_s",       option.map(s10, inc):),
            ("map_n",       option.map(n, boom):),
            ("then_ok",     option.and_then(s10, half_even):),
            ("then_fail",   option.and_then(option.some(7), half_even):),
            ("then_none",   option.and_then(n, boom):)
        ]
}
entry main():
`
	_, _, val := runSoli(t, src, "")
	rec := pairsMap(t, val)
	assertField(t, rec, "is_some_s", "true")
	assertField(t, rec, "is_none_s", "false")
	assertField(t, rec, "is_some_n", "false")
	assertField(t, rec, "is_none_n", "true")
	assertField(t, rec, "unwrap_s", "10")
	assertField(t, rec, "unwrap_f", "false")
	assertField(t, rec, "unwrap_nil", "nil")
	assertField(t, rec, "unwrap_n", "99")
	assertField(t, rec, "map_s", `some(11)`)
	assertField(t, rec, "map_n", `none`)
	assertField(t, rec, "then_ok", `some(5)`)
	assertField(t, rec, "then_fail", `none`)
	assertField(t, rec, "then_none", `none`)
}

func TestStdResult(t *testing.T) {
	src := `
def mul2(x) { x * 2 }
def boom(x) { panic("should not be called"): }
def wrap_err(e) { "wrapped: {e}" }
def div_by(d) {
    def apply(n) {
        if d == 0 { result.err("div0") } else { result.ok(n / d) }
    }
    apply
}

def main(
    using result.ok(20)       -> okv;
    using result.ok(false)    -> okf;
    using result.err("boom")  -> errv;
) {
    [
            ("is_ok_ok",   result.is_ok(okv):),
            ("is_err_ok",  result.is_err(okv):),
            ("is_ok_err",  result.is_ok(errv):),
            ("is_err_err", result.is_err(errv):),
            ("unwrap_ok",  result.unwrap_or(okv, 0):),
            ("unwrap_okf", result.unwrap_or(okf, true):),
            ("unwrap_err", result.unwrap_or(errv, 99):),
            ("map_ok",     result.map(okv, mul2):),
            ("map_err_v",  result.map(errv, boom):),
            ("merr_ok",    result.map_err(okv, boom):),
            ("merr_err",   result.map_err(errv, wrap_err):),
            ("then_ok",    result.and_then(okv, div_by(4):):),
            ("then_fail",  result.and_then(okv, div_by(0):):),
            ("then_err",   result.and_then(errv, boom):)
        ]
}
entry main():
`
	_, _, val := runSoli(t, src, "")
	rec := pairsMap(t, val)
	assertField(t, rec, "is_ok_ok", "true")
	assertField(t, rec, "is_err_ok", "false")
	assertField(t, rec, "is_ok_err", "false")
	assertField(t, rec, "is_err_err", "true")
	assertField(t, rec, "unwrap_ok", "20")
	assertField(t, rec, "unwrap_okf", "false")
	assertField(t, rec, "unwrap_err", "99")
	assertField(t, rec, "map_ok", `ok(40)`)
	assertField(t, rec, "map_err_v", `err("boom")`)
	assertField(t, rec, "merr_ok", `ok(20)`)
	assertField(t, rec, "merr_err", `err("wrapped: boom")`)
	assertField(t, rec, "then_ok", `ok(5)`)
	assertField(t, rec, "then_fail", `err("div0")`)
	assertField(t, rec, "then_err", `err("boom")`)
}

func TestStdHostDialogueAndShadowing(t *testing.T) {
	// 1. Pure defs may freely combine all pure stdlib modules.
	pureOK := `
def pure_combo(
    using math.fib(12)                   -> f;
    using list.qsort([3, 1, 2])          -> s;
    using str.capitalize("soli")         -> c;
    using stream.take(3, stream.nats(1)) -> ns;
) {
    option.unwrap_or(
        option.some(result.unwrap_or(result.ok("{c:}:{f:}:{s:}:{ns:}"), ""):),
        ""
    ):
}
entry pure_combo():
`
	_, _, val := runSoli(t, pureOK, "")
	if val.Display() != "Soli:144:[1, 2, 3]:[1, 2, 3]" {
		t.Fatalf("unexpected pure_combo result: %s", val.Display())
	}

	// 2. host builders produce plain immutable records when tested purely, and execute under Dialogue.
	dialogueSrc := `
def pure_cmd {
    host.write_stdout("hello dialogue\n", host.done_val(7):)
}
entry pure_cmd():
`
	out, _, dval := runSoli(t, dialogueSrc, "")
	if out != "hello dialogue\n" || dval.Display() != "7" {
		t.Fatalf("got out=%q val=%s, want hello dialogue\\n / 7", out, dval.Display())
	}

	// 3. User def may cleanly shadow a stdlib def.
	shadowSrc := `
def math {
    def custom() { 42 }
}
def main { math.custom(): }
entry main():
`
	_, _, sval := runSoli(t, shadowSrc, "")
	if sval.Display() != "42" {
		t.Fatalf("shadowed math.custom(): = %s, want 42", sval.Display())
	}
}

func TestStdShowcaseExample(t *testing.T) {
	p := filepath.Join("..", "examples", "std_showcase.soli")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	out, _, _ := runSoli(t, string(data), "prod")
	for _, want := range []string{
		"=== math ===",
		"gcd(48,18)=6",
		"fib(30)=832040",
		"=== list ===",
		"qsort=[1, 2, 2, 5, 8, 9]",
		"=== str ===",
		"join=soli, is, lazy",
		"=== stream ===",
		"fibs(10)=[0, 1, 1, 2, 3, 5, 8, 13, 21, 34]",
		"even*2=[4, 8, 12, 16, 20]",
		"=== option & result ===",
		"opt_ok=42",
		"res_ok=10",
		"=== checks ===",
		"15 passed, 0 failed",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("std_showcase output missing %q\nfull output:\n%s", want, out)
		}
	}
}

func TestStdIO(t *testing.T) {
	tmp := t.TempDir()
	inPath := filepath.Join(tmp, "sample.txt")
	if err := os.WriteFile(inPath, []byte("alpha\nbeta\ngamma"), 0o644); err != nil {
		t.Fatalf("write sample: %v", err)
	}
	pathLit := strings.ReplaceAll(inPath, `\`, `\\`)

	src := `
def line_acc(acc, line) {
    list.push(acc, bytes.to_str(line):):
}
def line_done(lines) {
    host.write_stdout(str.join("|", lines): + "\n", host.flush(host.done_val(list.len(lines):):))
}
def open_err(msg) {
    io.fail(1, "open error: {msg}\n"):
}

def batch_fmt(s, e) {
    bytes.from_str("{s}:{e};"):
}

entry file_lines io.stream_lines("` + pathLit + `", 5, [], line_acc, line_done, open_err):
entry stdin_lines io.stream_lines("-", 4, [], line_acc, line_done, open_err):
entry batches io.write_batches(7, 3, batch_fmt, host.flush(host.done_val("written"):)):
`
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatalf("check: %v", err)
	}

	// 1) File streaming line reader across 5-byte chunks
	rt1 := eval.New(prog)
	var out1 bytes.Buffer
	rt1.Stdout = &out1
	v1, err := rt1.RunEntry("file_lines")
	if err != nil {
		t.Fatalf("file_lines err: %v", err)
	}
	if out1.String() != "alpha|beta|gamma\n" || v1.Display() != "3" {
		t.Fatalf("file_lines got out=%q val=%s", out1.String(), v1.Display())
	}

	// 2) Stdin line reader across 4-byte chunks
	rt2 := eval.New(prog)
	var out2 bytes.Buffer
	rt2.Stdout = &out2
	rt2.Stdin = strings.NewReader("one\ntwo\n")
	v2, err := rt2.RunEntry("stdin_lines")
	if err != nil {
		t.Fatalf("stdin_lines err: %v", err)
	}
	if out2.String() != "one|two\n" || v2.Display() != "2" {
		t.Fatalf("stdin_lines got out=%q val=%s", out2.String(), v2.Display())
	}

	// 3) Batch writer
	rt3 := eval.New(prog)
	var out3 bytes.Buffer
	rt3.Stdout = &out3
	v3, err := rt3.RunEntry("batches")
	if err != nil {
		t.Fatalf("batches err: %v", err)
	}
	if out3.String() != "0:3;3:6;6:7;" || v3.Display() != "written" {
		t.Fatalf("batches got out=%q val=%s", out3.String(), v3.Display())
	}
}

func pairsMap(t *testing.T, v eval.Value) map[string]eval.Value {
	t.Helper()
	lv, ok := v.(*eval.ListVal)
	if !ok {
		t.Fatalf("expected List of pairs, got %T (%s)", v, v.Display())
	}
	m := make(map[string]eval.Value, lv.Len())
	lv.ForEach(func(_ int, el eval.Value) bool {
		tup := el.(*eval.TupleVal)
		m[tup.Elems[0].(eval.StrVal).V] = tup.Elems[1]
		return true
	})
	return m
}

func assertField(t *testing.T, rec map[string]eval.Value, field, want string) {
	t.Helper()
	v, ok := rec[field]
	if !ok {
		t.Fatalf("missing field %q", field)
	}
	if v.Display() != want {
		t.Fatalf("field %q = %q, want %q", field, v.Display(), want)
	}
}

func TestStdDict(t *testing.T) {
	src := `
def main {
    using dict.empty(): -> d0
    using dict.set(dict.set(d0, "a", 1):, "b", 2): -> d1
    using dict.set(d1, "a", 10): -> d2
    using dict.delete(d2, "b"): -> d3
    using dict.merge(d1, dict.from_entries([("b", 20), ("c", 3)]):): -> d4
    [
            ("empty", dict.is_empty(d0):),
            ("len1", dict.len(d1):),
            ("has_a", dict.has(d1, "a"):),
            ("has_z", dict.has(d1, "z"):),
            ("get_a1", dict.get(d1, "a"):),
            ("get_a2", dict.get(d2, "a"):),
            ("get_or_miss", dict.get_or(d1, "z", 99):),
            ("del_len", dict.len(d3):),
            ("del_has_b", dict.has(d3, "b"):),
            ("m_entries", dict.entries(d4):),
            ("keys", dict.keys(d1):),
            ("vals", dict.values(d1):)
        ]
}
entry main():
`
	_, _, val := runSoli(t, src, "")
	rec := pairsMap(t, val)
	assertField(t, rec, "empty", "true")
	assertField(t, rec, "len1", "2")
	assertField(t, rec, "has_a", "true")
	assertField(t, rec, "has_z", "false")
	assertField(t, rec, "get_a1", "1")
	assertField(t, rec, "get_a2", "10")
	assertField(t, rec, "get_or_miss", "99")
	assertField(t, rec, "del_len", "1")
	assertField(t, rec, "del_has_b", "false")
	assertField(t, rec, "m_entries", `[("a", 1), ("b", 20), ("c", 3)]`)
	assertField(t, rec, "keys", `["a", "b"]`)
	assertField(t, rec, "vals", `[1, 2]`)
}
