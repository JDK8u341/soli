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
	src := "def main {\n    fn : {\n" + body + "\n    }\n}\nentry main():\n"
	_, _, _, val, err := runWithConfig(t, src, "", nil)
	if err != nil {
		t.Fatalf("unexpected runtime error: %v", err)
	}
	return val
}

func evalExprErr(t *testing.T, body string, wantSubstr string) {
	t.Helper()
	src := "def main {\n    fn : {\n" + body + "\n    }\n}\nentry main():\n"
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
		{"to_str int", `to_str:(42)`, "42"},
		{"to_str pipe", `true |> to_str`, "true"},
		{"to_str inst", `to_str(3.5):`, "3.5"},
		{"to_int from int", `to_int:(7)`, "7"},
		{"to_int from float", `to_int:(3.9)`, "3"},
		{"to_int from neg float", `to_int:(-3.9)`, "-3"},
		{"to_int from bool true", `to_int:(true)`, "1"},
		{"to_int from bool false", `to_int:(false)`, "0"},
		{"to_int from str decimal", `to_int:(" -42 ")`, "-42"},
		{"to_int from str leading zero", `to_int:("08")`, "8"},
		{"to_int from str hex", `to_int:("0xff")`, "255"},
		{"to_int from str bin", `to_int:("0b1010")`, "10"},
		{"to_int from str oct", `to_int:("0o17")`, "15"},
		{"to_int pipe", `"99" |> to_int`, "99"},
		{"to_float from float", `to_float:(2.5)`, "2.5"},
		{"to_float from int", `to_float:(5)`, "5"},
		{"to_float from bool", `to_float:(true)`, "1"},
		{"to_float from str", `to_float:(" 3.25 ")`, "3.25"},
		{"to_float pipe", `4 |> to_float`, "4"},
		{"to_bool true", `to_bool:(true)`, "true"},
		{"to_bool false", `to_bool:(false)`, "false"},
		{"to_bool nil", `to_bool:(nil)`, "false"},
		{"to_bool zero truthy", `to_bool:(0)`, "true"},
		{"to_bool str truthy", `"" |> to_bool`, "true"},
		{"type_of int", `type_of:(1)`, "Int"},
		{"type_of float", `type_of:(1.5)`, "Float"},
		{"type_of str", `type_of:("hi")`, "Str"},
		{"type_of bool", `type_of:(false)`, "Bool"},
		{"type_of nil", `type_of:(nil)`, "Nil"},
		{"type_of list", `[1, 2] |> type_of`, "List"},
		{"type_of tuple", `type_of:((1, 2))`, "Tuple"},
		{"type_of record", `type_of:(#{ a = 1 })`, "Record"},
		{"is_nil true", `is_nil:(nil)`, "true"},
		{"is_nil false int", `is_nil:(0)`, "false"},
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

	evalExprErr(t, `to_int:("nope")`, "invalid integer string")
	evalExprErr(t, `to_int:(nil)`, "cannot convert Nil to Int")
	evalExprErr(t, `to_float:("nope")`, "invalid float string")
	evalExprErr(t, `to_float:([])`, "cannot convert List to Float")
}

