package eval_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/parser"
)

func runWithConfig(t *testing.T, src, entry string, cfg func(rt *eval.Runtime)) (stdout, stderr string, rt *eval.Runtime, val eval.Value, err error) {
	t.Helper()
	prog, perr := parser.Parse(src)
	if perr != nil {
		t.Fatalf("parse error: %v", perr)
	}
	if cerr := checker.Check(prog); cerr != nil {
		t.Fatalf("check error: %v", cerr)
	}
	rt = eval.New(prog)
	var outBuf, errBuf bytes.Buffer
	rt.Stdout = &outBuf
	rt.Stderr = &errBuf
	if cfg != nil {
		cfg(rt)
	}
	val, err = rt.RunEntry(entry)
	return outBuf.String(), errBuf.String(), rt, val, err
}

func evalExprResult(t *testing.T, body string) eval.Value {
	t.Helper()
	src := "def main {\n" + body + "\n}\nentry main():\n"
	_, _, _, val, err := runWithConfig(t, src, "", nil)
	if err != nil {
		t.Fatalf("unexpected runtime error: %v", err)
	}
	return val
}

func evalExprErr(t *testing.T, body string, wantSubstr string) {
	t.Helper()
	src := "def main {\n" + body + "\n}\nentry main():\n"
	_, _, _, _, err := runWithConfig(t, src, "", nil)
	if err == nil {
		t.Fatalf("expected runtime error containing %q, got nil", wantSubstr)
	}
	if !strings.Contains(err.Error(), wantSubstr) {
		t.Fatalf("got error %q, want substring %q", err.Error(), wantSubstr)
	}
}

func TestPureConversionsAndIntrospection(t *testing.T) {
	cases := []struct {
		name string
		expr string
		want string
	}{
		{"to_str int", `to_str(42):`, "42"},
		{"to_str pipe", `true |> to_str`, "true"},
		{"to_str inst", `to_str(3.5):`, "3.5"},
		{"to_int from int", `to_int(7):`, "7"},
		{"to_int from float", `to_int(3.9):`, "3"},
		{"to_int from neg float", `to_int(-3.9):`, "-3"},
		{"to_int from bool true", `to_int(true):`, "1"},
		{"to_int from bool false", `to_int(false):`, "0"},
		{"to_int from str decimal", `to_int(" -42 "):`, "-42"},
		{"to_int from str leading zero", `to_int("08"):`, "8"},
		{"to_int from str hex", `to_int("0xff"):`, "255"},
		{"to_int from str bin", `to_int("0b1010"):`, "10"},
		{"to_int from str oct", `to_int("0o17"):`, "15"},
		{"to_int pipe", `"99" |> to_int`, "99"},
		{"to_float from float", `to_float(2.5):`, "2.5"},
		{"to_float from int", `to_float(5):`, "5"},
		{"to_float from bool", `to_float(true):`, "1"},
		{"to_float from str", `to_float(" 3.25 "):`, "3.25"},
		{"to_float pipe", `4 |> to_float`, "4"},
		{"to_bool true", `to_bool(true):`, "true"},
		{"to_bool false", `to_bool(false):`, "false"},
		{"to_bool nil", `to_bool(nil):`, "false"},
		{"to_bool zero truthy", `to_bool(0):`, "true"},
		{"to_bool str truthy", `"" |> to_bool`, "true"},
		{"type_of int", `type_of(1):`, "Int"},
		{"type_of float", `type_of(1.5):`, "Float"},
		{"type_of str", `type_of("hi"):`, "Str"},
		{"type_of bool", `type_of(false):`, "Bool"},
		{"type_of nil", `type_of(nil):`, "Nil"},
		{"type_of list", `[1, 2] |> type_of`, "List"},
		{"type_of tuple", `type_of((1, 2)):`, "Tuple"},
		{"type_of node", `type_of(result.ok(1)):`, "Node"},
		{"is_nil true", `is_nil(nil):`, "true"},
		{"is_nil false int", `is_nil(0):`, "false"},
		{"is_nil false bool", `false |> is_nil`, "false"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := evalExprResult(t, tc.expr)
			if got.Display() != tc.want {
				t.Fatalf("expr %s = %q, want %q", tc.expr, got.Display(), tc.want)
			}
		})
	}

	evalExprErr(t, `to_int("nope"):`, "invalid integer string")
	evalExprErr(t, `to_int(nil):`, "cannot convert Nil to Int")
	evalExprErr(t, `to_float("nope"):`, "invalid float string")
	evalExprErr(t, `to_float([]):`, "cannot convert List to Float")
}

