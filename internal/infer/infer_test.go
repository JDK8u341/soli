package infer

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/loader"
	"github.com/JDK8u341/soli/internal/parser"
)

func check(t *testing.T, src string) (string, error) {
	t.Helper()
	p, err := parser.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if err = checker.Check(p); err != nil {
		t.Fatal(err)
	}
	lines, err := Infer(p)
	return strings.Join(lines, "\n"), err
}

func TestInstances(t *testing.T) {
	for _, tt := range []struct{ name, src, want string }{
		{"custom discriminator", `def isText(v){type_of(v): == "Str"}
 def lift(x){isText(x): ? str.len(x): : x + 1}
 entry [1,"xx"] |> map(lift)`, "List<Int>"},
		{"correlated addition", `def twice(x){x+x}
 entry [1,"s"] |> map(twice)`, "List<Int | Str>"},
		{"union", `def choose(x) { x>0 ? 42 : "negative" }
 entry choose(1):`, "Int | Str"},
		{"polymorphism", `def add(x,y) { x+y }
 entry (add(1,2):,add(1.5,2):,add("one","two"):)`, "(Int, Float, Str)"},
		{"fresh", `def swap(p){using p -> (a,b)
 (b,a)}
 entry (swap((1,"s")):, swap((false,1)):)`, "((Str, Int), (Int, False))"},
		{"higher order twice", `def twice(f,x){f(f(x):):}
 def wrap(x){[x]}
 entry twice(wrap,1):`, "List<List<Int>>"},
		{"captured", `def make(k) {def add(x){x+k}
 add}
 def apply(f,x){f(x):}
 entry (apply(make(1):,1):, apply(make("a"):,"b"):)`, "(Int, Str)"},
		{"recursive callback", `def step(f,x,n) {n<=0 ? x : step(f,f(x):,n-1):}
 def inc(x){x+1}
 entry step(inc,0,4):`, "Int"},
		{"recursive higher order back edge", `def run(f,n){f(n):}
 def loop(n){n==0 ? 0 : run(loop,n-1):}
 entry run(loop,4):`, "Int"},
		{"recursive map", `def walk(xs) { list.is_empty(xs): ? 0 : 1 + walk(list.tail(xs):): }
 entry [[1],[2,3]] |> map(walk)`, "List<Int>"},
		{"mutual", `def odd(x){x==0 ? false : even(x-1):}
 def even(x){x==0 ? true : odd(x-1):}
 entry (even(2):,odd(2):)`, "(Bool, Bool)"},
		{"unproductive", `def again(x){again(x):}
 entry again(1):`, "Never"},
		{"stream", `def nats(head) {using nats(head+1) -> tail}
 entry nats(1).tail.tail.head`, "Int"},
		{"nested stream", `def double(x){x*2}
 entry stream.take(4,stream.map(double,stream.nats(1))):`, "List<Int>"},
		{"structural", `def P(x,y)
 def Other(x)
 def get(p){p.x}
 entry (get(P(1,2)):,get(Other("s")):)`, "(Int, Str)"},
		{"named default update", `def P(x,y=x){x+y}
 def main{using P(x=2) -> p
 p(y=3.5):}
 entry main:`, "Float"},
		{"wrapped node", `def twice(x){x*2}
 def wrap(x){twice(x)}
 entry (wrap(1):,wrap(1)::)`, "(Node<twice(Int)>, Int)"},
		{"empty list growth", `def go(xs,n){ n==0 ? xs : go(list.push(xs,n):,n-1): }
 entry go([],4):`, "List<Int>"},
		{"heterogeneous", `entry [1,"x",true,nil]`, "List<Int | Nil | Str | True>"},
		{"nil refinement", `def f(x){is_nil(x): ? 0 : x+1}
 entry f(find([1],int.is_odd):):`, "Int"},
		{"result", `def r(s){using parse_int(s): -> x
 result.is_err(x): ? 0 : x.value + 1}
 entry r("1"):`, "Int"},
		{"lazy projection", `def r(s){using parse_int(s): -> x
 using x.value -> payload
 !is(x,result.ok): ? 0 : payload+1}
 entry r("1"):`, "Int"},
		{"tagged tuple", `def parse(x){x>0 ? (true,x) : (false,"invalid")}
 def test(x){using parse(x): -> (ok,value)
 ok ? value + 1 : str.len(value):}
 entry test(2):`, "Int"},
		{"tag", `def f(x){type_of(x):=="Str" ? str.len(x): : x + 1}
 entry [1,"xy"] |> map(f)`, "List<Int>"},
		{"guarded", `def route(c){using 1 -> c ? x
 using "no" -> !c ? x
 x}
 entry route(1<2):`, "Int | Str"},
		{"compose", `def inc(x){x+1}
 entry [1,2] |> map(compose(to_str,inc):)`, "List<Str>"},
		{"fold", `def step(a,x){list.push(a,x):}
 entry [1,2] |> fold([],step)`, "List<Int>"},
		{"constant tuple index", `entry (1,"a") |> tuple.get(1)`, "Str"},
		{"same name", `def F(n){using F(n-1) -> F
 n<=0 ? 0 : F: + n}
 entry F(4):`, "Int"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := check(t, tt.src)
			if err != nil || !strings.HasSuffix(got, "entry default : "+tt.want) {
				t.Fatalf("wanted %s, got %s (%v)", tt.want, got, err)
			}
		})
	}
}

