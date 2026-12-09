package eval

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// registerEffectBuiltins populates host-provided `effect def`s (`io`, `clock`, `env`, `fs`).
// All host effects are marked `IsEffect: true` and are mockable via `entry` wiring.
func registerEffectBuiltins(m map[string]*BuiltinDef) {
	m["io"] = builtinIO()
	m["clock"] = builtinClock()
	m["env"] = builtinEnv()
	m["fs"] = builtinFS()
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
			_, err := fmt.Fprint(rt.stdout(), v.Display())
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
			_, err := fmt.Fprintln(rt.stdout(), v.Display())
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
			"print":     ioPrint,
			"println":   ioPrintln,
			"eprintln":  ioEprintln,
			"read_line": ioReadLine,
			"read_all":  ioReadAll,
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

	return &BuiltinDef{
		Name:       "fs",
		IsEffect:   true,
		ParamCount: 0,
		Nested: map[string]*BuiltinDef{
			"read_text":  readText,
			"write_text": writeText,
			"exists":     exists,
		},
	}
}
