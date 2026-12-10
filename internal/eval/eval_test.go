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
		{"hello_cnt.soli", "prod", "hello world\n1\n"},
		{"fib.soli", "prod", "fib(40) = 102334155\n"},
		{"qsort.soli", "prod", "sorted = [1, 1, 2, 3, 4, 5, 6, 9]\n"},
		{"nats.soli", "prod", "nats = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10]\n"},
		{"di_mock.soli", "prod", "[1] booting soli\n[2] graph ready\n"},
		{"di_mock.soli", "test", ""},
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

func TestUsingVsUsingNewMemoization(t *testing.T) {
	srcMemo := `
memo def fib(n)(
    using fib(n - 1) -> left;
    using fib(n - 2) -> right;
) {
    fn : {
        if n <= 1 { return n }
        left: + right:
    }
}
def main(using fib(20) -> ans;) { fn : { ans: } }
entry main():
`
	_, rtMemo, valMemo := runSource(t, srcMemo, "")
	if valMemo.Display() != "6765" {
		t.Fatalf("fib(20) = %s, want 6765", valMemo.Display())
	}
	if rtMemo.Stats.MemoHits == 0 {
		t.Fatalf("expected memo hits for `memo def fib(...)`, got 0")
	}

	srcNew := `
def fib(n)(
    using new fib(n - 1) -> left;
    using new fib(n - 2) -> right;
) {
    fn : {
        if n <= 1 { return n }
        left: + right:
    }
}
def main(using new fib(10) -> ans;) { fn : { ans: } }
entry main():
`
	_, rtNew, valNew := runSource(t, srcNew, "")
	if valNew.Display() != "55" {
		t.Fatalf("fib(10) with new = %s, want 55", valNew.Display())
	}
	if rtNew.Stats.MemoHits != 0 || rtNew.Stats.LocalNewNodes == 0 {
		t.Fatalf("expected 0 global memo hits and >0 local new nodes, got hits=%d new=%d", rtNew.Stats.MemoHits, rtNew.Stats.LocalNewNodes)
	}
}

func TestCycleDetection(t *testing.T) {
	src := `
def a(using b -> b;) { fn : { b: + 1 } }
def b(using a -> a;) { fn : { a: + 1 } }
def main(using a -> x;) { fn : { x: } }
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

func TestExplicitEffectBoundaryRejected(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "pure def using io",
			src: `
def bad(using io;) {
    fn : { io:println("sneaky"): }
}
entry bad():
`,
			want: "explicit effect boundary violation",
		},
		{
			name: "pure def with state",
			src: `
def bad {
    state x = 1
    fn : { x }
}
entry bad():
`,
			want: "cannot declare mutable state",
		},
		{
			name: "pure def using user effect def",
			src: `
effect[State] def cnt {
    state n = 0
    fn : { n }
}
def bad(using cnt;) {
    fn : { cnt: }
}
entry bad():
`,
			want: "explicit effect boundary violation",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := parser.Parse(tc.src)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			err = checker.Check(prog)
			if err == nil {
				t.Fatalf("expected static check error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got error %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestSharedSingletonAndMockCapture(t *testing.T) {
	src := `
effect[State] def cnt {
    state n = 0
    fn add() { n = n + 1 }
    fn :     { n }
}

effect[State] def svc_a(using cnt;) {
    fn bump() { cnt:add() }
}

effect[State] def svc_b(using cnt;) {
    fn bump() { cnt:add() }
}

effect[State] def mock_io {
    state captured = []
    effect[State] def println(v)(using v |> to_str -> s;) {
        fn : { captured = captured:push(s:) }
    }
    fn captured() { captured }
}

effect[IO, State] def main(
    using io;
    using svc_a;
    using svc_b;
    using cnt;
    using mock_io;
) {
    fn : {
        svc_a:bump()
        svc_b:bump()
        io:println("total={cnt:}"):
        mock_io:captured()
    }
}

entry test main(io = mock_io, cnt = new cnt):
`
	out, _, val := runSource(t, src, "test")
	if out != "" {
		t.Fatalf("expected mock_io to swallow stdout, got %q", out)
	}
	if val.Display() != `["total=2"]` {
		t.Fatalf("expected captured logs [\"total=2\"], got %s", val.Display())
	}
}

func TestRecordsPipesAndHigherOrder(t *testing.T) {
	pureSrc := `
def add(k) { fn :(x) { x + k } }
def is_even { fn :(x) { x % 2 == 0 } }
def sum_op { fn :(acc, x) { acc + x } }

def pipeline(
    using range:(1, 7) |> filter(is_even) |> map(add(10)) |> fold(0, sum_op) -> total;
    using #{ name = "Soli", total = total: } -> r;
    using r:#{ ver = 1 } -> r2;
) {
    fn : {
        "{r2:.name} v{r2:.ver}: {r2:.total}"
    }
}

entry pipeline():
`
	_, _, val := runSource(t, pureSrc, "")
	// Evens in 1..6 are [2, 4, 6]; +10 => [12, 14, 16]; sum = 42.
	if val.Display() != "Soli v1: 42" {
		t.Fatalf("got %q, want %q", val.Display(), "Soli v1: 42")
	}
}

func TestNestedDefLaziness(t *testing.T) {
	src := `
effect[State] def box {
    state fired = 0
    effect[State] def action(msg) {
        fn : {
            fired = fired + 1
            msg
        }
    }
    fn fired() { fired }
}

effect[State] def main(using box;) {
    fn : {
        // Creating nested def node does NOT execute it until ':' is applied
        box:action("unused")
        box:action("used"):
        box:fired()
    }
}

entry main():
`
	_, _, val := runSource(t, src, "")
	if val.Display() != "1" {
		t.Fatalf("expected action to fire exactly once, got %s", val.Display())
	}
}
