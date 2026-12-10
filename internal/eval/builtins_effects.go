package eval

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// registerEffectBuiltins populates host-provided typed effect defs (`io`, `clock`, `env`, `fs`, `sys`, `st`).
// All host effects are marked `IsEffect: true` and are mockable via `entry` wiring.
func registerEffectBuiltins(m map[string]*BuiltinDef) {
	m["io"] = builtinIO()
	m["clock"] = builtinClock()
	m["env"] = builtinEnv()
	m["fs"] = builtinFS()
	m["sys"] = builtinSys()
	m["st"] = builtinST()
}

func builtinIO() *BuiltinDef {
	ioPrint := &BuiltinDef{
		Name:       "io:print",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("io:print: takes 0 trigger arguments, got %d", len(args))
			}
			v := self.ArgList[0]
			w := rt.stdoutWriter()
			var err error
			if bv, ok := v.(*BytesVal); ok {
				_, err = w.Write(bv.Data)
			} else {
				_, err = w.WriteString(v.Display())
			}
			return NilVal{}, err
		},
	}

	ioPrintln := &BuiltinDef{
		Name:       "io:println",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("io:println: takes 0 trigger arguments, got %d", len(args))
			}
			v := self.ArgList[0]
			w := rt.stdoutWriter()
			if bv, ok := v.(*BytesVal); ok {
				if _, err := w.Write(bv.Data); err != nil {
					return NilVal{}, err
				}
			} else {
				if _, err := w.WriteString(v.Display()); err != nil {
					return NilVal{}, err
				}
			}
			err := w.WriteByte('\n')
			return NilVal{}, err
		},
	}

	ioWriteBytes := &BuiltinDef{
		Name:       "io:write_bytes",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("io:write_bytes: takes 0 trigger arguments, got %d", len(args))
			}
			bs, err := asRawBytes(self.ArgList[0], "io:write_bytes")
			if err != nil {
				return nil, err
			}
			_, err = rt.stdoutWriter().Write(bs)
			return NilVal{}, err
		},
	}

	ioFlush := &BuiltinDef{
		Name:       "io:flush",
		IsEffect:   true,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("io:flush: takes 0 trigger arguments, got %d", len(args))
			}
			return NilVal{}, rt.Flush()
		},
	}

	ioEprint := &BuiltinDef{
		Name:       "io:eprint",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("io:eprint: takes 0 trigger arguments, got %d", len(args))
			}
			v := self.ArgList[0]
			var err error
			if bv, ok := v.(*BytesVal); ok {
				_, err = rt.stderr().Write(bv.Data)
			} else {
				_, err = io.WriteString(rt.stderr(), v.Display())
			}
			return NilVal{}, err
		},
	}

	ioEprintln := &BuiltinDef{
		Name:       "io:eprintln",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("io:eprintln: takes 0 trigger arguments, got %d", len(args))
			}
			v := self.ArgList[0]
			_, err := fmt.Fprintln(rt.stderr(), v.Display())
			return NilVal{}, err
		},
	}

	ioEwriteBytes := &BuiltinDef{
		Name:       "io:ewrite_bytes",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("io:ewrite_bytes: takes 0 trigger arguments, got %d", len(args))
			}
			bs, err := asRawBytes(self.ArgList[0], "io:ewrite_bytes")
			if err != nil {
				return nil, err
			}
			_, err = rt.stderr().Write(bs)
			return NilVal{}, err
		},
	}

	ioReadBytes := &BuiltinDef{
		Name:       "io:read_bytes",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("io:read_bytes: takes 0 trigger arguments, got %d", len(args))
			}
			nv, ok := self.ArgList[0].(IntVal)
			if !ok || nv.V <= 0 {
				return nil, fmt.Errorf("io:read_bytes: size must be positive Int")
			}
			r := rt.getStdinReader()
			buf := make([]byte, int(nv.V))
			nr, err := r.Read(buf)
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("io:read_bytes: %w", err)
			}
			return &BytesVal{Data: buf[:nr]}, nil
		},
	}

	ioReadLine := &BuiltinDef{
		Name:       "io:read_line",
		IsEffect:   true,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("io:read_line: takes 0 trigger arguments, got %d", len(args))
			}
			r := rt.getStdinReader()
			line, err := r.ReadString('\n')
			if err != nil {
				if errors.Is(err, io.EOF) {
					if line == "" {
						return NilVal{}, nil
					}
				} else {
					return nil, fmt.Errorf("io:read_line: %w", err)
				}
			}
			line = strings.TrimSuffix(line, "\n")
			line = strings.TrimSuffix(line, "\r")
			return StrVal{V: line}, nil
		},
	}

	ioReadAll := &BuiltinDef{
		Name:       "io:read_all",
		IsEffect:   true,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("io:read_all: takes 0 trigger arguments, got %d", len(args))
			}
			data, err := io.ReadAll(rt.getStdinReader())
			if err != nil {
				return nil, fmt.Errorf("io:read_all: %w", err)
			}
			return StrVal{V: string(data)}, nil
		},
	}

	return &BuiltinDef{
		Name:       "io",
		IsEffect:   true,
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"print":        ioPrint,
			"println":      ioPrintln,
			"write_bytes":  ioWriteBytes,
			"flush":        ioFlush,
			"eprint":       ioEprint,
			"eprintln":     ioEprintln,
			"ewrite_bytes": ioEwriteBytes,
			"read_bytes":   ioReadBytes,
			"read_line":    ioReadLine,
			"read_all":     ioReadAll,
		},
	}
}

