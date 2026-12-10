package eval

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// ExitError signals a clean process termination initiated by `sys:exit(code):`.
type ExitError struct {
	Code int
}

func (e *ExitError) Error() string {
	return fmt.Sprintf("exit status %d", e.Code)
}

// BytesVal represents an immutable raw byte slice (binary-transparent, distinct from UTF-8 Str).
type BytesVal struct {
	Data []byte
}

func (*BytesVal) TypeName() string { return "Bytes" }
func (b *BytesVal) Display() string {
	return string(b.Data)
}
func (b *BytesVal) CanonicalKey() (string, bool) {
	return fmt.Sprintf("Y:%d:%s", len(b.Data), string(b.Data)), true
}
func (b *BytesVal) Equal(o Value) bool {
	ov, ok := o.(*BytesVal)
	return ok && bytes.Equal(b.Data, ov.Data)
}

func evalBytesMethod(b *BytesVal, name string, args []Value) (Value, bool, error) {
	switch name {
	case "len":
		if err := requireArgs("Bytes", name, args, 0); err != nil {
			return nil, true, err
		}
		return IntVal{V: int64(len(b.Data))}, true, nil

	case "is_empty":
		if err := requireArgs("Bytes", name, args, 0); err != nil {
			return nil, true, err
		}
		return BoolVal{V: len(b.Data) == 0}, true, nil

	case "get":
		if err := requireArgs("Bytes", name, args, 1); err != nil {
			return nil, true, err
		}
		idx, ok := args[0].(IntVal)
		if !ok {
			return nil, true, fmt.Errorf("Bytes:get(i) index must be Int, got %s", args[0].TypeName())
		}
		i := idx.V
		if i < 0 {
			i += int64(len(b.Data))
		}
		if i < 0 || i >= int64(len(b.Data)) {
			return nil, true, fmt.Errorf("Bytes:get(%d) out of range [0, %d)", idx.V, len(b.Data))
		}
		return IntVal{V: int64(b.Data[i])}, true, nil

	case "slice":
		if err := requireArgs("Bytes", name, args, 2); err != nil {
			return nil, true, err
		}
		sVal, ok1 := args[0].(IntVal)
		eVal, ok2 := args[1].(IntVal)
		if !ok1 || !ok2 {
			return nil, true, fmt.Errorf("Bytes:slice(start, end) expects Int arguments")
		}
		n := int64(len(b.Data))
		s, e := clampByteBounds(sVal.V, eVal.V, n)
		// Safe zero-copy slice because BytesVal is strictly immutable.
		return &BytesVal{Data: b.Data[s:e]}, true, nil

	case "index_of":
		if len(args) != 1 && len(args) != 2 {
			return nil, true, fmt.Errorf("Bytes:index_of(byte[, from]) expects 1 or 2 arguments, got %d", len(args))
		}
		bv, ok := args[0].(IntVal)
		if !ok || bv.V < 0 || bv.V > 255 {
			return nil, true, fmt.Errorf("Bytes:index_of: byte must be Int in 0..255")
		}
		from := int64(0)
		if len(args) == 2 {
			fv, ok := args[1].(IntVal)
			if !ok {
				return nil, true, fmt.Errorf("Bytes:index_of: from index must be Int")
			}
			from = fv.V
		}
		if from < 0 {
			from = 0
		}
		if from >= int64(len(b.Data)) {
			return IntVal{V: -1}, true, nil
		}
		idx := bytes.IndexByte(b.Data[from:], byte(bv.V))
		if idx < 0 {
			return IntVal{V: -1}, true, nil
		}
		return IntVal{V: from + int64(idx)}, true, nil

	case "index_of_bytes":
		if len(args) != 1 && len(args) != 2 {
			return nil, true, fmt.Errorf("Bytes:index_of_bytes(sub[, from]) expects 1 or 2 arguments, got %d", len(args))
		}
		sub, err := asRawBytes(args[0], "Bytes:index_of_bytes")
		if err != nil {
			return nil, true, err
		}
		from := int64(0)
		if len(args) == 2 {
			fv, ok := args[1].(IntVal)
			if !ok {
				return nil, true, fmt.Errorf("Bytes:index_of_bytes: from index must be Int")
			}
			from = fv.V
		}
		if from < 0 {
			from = 0
		}
		if from > int64(len(b.Data)) {
			return IntVal{V: -1}, true, nil
		}
		idx := bytes.Index(b.Data[from:], sub)
		if idx < 0 {
			return IntVal{V: -1}, true, nil
		}
		return IntVal{V: from + int64(idx)}, true, nil

	case "index_of_any":
		if len(args) != 1 && len(args) != 2 {
			return nil, true, fmt.Errorf("Bytes:index_of_any(chars[, from]) expects 1 or 2 arguments, got %d", len(args))
		}
		chars, err := asRawBytes(args[0], "Bytes:index_of_any")
		if err != nil {
			return nil, true, err
		}
		from := int64(0)
		if len(args) == 2 {
			fv, ok := args[1].(IntVal)
			if !ok {
				return nil, true, fmt.Errorf("Bytes:index_of_any: from index must be Int")
			}
			from = fv.V
		}
		if from < 0 {
			from = 0
		}
		if from >= int64(len(b.Data)) {
			return IntVal{V: -1}, true, nil
		}
		if len(chars) == 1 {
			idx := bytes.IndexByte(b.Data[from:], chars[0])
			if idx < 0 {
				return IntVal{V: -1}, true, nil
			}
			return IntVal{V: from + int64(idx)}, true, nil
		}
		// Fast ASCII lookup loop (handles arbitrary raw bytes cleanly, unlike bytes.IndexAny which decodes UTF-8).
		var lut [256]bool
		for _, c := range chars {
			lut[c] = true
		}
		for i := int(from); i < len(b.Data); i++ {
			if lut[b.Data[i]] {
				return IntVal{V: int64(i)}, true, nil
			}
		}
		return IntVal{V: -1}, true, nil

	case "concat":
		if err := requireArgs("Bytes", name, args, 1); err != nil {
			return nil, true, err
		}
		other, err := asRawBytes(args[0], "Bytes:concat")
		if err != nil {
			return nil, true, err
		}
		out := make([]byte, len(b.Data)+len(other))
		copy(out, b.Data)
		copy(out[len(b.Data):], other)
		return &BytesVal{Data: out}, true, nil

	case "starts_with":
		if err := requireArgs("Bytes", name, args, 1); err != nil {
			return nil, true, err
		}
		p, err := asRawBytes(args[0], "Bytes:starts_with")
		if err != nil {
			return nil, true, err
		}
		return BoolVal{V: bytes.HasPrefix(b.Data, p)}, true, nil

	case "ends_with":
		if err := requireArgs("Bytes", name, args, 1); err != nil {
			return nil, true, err
		}
		s, err := asRawBytes(args[0], "Bytes:ends_with")
		if err != nil {
			return nil, true, err
		}
		return BoolVal{V: bytes.HasSuffix(b.Data, s)}, true, nil

	case "to_str":
		if err := requireArgs("Bytes", name, args, 0); err != nil {
			return nil, true, err
		}
		return StrVal{V: string(b.Data)}, true, nil

	case "to_list":
		if err := requireArgs("Bytes", name, args, 0); err != nil {
			return nil, true, err
		}
		elems := make([]Value, len(b.Data))
		for i, by := range b.Data {
			elems[i] = IntVal{V: int64(by)}
		}
		return &ListVal{Elems: elems}, true, nil
	}
	return nil, false, nil
}