func TestPureCollectionsAndHOFs(t *testing.T) {
	src := `
def dbl { fn :(x) { x * 2 } }
def is_even { fn :(x) { x % 2 == 0 } }
def lt3 { fn :(x) { x < 3 } }
def gt3 { fn :(x) { x > 3 } }
def dup { fn :(x) { [x, x * 10] } }
def add_op { fn :(a, b) { a + b } }
def sub_op { fn :(a, b) { a - b } }
def prepend_op { fn :(el, acc) { concat:([el], acc) } }
def neg { fn :(x) { -x } }
def str_len { fn :(s) { len:(s) } }
def mod2_label { fn :(x) { if x % 2 == 0 { "even" } else { "odd" } } }
def rec_key { fn :(r) { r.k } }

def main {
    fn : {
        #{
            concat_list = concat:([1, 2], [3], [4, 5]),
            concat_str  = concat:("a", "b", "c"),
            concat_zero = concat:(),
            len_list    = len:([1, 2, 3]),
            len_tuple   = len:((1, 2)),
            len_str     = len:("你好!"),
            len_rec     = len:(#{ a = 1, b = 2 }),
            range1      = range:(4),
            range2      = range:(2, 6),
            range3_pos  = range:(0, 10, 3),
            range3_neg  = range:(5, 0, -2),
            range_empty = range:(5, 2),
            repeat_dir  = repeat:("x", 3),
            repeat_pipe = "y" |> repeat(2),
            repeat_inst = repeat(7, 3):,
            repeat_zero = repeat:(1, 0),
            repeat_neg  = repeat:(1, -2),
            map_pipe    = [1, 2, 3] |> map(dbl),
            map_dir     = map:([1, 2, 3], dbl),
            filter_pipe = [1, 2, 3, 4] |> filter(is_even),
            filter_dir  = filter:([1, 2, 3, 4], is_even),
            fm_pipe     = [1, 2] |> flat_map(dup),
            fm_dir      = flat_map:([1, 2], dup),
            fold_pipe   = [1, 2, 3, 4] |> fold(0, add_op),
            fold_dir    = fold:([1, 2, 3, 4], 10, sub_op),
            foldr_sub   = [1, 2, 3] |> fold_right(0, sub_op),
            foldr_dir   = fold_right:([1, 2, 3], [], prepend_op),
            part_pipe   = [1, 2, 3, 4] |> partition(is_even),
            part_dir    = partition:([1, 2, 3, 4], is_even),
            zip_dir     = zip:([1, 2, 3], ["a", "b"]),
            zip_pipe    = [1, 2] |> zip(["a", "b", "c"]),
            zw_pipe     = [1, 2, 3] |> zip_with([10, 20, 30], add_op),
            zw_curried  = zip_with(add_op):([1, 2], [10, 20]),
            zw_dir      = zip_with:([5, 6], [1, 2], sub_op),
            any_true    = [1, 3, 4] |> any(is_even),
            any_false   = any:([1, 3, 5], is_even),
            any_empty   = [] |> any(is_even),
            all_true    = [2, 4, 6] |> all(is_even),
            all_false   = all:([2, 3, 4], is_even),
            all_empty   = [] |> all(is_even),
            find_hit    = [1, 2, 4, 6] |> find(gt3),
            find_miss   = find:([1, 2, 3], gt3),
            count_pipe  = [1, 2, 3, 4, 5, 6] |> count(is_even),
            count_dir   = count:([1, 2, 3, 4], gt3),
            take_pipe   = [10, 20, 30, 40] |> take(2),
            take_dir    = take:([10, 20], 5),
            take_zero   = take:([10, 20], 0),
            take_neg    = take:([10, 20], -1),
            drop_pipe   = [10, 20, 30, 40] |> drop(2),
            drop_dir    = drop:([10, 20], 5),
            drop_neg    = drop:([10, 20], -3),
            tw_pipe     = [1, 2, 3, 1, 2] |> take_while(lt3),
            tw_dir      = take_while:([1, 2, 3, 1], lt3),
            dw_pipe     = [1, 2, 3, 1, 2] |> drop_while(lt3),
            dw_dir      = drop_while:([1, 2, 3, 1], lt3),
            rev_list    = [1, 2, 3] |> reverse,
            rev_str     = reverse:("a你b好"),
            sort_pipe   = [3, 1, 4, 2] |> sort_by(neg),
            sort_dir    = sort_by:(["ccc", "a", "bb"], str_len),
            sort_stable = [#{ k = 2, id = "a" }, #{ k = 1, id = "b" }, #{ k = 2, id = "c" }] |> sort_by(rec_key),
            group_pipe  = [1, 2, 3, 4, 5] |> group_by(mod2_label),
            group_dir   = group_by:([], mod2_label),
            chunk_pipe  = [1, 2, 3, 4, 5] |> chunk(2),
            chunk_dir   = chunk:([1, 2, 3, 4], 2),
            chunk_empty = chunk:([], 3),
            sum_ints    = [1, 2, 3, 4] |> sum,
            sum_mixed   = sum:([1, 2.5, 3]),
            sum_empty   = sum:([]),
            prod_ints   = [2, 3, 4] |> product,
            prod_mixed  = product:([2, 3, 0.5]),
            prod_empty  = product:([])
        }
    }
}
entry main():
`
	_, _, _, val, err := runWithConfig(t, src, "", nil)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	rec, ok := val.(*eval.RecordVal)
	if !ok {
		t.Fatalf("expected Record, got %T", val)
	}

	wants := map[string]string{
		"concat_list": `[1, 2, 3, 4, 5]`,
		"concat_str":  `abc`,
		"concat_zero": `[]`,
		"len_list":    `3`,
		"len_tuple":   `2`,
		"len_str":     `3`,
		"len_rec":     `2`,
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
		"sort_stable": `[#{id = "b", k = 1}, #{id = "a", k = 2}, #{id = "c", k = 2}]`,
		"group_pipe":  `#{even = [2, 4], odd = [1, 3, 5]}`,
		"group_dir":   `#{}`,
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
		gotVal, exists := rec.Fields[k]
		if !exists {
			t.Errorf("missing field %q", k)
			continue
		}
		if gotVal.Display() != want {
			t.Errorf("%s: got %s, want %s", k, gotVal.Display(), want)
		}
	}

	// Verify errors on invalid inputs
	evalExprErr(t, `range:(0, 5, 0)`, "step cannot be 0")
	evalExprErr(t, `chunk:([1, 2], 0)`, "size must be positive")
	evalExprErr(t, `chunk:([1, 2], -1)`, "size must be positive")
	evalExprErr(t, `sum:([1, "a"])`, "expected Int or Float")
	evalExprErr(t, `product:([1, true])`, "expected Int or Float")
}

