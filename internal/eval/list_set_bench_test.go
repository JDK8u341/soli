package eval

import "testing"

// Use the same index stream for isolated updates and runs of overwrites.
// Read each new version, and keep the original version alive throughout.
func BenchmarkListSet(b *testing.B) {
	for _, tc := range []struct {
		name string
		mask int
	}{
		{"random", 0}, {"groups-of-four", 3},
	} {
		b.Run(tc.name, func(b *testing.B) {
			const n = 1 << 17
			base := NewFilledListVal(n, nilVal)
			current := base
			var key uint32
			var index, step int
			values := [...]Value{boxInt(1), boxInt(2), boxInt(3), boxInt(4)}
			b.ReportAllocs()
			for b.Loop() {
				if step&tc.mask == 0 {
					key = key*1664525 + 1013904223
					index = int(key >> 15)
				}
				v := values[step&3]
				current = current.Set(index, v)
				if current.Get(index) != v {
					b.Fatal("write lost")
				}
				step++
			}
			if base.Get(index) != nilVal {
				b.Fatal("snapshot changed")
			}
		})
	}
}
