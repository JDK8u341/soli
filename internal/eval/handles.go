package eval

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/JDK8u341/soli/internal/token"
)

// ExitError signals a clean process termination initiated by `host:exit(code)`.
type ExitError struct {
	Code int
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("exit status %d", e.Code)
}

// BytesVal is an immutable sequence with an optional prefix tree and a
// contiguous tail. Flat values, including slices, need only a descriptor.
type BytesVal struct {
	data  []byte
	parts *byteParts
}

// The prefix and its byte count never change. Appending can share a tail
// buffer only at the frontier, so older snapshots may branch at any time.
type byteParts struct {
	left, right *BytesVal
	prefix      int
	frontier    int
}

var (
	emptyBytesVal  = &BytesVal{}
	singleByteVals [256]*BytesVal
)

// checkBytesWordBounds checks that [off, off+width) fits inside [0, bsLen) without signed overflow.
func checkBytesWordBounds(bsLen int, off int64, width int64) bool {
	return off >= 0 && width >= 0 && int64(bsLen) >= width && off <= int64(bsLen)-width
}

func init() {
	for i := 0; i < 256; i++ {
		singleByteVals[i] = &BytesVal{data: []byte{byte(i)}}
	}
}

// NewBytesVal wraps b as an immutable BytesVal. Callers must not mutate b afterwards.
func NewBytesVal(b []byte) *BytesVal {
	switch len(b) {
	case 0:
		return emptyBytesVal
	case 1:
		return singleByteVals[b[0]]
	default:
		return &BytesVal{data: b}
	}
}

// EmptyBytesVal returns the canonical empty BytesVal.
func EmptyBytesVal() *BytesVal {
	return emptyBytesVal
}

// ConcatBytes appends to a private tail or joins the two input trees. It
// copies at most one bounded chunk and doesn't flatten either operand.
func ConcatBytes(a, b *BytesVal) *BytesVal {
	if a.Len() == 0 {
		if b == nil {
			return emptyBytesVal
		}
		return b
	}
	if b.Len() == 0 {
		return a
	}
	const page = 4096
	if b.flat() {
		tail := a.data
		p := a.parts
		if p != nil && p.frontier == len(tail) && len(b.data) <= cap(tail)-len(tail) {
			tail = append(tail, b.data...)
			p.frontier = len(tail)
			return &BytesVal{data: tail, parts: p}
		}
		// If a chunk is full, keep it as a prefix. A full incoming
		// chunk can be linked as a child without being copied.
		var prefix *BytesVal
		if len(tail) == 0 || len(tail) > page-len(b.data) {
			prefix, tail = a, nil
		} else if p != nil {
			prefix = p.left
		}
		if len(tail) != 0 || len(b.data) <= 256 {
			n := len(tail) + len(b.data)
			size := 64
			for size < n {
				size *= 2
			}
			out := make([]byte, n, size)
			copy(out, tail)
			copy(out[len(tail):], b.data)
			return &BytesVal{data: out, parts: &byteParts{left: prefix, prefix: prefix.Len(), frontier: n}}
		}
	}
	return &BytesVal{parts: &byteParts{left: a, right: b, prefix: a.Len() + b.Len()}}
}

func (b *BytesVal) flat() bool { return b.parts == nil || b.parts.left == nil }

// Len returns the byte count in O(1).
func (b *BytesVal) Len() int {
	if b == nil {
		return 0
	}
	if b.parts == nil {
		return len(b.data)
	}
	return b.parts.prefix + len(b.data)
}

// chunks walks the tree iteratively in output order. A branch ends in
// either its right child or its own nonempty contiguous tail.
func (b *BytesVal) chunks(visit func([]byte) bool) {
	// Capture continuations by value. A writer can call Bytes on an
	// ancestor, which would otherwise invalidate a pending prefix.
	type continuation struct {
		right *BytesVal
		tail  []byte
	}
	var buf [8]continuation
	pending := buf[:0]
	for {
		for !b.flat() {
			pending = append(pending, continuation{b.parts.right, b.data})
			b = b.parts.left
		}
		if !visit(b.data) {
			return
		}
		for {
			i := len(pending) - 1
			if i < 0 {
				return
			}
			next := pending[i]
			pending = pending[:i]
			if next.right != nil {
				b = next.right
				break
			}
			if !visit(next.tail) {
				return
			}
		}
	}
}

