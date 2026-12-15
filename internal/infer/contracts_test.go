package infer

import (
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/eval"
)

// Keep trusted boundary coverage in sync with the evaluator. Variable
// arities and dependent results are covered by behavior tests separately.
func TestNativeContracts(t *testing.T) {
	rt := eval.New(&ast.Program{})
	seen := map[string]bool{}
	var walk func(string, map[string]*eval.BuiltinDef)
	walk = func(prefix string, defs map[string]*eval.BuiltinDef) {
		for k, b := range defs {
			name := prefix + k
			seen[name] = true
			sig, ok := native[name]
			if !ok {
				t.Errorf("missing contract for %s", name)
				continue
			}
			if n := b.ParamCount; n >= 0 && len(strings.Fields(sig)) != n+1 {
				t.Errorf("arity mismatch %s: %d vs %s", name, n, sig)
			}
			walk(name+".", b.Nested)
		}
	}
	walk("", rt.Builtins)
	for _, name := range []string{"list", "str"} {
		walk(name+".", rt.TopDefs[name].BuiltinNested)
	}
	for k := range native {
		if !seen[k] && !strings.HasPrefix(k, "$") {
			t.Errorf("orphan contract %s", k)
		}
	}
}

func TestCorrelations(t *testing.T) {
	for _, test := range []struct{ src, want string }{
		{`def apply(f){f(2):}
 def choose(r){
   def use(x){r.value+x}
   is(r,result.ok): ? apply(use): : 0
 }
 entry choose(parse_int("1"):):`, "Int"},
		{`def choose(x){x>0 ? (1,"OK") : (2,10,20)}
 def dispatch(cmd) {
   using tuple.first(cmd): -> tag
   tag==1 ? str.len(tuple.second(cmd):): : tuple.get(cmd,2):
 }
 entry dispatch(choose(3):):`, "Int"},
		{`def choose(x){x>0 ? (1,) : (1, "ok")}
 def get(t) {
   using tuple.len(t):==1 -> small
   using tuple.second(t): -> payload
   small ? "none" : payload
 }
 entry get(choose(1):):`, "Str"},
		{`def inc(x){x+1}
 def dec(x){x-1}
 def pick(n){n>0 ? inc : dec}
 entry [2,3] |> map(pick(2):)`, "List<Int>"},
		{`def read(p){p.y}
 def P(y)
 def Q(y)
 entry [P(1),Q("s")] |> map(read)`, "List<Int | Str>"},
		{`def spin(f,x,n){n<=0 ? x : spin(f,f(x):,n-1):}
 def toggle(x){type_of(x):=="Int" ? "s" : 1}
 entry spin(toggle,1,4):`, "Int | Str"},
	} {
		got, err := check(t, test.src)
		if err != nil || !strings.HasSuffix(got, "entry default : "+test.want) {
			t.Errorf("%s\n%s\n%v", test.src, got, err)
		}
	}
}

func TestMultiUseIsolation(t *testing.T) {
	for _, src := range []string{
		`def test(r){
    using r.value -> v
    (is(r,result.ok): ? v : 0, v)
  }
  entry test(parse_int("1"):):`,
		`def F(x){x+1}
  def G(x){x+"!"}
  def choose(n){n>0 ? F : G}
  entry [1] |> map(choose(2):)`,
		`def make(k){def f(x){k+x}
  f}
  entry (map([1],make(1):):,map([1],make("x"):):)`,
		`def test(c){using c ? (true,1) : (false,"s") -> (ok,v)
  ok ? 0 : v+1}
  entry test(1==1):`,
	} {
		if got, err := check(t, src); err == nil {
			t.Errorf("unexpected success %s\n%s", src, got)
		}
	}
}
