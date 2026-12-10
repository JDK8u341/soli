package eval_test

import (
	"runtime"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
)

func TestAlgebraicEffectAbortAndReturnClause(t *testing.T) {
	src := `
effect Fail {
    fn fail(msg)
}

effect[Fail] def parse_port(s) {
    fn : {
        let r = parse_int:(s)
        if r.tag == "err" {
            perform Fail:fail("not an int")
        }
        let n = r.value
        if n < 0 || n > 65535 {
            perform Fail:fail("out of range")
        }
        n
    }
}

// Pure def: Fail is completely discharged by handle!
def safe_port(s) {
    fn : {
        handle {
            parse_port(s):
        } with {
            Fail:fail(msg) -> #{ tag = "err", error = msg }
            return(v) -> #{ tag = "ok", value = v }
        }
    }
}

def main {
    fn : {
        let a = safe_port("8080"):
        let b = safe_port("99999"):
        let c = safe_port("abc"):
        "{a.tag}:{a.value}|{b.tag}:{b.error}|{c.tag}:{c.error}"
    }
}

entry prod main():
`
	_, _, val := runSource(t, src, "prod")
	want := "ok:8080|err:out of range|err:not an int"
	if val.Display() != want {
		t.Fatalf("got %q, want %q", val.Display(), want)
	}
}

func TestAlgebraicEffectTailResumptiveStateAndYield(t *testing.T) {
	src := `
effect Counter {
    fn get()
    fn put(v)
}

effect Yield {
    fn emit(v)
}

effect[Counter] def sum_loop(i, limit) {
    fn : {
        if i > limit {
            return perform Counter:get()
        }
        let cur = perform Counter:get()
        perform Counter:put(cur + i)
        sum_loop(i + 1, limit):
    }
}

effect[Yield] def emit_range(i, limit) {
    fn : {
        if i > limit { return nil }
        perform Yield:emit(i)
        emit_range(i + 1, limit):
    }
}

// Pure def: discharges BOTH Counter (via run_st + handle) and Yield (with early stop!)
def main {
    fn : {
        let total = run_st {
            let cell = st:ref(0):
            handle {
                sum_loop(1, 1000):
            } with {
                Counter:get() -> resume(cell:get())
                Counter:put(v) -> {
                    cell:set(v)
                    resume(nil)
                }
            }
        }

        let first5 = run_st {
            let out = st:list(8):
            handle {
                emit_range(1, 100000):
                out:to_list()
            } with {
                Yield:emit(x) -> {
                    if out:len() >= 5 {
                        out:to_list()
                    } else {
                        out:push(x)
                        resume(nil)
                    }
                }
            }
        }

        "{total}|{first5}"
    }
}

entry prod main():
`
	_, _, val := runSource(t, src, "prod")
	want := "500500|[1, 2, 3, 4, 5]"
	if val.Display() != want {
		t.Fatalf("got %q, want %q", val.Display(), want)
	}
}

func TestAlgebraicEffectNonTailOneShotFiberAndDoubleResumeError(t *testing.T) {
	// Non-tail resume: handler post-processes the resumed continuation's return value!
	src := `
effect Ask {
    fn ask(prompt)
}

effect[Ask] def compute {
    fn : {
        let a = perform Ask:ask("first")
        let b = perform Ask:ask("second")
        a + b
    }
}

def main {
    fn : {
        handle {
            compute:
        } with {
            Ask:ask(p) -> {
                let v = if p == "first" { 10 } else { 20 }
                let after = resume(v)
                after + 100
            }
            return(x) -> x * 2
        }
    }
}

entry prod main():
`
	// Trace:
	// compute returns 10 + 20 = 30
	// return clause transforms 30 -> 60
	// inner ask("second") arm receives after = 60, returns 60 + 100 = 160
	// outer ask("first") arm receives after = 160, returns 160 + 100 = 260!
	beforeG := runtime.NumGoroutine()
	_, _, val := runSource(t, src, "prod")
	if val.Display() != "260" {
		t.Fatalf("got %q, want 260", val.Display())
	}

	// Double-resume MUST fail cleanly with one-shot violation and leak zero goroutines!
	doubleSrc := `
effect Ask {
    fn ask()
}
effect[Ask] def body {
    fn : { perform Ask:ask() }
}
def main {
    fn : {
        handle {
            body:
        } with {
            Ask:ask() -> {
                let a = resume(1)
                let b = resume(2)
                a + b
            }
        }
    }
}
entry prod main():
`
	prog, err := parser.Parse(doubleSrc)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatalf("check: %v", err)
	}
	rt := eval.New(prog)
	_, err = rt.RunEntry("prod")
	if err == nil || !strings.Contains(err.Error(), "one-shot continuation") {
		t.Fatalf("expected one-shot double-resume error, got %v", err)
	}

	afterG := runtime.NumGoroutine()
	if afterG > beforeG+2 {
		t.Fatalf("suspected goroutine leak: before=%d after=%d", beforeG, afterG)
	}
}