func builtinClock() *BuiltinDef {
	nowMS := &BuiltinDef{
		Name:       "clock:now_ms",
		IsEffect:   true,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("clock:now_ms: takes 0 trigger arguments, got %d", len(args))
			}
			return IntVal{V: time.Now().UnixMilli()}, nil
		},
	}

	nowSec := &BuiltinDef{
		Name:       "clock:now_sec",
		IsEffect:   true,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("clock:now_sec: takes 0 trigger arguments, got %d", len(args))
			}
			return IntVal{V: time.Now().Unix()}, nil
		},
	}

	iso := &BuiltinDef{
		Name:       "clock:iso",
		IsEffect:   true,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("clock:iso: takes 0 trigger arguments, got %d", len(args))
			}
			return StrVal{V: time.Now().UTC().Format(time.RFC3339)}, nil
		},
	}

	return &BuiltinDef{
		Name:       "clock",
		IsEffect:   true,
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"now_ms":  nowMS,
			"now_sec": nowSec,
			"iso":     iso,
		},
	}
}

func builtinEnv() *BuiltinDef {
	envGet := &BuiltinDef{
		Name:       "env:get",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("env:get: takes 0 trigger arguments, got %d", len(args))
			}
			key, ok := self.ArgList[0].(StrVal)
			if !ok {
				return nil, fmt.Errorf("env:get: key must be Str, got %s", self.ArgList[0].TypeName())
			}
			val, exists := os.LookupEnv(key.V)
			if !exists {
				return NilVal{}, nil
			}
			return StrVal{V: val}, nil
		},
	}

	envGetOr := &BuiltinDef{
		Name:       "env:get_or",
		IsEffect:   true,
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("env:get_or: takes 0 trigger arguments, got %d", len(args))
			}
			key, ok := self.ArgList[0].(StrVal)
			if !ok {
				return nil, fmt.Errorf("env:get_or: key must be Str, got %s", self.ArgList[0].TypeName())
			}
			val, exists := os.LookupEnv(key.V)
			if !exists {
				return self.ArgList[1], nil
			}
			return StrVal{V: val}, nil
		},
	}

	envArgs := &BuiltinDef{
		Name:       "env:args",
		IsEffect:   true,
		ParamCount: 0,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("env:args: takes 0 trigger arguments, got %d", len(args))
			}
			elems := make([]Value, len(rt.Args))
			for i, a := range rt.Args {
				elems[i] = StrVal{V: a}
			}
			return &ListVal{Elems: elems}, nil
		},
	}

	return &BuiltinDef{
		Name:       "env",
		IsEffect:   true,
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"get":    envGet,
			"get_or": envGetOr,
			"args":   envArgs,
		},
	}
}

