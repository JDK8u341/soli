package infer

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/JDK8u341/soli/internal/token"
)

// Result followed by argument contracts. '?' marks a trailing optional
// argument, '*' a variadic tail. A dependent result is computed below.
// Value accepts an arbitrary argument but never escapes as an unknown result.
var native = func() map[string]string {
	m := map[string]string{}
	add := func(names, sig string) {
		for _, n := range strings.Fields(names) {
			m[n] = sig
		}
	}
	add("bytes tuple float int bits iarray", "module")
	add("to_str type_of", "Str Value")
	add("to_bool is_nil", "Bool Value")
	add("is", "Bool Value Def|Node")
	add("to_float", "Float Int|Float|Bool|Str")
	add("to_int", "Int Int|Float|Bool|Str")
	add("parse_int int.parse_u64_hex", "ResultInt Str|Bytes")
	add("int.parse_radix", "ResultInt Str|Bytes Int")
	add("parse_float", "ResultFloat Str|Bytes")
	add("assert", "Nil Bool Value?")
	add("panic", "Never Value?")
	add("len", "Int List|Tuple|Bytes|Str|IArray")
	add("range", "Ints Int Int? Int?")
	add("repeat", "repeat Value Int")
	add("reverse", "same List|Str")
	add("concat", "concat List|Str|Bytes*")
	add("abs", "abs Int|Float")
	add("min max", "join Int|Float Int|Float")
	add("clamp", "join Int|Float Int|Float Int|Float")
	add("pow", "pow Int|Float Int|Float")
	add("sqrt", "Float Int|Float")
	add("floor ceil round", "Int Int|Float")
	add("id", "same Value")
	add("const", "const Value Value?")
	add("compose", "compose Def Def Def*")
	add("$const", "$const Value")
	add("$compose", "$compose Value*")
	add("map filter flat_map partition any all find count take_while drop_while sort_by group_by", "callback List Def")
	add("fold fold_right", "fold List Value Def")
	add("zip_with", "zip_with List List Def")
	add("chunk", "chunk List Int")
	add("take drop list.take list.drop", "same List Int")
	add("zip list.zip", "zip List List")
	add("sum product", "sum List")
	add("list.len", "Int List")
	add("list.is_empty", "Bool List")
	add("list.head list.last", "item List")
	add("list.tail list.init list.pop list.reverse list.distinct", "same List")
	add("list.uncons", "uncons List")
	add("list.get", "item List Int")
	add("list.get_or", "get_or List Int Value")
	add("list.set", "push List Int Value")
	add("list.push list.prepend", "push List Value")
	add("list.slice", "same List Int Int")
	add("list.concat", "concat List*")
	add("list.contains", "Bool List Value")
	add("list.index_of", "Int List Value")
	add("list.join", "Str List Str")
	add("list.enumerate", "enumerate List")
	add("list.filled", "filled Int Value")
	add("str.len str.byte_len", "Int Str")
	add("str.is_empty", "Bool Str")
	add("str.upper str.lower str.trim", "Str Str")
	add("str.trim_prefix str.trim_suffix", "Str Str Str")
	add("str.contains str.starts_with str.ends_with", "Bool Str Str")
	add("str.split", "Strings Str Str")
	add("str.replace", "Str Str Str Str")
	add("str.slice", "Str Str Int Int")
	add("str.chars", "Strings Str")
	add("str.index_of", "Int Str Str")
	add("str.repeat", "Str Str Int")
	add("tuple.len", "Int Tuple")
	add("tuple.first tuple.second", "tuple Tuple")
	add("tuple.get", "tuple Tuple Int")
	add("tuple.to_list", "tuple Tuple")
	add("float.is_nan float.is_inf float.is_finite", "Bool Int|Float")
	add("float.abs float.neg float.sqrt", "Float Int|Float")
	add("float.sign", "sign Int|Float")
	add("float.floor float.ceil float.round float.to_bits float.to_bits32", "Int Int|Float")
	add("float.from_bits float.from_bits32", "Float Int")
	add("float.pow float.min float.max", "Float Int|Float Int|Float")
	add("float.clamp", "Float Int|Float Int|Float Int|Float")
	add("float.format_jcs", "Str Int|Float")
	add("int.is_even int.is_odd", "Bool Int")
	add("int.abs int.neg int.sign int.bit_not", "Int Int")
	add("int.min int.max int.bit_and int.bit_or int.bit_xor int.shl int.shr int.ushr int.add_wrap int.mul_wrap", "Int Int Int")
	add("int.pow", "pow Int Int")
	add("int.clamp", "Int Int Int Int")
	add("int.to_hex int.to_hex_upper", "Str Int Int?")
	add("bits.clz32 bits.clz64 bits.ctz64 bits.popcnt64", "Int Int")
	add("bits.rotl32 bits.rotl64 bits.rotr32 bits.rotr64 bits.bitrev bits.u64_div bits.u64_mod bits.mul64_hi", "Int Int Int")
	add("bits.u64_lt bits.u64_lte", "Bool Int Int")
	add("bits.u64_to_str bits.u64_to_hex", "Str Int")
	add("bits.parse_u64", "ResultInt Str Int?")
	add("bits.mul64", "pair Int Int")
	add("bits.div128 bits.add64_carry bits.sub64_borrow", "pair Int Int Int")
	add("bytes.empty", "Bytes")
	add("bytes.from_str", "Bytes Str|Bytes")
	add("bytes.from_list", "Bytes Ints")
	add("bytes.repeat", "Bytes Int Int")
	add("bytes.concat", "Bytes Bytes|Str*")
	add("bytes.len bytes.utf8_count", "Int Bytes")
	add("bytes.is_empty bytes.is_valid_utf8", "Bool Bytes")
	add("bytes.get", "Int Bytes Int")
	add("bytes.slice", "Bytes Bytes Int Int")
	add("bytes.index_of", "Int Bytes Int Int?")
	add("bytes.index_of_bytes bytes.index_of_any bytes.index_of_not_any", "Int Bytes Bytes|Str Int?")
	add("bytes.index_of_non_ascii", "Int Bytes Int?")
	add("bytes.starts_with_at", "Bool Bytes Int Bytes|Str")
	add("bytes.starts_with bytes.ends_with", "Bool Bytes Bytes|Str")
	add("bytes.push_byte bytes.push_utf8", "Bytes Bytes Int")
	add("bytes.to_str", "Str Bytes")
	add("bytes.to_list", "Ints Bytes")
	add("bytes.utf8_decode_at", "pair Bytes Int")
	add("bytes.xor", "Bytes Bytes|Str Bytes|Str")
	add("bytes.cmp", "Int Bytes|Str Bytes|Str")
	add("bytes.const_time_eq", "Bool Bytes|Str Bytes|Str")
	for _, w := range strings.Fields("u16_be u16_le u32_be u32_le u64_be u64_le") {
		add("bytes.get_"+w, "Int Bytes Int")
		add("bytes."+w, "Bytes Int")
		add("bytes.push_"+w, "Bytes Bytes Int")
	}
	add("iarray.empty", "IArray")
	add("iarray.make", "IArray Int Int")
	add("iarray.len", "Int IArray")
	add("iarray.get", "Int IArray Int")
	add("iarray.set", "IArray IArray Int Int")
	add("iarray.push", "IArray IArray Int")
	add("iarray.pop", "IArray IArray")
	add("iarray.slice", "IArray IArray Int Int")
	add("iarray.concat", "IArray IArray*")
	add("iarray.from_list", "IArray Ints")
	add("iarray.to_list", "Ints IArray")
	add("iarray.from_bytes", "IArray Bytes|Str")
	add("iarray.to_bytes", "Bytes IArray Int? Int?")
	return m
}()