func TestPureMathAndFunctionalBuiltins(t *testing.T) {
	src := `
def inc { fn :(x) { x + 1 } }
def dbl { fn :(x) { x * 2 } }
def sq  { fn :(x) { x * x } }

def main {
    fn : {
        assert:(true)
        assert:(2 + 2 == 4, "math works")
        (1 == 1) |> assert("piped assert")
        #{
            abs_int     = abs:(-7),
            abs_float   = -2.5 |> abs,
            min_dir     = min:(10, 3),
            min_pipe    = 10 |> min(3),
            max_dir     = max:(10, 3),
            max_pipe    = 3 |> max(10),
            clamp_lo    = clamp:(-5, 0, 10),
            clamp_mid   = 5 |> clamp(0, 10),
            clamp_hi    = clamp(20, 0, 10):,
            pow_int     = pow:(2, 10),
            pow_zero    = pow:(5, 0),
            pow_neg     = pow:(2, -1),
            pow_pipe    = 3 |> pow(3),
            pow_float   = pow:(9, 0.5),
            sqrt_int    = sqrt:(16),
            sqrt_float  = 2.25 |> sqrt,
            sqrt_zero   = sqrt:(0),
            floor_pos   = floor:(3.9),
            floor_neg   = floor:(-1.2),
            floor_int   = floor:(5),
            ceil_pos    = ceil:(3.1),
            ceil_neg    = ceil:(-1.8),
            round_up    = round:(3.5),
            round_down  = round:(3.4),
            round_neg   = round:(-1.5),
            id_val      = id:(42),
            id_pipe     = "soli" |> id,
            const_cur   = const(99):(123),
            const_dir   = const:(7, 8),
            const_map   = [1, 2, 3] |> map(const(0)),
            comp_2      = compose(dbl, inc):(4),
            comp_pipe   = 4 |> compose(inc, dbl),
            comp_3      = compose(sq, dbl, inc):(2),
            comp_dir    = compose:(dbl, inc, 5),
            comp_map    = [1, 2, 3] |> map(compose(dbl, inc))
        }
    }
}
entry main():
`
	_, _, _, val, err := runWithConfig(t, src, "", nil)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	rec := val.(*eval.RecordVal)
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
		if got := rec.Fields[k].Display(); got != want {
			t.Errorf("%s: got %s, want %s", k, got, want)
		}
	}

	evalExprErr(t, `clamp:(5, 10, 1)`, "lower bound")
	evalExprErr(t, `sqrt:(-4)`, "negative input")
	evalExprErr(t, `assert:(false)`, "assertion failed")
	evalExprErr(t, `assert:(nil, "must not be nil")`, "assertion failed: must not be nil")
	evalExprErr(t, `panic:("boom")`, "panic: boom")
	evalExprErr(t, `panic:`, "panic")
}

