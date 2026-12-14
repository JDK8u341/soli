package eval_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
)

func TestBytesBitwisePureTCOAndRope(t *testing.T) {
	src := `
def CheckRes(len_ok, nul_ok, neg_ok, idx_ok, slice_ok, pair, hash_mix, lead)

def helper(
    using bytes.from_list([0x41, 0x00, 0xFF, 0x0A, 0x42]): -> raw;
    using (0xcbf29ce484222325 ^ bytes.get(raw, 0):) * 0x100000001b3 -> h1;
    using h1 ^ (h1 >>> 33) -> h2;
    using (~0) & 0xff -> mask;
) {
    def step(i, limit, sum, bb) {
        if i > limit {
                (sum, bytes.to_str(bb):)
            } else if i % 2 == 0 {
                step(i + 1, limit, sum, bb):
            } else {
                step(i + 1, limit, sum + i, bytes.push_byte(bb, 0x30 + i):):
            }
    }

    CheckRes(
            len_ok   = bytes.len(raw): == 5,
            nul_ok   = bytes.get(raw, 1): == 0,
            neg_ok   = bytes.get(raw, -1): == 0x42,
            idx_ok   = bytes.index_of(raw, 0x0A, 0): == 3,
            slice_ok = bytes.to_list(bytes.slice(raw, 0, 2):): == [0x41, 0x00],
            pair     = self.step(1, 7, 0, bytes.empty:):,
            hash_mix = (h2 & mask) | (1 << 4),
            lead     = bytes.slice(raw, 0, 1):
        )
}

def main(using helper -> res;) {
    if (res:).len_ok && (res:).nul_ok && (res:).neg_ok && (res:).idx_ok && (res:).slice_ok {
            host.write_stdout((res:).lead, host.done_val((res:).pair):)
        } else {
            panic("assertion failed"):
        }
}

entry prod main():
`
	out, _, val := runSource(t, src, "prod")
	if out != "A" {
		t.Fatalf("stdout = %q, want %q", out, "A")
	}
	if val.Display() != `(16, "1357")` {
		t.Fatalf("val = %s, want (16, \"1357\")", val.Display())
	}
}

func TestDialogueExitAndStreamingFDs(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "sample.bin")
	if err := os.WriteFile(fp, []byte("AB\x00CD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	escapedPath := strings.ReplaceAll(fp, `\`, `\\`)

	src := `
def on_ok_open(res) {
    def on_read(data) {
        host.close_fd(res.value, host.write_stdout(data, host.exit(2)))
    }
    if !is(res, result.ok): {
        host.fail(1, "expected ok open"):
    } else {
        host.read_fd(res.value, 1024, on_read)
    }
}

def on_miss_open(res) {
    if !is(res, result.err): {
        host.fail(1, "expected err on missing file"):
    } else {
        host.open_read("` + escapedPath + `", on_ok_open)
    }
}

entry host.open_read("` + escapedPath + `.nope", on_miss_open)
`
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatalf("check: %v", err)
	}
	rt := eval.New(prog)
	var outBuf bytes.Buffer
	rt.Stdout = &outBuf
	_, err = rt.RunEntry("")
	var exitErr *eval.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 2 {
		t.Fatalf("expected ExitError(2), got %v", err)
	}
	if outBuf.String() != "AB\x00CD\n" {
		t.Fatalf("flushed stdout = %q, want %q", outBuf.String(), "AB\x00CD\n")
	}
}

// Regression test for Bug #1 caught by wypn #01 mininl:
// Nested helper defs with varying arguments MUST NOT leak unbounded entries into rt.Memo.
func TestNestedDefCallsDoNotLeakMemo(t *testing.T) {
	src := `
def fmt {
    def tag(n) { "line-{n}" }
    def loop(i, last) {
        if i >= 5000 { last } else { loop(i + 1, tag(i):): }
    }
}
def main {
    fmt.loop(0, ""):
}
entry prod main():
`
	_, rt, val := runSource(t, src, "prod")
	if val.Display() != "line-4999" {
		t.Fatalf("val = %s, want line-4999", val.Display())
	}
	if len(rt.Memo) > 5 {
		t.Fatalf("unexpected unbounded rt.Memo growth: len=%d", len(rt.Memo))
	}
}

func TestParseIntAndParseFloat(t *testing.T) {
	src := `
def check(
    using parse_int("  -42\r\n"):                       -> i1;
    using parse_int(bytes.from_str("9223372036854775807"):): -> i2;
    using parse_int("9223372036854775808"):             -> i3;
    using parse_int("1_000"):                           -> i4;
    using parse_int(""):                                -> i5;
    using parse_int(123):                               -> i6;
    using parse_float("  -1.5e2 "):                     -> f1;
    using parse_float(bytes.from_str("NaN"):):          -> f2;
    using parse_float("-Inf"):                          -> f3;
    using parse_float("-0.0"):                          -> f4;
    using parse_float("0x1.fp3"):                       -> f5;
    using parse_float("1_0.5"):                         -> f6;
    using parse_float("nope"):                          -> f7;
) {
    is(i1, result.ok): && i1.value == -42 &&
        is(i2, result.ok): && i2.value == 0x7fffffffffffffff &&
        is(i3, result.err): &&
        is(i4, result.err): &&
        is(i5, result.err): &&
        is(i6, result.err): &&
        is(f1, result.ok): && f1.value == -150.0 &&
        is(f2, result.ok): && float.is_nan(f2.value): &&
        is(f3, result.ok): && float.is_inf(f3.value): &&
        is(f4, result.ok): && f4.value == 0.0 &&
        is(f5, result.err): &&
        is(f6, result.err): &&
        is(f7, result.err):
}
entry prod check():
`
	_, _, val := runSource(t, src, "prod")
	if val.Display() != "true" {
		t.Fatalf("val = %s, want true", val.Display())
	}
}

func TestBytesIndexOfAny(t *testing.T) {
	src := `
def check(
    using bytes.from_list([0x41, 0xFF, 0x00, 0x2C, 0x22, 0x0A, 0x80]): -> hay;
    using bytes.from_list([0x2C, 0x22, 0x0D, 0x0A]): -> stops;
) {
    bytes.index_of_any(hay, stops, 0): == 3 &&
        bytes.index_of_any(hay, stops, 4): == 4 &&
        bytes.index_of_any(hay, stops, 5): == 5 &&
        bytes.index_of_any(hay, stops, 6): == -1 &&
        bytes.index_of_any(hay, bytes.from_list([0xFF, 0x80]):, 0): == 1 &&
        bytes.index_of_any(hay, bytes.from_list([0xFF, 0x80]):, 2): == 6 &&
        bytes.index_of_any(hay, bytes.empty:, 0): == -1 &&
        bytes.index_of_any(hay, stops, 100): == -1
}
entry prod check():
`
	_, _, val := runSource(t, src, "prod")
	if val.Display() != "true" {
		t.Fatalf("val = %s, want true", val.Display())
	}
}