func (s *solver) nativeArgs(p token.Pos, name string, a []*typ) {
	sig := strings.Fields(native[name])
	if len(sig) == 0 {
		s.fail(p, "missing contract for %s", name)
	}
	params := sig[1:]
	minArgs := len(params)
	for minArgs > 0 && strings.ContainsAny(params[minArgs-1], "?*") {
		minArgs--
	}
	variadic := len(params) > 0 && strings.HasSuffix(params[len(params)-1], "*")
	if len(a) < minArgs || !variadic && len(a) > len(params) || name == "iarray.to_bytes" && len(a) == 2 {
		s.fail(p, "%s expects (%s), got %d arguments", name, strings.Join(params, ", "), len(a))
	}
	for i, t := range a {
		want := strings.TrimRight(params[min(i, len(params)-1)], "?*")
		switch want {
		case "Value":
			continue
		case "Ints":
			s.expect(p, name, s.element(p, name, t), "Int")
		default:
			s.expect(p, name, t, want)
		}
	}
}

func (s *solver) result(ok *typ) *typ {
	parent := s.intern("Node", "result", s.library["result"], nil)
	variant := func(name string, x *typ) *typ { return s.intern("Node", name, s.library[name], parent, x) }
	return s.join(variant("result.ok", ok), variant("result.err", str))
}
func (s *solver) element(p token.Pos, name string, t *typ) *typ {
	s.expect(p, name, t, "List")
	return s.each(t, func(x *typ) *typ {
		if x.kind == "Symbol" {
			return s.symbol("Item(" + x.name + ")")
		}
		return x.args[0]
	})
}

