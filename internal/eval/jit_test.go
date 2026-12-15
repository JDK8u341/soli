package eval

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/parser"
)

func jitProgram(t testing.TB, src string) *Runtime {
	t.Helper()
	p, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	if err := checker.Check(p); err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	return New(p)
}

func checkJITReleased(t *testing.T, rt *Runtime) {
	t.Helper()
	if len(rt.jit.live) != 0 {
		t.Fatal("native pages retained after entry exit")
	}
	for _, cd := range rt.TopDefs {
		if cd.vm != nil && cd.vm.jit.entry != 0 {
			t.Fatal("released page still callable")
		}
	}
}

// A non-inlined iteration replaces exactly one VM call.
func compareJIT(t *testing.T, src string, eligible bool, wantErr ErrCode) *Runtime {
	t.Helper()
	rt, control := compareJITExecution(t, src, eligible, wantErr)
	if rt.Stats.VMCalls+uint64(rt.Stats.JITIterations) != control.Stats.VMCalls {
		t.Fatalf("%s: VM and native iteration counts diverged: %+v vs %+v", src, rt.Stats, control.Stats)
	}
	return rt
}

// Compare complete tuple displays as well as value equality, to catch even
// an incorrect result kind in a polymorphic def. TraceDefs is kept off here:
// recording a precise VM trace intentionally bypasses the native tier.
func compareJITExecution(t *testing.T, src string, eligible bool, wantErr ErrCode) (*Runtime, *Runtime) {
	t.Helper()
	rt := jitProgram(t, src)
	control := New(rt.Program)
	control.DisableJIT()
	got, err := rt.RunEntry("")
	want, vmErr := control.RunEntry("")
	checkJITReleased(t, rt)
	if ErrorCode(err) != wantErr || fmt.Sprint(err) != fmt.Sprint(vmErr) {
		t.Fatalf("%s: error mismatch native=%v bytecode=%v wanted=%s", src, err, vmErr, wantErr)
	}
	if err == nil && (!got.Equal(want) || got.Display() != want.Display() || got.TypeName() != want.TypeName()) {
		t.Fatalf("%s: native=%v bytecode=%v", src, got.Display(), want.Display())
	}
	if control.Stats.JITCompiles != 0 || control.Stats.JITIterations != 0 {
		t.Fatal("JIT used when disabled")
	}
	if (rt.Stats.JITIterations > 0) != (eligible && jitSupported) {
		t.Fatalf("%s: unexpected native coverage %+v", src, rt.Stats)
	}
	return rt, control
}

func TestJITDifferential(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"sum", "def f(n,a){n<=0 ? a : f(n-1,a+n):}\nentry f(100003,0):"},
		{"negative", "def f(n,a){n<0 ? a : f(n-1,~(-a)-n):}\nentry f(3891,-42):"},
		{"mix", "def f(n,x){n>0 ? f(n-1,((x^(x>>>13))*1664525+1013904223)&2147483647): : x}\nentry f(30003,-123456789):"},
		{"imul", "def f(n,x){n==0 ? x : f(n-1, x*(n|1)) :}\nentry f(2801,9223372036854775807):"},
		{"overflow", "def f(n,x){n!=0 ? f(n-1,x+9223372036854775807): : x}\nentry f(6031,7000):"},
		{"one parameter", "def f(n){n>=0 ? f(n-1): : n}\nentry f(12345):"},
		{"signed comparison", "def f(n,x){-2345>=n ? x : f(n-1,(x>>17)^n):}\nentry f(0,-999999):"},
		{"swap", "def f(n,x,y){n==0 ? (x,y) : f(n-1,y,x):}\nentry f(4003,9,13):"},
		{"simultaneous", "def f(n,a,b,c){n<=0 ? (a,b,c) : f(n-1,b,c,a+c):}\nentry f(7301,1,2,3):"},
		{"long literal", "def f(n,a){n<=0 ? a : f(n-1,9000000000000000000 + a):}\nentry f(8000,10):"},
		{"polymorphic", "def f(n,a){n<=0 ? a : f(n-1,a+n):}\nentry (f(5120,7):, f(7001,0.5):, f(6912,-101):)"},
		{"captured output", "def f(n,a){n<=0 ? a : f(n-1,a+n):}\ndef g(n){using f(n,0) -> node\n(node:, node.n, node.a, node:)}\nentry g(5012):"},
	} {
		t.Run(tc.name, func(t *testing.T) { compareJIT(t, tc.source, true, ErrNone) })
	}
}