func TestPureCollectionsAndHOFs(t *testing.T) {
	src := `
def dbl(x) { x * 2 }
def is_even(x) { x % 2 == 0 }
def lt3(x) { x < 3 }
def gt3(x) { x > 3 }
def dup(x) { [x, x * 10] }
def add_op(a, b) { a + b }
def sub_op(a, b) { a - b }
def prepend_op(el, acc) { concat([el], acc): }
def neg(x) { -x }
def str_len(s) { len(s): }
def mod2_label(x) { if x % 2 == 0 { "even" } else { "odd" } }
def Item(k, id)
def item_key(r) { r.k }

def main {
    [
            ("concat_list", concat([1, 2], [3], [4, 5]):),
            ("concat_str",  concat("a", "b", "c"):),
            ("concat_zero", concat:),
            ("len_list",    len([1, 2, 3]):),
            ("len_tuple",   len((1, 2)):),
            ("len_str",     len("你好!"):),
            ("range1",      range(4):),
            ("range2",      range(2, 6):),
            ("range3_pos",  range(0, 10, 3):),
            ("range3_neg",  range(5, 0, -2):),
            ("range_empty", range(5, 2):),
            ("repeat_dir",  repeat("x", 3):),
            ("repeat_pipe", "y" |> repeat(2)),
            ("repeat_inst", repeat(7, 3):),
            ("repeat_zero", repeat(1, 0):),
            ("repeat_neg",  repeat(1, -2):),
            ("map_pipe",    [1, 2, 3] |> map(dbl)),
            ("map_dir",     map([1, 2, 3], dbl):),
            ("filter_pipe", [1, 2, 3, 4] |> filter(is_even)),
            ("filter_dir",  filter([1, 2, 3, 4], is_even):),
            ("fm_pipe",     [1, 2] |> flat_map(dup)),
            ("fm_dir",      flat_map([1, 2], dup):),
            ("fold_pipe",   [1, 2, 3, 4] |> fold(0, add_op)),
            ("fold_dir",    fold([1, 2, 3, 4], 10, sub_op):),
            ("foldr_sub",   [1, 2, 3] |> fold_right(0, sub_op)),
            ("foldr_dir",   fold_right([1, 2, 3], [], prepend_op):),
            ("part_pipe",   [1, 2, 3, 4] |> partition(is_even)),
            ("part_dir",    partition([1, 2, 3, 4], is_even):),
            ("zip_dir",     zip([1, 2, 3], ["a", "b"]):),
            ("zip_pipe",    [1, 2] |> zip(["a", "b", "c"])),
            ("zw_pipe",     [1, 2, 3] |> zip_with([10, 20, 30], add_op)),
            ("zw_curried",  zip_with([1, 2], [10, 20], add_op):),
            ("zw_dir",      zip_with([5, 6], [1, 2], sub_op):),
            ("any_true",    [1, 3, 4] |> any(is_even)),
            ("any_false",   any([1, 3, 5], is_even):),
            ("any_empty",   [] |> any(is_even)),
            ("all_true",    [2, 4, 6] |> all(is_even)),
            ("all_false",   all([2, 3, 4], is_even):),
            ("all_empty",   [] |> all(is_even)),
            ("find_hit",    [1, 2, 4, 6] |> find(gt3)),
            ("find_miss",   find([1, 2, 3], gt3):),
            ("count_pipe",  [1, 2, 3, 4, 5, 6] |> count(is_even)),
            ("count_dir",   count([1, 2, 3, 4], gt3):),
            ("take_pipe",   [10, 20, 30, 40] |> take(2)),
            ("take_dir",    take([10, 20], 5):),
            ("take_zero",   take([10, 20], 0):),
            ("take_neg",    take([10, 20], -1):),
            ("drop_pipe",   [10, 20, 30, 40] |> drop(2)),
            ("drop_dir",    drop([10, 20], 5):),
            ("drop_neg",    drop([10, 20], -3):),
            ("tw_pipe",     [1, 2, 3, 1, 2] |> take_while(lt3)),
            ("tw_dir",      take_while([1, 2, 3, 1], lt3):),
            ("dw_pipe",     [1, 2, 3, 1, 2] |> drop_while(lt3)),
            ("dw_dir",      drop_while([1, 2, 3, 1], lt3):),
            ("rev_list",    [1, 2, 3] |> reverse),
            ("rev_str",     reverse("a你b好"):),
            ("sort_pipe",   [3, 1, 4, 2] |> sort_by(neg)),
            ("sort_dir",    sort_by(["ccc", "a", "bb"], str_len):),
            ("sort_stable", [Item(2, "a"), Item(1, "b"), Item(2, "c")] |> sort_by(item_key)),
            ("group_pipe",  [1, 2, 3, 4, 5] |> group_by(mod2_label)),
            ("group_dir",   group_by([], mod2_label):),
            ("chunk_pipe",  [1, 2, 3, 4, 5] |> chunk(2)),
            ("chunk_dir",   chunk([1, 2, 3, 4], 2):),
            ("chunk_empty", chunk([], 3):),
            ("sum_ints",    [1, 2, 3, 4] |> sum),
            ("sum_mixed",   sum([1, 2.5, 3]):),
            ("sum_empty",   sum([]):),
            ("prod_ints",   [2, 3, 4] |> product),
            ("prod_mixed",  product([2, 3, 0.5]):),
            ("prod_empty",  product([]):)
        ]
}
entry main():
`
	_, _, _, val, err := runWithConfig(t, src, "", nil)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	gotMap := pairsToMap(t, val)

	wants := map[string]string{
		"concat_list": `[1, 2, 3, 4, 5]`,
		"concat_str":  `abc`,
		"concat_zero": `[]`,
		"len_list":    `3`,
		"len_tuple":   `2`,
		"len_str":     `3`,
		"range1":      `[0, 1, 2, 3]`,
		"range2":      `[2, 3, 4, 5]`,
		"range3_pos":  `[0, 3, 6, 9]`,
		"range3_neg":  `[5, 3, 1]`,
		"range_empty": `[]`,
		"repeat_dir":  `["x", "x", "x"]`,
		"repeat_pipe": `["y", "y"]`,
		"repeat_inst": `[7, 7, 7]`,
		"repeat_zero": `[]`,
		"repeat_neg":  `[]`,
		"map_pipe":    `[2, 4, 6]`,
		"map_dir":     `[2, 4, 6]`,
		"filter_pipe": `[2, 4]`,
		"filter_dir":  `[2, 4]`,
		"fm_pipe":     `[1, 10, 2, 20]`,
		"fm_dir":      `[1, 10, 2, 20]`,
		"fold_pipe":   `10`,
		"fold_dir":    `0`, // (((10-1)-2)-3)-4 = 0
		"foldr_sub":   `2`, // 1 - (2 - (3 - 0)) = 2
		"foldr_dir":   `[1, 2, 3]`,
		"part_pipe":   `([2, 4], [1, 3])`,
		"part_dir":    `([2, 4], [1, 3])`,
		"zip_dir":     `[(1, "a"), (2, "b")]`,
		"zip_pipe":    `[(1, "a"), (2, "b")]`,
		"zw_pipe":     `[11, 22, 33]`,
		"zw_curried":  `[11, 22]`,
		"zw_dir":      `[4, 4]`,
		"any_true":    `true`,
		"any_false":   `false`,
		"any_empty":   `false`,
		"all_true":    `true`,
		"all_false":   `false`,
		"all_empty":   `true`,
		"find_hit":    `4`,
		"find_miss":   `nil`,
		"count_pipe":  `3`,
		"count_dir":   `1`,
		"take_pipe":   `[10, 20]`,
		"take_dir":    `[10, 20]`,
		"take_zero":   `[]`,
		"take_neg":    `[]`,
		"drop_pipe":   `[30, 40]`,
		"drop_dir":    `[]`,
		"drop_neg":    `[10, 20]`,
		"tw_pipe":     `[1, 2]`,
		"tw_dir":      `[1, 2]`,
		"dw_pipe":     `[3, 1, 2]`,
		"dw_dir":      `[3, 1]`,
		"rev_list":    `[3, 2, 1]`,
		"rev_str":     `好b你a`,
		"sort_pipe":   `[4, 3, 2, 1]`,
		"sort_dir":    `["a", "bb", "ccc"]`,
		"sort_stable": `[Item(1, "b"), Item(2, "a"), Item(2, "c")]`,
		"group_pipe":  `[("odd", [1, 3, 5]), ("even", [2, 4])]`,
		"group_dir":   `[]`,
		"chunk_pipe":  `[[1, 2], [3, 4], [5]]`,
		"chunk_dir":   `[[1, 2], [3, 4]]`,
		"chunk_empty": `[]`,
		"sum_ints":    `10`,
		"sum_mixed":   `6.5`,
		"sum_empty":   `0`,
		"prod_ints":   `24`,
		"prod_mixed":  `3`,
		"prod_empty":  `1`,
	}

	for k, want := range wants {
		gotVal, exists := gotMap[k]
		if !exists {
			t.Errorf("missing field %q", k)
			continue
		}
		if gotVal.Display() != want {
			t.Errorf("%s: got %s, want %s", k, gotVal.Display(), want)
		}
	}

	// Verify errors on invalid inputs
	evalExprErr(t, `range(0, 5, 0):`, "step cannot be 0")
	evalExprErr(t, `chunk([1, 2], 0):`, "size must be positive")
	evalExprErr(t, `chunk([1, 2], -1):`, "size must be positive")
	evalExprErr(t, `sum([1, "a"]):`, "expected Int or Float")
	evalExprErr(t, `product([1, true]):`, "expected Int or Float")
}

