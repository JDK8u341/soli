package eval_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
)

func mustCheckErr(t *testing.T, src, wantSubstr string) {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("expected check error, got parse error: %v", err)
	}
	err = checker.Check(prog)
	if err == nil {
		t.Fatalf("expected check error containing %q, got nil", wantSubstr)
	}
	if !strings.Contains(err.Error(), wantSubstr) {
		t.Fatalf("check error = %q, want substring %q", err.Error(), wantSubstr)
	}
}

func mustRuntimeErr(t *testing.T, src, wantSubstr string) error {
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
	_, err = rt.RunEntry("")
	if err == nil {
		t.Fatalf("expected runtime error containing %q, got nil", wantSubstr)
	}
	if wantSubstr != "" && !strings.Contains(err.Error(), wantSubstr) {
		t.Fatalf("runtime error = %q, want substring %q", err.Error(), wantSubstr)
	}
	return err
}

// Group 01 (01a-01d): Triggering a retained node never mutates its parameter fields or cached slots.
func TestAudit01_RetainedNodeImmutabilityUnderTailCalls(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "01a direct self tail call",
			src: `
def Count(n) {
    if n == 0 { 0 } else { Count(n - 1): }
}
def main {
    using Count(3) -> c
    if c.n == 3 && c: == 0 { c.n } else { -1 }
}
entry main():`,
			want: "3",
		},
		{
			name: "01b named-arg self tail call",
			src: `
def Count(n) {
    if n == 0 { 0 } else { Count(n = n - 1): }
}
def main {
    using Count(3) -> c
    if c.n == 3 && c: == 0 { c.n } else { -1 }
}
entry main():`,
			want: "3",
		},
		{
			name: "01c using chain recursion",
			src: `
def Count(n) {
    using Count(n - 1) -> next
    if n == 0 { 0 } else { next: }
}
def main {
    using Count(3) -> c
    if c.n == 3 && c: == 0 { c.n } else { -1 }
}
entry main():`,
			want: "3",
		},
		{
			name: "01d cached lazy slot preserved after trigger",
			src: `
def Count(n) {
    using n * 2 -> twice
    if n == 0 { 0 } else { Count(n - 1): }
}
def main {
    using Count(3) -> t
    if t.twice == 6 && t: == 0 { (t.n, t.twice) } else { (-1, -1) }
}
entry main():`,
			want: "(3, 6)",
		},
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

// Group 02 (02a-02g): Pure structural streams (no `new`), memo referential transparency, and single-node `:` memoization.
func TestAudit02_PureStreamsMemoAndSingleNodeMemoization(t *testing.T) {
	t.Run("02a-02e stream equality invariant under memo", func(t *testing.T) {
		src := `
memo def TailMemo(s) { s.tail }
def TailPlain(s) { s.tail }
def main {
    using stream.nats(0) -> a
    using stream.nats(0) -> b
    (
        a == b,
        a.tail == b.tail,
        TailMemo(a): == a.tail,
        TailMemo(b): == b.tail,
        TailPlain(a): == a.tail,
        TailPlain(b): == b.tail,
        if TailMemo(a): == a.tail { TailMemo(b): == b.tail } else { false }
    )
}
entry main():`
		_, _, v := runSource(t, src, "")
		want := "(true, true, true, true, true, true, true)"
		if v.Display() != want {
			t.Fatalf("got %s, want %s", v.Display(), want)
		}
	})

	t.Run("02f-02g single retained node memoizes its `:` output", func(t *testing.T) {
		src := `
def P(x)
def G(x) {
    using x + 1 -> y
    P(y)
}
def main {
    using G(41) -> g
    (g: == g:, g:.x)
}
entry main():`
		_, rt, v := runSource(t, src, "")
		if v.Display() != "(true, 42)" {
			t.Fatalf("got %s, want (true, 42)", v.Display())
		}
		if rt.Stats.ThunksForced != 2 {
			t.Fatalf("expected single-node `g:` memoization (ThunksForced == 2), got %d", rt.Stats.ThunksForced)
		}
	})

	t.Run("new keyword removed and usable as identifier", func(t *testing.T) {
		src := `
def new(x) { x + 1 }
entry new(41):`
		_, _, v := runSource(t, src, "")
		if v.Display() != "42" {
			t.Fatalf("got %s, want 42", v.Display())
		}
	})
}