func TestJITGuardAndFallback(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		code         ErrCode
		native       bool
	}{
		{"warmup", "def f(n){n==0 ? 1 : f(n-1):}\nentry f(12):", ErrNone, false},
		{"float guard", "def f(n,x){n<=0.0 ? x : f(n-1,x+n):}\nentry f(5000.0,0.5):", ErrNone, false},
		{"unstable kinds", "def f(n,x,y){n==0 ? (x,y) : f(n-1,y,x):}\nentry f(5003,1.5,3):", ErrNone, false},
		{"wide shift", "def f(n,x){n==0 ? x : f(n-1,x<<64):}\nentry f(6000,1):", ErrNone, false},
		{"variable shift", "def f(n,x){n==0 ? x : f(n-1,x>>(n-2)):}\nentry f(5100,-1):", ErrNegShift, false},
		{"divisor", "def f(n,x){n==0 ? x : f(n-1,x/(n-1)):}\nentry f(2000,0):", ErrDivZero, false},
		{"return error", "def f(n,x){n==0 ? x/n : f(n-1,x+n):}\nentry f(8021,100):", ErrDivZero, true},
		{"slot", "def f(n,x){using n+1 -> d\n n<=0 ? x : f(n-1,x+d):}\nentry f(7000,1):", ErrNone, true},
		{"activation", "def f(n,x){n<=0 ? self.x : f(n-1,x+n):}\nentry f(3000,1):", ErrNone, false},
	} {
		t.Run(tc.name, func(t *testing.T) { compareJIT(t, tc.source, tc.native, tc.code) })
	}
}

// Compare the bit pattern, not Float equality. Even the signs of zeros and
// any NaN payload produced by the VM must survive a native side exit.
func TestJITFloatBits(t *testing.T) {
	for _, tc := range []struct {
		name, expr, seed string
		native           bool
	}{
		{"mixed", "(x+(n&255))*0.9999997", "123456789.0", true},
		{"integer left", "n - x", "-1.25", true},
		{"rounded multiply", "x*1.0000000000000002 + 0.0000000000000003", "0.3333333333333333", true},
		{"int64 conversion", "x + (n * 9007199254740993)", "0.875", true},
		{"negative zero", "x - 0", "-0.0", true},
		{"zero plus positive", "x + 0", "-0.0", true},
		{"subnormal", "x * 1.0", "float.from_bits(7):", true},
		{"nan payload", "x + 1", "float.from_bits(9221120237041090567):", false},
		{"infinity", "x - 3", "float.from_bits(9218868437227405312):", false},
		{"overflow during batch", "x * 2.0", "float.from_bits(1):", false},
		{"nan during batch", "x * 2.0 - x * 0.01", "float.from_bits(1):", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := fmt.Sprintf("def f(n,x){n==0 ? float.to_bits(x): : f(n-1,%s):}\nentry f(5927,%s):", tc.expr, tc.seed)
			rt := compareJIT(t, src, tc.native, ErrNone)
			if jitSupported && strings.Contains(tc.name, "during batch") && rt.Stats.JITCompiles != 1 {
				t.Fatal("test did not reach speculative native path", rt.Stats)
			}
		})
	}
	compareJIT(t, "def f(n,x,y){n<=0 ? (float.to_bits(x):, float.to_bits(y):) : f(n-1,y,x-y*0.001):}\nentry f(4119,-17.0,8.5):", true, ErrNone)
	compareJIT(t, "def f(n,a){n<=0 ? a : f(n-1,a+n):}\nentry (f(5120,1.25):,f(7001,3):,f(11000,-0.25):)", true, ErrNone)
	// Include positive and negative exponents across the finite range.
	rng := rand.New(rand.NewSource(83073))
	for range 24 {
		seed := int64(rng.Uint64())
		if nonfiniteBits(seed) {
			continue
		}
		src := fmt.Sprintf("def f(n,x){n<=0 ? float.to_bits(x): : f(n-1,((x-3.25)*0.945) + (n&127)*1.01):}\nentry f(%d,float.from_bits(%d):):", jitWarmup+rng.Intn(jitBatch*2)+1, seed)
		compareJIT(t, src, true, ErrNone)
	}
}

func TestJITBatchEdges(t *testing.T) {
	for _, extra := range []int{-1, 0, 1, jitBatch - 1, jitBatch, jitBatch + 1, jitBatch + 2, 2*jitBatch + 15} {
		fp := fmt.Sprintf("def f(n,x){n<=0 ? float.to_bits(x): : f(n-1,(x+(n&7))*0.875):}\nentry f(%d,0.125):", jitWarmup+extra)
		compareJIT(t, fp, extra > 0, ErrNone)
		src := fmt.Sprintf("def f(n,x){n==0 ? x : f(n-1,x+1):}\nentry f(%d,0):", jitWarmup+extra)
		rt := compareJIT(t, src, extra > 0, ErrNone)
		if jitSupported {
			want := max(0, extra-extra/(jitBatch+1))
			if rt.Stats.JITIterations != int64(want) {
				t.Fatalf("extra=%d, ran %d native iterations, want %d", extra, rt.Stats.JITIterations, want)
			}
		}
	}
}