func TestPureMathAndFunctionalBuiltins(t *testing.T) {
	src := `
def inc(x) { x + 1 }
def dbl(x) { x * 2 }
def sq(x)  { x * x }

def main {
    [
            assert(true):,
            assert(2 + 2 == 4, "math works"):,
            (1 == 1) |> assert("piped assert"),
            [
                ("abs_int",     abs(-7):),
                ("abs_float",   -2.5 |> abs),
                ("min_dir",     min(10, 3):),
                ("min_pipe",    10 |> min(3)),
                ("max_dir",     max(10, 3):),
                ("max_pipe",    3 |> max(10)),
                ("clamp_lo",    clamp(-5, 0, 10):),
                ("clamp_mid",   5 |> clamp(0, 10)),
                ("clamp_hi",    clamp(20, 0, 10):),
                ("pow_int",     pow(2, 10):),
                ("pow_zero",    pow(5, 0):),
                ("pow_neg",     pow(2, -1):),
                ("pow_pipe",    3 |> pow(3)),
                ("pow_float",   pow(9, 0.5):),
                ("sqrt_int",    sqrt(16):),
                ("sqrt_float",  2.25 |> sqrt),
                ("sqrt_zero",   sqrt(0):),
                ("floor_pos",   floor(3.9):),
                ("floor_neg",   floor(-1.2):),
                ("floor_int",   floor(5):),
                ("ceil_pos",    ceil(3.1):),
                ("ceil_neg",    ceil(-1.8):),
                ("round_up",    round(3.5):),
                ("round_down",  round(3.4):),
                ("round_neg",   round(-1.5):),
                ("id_val",      id(42):),
                ("id_pipe",     "soli" |> id),
                ("const_cur",   (const(99):)(123):),
                ("const_dir",   const(7, 8):),
                ("const_map",   [1, 2, 3] |> map(const(0):)),
                ("comp_2",      (compose(dbl, inc):)(4):),
                ("comp_pipe",   4 |> compose(inc, dbl):),
                ("comp_3",      (compose(sq, dbl, inc):)(2):),
                ("comp_dir",    5 |> compose(dbl, inc):),
                ("comp_map",    [1, 2, 3] |> map(compose(dbl, inc):))
            ]
        ] |> list.last
}
entry main():
`
	_, _, _, val, err := runWithConfig(t, src, "", nil)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	gotMap := pairsToMap(t, val)
	wants := map[string]string{
		"abs_int":    "7",
		"abs_float":  "2.5",
		"min_dir":    "3",
		"min_pipe":   "3",
		"max_dir":    "10",
		"max_pipe":   "10",
		"clamp_lo":   "0",
		"clamp_mid":  "5",
		"clamp_hi":   "10",
		"pow_int":    "1024",
		"pow_zero":   "1",
		"pow_neg":    "0.5",
		"pow_pipe":   "27",
		"pow_float":  "3",
		"sqrt_int":   "4",
		"sqrt_float": "1.5",
		"sqrt_zero":  "0",
		"floor_pos":  "3",
		"floor_neg":  "-2",
		"floor_int":  "5",
		"ceil_pos":   "4",
		"ceil_neg":   "-1",
		"round_up":   "4",
		"round_down": "3",
		"round_neg":  "-2",
		"id_val":     "42",
		"id_pipe":    "soli",
		"const_cur":  "99",
		"const_dir":  "7",
		"const_map":  "[0, 0, 0]",
		"comp_2":     "10", // dbl(inc(4)) = 10
		"comp_pipe":  "9",  // inc(dbl(4)) = 9
		"comp_3":     "36", // sq(dbl(inc(2))) = sq(6) = 36
		"comp_dir":   "12", // dbl(inc(5)) = 12
		"comp_map":   "[4, 6, 8]",
	}
	for k, want := range wants {
		if got := gotMap[k].Display(); got != want {
			t.Errorf("%s: got %s, want %s", k, got, want)
		}
	}

	evalExprErr(t, `clamp(5, 10, 1):`, "lower bound")
	evalExprErr(t, `sqrt(-4):`, "negative input")
	evalExprErr(t, `assert(false):`, "assertion failed")
	evalExprErr(t, `assert(nil, "must not be nil"):`, "assertion failed: must not be nil")
	evalExprErr(t, `panic("boom"):`, "panic: boom")
	evalExprErr(t, `panic:`, "panic")
}