// Bytes returns a read-only view, caching a flattened result on demand.
// Limit capacity so appending to a returned slice cannot alter a sibling.
func (b *BytesVal) Bytes() []byte {
	if b == nil {
		return nil
	}
	if !b.flat() {
		out := make([]byte, 0, b.Len())
		b.chunks(func(p []byte) bool {
			out = append(out, p...)
			return true
		})
		b.data, b.parts = out, nil
	}
	return b.data[:len(b.data):len(b.data)]
}

// WriteTo streams the rope directly to w without allocating a flat buffer.
func (b *BytesVal) WriteTo(w io.Writer) (int64, error) {
	if b.Len() == 0 {
		return 0, nil
	}
	var total int64
	var err error
	b.chunks(func(p []byte) bool {
		var n int
		n, err = w.Write(p[:len(p):len(p)])
		total += int64(n)
		if err == nil && n != len(p) {
			err = io.ErrShortWrite
		}
		return err == nil
	})
	return total, err
}

// Detach a subrange if the unused storage exceeds a kilobyte and
// copying the slice would release more than half of the allocation.
func shouldDetachBytes(capacity, count int) bool {
	return capacity-count > 1024 && count < capacity-count
}

// sliceBytes shares whole values and detaches tiny slices in a single
// allocation. Keeping a parsed key must not retain a large input buffer.
func sliceBytes(b *BytesVal, start, end int64) *BytesVal {
	n := b.Len()
	s, e := clampByteBounds(start, end, int64(n))
	count := int(e - s)
	if count == 0 {
		return emptyBytesVal
	}
	if count == n && (b.parts != nil || !shouldDetachBytes(cap(b.data), n)) {
		return b
	}
	// Reading a suffix added by concat can skip the entire prefix. When
	// the range crosses a chunk boundary, cache the full tree as usual.
	var data []byte
	if !b.flat() && s >= int64(b.parts.left.Len()) {
		offset := int64(b.parts.left.Len())
		if right := b.parts.right; right != nil {
			b = right
			data = b.Bytes()[s-offset : e-offset]
		} else {
			data = b.data[s-offset : e-offset]
		}
	} else {
		data = b.Bytes()[s:e]
	}
	switch {
	case count == 1:
		return singleByteVals[data[0]]
	case count <= 16:
		cell := new(struct {
			BytesVal
			buf [16]byte
		})
		cell.data = cell.buf[:count:count]
		copy(cell.data, data)
		return &cell.BytesVal
	case shouldDetachBytes(cap(b.data), count):
		data = bytes.Clone(data)
	}
	return &BytesVal{data: data}
}

func (*BytesVal) TypeName() string { return "Bytes" }
func (b *BytesVal) Display() string {
	return string(b.Bytes())
}
func (b *BytesVal) CanonicalKey() (string, bool) {
	bs := b.Bytes()
	return fmt.Sprintf("Y:%d:%s", len(bs), string(bs)), true
}
func (b *BytesVal) Equal(o Value) bool {
	ov, ok := o.(*BytesVal)
	if !ok {
		return false
	}
	if b.Len() != ov.Len() {
		return false
	}
	return bytes.Equal(b.Bytes(), ov.Bytes())
}

