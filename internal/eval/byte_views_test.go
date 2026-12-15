package eval

import (
	"bytes"
	"math"
	"math/rand"
	"strings"
	"testing"
)

func TestBytesSnapshots(t *testing.T) {
	var cur *BytesVal
	var plain []byte
	type snapshot struct {
		b    *BytesVal
		want []byte
	}
	var history []snapshot
	r := rand.New(rand.NewSource(4356))
	for i := range 1700 {
		n := r.Intn(12) + 1
		if i%113 == 0 {
			n = 6000
		}
		part := make([]byte, n)
		r.Read(part)
		v := NewBytesVal(part)
		if i%101 == 100 {
			cur = ConcatBytes(v, cur)
			plain = append(bytes.Clone(part), plain...)
		} else {
			cur = ConcatBytes(cur, v)
			plain = append(plain, part...)
		}
		if cur.Len() != len(plain) {
			t.Fatalf("step %d length %d", i, cur.Len())
		}
		if i%71 == 0 {
			history = append(history, snapshot{cur, bytes.Clone(plain)})
		}
		if i%83 == 0 {
			fork := ConcatBytes(cur, singleByteVals['?'])
			history = append(history, snapshot{fork, append(bytes.Clone(plain), '?')})
		}
	}
	for i, s := range history {
		var w bytes.Buffer
		if n, err := s.b.WriteTo(&w); err != nil || n != int64(len(s.want)) || !bytes.Equal(w.Bytes(), s.want) {
			t.Fatalf("stream %d differs, n=%d, err=%v", i, n, err)
		}
		if got := s.b.Bytes(); !bytes.Equal(got, s.want) || cap(got) != len(got) {
			t.Fatalf("snapshot %d differs or exposes excess capacity", i)
		}
	}
	if !bytes.Equal(cur.Bytes(), plain) {
		t.Fatal("flattening an ancestor changed the descendant")
	}
}

type flatteningWriter struct {
	bytes.Buffer
	src *BytesVal
}

func (w *flatteningWriter) Write(p []byte) (int, error) {
	w.src.Bytes()
	return w.Buffer.Write(p)
}

func TestBytesStreamingView(t *testing.T) {
	prefix := NewBytesVal(bytes.Repeat([]byte("large"), 2000))
	suffix := NewBytesVal([]byte("suffix"))
	for _, last := range []*BytesVal{suffix, prefix} {
		v := ConcatBytes(prefix, last)
		partial := sliceBytes(v, -5, math.MaxInt64)
		if v.flat() || !bytes.Equal(partial.Bytes(), last.Bytes()[last.Len()-5:]) {
			t.Fatal("expected a direct suffix view")
		}
		w := flatteningWriter{src: v}
		if _, err := v.WriteTo(&w); err != nil || !bytes.Equal(w.Bytes(), v.Bytes()) {
			t.Fatal("flatten while writing", err)
		}
	}
}

func TestBytesSubranges(t *testing.T) {
	src := bytes.Repeat([]byte("abcde"), 5000)
	large := ConcatBytes(NewBytesVal(src[:10000]), NewBytesVal(src[10000:]))
	if sliceBytes(large, 0, math.MaxInt64) != large || large.flat() {
		t.Fatal("whole range should keep rope")
	}
	tiny := sliceBytes(large, 102, 114)
	if &tiny.Bytes()[0] == &large.Bytes()[102] {
		t.Fatal("small view retained input")
	}
	bounds := []int64{math.MinInt64, -25000, -97, -1, 0, 1, 17, 80, 100, 3200, 24999, 25000, math.MaxInt64}
	for _, i := range bounds {
		for _, j := range bounds {
			lo, hi := clampSliceBounds(len(src), i, j)
			if got := sliceBytes(large, i, j); !bytes.Equal(got.Bytes(), src[lo:hi]) || got.Len() != hi-lo {
				t.Fatalf("range %d:%d", i, j)
			}
		}
	}
	prev := ConcatBytes(singleByteVals['x'], singleByteVals['y'])
	next := ConcatBytes(prev, singleByteVals['z'])
	changed := append(prev.Bytes(), '!')
	if string(changed) != "xy!" || string(next.Bytes()) != "xyz" {
		t.Fatal("view writable beyond its own limit")
	}
}

func TestByteClass(t *testing.T) {
	a := []byte{255, 0, 127, 194, 128, 45}
	for _, chars := range [][]byte{nil, {255}, {0}, {128, 127}, {0, 255, 127, 45, 194, 128}} {
		for _, start := range []int64{math.MinInt64, -1, 0, 1, 3, 6, 7, math.MaxInt64} {
			for _, inverse := range []bool{false, true} {
				want := int64(-1)
				for i := max(0, start); i < int64(len(a)); i++ {
					if (bytes.IndexByte(chars, a[i]) >= 0) != inverse {
						want = i
						break
					}
				}
				got := indexByteClass(a, chars, start, inverse)
				if got != want {
					t.Fatalf("chars=%v start=%d invert=%t got=%d want=%d", chars, start, inverse, got, want)
				}
			}
		}
	}
}

func TestStringSliceOffsets(t *testing.T) {
	bounds := []int64{math.MinInt64, -20, -5, -2, -1, 0, 1, 3, 6, 8, math.MaxInt64}
	r := rand.New(rand.NewSource(59316))
	samples := []string{"", "foo", "🌏中\nåé🇨🇳ab", "\xf0\x90\u00A9\xe0\x80\x80a\xff\x80b", strings.Repeat("星x", 300)}
	for i := range 50 {
		raw := make([]byte, i)
		r.Read(raw)
		samples = append(samples, string(raw))
	}
	methods := builtinStrPrimitives()
	for _, s := range samples {
		runes := []rune(s)
		for _, start := range bounds {
			for _, end := range bounds {
				lo, hi := clampSliceBounds(len(runes), start, end)
				if got, want := sliceString(s, start, end), string(runes[lo:hi]); got != want {
					t.Fatalf("%q slice %d:%d = %q want %q", s, start, end, got, want)
				}
			}
		}
		got, err := methods["chars"].FastCall(nil, []Value{StrVal{V: s}})
		if err != nil || got.(*ListVal).Len() != len(runes) {
			t.Fatalf("chars(%q) failed, %v", s, err)
		}
		for i, ch := range runes {
			if got.(*ListVal).Get(i) != (StrVal{V: string(ch)}) {
				t.Fatalf("chars(%q)[%d]", s, i)
			}
		}
		for _, sep := range []string{"", "a", "🌏", "🌏中", "-"} {
			want := strings.Split(s, sep)
			if sep == "" {
				want = strings.Fields(s)
			}
			v, err := methods["split"].FastCall(nil, []Value{StrVal{V: s}, StrVal{V: sep}})
			if err != nil || v.(*ListVal).Len() != len(want) {
				t.Fatalf("split(%q,%q) failed, %v", s, sep, err)
			}
			for i, w := range want {
				if v.(*ListVal).Get(i) != (StrVal{V: w}) {
					t.Fatalf("split(%q,%q)[%d]", s, sep, i)
				}
			}
		}
	}
}