// Group 03 (03a-03d): `using F -> f` preserves blueprint without implicit 0-arg instantiation.
func TestAudit03_UsingBlueprintAlias(t *testing.T) {
	src := `
def F(x) { x }
def main {
    def LocalF(x) { x }
    using F -> f1
    using LocalF -> f2
    using true ? F : F -> f3
    (42 |> F, 42 |> f1, 42 |> f2, 42 |> f3, f1(7):)
}
entry main():`
	_, _, v := runSource(t, src, "")
	if v.Display() != "(42, 42, 42, 42, 7)" {
		t.Fatalf("got %s, want (42, 42, 42, 42, 7)", v.Display())
	}
}

// Group 04 (04a-04b): Strict `:` rejects primitives uniformly (both fields and lazy slots) and rejects `:method` syntax.
func TestAudit04_StrictColonAndZeroMethodSyntax(t *testing.T) {
	t.Run("04a lazy slot holding Int rejects colon", func(t *testing.T) {
		src := `
def X(n) { using n -> lazy_n }
def main { using X(42) -> x; x.lazy_n: }
entry main():`
		mustRuntimeErr(t, src, "cannot apply `:` (__getvalue__) to Int")
	})

	t.Run("04b direct field holding Int rejects colon", func(t *testing.T) {
		src := `
def X(n) { using n -> lazy_n }
def main { using X(42) -> x; x.n: }
entry main():`
		mustRuntimeErr(t, src, "cannot apply `:` (__getvalue__) to Int")
	})

	t.Run("primitives reject colon uniformly", func(t *testing.T) {
		for _, expr := range []string{`42:`, `"hi":`, `[1, 2]:`, `(1, 2):`, `true:`, `nil:`} {
			mustRuntimeErr(t, `entry `+expr, "cannot apply `:` (__getvalue__) to")
		}
	})

	t.Run("legacy method syntax rejected at parse time", func(t *testing.T) {
		for _, src := range []string{
			`entry [1, 2]:len()`,
			`entry option:some(1)`,
			`entry "abc":upper()`,
			`entry host:done()`,
		} {
			if _, err := parser.Parse(src); err == nil {
				t.Fatalf("expected parse error for legacy method syntax %q", src)
			}
		}
	})
}

// Group 05 (05a-05g): Uniform strictness at def construction vs laziness when unused & `nil` validity.
func TestAudit05_UniformStrictnessAndUncreatedGuards(t *testing.T) {
	t.Run("05a-05c unused uncreated slot stays lazy, used blocks, ready nil succeeds", func(t *testing.T) {
		srcOK := `
def Foo(n) { 42 }
def caseA(flag) {
    using 10 -> flag ? b
    using Foo(b) -> f
    flag ? f: : 99
}
def caseC {
    using nil -> true ? b
    using Foo(b) -> f
    f:
}
entry (caseA(false):, caseC():)`
		_, _, v := runSource(t, srcOK, "")
		if v.Display() != "(99, 42)" {
			t.Fatalf("got %s, want (99, 42)", v.Display())
		}

		srcBlock := `
def Foo(n) { 42 }
def caseB {
    using 10 -> false ? b
    using Foo(b) -> f
    f:
}
entry caseB():`
		mustRuntimeErr(t, srcBlock, "was not created")
	})

	t.Run("05d-05g nested def and top def uniformly strict at construction", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			src  string
		}{
			{
				"05d nested def direct uncreated slot",
				`def main {
    using 10 -> false ? b
    def pick(x, y) { x }
    self.pick(42, b):
}
entry main():`,
			},
			{
				"05e nested def expression with uncreated slot",
				`def main {
    using 10 -> false ? b
    def pick(x, y) { x }
    self.pick(42, b + 0):
}
entry main():`,
			},
			{
				"05f nested def alias of uncreated slot",
				`def main {
    using 10 -> false ? b
    using b + 0 -> c
    def pick(x, y) { x }
    self.pick(42, c):
}
entry main():`,
			},
			{
				"05g top def uncreated slot",
				`def Pick(x, y) { x }
def main {
    using 10 -> false ? b
    Pick(42, b):
}
entry main():`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				mustRuntimeErr(t, tc.src, "was not created")
			})
		}
	})
}

