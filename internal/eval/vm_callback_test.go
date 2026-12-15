package eval

import (
	"fmt"
	"testing"
)

func TestDirectCallbacks(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"captured", `def apply(f,x) { f(x):+1 }
def make(k){def inner(x){x+k}; inner}
entry (apply(make(1):,4):,apply(make(2):,4):)`, "(6, 7)"},
		{"pipeline", `def apply(f,x){x |> f}
def twice(x){x*2}
entry (apply(twice,7):,apply(to_str,7):)`, `(14, "7")`},
		{"mixed arity", `def apply(f,x){f(x):}
def a(x){x}
def b(x,k=3){x+k}
entry (apply(a,7):,apply(b,7):)`, "(7, 10)"},
		{"escaping", `def apply(f,x){f(x):}
def make(k){def plus(x){x+k};plus}
entry apply(apply(make,7):,8):`, "15"},
		{"preserve record", `def apply(f,x){f(x):}
def box(k){result.ok(k)}
def f(x){(x.value,is(x,result.ok):,x)}
entry f(apply(box,3):):`, "(3, true, ok(3))"},
		{"retained", `def apply(f,x){f(x):}
def twice(k){k+k}
def main{using apply(twice,7) -> held; (held:,held:,held.x)}
entry main:`, "(14, 14, 7)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{"VM", "IR", "AST"} {
				rt := runtimeFor(t, tc.src)
				if mode == "IR" {
					rt.DisableVM()
				} else if mode == "AST" {
					rt.DisableIR()
				}
				v, err := rt.RunEntry("")
				if err != nil || v.Display() != tc.want {
					t.Fatalf("%s got %v, %v want %s", mode, v, err, tc.want)
				}
				if mode == "VM" && rt.Stats.DirectCallbacks == 0 {
					t.Fatal("all dynamic calls allocated nodes")
				}
			}
		})
	}
}
func TestDynamicTailDepth(t *testing.T) {
	const n = 150000
	rt := runtimeFor(t, fmt.Sprintf(`def run(f,i,x){i<=0?x:f(f,i-1,x+1):}
entry run(run,%d,0):`, n))
	v, err := rt.RunEntry("")
	if err != nil || v != boxInt(n) || rt.Stats.DirectCallbacks != n || rt.Stats.PeakFrames > 3 {
		t.Fatalf("got %v, %v %+v", v, err, rt.Stats)
	}
}

func TestDynamicCallEscapes(t *testing.T) {
	rt := runtimeFor(t, `
def hold(f,x) { f(x) }
def plus(k){k+1}
entry hold(plus,4):
`)
	v, err := rt.RunEntry("")
	node, ok := v.(*NodeInstance)
	if err != nil || !ok || node.Name != "plus" || node.ArgList[0] != boxInt(4) || rt.Stats.DirectCallbacks != 0 {
		t.Fatalf("%v, %v", v, err)
	}
}
