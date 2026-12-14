package eval

import (
	"math"
	"testing"

	"github.com/JDK8u341/soli/internal/parser"
)

func mustCallMod(t *testing.T, mod map[string]*BuiltinDef, name string, args ...Value) Value {
	t.Helper()
	b, ok := mod[name]
	if !ok {
		t.Fatalf("unknown module def %q", name)
	}
	if b.ParamCount >= 0 && len(args) != b.ParamCount {
		t.Fatalf("%s: wrong arity %d (want %d)", name, len(args), b.ParamCount)
	}
	got, err := b.FastCall(nil, args)
	if err != nil {
		t.Fatalf("%s(%v) unexpected error: %v", name, args, err)
	}
	return got
}

func mustCallModErr(t *testing.T, mod map[string]*BuiltinDef, name string, args ...Value) {
	t.Helper()
	b, ok := mod[name]
	if !ok {
		return
	}
	if b.ParamCount >= 0 && len(args) != b.ParamCount {
		return
	}
	got, err := b.FastCall(nil, args)
	if err == nil {
		t.Fatalf("%s(%v) expected error, got %v", name, args, got)
	}
}

func assertEqualVal(t *testing.T, got, want Value) {
	t.Helper()
	if !got.Equal(want) {
		t.Fatalf("got %s (%s), want %s (%s)", got.Display(), got.TypeName(), want.Display(), want.TypeName())
	}
}