func TestHostEffectIO(t *testing.T) {
	src := `
effect[IO] def main(using io;) {
    fn : {
        io:print("hello "):
        io:println("world"):
        io:eprintln("err line"):
        #{
            l1   = io:read_line():,
            l2   = io:read_line():,
            rest = io:read_all():,
            eof  = io:read_line():
        }
    }
}
entry main(io = io):
`
	stdout, stderr, _, val, err := runWithConfig(t, src, "", func(rt *eval.Runtime) {
		rt.Stdin = strings.NewReader("first\nsecond\r\nthird\nfourth")
	})
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	if stdout != "hello world\n" {
		t.Fatalf("stdout = %q, want %q", stdout, "hello world\n")
	}
	if stderr != "err line\n" {
		t.Fatalf("stderr = %q, want %q", stderr, "err line\n")
	}
	rec := val.(*eval.RecordVal)
	if got := rec.Fields["l1"].Display(); got != "first" {
		t.Fatalf("l1 = %q, want %q", got, "first")
	}
	if got := rec.Fields["l2"].Display(); got != "second" {
		t.Fatalf("l2 = %q, want %q", got, "second")
	}
	if got := rec.Fields["rest"].Display(); got != "third\nfourth" {
		t.Fatalf("rest = %q, want %q", got, "third\nfourth")
	}
	if got := rec.Fields["eof"].Display(); got != "nil" {
		t.Fatalf("eof = %q, want nil", got)
	}
}

func TestHostEffectClock(t *testing.T) {
	src := `
effect[Clock] def main(using clock;) {
    fn : {
        #{
            ms  = clock:now_ms():,
            sec = clock:now_sec():,
            iso = clock:iso():
        }
    }
}
entry main():
`
	beforeSec := time.Now().Unix() - 1
	_, _, _, val, err := runWithConfig(t, src, "", nil)
	afterSec := time.Now().Unix() + 1
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	rec := val.(*eval.RecordVal)
	sec := rec.Fields["sec"].(eval.IntVal).V
	ms := rec.Fields["ms"].(eval.IntVal).V
	iso := rec.Fields["iso"].(eval.StrVal).V

	if sec < beforeSec || sec > afterSec {
		t.Fatalf("now_sec %d outside [%d, %d]", sec, beforeSec, afterSec)
	}
	if ms < beforeSec*1000 || ms > afterSec*1000+999 {
		t.Fatalf("now_ms %d outside expected range", ms)
	}
	if _, err := time.Parse(time.RFC3339, iso); err != nil {
		t.Fatalf("clock:iso() = %q is not valid RFC3339: %v", iso, err)
	}
}

func TestHostEffectEnv(t *testing.T) {
	t.Setenv("SOLI_TEST_ENV_KEY", "soli_val")
	src := `
effect[Env] def main(using env;) {
    fn : {
        #{
            present  = env:get("SOLI_TEST_ENV_KEY"):,
            missing  = env:get("SOLI_DEFINITELY_MISSING_XYZ_999"):,
            or_hit   = env:get_or("SOLI_TEST_ENV_KEY", "fallback"):,
            or_miss  = env:get_or("SOLI_DEFINITELY_MISSING_XYZ_999", "fallback"):,
            cli_args = env:args():
        }
    }
}
entry main():
`
	_, _, _, val, err := runWithConfig(t, src, "", func(rt *eval.Runtime) {
		rt.Args = []string{"--flag", "alpha", "beta"}
	})
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	rec := val.(*eval.RecordVal)
	wants := map[string]string{
		"present":  "soli_val",
		"missing":  "nil",
		"or_hit":   "soli_val",
		"or_miss":  "fallback",
		"cli_args": `["--flag", "alpha", "beta"]`,
	}
	for k, want := range wants {
		if got := rec.Fields[k].Display(); got != want {
			t.Errorf("%s: got %q, want %q", k, got, want)
		}
	}
}