func builtinFS() *BuiltinDef {
	readText := &BuiltinDef{
		Name:       "fs:read_text",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("fs:read_text: takes 0 trigger arguments, got %d", len(args))
			}
			path, ok := self.ArgList[0].(StrVal)
			if !ok {
				return nil, fmt.Errorf("fs:read_text: path must be Str, got %s", self.ArgList[0].TypeName())
			}
			data, err := os.ReadFile(path.V)
			if err != nil {
				return nil, fmt.Errorf("fs:read_text: %w", err)
			}
			return StrVal{V: string(data)}, nil
		},
	}

	writeText := &BuiltinDef{
		Name:       "fs:write_text",
		IsEffect:   true,
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("fs:write_text: takes 0 trigger arguments, got %d", len(args))
			}
			path, ok := self.ArgList[0].(StrVal)
			if !ok {
				return nil, fmt.Errorf("fs:write_text: path must be Str, got %s", self.ArgList[0].TypeName())
			}
			content, ok := self.ArgList[1].(StrVal)
			if !ok {
				return nil, fmt.Errorf("fs:write_text: content must be Str, got %s", self.ArgList[1].TypeName())
			}
			if err := os.WriteFile(path.V, []byte(content.V), 0o644); err != nil {
				return nil, fmt.Errorf("fs:write_text: %w", err)
			}
			return NilVal{}, nil
		},
	}

	exists := &BuiltinDef{
		Name:       "fs:exists",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("fs:exists: takes 0 trigger arguments, got %d", len(args))
			}
			path, ok := self.ArgList[0].(StrVal)
			if !ok {
				return nil, fmt.Errorf("fs:exists: path must be Str, got %s", self.ArgList[0].TypeName())
			}
			_, err := os.Stat(path.V)
			if err == nil {
				return BoolVal{V: true}, nil
			}
			if errors.Is(err, os.ErrNotExist) {
				return BoolVal{V: false}, nil
			}
			return nil, fmt.Errorf("fs:exists: %w", err)
		},
	}

	openRead := &BuiltinDef{
		Name:       "fs:open_read",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("fs:open_read: takes 0 trigger arguments, got %d", len(args))
			}
			path, ok := self.ArgList[0].(StrVal)
			if !ok {
				return nil, fmt.Errorf("fs:open_read: path must be Str, got %s", self.ArgList[0].TypeName())
			}
			f, err := os.Open(path.V)
			if err != nil {
				return &RecordVal{Fields: map[string]Value{
					"tag":   StrVal{V: "err"},
					"error": StrVal{V: err.Error()},
				}}, nil
			}
			fh := &FileHandleVal{
				ID:     rt.allocID(),
				Path:   path.V,
				File:   f,
				Reader: bufio.NewReaderSize(f, 32*1024),
			}
			return &RecordVal{Fields: map[string]Value{
				"tag":   StrVal{V: "ok"},
				"value": fh,
			}}, nil
		},
	}

	return &BuiltinDef{
		Name:       "fs",
		IsEffect:   true,
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"read_text":  readText,
			"write_text": writeText,
			"exists":     exists,
			"open_read":  openRead,
		},
	}
}

func builtinSys() *BuiltinDef {
	sysExit := &BuiltinDef{
		Name:       "sys:exit",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("sys:exit: takes 0 trigger arguments, got %d", len(args))
			}
			code, ok := self.ArgList[0].(IntVal)
			if !ok {
				return nil, fmt.Errorf("sys:exit: code must be Int, got %s", self.ArgList[0].TypeName())
			}
			_ = rt.Flush()
			return nil, &ExitError{Code: int(code.V)}
		},
	}

	return &BuiltinDef{
		Name:       "sys",
		IsEffect:   true,
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"exit": sysExit,
		},
	}
}

