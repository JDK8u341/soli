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

func TestBytesAndBitwiseAndTCOAndRunST(t *testing.T) {
	src := `
def helper {
    fn hash_sample(bs) {
        let h0 = 0xcbf29ce484222325
        let h1 = (h0 ^ bs:get(0)) * 0x100000001b3
        let h2 = h1 ^ (h1 >>> 33)
        let mask = (~0) & 0xff
        (h2 & mask) | (1 << 4)
    }

    // Pure function using run_st + TCO recursion (zero IO/effect leakage!).
    fn build_odd_digits(limit) {
        run_st {
            let bb = st:bytes(16):
            self:step(1, limit, 0, bb)
        }
    }

    fn step(i, limit, sum, bb) {
        if i > limit {
            return (sum, bb:to_bytes():to_str())
        }
        if i % 2 == 0 {
            return self:step(i + 1, limit, sum, bb)
        }
        bb:push_byte(0x30 + i)
        self:step(i + 1, limit, sum + i, bb)
    }
}

effect[IO] def main(
    using io;
    using helper;
) {
    fn : {
        let raw = bytes_from_list:([0x41, 0x00, 0xFF, 0x0A, 0x42])
        assert:(raw:len() == 5, "bytes len")
        assert:(raw:get(1) == 0, "nul byte")
        assert:(raw:get(-1) == 0x42, "neg index")
        assert:(raw:index_of(0x0A, 0) == 3, "index_of lf")
        assert:(raw:slice(0, 2):to_list() == [0x41, 0x00], "slice")

        let pair = helper:build_odd_digits(7)
        assert:(pair:first() == 16, "1+3+5+7")
        assert:(pair:second() == "1357", "run_st bytebuf push")
        let _ = helper:hash_sample(raw)
        io:write_bytes(raw:slice(0, 1)):
        io:flush():
        pair:first()
    }
}

entry prod main(io = io):
`
	out, _, val := runSource(t, src, "prod")
	if out != "A" {
		t.Fatalf("stdout = %q, want %q", out, "A")
	}
	if val.Display() != "16" {
		t.Fatalf("val = %s, want 16", val.Display())
	}
}

