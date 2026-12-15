package eval

import "testing"

// Alternate seeds to bypass the single recent hit and include materialization
// and reads, excluding parsing and compilation as in a warmed runtime.
func BenchmarkIntegerMaterializeAndRead(b *testing.B) {
	const n = 131072
	rt := runtimeFor(b, `def project(x){(x*3+7)&2147483647}
def read_all(xs,n,i,a){
using list.get(xs,(i*17)&(n-1)): -> elem
i == 0 ? a : read_all(xs,n,i-1,((a+elem)^i)&2147483647):
}
def build(n,s){
using range(s,s+n): |> map(project) -> xs
read_all(xs,n,n,0):
}
entry first build(131072,123456789):
entry second build(131072,123456790):`)
	// Compute a reference checksum independently.
	var expected [2]int64
	for j := range expected {
		for i := int64(n); i > 0; i-- {
			value := ((123456789+int64(j)+((i*17)&(n-1)))*3 + 7) & 2147483647
			expected[j] = ((expected[j] + value) ^ i) & 2147483647
		}
	}
	names := [2]string{"first", "second"}
	trial := 0
	b.ReportAllocs()
	for b.Loop() {
		v, err := rt.RunEntry(names[trial])
		if err != nil || v != (IntVal{V: expected[trial]}) {
			b.Fatalf("%v %v", v, err)
		}
		trial ^= 1
	}
	if rt.Stats.ListScanSteps < int64(b.N)*(n/2) {
		b.Fatal("did not scan lists on every iteration")
	}
}
