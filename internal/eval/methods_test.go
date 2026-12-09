package eval

import (
	"math"
	"testing"

	"github.com/JDK8u341/soli/internal/parser"
)

func mustMethod(t *testing.T, target Value, name string, args ...Value) Value {
	t.Helper()
	got, err := evalValueMethod(target, name, args)
	if err != nil {
		t.Fatalf("%s:%s(%v) unexpected error: %v", target.TypeName(), name, args, err)
	}
	return got
}

func mustMethodErr(t *testing.T, target Value, name string, args ...Value) {
	t.Helper()
	got, err := evalValueMethod(target, name, args)
	if err == nil {
		t.Fatalf("%s:%s(%v) expected error, got %v", target.TypeName(), name, args, got)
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
	p1 := &NodeInstance{ID: 1, Name: "box", CanonKey: "box(I:1)"}
	p2 := &NodeInstance{ID: 2, Name: "box", CanonKey: "box(I:2)"}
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
		{&ListVal{Elems: []Value{IntVal{1}, IntVal{2}}}, &ListVal{Elems: []Value{IntVal{1}, IntVal{2}, IntVal{3}}}, -1},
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

func TestIntMethods(t *testing.T) {
	assertEqualVal(t, mustMethod(t, IntVal{-7}, "abs"), IntVal{7})
	assertEqualVal(t, mustMethod(t, IntVal{0}, "abs"), IntVal{0})
	assertEqualVal(t, mustMethod(t, IntVal{7}, "abs"), IntVal{7})
	mustMethodErr(t, IntVal{math.MinInt64}, "abs")

	assertEqualVal(t, mustMethod(t, IntVal{5}, "neg"), IntVal{-5})
	assertEqualVal(t, mustMethod(t, IntVal{-5}, "neg"), IntVal{5})

	assertEqualVal(t, mustMethod(t, IntVal{-9}, "sign"), IntVal{-1})
	assertEqualVal(t, mustMethod(t, IntVal{0}, "sign"), IntVal{0})
	assertEqualVal(t, mustMethod(t, IntVal{9}, "sign"), IntVal{1})

	assertEqualVal(t, mustMethod(t, IntVal{4}, "is_even"), BoolVal{true})
	assertEqualVal(t, mustMethod(t, IntVal{-4}, "is_even"), BoolVal{true})
	assertEqualVal(t, mustMethod(t, IntVal{3}, "is_even"), BoolVal{false})
	assertEqualVal(t, mustMethod(t, IntVal{-3}, "is_odd"), BoolVal{true})
	assertEqualVal(t, mustMethod(t, IntVal{0}, "is_odd"), BoolVal{false})

	assertEqualVal(t, mustMethod(t, IntVal{2}, "pow", IntVal{10}), IntVal{1024})
	assertEqualVal(t, mustMethod(t, IntVal{0}, "pow", IntVal{0}), IntVal{1})
	assertEqualVal(t, mustMethod(t, IntVal{-2}, "pow", IntVal{3}), IntVal{-8})
	assertEqualVal(t, mustMethod(t, IntVal{2}, "pow", IntVal{-1}), FloatVal{0.5})
	assertEqualVal(t, mustMethod(t, IntVal{9}, "pow", FloatVal{0.5}), FloatVal{3.0})
	mustMethodErr(t, IntVal{2}, "pow", StrVal{"2"})

	assertEqualVal(t, mustMethod(t, IntVal{5}, "clamp", IntVal{0}, IntVal{10}), IntVal{5})
	assertEqualVal(t, mustMethod(t, IntVal{-3}, "clamp", IntVal{0}, IntVal{10}), IntVal{0})
	assertEqualVal(t, mustMethod(t, IntVal{20}, "clamp", IntVal{0}, IntVal{10}), IntVal{10})
	assertEqualVal(t, mustMethod(t, IntVal{-1}, "clamp", FloatVal{0.5}, FloatVal{5.5}), FloatVal{0.5})
	mustMethodErr(t, IntVal{5}, "clamp", IntVal{10}, IntVal{0})
	mustMethodErr(t, IntVal{5}, "clamp", StrVal{"a"}, IntVal{10})

	assertEqualVal(t, mustMethod(t, IntVal{3}, "min", IntVal{7}), IntVal{3})
	assertEqualVal(t, mustMethod(t, IntVal{3}, "min", FloatVal{2.5}), FloatVal{2.5})
	assertEqualVal(t, mustMethod(t, IntVal{3}, "max", IntVal{7}), IntVal{7})
	assertEqualVal(t, mustMethod(t, IntVal{3}, "max", FloatVal{3.5}), FloatVal{3.5})
	mustMethodErr(t, IntVal{3}, "min", StrVal{"a"})
	mustMethodErr(t, IntVal{3}, "max", BoolVal{true})

	f := mustMethod(t, IntVal{42}, "to_float")
	if fv, ok := f.(FloatVal); !ok || fv.V != 42.0 {
		t.Fatalf("Int:to_float() = %#v, want FloatVal{42}", f)
	}
	assertEqualVal(t, mustMethod(t, IntVal{42}, "to_str"), StrVal{"42"})
	assertEqualVal(t, mustMethod(t, IntVal{42}, "type_name"), StrVal{"Int"})
	assertEqualVal(t, mustMethod(t, IntVal{42}, "is_nil"), BoolVal{false})
}

func TestFloatMethods(t *testing.T) {
	assertEqualVal(t, mustMethod(t, FloatVal{-3.5}, "abs"), FloatVal{3.5})
	assertEqualVal(t, mustMethod(t, FloatVal{3.5}, "neg"), FloatVal{-3.5})

	assertEqualVal(t, mustMethod(t, FloatVal{-2.5}, "sign"), IntVal{-1})
	assertEqualVal(t, mustMethod(t, FloatVal{0.0}, "sign"), IntVal{0})
	assertEqualVal(t, mustMethod(t, FloatVal{2.5}, "sign"), IntVal{1})
	if nanSign, ok := mustMethod(t, FloatVal{math.NaN()}, "sign").(FloatVal); !ok || !math.IsNaN(nanSign.V) {
		t.Fatalf("expected NaN:sign() to be NaN")
	}

	assertEqualVal(t, mustMethod(t, FloatVal{3.7}, "floor"), IntVal{3})
	assertEqualVal(t, mustMethod(t, FloatVal{-3.2}, "floor"), IntVal{-4})
	assertEqualVal(t, mustMethod(t, FloatVal{3.2}, "ceil"), IntVal{4})
	assertEqualVal(t, mustMethod(t, FloatVal{-3.7}, "ceil"), IntVal{-3})
	assertEqualVal(t, mustMethod(t, FloatVal{3.5}, "round"), IntVal{4})
	assertEqualVal(t, mustMethod(t, FloatVal{3.4}, "round"), IntVal{3})
	assertEqualVal(t, mustMethod(t, FloatVal{-3.5}, "round"), IntVal{-4})
	mustMethodErr(t, FloatVal{math.NaN()}, "floor")
	mustMethodErr(t, FloatVal{math.Inf(1)}, "ceil")
	mustMethodErr(t, FloatVal{1e30}, "round")

	assertEqualVal(t, mustMethod(t, FloatVal{9.0}, "sqrt"), FloatVal{3.0})
	sqrtNeg := mustMethod(t, FloatVal{-1.0}, "sqrt")
	assertEqualVal(t, mustMethod(t, sqrtNeg, "is_nan"), BoolVal{true})
	assertEqualVal(t, mustMethod(t, FloatVal{1.5}, "is_nan"), BoolVal{false})

	assertEqualVal(t, mustMethod(t, FloatVal{2.0}, "pow", IntVal{3}), FloatVal{8.0})
	infVal := mustMethod(t, FloatVal{1e308}, "pow", IntVal{2})
	assertEqualVal(t, mustMethod(t, infVal, "is_inf"), BoolVal{true})
	assertEqualVal(t, mustMethod(t, FloatVal{math.Inf(-1)}, "is_inf"), BoolVal{true})
	assertEqualVal(t, mustMethod(t, FloatVal{42.0}, "is_inf"), BoolVal{false})

	assertEqualVal(t, mustMethod(t, FloatVal{5.5}, "clamp", IntVal{0}, IntVal{10}), FloatVal{5.5})
	assertEqualVal(t, mustMethod(t, FloatVal{-1.5}, "clamp", IntVal{0}, IntVal{10}), FloatVal{0.0})
	assertEqualVal(t, mustMethod(t, FloatVal{12.5}, "clamp", IntVal{0}, IntVal{10}), FloatVal{10.0})
	mustMethodErr(t, FloatVal{5.0}, "clamp", FloatVal{10.0}, FloatVal{0.0})

	assertEqualVal(t, mustMethod(t, FloatVal{3.5}, "min", IntVal{3}), IntVal{3})
	assertEqualVal(t, mustMethod(t, FloatVal{3.5}, "max", IntVal{3}), FloatVal{3.5})

	assertEqualVal(t, mustMethod(t, FloatVal{3.9}, "to_int"), IntVal{3})
	assertEqualVal(t, mustMethod(t, FloatVal{-3.9}, "to_int"), IntVal{-3})
	mustMethodErr(t, FloatVal{math.NaN()}, "to_int")
	mustMethodErr(t, FloatVal{math.Inf(1)}, "to_int")
	mustMethodErr(t, FloatVal{1e25}, "to_int")

	assertEqualVal(t, mustMethod(t, FloatVal{2.5}, "to_str"), StrVal{"2.5"})
	assertEqualVal(t, mustMethod(t, FloatVal{2.5}, "type_name"), StrVal{"Float"})
	assertEqualVal(t, mustMethod(t, FloatVal{2.5}, "is_nil"), BoolVal{false})
}

func TestBoolMethods(t *testing.T) {
	assertEqualVal(t, mustMethod(t, BoolVal{true}, "not"), BoolVal{false})
	assertEqualVal(t, mustMethod(t, BoolVal{false}, "not"), BoolVal{true})
	assertEqualVal(t, mustMethod(t, BoolVal{true}, "to_int"), IntVal{1})
	assertEqualVal(t, mustMethod(t, BoolVal{false}, "to_int"), IntVal{0})
	assertEqualVal(t, mustMethod(t, BoolVal{true}, "to_str"), StrVal{"true"})
	assertEqualVal(t, mustMethod(t, BoolVal{false}, "to_str"), StrVal{"false"})
	assertEqualVal(t, mustMethod(t, BoolVal{false}, "type_name"), StrVal{"Bool"})
	assertEqualVal(t, mustMethod(t, BoolVal{false}, "is_nil"), BoolVal{false})
}

func TestStrMethods(t *testing.T) {
	uni := StrVal{"你好😀"}
	assertEqualVal(t, mustMethod(t, uni, "len"), IntVal{3})
	assertEqualVal(t, mustMethod(t, uni, "byte_len"), IntVal{10})
	assertEqualVal(t, mustMethod(t, uni, "is_empty"), BoolVal{false})
	assertEqualVal(t, mustMethod(t, StrVal{""}, "is_empty"), BoolVal{true})

	assertEqualVal(t, mustMethod(t, StrVal{"Hello"}, "upper"), StrVal{"HELLO"})
	assertEqualVal(t, mustMethod(t, StrVal{"Hello"}, "lower"), StrVal{"hello"})
	assertEqualVal(t, mustMethod(t, StrVal{"  hi \t\n"}, "trim"), StrVal{"hi"})
	assertEqualVal(t, mustMethod(t, StrVal{"unhappy"}, "trim_prefix", StrVal{"un"}), StrVal{"happy"})
	assertEqualVal(t, mustMethod(t, StrVal{"file.soli"}, "trim_suffix", StrVal{".soli"}), StrVal{"file"})

	assertEqualVal(t, mustMethod(t, StrVal{"soli lang"}, "contains", StrVal{"lang"}), BoolVal{true})
	assertEqualVal(t, mustMethod(t, StrVal{"soli lang"}, "starts_with", StrVal{"soli"}), BoolVal{true})
	assertEqualVal(t, mustMethod(t, StrVal{"soli lang"}, "ends_with", StrVal{"lang"}), BoolVal{true})

	assertEqualVal(t, mustMethod(t, StrVal{"a,b,c"}, "split", StrVal{","}),
		&ListVal{Elems: []Value{StrVal{"a"}, StrVal{"b"}, StrVal{"c"}}})
	assertEqualVal(t, mustMethod(t, StrVal{"foo bar foo"}, "replace", StrVal{"foo"}, StrVal{"baz"}), StrVal{"baz bar baz"})

	// Rune-safe slice with positive, negative, and clamped bounds
	s := StrVal{"你好世界😀"}
	assertEqualVal(t, mustMethod(t, s, "slice", IntVal{1}, IntVal{3}), StrVal{"好世"})
	assertEqualVal(t, mustMethod(t, s, "slice", IntVal{-2}, IntVal{5}), StrVal{"界😀"})
	assertEqualVal(t, mustMethod(t, s, "slice", IntVal{0}, IntVal{-1}), StrVal{"你好世界"})
	assertEqualVal(t, mustMethod(t, s, "slice", IntVal{-100}, IntVal{100}), s)
	assertEqualVal(t, mustMethod(t, s, "slice", IntVal{4}, IntVal{2}), StrVal{""})
	assertEqualVal(t, mustMethod(t, StrVal{""}, "slice", IntVal{0}, IntVal{5}), StrVal{""})

	// chars
	assertEqualVal(t, mustMethod(t, uni, "chars"),
		&ListVal{Elems: []Value{StrVal{"你"}, StrVal{"好"}, StrVal{"😀"}}})
	assertEqualVal(t, mustMethod(t, StrVal{""}, "chars"), &ListVal{Elems: []Value{}})

	// index_of (rune-based!)
	assertEqualVal(t, mustMethod(t, s, "index_of", StrVal{"世界"}), IntVal{2})
	assertEqualVal(t, mustMethod(t, s, "index_of", StrVal{"😀"}), IntVal{4})
	assertEqualVal(t, mustMethod(t, s, "index_of", StrVal{"missing"}), IntVal{-1})
	assertEqualVal(t, mustMethod(t, s, "index_of", StrVal{""}), IntVal{0})

	// repeat
	assertEqualVal(t, mustMethod(t, StrVal{"ab"}, "repeat", IntVal{3}), StrVal{"ababab"})
	assertEqualVal(t, mustMethod(t, StrVal{"ab"}, "repeat", IntVal{0}), StrVal{""})
	mustMethodErr(t, StrVal{"ab"}, "repeat", IntVal{-1})

	// conversions
	assertEqualVal(t, mustMethod(t, StrVal{" 42 "}, "to_int"), IntVal{42})
	assertEqualVal(t, mustMethod(t, StrVal{"08"}, "to_int"), IntVal{8})
	assertEqualVal(t, mustMethod(t, StrVal{"0xff"}, "to_int"), IntVal{255})
	assertEqualVal(t, mustMethod(t, StrVal{"-0b101"}, "to_int"), IntVal{-5})
	assertEqualVal(t, mustMethod(t, StrVal{"0o755"}, "to_int"), IntVal{493})
	mustMethodErr(t, StrVal{"abc"}, "to_int")
	mustMethodErr(t, StrVal{""}, "to_int")

	assertEqualVal(t, mustMethod(t, StrVal{" 2.5e-2 "}, "to_float"), FloatVal{0.025})
	mustMethodErr(t, StrVal{"nope"}, "to_float")

	assertEqualVal(t, mustMethod(t, StrVal{"abc"}, "to_str"), StrVal{"abc"})
	assertEqualVal(t, mustMethod(t, StrVal{"abc"}, "type_name"), StrVal{"Str"})
	assertEqualVal(t, mustMethod(t, StrVal{"abc"}, "is_nil"), BoolVal{false})
}

func TestListMethodsAndImmutability(t *testing.T) {
	orig := &ListVal{Elems: []Value{IntVal{10}, IntVal{20}, IntVal{30}, IntVal{40}}}
	origSnapshot := orig.Display()
	empty := &ListVal{Elems: []Value{}}

	assertEqualVal(t, mustMethod(t, orig, "len"), IntVal{4})
	assertEqualVal(t, mustMethod(t, orig, "is_empty"), BoolVal{false})
	assertEqualVal(t, mustMethod(t, empty, "is_empty"), BoolVal{true})

	assertEqualVal(t, mustMethod(t, orig, "head"), IntVal{10})
	assertEqualVal(t, mustMethod(t, orig, "tail"), &ListVal{Elems: []Value{IntVal{20}, IntVal{30}, IntVal{40}}})
	assertEqualVal(t, mustMethod(t, orig, "last"), IntVal{40})
	assertEqualVal(t, mustMethod(t, orig, "init"), &ListVal{Elems: []Value{IntVal{10}, IntVal{20}, IntVal{30}}})
	assertEqualVal(t, mustMethod(t, orig, "uncons"),
		&TupleVal{Elems: []Value{IntVal{10}, &ListVal{Elems: []Value{IntVal{20}, IntVal{30}, IntVal{40}}}}})

	mustMethodErr(t, empty, "head")
	mustMethodErr(t, empty, "tail")
	mustMethodErr(t, empty, "uncons")
	mustMethodErr(t, empty, "last")
	mustMethodErr(t, empty, "init")

	// get & get_or with negative indices
	assertEqualVal(t, mustMethod(t, orig, "get", IntVal{0}), IntVal{10})
	assertEqualVal(t, mustMethod(t, orig, "get", IntVal{-1}), IntVal{40})
	assertEqualVal(t, mustMethod(t, orig, "get", IntVal{-4}), IntVal{10})
	mustMethodErr(t, orig, "get", IntVal{4})
	mustMethodErr(t, orig, "get", IntVal{-5})
	mustMethodErr(t, empty, "get", IntVal{0})

	assertEqualVal(t, mustMethod(t, orig, "get_or", IntVal{-1}, IntVal{99}), IntVal{40})
	assertEqualVal(t, mustMethod(t, orig, "get_or", IntVal{10}, IntVal{99}), IntVal{99})
	assertEqualVal(t, mustMethod(t, orig, "get_or", IntVal{-10}, IntVal{99}), IntVal{99})

	// push, prepend, slice, reverse
	assertEqualVal(t, mustMethod(t, orig, "push", IntVal{50}),
		&ListVal{Elems: []Value{IntVal{10}, IntVal{20}, IntVal{30}, IntVal{40}, IntVal{50}}})
	assertEqualVal(t, mustMethod(t, orig, "prepend", IntVal{0}),
		&ListVal{Elems: []Value{IntVal{0}, IntVal{10}, IntVal{20}, IntVal{30}, IntVal{40}}})
	assertEqualVal(t, mustMethod(t, orig, "slice", IntVal{1}, IntVal{3}),
		&ListVal{Elems: []Value{IntVal{20}, IntVal{30}}})
	assertEqualVal(t, mustMethod(t, orig, "slice", IntVal{-2}, IntVal{4}),
		&ListVal{Elems: []Value{IntVal{30}, IntVal{40}}})
	assertEqualVal(t, mustMethod(t, orig, "slice", IntVal{3}, IntVal{1}), empty)
	assertEqualVal(t, mustMethod(t, orig, "reverse"),
		&ListVal{Elems: []Value{IntVal{40}, IntVal{30}, IntVal{20}, IntVal{10}}})

	// contains, index_of (including Int/Float equality)
	assertEqualVal(t, mustMethod(t, orig, "contains", IntVal{20}), BoolVal{true})
	assertEqualVal(t, mustMethod(t, orig, "contains", FloatVal{20.0}), BoolVal{true})
	assertEqualVal(t, mustMethod(t, orig, "contains", IntVal{99}), BoolVal{false})
	assertEqualVal(t, mustMethod(t, orig, "index_of", IntVal{30}), IntVal{2})
	assertEqualVal(t, mustMethod(t, orig, "index_of", IntVal{99}), IntVal{-1})

	// take, drop
	assertEqualVal(t, mustMethod(t, orig, "take", IntVal{2}), &ListVal{Elems: []Value{IntVal{10}, IntVal{20}}})
	assertEqualVal(t, mustMethod(t, orig, "take", IntVal{0}), empty)
	assertEqualVal(t, mustMethod(t, orig, "take", IntVal{-2}), empty)
	assertEqualVal(t, mustMethod(t, orig, "take", IntVal{100}), orig)

	assertEqualVal(t, mustMethod(t, orig, "drop", IntVal{2}), &ListVal{Elems: []Value{IntVal{30}, IntVal{40}}})
	assertEqualVal(t, mustMethod(t, orig, "drop", IntVal{0}), orig)
	assertEqualVal(t, mustMethod(t, orig, "drop", IntVal{-2}), orig)
	assertEqualVal(t, mustMethod(t, orig, "drop", IntVal{100}), empty)

	// flatten (1-level)
	nested := &ListVal{Elems: []Value{
		&ListVal{Elems: []Value{IntVal{1}, IntVal{2}}},
		IntVal{3},
		&ListVal{Elems: []Value{&ListVal{Elems: []Value{IntVal{4}}}}},
	}}
	assertEqualVal(t, mustMethod(t, nested, "flatten"),
		&ListVal{Elems: []Value{IntVal{1}, IntVal{2}, IntVal{3}, &ListVal{Elems: []Value{IntVal{4}}}}})

	// join
	assertEqualVal(t, mustMethod(t, &ListVal{Elems: []Value{StrVal{"a"}, StrVal{"b"}, StrVal{"c"}}}, "join", StrVal{"-"}), StrVal{"a-b-c"})
	assertEqualVal(t, mustMethod(t, orig, "join", StrVal{","}), StrVal{"10,20,30,40"})
	assertEqualVal(t, mustMethod(t, empty, "join", StrVal{","}), StrVal{""})

	// zip & enumerate
	other := &ListVal{Elems: []Value{StrVal{"a"}, StrVal{"b"}}}
	assertEqualVal(t, mustMethod(t, orig, "zip", other), &ListVal{Elems: []Value{
		&TupleVal{Elems: []Value{IntVal{10}, StrVal{"a"}}},
		&TupleVal{Elems: []Value{IntVal{20}, StrVal{"b"}}},
	}})
	assertEqualVal(t, mustMethod(t, other, "enumerate"), &ListVal{Elems: []Value{
		&TupleVal{Elems: []Value{IntVal{0}, StrVal{"a"}}},
		&TupleVal{Elems: []Value{IntVal{1}, StrVal{"b"}}},
	}})

	// distinct (preserves order, respects Equal for 1 vs 1.0)
	dups := &ListVal{Elems: []Value{IntVal{1}, IntVal{2}, FloatVal{1.0}, IntVal{3}, IntVal{2}, StrVal{"a"}, StrVal{"a"}}}
	assertEqualVal(t, mustMethod(t, dups, "distinct"),
		&ListVal{Elems: []Value{IntVal{1}, IntVal{2}, IntVal{3}, StrVal{"a"}}})

	// Verify receiver immutability!
	if orig.Display() != origSnapshot {
		t.Fatalf("receiver list mutated: got %s, want %s", orig.Display(), origSnapshot)
	}
}

func TestTupleMethods(t *testing.T) {
	tup := &TupleVal{Elems: []Value{StrVal{"x"}, IntVal{42}, BoolVal{true}}}
	empty := &TupleVal{Elems: []Value{}}
	one := &TupleVal{Elems: []Value{IntVal{7}}}

	assertEqualVal(t, mustMethod(t, tup, "len"), IntVal{3})
	assertEqualVal(t, mustMethod(t, tup, "get", IntVal{0}), StrVal{"x"})
	assertEqualVal(t, mustMethod(t, tup, "get", IntVal{-1}), BoolVal{true})
	mustMethodErr(t, tup, "get", IntVal{3})
	mustMethodErr(t, tup, "get", IntVal{-4})

	assertEqualVal(t, mustMethod(t, tup, "first"), StrVal{"x"})
	assertEqualVal(t, mustMethod(t, tup, "second"), IntVal{42})
	mustMethodErr(t, empty, "first")
	mustMethodErr(t, one, "second")

	assertEqualVal(t, mustMethod(t, tup, "to_list"),
		&ListVal{Elems: []Value{StrVal{"x"}, IntVal{42}, BoolVal{true}}})
	assertEqualVal(t, mustMethod(t, tup, "type_name"), StrVal{"Tuple"})
	assertEqualVal(t, mustMethod(t, tup, "is_nil"), BoolVal{false})
}

func TestRecordMethodsAndImmutability(t *testing.T) {
	rec := &RecordVal{Fields: map[string]Value{
		"b": IntVal{2},
		"a": IntVal{1},
		"n": NilVal{},
	}}
	origSnapshot := rec.Display()
	empty := &RecordVal{Fields: map[string]Value{}}

	assertEqualVal(t, mustMethod(t, rec, "len"), IntVal{3})
	assertEqualVal(t, mustMethod(t, rec, "is_empty"), BoolVal{false})
	assertEqualVal(t, mustMethod(t, empty, "is_empty"), BoolVal{true})

	assertEqualVal(t, mustMethod(t, rec, "keys"),
		&ListVal{Elems: []Value{StrVal{"a"}, StrVal{"b"}, StrVal{"n"}}})
	assertEqualVal(t, mustMethod(t, rec, "values"),
		&ListVal{Elems: []Value{IntVal{1}, IntVal{2}, NilVal{}}})
	assertEqualVal(t, mustMethod(t, rec, "entries"), &ListVal{Elems: []Value{
		&TupleVal{Elems: []Value{StrVal{"a"}, IntVal{1}}},
		&TupleVal{Elems: []Value{StrVal{"b"}, IntVal{2}}},
		&TupleVal{Elems: []Value{StrVal{"n"}, NilVal{}}},
	}})

	assertEqualVal(t, mustMethod(t, rec, "has", StrVal{"a"}), BoolVal{true})
	assertEqualVal(t, mustMethod(t, rec, "has", StrVal{"n"}), BoolVal{true})
	assertEqualVal(t, mustMethod(t, rec, "has", StrVal{"z"}), BoolVal{false})

	assertEqualVal(t, mustMethod(t, rec, "get", StrVal{"a"}), IntVal{1})
	assertEqualVal(t, mustMethod(t, rec, "get", StrVal{"n"}), NilVal{})
	mustMethodErr(t, rec, "get", StrVal{"missing"})

	assertEqualVal(t, mustMethod(t, rec, "get_or", StrVal{"a"}, IntVal{99}), IntVal{1})
	assertEqualVal(t, mustMethod(t, rec, "get_or", StrVal{"n"}, IntVal{99}), NilVal{})
	assertEqualVal(t, mustMethod(t, rec, "get_or", StrVal{"missing"}, IntVal{99}), IntVal{99})

	// set, delete, merge (all immutable!)
	updated := mustMethod(t, rec, "set", StrVal{"c"}, IntVal{3})
	assertEqualVal(t, mustMethod(t, updated, "get", StrVal{"c"}), IntVal{3})
	assertEqualVal(t, mustMethod(t, rec, "has", StrVal{"c"}), BoolVal{false})

	deleted := mustMethod(t, rec, "delete", StrVal{"b"})
	assertEqualVal(t, mustMethod(t, deleted, "has", StrVal{"b"}), BoolVal{false})
	assertEqualVal(t, mustMethod(t, rec, "has", StrVal{"b"}), BoolVal{true})
	// deleting missing key is a safe no-op
	assertEqualVal(t, mustMethod(t, rec, "delete", StrVal{"nonexistent"}), rec)

	other := &RecordVal{Fields: map[string]Value{"b": IntVal{20}, "d": IntVal{4}}}
	merged := mustMethod(t, rec, "merge", other)
	assertEqualVal(t, mustMethod(t, merged, "get", StrVal{"a"}), IntVal{1})
	assertEqualVal(t, mustMethod(t, merged, "get", StrVal{"b"}), IntVal{20})
	assertEqualVal(t, mustMethod(t, merged, "get", StrVal{"d"}), IntVal{4})
	mustMethodErr(t, rec, "merge", IntVal{1})

	// Verify receiver immutability!
	if rec.Display() != origSnapshot {
		t.Fatalf("receiver record mutated: got %s, want %s", rec.Display(), origSnapshot)
	}
}

func TestNilAndUniversalFallback(t *testing.T) {
	assertEqualVal(t, mustMethod(t, NilVal{}, "is_nil"), BoolVal{true})
	assertEqualVal(t, mustMethod(t, NilVal{}, "to_str"), StrVal{"nil"})
	assertEqualVal(t, mustMethod(t, NilVal{}, "type_name"), StrVal{"Nil"})

	// Unknown method & wrong arity
	mustMethodErr(t, NilVal{}, "nope")
	mustMethodErr(t, IntVal{1}, "type_name", IntVal{0})
	mustMethodErr(t, StrVal{"a"}, "len", IntVal{0})
	mustMethodErr(t, &ListVal{}, "is_nil", IntVal{0})
}

func TestEndToEndLiteralsAndMethods(t *testing.T) {
	src := `
def main {
    fn : {
        if 0xff != 255 { return "bad hex" }
        if 0b1010_0101 != 165 { return "bad bin" }
        if 0o755 != 493 { return "bad oct" }
        if 1e3 != 1000.0 { return "bad sci" }
        if "\u{4E2D}\u{6587}":len() != 2 { return "bad unicode len" }
        if "\u{4E2D}\u{6587}":byte_len() != 6 { return "bad unicode byte_len" }
        if "\0":byte_len() != 1 { return "bad null byte" }
        if (-5):abs():pow(2):clamp(0, 20) != 20 { return "bad int chain" }
        if (3.7):floor() != 3 || (3.2):ceil() != 4 || (3.5):round() != 4 { return "bad float round" }
        if ((-1.0):sqrt()):is_nan():not() { return "bad nan" }
        if [3, 1, 2, 1]:distinct():reverse():join("-") != "2-1-3" { return "bad list chain" }
        if #{ a = 1 }:set("b", 2):merge(#{ b = 20 }):get("b") != 20 { return "bad rec chain" }
        if (10, 20):second() != 20 { return "bad tuple" }
        if nil:is_nil():not() || (42):type_name() != "Int" { return "bad universal" }
        "ok"
    }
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
