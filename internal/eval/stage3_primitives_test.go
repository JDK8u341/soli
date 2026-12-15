package eval_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
)

func TestStage3IArrayPersistence(t *testing.T) {
	src := `
def main {
    using iarray.from_list([10, 20, 30]): -> a0
    using iarray.set(a0, 1, 99): -> a1
    using iarray.set(a0, 1, 77): -> a2
    using iarray.push(a1, 40): -> a3
    using iarray.push(a1, 50): -> a4
    using iarray.pop(a3): -> a5
    using iarray.slice(a3, 1, 4): -> sl
    using iarray.concat(a0, sl): -> cat
    using iarray.from_bytes(bytes.from_list([1, 2, 255]):): -> fb
    using iarray.to_bytes(fb): -> tb
    [
        iarray.to_list(a0):,
        iarray.to_list(a1):,
        iarray.to_list(a2):,
        iarray.to_list(a3):,
        iarray.to_list(a4):,
        iarray.to_list(a5):,
        iarray.to_list(cat):,
        len(a3):,
        a1 == a5,
        a1 == a2,
        bytes.to_list(tb):
    ]
}
entry main main:
`
	_, _, got := runSource(t, src, "main")
	lv, ok := got.(*eval.ListVal)
	if !ok || lv.Len() != 11 {
		t.Fatalf("unexpected result: %v", got)
	}
	wantLists := map[int]string{
		0:  "[10, 20, 30]",
		1:  "[10, 99, 30]",
		2:  "[10, 77, 30]",
		3:  "[10, 99, 30, 40]",
		4:  "[10, 99, 30, 50]",
		5:  "[10, 99, 30]",
		6:  "[10, 20, 30, 99, 30, 40]",
		10: "[1, 2, 255]",
	}
	for idx, want := range wantLists {
		if gotStr := lv.Get(idx).Display(); gotStr != want {
			t.Errorf("idx %d = %s, want %s", idx, gotStr, want)
		}
	}
	if lv.Get(7).(eval.IntVal).V != 4 {
		t.Errorf("len(a3) = %v, want 4", lv.Get(7))
	}
	if !lv.Get(8).(eval.BoolVal).V || lv.Get(9).(eval.BoolVal).V {
		t.Errorf("iarray equality mismatch: a1==a5=%v, a1==a2=%v", lv.Get(8), lv.Get(9))
	}
}

func TestStage3BytesSharedTailAndFixedWidth(t *testing.T) {
	src := `
def main {
    using bytes.push_byte(bytes.push_byte(bytes.empty:, 0x12):, 0x34): -> b0
    using bytes.push_byte(b0, 0x56): -> b1
    using bytes.push_byte(b0, 0x78): -> b2
    using bytes.concat(b1, bytes.from_list([0x9A]):): -> b3
    using bytes.concat(b1, bytes.from_list([0xBC]):): -> b4
    using bytes.push_u16_be(bytes.push_u32_le(bytes.empty:, 0x12345678):, 0xABCD): -> fw
    using bytes.push_u64_be(bytes.empty:, 0x0102030405060708): -> u64b
    using bytes.xor(bytes.from_list([0xAA, 0x55]):, bytes.from_list([0xFF, 0x0F]):): -> xr
    [
        bytes.to_list(b0):,
        bytes.to_list(b1):,
        bytes.to_list(b2):,
        bytes.to_list(b3):,
        bytes.to_list(b4):,
        bytes.get_u32_le(fw, 0):,
        bytes.get_u16_be(fw, 4):,
        bytes.get_u64_be(u64b, 0):,
        bytes.to_list(xr):,
        bytes.cmp(b1, b2):,
        bytes.const_time_eq(b1, bytes.from_list([0x12, 0x34, 0x56]):):,
        bytes.const_time_eq(b1, b2):
    ]
}
entry main main:
`
	_, _, got := runSource(t, src, "main")
	lv, ok := got.(*eval.ListVal)
	if !ok || lv.Len() != 12 {
		t.Fatalf("unexpected result: %v", got)
	}
	if lv.Get(0).Display() != "[18, 52]" ||
		lv.Get(1).Display() != "[18, 52, 86]" ||
		lv.Get(2).Display() != "[18, 52, 120]" ||
		lv.Get(3).Display() != "[18, 52, 86, 154]" ||
		lv.Get(4).Display() != "[18, 52, 86, 188]" {
		t.Errorf("shared-tail persistence broken: %v", lv.Display())
	}
	if lv.Get(5).(eval.IntVal).V != 0x12345678 ||
		lv.Get(6).(eval.IntVal).V != 0xABCD ||
		lv.Get(7).(eval.IntVal).V != 0x0102030405060708 {
		t.Errorf("fixed-width get/push mismatch: %v %v %v", lv.Get(5), lv.Get(6), lv.Get(7))
	}
	if lv.Get(8).Display() != "[85, 90]" {
		t.Errorf("bytes.xor = %s, want [85, 90]", lv.Get(8).Display())
	}
	if lv.Get(9).(eval.IntVal).V >= 0 || !lv.Get(10).(eval.BoolVal).V || lv.Get(11).(eval.BoolVal).V {
		t.Errorf("cmp/const_time_eq mismatch: %v %v %v", lv.Get(9), lv.Get(10), lv.Get(11))
	}
}