func asRawBytes(v Value, ctx string) ([]byte, error) {
	switch x := v.(type) {
	case *BytesVal:
		return x.Data, nil
	case StrVal:
		return []byte(x.V), nil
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

// --- Pure Bytes constructors ---

func builtinBytesEmpty() *BuiltinDef {
	return &BuiltinDef{
		Name:       "bytes_empty",
		IsEffect:   false,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("bytes_empty: expects 0 arguments, got %d", len(args))
			}
			return &BytesVal{}, nil
		},
	}
}

func builtinBytesFromStr() *BuiltinDef {
	return &BuiltinDef{
		Name:       "bytes_from_str",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("bytes_from_str", self, args)
			if err != nil {
				return nil, err
			}
			switch x := v.(type) {
			case StrVal:
				return &BytesVal{Data: []byte(x.V)}, nil
			case *BytesVal:
				return x, nil
			default:
				return nil, fmt.Errorf("bytes_from_str: expected Str, got %s", v.TypeName())
			}
		},
	}
}

func builtinBytesFromList() *BuiltinDef {
	return &BuiltinDef{
		Name:       "bytes_from_list",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			v, err := unaryArg("bytes_from_list", self, args)
			if err != nil {
				return nil, err
			}
			lv, ok := v.(*ListVal)
			if !ok {
				return nil, fmt.Errorf("bytes_from_list: expected List, got %s", v.TypeName())
			}
			out := make([]byte, len(lv.Elems))
			for i, el := range lv.Elems {
				iv, ok := el.(IntVal)
				if !ok || iv.V < 0 || iv.V > 255 {
					return nil, fmt.Errorf("bytes_from_list: element %d must be Int in 0..255", i)
				}
				out[i] = byte(iv.V)
			}
			return &BytesVal{Data: out}, nil
		},
	}
}

