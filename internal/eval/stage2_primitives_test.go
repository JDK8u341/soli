package eval_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
)

func TestStage2FloatFormatJCS(t *testing.T) {
	cases := []struct {
		expr string
		want string
	}{
		{"float.format_jcs(-0.0):", "0"},
		{"float.format_jcs(0.0):", "0"},
		{"float.format_jcs(100.0):", "100"},
		{"float.format_jcs(4.50):", "4.5"},
		{"float.format_jcs(1e0):", "1"},
		{"float.format_jcs(1e20):", "100000000000000000000"},
		{"float.format_jcs(1e21):", "1e+21"},
		{"float.format_jcs(1e-6):", "0.000001"},
		{"float.format_jcs(1e-7):", "1e-7"},
		{"float.format_jcs(1e30):", "1e+30"},
		{"float.format_jcs(5e-324):", "5e-324"},
		{"float.format_jcs(333333333.33333329):", "333333333.3333333"},
		{"float.format_jcs(-0.000001):", "-0.000001"},
		{"float.format_jcs(-1e-7):", "-1e-7"},
	}
	for _, tc := range cases {
		_, _, got := runSource(t, "entry main "+tc.expr, "main")
		sv, ok := got.(eval.StrVal)
		if !ok || sv.V != tc.want {
			t.Errorf("%s => %v (%T), want %q", tc.expr, got, got, tc.want)
		}
	}
}

func TestStage2IntBitwiseAndHex(t *testing.T) {
	src := `
def splitmix_step(state) {
    using int.parse_u64_hex("9E3779B97F4A7C15"): -> c1
    using int.parse_u64_hex("BF58476D1CE4E5B9"): -> c2
    using int.parse_u64_hex("94D049BB133111EB"): -> c3
    using int.add_wrap(state, c1.value): -> s
    using int.mul_wrap(int.bit_xor(s, int.ushr(s, 30):):, c2.value): -> z1
    using int.mul_wrap(int.bit_xor(z1, int.ushr(z1, 27):):, c3.value): -> z2
    using int.bit_xor(z2, int.ushr(z2, 31):): -> z3
    (z3, s)
}

def main {
    using splitmix_step(1): -> r
    using int.parse_radix("deadbeef", 16): -> hx
    [
        int.to_hex(tuple.first(r):, 16):,
        int.to_hex_upper(0x1F600, 4):,
        int.to_hex_upper(10, 4):,
        hx.value,
        int.bit_and(0xFF, 0x0F):,
        int.bit_or(0xF0, 0x05):,
        int.shl(1, 10):
    ]
}
entry main main:
`
	_, _, got := runSource(t, src, "main")
	lv, ok := got.(*eval.ListVal)
	if !ok || lv.Len() != 7 {
		t.Fatalf("unexpected result: %v", got)
	}
	if lv.Get(0).Display() != "910a2dec89025cc1" {
		t.Errorf("splitmix64(1) = %q, want 910a2dec89025cc1", lv.Get(0).Display())
	}
	if lv.Get(1).Display() != "1F600" || lv.Get(2).Display() != "000A" {
		t.Errorf("to_hex_upper got %q, %q", lv.Get(1).Display(), lv.Get(2).Display())
	}
	if lv.Get(3).(eval.IntVal).V != 0xdeadbeef {
		t.Errorf("parse_radix got %v", lv.Get(3))
	}
	if lv.Get(4).(eval.IntVal).V != 15 || lv.Get(5).(eval.IntVal).V != 245 || lv.Get(6).(eval.IntVal).V != 1024 {
		t.Errorf("bit ops got %v, %v, %v", lv.Get(4), lv.Get(5), lv.Get(6))
	}
}

func TestStage2BytesUTF8AndHostFileOps(t *testing.T) {
	dir := t.TempDir()
	p1 := filepath.ToSlash(filepath.Join(dir, "a.log"))
	p2 := filepath.ToSlash(filepath.Join(dir, "a.log.1"))

	src := `
def run {
    using bytes.push_utf8(bytes.push_utf8(bytes.empty:, 0x41):, 0x1F600): -> bs
    using bytes.utf8_decode_at(bs, 1): -> dec
    using bytes.is_valid_utf8(bs): -> ok_u8
    using bytes.utf8_count(bs): -> cnt

    def on_env(pairs) {
        def on_rand(rb) {
            def on_open(ores) {
                def on_w(wres) {
                    def on_ren(rres) {
                        def on_read(rd) {
                            def on_rem(rmres) {
                                host.done((tuple.first(dec):, tuple.second(dec):, ok_u8, cnt, list.len(pairs):, bytes.len(rb):, bytes.to_str(rd.value):))
                            }
                            host.remove_file("` + p2 + `", on_rem)
                        }
                        host.read_file("` + p2 + `", on_read)
                    }
                    host.close_fd(ores.value, host.rename_file("` + p1 + `", "` + p2 + `", on_ren))
                }
                host.write_fd(ores.value, bs, on_w)
            }
            host.open_write("` + p1 + `", on_open)
        }
        host.rand_bytes(10, on_rand)
    }
    host.env_all(on_env)
}
entry main run:
`
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatalf("check: %v", err)
	}
	rt := eval.New(prog)
	rt.EnvAll = func() []string { return []string{"B=2", "A=1"} }
	val, err := rt.RunEntry("main")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	tv, ok := val.(*eval.TupleVal)
	if !ok || len(tv.Elems) != 7 {
		t.Fatalf("unexpected tuple: %v", val)
	}
	if tv.Elems[0].(eval.IntVal).V != 0x1F600 || tv.Elems[1].(eval.IntVal).V != 5 || !tv.Elems[2].(eval.BoolVal).V || tv.Elems[3].(eval.IntVal).V != 2 {
		t.Errorf("utf8 check failed: %v", tv.Elems[:4])
	}
	if tv.Elems[4].(eval.IntVal).V != 2 || tv.Elems[5].(eval.IntVal).V != 10 || tv.Elems[6].(eval.StrVal).V != "A😀" {
		t.Errorf("host ops failed: %v", tv.Elems[4:])
	}
	if _, err := os.Stat(p2); !os.IsNotExist(err) {
		t.Errorf("expected %s to be removed, stat err = %v", p2, err)
	}
}

func TestStage2BytesSpanAndStartsWithAt(t *testing.T) {
	src := `
def main {
    using bytes.from_str("   <item id=\"1\"/>"): -> b
    [
        bytes.index_of_not_any(b, " \t\n\r", 0):,
        bytes.starts_with_at(b, 3, "<item"):,
        bytes.starts_with_at(b, 3, "<other"):,
        bytes.starts_with_at(b, 15, "/>"):,
        bytes.starts_with_at(b, 16, "/>"):,
        bytes.index_of_not_any(b, "abcdefghijklmnopqrstuvwxyz", 4):,
        bytes.index_of_not_any(bytes.from_str("aaa"):, "a", 0):
    ]
}
entry main main:
`
	_, _, got := runSource(t, src, "main")
	lv, ok := got.(*eval.ListVal)
	if !ok || lv.Len() != 7 {
		t.Fatalf("unexpected result: %v", got)
	}
	if lv.Get(0).(eval.IntVal).V != 3 ||
		!lv.Get(1).(eval.BoolVal).V ||
		lv.Get(2).(eval.BoolVal).V ||
		!lv.Get(3).(eval.BoolVal).V ||
		lv.Get(4).(eval.BoolVal).V ||
		lv.Get(5).(eval.IntVal).V != 8 ||
		lv.Get(6).(eval.IntVal).V != -1 {
		t.Errorf("unexpected span/starts_with_at values: %v", lv)
	}
}