func TestDialogueIOClockEnvFS(t *testing.T) {
	t.Run("stdio", func(t *testing.T) {
		src := `
def after_read(bs) {
    host.write_stderr("err line\n", host.done_val(bytes.to_str(bs):):)
}
def main {
    host.write_stdout("hello world\n", host.read_stdin(64, after_read))
}
entry main():
`
		stdout, stderr, _, val, err := runWithConfig(t, src, "", func(rt *eval.Runtime) {
			rt.Stdin = strings.NewReader("first\nsecond")
		})
		if err != nil {
			t.Fatalf("runtime error: %v", err)
		}
		if stdout != "hello world\n" || stderr != "err line\n" || val.Display() != "first\nsecond" {
			t.Fatalf("unexpected io results: out=%q err=%q val=%q", stdout, stderr, val.Display())
		}
	})

	t.Run("clock", func(t *testing.T) {
		src := `
def ClockRes(ms, sec, iso)
def on_ms(ms) {
    def on_sec(sec) {
        def on_iso(iso) { host.done_val(ClockRes(ms, sec, iso)): }
        host.clock_iso(on_iso)
    }
    host.clock_sec(on_sec)
}
entry host.clock_ms(on_ms)
`
		beforeSec := time.Now().Unix() - 1
		_, _, _, val, err := runWithConfig(t, src, "", nil)
		afterSec := time.Now().Unix() + 1
		if err != nil {
			t.Fatalf("runtime error: %v", err)
		}
		node := val.(*eval.NodeInstance)
		secV, _ := node.Field("sec")
		msV, _ := node.Field("ms")
		isoV, _ := node.Field("iso")
		sec := secV.(eval.IntVal).V
		ms := msV.(eval.IntVal).V
		iso := isoV.(eval.StrVal).V
		if sec < beforeSec || sec > afterSec {
			t.Fatalf("clock_sec %d outside [%d, %d]", sec, beforeSec, afterSec)
		}
		if ms < beforeSec*1000 || ms > afterSec*1000+999 {
			t.Fatalf("clock_ms %d outside expected range", ms)
		}
		if _, err := time.Parse(time.RFC3339, iso); err != nil {
			t.Fatalf("clock_iso %q invalid: %v", iso, err)
		}
	})

	t.Run("env_and_args", func(t *testing.T) {
		t.Setenv("SOLI_TEST_ENV_KEY", "soli_val")
		src := `
def EnvRes(args, present, missing)
def got_args(args) {
    def got_key(present) {
        def got_miss(missing) {
            host.done_val(EnvRes(args, present, missing)):
        }
        host.env_get("SOLI_DEFINITELY_MISSING_XYZ_999", got_miss)
    }
    host.env_get("SOLI_TEST_ENV_KEY", got_key)
}
entry host.args(got_args)
`
		_, _, _, val, err := runWithConfig(t, src, "", func(rt *eval.Runtime) {
			rt.Args = []string{"--flag", "alpha", "beta"}
		})
		if err != nil {
			t.Fatalf("runtime error: %v", err)
		}
		node := val.(*eval.NodeInstance)
		pres, _ := node.Field("present")
		miss, _ := node.Field("missing")
		argsV, _ := node.Field("args")
		if pres.Display() != "soli_val" || miss.Display() != "nil" || argsV.Display() != `["--flag", "alpha", "beta"]` {
			t.Fatalf("unexpected env node: %s", node.Display())
		}
	})

	t.Run("fs_roundtrip", func(t *testing.T) {
		dir := t.TempDir()
		fp := filepath.ToSlash(filepath.Join(dir, "hello.txt"))
		src := `
def FsRes(before, wrote, after, content)
def after_before(before) {
    def after_write(wrote) {
        def after_after(after) {
            def after_read(res) {
                host.done_val(FsRes(before, wrote, after, bytes.to_str(res.value):)):
            }
            host.read_file("` + fp + `", after_read)
        }
        host.file_exists("` + fp + `", after_after)
    }
    host.write_file("` + fp + `", "hello soli fs!", after_write)
}
entry host.file_exists("` + fp + `", after_before)
`
		_, _, _, val, err := runWithConfig(t, src, "", nil)
		if err != nil {
			t.Fatalf("runtime error: %v", err)
		}
		node := val.(*eval.NodeInstance)
		bef, _ := node.Field("before")
		aft, _ := node.Field("after")
		cnt, _ := node.Field("content")
		if bef.Display() != "false" || aft.Display() != "true" || cnt.Display() != "hello soli fs!" {
			t.Fatalf("unexpected fs node: %s", node.Display())
		}
	})
}