func TestRunSTEscapeRejected(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{
			name: "escape STRef directly",
			src:  `def main { fn : { run_st { st:ref(42): } } } entry main():`,
		},
		{
			name: "escape ByteBuf in list",
			src:  `def main { fn : { run_st { [st:bytes(8):] } } } entry main():`,
		},
		{
			name: "escape MutList in record",
			src:  `def main { fn : { run_st { #{ xs = st:list(4): } } } } entry main():`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := parser.Parse(tc.src)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if err := checker.Check(prog); err != nil {
				t.Fatalf("check: %v", err)
			}
			rt := eval.New(prog)
			_, err = rt.RunEntry("")
			if err == nil || !strings.Contains(err.Error(), "STEscapeError") {
				t.Fatalf("expected STEscapeError, got %v", err)
			}
		})
	}
}

func TestNativeTCOAndExplicitMemo(t *testing.T) {
	// 1. Self tail recursion (100,000 steps) + mutual tail recursion (20,000 steps) + def: tail recursion (20,000 steps).
	src := `
def loops {
    fn sum_tail(i, n, acc) {
        if i > n { return acc }
        self:sum_tail(i + 1, n, acc + i)
    }

    fn is_even(n) {
        if n == 0 { return true }
        self:is_odd(n - 1)
    }

    fn is_odd(n) {
        if n == 0 { return false }
        self:is_even(n - 1)
    }
}

def countdown(n) {
    fn : {
        if n <= 0 { return 0 }
        countdown(n - 1):
    }
}

memo def fib_memo(n)(
    using fib_memo(n - 1) -> a;
    using fib_memo(n - 2) -> b;
) {
    fn : {
        if n <= 1 { return n }
        a: + b:
    }
}

def main(using loops;) {
    fn : {
        let s = loops:sum_tail(1, 100000, 0)
        let ev = loops:is_even(20000)
        let cd = countdown(20000):
        let f = fib_memo(30):
        "{s}|{ev}|{cd}|{f}"
    }
}

entry prod main():
`
	_, rt, val := runSource(t, src, "prod")
	want := "5000050000|true|0|832040"
	if val.Display() != want {
		t.Fatalf("got %q, want %q", val.Display(), want)
	}
	// countdown(20000) MUST NOT pollute rt.Memo! Only fib_memo(0..30) + 0-arg singletons are in rt.Memo.
	if len(rt.Memo) > 50 {
		t.Fatalf("non-memo parameterized def polluted rt.Memo: len=%d", len(rt.Memo))
	}
	if rt.Stats.MemoHits < 25 {
		t.Fatalf("expected memo hits for explicit `memo def fib_memo`, got %d", rt.Stats.MemoHits)
	}
}

func TestV03StaticEffectErrors(t *testing.T) {
	parseReject := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "bare effect def rejected",
			src:  `effect def foo { fn : { 1 } } entry foo():`,
			want: "bare `effect def` is not allowed",
		},
		{
			name: "memo combined with effect rejected",
			src:  `memo effect[IO] def foo { fn : { 1 } } entry foo():`,
			want: "`memo` cannot be combined with `effect[...]`",
		},
		{
			name: "empty effect list rejected",
			src:  `effect[] def foo { fn : { 1 } } entry foo():`,
			want: "empty effect list",
		},
	}
	for _, tc := range parseReject {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parser.Parse(tc.src)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err %v, want substring %q", err, tc.want)
			}
		})
	}

	checkReject := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "perform without declaring effect",
			src: `
effect Fail { fn fail(msg) }
def bad { fn : { perform Fail:fail("boom") } }
entry bad():
`,
			want: `missing effect "Fail"`,
		},
		{
			name: "non-exhaustive handle missing operation",
			src: `
effect Store {
    fn get()
    fn put(v)
}
def bad {
    fn : {
        handle { perform Store:get() } with {
            Store:get() -> resume(1)
        }
    }
}
entry bad():
`,
			want: `missing operation "put"`,
		},
		{
			name: "unhandled algebraic effect at entry",
			src: `
effect Fail { fn fail(msg) }
effect[Fail] def main { fn : { perform Fail:fail("oops") } }
entry main():
`,
			want: `unhandled algebraic effect "Fail"`,
		},
		{
			name: "handler arm runs in outer effect set (deep handler)",
			src: `
effect Fail { fn fail(msg) }
def bad {
    fn : {
        handle {
            perform Fail:fail("inner")
        } with {
            Fail:fail(msg) -> perform Fail:fail("rethrow without outer Fail")
        }
    }
}
entry bad():
`,
			want: `missing effect "Fail"`,
		},
	}
	for _, tc := range checkReject {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := parser.Parse(tc.src)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			err = checker.Check(prog)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err %v, want substring %q", err, tc.want)
			}
		})
	}
}

// Regression test: `return` inside expression-position `if` (`let x = if ... { return ... }`)
// must unwind out of the enclosing fn (caught by #06 multisort / invalid_k_inverted).
func TestEarlyReturnInsideExpressionIf(t *testing.T) {
	src := `
def check {
    fn parse(x) {
        let pair = if x < 0 {
            if x == -1 {
                return "early:-1"
            }
            (x, 0)
        } else {
            (x, 1)
        }
        "ok:{pair:first()}:{pair:second()}"
    }
    fn : {
        "{self:parse(-1)}|{self:parse(5)}"
    }
}
entry prod check():
`
	_, _, val := runSource(t, src, "prod")
	if val.Display() != "early:-1|ok:5:1" {
		t.Fatalf("got %q, want %q", val.Display(), "early:-1|ok:5:1")
	}
}