// builtinBytesModule exposes all immutable Bytes operations as pure built-in defs (`bytes.*`).
func builtinBytesModule() *BuiltinDef {
	asBytesArg := func(fnName string, v Value) (*BytesVal, error) {
		bv, ok := v.(*BytesVal)
		if !ok {
			return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.%s: expected Bytes, got %s", fnName, v.TypeName())
		}
		return bv, nil
	}

	return &BuiltinDef{
		Name:       "bytes",
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"empty": fastBuiltin("empty", 0, func(rt *Runtime, args []Value) (Value, error) {
				return emptyBytesVal, nil
			}),
			"from_str": fastBuiltin("from_str", 1, func(rt *Runtime, args []Value) (Value, error) {
				switch x := args[0].(type) {
				case StrVal:
					return NewBytesVal([]byte(x.V)), nil
				case *BytesVal:
					return x, nil
				default:
					return nil, fmt.Errorf("bytes.from_str: expected Str, got %s", args[0].TypeName())
				}
			}),
			"from_list": fastBuiltin("from_list", 1, func(rt *Runtime, args []Value) (Value, error) {
				lv, ok := args[0].(*ListVal)
				if !ok {
					return nil, fmt.Errorf("bytes.from_list: expected List, got %s", args[0].TypeName())
				}
				out := make([]byte, lv.Len())
				var convErr error
				lv.ForEach(func(i int, el Value) bool {
					iv, ok := el.(IntVal)
					if !ok || iv.V < 0 || iv.V > 255 {
						convErr = fmt.Errorf("bytes.from_list: element %d must be Int in 0..255", i)
						return false
					}
					out[i] = byte(iv.V)
					return true
				})
				if convErr != nil {
					return nil, convErr
				}
				return NewBytesVal(out), nil
			}),
			"repeat": fastBuiltin("repeat", 2, func(rt *Runtime, args []Value) (Value, error) {
				bv, ok1 := args[0].(IntVal)
				nv, ok2 := args[1].(IntVal)
				if !ok1 || bv.V < 0 || bv.V > 255 {
					return nil, fmt.Errorf("bytes.repeat: byte must be Int in 0..255")
				}
				if !ok2 || nv.V < 0 {
					return nil, fmt.Errorf("bytes.repeat: count must be non-negative Int")
				}
				if nv.V == 0 {
					return emptyBytesVal, nil
				}
				return NewBytesVal(bytes.Repeat([]byte{byte(bv.V)}, int(nv.V))), nil
			}),
			"concat": fastBuiltin("concat", -1, func(rt *Runtime, args []Value) (Value, error) {
				if len(args) == 2 {
					a, err := asBytesVal(args[0], "bytes.concat")
					if err != nil {
						return nil, err
					}
					b, err := asBytesVal(args[1], "bytes.concat")
					if err != nil {
						return nil, err
					}
					return ConcatBytes(a, b), nil
				}
				res := emptyBytesVal
				for _, a := range args {
					bv, err := asBytesVal(a, "bytes.concat")
					if err != nil {
						return nil, err
					}
					res = ConcatBytes(res, bv)
				}
				return res, nil
			}),
			"len": fastBuiltin("len", 1, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("len", args[0])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(b.Len())), nil
			}),
			"is_empty": fastBuiltin("is_empty", 1, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("is_empty", args[0])
				if err != nil {
					return nil, err
				}
				return boxBool(b.Len() == 0), nil
			}),
			"get": fastBuiltin("get", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("get", args[0])
				if err != nil {
					return nil, err
				}
				idx, ok := args[1].(IntVal)
				if !ok {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.get(b, i): index must be Int, got %s", args[1].TypeName())
				}
				bs := b.Bytes()
				i := idx.V
				if i < 0 {
					i += int64(len(bs))
				}
				if i < 0 || i >= int64(len(bs)) {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get(%d) out of range [0, %d)", idx.V, len(bs))
				}
				return boxInt(int64(bs[i])), nil
			}),
			"slice": fastBuiltin("slice", 3, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("slice", args[0])
				if err != nil {
					return nil, err
				}
				sVal, ok1 := args[1].(IntVal)
				eVal, ok2 := args[2].(IntVal)
				if !ok1 || !ok2 {
					return nil, fmt.Errorf("bytes.slice(b, start, end): expects Int bounds")
				}
				return sliceBytes(b, sVal.V, eVal.V), nil
			}),
			"index_of": fastBuiltin("index_of", -1, func(rt *Runtime, args []Value) (Value, error) {
				if len(args) != 2 && len(args) != 3 {
					return nil, fmt.Errorf("bytes.index_of(b, byte[, from]) expects 2 or 3 arguments, got %d", len(args))
				}
				b, err := asBytesArg("index_of", args[0])
				if err != nil {
					return nil, err
				}
				bv, ok := args[1].(IntVal)
				if !ok || bv.V < 0 || bv.V > 255 {
					return nil, fmt.Errorf("bytes.index_of: byte must be Int in 0..255")
				}
				from := int64(0)
				if len(args) == 3 {
					fv, ok := args[2].(IntVal)
					if !ok {
						return nil, fmt.Errorf("bytes.index_of: from index must be Int")
					}
					from = fv.V
				}
				if from < 0 {
					from = 0
				}
				bs := b.Bytes()
				if from >= int64(len(bs)) {
					return boxInt(-1), nil
				}
				idx := bytes.IndexByte(bs[from:], byte(bv.V))
				if idx < 0 {
					return boxInt(-1), nil
				}
				return boxInt(from + int64(idx)), nil
			}),
			"index_of_bytes": fastBuiltin("index_of_bytes", -1, func(rt *Runtime, args []Value) (Value, error) {
				if len(args) != 2 && len(args) != 3 {
					return nil, fmt.Errorf("bytes.index_of_bytes(b, sub[, from]) expects 2 or 3 arguments, got %d", len(args))
				}
				b, err := asBytesArg("index_of_bytes", args[0])
				if err != nil {
					return nil, err
				}
				sub, err := asRawBytes(args[1], "bytes.index_of_bytes")
				if err != nil {
					return nil, err
				}
				from := int64(0)
				if len(args) == 3 {
					fv, ok := args[2].(IntVal)
					if !ok {
						return nil, fmt.Errorf("bytes.index_of_bytes: from index must be Int")
					}
					from = fv.V
				}
				if from < 0 {
					from = 0
				}
				bs := b.Bytes()
				if from > int64(len(bs)) {
					return boxInt(-1), nil
				}
				idx := bytes.Index(bs[from:], sub)
				if idx < 0 {
					return boxInt(-1), nil
				}
				return boxInt(from + int64(idx)), nil
			}),
			"index_of_any": fastBuiltin("index_of_any", -1, func(rt *Runtime, args []Value) (Value, error) {
				if len(args) != 2 && len(args) != 3 {
					return nil, fmt.Errorf("bytes.index_of_any(b, chars[, from]) expects 2 or 3 arguments, got %d", len(args))
				}
				b, err := asBytesArg("index_of_any", args[0])
				if err != nil {
					return nil, err
				}
				chars, err := asRawBytes(args[1], "bytes.index_of_any")
				if err != nil {
					return nil, err
				}
				from := int64(0)
				if len(args) == 3 {
					fv, ok := args[2].(IntVal)
					if !ok {
						return nil, fmt.Errorf("bytes.index_of_any: from index must be Int")
					}
					from = fv.V
				}
				return boxInt(indexByteClass(b.Bytes(), chars, from, false)), nil
			}),
			"index_of_not_any": fastBuiltin("index_of_not_any", -1, func(rt *Runtime, args []Value) (Value, error) {
				if len(args) != 2 && len(args) != 3 {
					return nil, fmt.Errorf("bytes.index_of_not_any(b, chars[, from]) expects 2 or 3 arguments, got %d", len(args))
				}
				b, err := asBytesArg("index_of_not_any", args[0])
				if err != nil {
					return nil, err
				}
				chars, err := asRawBytes(args[1], "bytes.index_of_not_any")
				if err != nil {
					return nil, err
				}
				from := int64(0)
				if len(args) == 3 {
					fv, ok := args[2].(IntVal)
					if !ok {
						return nil, fmt.Errorf("bytes.index_of_not_any: from index must be Int")
					}
					from = fv.V
				}
				return boxInt(indexByteClass(b.Bytes(), chars, from, true)), nil
			}),
			"starts_with_at": fastBuiltin("starts_with_at", 3, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("starts_with_at", args[0])
				if err != nil {
					return nil, err
				}
				posVal, ok := args[1].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.starts_with_at(b, pos, sub): pos must be Int")
				}
				sub, err := asRawBytes(args[2], "bytes.starts_with_at")
				if err != nil {
					return nil, err
				}
				bs := b.Bytes()
				pos := posVal.V
				if !checkBytesWordBounds(len(bs), pos, int64(len(sub))) {
					return boxBool(false), nil
				}
				return boxBool(bytes.Equal(bs[pos:pos+int64(len(sub))], sub)), nil
			}),
			"push_byte": fastBuiltin("push_byte", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("push_byte", args[0])
				if err != nil {
					return nil, err
				}
				bv, ok := args[1].(IntVal)
				if !ok {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.push_byte: byte must be Int, got %s", args[1].TypeName())
				}
				if bv.V < 0 || bv.V > 255 {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.push_byte: byte must be in 0..255, got %d", bv.V)
				}
				return ConcatBytes(b, singleByteVals[byte(bv.V)]), nil
			}),
			"starts_with": fastBuiltin("starts_with", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("starts_with", args[0])
				if err != nil {
					return nil, err
				}
				pre, err := asRawBytes(args[1], "bytes.starts_with")
				if err != nil {
					return nil, err
				}
				return boxBool(bytes.HasPrefix(b.Bytes(), pre)), nil
			}),
			"ends_with": fastBuiltin("ends_with", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("ends_with", args[0])
				if err != nil {
					return nil, err
				}
				suf, err := asRawBytes(args[1], "bytes.ends_with")
				if err != nil {
					return nil, err
				}
				return boxBool(bytes.HasSuffix(b.Bytes(), suf)), nil
			}),
			"to_str": fastBuiltin("to_str", 1, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("to_str", args[0])
				if err != nil {
					return nil, err
				}
				bs := b.Bytes()
				if len(bs) == 0 {
					return StrVal{V: ""}, nil
				}
				if len(bs) <= 16 && rt != nil {
					h := uint32(2166136261)
					for _, c := range bs {
						h ^= uint32(c)
						h *= 16777619
					}
					idx := h & 1023
					if cached := rt.strIntern[idx]; len(cached) == len(bs) && cached == string(bs) {
						return StrVal{V: cached}, nil
					}
					s := string(bs)
					rt.strIntern[idx] = s
					return StrVal{V: s}, nil
				}
				return StrVal{V: string(bs)}, nil
			}),
			"to_list": fastBuiltin("to_list", 1, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("to_list", args[0])
				if err != nil {
					return nil, err
				}
				bs := b.Bytes()
				builder := newListBuilder(len(bs))
				for _, by := range bs {
					builder.append(boxInt(int64(by)))
				}
				return builder.finish(), nil
			}),
			"is_valid_utf8": fastBuiltin("is_valid_utf8", 1, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("is_valid_utf8", args[0])
				if err != nil {
					return nil, err
				}
				return boxBool(utf8.Valid(b.Bytes())), nil
			}),
			"utf8_count": fastBuiltin("utf8_count", 1, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("utf8_count", args[0])
				if err != nil {
					return nil, err
				}
				return boxInt(int64(utf8.RuneCount(b.Bytes()))), nil
			}),
			"utf8_decode_at": fastBuiltin("utf8_decode_at", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("utf8_decode_at", args[0])
				if err != nil {
					return nil, err
				}
				posVal, ok := args[1].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.utf8_decode_at(b, pos): pos must be Int, got %s", args[1].TypeName())
				}
				bs := b.Bytes()
				if posVal.V < 0 || posVal.V >= int64(len(bs)) {
					return nil, fmt.Errorf("bytes.utf8_decode_at(%d) out of range [0, %d)", posVal.V, len(bs))
				}
				pos := int(posVal.V)
				if bs[pos] < 0x80 {
					return &TupleVal{Elems: []Value{boxInt(int64(bs[pos])), boxInt(int64(pos + 1))}}, nil
				}
				r, sz := utf8.DecodeRune(bs[pos:])
				if r == utf8.RuneError && sz == 1 {
					return &TupleVal{Elems: []Value{boxInt(-1), boxInt(int64(pos + 1))}}, nil
				}
				return &TupleVal{Elems: []Value{boxInt(int64(r)), boxInt(int64(pos + sz))}}, nil
			}),
			"push_utf8": fastBuiltin("push_utf8", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("push_utf8", args[0])
				if err != nil {
					return nil, err
				}
				cpVal, ok := args[1].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.push_utf8(b, cp): codepoint must be Int, got %s", args[1].TypeName())
				}
				cp := cpVal.V
				if cp < 0 || cp > 0x10FFFF || (cp >= 0xD800 && cp <= 0xDFFF) {
					return nil, fmt.Errorf("bytes.push_utf8: invalid Unicode scalar value U+%X", cp)
				}
				if cp < 0x80 {
					return ConcatBytes(b, singleByteVals[byte(cp)]), nil
				}
				var tmp [4]byte
				n := utf8.EncodeRune(tmp[:], rune(cp))
				buf := make([]byte, n)
				copy(buf, tmp[:n])
				return ConcatBytes(b, NewBytesVal(buf)), nil
			}),
			"index_of_non_ascii": fastBuiltin("index_of_non_ascii", -1, func(rt *Runtime, args []Value) (Value, error) {
				if len(args) != 1 && len(args) != 2 {
					return nil, fmt.Errorf("bytes.index_of_non_ascii(b[, from]) expects 1 or 2 arguments, got %d", len(args))
				}
				b, err := asBytesArg("index_of_non_ascii", args[0])
				if err != nil {
					return nil, err
				}
				from := int64(0)
				if len(args) == 2 {
					fv, ok := args[1].(IntVal)
					if !ok {
						return nil, fmt.Errorf("bytes.index_of_non_ascii: from must be Int")
					}
					from = fv.V
				}
				if from < 0 {
					from = 0
				}
				bs := b.Bytes()
				for i := int(from); i < len(bs); i++ {
					if bs[i] >= 0x80 {
						return boxInt(int64(i)), nil
					}
				}
				return boxInt(-1), nil
			}),
			"get_u16_be": fastBuiltin("get_u16_be", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("get_u16_be", args[0])
				if err != nil {
					return nil, err
				}
				off, ok := args[1].(IntVal)
				if !ok {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.get_u16_be: offset must be Int, got %s", args[1].TypeName())
				}
				bs := b.Bytes()
				if !checkBytesWordBounds(len(bs), off.V, 2) {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get_u16_be(%d) out of range [0, %d]", off.V, len(bs)-2)
				}
				return boxInt(int64(binary.BigEndian.Uint16(bs[off.V:]))), nil
			}),
			"get_u16_le": fastBuiltin("get_u16_le", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("get_u16_le", args[0])
				if err != nil {
					return nil, err
				}
				off, ok := args[1].(IntVal)
				if !ok {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.get_u16_le: offset must be Int, got %s", args[1].TypeName())
				}
				bs := b.Bytes()
				if !checkBytesWordBounds(len(bs), off.V, 2) {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get_u16_le(%d) out of range [0, %d]", off.V, len(bs)-2)
				}
				return boxInt(int64(binary.LittleEndian.Uint16(bs[off.V:]))), nil
			}),
			"get_u32_be": fastBuiltin("get_u32_be", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("get_u32_be", args[0])
				if err != nil {
					return nil, err
				}
				off, ok := args[1].(IntVal)
				if !ok {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.get_u32_be: offset must be Int, got %s", args[1].TypeName())
				}
				bs := b.Bytes()
				if !checkBytesWordBounds(len(bs), off.V, 4) {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get_u32_be(%d) out of range [0, %d]", off.V, len(bs)-4)
				}
				return boxInt(int64(binary.BigEndian.Uint32(bs[off.V:]))), nil
			}),
			"get_u32_le": fastBuiltin("get_u32_le", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("get_u32_le", args[0])
				if err != nil {
					return nil, err
				}
				off, ok := args[1].(IntVal)
				if !ok {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.get_u32_le: offset must be Int, got %s", args[1].TypeName())
				}
				bs := b.Bytes()
				if !checkBytesWordBounds(len(bs), off.V, 4) {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get_u32_le(%d) out of range [0, %d]", off.V, len(bs)-4)
				}
				return boxInt(int64(binary.LittleEndian.Uint32(bs[off.V:]))), nil
			}),
			"get_u64_be": fastBuiltin("get_u64_be", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("get_u64_be", args[0])
				if err != nil {
					return nil, err
				}
				off, ok := args[1].(IntVal)
				if !ok {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.get_u64_be: offset must be Int, got %s", args[1].TypeName())
				}
				bs := b.Bytes()
				if !checkBytesWordBounds(len(bs), off.V, 8) {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get_u64_be(%d) out of range [0, %d]", off.V, len(bs)-8)
				}
				return boxInt(int64(binary.BigEndian.Uint64(bs[off.V:]))), nil
			}),
			"get_u64_le": fastBuiltin("get_u64_le", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("get_u64_le", args[0])
				if err != nil {
					return nil, err
				}
				off, ok := args[1].(IntVal)
				if !ok {
					return nil, newRuntimeErr(ErrType, token.Pos{}, "bytes.get_u64_le: offset must be Int, got %s", args[1].TypeName())
				}
				bs := b.Bytes()
				if !checkBytesWordBounds(len(bs), off.V, 8) {
					return nil, newRuntimeErr(ErrOutOfRange, token.Pos{}, "bytes.get_u64_le(%d) out of range [0, %d]", off.V, len(bs)-8)
				}
				return boxInt(int64(binary.LittleEndian.Uint64(bs[off.V:]))), nil
			}),
			"u16_be": fastBuiltin("u16_be", 1, func(rt *Runtime, args []Value) (Value, error) {
				iv, ok := args[0].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.u16_be: expected Int")
				}
				out := make([]byte, 2)
				binary.BigEndian.PutUint16(out, uint16(iv.V))
				return NewBytesVal(out), nil
			}),
			"u16_le": fastBuiltin("u16_le", 1, func(rt *Runtime, args []Value) (Value, error) {
				iv, ok := args[0].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.u16_le: expected Int")
				}
				out := make([]byte, 2)
				binary.LittleEndian.PutUint16(out, uint16(iv.V))
				return NewBytesVal(out), nil
			}),
			"u32_be": fastBuiltin("u32_be", 1, func(rt *Runtime, args []Value) (Value, error) {
				iv, ok := args[0].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.u32_be: expected Int")
				}
				out := make([]byte, 4)
				binary.BigEndian.PutUint32(out, uint32(iv.V))
				return NewBytesVal(out), nil
			}),
			"u32_le": fastBuiltin("u32_le", 1, func(rt *Runtime, args []Value) (Value, error) {
				iv, ok := args[0].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.u32_le: expected Int")
				}
				out := make([]byte, 4)
				binary.LittleEndian.PutUint32(out, uint32(iv.V))
				return NewBytesVal(out), nil
			}),
			"u64_be": fastBuiltin("u64_be", 1, func(rt *Runtime, args []Value) (Value, error) {
				iv, ok := args[0].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.u64_be: expected Int")
				}
				out := make([]byte, 8)
				binary.BigEndian.PutUint64(out, uint64(iv.V))
				return NewBytesVal(out), nil
			}),
			"u64_le": fastBuiltin("u64_le", 1, func(rt *Runtime, args []Value) (Value, error) {
				iv, ok := args[0].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.u64_le: expected Int")
				}
				out := make([]byte, 8)
				binary.LittleEndian.PutUint64(out, uint64(iv.V))
				return NewBytesVal(out), nil
			}),
			"push_u16_be": fastBuiltin("push_u16_be", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("push_u16_be", args[0])
				if err != nil {
					return nil, err
				}
				iv, ok := args[1].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.push_u16_be: value must be Int")
				}
				var tmp [2]byte
				binary.BigEndian.PutUint16(tmp[:], uint16(iv.V))
				return ConcatBytes(b, &BytesVal{data: tmp[:]}), nil
			}),
			"push_u16_le": fastBuiltin("push_u16_le", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("push_u16_le", args[0])
				if err != nil {
					return nil, err
				}
				iv, ok := args[1].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.push_u16_le: value must be Int")
				}
				var tmp [2]byte
				binary.LittleEndian.PutUint16(tmp[:], uint16(iv.V))
				return ConcatBytes(b, &BytesVal{data: tmp[:]}), nil
			}),
			"push_u32_be": fastBuiltin("push_u32_be", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("push_u32_be", args[0])
				if err != nil {
					return nil, err
				}
				iv, ok := args[1].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.push_u32_be: value must be Int")
				}
				var tmp [4]byte
				binary.BigEndian.PutUint32(tmp[:], uint32(iv.V))
				return ConcatBytes(b, &BytesVal{data: tmp[:]}), nil
			}),
			"push_u32_le": fastBuiltin("push_u32_le", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("push_u32_le", args[0])
				if err != nil {
					return nil, err
				}
				iv, ok := args[1].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.push_u32_le: value must be Int")
				}
				var tmp [4]byte
				binary.LittleEndian.PutUint32(tmp[:], uint32(iv.V))
				return ConcatBytes(b, &BytesVal{data: tmp[:]}), nil
			}),
			"push_u64_be": fastBuiltin("push_u64_be", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("push_u64_be", args[0])
				if err != nil {
					return nil, err
				}
				iv, ok := args[1].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.push_u64_be: value must be Int")
				}
				var tmp [8]byte
				binary.BigEndian.PutUint64(tmp[:], uint64(iv.V))
				return ConcatBytes(b, &BytesVal{data: tmp[:]}), nil
			}),
			"push_u64_le": fastBuiltin("push_u64_le", 2, func(rt *Runtime, args []Value) (Value, error) {
				b, err := asBytesArg("push_u64_le", args[0])
				if err != nil {
					return nil, err
				}
				iv, ok := args[1].(IntVal)
				if !ok {
					return nil, fmt.Errorf("bytes.push_u64_le: value must be Int")
				}
				var tmp [8]byte
				binary.LittleEndian.PutUint64(tmp[:], uint64(iv.V))
				return ConcatBytes(b, &BytesVal{data: tmp[:]}), nil
			}),
			"xor": fastBuiltin("xor", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asRawBytes(args[0], "bytes.xor")
				if err != nil {
					return nil, err
				}
				b, err := asRawBytes(args[1], "bytes.xor")
				if err != nil {
					return nil, err
				}
				if len(a) != len(b) {
					return nil, fmt.Errorf("bytes.xor: length mismatch (%d vs %d)", len(a), len(b))
				}
				if len(a) == 0 {
					return emptyBytesVal, nil
				}
				out := make([]byte, len(a))
				for i := range a {
					out[i] = a[i] ^ b[i]
				}
				return NewBytesVal(out), nil
			}),
			"cmp": fastBuiltin("cmp", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asRawBytes(args[0], "bytes.cmp")
				if err != nil {
					return nil, err
				}
				b, err := asRawBytes(args[1], "bytes.cmp")
				if err != nil {
					return nil, err
				}
				return boxInt(int64(bytes.Compare(a, b))), nil
			}),
			"const_time_eq": fastBuiltin("const_time_eq", 2, func(rt *Runtime, args []Value) (Value, error) {
				a, err := asRawBytes(args[0], "bytes.const_time_eq")
				if err != nil {
					return nil, err
				}
				b, err := asRawBytes(args[1], "bytes.const_time_eq")
				if err != nil {
					return nil, err
				}
				if len(a) != len(b) {
					return boxBool(false), nil
				}
				var diff byte
				for i := range a {
					diff |= a[i] ^ b[i]
				}
				return boxBool(diff == 0), nil
			}),
		},
	}
}