// Group 06 (06a-06d): Exclusive `using` Hit Checker (rejects >= 2 true guards, order-independent).
func TestAudit06_UsingHitChecker(t *testing.T) {
	t.Run("06a-06b two true guards targeting same slot rejected regardless of order", func(t *testing.T) {
		src1 := `
def A {
    using 1 -> true ? x
    using 2 -> true ? x
    x
}
entry A:`
		mustRuntimeErr(t, src1, "matched multiple branches")

		src2 := `
def B {
    using 2 -> true ? x
    using 1 -> true ? x
    x
}
entry B:`
		mustRuntimeErr(t, src2, "matched multiple branches")
	})

	t.Run("06c two true guards reject even when one source would fail", func(t *testing.T) {
		src := `
def C {
    using 10 -> false ? missing
    using missing -> true ? x
    using 42 -> true ? x
    x
}
entry C:`
		mustRuntimeErr(t, src, "matched multiple branches")
	})

	t.Run("06d mutually exclusive guards succeed regardless of order", func(t *testing.T) {
		src := `
def Pick(flag) {
    using 100 / 0 -> flag ? x
    using 42 -> !flag ? x
    x
}
def PickRev(flag) {
    using 42 -> !flag ? x
    using 100 / 0 -> flag ? x
    x
}
entry (Pick(false):, PickRev(false):)`
		_, _, v := runSource(t, src, "")
		if v.Display() != "(42, 42)" {
			t.Fatalf("got %s, want (42, 42)", v.Display())
		}
	})
}

// Group 07 (07a-07e): Alias cycle detection & parameterized `self:` cycle detection.
func TestAudit07_AliasAndSelfCycles(t *testing.T) {
	t.Run("07a unused alias cycle stays lazy", func(t *testing.T) {
		src := `
def A {
    using b -> a
    using a -> b
    42
}
entry A:`
		_, _, v := runSource(t, src, "")
		if v.Display() != "42" {
			t.Fatalf("got %s, want 42", v.Display())
		}
	})

	t.Run("07b demanded alias cycle raises CycleError", func(t *testing.T) {
		src := `
def A {
    using b -> a
    using a -> b
    a
}
entry A:`
		err := mustRuntimeErr(t, src, "CycleError")
		var cyc *eval.CycleError
		if !errors.As(err, &cyc) {
			t.Fatalf("expected *eval.CycleError, got %T: %v", err, err)
		}
	})

	t.Run("07c arithmetic cycle raises CycleError", func(t *testing.T) {
		src := `
def A {
    using b + 1 -> a
    using a -> b
    a
}
entry A:`
		err := mustRuntimeErr(t, src, "CycleError")
		var cyc *eval.CycleError
		if !errors.As(err, &cyc) {
			t.Fatalf("expected *eval.CycleError, got %T: %v", err, err)
		}
	})

	t.Run("07d parameterized self: cycle raises CycleError (entry, IR call, and via using slot)", func(t *testing.T) {
		for _, tc := range []struct{ name, src string }{
			{"direct entry", `def Loop(x) { self: }; entry Loop(1):`},
			{"via IR caller", `def Loop(x) { self: }; def main { Loop(1): }; entry main():`},
			{"via using slot", `def Loop(x) { using self: -> k; k }; def main { Loop(1): }; entry main():`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := mustRuntimeErr(t, tc.src, "CycleError")
				var cyc *eval.CycleError
				if !errors.As(err, &cyc) {
					t.Fatalf("expected *eval.CycleError, got %T: %v", err, err)
				}
			})
		}
	})

	t.Run("07e zero-arg singleton self: cycle raises CycleError", func(t *testing.T) {
		src := `def Loop0 { self: }; entry Loop0:`
		err := mustRuntimeErr(t, src, "CycleError")
		var cyc *eval.CycleError
		if !errors.As(err, &cyc) {
			t.Fatalf("expected *eval.CycleError, got %T: %v", err, err)
		}
	})
}

