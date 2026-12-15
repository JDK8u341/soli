package eval

import "bytes"

// A fast primitive consumes evaluated registers directly. Its selector is
// tied to the resolved builtin, never to a source-level name or module alias.
type vmPrimitive uint8

const (
	primitiveIsNil vmPrimitive = iota + 1
	primitiveIs
	primitiveSlice
	primitiveAt
	primitiveFind
	primitiveFindBytes
	primitiveAny
	primitiveNotAny
)

func (c *vmCompiler) fastPrimitive(b *BuiltinDef, n int) vmPrimitive {
	if n == 1 && b == c.rt.Builtins["is_nil"] {
		return primitiveIsNil
	}
	if n == 2 && b == c.rt.Builtins["is"] {
		return primitiveIs
	}
	if c.bytesMod == nil || (n != 2 && n != 3) {
		return 0
	}
	mod := c.bytesMod.Nested
	switch b {
	case mod["slice"]:
		if n == 3 {
			return primitiveSlice
		}
	case mod["starts_with_at"]:
		if n == 3 {
			return primitiveAt
		}
	case mod["index_of"]:
		return primitiveFind
	case mod["index_of_bytes"]:
		return primitiveFindBytes
	case mod["index_of_any"]:
		return primitiveAny
	case mod["index_of_not_any"]:
		return primitiveNotAny
	}
	return 0
}

func runPrimitive(kind vmPrimitive, args []vmVal) (vmVal, bool) {
	switch kind {
	case primitiveIsNil:
		return vmBoolVal(args[0].tag == vmNil), true
	case primitiveIs:
		d, b, ok := vmBlueprint(args[1])
		if !ok {
			return vmVal{}, false
		}
		cd, cb, target := vmBlueprint(args[0])
		return vmBoolVal(target && cd == d && cb == b), true
	}
	b, ok := args[0].obj.(*BytesVal)
	if !ok {
		return vmVal{}, false
	}
	v := args[1]
	if kind == primitiveSlice || kind == primitiveAt {
		if v.tag != vmInt {
			return vmVal{}, false
		}
		if kind == primitiveSlice {
			if args[2].tag != vmInt {
				return vmVal{}, false
			}
			return vmVal{tag: vmObj, obj: sliceBytes(b, v.i, args[2].i)}, true
		}
		sub, ok := args[2].obj.(*BytesVal)
		if !ok {
			return vmVal{}, false
		}
		if !checkBytesWordBounds(b.Len(), v.i, int64(sub.Len())) {
			return vmBoolVal(false), true
		}
		return vmBoolVal(bytes.HasPrefix(b.Bytes()[v.i:], sub.Bytes())), true
	}
	var from int64
	if len(args) == 3 {
		if args[2].tag != vmInt {
			return vmVal{}, false
		}
		from = max(0, args[2].i)
	}
	result := vmVal{tag: vmInt, i: -1}
	if kind == primitiveFind {
		if v.tag != vmInt || uint64(v.i) > 255 {
			return vmVal{}, false
		}
		if from < int64(b.Len()) {
			if j := bytes.IndexByte(b.Bytes()[from:], byte(v.i)); j >= 0 {
				result.i = from + int64(j)
			}
		}
		return result, true
	}
	sub, ok := v.obj.(*BytesVal)
	if !ok {
		return vmVal{}, false
	}
	if kind == primitiveFindBytes {
		if from <= int64(b.Len()) {
			if j := bytes.Index(b.Bytes()[from:], sub.Bytes()); j >= 0 {
				result.i = from + int64(j)
			}
		}
	} else {
		result.i = indexByteClass(b.Bytes(), sub.Bytes(), from, kind == primitiveNotAny)
	}
	return result, true
}