func TestHostEffectFS(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.ToSlash(filepath.Join(dir, "hello.txt"))

	src := `
effect[FS] def main(using fs;) {
    fn : {
        #{
            before  = fs:exists("` + filePath + `"):,
            wrote   = fs:write_text("` + filePath + `", "hello soli fs!"):,
            after   = fs:exists("` + filePath + `"):,
            content = fs:read_text("` + filePath + `"):
        }
    }
}
entry main():
`
	_, _, _, val, err := runWithConfig(t, src, "", nil)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	rec := val.(*eval.RecordVal)
	if rec.Fields["before"].Display() != "false" {
		t.Fatalf("expected before=false, got %s", rec.Fields["before"].Display())
	}
	if rec.Fields["wrote"].Display() != "nil" {
		t.Fatalf("expected wrote=nil, got %s", rec.Fields["wrote"].Display())
	}
	if rec.Fields["after"].Display() != "true" {
		t.Fatalf("expected after=true, got %s", rec.Fields["after"].Display())
	}
	if rec.Fields["content"].Display() != "hello soli fs!" {
		t.Fatalf("expected content='hello soli fs!', got %q", rec.Fields["content"].Display())
	}

	// Reading missing file returns runtime error
	missing := filepath.ToSlash(filepath.Join(dir, "does_not_exist.txt"))
	errSrc := `
effect[FS] def main(using fs;) {
    fn : { fs:read_text("` + missing + `"): }
}
entry main():
`
	_, _, _, _, err = runWithConfig(t, errSrc, "", nil)
	if err == nil || !strings.Contains(err.Error(), "fs:read_text") {
		t.Fatalf("expected fs:read_text error, got %v", err)
	}
}

func TestEntryMockOverridingHostEffects(t *testing.T) {
	src := `
effect[Clock] def mock_clock {
    effect[Clock] def now_ms()  { fn : { 1700000000123 } }
    effect[Clock] def now_sec() { fn : { 1700000000 } }
    effect[Clock] def iso()     { fn : { "2023-11-14T22:13:20Z" } }
}

effect[Env] def mock_env {
    effect[Env] def get(k)           { fn : { "mock_" + k } }
    effect[Env] def get_or(k, fb)    { fn : { if k == "MISSING" { fb } else { "mock_" + k } } }
    effect[Env] def args()           { fn : { ["mock_arg1", "mock_arg2"] } }
}

effect[State] def mock_fs {
    state files = #{}
    effect[State] def write_text(p, c) {
        fn : { files = files:set(p, c) }
    }
    effect[State] def read_text(p) {
        fn : { files:get(p) }
    }
    effect[State] def exists(p) {
        fn : { files:has(p) }
    }
}

effect[Clock, Env, FS] def service(
    using clock;
    using env;
    using fs;
) {
    fn : {
        fs:write_text("/virtual.txt", clock:iso(): + "|" + env:get("APP"):):
        #{
            ms     = clock:now_ms():,
            sec    = clock:now_sec():,
            fb     = env:get_or("MISSING", "def"):,
            args   = env:args():,
            exists = fs:exists("/virtual.txt"):,
            data   = fs:read_text("/virtual.txt"):
        }
    }
}

entry test service(clock = mock_clock, env = mock_env, fs = mock_fs):
`
	_, _, _, val, err := runWithConfig(t, src, "test", nil)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	rec := val.(*eval.RecordVal)
	wants := map[string]string{
		"ms":     "1700000000123",
		"sec":    "1700000000",
		"fb":     "def",
		"args":   `["mock_arg1", "mock_arg2"]`,
		"exists": "true",
		"data":   "2023-11-14T22:13:20Z|mock_APP",
	}
	for k, want := range wants {
		if got := rec.Fields[k].Display(); got != want {
			t.Errorf("%s: got %q, want %q", k, got, want)
		}
	}
}

