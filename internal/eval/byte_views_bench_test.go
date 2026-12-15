package eval

import (
	"bytes"
	"strings"
	"testing"
)

func BenchmarkByteViews(b *testing.B) {
	part := []byte("abcdefgh")
	b.Run("detach", func(b *testing.B) {
		fn := builtinBytesModule().Nested["slice"].FastCall
		args := []Value{NewBytesVal(bytes.Repeat(part, 8192)), IntVal{V: 32000}, IntVal{V: 32008}}
		b.ReportAllocs()
		for b.Loop() {
			v, err := fn(nil, args)
			if err != nil || !bytes.Equal(v.(*BytesVal).Bytes(), part) {
				b.Fatal(v, err)
			}
		}
	})
	b.Run("append", func(b *testing.B) {
		in := NewBytesVal(part)
		b.ReportAllocs()
		for b.Loop() {
			out := emptyBytesVal
			for range 4096 {
				out = ConcatBytes(out, in)
			}
			if out.Len() != 4096*len(part) {
				b.Fatal(out.Len())
			}
		}
	})
	b.Run("suffix", func(b *testing.B) {
		fn := builtinStrPrimitives()["slice"].FastCall
		args := []Value{StrVal{V: strings.Repeat("星abc🌏", 8192)}, IntVal{V: -5}, IntVal{V: -1}}
		b.ReportAllocs()
		for b.Loop() {
			v, err := fn(nil, args)
			if err != nil || v != (StrVal{V: "星abc"}) {
				b.Fatal(v, err)
			}
		}
	})
}