func builtinBytesRepeat() *BuiltinDef {
	return &BuiltinDef{
		Name:       "bytes_repeat",
		IsEffect:   false,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			a, b, err := binaryArgs("bytes_repeat", self, args)
			if err != nil {
				return nil, err
			}
			bv, ok1 := a.(IntVal)
			nv, ok2 := b.(IntVal)
			if !ok1 || bv.V < 0 || bv.V > 255 {
				return nil, fmt.Errorf("bytes_repeat: byte must be Int in 0..255")
			}
			if !ok2 || nv.V < 0 {
				return nil, fmt.Errorf("bytes_repeat: count must be non-negative Int")
			}
			out := bytes.Repeat([]byte{byte(bv.V)}, int(nv.V))
			return &BytesVal{Data: out}, nil
		},
	}
}

func builtinBytesConcat() *BuiltinDef {
	return &BuiltinDef{
		Name:       "bytes_concat",
		IsEffect:   false,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			total := 0
			parts := make([][]byte, len(args))
			for i, a := range args {
				bs, err := asRawBytes(a, "bytes_concat")
				if err != nil {
					return nil, err
				}
				parts[i] = bs
				total += len(bs)
			}
			out := make([]byte, 0, total)
			for _, p := range parts {
				out = append(out, p...)
			}
			return &BytesVal{Data: out}, nil
		},
	}
}

// --- Effect-gated mutable byte buffer (`ByteBufVal`) ---

// ByteBufVal is a mutable byte buffer created only via `effect def buf`.
type ByteBufVal struct {
	ID   uint64
	Data []byte
}

func (*ByteBufVal) TypeName() string             { return "ByteBuf" }
func (b *ByteBufVal) Display() string            { return fmt.Sprintf("<ByteBuf len=%d>", len(b.Data)) }
func (b *ByteBufVal) CanonicalKey() (string, bool) { return fmt.Sprintf("BB:%d", b.ID), false }
func (b *ByteBufVal) Equal(o Value) bool {
	ov, ok := o.(*ByteBufVal)
	return ok && b.ID == ov.ID
}

