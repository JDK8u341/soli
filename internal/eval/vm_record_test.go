package eval

import (
	"fmt"
	"strings"
	"testing"
)

// Exercise compact values across VM function returns and tail jumps. A
// caller inspecting identity or a collection must only see real nodes.
func TestVMRecordPublication(t *testing.T) {
	rt := runtimeFor(t, `
def R(x,y)
def bounce(i,x){i<=0?x:bounce(i-1,x):}
def f(v) { (v,v,[v],v.x) }
def make(k){R(k,k+1)}
entry f(bounce(5,make(7):):):
`)
	v, err := rt.RunEntry("")
	if err != nil {
		t.Fatal(err)
	}
	got := v.(*TupleVal).Elems
	node, ok := got[0].(*NodeInstance)
	if !ok || node.ID == 0 || node != got[1] || got[2].(*ListVal).Get(0) != node || got[3] != boxInt(7) || node.ArgList[1] != boxInt(8) || rt.Stats.SmallRecords == 0 {
		t.Fatalf("lost record or identity: %v (%+v)", got, rt.Stats)
	}
}

func TestVMPrimitivePaths(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"type helper", `def match(v){type_of(v):=="Str" || type_of(v):=="Int"}
def f(n,acc){ n==0?acc:f(n-1,match(n):?acc+1:acc): }
entry f(256,0):`, "256"},
		{"byte helper", `def match(b){(b>=65 && b<=90) || b==95}
def f(n,acc){n==0?acc:f(n-1,match(n&255):?acc+1:acc):}
entry f(256,0):`, "27"},
		{"outside table", `def p(b){b<0 || b>255}
def f(n,a){n<0 ? a : f(n-1,p(n): ? a+1 : a):}
entry f(350,0):`, "95"},
		{"byte fold", `def finish(x){x+7}
def walk(buf,n,i,total){using bytes.get(buf,i): -> v; i==n?finish(total): : walk(buf,n,i+1,total+v):}
entry walk(bytes.repeat(97,240):,240,0,0):`, "23287"},
		{"reverse fold", `def walk(buf,i,total){i<0?total:walk(buf,i-1,total*10+bytes.get(buf,i):):}
entry walk(bytes.from_list([1,2,3,4]):,3,0):`, "4321"},
		{"search", `def f(b){(bytes.index_of(b,99):,bytes.index_of_bytes(b,bytes.from_str(""):,3):,bytes.index_of_any(b,b,-1):,bytes.index_of_not_any(b,b):,bytes.starts_with_at(b,3,b):,bytes.len(bytes.slice(b,1,3):):)}
entry f(bytes.from_str("abc"):):`, "(2, 3, 0, -1, false, 2)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []string{"VM", "IR", "AST"} {
				rt := runtimeFor(t, tc.src)
				switch mode {
				case "IR":
					rt.DisableVM()
				case "AST":
					rt.DisableIR()
				}
				v, err := rt.RunEntry("")
				if err != nil || v.Display() != tc.want {
					t.Fatalf("%s: %v, %v, want %s", mode, v, err, tc.want)
				}
				if mode != "VM" {
					continue
				}
				switch tc.name {
				case "byte fold", "reverse fold":
					if rt.Stats.ByteScanSteps < 2 {
						t.Fatalf("no scan: %+v", rt.Stats)
					}
				case "search":
					if rt.Stats.FastPrimitives < 6 {
						t.Fatalf("fast primitive not reached: %+v", rt.Stats)
					}
				default:
					if rt.Stats.InlinedGuards == 0 {
						t.Fatalf("guard not inlined: %+v", rt.Stats)
					}
				}
			}
		})
	}
}

func TestVMPredicateTypeChange(t *testing.T) {
	// Once the helper is hot, out-of-domain operands must take its
	// ordinary path, including type errors and observable short circuits.
	for _, last := range []string{`"str"`, `false`, `[10]`} {
		src := fmt.Sprintf(`def p(i){i==0 || i>64}
def f(n){n==0?p(%s): : p(n): ? f(n-1): : f(n-1):}
entry f(300):`, last)
		rt := runtimeFor(t, src)
		_, err := rt.RunEntry("")
		if err == nil || !strings.Contains(err.Error(), "cannot compare") || rt.Stats.InlinedGuards == 0 {
			t.Fatalf("got %v, %+v", err, rt.Stats)
		}
	}
}