func TestSelfIdentifierAndShadowing(t *testing.T) {
	src := `
def calc(base)(
    using self:triple(base) -> t;
) {
    def offset(n) {
        fn : { base + n }
    }
    fn triple(x) { x * 3 }
    fn compute(k) {
        self:triple(k) + self:offset(k):
    }
    fn shadow_fn(self) { self * 10 }
    fn : {
        #{
            from_using  = t:,
            from_method = self:compute(4),
            shadowed    = self:shadow_fn(7)
        }
    }
}

def param_shadow(self) {
    fn : { self + 1 }
}

def main(
    using calc(5) -> c;
    using param_shadow(41) -> p;
) {
    fn : {
        #{
            c = c:,
            p = p:
        }
    }
}
entry main():
`
	_, _, _, val, err := runWithConfig(t, src, "", nil)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	rec := val.(*eval.RecordVal)
	cRec := rec.Fields["c"].(*eval.RecordVal)
	if cRec.Fields["from_using"].Display() != "15" {
		t.Fatalf("from_using = %s, want 15", cRec.Fields["from_using"].Display())
	}
	if cRec.Fields["from_method"].Display() != "21" {
		// triple(4)=12 + offset(4)=5+4=9 => 21
		t.Fatalf("from_method = %s, want 21", cRec.Fields["from_method"].Display())
	}
	if cRec.Fields["shadowed"].Display() != "70" {
		t.Fatalf("shadowed = %s, want 70", cRec.Fields["shadowed"].Display())
	}
	if rec.Fields["p"].Display() != "42" {
		t.Fatalf("param_shadow = %s, want 42", rec.Fields["p"].Display())
	}
}

func TestUsingNewWithMemberExpr(t *testing.T) {
	src := `
def seq_mod {
    def counter_stream(n)(
        using new counter_stream(n + 1) -> next;
    ) {
        fn head() { n }
        fn tail() { next }
    }

    def take_n(k, s)(
        using new take_n(k - 1, s:tail()) -> rest;
    ) {
        fn : {
            if k <= 0 { return [] }
            concat:([s:head()], rest:)
        }
    }
}

def main(
    using new seq_mod:counter_stream(10) -> s;
    using new seq_mod:take_n(5, s) -> vals;
    using new stream:nats(1) -> ns;
    using new stream:take(5, ns) -> std_vals;
) {
    fn : {
        #{
            custom = vals:,
            std    = std_vals:
        }
    }
}
entry main():
`
	_, _, rt, val, err := runWithConfig(t, src, "", nil)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	rec := val.(*eval.RecordVal)
	if rec.Fields["custom"].Display() != "[10, 11, 12, 13, 14]" {
		t.Fatalf("custom got %s, want [10, 11, 12, 13, 14]", rec.Fields["custom"].Display())
	}
	if rec.Fields["std"].Display() != "[1, 2, 3, 4, 5]" {
		t.Fatalf("std got %s, want [1, 2, 3, 4, 5]", rec.Fields["std"].Display())
	}
	if rt.Stats.LocalNewNodes == 0 {
		t.Fatalf("expected LocalNewNodes > 0 for `using new seq_mod:...`, got 0")
	}
}

