package eval

import "testing"

// Re-enter the same runtime, but keep every large loop outside the
// scalar memo domain (Bytes or Def arguments). Check each result.
func BenchmarkRuntimeWorkloads(b *testing.B) {
	for _, tc := range []struct {
		name, src string
		want      int64
	}{
		{"callbacks", `def next(v){v+1}
def loop(f,n,v){n<=0?v:loop(f,n-1,f(v):):}
entry loop(next,10000,0):`, 10000},
		{"records", `def Box(i,x)
def update(r,i){Box(i,r.x+1)}
def loop(f,n,v){n<=0?v.x:loop(f,n-1,f(v,n):):}
entry loop(update,10000,Box(0,0)):`, 10000},
		{"type", `def match(v){type_of(v): == "Int" || type_of(v): == "Bytes"}
def loop(v,n,s){n<=0?s:loop(v,n-1,match(v):?s+1:s):}
entry loop(bytes.from_str("abc"):,10000,0):`, 10000},
		{"byte-scan", `def walk(b,n,i,s){i>=n?s:walk(b,n,i+1,s+bytes.get(b,i):):}
entry walk(bytes.repeat(7,10000):,10000,0,0):`, 70000},
		{"byte-search", `def sum_pos(b,n,s){n<=0?s:sum_pos(b,n-1,s+bytes.index_of(b,65,n):):}
entry sum_pos(bytes.repeat(65,10001):,10000,0):`, 50005000},
	} {
		b.Run(tc.name, func(b *testing.B) {
			rt := runtimeFor(b, tc.src)
			b.ReportAllocs()
			for b.Loop() {
				v, err := rt.RunEntry("")
				if err != nil || v != (IntVal{V: tc.want}) {
					b.Fatalf("%v, %v", v, err)
				}
			}
			if rt.Stats.VMCalls < uint64(b.N)*10000 {
				b.Fatalf("entry bypassed its loop: %+v", rt.Stats)
			}
		})
	}
}
