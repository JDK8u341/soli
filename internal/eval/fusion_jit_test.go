package eval

import (
	"slices"
	"testing"
)

func TestJITExpansionKeepsOriginalVM(t *testing.T) {
	rt := jitProgram(t, "def add(a,b){a+b}\ndef f(n,x){using add(x,n): -> next\n n==0 ? x : f(n-1,next):}\nentry f(5000,0):")
	fn := rt.TopDefs["f"].vm
	original := slices.Clone(fn.code)
	shadow := rt.fusedNumericLoop(fn)
	if shadow == nil || shadow == fn || shadow.numSlots != 0 || len(shadow.callSites) != 0 {
		t.Fatal("expected a separate loop without slots or calls")
	}
	if fn != rt.TopDefs["f"].vm || !slices.Equal(original, fn.code) {
		t.Fatal("expansion replaced the original VM")
	}
	rt.TraceDefs = make(map[string]*DefExecCounts)
	v, err := rt.RunEntry("")
	if err != nil || v != (IntVal{V: 12502500}) || rt.Stats.JITCompiles != 0 {
		t.Fatalf("traced result=%v err=%v stats=%+v", v, err, rt.Stats)
	}
	if h := rt.TraceDefs["add"]; h == nil || h.VM != 5000 {
		t.Fatalf("missing helper calls in trace: %+v", h)
	}
}

func TestJITExpanded(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		err       ErrCode
	}{
		{"addition", "def add(a,b){a+b}\ndef f(n,x){n<=0 ? x : f(n-1,add(x,n):):}\nentry f(19123,-37):", ErrNone},
		{"nested helpers", "def mix(x){x^(x>>>17)}\ndef step(x,n){using mix(x): * 3 -> a\n a + n}\ndef f(n,x){n>0 ? f(n-1,step(x,n):): : x}\nentry f(12001,9223372036854775807):", ErrNone},
		{"guard", "def done(x){x<=0}\ndef f(n,x){done(n): ? x : f(n-1,x+n):}\nentry f(11071,-22):", ErrNone},
		{"shared state", "def dec(x){x-1}\ndef f(n,a,b,c){n==0 ? (a,b,c) : f(dec(n):,b,c,a+c):}\nentry f(9001,1,-1,3):", ErrNone},
		{"slot chain", "def inc(a){a+1}\ndef f(n,x){using inc(x): -> a\nusing a*7 -> b\n n<=0 ? (x,a,b) : f(n-1,b):}\nentry f(6017,-2):", ErrNone},
		{"polymorphic", "def inc(x){x+1}\ndef f(n,x){n<=0 ? x : f(n-1,inc(x):):}\nentry (f(7001,0.5):, f(9019,7):, f(6011,-0.25):)", ErrNone},
		{"exit failure", "def add(a,b){a+b}\ndef f(n,x){n<=0 ? x/n : f(n-1,add(n,x):):}\nentry f(9001,0):", ErrDivZero},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, vm := compareJITExecution(t, tc.src, true, tc.err)
			// Each inlined step eliminates a self jump and at least one
			// helper call in these programs.
			if jitSupported && rt.Stats.VMCalls+2*uint64(rt.Stats.JITIterations) > vm.Stats.VMCalls {
				t.Fatalf("missing helper calls: %+v vs %+v", rt.Stats, vm.Stats)
			}
		})
	}
}

func TestJITExpansionFallback(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		err       ErrCode
	}{
		{"repeated slot", "def f(n,x){using n+1 -> v\n n<=0 ? x : f(n-1,v+v):}\nentry f(6301,-1):", ErrNone},
		{"guard and body", "def f(n,x){using n+1 -> v\n v<=1 ? x : f(n-1,x+v):}\nentry f(6501,9):", ErrNone},
		{"guarded slot", "def f(n,x){using x+1 -> n>0 ? v\n n<=0 ? x : f(n-1,v):}\nentry f(6901,9):", ErrNone},
		{"duplicated expression", "def twice(a){a+a}\ndef f(n,x){n<=0 ? x : f(n-1,twice(n+x):):}\nentry f(6801,4):", ErrNone},
		{"strict ignored operand", "def first(a,b){a}\ndef f(n,x){n<=0 ? x : f(n-1,first(x,1/(n-1)):):}\nentry f(6301,-1):", ErrDivZero},
		{"helper shift", "def shift(x,n){x>>(n-2)}\ndef f(n,x){n<=0 ? x : f(n-1,shift(x,n):):}\nentry f(6301,-1):", ErrNegShift},
		{"helper division", "def div(a,b){a/b}\ndef f(n,x){n==0 ? x : f(n-1,div(x,n-1):):}\nentry f(6101,0):", ErrDivZero},
		{"helper float", "def inc(x){x+1.25}\ndef f(n,x){n<=0 ? x : f(n-1,inc(x):):}\nentry f(5001,0):", ErrNone},
		{"capture", "def outer(k){def inc(x){x+k}\ndef f(n,x){n==0 ? x : f(n-1,inc(x):):}\nf(6301,0):}\nentry outer(2):", ErrNone},
	} {
		t.Run(tc.name, func(t *testing.T) { compareJIT(t, tc.src, false, tc.err) })
	}
}

func TestJITExpansionCycles(t *testing.T) {
	// Compile these candidates directly. No execution of diverging code
	// is necessary to establish that expansion terminates and declines it.
	for _, src := range []string{
		"def h(x){h(x):}\ndef f(n,x){n<=0 ? x : f(n-1,h(x):):}\nentry 0",
		"def a(x){b(x):}\ndef b(x){a(x):}\ndef f(n,x){n<=0 ? x : f(n-1,a(x):):}\nentry 0",
		"def f(n,x){using b -> a\nusing a -> b\n n<=0 ? x : f(n-1,a):}\nentry 0",
	} {
		rt := jitProgram(t, src)
		if rt.fusedNumericLoop(rt.TopDefs["f"].vm) != nil {
			t.Fatalf("cyclic candidate expanded: %s", src)
		}
	}
}