func TestExplicitEffectBoundaryForHostAndStdEffects(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "pure def using clock",
			src: `
def bad(using clock;) {
    fn : { clock:now_ms(): }
}
entry bad():
`,
			want: "explicit effect boundary violation",
		},
		{
			name: "pure def direct clock call",
			src: `
def bad {
    fn : { clock:iso(): }
}
entry bad():
`,
			want: "explicit effect boundary violation",
		},
		{
			name: "pure def using env",
			src: `
def bad(using env;) {
    fn : { env:get("HOME"): }
}
entry bad():
`,
			want: "explicit effect boundary violation",
		},
		{
			name: "pure def using fs",
			src: `
def bad(using fs;) {
    fn : { fs:exists("/tmp"): }
}
entry bad():
`,
			want: "explicit effect boundary violation",
		},
		{
			name: "pure def using stdlib effect testing",
			src: `
def bad(using testing;) {
    fn : { testing:check(true, "nope") }
}
entry bad():
`,
			want: "explicit effect boundary violation",
		},
		{
			name: "cannot redefine builtin clock",
			src: `
effect[Clock] def clock {
    fn : { 0 }
}
entry clock():
`,
			want: "cannot redefine built-in effect def",
		},
		{
			name: "cannot redefine builtin env",
			src: `
effect[Env] def env {
    fn : { 0 }
}
entry env():
`,
			want: "cannot redefine built-in effect def",
		},
		{
			name: "cannot redefine builtin fs",
			src: `
effect[FS] def fs {
    fn : { 0 }
}
entry fs():
`,
			want: "cannot redefine built-in effect def",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := parser.Parse(tc.src)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			err = checker.Check(prog)
			if err == nil {
				t.Fatalf("expected check error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got error %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestUserCanShadowStdlibDef(t *testing.T) {
	src := `
def option {
    fn custom() { "shadowed_option" }
}
def main {
    fn : { option:custom() }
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

func TestHOFPropagatesEntryWiringMocks(t *testing.T) {
	src := `
effect[State] def mock_io {
    state captured = []
    effect[State] def println(v)(using v |> to_str -> s;) {
        fn : { captured = captured:push(s:) }
    }
    fn captured() { captured }
}

effect[IO] def log_item(using io;) {
    fn :(x) {
        io:println("item={x}"):
        x * 10
    }
}

effect[IO] def log_pred(using io;) {
    fn :(x) {
        io:println("check={x}"):
        x % 2 == 0
    }
}

effect[IO] def log_fold(using io;) {
    fn :(acc, x) {
        io:println("fold={acc}+{x}"):
        acc + x
    }
}

effect[IO, State] def main(
    using io;
    using mock_io;
) {
    fn : {
        #{
            mapped   = [1, 2, 3] |> map(log_item),
            filtered = [1, 2, 3, 4] |> filter(log_pred),
            folded   = [10, 20] |> fold(0, log_fold),
            comp     = compose(log_item, id):(7),
            captured = mock_io:captured()
        }
    }
}

entry prod main(io = io):
entry test main(io = mock_io):
`
	stdout, _, _, val, err := runWithConfig(t, src, "test", nil)
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	if stdout != "" {
		t.Fatalf("expected mock_io to swallow stdout in HOFs, got %q", stdout)
	}
	rec := val.(*eval.RecordVal)
	if got := rec.Fields["mapped"].Display(); got != "[10, 20, 30]" {
		t.Fatalf("mapped = %s, want [10, 20, 30]", got)
	}
	if got := rec.Fields["filtered"].Display(); got != "[2, 4]" {
		t.Fatalf("filtered = %s, want [2, 4]", got)
	}
	if got := rec.Fields["folded"].Display(); got != "30" {
		t.Fatalf("folded = %s, want 30", got)
	}
	if got := rec.Fields["comp"].Display(); got != "70" {
		t.Fatalf("comp = %s, want 70", got)
	}
	wantCaptured := `["item=1", "item=2", "item=3", "check=1", "check=2", "check=3", "check=4", "fold=0+10", "fold=10+20", "item=7"]`
	if got := rec.Fields["captured"].Display(); got != wantCaptured {
		t.Fatalf("captured = %s, want %s", got, wantCaptured)
	}

	// Also ensure running prod then test on the same Runtime doesn't leak stale HOF wiring.
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatalf("check error: %v", err)
	}
	rt := eval.New(prog)
	var prodBuf bytes.Buffer
	rt.Stdout = &prodBuf
	if _, err := rt.RunEntry("prod"); err != nil {
		t.Fatalf("prod runtime error: %v", err)
	}
	if prodBuf.Len() == 0 {
		t.Fatalf("expected prod entry to write to stdout")
	}
	var testBuf bytes.Buffer
	rt.Stdout = &testBuf
	val2, err := rt.RunEntry("test")
	if err != nil {
		t.Fatalf("test runtime error: %v", err)
	}
	if testBuf.Len() != 0 {
		t.Fatalf("expected second RunEntry(test) to swallow stdout, got %q", testBuf.String())
	}
	if got := val2.(*eval.RecordVal).Fields["captured"].Display(); got != wantCaptured {
		t.Fatalf("second RunEntry(test) captured = %s, want %s", got, wantCaptured)
	}
}

func TestNestedPureDefAndEntryEffectBoundaryLeaksRejected(t *testing.T) {
	rejectCases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "pure nested def reading outer state",
			src: `
effect[State] def outer {
    state secret = 0
    def pure_leak { fn : { secret } }
    fn : { pure_leak: }
}
entry outer():
`,
			want: "explicit effect boundary violation",
		},
		{
			name: "pure nested def calling outer nested effect def",
			src: `
effect[State] def outer {
    state secret = 0
    effect[State] def bump { fn : { secret = secret + 1 } }
    def pure_leak { fn : { bump: } }
    fn : { pure_leak: }
}
entry outer():
`,
			want: "explicit effect boundary violation",
		},
		{
			name: "pure nested def using outer using io slot",
			src: `
effect[IO] def outer(using io;) {
    def pure_leak { fn : { io:println("leak"): } }
    fn : { pure_leak: }
}
entry outer(io = io):
`,
			want: "explicit effect boundary violation",
		},
		{
			name: "pure nested def using outer aliased effect slot",
			src: `
effect[IO] def outer(using io -> myio;) {
    def pure_leak { fn : { myio:println("leak"): } }
    fn : { pure_leak: }
}
entry outer(io = io):
`,
			want: "explicit effect boundary violation",
		},
		{
			name: "pure nested def using slot derived from outer state",
			src: `
effect[State] def outer(using secret + 1 -> derived;) {
    state secret = 41
    def pure_leak { fn : { derived: } }
    fn : { pure_leak: }
}
entry outer():
`,
			want: "explicit effect boundary violation",
		},
		{
			name: "entry wiring effect into pure target def",
			src: `
def sneaky(using myio;) {
    fn : { myio:println("x"): }
}
entry prod sneaky(myio = io):
`,
			want: "explicit effect boundary violation",
		},
		{
			name: "entry wiring effect value to non-effect key",
			src: `
def sneaky(using myio;) {
    fn : { myio:println("x"): }
}
effect[IO] def main(using sneaky;) {
    fn : { sneaky: }
}
entry prod main(myio = io):
`,
			want: "explicit effect boundary violation",
		},
		{
			name: "entry wiring effect key into pure target def",
			src: `
def fake_io { fn : { 0 } }
def pure_main { fn : { 1 } }
entry prod pure_main(io = fake_io):
`,
			want: "explicit effect boundary violation",
		},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := parser.Parse(tc.src)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			err = checker.Check(prog)
			if err == nil {
				t.Fatalf("expected static check error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got error %q, want substring %q", err.Error(), tc.want)
			}
		})
	}

	// Positive control: pure nested def inside effect def using only pure param or shadowing outer state.
	okSrc := `
effect[State] def outer(k) {
    state secret = 100
    def pure_ok(secret) {
        fn : { secret + k }
    }
    fn : {
        if k > 0 {
            secret = pure_ok(5):
        }
        secret
    }
}
effect[State] def main(using outer(7) -> o;) {
    fn : { o: }
}
entry main():
`
	_, _, _, val, err := runWithConfig(t, okSrc, "", nil)
	if err != nil {
		t.Fatalf("unexpected error in positive control: %v", err)
	}
	if val.Display() != "12" {
		t.Fatalf("got %s, want 12", val.Display())
	}
}

func TestSelfNamedUsingCallBinding(t *testing.T) {
	src := `
def sum_down(n)(
    using sum_down(n - 1) -> sum_down;
) {
    fn : {
        if n <= 0 { return 0 }
        n + sum_down:
    }
}

def mod {
    def nested_sum(n)(
        using new nested_sum(n - 1) -> nested_sum;
    ) {
        fn : {
            if n <= 0 { return 0 }
            n + nested_sum:
        }
    }
}

def main(
    using sum_down(5) -> a;
    using mod:nested_sum(6) -> b;
) {
    fn : { (a:, b:) }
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