func (s *solver) nativeOutput(p token.Pos, t *typ) *typ {
	a := t.args
	name := t.name
	result, _, _ := strings.Cut(native[name], " ")
	switch result {
	case "module":
		s.fail(p, "%s has no ':' output", name)
	case "Int":
		return integer
	case "Str":
		return str
	case "Bool":
		return boolean
	case "Float":
		return float
	case "Nil":
		return nilT
	case "Never":
		return never
	case "Bytes":
		return bytesT
	case "IArray":
		return array
	case "Ints":
		return s.list(integer)
	case "Strings":
		return s.list(str)
	case "ResultInt":
		return s.result(integer)
	case "ResultFloat":
		return s.result(float)
	case "pair":
		return s.tuple(integer, integer)
	case "same":
		return a[0]
	case "abs":
		return s.each(a[0], func(t *typ) *typ {
			if t.kind == "Int" {
				return integer
			}
			return t
		})
	case "join":
		return s.join(a...)
	case "pow", "sign":
		return s.join(integer, float)
	case "repeat":
		return s.list(a[0])
	case "filled":
		return s.list(a[1])
	case "const":
		if len(a) == 2 {
			return a[0]
		}
		return s.intern("Def", "$const", nil, t)
	case "$const":
		return t.parent.args[0]
	case "compose":
		return s.intern("Def", "$compose", nil, t)
	case "$compose":
		fs := t.parent.args
		v := s.callback(p, fs[len(fs)-1], a...)
		for i := len(fs) - 2; i >= 0; i-- {
			v = s.callback(p, fs[i], v)
		}
		return v
	case "tuple":
		return s.each(a[0], func(x *typ) *typ {
			if x.kind == "Symbol" {
				return s.symbol(signature(t) + ":")
			}
			var i int
			switch name {
			case "tuple.to_list":
				return s.list(s.join(x.args...))
			case "tuple.second":
				i = 1
			case "tuple.get":
				if a[1].kind == "Symbol" {
					return s.symbol(signature(t) + ":")
				}
				if a[1].name == "" {
					return s.join(x.args...)
				}
				i, _ = strconv.Atoi(a[1].name)
			}
			if i >= len(x.args) {
				s.fail(p, "%s index %d outside %s", name, i, x)
			}
			return x.args[i]
		})
	case "concat":
		if len(a) == 0 {
			return s.list(never)
		}
		if a[0].kind == "Symbol" {
			return s.symbol(signature(t) + ":")
		}
		for _, x := range a {
			s.expect(p, name, x, a[0].variants()[0].tag())
		}
		if a[0].variants()[0].kind == "List" {
			var items []*typ
			for _, list := range a {
				items = append(items, s.element(p, name, list))
			}
			return s.list(s.join(items...))
		}
		return s.join(a...)
	default:
		if len(a) == 0 {
			s.fail(p, "missing output contract for %s", name)
		}
		el := s.element(p, name, a[0])
		switch result {
		case "item":
			return el
		case "get_or":
			return s.join(el, a[2])
		case "push":
			return s.list(s.join(el, a[len(a)-1]))
		case "uncons":
			return s.tuple(el, a[0])
		case "enumerate":
			return s.list(s.tuple(integer, el))
		case "zip":
			return s.list(s.tuple(el, s.element(p, name, a[1])))
		case "chunk":
			return s.list(a[0])
		case "sum":
			s.expect(p, name, el, "Int|Float")
			return s.join(el, integer)
		case "zip_with":
			return s.list(s.callback(p, a[2], el, s.element(p, name, a[1])))
		case "fold":
			acc := a[1]
			if s.template && t.open {
				return s.symbol(signature(t) + ":")
			}
			for i := 0; i < 64; i++ {
				x, y := acc, el
				if name == "fold_right" {
					x, y = y, x
				}
				next := s.join(acc, s.callback(p, a[2], x, y))
				if next == acc {
					return next
				}
				acc = next
			}
			s.limit(name + " accumulator did not stabilize")
		case "callback":
			v := s.callback(p, a[1], el)
			switch name {
			case "map":
				return s.list(v)
			case "flat_map":
				s.expect(p, name, v, "List")
				return s.list(s.element(p, name, v))
			case "sort_by":
				s.orderable(p, v, v)
				return a[0]
			case "group_by":
				return s.list(s.tuple(str, a[0]))
			}
			s.expect(p, fmt.Sprintf("%s predicate", name), v, "Bool")
			switch name {
			case "any", "all":
				return boolean
			case "find":
				return s.join(el, nilT)
			case "count":
				return integer
			case "partition":
				return s.tuple(a[0], a[0])
			case "filter", "take_while", "drop_while":
				return a[0]
			}
		}
	}
	s.fail(p, "missing output contract for %s", name)
	return never
}