func TestValueEqualCanonicalAndCompare(t *testing.T) {
	// Exact Int / Float equality
	if !(IntVal{1}).Equal(FloatVal{1.0}) || !(FloatVal{1.0}).Equal(IntVal{1}) {
		t.Fatalf("expected 1 == 1.0")
	}
	if !(IntVal{0}).Equal(FloatVal{math.Copysign(0, -1)}) {
		t.Fatalf("expected 0 == -0.0")
	}
	if (IntVal{(1 << 53) + 1}).Equal(FloatVal{float64(1 << 53)}) {
		t.Fatalf("expected (2^53+1) != float64(2^53)")
	}
	if (IntVal{math.MaxInt64}).Equal(FloatVal{float64(math.MaxInt64)}) {
		t.Fatalf("expected MaxInt64 != float64(MaxInt64) (2^63)")
	}
	if !(IntVal{math.MinInt64}).Equal(FloatVal{float64(math.MinInt64)}) {
		t.Fatalf("expected MinInt64 == -2^63")
	}
	if (FloatVal{math.NaN()}).Equal(FloatVal{math.NaN()}) {
		t.Fatalf("expected NaN != NaN")
	}
	if (IntVal{0}).Equal(FloatVal{math.NaN()}) || (IntVal{0}).Equal(FloatVal{math.Inf(1)}) {
		t.Fatalf("expected 0 != NaN and 0 != +Inf")
	}
	if !(BoolVal{true}).Equal(BoolVal{true}) || (BoolVal{true}).Equal(BoolVal{false}) || (BoolVal{true}).Equal(IntVal{1}) {
		t.Fatalf("Bool equality mismatch")
	}

	// Canonical keys: -0.0 == +0.0, Int vs Float kept distinct for memoization soundness
	kPos, ok1 := FloatVal{0.0}.CanonicalKey()
	kNeg, ok2 := FloatVal{math.Copysign(0, -1)}.CanonicalKey()
	if !ok1 || !ok2 || kPos != kNeg {
		t.Fatalf("expected -0.0 and +0.0 to share CanonicalKey, got %q vs %q", kPos, kNeg)
	}
	kInt, _ := IntVal{1}.CanonicalKey()
	kFlt, _ := FloatVal{1.0}.CanonicalKey()
	if kInt == kFlt {
		t.Fatalf("expected Int(1) and Float(1.0) to have distinct CanonicalKeys for type-safe memoization")
	}
	kNaN, okNaN := FloatVal{math.NaN()}.CanonicalKey()
	if !okNaN || kNaN == "" {
		t.Fatalf("expected NaN CanonicalKey to succeed")
	}

	// Nested DefRefVal CanonicalKey & Equal distinguish different parents
	p1 := &NodeInstance{ID: 1, Name: "box", ArgList: []Value{IntVal{1}}, CanonKey: "box(I:1)"}
	p2 := &NodeInstance{ID: 2, Name: "box", ArgList: []Value{IntVal{2}}, CanonKey: "box(I:2)"}
	d1 := &DefRefVal{Name: "sub", Parent: p1}
	d2 := &DefRefVal{Name: "sub", Parent: p2}
	if d1.Equal(d2) {
		t.Fatalf("expected DefRefVals with different parents not to be equal")
	}
	dk1, _ := d1.CanonicalKey()
	dk2, _ := d2.CanonicalKey()
	if dk1 == dk2 {
		t.Fatalf("expected DefRefVals with different parents to have different CanonicalKeys")
	}

	// Compare / compareNums
	cmpCases := []struct {
		a, b Value
		want int
	}{
		{IntVal{1}, IntVal{2}, -1},
		{IntVal{2}, IntVal{2}, 0},
		{IntVal{3}, IntVal{2}, 1},
		{IntVal{-1}, FloatVal{-1.5}, 1},
		{IntVal{-2}, FloatVal{-1.5}, -1},
		{IntVal{0}, FloatVal{-0.5}, 1},
		{IntVal{0}, FloatVal{0.5}, -1},
		{IntVal{0}, FloatVal{math.Copysign(0, -1)}, 0},
		{IntVal{(1 << 53) + 1}, FloatVal{float64(1 << 53)}, 1},
		{FloatVal{float64(1 << 53)}, IntVal{(1 << 53) + 1}, -1},
		{IntVal{math.MaxInt64}, FloatVal{float64(math.MaxInt64)}, -1},
		{IntVal{math.MaxInt64}, FloatVal{math.Inf(1)}, -1},
		{IntVal{math.MinInt64}, FloatVal{math.Inf(-1)}, 1},
		{StrVal{"apple"}, StrVal{"banana"}, -1},
		{StrVal{"same"}, StrVal{"same"}, 0},
		{BoolVal{false}, BoolVal{true}, -1},
		{BoolVal{true}, BoolVal{false}, 1},
		{BoolVal{true}, BoolVal{true}, 0},
		{&TupleVal{Elems: []Value{IntVal{1}, StrVal{"a"}}}, &TupleVal{Elems: []Value{IntVal{1}, StrVal{"b"}}}, -1},
		{NewListVal([]Value{IntVal{1}, IntVal{2}}), NewListVal([]Value{IntVal{1}, IntVal{2}, IntVal{3}}), -1},
	}
	for _, tc := range cmpCases {
		got, err := compareNums(tc.a, tc.b)
		if err != nil {
			t.Fatalf("compareNums(%v, %v) error: %v", tc.a, tc.b, err)
		}
		if got != tc.want {
			t.Fatalf("compareNums(%v, %v) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}

	// Uncomparable pairs must error
	badPairs := [][2]Value{
		{FloatVal{math.NaN()}, FloatVal{1.0}},
		{IntVal{1}, FloatVal{math.NaN()}},
		{IntVal{1}, StrVal{"1"}},
		{BoolVal{true}, IntVal{1}},
		{NilVal{}, NilVal{}},
		{NilVal{}, IntVal{0}},
	}
	for _, pair := range badPairs {
		if _, err := compareNums(pair[0], pair[1]); err == nil {
			t.Fatalf("compareNums(%v, %v) expected error", pair[0], pair[1])
		}
	}

	// IsTruthy
	if IsTruthy(nil) || IsTruthy(NilVal{}) || IsTruthy(BoolVal{false}) {
		t.Fatalf("nil / false must be falsy")
	}
	if !IsTruthy(BoolVal{true}) || !IsTruthy(IntVal{0}) || !IsTruthy(StrVal{""}) {
		t.Fatalf("true / 0 / empty string must be truthy")
	}
}

func TestStrPrimitives(t *testing.T) {
	m := builtinStrPrimitives()
	uni := StrVal{"你好😀"}
	assertEqualVal(t, mustCallMod(t, m, "len", uni), IntVal{3})
	assertEqualVal(t, mustCallMod(t, m, "byte_len", uni), IntVal{10})
	assertEqualVal(t, mustCallMod(t, m, "is_empty", uni), BoolVal{false})
	assertEqualVal(t, mustCallMod(t, m, "is_empty", StrVal{""}), BoolVal{true})

	assertEqualVal(t, mustCallMod(t, m, "upper", StrVal{"Hello"}), StrVal{"HELLO"})
	assertEqualVal(t, mustCallMod(t, m, "lower", StrVal{"Hello"}), StrVal{"hello"})
	assertEqualVal(t, mustCallMod(t, m, "trim", StrVal{"  hi \t\n"}), StrVal{"hi"})
	assertEqualVal(t, mustCallMod(t, m, "trim_prefix", StrVal{"unhappy"}, StrVal{"un"}), StrVal{"happy"})
	assertEqualVal(t, mustCallMod(t, m, "trim_suffix", StrVal{"file.soli"}, StrVal{".soli"}), StrVal{"file"})

	assertEqualVal(t, mustCallMod(t, m, "contains", StrVal{"soli lang"}, StrVal{"lang"}), BoolVal{true})
	assertEqualVal(t, mustCallMod(t, m, "starts_with", StrVal{"soli lang"}, StrVal{"soli"}), BoolVal{true})
	assertEqualVal(t, mustCallMod(t, m, "ends_with", StrVal{"soli lang"}, StrVal{"lang"}), BoolVal{true})

	assertEqualVal(t, mustCallMod(t, m, "split", StrVal{"a,b,c"}, StrVal{","}),
		NewListVal([]Value{StrVal{"a"}, StrVal{"b"}, StrVal{"c"}}))
	assertEqualVal(t, mustCallMod(t, m, "replace", StrVal{"foo bar foo"}, StrVal{"foo"}, StrVal{"baz"}), StrVal{"baz bar baz"})

	s := StrVal{"你好世界😀"}
	assertEqualVal(t, mustCallMod(t, m, "slice", s, IntVal{1}, IntVal{3}), StrVal{"好世"})
	assertEqualVal(t, mustCallMod(t, m, "slice", s, IntVal{-2}, IntVal{5}), StrVal{"界😀"})
	assertEqualVal(t, mustCallMod(t, m, "slice", s, IntVal{0}, IntVal{-1}), StrVal{"你好世界"})
	assertEqualVal(t, mustCallMod(t, m, "slice", s, IntVal{-100}, IntVal{100}), s)
	assertEqualVal(t, mustCallMod(t, m, "slice", s, IntVal{4}, IntVal{2}), StrVal{""})
	assertEqualVal(t, mustCallMod(t, m, "slice", StrVal{""}, IntVal{0}, IntVal{5}), StrVal{""})

	assertEqualVal(t, mustCallMod(t, m, "chars", uni),
		NewListVal([]Value{StrVal{"你"}, StrVal{"好"}, StrVal{"😀"}}))
	assertEqualVal(t, mustCallMod(t, m, "chars", StrVal{""}), NewListVal(nil))

	assertEqualVal(t, mustCallMod(t, m, "index_of", s, StrVal{"世界"}), IntVal{2})
	assertEqualVal(t, mustCallMod(t, m, "index_of", s, StrVal{"😀"}), IntVal{4})
	assertEqualVal(t, mustCallMod(t, m, "index_of", s, StrVal{"missing"}), IntVal{-1})
	assertEqualVal(t, mustCallMod(t, m, "index_of", s, StrVal{""}), IntVal{0})

	assertEqualVal(t, mustCallMod(t, m, "repeat", StrVal{"ab"}, IntVal{3}), StrVal{"ababab"})
	assertEqualVal(t, mustCallMod(t, m, "repeat", StrVal{"ab"}, IntVal{0}), StrVal{""})
	mustCallModErr(t, m, "repeat", StrVal{"ab"}, IntVal{-1})
}

func TestListPrimitivesAndImmutability(t *testing.T) {
	m := builtinListPrimitives()
	orig := NewListVal([]Value{IntVal{10}, IntVal{20}, IntVal{30}, IntVal{40}})
	origSnapshot := orig.Display()
	empty := EmptyListVal()

	assertEqualVal(t, mustCallMod(t, m, "len", orig), IntVal{4})
	assertEqualVal(t, mustCallMod(t, m, "is_empty", orig), BoolVal{false})
	assertEqualVal(t, mustCallMod(t, m, "is_empty", empty), BoolVal{true})

	assertEqualVal(t, mustCallMod(t, m, "head", orig), IntVal{10})
	assertEqualVal(t, mustCallMod(t, m, "tail", orig), NewListVal([]Value{IntVal{20}, IntVal{30}, IntVal{40}}))
	assertEqualVal(t, mustCallMod(t, m, "last", orig), IntVal{40})
	assertEqualVal(t, mustCallMod(t, m, "init", orig), NewListVal([]Value{IntVal{10}, IntVal{20}, IntVal{30}}))
	assertEqualVal(t, mustCallMod(t, m, "pop", orig), NewListVal([]Value{IntVal{10}, IntVal{20}, IntVal{30}}))
	assertEqualVal(t, mustCallMod(t, m, "uncons", orig),
		&TupleVal{Elems: []Value{IntVal{10}, NewListVal([]Value{IntVal{20}, IntVal{30}, IntVal{40}})}})

	mustCallModErr(t, m, "head", empty)
	mustCallModErr(t, m, "tail", empty)
	mustCallModErr(t, m, "uncons", empty)
	mustCallModErr(t, m, "last", empty)
	mustCallModErr(t, m, "init", empty)
	mustCallModErr(t, m, "pop", empty)

	assertEqualVal(t, mustCallMod(t, m, "get", orig, IntVal{0}), IntVal{10})
	assertEqualVal(t, mustCallMod(t, m, "get", orig, IntVal{-1}), IntVal{40})
	assertEqualVal(t, mustCallMod(t, m, "get", orig, IntVal{-4}), IntVal{10})
	mustCallModErr(t, m, "get", orig, IntVal{4})
	mustCallModErr(t, m, "get", orig, IntVal{-5})
	mustCallModErr(t, m, "get", empty, IntVal{0})

	assertEqualVal(t, mustCallMod(t, m, "get_or", orig, IntVal{-1}, IntVal{99}), IntVal{40})
	assertEqualVal(t, mustCallMod(t, m, "get_or", orig, IntVal{10}, IntVal{99}), IntVal{99})
	assertEqualVal(t, mustCallMod(t, m, "get_or", orig, IntVal{-10}, IntVal{99}), IntVal{99})

	assertEqualVal(t, mustCallMod(t, m, "set", orig, IntVal{1}, IntVal{25}),
		NewListVal([]Value{IntVal{10}, IntVal{25}, IntVal{30}, IntVal{40}}))
	assertEqualVal(t, mustCallMod(t, m, "set", orig, IntVal{-1}, IntVal{99}),
		NewListVal([]Value{IntVal{10}, IntVal{20}, IntVal{30}, IntVal{99}}))
	mustCallModErr(t, m, "set", orig, IntVal{4}, IntVal{1})
	assertEqualVal(t, mustCallMod(t, m, "push", orig, IntVal{50}),
		NewListVal([]Value{IntVal{10}, IntVal{20}, IntVal{30}, IntVal{40}, IntVal{50}}))
	assertEqualVal(t, mustCallMod(t, m, "prepend", orig, IntVal{0}),
		NewListVal([]Value{IntVal{0}, IntVal{10}, IntVal{20}, IntVal{30}, IntVal{40}}))
	assertEqualVal(t, mustCallMod(t, m, "slice", orig, IntVal{1}, IntVal{3}),
		NewListVal([]Value{IntVal{20}, IntVal{30}}))
	assertEqualVal(t, mustCallMod(t, m, "slice", orig, IntVal{-2}, IntVal{4}),
		NewListVal([]Value{IntVal{30}, IntVal{40}}))
	assertEqualVal(t, mustCallMod(t, m, "slice", orig, IntVal{3}, IntVal{1}), empty)
	assertEqualVal(t, mustCallMod(t, m, "reverse", orig),
		NewListVal([]Value{IntVal{40}, IntVal{30}, IntVal{20}, IntVal{10}}))

	assertEqualVal(t, mustCallMod(t, m, "contains", orig, IntVal{20}), BoolVal{true})
	assertEqualVal(t, mustCallMod(t, m, "contains", orig, FloatVal{20.0}), BoolVal{true})
	assertEqualVal(t, mustCallMod(t, m, "contains", orig, IntVal{99}), BoolVal{false})
	assertEqualVal(t, mustCallMod(t, m, "index_of", orig, IntVal{30}), IntVal{2})
	assertEqualVal(t, mustCallMod(t, m, "index_of", orig, IntVal{99}), IntVal{-1})

	assertEqualVal(t, mustCallMod(t, m, "take", orig, IntVal{2}), NewListVal([]Value{IntVal{10}, IntVal{20}}))
	assertEqualVal(t, mustCallMod(t, m, "take", orig, IntVal{0}), empty)
	assertEqualVal(t, mustCallMod(t, m, "take", orig, IntVal{-2}), empty)
	assertEqualVal(t, mustCallMod(t, m, "take", orig, IntVal{100}), orig)

	assertEqualVal(t, mustCallMod(t, m, "drop", orig, IntVal{2}), NewListVal([]Value{IntVal{30}, IntVal{40}}))
	assertEqualVal(t, mustCallMod(t, m, "drop", orig, IntVal{0}), orig)
	assertEqualVal(t, mustCallMod(t, m, "drop", orig, IntVal{-2}), orig)
	assertEqualVal(t, mustCallMod(t, m, "drop", orig, IntVal{100}), empty)

	assertEqualVal(t, mustCallMod(t, m, "join", NewListVal([]Value{StrVal{"a"}, StrVal{"b"}, StrVal{"c"}}), StrVal{"-"}), StrVal{"a-b-c"})
	assertEqualVal(t, mustCallMod(t, m, "join", orig, StrVal{","}), StrVal{"10,20,30,40"})
	assertEqualVal(t, mustCallMod(t, m, "join", empty, StrVal{","}), StrVal{""})

	other := NewListVal([]Value{StrVal{"a"}, StrVal{"b"}})
	assertEqualVal(t, mustCallMod(t, m, "zip", orig, other), NewListVal([]Value{
		&TupleVal{Elems: []Value{IntVal{10}, StrVal{"a"}}},
		&TupleVal{Elems: []Value{IntVal{20}, StrVal{"b"}}},
	}))
	assertEqualVal(t, mustCallMod(t, m, "enumerate", other), NewListVal([]Value{
		&TupleVal{Elems: []Value{IntVal{0}, StrVal{"a"}}},
		&TupleVal{Elems: []Value{IntVal{1}, StrVal{"b"}}},
	}))

	dups := NewListVal([]Value{IntVal{1}, IntVal{2}, FloatVal{1.0}, IntVal{3}, IntVal{2}, StrVal{"a"}, StrVal{"a"}})
	assertEqualVal(t, mustCallMod(t, m, "distinct", dups),
		NewListVal([]Value{IntVal{1}, IntVal{2}, IntVal{3}, StrVal{"a"}}))

	if orig.Display() != origSnapshot {
		t.Fatalf("receiver list mutated: got %s, want %s", orig.Display(), origSnapshot)
	}
}

func TestTupleFloatIntPrimitives(t *testing.T) {
	tm := builtinTupleModule().Nested
	tup := &TupleVal{Elems: []Value{StrVal{"x"}, IntVal{42}, BoolVal{true}}}
	empty := &TupleVal{Elems: []Value{}}
	one := &TupleVal{Elems: []Value{IntVal{7}}}

	assertEqualVal(t, mustCallMod(t, tm, "len", tup), IntVal{3})
	assertEqualVal(t, mustCallMod(t, tm, "get", tup, IntVal{0}), StrVal{"x"})
	assertEqualVal(t, mustCallMod(t, tm, "get", tup, IntVal{-1}), BoolVal{true})
	mustCallModErr(t, tm, "get", tup, IntVal{3})
	mustCallModErr(t, tm, "get", tup, IntVal{-4})

	assertEqualVal(t, mustCallMod(t, tm, "first", tup), StrVal{"x"})
	assertEqualVal(t, mustCallMod(t, tm, "second", tup), IntVal{42})
	mustCallModErr(t, tm, "first", empty)
	mustCallModErr(t, tm, "second", one)

	assertEqualVal(t, mustCallMod(t, tm, "to_list", tup),
		NewListVal([]Value{StrVal{"x"}, IntVal{42}, BoolVal{true}}))

	fm := builtinFloatModule().Nested
	assertEqualVal(t, mustCallMod(t, fm, "is_nan", FloatVal{math.NaN()}), BoolVal{true})
	assertEqualVal(t, mustCallMod(t, fm, "is_nan", FloatVal{1.5}), BoolVal{false})
	assertEqualVal(t, mustCallMod(t, fm, "is_inf", FloatVal{math.Inf(-1)}), BoolVal{true})
	assertEqualVal(t, mustCallMod(t, fm, "is_inf", FloatVal{42.0}), BoolVal{false})

	im := builtinIntModule().Nested
	assertEqualVal(t, mustCallMod(t, im, "is_even", IntVal{4}), BoolVal{true})
	assertEqualVal(t, mustCallMod(t, im, "is_odd", IntVal{-3}), BoolVal{true})
	assertEqualVal(t, mustCallMod(t, im, "abs", IntVal{-7}), IntVal{7})
	assertEqualVal(t, mustCallMod(t, im, "pow", IntVal{2}, IntVal{10}), IntVal{1024})
	assertEqualVal(t, mustCallMod(t, im, "clamp", IntVal{20}, IntVal{0}, IntVal{10}), IntVal{10})
}

func TestEndToEndLiteralsAndPrimitiveModules(t *testing.T) {
	src := `
def Pair(a, b)
def main {
    if 0xff != 255 { "bad hex" }
    else if 0b1010_0101 != 165 { "bad bin" }
    else if 0o755 != 493 { "bad oct" }
    else if 1e3 != 1000.0 { "bad sci" }
    else if str.len("\u{4E2D}\u{6587}"): != 2 { "bad unicode len" }
    else if str.byte_len("\u{4E2D}\u{6587}"): != 6 { "bad unicode byte_len" }
    else if str.byte_len("\0"): != 1 { "bad null byte" }
    else if (-5 |> abs |> pow(2) |> clamp(0, 20)) != 20 { "bad int chain" }
    else if floor(3.7): != 3 || ceil(3.2): != 4 || round(3.5): != 4 { "bad float round" }
    else if !float.is_nan(parse_float("NaN"):.value): { "bad nan" }
    else if ([3, 1, 2, 1] |> list.distinct |> list.reverse |> list.join("-")) != "2-1-3" { "bad list chain" }
    else if Pair(1, 2)(b = 20).b != 20 { "bad data def" }
    else if tuple.second((10, 20)): != 20 { "bad tuple" }
    else if !is_nil(nil): || type_of(42): != "Int" { "bad universal" }
    else { "ok" }
}
entry main():
`
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	rt := New(prog)
	val, err := rt.RunEntry("")
	if err != nil {
		t.Fatalf("runtime error: %v", err)
	}
	assertEqualVal(t, val, StrVal{"ok"})
}