func TestSelfIdentifierAndShadowing(t *testing.T) {
	src := `
def CalcOut(from_using, from_method, shadowed)
def calc(base)(
    using self.triple(base): -> t;
) {
    def offset(n) {
        base + n
    }
    def triple(x) { x * 3 }
    def compute(k) {
        triple(k): + offset(k):
    }
    def shadow_fn(self) { self * 10 }
    CalcOut(t, self.compute(4):, self.shadow_fn(7):)
}

def param_shadow(self) {
    self + 1
}

def Out(c, p)

def main(
    using calc(5) -> c;
    using param_shadow(41) -> p;
) {
    Out(c:, p:)
}
entry main():
`
	_, _, _, val, err := runWithConfig(t, src, "", nil)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	node := val.(*eval.NodeInstance)
	cVal, _ := node.Field("c")
	pVal, _ := node.Field("p")
	cNode := cVal.(*eval.NodeInstance)
	fu, _ := cNode.Field("from_using")
	fm, _ := cNode.Field("from_method")
	sh, _ := cNode.Field("shadowed")
	if fu.Display() != "15" {
		t.Fatalf("from_using = %s, want 15", fu.Display())
	}
	if fm.Display() != "21" {
		t.Fatalf("from_method = %s, want 21", fm.Display())
	}
	if sh.Display() != "70" {
		t.Fatalf("shadowed = %s, want 70", sh.Display())
	}
	if pVal.Display() != "42" {
		t.Fatalf("param_shadow = %s, want 42", pVal.Display())
	}
}