// Group 08 (08a-08b): Default parameter expression scoping (no own using slot / self / own or later param / nested def).
func TestAudit08_DefaultParamScopeChecker(t *testing.T) {
	t.Run("08a valid default referencing earlier param and outer scope", func(t *testing.T) {
		src := `
def Outer {
    using 100 -> bias
    def X(a, b = a * 2 + bias)
    X(5).b
}
entry Outer:`
		_, _, v := runSource(t, src, "")
		if v.Display() != "110" {
			t.Fatalf("got %s, want 110", v.Display())
		}
	})

	t.Run("08b invalid defaults rejected statically without Go panic", func(t *testing.T) {
		mustCheckErr(t, `def X(a, b = twice) { using a * 2 -> twice; b }; entry X(5):`, "cannot reference using slot")
		mustCheckErr(t, `def X(a, b = self) { b }; entry X(5):`, "cannot reference `self`")
		mustCheckErr(t, `def X(a = b, b = 1) { a }; entry X():`, "before initialization")
		mustCheckErr(t, `def X(a = a) { a }; entry X():`, "before initialization")
		mustCheckErr(t, `def X(a, b = sub) { def sub { 1 }; b }; entry X(5):`, "cannot reference nested def")
	})
}

// Group 09 (09a-09b): Custom user `def host` cannot spoof Dialogue stdout I/O.
func TestAudit09_HostIdentityCannotBeSpoofed(t *testing.T) {
	srcSpoof := `
def host {
    def write_stdout(data, then)
    def done(value = nil)
}
entry host.write_stdout("spoofed\n", host.done())`
	stdout, _, val := runSource(t, srcSpoof, "")
	if stdout != "" {
		t.Fatalf("user-defined `def host` spoofed Dialogue stdout: got %q, want empty", stdout)
	}
	if !strings.Contains(val.Display(), "write_stdout") {
		t.Fatalf("expected plain Node value from shadowed host, got %s", val.Display())
	}

	srcReal := `entry host.write_stdout("real\n", host.done(7))`
	stdout2, _, val2 := runSource(t, srcReal, "")
	if stdout2 != "real\n" || val2.Display() != "7" {
		t.Fatalf("canonical host failed: out=%q val=%s", stdout2, val2.Display())
	}
}

// Group 10 (10a): Equality consistency across `memo def`, `1 == 1.0`, and `list.distinct`.
func TestAudit10_MemoEqualityAndDistinctConsistency(t *testing.T) {
	src := `
def A(x)
memo def B(x)
memo def TypeOf(x) { type_of(x): }

def main {
    [
        1 == 1.0,
        A(1) == A(1.0),
        B(1) == B(1.0),
        list.len(list.distinct([A(1), A(1.0)]):): == 1,
        list.len(list.distinct([B(1), B(1.0)]):): == 1,
        TypeOf(1): == "Int" && TypeOf(1.0): == "Float"
    ]
}
entry main():`
	_, _, v := runSource(t, src, "")
	want := "[true, true, true, true, true, true]"
	if v.Display() != want {
		t.Fatalf("got %s, want %s", v.Display(), want)
	}
}

// Group 11 (11a): Same-level collisions between params, using slots, and nested defs rejected; inner shadowing allowed.
func TestAudit11_SameLevelCollisionsRejectedInnerShadowingAllowed(t *testing.T) {
	mustCheckErr(t, `def F(x) { using 123 -> x; x }; entry F(42):`, "conflicts with parameter")
	mustCheckErr(t, `def F(x) { def x { 1 }; x }; entry F(42):`, "conflicts with parameter")
	mustCheckErr(t, `def F { using 1 -> x; def x { 2 }; x }; entry F:`, "conflicts with using target")

	// Inner nested def lexical shadowing remains legal and clean
	srcShadow := `
def F(x) {
    def inner {
        using 100 -> x
        x
    }
    (inner:, x)
}
entry F(42):`
	_, _, v := runSource(t, srcShadow, "")
	if v.Display() != "(100, 42)" {
		t.Fatalf("got %s, want (100, 42)", v.Display())
	}
}
