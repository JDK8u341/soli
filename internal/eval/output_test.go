package eval_test

import (
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
)

func TestTrailingDefOutputAndExactValueSemantics(t *testing.T) {
	src := `
def A(x) {
    x + 1
}

def B(x) {
    A(x)
}

def BSlot(x) {
    using A(x) -> a
    a
}

def C(x) {
    A(x):
}

def LazyBoom(x) {
    1 / x
}

def main {
    using LazyBoom(0) -> unused
    using B(1): -> node_a
    using BSlot(1): -> node_a2
    (
        is(node_a, A):,
        node_a == A(1),
        node_a.x,
        B(1)::,
        BSlot(1)::,
        is(node_a2, A):,
        C(1):,
        true ? B(1):: : 0,
        false ? 0 : B(1):.x
    )
}
entry main():
`
	_, rt, v := runSource(t, src, "")
	want := "(true, true, 1, 2, 2, true, 2, 2, 1)"
	if v.Display() != want {
		t.Fatalf("got %s, want %s", v.Display(), want)
	}
	d := rt.Program.Decls[0].(*ast.DefDecl)
	if d.Name != "A" || d.Result == nil {
		t.Fatalf("def A must store trailing expression directly in Result")
	}

	// Triggering a primitive returned by A(1): with a second `:` must still be rejected strictly.
	mustRuntimeErr(t, `def A(x) { x + 1 }; entry A(1)::`, "cannot apply `:` (__getvalue__) to Int")
}

func TestDefOutputScope(t *testing.T) {
	src := `
def Add(k) {
    using k + 1 -> base
    using 1 / 0 -> unused
    using base * 2 -> bias
    def plus(x) { x + bias }
    if k > 0 {
        plus(2):
    } else {
        self.k
    }
}
entry (Add(19):, Add(0):, Add(3).base)
`
	_, rt, v := runSource(t, src, "")
	if v.Display() != "(42, 0, 4)" {
		t.Fatalf("scope: %s", v.Display())
	}
	d := rt.Program.Decls[0].(*ast.DefDecl)
	if len(d.Usings) != 3 || len(d.Members) != 1 || d.Result == nil {
		t.Fatal("def must own its declarations and final trailing expression directly")
	}
}

func TestOutputForms(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"same line", `def Add(a,b) { using a+b -> r; r } entry Add(19,23):`, "42"},
		{"one guard", `def A(flag) { using 42 -> flag ? y
            flag ? y : 0 } entry (A(true):,A(false):)`, "(42, 0)"},
		{"two guards", `def A(flag) { using 42 -> flag ? x : y
            flag ? x : y } entry A(false):`, "42"},
		{"nested shadow", `def A { using 1 -> x
            def inner { using 2 -> x; x }
            (inner:, self.x)
        } entry (A:,A.x)`, "((2, 1), 1)"},
		{"tuple after nested data", `def A { def P(x)
                (P(1).x, P(2).x)
        } entry A:`, "(1, 2)"},
		{"tuple after bodyless zero-arg data", `def A { def P
                (P, 1)
        } entry A:`, "(P, 1)"},
		{"escaped callback", `def A(a) { using a*2 -> k
            def Add(b) { k+b }
            Add
        }
        def Apply(f,x) { f(x): }
        entry Apply(A(20):,2):`, "42"},
		{"blueprint alias", `def F(x) { x }
        def Main { using F -> f
            42 |> f
        } entry Main:`, "42"},
		{"fn and new are identifiers", `def fn(new) { new } entry fn(42):`, "42"},
		{"tail does not overwrite visible field", `def Count(n){ if n == 0 {0} else {Count(n-1):} }
            def Main { using Count(3) -> c
                if c: == 0 { c.n } else { -1 }
            } entry Main:`, "3"},
		{"dialogue", `def Reply(args) { using 42 -> res
             host.done(res)
        } entry host.args(Reply)`, "42"},
		{"local recursion", `def Sum(n) {
             def loop(i,acc) { i == 0 ? acc : loop(i-1,acc+i): }
             loop(n,0):
        } entry Sum(10000):`, "50005000"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, v := runSource(t, tc.src, "")
			if v.Display() != tc.want {
				t.Fatalf("got %s, want %s", v.Display(), tc.want)
			}
		})
	}
}

func TestRejectInvalidOutput(t *testing.T) {
	for _, src := range []string{
		`def A { fn : { 1 } }`,
		`def A { fn f(x) { x } }`,
		`def A { : { 1 } }`,
		`def A { : {} }`,
		`def A { :(x) { x } }`,
		`def A { 1; 2 }`,
		`def A { 1; using 3 -> x }`,
		`def A { 1; def B { 2 } }`,
	} {
		if _, err := parser.Parse(src); err == nil {
			t.Errorf("accepted invalid syntax: %s", src)
		}
	}
	for _, src := range []string{
		`def A { using 1 -> x; using 2 -> x; x }`,
		`def A { def F; def F; 1 }`,
	} {
		p, err := parser.Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		if checker.Check(p) == nil {
			t.Errorf("accepted duplicate declarations in %s", src)
		}
	}
	// Empty body `def Empty {}` is a valid data def with no default `:` output
	p, err := parser.Parse(`def Empty {}; entry Empty:`)
	if err != nil {
		t.Fatal(err)
	}
	if err := checker.Check(p); err != nil {
		t.Fatal(err)
	}
	if _, err := eval.New(p).RunEntry(""); err == nil || !strings.Contains(err.Error(), "has no default `:`") {
		t.Fatalf("expected no default `:` error on empty def, got %v", err)
	}
}
