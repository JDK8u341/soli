package eval_test

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/loader"
)

func runPngCodecCLI(t *testing.T, mode string, cliArgs []string, stdin []byte) (stdout []byte, stderr string, exitCode int) {
	t.Helper()
	cmdPath, err := filepath.Abs(filepath.Join("..", "..", "wypn", "cmd", "28-png-codec.soli"))
	if err != nil {
		t.Fatalf("abs path: %v", err)
	}
	prog, err := loader.LoadFile(cmdPath)
	if err != nil {
		t.Fatalf("load 28-png-codec.soli: %v", err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatalf("check 28-png-codec.soli: %v", err)
	}
	rt := eval.New(prog)
	switch mode {
	case "VM":
	case "IR":
		rt.DisableVM()
	case "AST":
		rt.DisableIR()
	default:
		t.Fatalf("unknown mode %q", mode)
	}
	var outBuf, errBuf bytes.Buffer
	rt.Stdin = bytes.NewReader(stdin)
	rt.Stdout = &outBuf
	rt.Stderr = &errBuf
	rt.Args = cliArgs

	_, err = rt.RunEntry("")
	if err != nil {
		if ex, ok := err.(*eval.ExitError); ok {
			return outBuf.Bytes(), errBuf.String(), ex.Code
		}
		t.Fatalf("[%s] unexpected runtime error for args %v: %v", mode, cliArgs, err)
	}
	return outBuf.Bytes(), errBuf.String(), 0
}

func TestW28PngDimensionAndCropOverflow(t *testing.T) {
	rgba16 := make([]byte, 16)
	for i := range rgba16 {
		rgba16[i] = byte(i * 13)
	}
	rgba64 := make([]byte, 64)
	for i := range rgba64 {
		rgba64[i] = byte(i * 3)
	}

	// Build a valid 4x4 reference PNG first to exercise crop transforms.
	png4x4, stderr, code := runPngCodecCLI(t, "VM", []string{"from-rgba", "--width", "4", "--height", "4"}, rgba64)
	if code != 0 || len(png4x4) < 24 {
		t.Fatalf("failed to build 4x4 reference PNG: code=%d stderr=%q len=%d", code, stderr, len(png4x4))
	}
	if gotW, gotH := binary.BigEndian.Uint32(png4x4[16:20]), binary.BigEndian.Uint32(png4x4[20:24]); gotW != 4 || gotH != 4 {
		t.Fatalf("expected 4x4 reference PNG, got %dx%d", gotW, gotH)
	}

	modes := []string{"VM", "IR", "AST"}

	t.Run("from_rgba_dimension_overflow_and_boundaries", func(t *testing.T) {
		badCases := []struct {
			name        string
			width       string
			height      string
			wantErrSub  string
			wantNonZero bool
		}{
			// Exact multiplication-wrap repro: (2^62 + 1) * 4 == 4 (mod 2^64)
			{name: "mul_wrap_width_4611686018427387905_x_4", width: "4611686018427387905", height: "4", wantErrSub: "invalid dimensions", wantNonZero: true},
			{name: "mul_wrap_height_4_x_4611686018427387905", width: "4", height: "4611686018427387905", wantErrSub: "invalid dimensions", wantNonZero: true},
			// Max legal signed int64
			{name: "max_i64_width_x_1", width: "9223372036854775807", height: "1", wantErrSub: "invalid dimensions", wantNonZero: true},
			{name: "1_x_max_i64_height", width: "1", height: "9223372036854775807", wantErrSub: "invalid dimensions", wantNonZero: true},
			{name: "max_i64_x_max_i64", width: "9223372036854775807", height: "9223372036854775807", wantErrSub: "invalid dimensions", wantNonZero: true},
			// 2^32 + 1 u32 truncation trap
			{name: "u32_wrap_4294967297_x_4", width: "4294967297", height: "4", wantErrSub: "invalid dimensions", wantNonZero: true},
			// Parse overflow (> max int64)
			{name: "parse_overflow_9223372036854775808", width: "9223372036854775808", height: "4", wantErrSub: "invalid --width", wantNonZero: true},
			// Zero / negative dimensions
			{name: "zero_width", width: "0", height: "4", wantErrSub: "invalid dimensions", wantNonZero: true},
			{name: "zero_height", width: "4", height: "0", wantErrSub: "invalid dimensions", wantNonZero: true},
			{name: "neg_width", width: "-1", height: "4", wantErrSub: "invalid dimensions", wantNonZero: true},
			{name: "neg_height", width: "4", height: "-1", wantErrSub: "invalid dimensions", wantNonZero: true},
			// Just above 16M pixel limit
			{name: "above_limit_4097_x_4096", width: "4097", height: "4096", wantErrSub: "invalid dimensions", wantNonZero: true},
			{name: "above_limit_16777217_x_1", width: "16777217", height: "1", wantErrSub: "invalid dimensions", wantNonZero: true},
			{name: "above_limit_1_x_16777217", width: "1", height: "16777217", wantErrSub: "invalid dimensions", wantNonZero: true},
			// Exact 16M pixel boundary passes dimension check and fails only on short RGBA payload
			{name: "exact_limit_4096_x_4096_short_payload", width: "4096", height: "4096", wantErrSub: "RGBA byte count", wantNonZero: true},
			{name: "exact_limit_16777216_x_1_short_payload", width: "16777216", height: "1", wantErrSub: "RGBA byte count", wantNonZero: true},
		}

		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				for _, mode := range modes {
					out, errStr, code := runPngCodecCLI(t, mode, []string{"from-rgba", "--width", tc.width, "--height", tc.height}, rgba16)
					if code == 0 {
						t.Fatalf("[%s] expected non-zero exit for %sx%s, got exit 0 with %d bytes", mode, tc.width, tc.height, len(out))
					}
					if len(out) != 0 {
						t.Errorf("[%s] expected empty stdout on invalid dimensions, got %d bytes", mode, len(out))
					}
					if !strings.Contains(errStr, tc.wantErrSub) {
						t.Errorf("[%s] expected stderr containing %q, got %q", mode, tc.wantErrSub, errStr)
					}
				}
			})
		}

		// Normal valid 1x4 boundary succeeds across all 3 modes with identical bytes.
		var refOut []byte
		for _, mode := range modes {
			out, errStr, code := runPngCodecCLI(t, mode, []string{"from-rgba", "--width", "1", "--height", "4"}, rgba16)
			if code != 0 {
				t.Fatalf("[%s] 1x4 from-rgba failed: code=%d stderr=%q", mode, code, errStr)
			}
			if len(out) < 24 || binary.BigEndian.Uint32(out[16:20]) != 1 || binary.BigEndian.Uint32(out[20:24]) != 4 {
				t.Fatalf("[%s] 1x4 PNG header invalid", mode)
			}
			if refOut == nil {
				refOut = out
			} else if !bytes.Equal(refOut, out) {
				t.Errorf("[%s] 1x4 PNG output differs from VM", mode)
			}
		}
	})

	t.Run("crop_addition_overflow_and_boundaries", func(t *testing.T) {
		badRects := []struct {
			name string
			rect string
		}{
			// Signed int64 addition wrap: 1 + 9223372036854775807 == -9223372036854775808
			{name: "add_wrap_rx_rw", rect: "1,0,9223372036854775807,1"},
			{name: "add_wrap_ry_rh", rect: "0,1,1,9223372036854775807"},
			{name: "add_wrap_both", rect: "2,2,9223372036854775806,9223372036854775806"},
			{name: "max_i64_rx", rect: "9223372036854775807,0,1,1"},
			{name: "max_i64_ry", rect: "0,9223372036854775807,1,1"},
			{name: "rx_equals_w", rect: "4,0,1,1"},
			{name: "ry_equals_h", rect: "0,4,1,1"},
			{name: "rw_exceeds_remaining", rect: "2,0,3,1"},
			{name: "rh_exceeds_remaining", rect: "0,2,1,3"},
			{name: "zero_rw", rect: "0,0,0,1"},
			{name: "neg_rx", rect: "-1,0,2,2"},
		}
		for _, tc := range badRects {
			t.Run(tc.name, func(t *testing.T) {
				for _, mode := range modes {
					out, errStr, code := runPngCodecCLI(t, mode, []string{"transform", "--op", "crop", "--rect", tc.rect}, png4x4)
					if code == 0 {
						t.Fatalf("[%s] expected crop failure for --rect %s, got exit 0 (%d bytes)", mode, tc.rect, len(out))
					}
					if len(out) != 0 {
						t.Errorf("[%s] expected empty stdout on crop error, got %d bytes", mode, len(out))
					}
					if !strings.Contains(errStr, "crop rect") {
						t.Errorf("[%s] expected crop rect error, got %q", mode, errStr)
					}
				}
			})
		}

		// Valid boundary crops: full image (0,0,4,4) and bottom-right corner (3,3,1,1).
		goodRects := []struct {
			rect  string
			wantW uint32
			wantH uint32
		}{
			{rect: "0,0,4,4", wantW: 4, wantH: 4},
			{rect: "3,3,1,1", wantW: 1, wantH: 1},
		}
		for _, tc := range goodRects {
			for _, mode := range modes {
				out, errStr, code := runPngCodecCLI(t, mode, []string{"transform", "--op", "crop", "--rect", tc.rect}, png4x4)
				if code != 0 {
					t.Fatalf("[%s] valid crop %s failed: code=%d stderr=%q", mode, tc.rect, code, errStr)
				}
				if len(out) < 24 || binary.BigEndian.Uint32(out[16:20]) != tc.wantW || binary.BigEndian.Uint32(out[20:24]) != tc.wantH {
					t.Fatalf("[%s] valid crop %s produced wrong dimensions", mode, tc.rect)
				}
			}
		}
	})
}