func TestNestedModuleStreams(t *testing.T) {
	src := `
def seq_mod {
    def counter_stream(head)(
        using counter_stream(head + 1) -> tail;
    )

    def take_n(k, s)(
        using take_n(k - 1, s.tail) -> rest;
    ) {
        if k <= 0 { [] } else { concat([s.head], rest:): }
    }
}

def Out(custom, std_out)

def main(
    using seq_mod.counter_stream(10) -> s;
    using seq_mod.take_n(5, s) -> vals;
    using stream.nats(1) -> ns;
    using stream.take(5, ns) -> std_vals;
) {
    Out(vals:, std_vals:)
}
entry main():
`
	_, _, _, val, err := runWithConfig(t, src, "", nil)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	node := val.(*eval.NodeInstance)
	cust, _ := node.Field("custom")
	stdo, _ := node.Field("std_out")
	if cust.Display() != "[10, 11, 12, 13, 14]" {
		t.Fatalf("custom got %s, want [10, 11, 12, 13, 14]", cust.Display())
	}
	if stdo.Display() != "[1, 2, 3, 4, 5]" {
		t.Fatalf("std got %s, want [1, 2, 3, 4, 5]", stdo.Display())
	}
}

func pairsToMap(t *testing.T, v eval.Value) map[string]eval.Value {
	t.Helper()
	lv, ok := v.(*eval.ListVal)
	if !ok {
		t.Fatalf("expected List of pairs, got %T (%s)", v, v.Display())
	}
	m := make(map[string]eval.Value, lv.Len())
	lv.ForEach(func(_ int, el eval.Value) bool {
		tup := el.(*eval.TupleVal)
		m[tup.Elems[0].(eval.StrVal).V] = tup.Elems[1]
		return true
	})
	return m
}