func TestStage3BitsIntrinsics(t *testing.T) {
	src := `
def main {
    using bits.mul64(0x100000000, 0x100000000): -> m
    using bits.div128(1, 0, 0x100000000): -> d
    using bits.add64_carry(-1, 5, 0): -> ac
    using bits.sub64_borrow(3, 5, 0): -> sb
    using bits.parse_u64("18446744073709551615"): -> maxu
    [
        bits.rotl32(0x12345678, 8):,
        bits.rotr32(0x12345678, 8):,
        bits.clz32(1):,
        bits.clz64(1):,
        bits.ctz64(8):,
        bits.popcnt64(0xF0F0):,
        bits.bitrev(0b11010, 5):,
        bits.u64_lt(1, -1):,
        bits.u64_div(-1, 2):,
        bits.u64_mod(-1, 2):,
        bits.u64_to_str(-1):,
        bits.u64_to_hex(-1):,
        maxu.value == -1,
        tuple.first(m):,
        tuple.second(m):,
        tuple.first(d):,
        tuple.second(d):,
        tuple.first(ac):,
        tuple.second(ac):,
        tuple.second(sb):
    ]
}
entry main main:
`
	_, _, got := runSource(t, src, "main")
	lv, ok := got.(*eval.ListVal)
	if !ok || lv.Len() != 20 {
		t.Fatalf("unexpected result: %v", got)
	}
	if lv.Get(0).(eval.IntVal).V != 0x34567812 || lv.Get(1).(eval.IntVal).V != 0x78123456 {
		t.Errorf("rot32 mismatch: %x %x", lv.Get(0).(eval.IntVal).V, lv.Get(1).(eval.IntVal).V)
	}
	if lv.Get(2).(eval.IntVal).V != 31 || lv.Get(3).(eval.IntVal).V != 63 ||
		lv.Get(4).(eval.IntVal).V != 3 || lv.Get(5).(eval.IntVal).V != 8 ||
		lv.Get(6).(eval.IntVal).V != 0b01011 {
		t.Errorf("bit counts/bitrev mismatch: %v", lv.Display())
	}
	if !lv.Get(7).(eval.BoolVal).V ||
		lv.Get(8).(eval.IntVal).V != 0x7FFFFFFFFFFFFFFF ||
		lv.Get(9).(eval.IntVal).V != 1 ||
		lv.Get(10).(eval.StrVal).V != "18446744073709551615" ||
		lv.Get(11).(eval.StrVal).V != "ffffffffffffffff" ||
		!lv.Get(12).(eval.BoolVal).V {
		t.Errorf("u64 ops mismatch: %v", lv.Display())
	}
	// mul64(2^32, 2^32) == (hi=1, lo=0); div128(1, 0, 2^32) == (q=2^32, r=0)
	if lv.Get(13).(eval.IntVal).V != 1 || lv.Get(14).(eval.IntVal).V != 0 ||
		lv.Get(15).(eval.IntVal).V != 0x100000000 || lv.Get(16).(eval.IntVal).V != 0 {
		t.Errorf("mul64/div128 mismatch: %v %v %v %v", lv.Get(13), lv.Get(14), lv.Get(15), lv.Get(16))
	}
	// add64_carry(max_u64, 5, 0) == (sum=4, carry=1); sub64_borrow(3, 5, 0) borrow=1
	if lv.Get(17).(eval.IntVal).V != 4 || lv.Get(18).(eval.IntVal).V != 1 || lv.Get(19).(eval.IntVal).V != 1 {
		t.Errorf("add64_carry/sub64_borrow mismatch: %v %v %v", lv.Get(17), lv.Get(18), lv.Get(19))
	}
}