func evalByteBufMethod(b *ByteBufVal, name string, args []Value) (Value, bool, error) {
	switch name {
	case "len":
		if err := requireArgs("ByteBuf", name, args, 0); err != nil {
			return nil, true, err
		}
		return IntVal{V: int64(len(b.Data))}, true, nil

	case "is_empty":
		if err := requireArgs("ByteBuf", name, args, 0); err != nil {
			return nil, true, err
		}
		return BoolVal{V: len(b.Data) == 0}, true, nil

	case "clear":
		if err := requireArgs("ByteBuf", name, args, 0); err != nil {
			return nil, true, err
		}
		b.Data = b.Data[:0]
		return NilVal{}, true, nil

	case "get":
		if err := requireArgs("ByteBuf", name, args, 1); err != nil {
			return nil, true, err
		}
		idx, ok := args[0].(IntVal)
		if !ok || idx.V < 0 || int(idx.V) >= len(b.Data) {
			return nil, true, fmt.Errorf("ByteBuf:get index out of range")
		}
		return IntVal{V: int64(b.Data[idx.V])}, true, nil

	case "set":
		if err := requireArgs("ByteBuf", name, args, 2); err != nil {
			return nil, true, err
		}
		idx, ok1 := args[0].(IntVal)
		bv, ok2 := args[1].(IntVal)
		if !ok1 || idx.V < 0 || int(idx.V) >= len(b.Data) {
			return nil, true, fmt.Errorf("ByteBuf:set index out of range")
		}
		if !ok2 || bv.V < 0 || bv.V > 255 {
			return nil, true, fmt.Errorf("ByteBuf:set byte must be Int in 0..255")
		}
		b.Data[idx.V] = byte(bv.V)
		return NilVal{}, true, nil

	case "fill":
		if err := requireArgs("ByteBuf", name, args, 2); err != nil {
			return nil, true, err
		}
		bv, ok1 := args[0].(IntVal)
		nv, ok2 := args[1].(IntVal)
		if !ok1 || bv.V < 0 || bv.V > 255 {
			return nil, true, fmt.Errorf("ByteBuf:fill byte must be Int in 0..255")
		}
		if !ok2 || nv.V < 0 {
			return nil, true, fmt.Errorf("ByteBuf:fill length must be non-negative Int")
		}
		n := int(nv.V)
		if cap(b.Data) < n {
			b.Data = make([]byte, n)
		} else {
			b.Data = b.Data[:n]
		}
		fillByte := byte(bv.V)
		for i := range b.Data {
			b.Data[i] = fillByte
		}
		return NilVal{}, true, nil

	case "push_byte":
		if err := requireArgs("ByteBuf", name, args, 1); err != nil {
			return nil, true, err
		}
		bv, ok := args[0].(IntVal)
		if !ok || bv.V < 0 || bv.V > 255 {
			return nil, true, fmt.Errorf("ByteBuf:push_byte expects Int in 0..255")
		}
		b.Data = append(b.Data, byte(bv.V))
		return NilVal{}, true, nil

	case "push_bytes":
		if err := requireArgs("ByteBuf", name, args, 1); err != nil {
			return nil, true, err
		}
		bs, err := asRawBytes(args[0], "ByteBuf:push_bytes")
		if err != nil {
			return nil, true, err
		}
		b.Data = append(b.Data, bs...)
		return NilVal{}, true, nil

	case "push_str":
		if err := requireArgs("ByteBuf", name, args, 1); err != nil {
			return nil, true, err
		}
		b.Data = append(b.Data, args[0].Display()...)
		return NilVal{}, true, nil

	case "copy_from":
		// copy_from(dstOff, srcBytes, srcOff, count)
		if err := requireArgs("ByteBuf", name, args, 4); err != nil {
			return nil, true, err
		}
		dstOff, ok1 := args[0].(IntVal)
		src, err := asRawBytes(args[1], "ByteBuf:copy_from")
		if err != nil {
			return nil, true, err
		}
		srcOff, ok2 := args[2].(IntVal)
		cnt, ok3 := args[3].(IntVal)
		if !ok1 || !ok2 || !ok3 || cnt.V < 0 {
			return nil, true, fmt.Errorf("ByteBuf:copy_from expects integer offsets and non-negative length")
		}
		if dstOff.V < 0 || dstOff.V+cnt.V > int64(len(b.Data)) {
			return nil, true, fmt.Errorf("ByteBuf:copy_from dst range out of bounds")
		}
		if srcOff.V < 0 || srcOff.V+cnt.V > int64(len(src)) {
			return nil, true, fmt.Errorf("ByteBuf:copy_from src range out of bounds")
		}
		copy(b.Data[dstOff.V:dstOff.V+cnt.V], src[srcOff.V:srcOff.V+cnt.V])
		return NilVal{}, true, nil

	case "slice":
		if err := requireArgs("ByteBuf", name, args, 2); err != nil {
			return nil, true, err
		}
		sVal, ok1 := args[0].(IntVal)
		eVal, ok2 := args[1].(IntVal)
		if !ok1 || !ok2 {
			return nil, true, fmt.Errorf("ByteBuf:slice expects Int bounds")
		}
		s, e := clampByteBounds(sVal.V, eVal.V, int64(len(b.Data)))
		out := make([]byte, e-s)
		copy(out, b.Data[s:e])
		return &BytesVal{Data: out}, true, nil

	case "to_bytes":
		if err := requireArgs("ByteBuf", name, args, 0); err != nil {
			return nil, true, err
		}
		out := make([]byte, len(b.Data))
		copy(out, b.Data)
		return &BytesVal{Data: out}, true, nil

	case "take_bytes":
		if err := requireArgs("ByteBuf", name, args, 0); err != nil {
			return nil, true, err
		}
		out := b.Data
		b.Data = nil
		return &BytesVal{Data: out}, true, nil

	case "to_str":
		if err := requireArgs("ByteBuf", name, args, 0); err != nil {
			return nil, true, err
		}
		return StrVal{V: string(b.Data)}, true, nil
	}
	return nil, false, nil
}