// Byte classes are sets of raw octets, including invalid UTF-8. Build the
// membership table once per search; a single delimiter uses IndexByte.
func indexByteClass(bs, chars []byte, from int64, invert bool) int64 {
	from = max(0, from)
	if from >= int64(len(bs)) {
		return -1
	}
	if len(chars) == 0 {
		if invert {
			return from
		}
		return -1
	}
	if len(chars) == 1 && !invert {
		idx := bytes.IndexByte(bs[from:], chars[0])
		if idx < 0 {
			return -1
		}
		return from + int64(idx)
	}
	var set [256]bool
	for _, c := range chars {
		set[c] = true
	}
	for i := int(from); i < len(bs); i++ {
		if set[bs[i]] != invert {
			return int64(i)
		}
	}
	return -1
}

func asRawBytes(v Value, ctx string) ([]byte, error) {
	switch x := v.(type) {
	case *BytesVal:
		return x.Bytes(), nil
	case StrVal:
		return []byte(x.V), nil
	default:
		return nil, fmt.Errorf("%s: expected Bytes or Str, got %s", ctx, v.TypeName())
	}
}

func asBytesVal(v Value, ctx string) (*BytesVal, error) {
	switch x := v.(type) {
	case *BytesVal:
		return x, nil
	case StrVal:
		return NewBytesVal([]byte(x.V)), nil
	default:
		return nil, fmt.Errorf("%s: expected Bytes or Str, got %s", ctx, v.TypeName())
	}
}

func clampByteBounds(s, e, n int64) (int64, int64) {
	if s < 0 {
		s += n
	}
	if e < 0 {
		e += n
	}
	if s < 0 {
		s = 0
	}
	if s > n {
		s = n
	}
	if e < 0 {
		e = 0
	}
	if e > n {
		e = n
	}
	if e < s {
		e = s
	}
	return s, e
}
