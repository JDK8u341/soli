package eval_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
)

func TestMemoIsAnIdentifier(t *testing.T) {
	_, _, v := runSource(t, `def memo(memo) { memo + 1 }
entry memo(41):`, "")
	if v.Display() != "42" {
		t.Fatal(v.Display())
	}
	for _, src := range []string{"memo def Old(x) { x }", "def M { memo def Old(x) { x } }"} {
		if _, err := parser.Parse(src); err == nil {
			t.Fatalf("accepted %s", src)
		}
	}
}

func TestAutoMemoRecursion(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"direct", `def F(n) { n < 2 ? n : F(n-1): + F(n-2): }
entry F(40):`, "102334155"},
		{"nested", `def Scale(k) {
    def F(n) { n < 2 ? k*n : F(n-1): + F(n-2): }
    F(30):
}
entry (Scale(2):, Scale(3):)`, "(1664080, 2496120)"},
		{"mutual", `def A(n) { n < 2 ? n : B(n-1): + B(n-2): }
def B(n) { n < 2 ? n : A(n-1): + A(n-2): }
entry A(30):`, "832040"},
		{"two args", `def Choose(n,k) { k == 0 || k == n ? 1 : Choose(n-1,k-1): + Choose(n-1,k): }
entry Choose(30,15):`, "155117520"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, rt, got := runSource(t, tc.src, "")
			if got.Display() != tc.want || rt.Stats.AutoHits < 10 || rt.Stats.AutoMisses > 300 {
				t.Fatalf("got %s, stats %+v", got.Display(), rt.Stats)
			}
		})
	}
}

func TestAutoMemoExactSmallKeys(t *testing.T) {
	_, rt, v := runSource(t, `
def Kind(x) { type_of(x): }
def Str(x) { to_str(x): }
def Pick(a,b="c") { a }
def A(x)
def B(x)
def IsA(p) { is(p,A): }
entry (Kind(1):,Kind(1.0):,Str(0.0):,Str(-0.0):,
       Pick("ab","c"):,Pick("a","bc"):,Pick("ab"):,Pick(b="c",a="ab"):,
       IsA(A(1)):,IsA(B(1)):,IsA(B(1)):)`, "")
	if v.Display() != `("Int", "Float", "0", "-0", "ab", "a", "ab", "ab", true, false, false)` || rt.Stats.AutoHits < 2 {
		t.Fatalf("got %s, stats %+v", v.Display(), rt.Stats)
	}
}

func TestAutoMemoBypassesGraphValues(t *testing.T) {
	_, rt, v := runSource(t, `
def Box(x)
def Id(x) { x }
def Get(n) { type_of(n:): }
def Lazy(x) { using 1/0 -> bad
    x
}
def Main {
    using to_float("NaN"): -> nan
    using Box(nan) -> a
    using Box(nan) -> b
    (a == b, Id(a): == Id(b):, Id([nan]): == Id([nan]):,
     Get(list.concat()):,Get(bytes.concat()):,Get(list.concat()):,
     Id(list.len): == Id(str.len):, Id(Lazy(42))::, Id(Lazy(42))::)
}
entry Main:`, "")
	if v.Display() != `(false, false, false, "List", "Bytes", "List", false, 42, 42)` || rt.Stats.AutoHits != 1 {
		t.Fatalf("got %s, stats %+v", v.Display(), rt.Stats)
	}
}

func TestAutoMemoTailActivation(t *testing.T) {
	_, rt, v := runSource(t, `
def Sum(i,total) {
    def Add(x) { i+x }
    i == 0 ? total : Sum(i-1,total+Add(0):):
}
def Run { Sum(10000,0): }
entry Run:`, "")
	if v.Display() != "50005000" || rt.Stats.AutoEvictions != 0 || rt.Stats.AutoHits != 0 {
		t.Fatalf("tail reuse crossed parent activations: %s, %+v", v.Display(), rt.Stats)
	}
}

func TestAutoMemoBounded(t *testing.T) {
	_, rt, v := runSource(t, `
def Inc(n) { n == 0 ? 0 : Inc(n-1): + 1 }
entry (list.last(map(range(10000):,Inc):):,Inc(1):)`, "")
	if v.Display() != "(9999, 1)" || rt.Stats.AutoEvictions == 0 || len(rt.Memo) > 10 {
		t.Fatalf("expected eviction and safe recomputation, got %s, %+v", v.Display(), rt.Stats)
	}
}

func TestAutoMemoDialogueReplaysCommands(t *testing.T) {
	prog, err := parser.Parse(`
def After(value) { host.write_stdout(value,host.done(value)) }
def Request(k) { host.env_get(k,After) }
def Main { Request("TEST"): }
entry Main:`)
	if err != nil {
		t.Fatal(err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatal(err)
	}
	rt := eval.New(prog)
	var out bytes.Buffer
	rt.Stdout = &out
	reads := 0
	rt.EnvLookup = func(key string) (string, bool) {
		if key != "TEST" {
			t.Fatalf("wrong key %s", key)
		}
		reads++
		return strings.Repeat("x", reads), true
	}
	for _, want := range []string{"x", "xx"} {
		got, err := rt.RunEntry("")
		if err != nil {
			t.Fatal(err)
		}
		if got.Display() != want {
			t.Fatalf("got %s, want %s", got.Display(), want)
		}
	}
	if reads != 2 || out.String() != "xxx" {
		t.Fatalf("reads=%d stdout=%q", reads, out.String())
	}
}

func TestAutoMemoSizeLimits(t *testing.T) {
	for _, tc := range []struct {
		name    string
		program string
		hits    int64
	}{
		{"full key", `def F(x) { x }
entry (F("$"):, F("$"):)`, 1},
		{"large key", `def F(x) { x }
entry (F("$a"):, F("$a"):)`, 0},
		{"full result", `def F(x) { "$ab" }
entry (F(1):, F(1):)`, 1},
		{"large result", `def F(x) { "$abc" }
entry (F(1):, F(1):)`, 0},
		{"node result", `def Box(x)
def F(x) { Box(x) }
entry (F(1):, F(1):)`, 0},
		{"NaN result", `def F(x) { to_float("NaN"): }
entry (F(1):, F(1):)`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.ReplaceAll(tc.program, "$", strings.Repeat("a", 62))
			_, rt, _ := runSource(t, src, "")
			if rt.Stats.AutoHits != tc.hits {
				t.Fatalf("want %d hits, got %+v", tc.hits, rt.Stats)
			}
		})
	}
}

func TestAutoMemoRetriesFailedCalls(t *testing.T) {
	prog, err := parser.Parse(`def Bad(n) { 1/n }
entry Bad(0):`)
	if err != nil {
		t.Fatal(err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatal(err)
	}
	rt := eval.New(prog)
	for i := 0; i < 2; i++ {
		if _, err := rt.RunEntry(""); err == nil || !strings.Contains(err.Error(), "division by zero") {
			t.Fatalf("expected division error, got %v", err)
		}
	}
	if rt.Stats.AutoHits != 0 || rt.Stats.AutoMisses != 2 {
		t.Fatalf("unexpected stats: %+v", rt.Stats)
	}
}