// --- Effect-gated mutable list (`MutListVal`) ---

// MutListVal is a mutable growable array created only via `effect def buf`.
type MutListVal struct {
	ID    uint64
	Elems []Value
}

func (*MutListVal) TypeName() string             { return "MutList" }
func (m *MutListVal) Display() string            { return fmt.Sprintf("<MutList len=%d>", len(m.Elems)) }
func (m *MutListVal) CanonicalKey() (string, bool) { return fmt.Sprintf("ML:%d", m.ID), false }
func (m *MutListVal) Equal(o Value) bool {
	ov, ok := o.(*MutListVal)
	return ok && m.ID == ov.ID
}

func evalMutListMethod(m *MutListVal, name string, args []Value) (Value, bool, error) {
	switch name {
	case "len":
		if err := requireArgs("MutList", name, args, 0); err != nil {
			return nil, true, err
		}
		return IntVal{V: int64(len(m.Elems))}, true, nil

	case "is_empty":
		if err := requireArgs("MutList", name, args, 0); err != nil {
			return nil, true, err
		}
		return BoolVal{V: len(m.Elems) == 0}, true, nil

	case "clear":
		if err := requireArgs("MutList", name, args, 0); err != nil {
			return nil, true, err
		}
		for i := range m.Elems {
			m.Elems[i] = nil
		}
		m.Elems = m.Elems[:0]
		return NilVal{}, true, nil

	case "get":
		if err := requireArgs("MutList", name, args, 1); err != nil {
			return nil, true, err
		}
		idx, ok := args[0].(IntVal)
		if !ok {
			return nil, true, fmt.Errorf("MutList:get index must be Int")
		}
		i := idx.V
		if i < 0 {
			i += int64(len(m.Elems))
		}
		if i < 0 || i >= int64(len(m.Elems)) {
			return nil, true, fmt.Errorf("MutList:get(%d) out of range [0, %d)", idx.V, len(m.Elems))
		}
		return m.Elems[i], true, nil

	case "set":
		if err := requireArgs("MutList", name, args, 2); err != nil {
			return nil, true, err
		}
		idx, ok := args[0].(IntVal)
		if !ok || idx.V < 0 || int(idx.V) >= len(m.Elems) {
			return nil, true, fmt.Errorf("MutList:set index out of range")
		}
		m.Elems[idx.V] = args[1]
		return NilVal{}, true, nil

	case "push":
		if err := requireArgs("MutList", name, args, 1); err != nil {
			return nil, true, err
		}
		m.Elems = append(m.Elems, args[0])
		return NilVal{}, true, nil

	case "pop":
		if err := requireArgs("MutList", name, args, 0); err != nil {
			return nil, true, err
		}
		if len(m.Elems) == 0 {
			return nil, true, fmt.Errorf("MutList:pop called on empty list")
		}
		last := m.Elems[len(m.Elems)-1]
		m.Elems[len(m.Elems)-1] = nil
		m.Elems = m.Elems[:len(m.Elems)-1]
		return last, true, nil

	case "swap":
		if err := requireArgs("MutList", name, args, 2); err != nil {
			return nil, true, err
		}
		i, ok1 := args[0].(IntVal)
		j, ok2 := args[1].(IntVal)
		if !ok1 || !ok2 || i.V < 0 || j.V < 0 || int(i.V) >= len(m.Elems) || int(j.V) >= len(m.Elems) {
			return nil, true, fmt.Errorf("MutList:swap index out of range")
		}
		m.Elems[i.V], m.Elems[j.V] = m.Elems[j.V], m.Elems[i.V]
		return NilVal{}, true, nil

	case "to_list":
		if err := requireArgs("MutList", name, args, 0); err != nil {
			return nil, true, err
		}
		out := make([]Value, len(m.Elems))
		copy(out, m.Elems)
		return &ListVal{Elems: out}, true, nil
	}
	return nil, false, nil
}

// --- Effect-gated streaming OS File Handle (`FileHandleVal`) ---

// FileHandleVal wraps an open OS file for streaming reads with deterministic `close()`.
type FileHandleVal struct {
	ID     uint64
	Path   string
	File   *os.File
	Reader *bufio.Reader
	Closed bool
}