func TestStage3FloatBits(t *testing.T) {
	src := `
def main {
    using float.to_bits(-0.0): -> nz
    using float.to_bits(0.0): -> pz
    using float.to_bits(1.5): -> b64
    using float.to_bits32(-1.5): -> b32
    [
        nz != pz,
        b64,
        float.from_bits(b64): == 1.5,
        b32,
        float.from_bits32(b32): == -1.5
    ]
}
entry main main:
`
	_, _, got := runSource(t, src, "main")
	lv, ok := got.(*eval.ListVal)
	if !ok || lv.Len() != 5 {
		t.Fatalf("unexpected result: %v", got)
	}
	if !lv.Get(0).(eval.BoolVal).V ||
		lv.Get(1).(eval.IntVal).V != 0x3FF8000000000000 ||
		!lv.Get(2).(eval.BoolVal).V ||
		lv.Get(3).(eval.IntVal).V != 0xBFC00000 ||
		!lv.Get(4).(eval.BoolVal).V {
		t.Errorf("float bits mismatch: %v", lv.Display())
	}
}

func TestStage3HostMkdirAndFileSize(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.ToSlash(filepath.Join(dir, "a", "b", "c"))
	fpath := filepath.ToSlash(filepath.Join(dir, "a", "b", "c", "hello.bin"))

	src := `
def run {
    def on_mk(r1) {
        def on_w(r2) {
            def on_sz(r3) {
                host.done((is(r1, result.ok):, is(r2, result.ok):, r3.value))
            }
            host.file_size("` + fpath + `", on_sz)
        }
        host.write_file("` + fpath + `", bytes.from_str("hello world!"):, on_w)
    }
    host.mkdir_all("` + sub + `", on_mk)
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
	val, err := rt.RunEntry("main")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	tv, ok := val.(*eval.TupleVal)
	if !ok || len(tv.Elems) != 3 {
		t.Fatalf("unexpected tuple: %v", val)
	}
	if !tv.Elems[0].(eval.BoolVal).V || !tv.Elems[1].(eval.BoolVal).V || tv.Elems[2].(eval.IntVal).V != 12 {
		t.Errorf("mkdir_all/file_size mismatch: %v", tv.Display())
	}
	if fi, err := os.Stat(fpath); err != nil || fi.Size() != 12 {
		t.Errorf("os.Stat(%s) = (%v, %v), want size 12", fpath, fi, err)
	}
}

func TestStage3VMSemanticsAndAutoMemo(t *testing.T) {
	// 1. Lazy using (unused 1/0 never runs), mutual tail calls (100k steps), +0.0 vs -0.0 auto_memo separation
	src := `
def lazy_vm(flag, x) {
    using 1 / 0 -> boom
    using x * 3 -> safe
    flag ? safe : boom
}

def is_even(n) {
    n == 0 ? true : is_odd(n - 1):
}

def is_odd(n) {
    n == 0 ? false : is_even(n - 1):
}

def sign_bit(f) {
    float.to_bits(f): < 0 ? -1 : 1
}

def main {
    [
        lazy_vm(true, 14):,
        is_even(100000):,
        is_odd(100000):,
        sign_bit(0.0):,
        sign_bit(-0.0):
    ]
}
entry main main:
`
	_, _, got := runSource(t, src, "main")
	lv, ok := got.(*eval.ListVal)
	if !ok || lv.Len() != 5 {
		t.Fatalf("unexpected result: %v", got)
	}
	if lv.Get(0).(eval.IntVal).V != 42 ||
		!lv.Get(1).(eval.BoolVal).V ||
		lv.Get(2).(eval.BoolVal).V ||
		lv.Get(3).(eval.IntVal).V != 1 ||
		lv.Get(4).(eval.IntVal).V != -1 {
		t.Errorf("VM semantics mismatch: %v", lv.Display())
	}

	// 2. CycleError inside VM-compiled def
	cycSrc := `
def cyc(x) {
    using b + 1 -> a
    using a + 1 -> b
    a
}
entry main cyc(1):
`
	prog, err := parser.Parse(cycSrc)
	if err != nil {
		t.Fatalf("parse cycle: %v", err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatalf("check cycle: %v", err)
	}
	rt := eval.New(prog)
	_, err = rt.RunEntry("main")
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "cycle") {
		t.Errorf("expected cycle error in VM, got: %v", err)
	}
}

func TestStage3VMUpSlotGrowthAndEscape(t *testing.T) {
	// 1. opLoadUpSlot triggers deep VM recursion growing rt.vmRegs; caller must reload regs!
	srcGrowth := `
def deep_sum(n) {
    n <= 0 ? 0 : n + deep_sum(n - 1):
}

def outer(k) {
    using deep_sum(k): -> total
    def inner(x) {
        total + x
    }
    inner(7):
}

entry main outer(200):
`
	_, _, got := runSource(t, srcGrowth, "main")
	if iv, ok := got.(eval.IntVal); !ok || iv.V != 20107 {
		t.Fatalf("outer(200) = %v, want 20107", got)
	}

	// 2. Transitive escape propagation through VM opTailCallVM -> non-VM def -> nested closure.
	srcEscape := `
def churn(n, acc) {
    def step(a, b, c, d) { a + b + c + d }
    n <= 0 ? acc : churn(n - 1, acc + step(n, n + 1, n + 2, n + 3):):
}

def make_chain(x) {
    def mid(y) {
        def leaf(z) { x + y + z }
        leaf
    }
    def via_vm(y) {
        mid(y):
    }
    via_vm(10):
}

def main {
    using make_chain(100): -> fn
    using churn(50, 0): -> dummy
    dummy > 0 ? fn(5): : -1
}

entry main main:
`
	_, _, got2 := runSource(t, srcEscape, "main")
	if iv, ok := got2.(eval.IntVal); !ok || iv.V != 115 {
		t.Fatalf("make_chain escape = %v, want 115", got2)
	}

	// 3. Closure escaping past transientNodes[8] cap in a tail-call loop must still mark parent chain escaped.
	srcTransientCap := `
def churn(n, acc) {
    def step(a, b, c, d) { a + b + c + d }
    n <= 0 ? acc : churn(n - 1, acc + step(n, n + 1, n + 2, n + 3):):
}

def loop_cap(i, target) {
    def inner(v) {
        def captured(z) { i + v + z }
        i == target ? captured : loop_cap(i + 1, target):
    }
    inner(i * 10):
}

def main {
    using loop_cap(0, 6): -> fn
    using churn(80, 0): -> dummy
    dummy > 0 ? fn(3): : -1
}

entry main main:
`
	_, _, got3 := runSource(t, srcTransientCap, "main")
	if iv, ok := got3.(eval.IntVal); !ok || iv.V != 69 {
		t.Fatalf("transientNodes cap escape = %v, want 69", got3)
	}
}