func builtinST() *BuiltinDef {
	newRef := &BuiltinDef{
		Name:       "st:ref",
		IsEffect:   true,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			params := self.ArgList
			if len(params) == 0 {
				params = args
			}
			var initVal Value = NilVal{}
			if len(params) == 1 {
				initVal = params[0]
			} else if len(params) > 1 {
				return nil, fmt.Errorf("st:ref: expects 0 or 1 argument, got %d", len(params))
			}
			return &STRefVal{
				ID:  rt.allocID(),
				Val: initVal,
			}, nil
		},
	}

	newBytes := &BuiltinDef{
		Name:       "st:bytes",
		IsEffect:   true,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			capHint := 0
			params := self.ArgList
			if len(params) == 0 {
				params = args
			}
			if len(params) == 1 {
				cv, ok := params[0].(IntVal)
				if !ok || cv.V < 0 {
					return nil, fmt.Errorf("st:bytes: capacity must be non-negative Int")
				}
				capHint = int(cv.V)
			} else if len(params) > 1 {
				return nil, fmt.Errorf("st:bytes: expects 0 or 1 argument, got %d", len(params))
			}
			return &ByteBufVal{
				ID:   rt.allocID(),
				Data: make([]byte, 0, capHint),
			}, nil
		},
	}

	newList := &BuiltinDef{
		Name:       "st:list",
		IsEffect:   true,
		ParamCount: -1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			capHint := 0
			params := self.ArgList
			if len(params) == 0 {
				params = args
			}
			if len(params) == 1 {
				cv, ok := params[0].(IntVal)
				if !ok || cv.V < 0 {
					return nil, fmt.Errorf("st:list: capacity must be non-negative Int")
				}
				capHint = int(cv.V)
			} else if len(params) > 1 {
				return nil, fmt.Errorf("st:list: expects 0 or 1 argument, got %d", len(params))
			}
			return &MutListVal{
				ID:    rt.allocID(),
				Elems: make([]Value, 0, capHint),
			}, nil
		},
	}

	newListFilled := &BuiltinDef{
		Name:       "st:list_filled",
		IsEffect:   true,
		ParamCount: 2,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("st:list_filled: takes 0 trigger arguments")
			}
			nv, ok := self.ArgList[0].(IntVal)
			if !ok || nv.V < 0 {
				return nil, fmt.Errorf("st:list_filled: length must be non-negative Int")
			}
			val := self.ArgList[1]
			elems := make([]Value, int(nv.V))
			for i := range elems {
				elems[i] = val
			}
			return &MutListVal{
				ID:    rt.allocID(),
				Elems: elems,
			}, nil
		},
	}

	newListFrom := &BuiltinDef{
		Name:       "st:list_from",
		IsEffect:   true,
		ParamCount: 1,
		OnTrigger: func(rt *Runtime, self *NodeInstance, args []Value) (Value, error) {
			if len(args) != 0 {
				return nil, fmt.Errorf("st:list_from: takes 0 trigger arguments")
			}
			lv, ok := self.ArgList[0].(*ListVal)
			if !ok {
				return nil, fmt.Errorf("st:list_from: expected List, got %s", self.ArgList[0].TypeName())
			}
			elems := make([]Value, len(lv.Elems))
			copy(elems, lv.Elems)
			return &MutListVal{
				ID:    rt.allocID(),
				Elems: elems,
			}, nil
		},
	}

	return &BuiltinDef{
		Name:       "st",
		IsEffect:   true,
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"ref":         newRef,
			"bytes":       newBytes,
			"list":        newList,
			"list_filled": newListFilled,
			"list_from":   newListFrom,
		},
	}
}
