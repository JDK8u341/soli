package eval_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
)

func runSource(t *testing.T, src string, entry string) (string, *eval.Runtime, eval.Value) {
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

func TestExamples(t *testing.T) {
	cases := []struct {
		file   string
		entry  string
		expect string
	}{
		{"fib.soli", "prod", "fib(40) = 102334155\n"},
		{"qsort.soli", "prod", "sorted = [1, 1, 2, 3, 4, 5, 6, 9]\n"},
		{"nats.soli", "prod", "nats = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10]\n"},
		{"outputs.soli", "prod", "42\n"},
	}

	for _, tc := range cases {
		t.Run(tc.file+"/"+tc.entry, func(t *testing.T) {
			p := filepath.Join("..", "..", "examples", tc.file)
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("read %s: %v", p, err)
			}
			out, rt, _ := runSource(t, string(data), tc.entry)
			if out != tc.expect {
				t.Fatalf("got output %q, want %q", out, tc.expect)
			}
			if tc.file == "fib.soli" && rt.Stats.MemoHits < 35 {
				t.Fatalf("expected strong memoization on fib(40), got memo_hits=%d", rt.Stats.MemoHits)
			}
		})
	}
}

func TestMemoDefVsOrdinaryDef(t *testing.T) {
	srcMemo := `
memo def fib(n) {
    using fib(n - 1) -> left
    using fib(n - 2) -> right
    if n <= 1 { n } else { left: + right: }
}
def main { using fib(20) -> ans; ans: }
entry main():
`
	_, rtMemo, valMemo := runSource(t, srcMemo, "")
	if valMemo.Display() != "6765" {
		t.Fatalf("fib(20) = %s, want 6765", valMemo.Display())
	}
	if rtMemo.Stats.MemoHits == 0 {
		t.Fatalf("expected memo hits for `memo def fib(...)`, got 0")
	}

	srcPlain := `
def fib(n) {
    using fib(n - 1) -> left
    using fib(n - 2) -> right
    if n <= 1 { n } else { left: + right: }
}
def main { using fib(10) -> ans; ans: }
entry main():
`
	_, rtPlain, valPlain := runSource(t, srcPlain, "")
	if valPlain.Display() != "55" {
		t.Fatalf("fib(10) without memo = %s, want 55", valPlain.Display())
	}
	if rtPlain.Stats.MemoHits != 0 {
		t.Fatalf("expected 0 global memo hits for non-memo parameterized def, got hits=%d", rtPlain.Stats.MemoHits)
	}
}

func TestCycleDetection(t *testing.T) {
	src := `
def a(using b -> b;) { b: + 1 }
def b(using a -> a;) { a: + 1 }
def main(using a -> x;) { x: }
entry main():
`
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatalf("check error: %v", err)
	}
	rt := eval.New(prog)
	_, err = rt.RunEntry("")
	var cyc *eval.CycleError
	if !errors.As(err, &cyc) {
		t.Fatalf("expected CycleError, got %v", err)
	}
	if !strings.Contains(cyc.Error(), "CycleError") {
		t.Fatalf("unexpected cycle message: %v", cyc)
	}
}

func TestDefDataConstructorsPipesAndHigherOrder(t *testing.T) {
	pureSrc := `
def add(k) {
    def apply(x) { x + k }
    apply
}
def is_even(x) { x % 2 == 0 }
def sum_op(acc, x) { acc + x }
def Report(name, total, ver = 0)

def pipeline {
    using range(1, 7): |> filter(is_even) |> map(add(10):) |> fold(0, sum_op) -> total
    using Report(name = "Soli", total = total) -> r
    using r(ver = 1) -> r2
    "{r2.name} v{r2.ver}: {r2.total}"
}

entry pipeline():
`
	_, _, val := runSource(t, pureSrc, "")
	if val.Display() != "Soli v1: 42" {
		t.Fatalf("got %q, want %q", val.Display(), "Soli v1: 42")
	}
}

func TestNestedDefLaziness(t *testing.T) {
	src := `
def box {
    def boom { panic("unforced nested def must not run"): }
    def ok(v) { v * 2 }
}

def main {
    using box.boom -> unused_thunk
    using box.ok(21) -> used
    if false { unused_thunk: } else { used: }
}

entry main():
`
	_, rt, val := runSource(t, src, "")
	if val.Display() != "42" {
		t.Fatalf("expected 42, got %s", val.Display())
	}
	if rt.Stats.ThunksForced != 1 {
		t.Fatalf("expected ThunksForced == 1, got %d", rt.Stats.ThunksForced)
	}
}