func TestBuiltinRedefinitionRejectedAndShadowingAllowed(t *testing.T) {
	badSrc := `
def map { 0 }
entry map():
`
	prog, err := parser.Parse(badSrc)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	err = checker.Check(prog)
	if err == nil || !strings.Contains(err.Error(), "cannot redefine built-in def") {
		t.Fatalf("got err %v, want substring %q", err, "cannot redefine built-in def")
	}
}

func TestUserCanShadowStdlibDef(t *testing.T) {
	src := `
def option {
    def custom() { "shadowed_option" }
}
def main {
    option.custom():
}
entry main():
`
	_, _, _, val, err := runWithConfig(t, src, "", nil)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	if val.Display() != "shadowed_option" {
		t.Fatalf("got %q, want %q", val.Display(), "shadowed_option")
	}
}

func TestSelfNamedUsingCallBinding(t *testing.T) {
	src := `
def sum_down(n)(
    using sum_down(n - 1) -> sum_down;
) {
    if n <= 0 { 0 } else { n + sum_down: }
}

def mod {
    def nested_sum(n)(
        using nested_sum(n - 1) -> nested_sum;
    ) {
        if n <= 0 { 0 } else { n + nested_sum: }
    }
}

def main(
    using sum_down(5) -> a;
    using mod.nested_sum(6) -> b;
) {
    (a:, b:)
}
entry main():
`
	_, _, _, val, err := runWithConfig(t, src, "", nil)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	if val.Display() != "(15, 21)" {
		t.Fatalf("got %s, want (15, 21)", val.Display())
	}
}