func TestSysExitAndStreamingFSHandles(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "sample.bin")
	if err := os.WriteFile(fp, []byte("AB\x00CD\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	escapedPath := strings.ReplaceAll(fp, `\`, `\\`)

	src := `
effect[IO, FS, Sys] def main(
    using io;
    using fs;
    using sys;
) {
    fn : {
        let missing = fs:open_read("` + escapedPath + `.nope"):
        assert:(missing.tag == "err", "missing returns err record")

        let ok = fs:open_read("` + escapedPath + `"):
        assert:(ok.tag == "ok", "existing returns ok record")
        let fh = ok.value
        let data = fh:read_bytes(1024)
        fh:close()
        assert:(fh:is_closed(), "deterministic close")
        io:write_bytes(data):
        sys:exit(2):
    }
}

entry prod main(io = io, fs = fs, sys = sys):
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
	_, err = rt.RunEntry("prod")
	var exitErr *eval.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 2 {
		t.Fatalf("expected ExitError(2), got %v", err)
	}
	if outBuf.String() != "AB\x00CD\n" {
		t.Fatalf("flushed stdout = %q, want %q", outBuf.String(), "AB\x00CD\n")
	}
}

func TestTypedEffectBoundaryChecks(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "assign to immutable let rejected even with State effect",
			src:  `effect[State] def e { fn : { let x = 1; x = 2 } } entry e():`,
			want: "not a declared `state`",
		},
		{
			name: "IO effect cannot call FS",
			src:  `effect[IO] def e(using fs;) { fn : { fs:exists("x"): } } entry e():`,
			want: "missing effect(s) [FS]",
		},
		{
			name: "State effect cannot call IO",
			src:  `effect[State] def e(using io;) { state n = 0; fn : { io:println(n): } } entry e():`,
			want: "missing effect(s) [IO]",
		},
		{
			name: "pure def using sys rejected",
			src:  `def p(using sys;) { fn : { sys:exit(1): } } entry p():`,
			want: "explicit effect boundary violation",
		},
		{
			name: "pure def using st outside run_st rejected",
			src:  `def p(using st;) { fn : { st:bytes(): } } entry p():`,
			want: "missing effect(s) [ST]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := parser.Parse(tc.src)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			err = checker.Check(prog)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err %v, want substring %q", err, tc.want)
			}
		})
	}
}

// Regression test for Bug #1 caught by wypn #01 mininl:
// Pure helper `fn` methods with varying arguments MUST NOT leak unbounded entries into rt.Memo/callMemo.
func TestPureFnMethodCallsDoNotLeakMemo(t *testing.T) {
	src := `
def fmt {
    fn tag(n) { "line-{n}" }
    fn loop(i, last) {
        if i >= 5000 { return last }
        self:loop(i + 1, self:tag(i))
    }
}
def main(using fmt;) {
    fn : { fmt:loop(0, "") }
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
def check {
    fn : {
        let i1 = parse_int:("  -42\r\n")
        assert:(i1:get("tag") == "ok" && i1:get("value") == -42, "parse_int str")
        let i2 = parse_int:(bytes_from_str:("9223372036854775807"))
        assert:(i2:get("tag") == "ok" && i2:get("value") == 0x7fffffffffffffff, "parse_int max i64 bytes")
        let i3 = parse_int:("9223372036854775808")
        assert:(i3:get("tag") == "err", "parse_int overflow")
        let i4 = parse_int:("1_000")
        assert:(i4:get("tag") == "err", "parse_int underscore rejected")
        let i5 = parse_int:("")
        assert:(i5:get("tag") == "err", "parse_int empty")
        let i6 = parse_int:(123)
        assert:(i6:get("tag") == "err", "parse_int wrong type")

        let f1 = parse_float:("  -1.5e2 ")
        assert:(f1:get("tag") == "ok" && f1:get("value") == -150.0, "parse_float sci")
        let f2 = parse_float:(bytes_from_str:("NaN"))
        assert:(f2:get("tag") == "ok" && f2:get("value"):is_nan(), "parse_float nan")
        let f3 = parse_float:("-Inf")
        assert:(f3:get("tag") == "ok" && f3:get("value"):is_inf(), "parse_float -inf")
        let f4 = parse_float:("-0.0")
        assert:(f4:get("tag") == "ok" && f4:get("value") == 0.0, "parse_float -0.0")
        let f5 = parse_float:("0x1.fp3")
        assert:(f5:get("tag") == "err", "parse_float hex float rejected")
        let f6 = parse_float:("1_0.5")
        assert:(f6:get("tag") == "err", "parse_float underscore rejected")
        let f7 = parse_float:("nope")
        assert:(f7:get("tag") == "err", "parse_float garbage")
        true
    }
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
def check {
    fn : {
        let hay = bytes_from_list:([0x41, 0xFF, 0x00, 0x2C, 0x22, 0x0A, 0x80])
        let stops = bytes_from_list:([0x2C, 0x22, 0x0D, 0x0A])
        assert:(hay:index_of_any(stops, 0) == 3, "first csv stop")
        assert:(hay:index_of_any(stops, 4) == 4, "quote at 4")
        assert:(hay:index_of_any(stops, 5) == 5, "lf at 5")
        assert:(hay:index_of_any(stops, 6) == -1, "no stop after 5")
        assert:(hay:index_of_any(bytes_from_list:([0xFF, 0x80]), 0) == 1, "high byte 0xFF")
        assert:(hay:index_of_any(bytes_from_list:([0xFF, 0x80]), 2) == 6, "high byte 0x80")
        assert:(hay:index_of_any(bytes_empty:(), 0) == -1, "empty needle")
        assert:(hay:index_of_any(stops, 100) == -1, "from past len")
        true
    }
}
entry prod check():
`
	_, _, val := runSource(t, src, "prod")
	if val.Display() != "true" {
		t.Fatalf("val = %s, want true", val.Display())
	}
}