func (*FileHandleVal) TypeName() string             { return "FileHandle" }
func (f *FileHandleVal) Display() string            { return fmt.Sprintf("<FileHandle %q>", f.Path) }
func (f *FileHandleVal) CanonicalKey() (string, bool) { return fmt.Sprintf("FH:%d", f.ID), false }
func (f *FileHandleVal) Equal(o Value) bool {
	ov, ok := o.(*FileHandleVal)
	return ok && f.ID == ov.ID
}

func evalFileHandleMethod(f *FileHandleVal, name string, args []Value) (Value, bool, error) {
	switch name {
	case "read_bytes":
		if err := requireArgs("FileHandle", name, args, 1); err != nil {
			return nil, true, err
		}
		nv, ok := args[0].(IntVal)
		if !ok || nv.V <= 0 {
			return nil, true, fmt.Errorf("FileHandle:read_bytes(n) expects positive Int")
		}
		if f.Closed {
			return nil, true, fmt.Errorf("FileHandle:read_bytes: file %q is closed", f.Path)
		}
		buf := make([]byte, int(nv.V))
		nr, err := f.Reader.Read(buf)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, true, fmt.Errorf("FileHandle:read_bytes: %w", err)
		}
		return &BytesVal{Data: buf[:nr]}, true, nil

	case "close":
		if err := requireArgs("FileHandle", name, args, 0); err != nil {
			return nil, true, err
		}
		if !f.Closed {
			f.Closed = true
			if err := f.File.Close(); err != nil {
				return nil, true, fmt.Errorf("FileHandle:close: %w", err)
			}
		}
		return NilVal{}, true, nil

	case "is_closed":
		if err := requireArgs("FileHandle", name, args, 0); err != nil {
			return nil, true, err
		}
		return BoolVal{V: f.Closed}, true, nil
	}
	return nil, false, nil
}

// --- Encapsulated ST Mutable Cell (`STRefVal`) ---

// STRefVal is a mutable reference cell scoped to the `ST` effect (like Haskell's `STRef`).
// It cannot escape a `run_st { ... }` boundary.
type STRefVal struct {
	ID  uint64
	Val Value
}

func (*STRefVal) TypeName() string             { return "STRef" }
func (r *STRefVal) Display() string            { return fmt.Sprintf("<STRef#%d>", r.ID) }
func (r *STRefVal) CanonicalKey() (string, bool) { return fmt.Sprintf("STREF:%d", r.ID), false }
func (r *STRefVal) Equal(o Value) bool {
	ov, ok := o.(*STRefVal)
	return ok && r.ID == ov.ID
}

func evalSTRefMethod(r *STRefVal, name string, args []Value) (Value, bool, error) {
	switch name {
	case "get":
		if err := requireArgs("STRef", name, args, 0); err != nil {
			return nil, true, err
		}
		if r.Val == nil {
			return NilVal{}, true, nil
		}
		return r.Val, true, nil
	case "set":
		if err := requireArgs("STRef", name, args, 1); err != nil {
			return nil, true, err
		}
		r.Val = args[0]
		return NilVal{}, true, nil
	}
	return nil, false, nil
}

// checkNoSTEscape recursively ensures no mutable ST handle escapes a `run_st { ... }` block.
func checkNoSTEscape(v Value) error {
	switch x := v.(type) {
	case *STRefVal:
		return fmt.Errorf("STEscapeError: mutable STRef handle cannot escape `run_st` (freeze to an immutable value before returning)")
	case *ByteBufVal:
		return fmt.Errorf("STEscapeError: mutable ByteBuf handle cannot escape `run_st` (call `:to_bytes()` before returning)")
	case *MutListVal:
		return fmt.Errorf("STEscapeError: mutable MutList handle cannot escape `run_st` (call `:to_list()` before returning)")
	case *ListVal:
		for _, el := range x.Elems {
			if err := checkNoSTEscape(el); err != nil {
				return err
			}
		}
	case *TupleVal:
		for _, el := range x.Elems {
			if err := checkNoSTEscape(el); err != nil {
				return err
			}
		}
	case *RecordVal:
		for _, fv := range x.Fields {
			if err := checkNoSTEscape(fv); err != nil {
				return err
			}
		}
	case *NodeInstance:
		for _, pv := range x.ArgList {
			if err := checkNoSTEscape(pv); err != nil {
				return err
			}
		}
	}
	return nil
}

// formatBytesEscaped helper for debug/display if needed.
var _ = strings.Builder{}