func TestJITReentry(t *testing.T) {
	rt := jitProgram(t, "def f(n,x){n<=0 ? x : f(n-1,x+1):}\nentry a f(4021,0):\nentry b f(4022,0):\nentry c f(4023,0):\nentry d f(4024,0):")
	for i, name := range []string{"a", "b", "c", "d"} {
		if i == 1 {
			rt.TraceDefs = make(map[string]*DefExecCounts)
		}
		if i == 2 {
			rt.TraceDefs = nil
		}
		if i == 3 {
			rt.DisableJIT()
		}
		v, err := rt.RunEntry(name)
		checkJITReleased(t, rt)
		if err != nil || v != (IntVal{V: 4021 + int64(i)}) {
			t.Fatalf("entry %s result=%v err=%v", name, v, err)
		}
		if i == 1 && (rt.TraceDefs["f"] == nil || rt.TraceDefs["f"].VM != 4023) {
			t.Fatalf("incomplete trace: %+v", rt.TraceDefs["f"])
		}
		if jitSupported && rt.Stats.JITCompiles != int64(1+i/2) {
			t.Fatalf("entry %s compiles=%d", name, rt.Stats.JITCompiles)
		}
	}
}

func TestJITCodeBudget(t *testing.T) {
	var source strings.Builder
	var calls []string
	for i := 0; i < jitMaxLoops+3; i++ {
		fmt.Fprintf(&source, "def f%d(n){n==0 ? 1 : f%d(n-1):}\n", i, i)
		calls = append(calls, fmt.Sprintf("f%d(2000):", i))
	}
	rt := compareJIT(t, source.String()+"entry ("+strings.Join(calls, ",")+")", true, ErrNone)
	if jitSupported && rt.Stats.JITCompiles != jitMaxLoops {
		t.Fatal("failed to enforce code budget", rt.Stats)
	}
}

func TestJITRandomIntLoops(t *testing.T) {
	rng := rand.New(rand.NewSource(9481))
	for i := 0; i < 32; i++ {
		expression := "x"
		for j := 0; j < 5; j++ {
			op := []string{"+", "-", "*", "^", "&", "|", "<<", ">>", ">>>"}[rng.Intn(9)]
			rhs := "n"
			if op[0] == '<' || op[0] == '>' {
				rhs = fmt.Sprint(rng.Intn(64))
			} else if rng.Intn(2) == 1 {
				rhs = fmt.Sprint(rng.Int31())
			}
			expression = fmt.Sprintf("(%s %s %s)", expression, op, rhs)
		}
		src := fmt.Sprintf("def f(n,x){n<=0 ? x : f(n-1,%s):}\nentry f(%d,%d):", expression, jitWarmup+1+rng.Intn(5000), int64(rng.Uint64()))
		compareJIT(t, src, true, ErrNone)
	}
}

func BenchmarkJIT(b *testing.B) {
	for _, tc := range []struct{ name, defs, slots, expr string }{
		{"sum", "", "", "x+n"},
		{"mix", "", "", "((x^(x>>>13))*1664525+1013904223)&2147483647"},
		{"damp", "", "", "(x+(n&255))*0.9999997"},
		{"helper", "def add(a,b){a+b}\n", "", "add(x,n):"},
		{"slot", "", "using x+n -> next\n", "next"},
		{"chain", "def scramble(x){x^(x>>>13)}\ndef step(x){scramble(x):*1664525+1013904223}\n", "using step(x): -> mixed\n", "mixed&2147483647"},
	} {
		p := jitProgram(b, tc.defs+"def f(n,x){"+tc.slots+"n<=0 ? x : f(n-1,"+tc.expr+") :}\nentry f(1000000,123456789):").Program
		for _, jit := range []bool{false, true} {
			mode := "VM"
			if jit {
				if !jitSupported {
					continue
				}
				mode = "native"
			}
			b.Run(tc.name+"/"+mode, func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					rt := New(p)
					if !jit {
						rt.DisableJIT()
					}
					_, err := rt.RunEntry("")
					if err != nil || jit && rt.Stats.JITIterations == 0 {
						b.Fatal(err, rt.Stats)
					}
				}
			})
		}
	}
}
