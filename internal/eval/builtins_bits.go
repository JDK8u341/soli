package eval

import (
	"math/bits"
	"strconv"

	"github.com/JDK8u341/soli/internal/token"
)

// builtinBitsModule exposes general fixed-width unsigned/bitwise CPU intrinsics (`bits.*`).
func builtinBitsModule() *BuiltinDef {
	asInt := func(fn string, v Value) (int64, error) {
		iv, ok := v.(IntVal)
		if !ok {
			return 0, newRuntimeErr(ErrType, token.Pos{}, "bits.%s: expected Int, got %s", fn, v.TypeName())
		}
		return iv.V, nil
	}
	return &BuiltinDef{
		Name:       "bits",
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"rotl32": fastBuiltin("rotl32", 2, func(rt *Runtime, args []Value) (Value, error) {
				x, err := asInt("rotl32", args[0])
				if err != nil {
					return nil, err
				}
				k, err := asInt("rotl32", args[1])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(bits.RotateLeft32(uint32(x), int(k)))), nil
			}),
			"rotr32": fastBuiltin("rotr32", 2, func(rt *Runtime, args []Value) (Value, error) {
				x, err := asInt("rotr32", args[0])
				if err != nil {
					return nil, err
				}
				k, err := asInt("rotr32", args[1])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(bits.RotateLeft32(uint32(x), -int(k)))), nil
			}),
			"rotl64": fastBuiltin("rotl64", 2, func(rt *Runtime, args []Value) (Value, error) {
				x, err := asInt("rotl64", args[0])
				if err != nil {
					return nil, err
				}
				k, err := asInt("rotl64", args[1])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(bits.RotateLeft64(uint64(x), int(k)))), nil
			}),
			"rotr64": fastBuiltin("rotr64", 2, func(rt *Runtime, args []Value) (Value, error) {
				x, err := asInt("rotr64", args[0])
				if err != nil {
					return nil, err
				}
				k, err := asInt("rotr64", args[1])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(bits.RotateLeft64(uint64(x), -int(k)))), nil
			}),
			"clz32": fastBuiltin("clz32", 1, func(rt *Runtime, args []Value) (Value, error) {
				x, err := asInt("clz32", args[0])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(bits.LeadingZeros32(uint32(x)))), nil
			}),
			"clz64": fastBuiltin("clz64", 1, func(rt *Runtime, args []Value) (Value, error) {
				x, err := asInt("clz64", args[0])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(bits.LeadingZeros64(uint64(x)))), nil
			}),
			"ctz64": fastBuiltin("ctz64", 1, func(rt *Runtime, args []Value) (Value, error) {
				x, err := asInt("ctz64", args[0])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(bits.TrailingZeros64(uint64(x)))), nil
			}),
			"popcnt64": fastBuiltin("popcnt64", 1, func(rt *Runtime, args []Value) (Value, error) {
				x, err := asInt("popcnt64", args[0])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(bits.OnesCount64(uint64(x)))), nil
			}),
			"bitrev": fastBuiltin("bitrev", 2, func(rt *Runtime, args []Value) (Value, error) {
				x, err := asInt("bitrev", args[0])
				if err != nil {
					return nil, err
				}
				n, err := asInt("bitrev", args[1])
				if err != nil {
					return nil, err
				}
				if n < 0 || n > 64 {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bits.bitrev: width must be in 0..64, got %d", n)
				}
				if n == 0 {
					return boxInt(0), nil
				}
				rev := bits.Reverse64(uint64(x)) >> uint(64-n)
				return boxInt(int64(rev)), nil
			}),
			"u64_lt": fastBuiltin("u64_lt", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("u64_lt", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("u64_lt", args[1])
				if err != nil {
					return nil, err
				}
				return boxBool(uint64(a) < uint64(b)), nil
			}),
			"u64_lte": fastBuiltin("u64_lte", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("u64_lte", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("u64_lte", args[1])
				if err != nil {
					return nil, err
				}
				return boxBool(uint64(a) <= uint64(b)), nil
			}),
			"u64_div": fastBuiltin("u64_div", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("u64_div", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("u64_div", args[1])
				if err != nil {
					return nil, err
				}
				if b == 0 {
					return nil, newRuntimeErr(ErrDivZero, token.Pos{}, "bits.u64_div: division by zero")
				}
				return boxInt(int64(uint64(a) / uint64(b))), nil
			}),
			"u64_mod": fastBuiltin("u64_mod", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("u64_mod", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("u64_mod", args[1])
				if err != nil {
					return nil, err
				}
				if b == 0 {
					return nil, newRuntimeErr(ErrModZero, token.Pos{}, "bits.u64_mod: modulo by zero")
				}
				return boxInt(int64(uint64(a) % uint64(b))), nil
			}),
			"u64_to_str": fastBuiltin("u64_to_str", 1, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("u64_to_str", args[0])
				if err != nil {
					return nil, err
				}
				return StrVal{V: strconv.FormatUint(uint64(a), 10)}, nil
			}),
			"u64_to_hex": fastBuiltin("u64_to_hex", 1, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("u64_to_hex", args[0])
				if err != nil {
					return nil, err
				}
				return StrVal{V: strconv.FormatUint(uint64(a), 16)}, nil
			}),
			"parse_u64": fastBuiltin("parse_u64", -1, func(rt *Runtime, args []Value) (Value, error) {
				if len(args) != 1 && len(args) != 2 {
					return nil, newRuntimeErr(ErrArity, token.Pos{}, "bits.parse_u64(s[, base]) expects 1 or 2 arguments")
				}
				sv, ok := args[0].(StrVal)
				if !ok {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bits.parse_u64: expected Str, got %s", args[0].TypeName())
				}
				base := 10
				if len(args) == 2 {
					bv, ok := args[1].(IntVal)
					if !ok || (bv.V != 0 && (bv.V < 2 || bv.V > 36)) {
						return nil, newRuntimeErr(ErrInvalidArg, token.Pos{}, "bits.parse_u64: invalid base")
					}
					base = int(bv.V)
				}
				u, err := strconv.ParseUint(sv.V, base, 64)
				if err != nil {
					return rt.makeResultNode("err", StrVal{V: err.Error()})
				}
				return rt.makeResultNode("ok", boxInt(int64(u)))
			}),
			"mul64_hi": fastBuiltin("mul64_hi", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("mul64_hi", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("mul64_hi", args[1])
				if err != nil {
					return nil, err
				}
				hi, _ := bits.Mul64(uint64(a), uint64(b))
				return boxInt(int64(hi)), nil
			}),
			"mul64": fastBuiltin("mul64", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("mul64", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("mul64", args[1])
				if err != nil {
					return nil, err
				}
				hi, lo := bits.Mul64(uint64(a), uint64(b))
				return &TupleVal{Elems: []Value{boxInt(int64(hi)), boxInt(int64(lo))}}, nil
			}),
			"div128": fastBuiltin("div128", 3, func(rt *Runtime, args []Value) (Value, error) {
				hi, err := asInt("div128", args[0])
				if err != nil {
					return nil, err
				}
				lo, err := asInt("div128", args[1])
				if err != nil {
					return nil, err
				}
				d, err := asInt("div128", args[2])
				if err != nil {
					return nil, err
				}
				if d == 0 {
					return nil, newRuntimeErr(ErrDivZero, token.Pos{}, "bits.div128: division by zero")
				}
				if uint64(hi) >= uint64(d) {
					return nil, newRuntimeErr(ErrInvalidArg, token.Pos{}, "bits.div128: quotient overflow (hi >= d)")
				}
				q, r := bits.Div64(uint64(hi), uint64(lo), uint64(d))
				return &TupleVal{Elems: []Value{boxInt(int64(q)), boxInt(int64(r))}}, nil
			}),
			"add64_carry": fastBuiltin("add64_carry", 3, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("add64_carry", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("add64_carry", args[1])
				if err != nil {
					return nil, err
				}
				c, err := asInt("add64_carry", args[2])
				if err != nil {
					return nil, err
				}
				sum, co := bits.Add64(uint64(a), uint64(b), uint64(c))
				return &TupleVal{Elems: []Value{boxInt(int64(sum)), boxInt(int64(co))}}, nil
			}),
			"sub64_borrow": fastBuiltin("sub64_borrow", 3, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asInt("sub64_borrow", args[0])
				if err != nil {
					return nil, err
				}
				b, err := asInt("sub64_borrow", args[1])
				if err != nil {
					return nil, err
				}
				br, err := asInt("sub64_borrow", args[2])
				if err != nil {
					return nil, err
				}
				diff, bo := bits.Sub64(uint64(a), uint64(b), uint64(br))
				return &TupleVal{Elems: []Value{boxInt(int64(diff)), boxInt(int64(bo))}}, nil
			}),
		},
	}
}