func TestReject(t *testing.T) {
	for _, tt := range []struct{ name, src, want string }{
		{"ordering", `def key(x){int.abs(x)}
 entry [1,2] |> sort_by(key)`, "cannot order"},
		{"nested order", `entry [("a",1)] < [("b",true)]`, "cannot order"},
		{"predicate", `def ev(n){int.is_even(n)}
 entry [1,2] |> filter(ev)`, "filter predicate expects Bool"},
		{"assert", `entry assert(int.is_even(3)):`, "expects Bool"},
		{"guard", `def F(x){using "x" -> x ? result
 result}
 entry F(1):`, "guard expects Bool"},
		{"condition", `entry option.none ? 1 : 0`, "conditional expects Bool"},
		{"equality", `entry list.len([]) == 0`, "incompatible equality"},
		{"observer", `entry result.is_ok(parse_int("1")):`, "constructor"},
		{"def depth", `def A(x){x}
 entry A(1)::`, "cannot trigger Int"},
		{"data", `def P(x)
 entry P(1):`, "no ':' output"},
		{"bad callback", `entry [1] |> map(option.some)`, "no ':' output"},
		{"unknown member", `def get(p){p.x}
 def Y(y)
 entry get(Y(1)):`, "no member"},
		{"invalid union", `def F(x){x>0 ? 42 : "negative"}
 entry F(1): + 2`, "operator +"},
		{"narrow wrong", `def F(n){using parse_int(n): -> x
 is(x,result.err): ? x.value : 0}
 entry F("0"):`, "no member"},
		{"shadow predicate", `def test(x){def is_nil(a){true}
 is_nil(x): ? 0 : x + 1}
 entry test(find([1],int.is_even):):`, "operator +"},
		{"growth", `def f(x,n){n<=0 ? x : f([x],n-1):}
 entry f(1,5):`, "inference limit"},
		{"bad second call", `def twice(f,x){f(f(x):):}
 entry twice(int.is_even,2):`, "expects Int"},
		{"recursive error", `def first(n){n==0 ? "str" : second(n-1):}
 def second(n){n==0 ? 1 : first(n-1):}
 entry first(1): + 1`, "operator +"},
		{"later pass", `def a(x){ x==0 ? b(x): : "s" }
 def b(x){ x==0 ? 1 : a(x): }
 entry (a(0):, b(0): + 1)`, "operator +"},
		{"host callback", `def got(xs){xs+1}
 entry host.args(got)`, "operator +"},
		{"arity", `def pair(a,b){(a,b)}
 entry [1] |> map(pair)`, "needs argument"},
		{"unknown", `def bad(x){typo(x):}`, "undefined identifier"},
		{"unresolved closure", `def make(x){def apply(y){x+y}
 apply}
 entry (make("str"):)(3):`, "operator +"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := check(t, tt.src)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("wanted %s, got %v", tt.want, err)
			}
		})
	}
}
func TestExamples(t *testing.T) {
	files, err := filepath.Glob("../../examples/*.soli")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		p, err := loader.LoadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Infer(p); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}
