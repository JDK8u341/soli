package eval_test

import "testing"

func TestVMProjectionGuards(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		fail      bool
	}{
		{"changing layout", `def A(x,y)
def B(y,x)
def C(y){using y+4 -> x}
def f(v){v.x}
entry (f(A(3,4)):,f(B(3,4)):,f(C(3)):,f(A(1,2)):)`, false},
		{"missing", `def A(x)
def B(y)
def field(o){o.x}
entry (field(A(7)):,field(B(7)):)`, true},
		{"scope", `def f(x){def A(y); A(x)}
entry (is(f(1):,f(2):):,f(1):==f(2):,f(3):.y)`, false},
		{"data shape", `def A(x)
def B(x)
entry (type_of(A(1)):,is(A(2),A):,is(B(1),A(1)):,A(1)==B(1),A(1)==A(1))`, false},
		{"lazy omitted", `def X(a){ using panic("no"): -> bad}
entry X(7).a`, false},
		{"self field", `def X(a){using self -> this}
entry X(7).this.a`, false},
		{"strict constructor", `def A(x,y)
entry A(1,panic("strict"):).x`, true},
		{"non-blueprint", `def R(x)
entry is(R(2),1):`, true},
		{"type shadow", `def main{def type_of(v){"X"}; type_of(1):=="X"}
entry main:`, false},
		{"negative offset", `def f(b){(bytes.index_of(b,97,-1):,bytes.index_of_any(b,"c",0):,bytes.index_of_not_any(b,"abc",0):,bytes.starts_with_at(b,-1,b):)}
entry f(bytes.from_str("abc"):):`, false},
		{"range guard", `def f(b,i,a){i>3?a:f(b,i+1,a+bytes.get(b,i):):}
entry f(bytes.from_str("abc"):,0,0):`, true},
		{"negative end", `def f(b,i,a){i < -1?a:f(b,i-1,a+bytes.get(b,i):):}
entry f(bytes.from_str("abc"):,2,0):`, false},
		{"exit failure", `def f(b,i,a){i>2?panic("end"): : f(b,i+1,a+bytes.get(b,i):):}
entry f(bytes.from_str("abc"):,0,0):`, true},
		{"dynamic arity", `def a(x,y){x+y}
def apply(f){f(3):}
entry apply(a):`, true},
		{"dynamic self", `def self_ref(x){self}
def apply(f){f(3):}
entry apply(self_ref):.x`, false},
		{"dynamic constructor", `def R(x)
def apply(f){f(3):}
entry apply(R):`, true},
		{"dynamic named", `def add(x,y=2){x+y}
def apply(f){f(y=3,x=4):}
entry apply(add):`, false},
		{"dynamic argument", `def apply(f){f(panic("argument"):):}
def a(x){42}
entry apply(a):`, true},
		{"dynamic pipe order", `def apply(f){panic("first"): |> f(panic("second"):)}
def add(x,y){x+y}
entry apply(add):`, true},
		{"invalid byte", `entry bytes.index_of(bytes.from_str(""):,300,7):`, true},
		{"invalid slice", `entry bytes.slice(bytes.from_str("ab"):,nil,1):`, true},
		{"invalid from", `entry bytes.index_of_any(bytes.from_str("a"):,"x",nil):`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := assertAllModesMatch(t, tc.name, tc.src)
			if (tr.vm.err != nil) != tc.fail {
				t.Fatalf("got %v, %v", tr.vm.val, tr.vm.err)
			}
		})
	}
}
