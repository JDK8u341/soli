package eval

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/JDK8u341/soli/internal/token"
)

type openFile struct {
	path   string
	file   *os.File
	reader *bufio.Reader
	writer *bufio.Writer
}

func (rt *Runtime) allocFD(path string, f *os.File) int64 {
	if rt.openFDs == nil {
		rt.openFDs = make(map[int64]*openFile)
	}
	rt.nextFD++
	id := rt.nextFD
	rt.openFDs[id] = &openFile{
		path:   path,
		file:   f,
		reader: bufio.NewReaderSize(f, 64*1024),
	}
	return id
}

func (rt *Runtime) allocWriteFD(path string, f *os.File) int64 {
	if rt.openFDs == nil {
		rt.openFDs = make(map[int64]*openFile)
	}
	rt.nextFD++
	id := rt.nextFD
	rt.openFDs[id] = &openFile{
		path:   path,
		file:   f,
		writer: bufio.NewWriterSize(f, 64*1024),
	}
	return id
}

func (rt *Runtime) closeAllFDs() {
	for id, of := range rt.openFDs {
		if of != nil {
			if of.writer != nil {
				_ = of.writer.Flush()
			}
			if of.file != nil {
				_ = of.file.Close()
			}
		}
		delete(rt.openFDs, id)
	}
}

func (rt *Runtime) listEnv() []string {
	if rt.EnvAll != nil {
		return rt.EnvAll()
	}
	return os.Environ()
}

func (rt *Runtime) lookupEnv(key string) (string, bool) {
	if rt.EnvLookup != nil {
		return rt.EnvLookup(key)
	}
	return os.LookupEnv(key)
}

// dialogueCommand checks if v is a pure host Dialogue command Node instantiated from std/host.
func (rt *Runtime) dialogueCommand(v Value) (string, *NodeInstance, bool) {
	inst, ok := v.(*NodeInstance)
	if !ok || inst == nil || inst.Parent == nil {
		return "", nil, false
	}
	if rt.hostCD == nil || inst.Parent.Compiled != rt.hostCD {
		return "", nil, false
	}
	return inst.Name, inst, true
}

func (rt *Runtime) cmdField(inst *NodeInstance, key string) (Value, bool, error) {
	if inst == nil || inst.Compiled == nil {
		return nil, false, nil
	}
	pi, ok := inst.Compiled.paramIndex(key)
	if !ok || pi >= len(inst.ArgList) {
		return nil, false, nil
	}
	v, err := rt.resolveValue(inst.ArgList[pi])
	if err != nil {
		return nil, true, err
	}
	return v, true, nil
}

func (rt *Runtime) makeResultNode(variant string, arg Value) (Value, error) {
	resCD := rt.resultCD
	if resCD == nil {
		return nil, fmt.Errorf("internal: std/result not loaded")
	}
	parent, err := rt.resolveTopSingleton(resCD)
	if err != nil {
		return nil, err
	}
	sub := resCD.NestedDefs[variant]
	if sub == nil {
		return nil, fmt.Errorf("internal: std/result has no nested def %q", variant)
	}
	return rt.instantiateUserDef(sub, parent, []Value{arg})
}

func (rt *Runtime) resumeVoid(inst *NodeInstance) (Value, error) {
	thenVal, exists, err := rt.cmdField(inst, "then")
	if err != nil {
		return nil, err
	}
	if !exists || thenVal == nil {
		return nilVal, nil
	}
	if _, isNil := thenVal.(NilVal); isNil {
		return nilVal, nil
	}
	if _, _, isCmd := rt.dialogueCommand(thenVal); isCmd {
		return thenVal, nil
	}
	return rt.triggerValue(thenVal)
}

func (rt *Runtime) resumeWith(cmd string, inst *NodeInstance, arg Value) (Value, error) {
	thenVal, exists, err := rt.cmdField(inst, "then")
	if err != nil {
		return nil, err
	}
	if !exists || thenVal == nil {
		return nil, fmt.Errorf("host command %q requires a `then` continuation", cmd)
	}
	return rt.callCallback(thenVal, []Value{arg}, token.Pos{})
}

// runDialogue executes an entry value as a Pure Dialogue trampoline:
// if val is not a std/host command Node, returns it directly as pure output.
func (rt *Runtime) runDialogue(val Value) (Value, error) {
	for {
		var err error
		val, err = rt.resolveValue(val)
		if err != nil {
			_ = rt.Flush()
			return nil, err
		}
		cmd, inst, ok := rt.dialogueCommand(val)
		if !ok {
			if err := rt.Flush(); err != nil {
				return nil, err
			}
			return rt.deepResolveValue(val)
		}

		rt.Stats.DialogueSteps++

		switch cmd {
		case "done":
			if err := rt.Flush(); err != nil {
				return nil, err
			}
			if v, has, err := rt.cmdField(inst, "value"); err != nil {
				return nil, err
			} else if has && v != nil {
				return rt.deepResolveValue(v)
			}
			return nilVal, nil

		case "exit":
			_ = rt.Flush()
			codeVal, has, err := rt.cmdField(inst, "code")
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, fmt.Errorf("host command \"exit\" requires integer field `code`")
			}
			iv, ok := codeVal.(IntVal)
			if !ok {
				return nil, fmt.Errorf("host command \"exit\" `code` must be Int, got %s", codeVal.TypeName())
			}
			return nil, &ExitError{Code: int(iv.V)}

		case "args":
			elems := make([]Value, len(rt.Args))
			for i, a := range rt.Args {
				elems[i] = StrVal{V: a}
			}
			val, err = rt.resumeWith(cmd, inst, NewListVal(elems))
			if err != nil {
				return nil, err
			}

		case "env_get":
			kv, has, err := rt.cmdField(inst, "key")
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, fmt.Errorf("host command \"env_get\" requires string field `key`")
			}
			key, ok := kv.(StrVal)
			if !ok {
				return nil, fmt.Errorf("host command \"env_get\" `key` must be Str, got %s", kv.TypeName())
			}
			var res Value = nilVal
			if v, found := rt.lookupEnv(key.V); found {
				res = StrVal{V: v}
			}
			val, err = rt.resumeWith(cmd, inst, res)
			if err != nil {
				return nil, err
			}

		case "env_all":
			rawEnv := rt.listEnv()
			type kvPair struct{ k, v string }
			pairs := make([]kvPair, 0, len(rawEnv))
			for _, entry := range rawEnv {
				if idx := strings.IndexByte(entry, '='); idx >= 0 {
					pairs = append(pairs, kvPair{k: entry[:idx], v: entry[idx+1:]})
				}
			}
			sort.Slice(pairs, func(i, j int) bool { return pairs[i].k < pairs[j].k })
			elems := make([]Value, len(pairs))
			for i, p := range pairs {
				elems[i] = &TupleVal{Elems: []Value{StrVal{V: p.k}, StrVal{V: p.v}}}
			}
			val, err = rt.resumeWith(cmd, inst, NewListVal(elems))
			if err != nil {
				return nil, err
			}

		case "clock_ms":
			val, err = rt.resumeWith(cmd, inst, IntVal{V: time.Now().UnixMilli()})
			if err != nil {
				return nil, err
			}

		case "clock_sec":
			val, err = rt.resumeWith(cmd, inst, IntVal{V: time.Now().Unix()})
			if err != nil {
				return nil, err
			}

		case "clock_iso":
			val, err = rt.resumeWith(cmd, inst, StrVal{V: time.Now().UTC().Format(time.RFC3339Nano)})
			if err != nil {
				return nil, err
			}

		case "rand_bytes":
			nv, has, err := rt.cmdField(inst, "n")
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, fmt.Errorf("host command \"rand_bytes\" requires integer field `n`")
			}
			nInt, ok := nv.(IntVal)
			if !ok || nInt.V < 0 || nInt.V > 1<<20 {
				return nil, fmt.Errorf("host command \"rand_bytes\" `n` must be Int in 0..1048576")
			}
			buf := make([]byte, int(nInt.V))
			if len(buf) > 0 {
				if _, err := io.ReadFull(rand.Reader, buf); err != nil {
					return nil, fmt.Errorf("rand_bytes: %w", err)
				}
			}
			val, err = rt.resumeWith(cmd, inst, NewBytesVal(buf))
			if err != nil {
				return nil, err
			}

		case "read_stdin":
			nv, has, err := rt.cmdField(inst, "n")
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, fmt.Errorf("host command \"read_stdin\" requires integer field `n`")
			}
			nInt, ok := nv.(IntVal)
			if !ok || nInt.V <= 0 {
				return nil, fmt.Errorf("host command \"read_stdin\" `n` must be positive Int")
			}
			buf := make([]byte, int(nInt.V))
			nr, err := rt.getStdinReader().Read(buf)
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("read_stdin: %w", err)
			}
			val, err = rt.resumeWith(cmd, inst, NewBytesVal(buf[:nr]))
			if err != nil {
				return nil, err
			}

		case "write_stdout":
			dv, has, err := rt.cmdField(inst, "data")
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, fmt.Errorf("host command \"write_stdout\" requires field `data`")
			}
			w := rt.stdoutWriter()
			if bv, ok := dv.(*BytesVal); ok {
				if _, err := bv.WriteTo(w); err != nil {
					return nil, fmt.Errorf("write_stdout: %w", err)
				}
			} else if dv != nil {
				dv, err = rt.deepResolveValue(dv)
				if err != nil {
					return nil, err
				}
				if _, err := w.WriteString(dv.Display()); err != nil {
					return nil, fmt.Errorf("write_stdout: %w", err)
				}
			}
			val, err = rt.resumeVoid(inst)
			if err != nil {
				return nil, err
			}

		case "write_stderr":
			dv, has, err := rt.cmdField(inst, "data")
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, fmt.Errorf("host command \"write_stderr\" requires field `data`")
			}
			w := rt.stderr()
			if bv, ok := dv.(*BytesVal); ok {
				if _, err := bv.WriteTo(w); err != nil {
					return nil, fmt.Errorf("write_stderr: %w", err)
				}
			} else if dv != nil {
				dv, err = rt.deepResolveValue(dv)
				if err != nil {
					return nil, err
				}
				if _, err := io.WriteString(w, dv.Display()); err != nil {
					return nil, fmt.Errorf("write_stderr: %w", err)
				}
			}
			val, err = rt.resumeVoid(inst)
			if err != nil {
				return nil, err
			}

		case "flush":
			if err := rt.Flush(); err != nil {
				return nil, err
			}
			val, err = rt.resumeVoid(inst)
			if err != nil {
				return nil, err
			}

		case "open_read":
			pv, has, err := rt.cmdField(inst, "path")
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, fmt.Errorf("host command \"open_read\" requires string field `path`")
			}
			p, ok := pv.(StrVal)
			if !ok {
				return nil, fmt.Errorf("host command \"open_read\" `path` must be Str, got %s", pv.TypeName())
			}
			f, openErr := os.Open(p.V)
			var res Value
			if openErr != nil {
				res, err = rt.makeResultNode("err", StrVal{V: openErr.Error()})
			} else {
				fd := rt.allocFD(p.V, f)
				res, err = rt.makeResultNode("ok", IntVal{V: fd})
			}
			if err != nil {
				return nil, err
			}
			val, err = rt.resumeWith(cmd, inst, res)
			if err != nil {
				return nil, err
			}

		case "open_write":
			pv, has, err := rt.cmdField(inst, "path")
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, fmt.Errorf("host command \"open_write\" requires string field `path`")
			}
			p, ok := pv.(StrVal)
			if !ok {
				return nil, fmt.Errorf("host command \"open_write\" `path` must be Str, got %s", pv.TypeName())
			}
			f, openErr := os.OpenFile(p.V, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			var res Value
			if openErr != nil {
				res, err = rt.makeResultNode("err", StrVal{V: openErr.Error()})
			} else {
				fd := rt.allocWriteFD(p.V, f)
				res, err = rt.makeResultNode("ok", IntVal{V: fd})
			}
			if err != nil {
				return nil, err
			}
			val, err = rt.resumeWith(cmd, inst, res)
			if err != nil {
				return nil, err
			}

		case "read_fd":
			fdv, hasFD, err := rt.cmdField(inst, "fd")
			if err != nil {
				return nil, err
			}
			nv, hasN, err := rt.cmdField(inst, "n")
			if err != nil {
				return nil, err
			}
			if !hasFD || !hasN {
				return nil, fmt.Errorf("host command \"read_fd\" requires integer fields `fd` and `n`")
			}
			fdInt, ok1 := fdv.(IntVal)
			nInt, ok2 := nv.(IntVal)
			if !ok1 || !ok2 || nInt.V <= 0 {
				return nil, fmt.Errorf("host command \"read_fd\" expects Int `fd` and positive Int `n`")
			}
			of, ok := rt.openFDs[fdInt.V]
			if !ok || of.reader == nil {
				return nil, fmt.Errorf("read_fd: invalid or closed readable fd %d", fdInt.V)
			}
			buf := make([]byte, int(nInt.V))
			nr, err := of.reader.Read(buf)
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("read_fd(%q): %w", of.path, err)
			}
			val, err = rt.resumeWith(cmd, inst, NewBytesVal(buf[:nr]))
			if err != nil {
				return nil, err
			}

		case "write_fd":
			fdv, hasFD, err := rt.cmdField(inst, "fd")
			if err != nil {
				return nil, err
			}
			dv, hasD, err := rt.cmdField(inst, "data")
			if err != nil {
				return nil, err
			}
			if !hasFD || !hasD {
				return nil, fmt.Errorf("host command \"write_fd\" requires `fd` and `data`")
			}
			fdInt, ok := fdv.(IntVal)
			if !ok {
				return nil, fmt.Errorf("host command \"write_fd\" `fd` must be Int, got %s", fdv.TypeName())
			}
			of, exists := rt.openFDs[fdInt.V]
			if !exists || of.writer == nil {
				res, err := rt.makeResultNode("err", StrVal{V: fmt.Sprintf("write_fd: invalid or closed writable fd %d", fdInt.V)})
				if err != nil {
					return nil, err
				}
				val, err = rt.resumeWith(cmd, inst, res)
				if err != nil {
					return nil, err
				}
				continue
			}
			var writeErr error
			if bv, ok := dv.(*BytesVal); ok {
				_, writeErr = bv.WriteTo(of.writer)
			} else if dv != nil {
				dv, err = rt.deepResolveValue(dv)
				if err != nil {
					return nil, err
				}
				_, writeErr = of.writer.WriteString(dv.Display())
			}
			var res Value
			if writeErr != nil {
				res, err = rt.makeResultNode("err", StrVal{V: writeErr.Error()})
			} else {
				res, err = rt.makeResultNode("ok", nilVal)
			}
			if err != nil {
				return nil, err
			}
			val, err = rt.resumeWith(cmd, inst, res)
			if err != nil {
				return nil, err
			}

		case "flush_fd":
			fdv, hasFD, err := rt.cmdField(inst, "fd")
			if err != nil {
				return nil, err
			}
			if !hasFD {
				return nil, fmt.Errorf("host command \"flush_fd\" requires field `fd`")
			}
			fdInt, ok := fdv.(IntVal)
			if !ok {
				return nil, fmt.Errorf("host command \"flush_fd\" `fd` must be Int, got %s", fdv.TypeName())
			}
			of, exists := rt.openFDs[fdInt.V]
			var flushErr error
			if !exists || of.writer == nil {
				flushErr = fmt.Errorf("flush_fd: invalid or closed writable fd %d", fdInt.V)
			} else {
				flushErr = of.writer.Flush()
			}
			var res Value
			if flushErr != nil {
				res, err = rt.makeResultNode("err", StrVal{V: flushErr.Error()})
			} else {
				res, err = rt.makeResultNode("ok", nilVal)
			}
			if err != nil {
				return nil, err
			}
			val, err = rt.resumeWith(cmd, inst, res)
			if err != nil {
				return nil, err
			}

		case "close_fd":
			fdv, hasFD, err := rt.cmdField(inst, "fd")
			if err != nil {
				return nil, err
			}
			if !hasFD {
				return nil, fmt.Errorf("host command \"close_fd\" requires field `fd`")
			}
			if _, isNil := fdv.(NilVal); !isNil {
				fdInt, ok := fdv.(IntVal)
				if !ok {
					return nil, fmt.Errorf("host command \"close_fd\" `fd` must be Int or Nil, got %s", fdv.TypeName())
				}
				if of, exists := rt.openFDs[fdInt.V]; exists {
					delete(rt.openFDs, fdInt.V)
					var flushErr error
					if of.writer != nil {
						flushErr = of.writer.Flush()
					}
					closeErr := of.file.Close()
					if flushErr != nil {
						return nil, fmt.Errorf("close_fd(%q) flush: %w", of.path, flushErr)
					}
					if closeErr != nil {
						return nil, fmt.Errorf("close_fd(%q): %w", of.path, closeErr)
					}
				}
			}
			val, err = rt.resumeVoid(inst)
			if err != nil {
				return nil, err
			}

		case "read_file":
			pv, has, err := rt.cmdField(inst, "path")
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, fmt.Errorf("host command \"read_file\" requires string field `path`")
			}
			p, ok := pv.(StrVal)
			if !ok {
				return nil, fmt.Errorf("host command \"read_file\" `path` must be Str, got %s", pv.TypeName())
			}
			bs, readErr := os.ReadFile(p.V)
			var res Value
			if readErr != nil {
				res, err = rt.makeResultNode("err", StrVal{V: readErr.Error()})
			} else {
				res, err = rt.makeResultNode("ok", NewBytesVal(bs))
			}
			if err != nil {
				return nil, err
			}
			val, err = rt.resumeWith(cmd, inst, res)
			if err != nil {
				return nil, err
			}

		case "write_file":
			pv, hasP, err := rt.cmdField(inst, "path")
			if err != nil {
				return nil, err
			}
			dv, hasD, err := rt.cmdField(inst, "data")
			if err != nil {
				return nil, err
			}
			if !hasP || !hasD {
				return nil, fmt.Errorf("host command \"write_file\" requires `path` and `data`")
			}
			p, ok := pv.(StrVal)
			if !ok {
				return nil, fmt.Errorf("host command \"write_file\" `path` must be Str, got %s", pv.TypeName())
			}
			var data []byte
			if bv, ok := dv.(*BytesVal); ok {
				data = bv.Bytes()
			} else if dv != nil {
				dv, err = rt.deepResolveValue(dv)
				if err != nil {
					return nil, err
				}
				data = []byte(dv.Display())
			}
			var res Value
			if writeErr := os.WriteFile(p.V, data, 0o644); writeErr != nil {
				res, err = rt.makeResultNode("err", StrVal{V: writeErr.Error()})
			} else {
				res, err = rt.makeResultNode("ok", nilVal)
			}
			if err != nil {
				return nil, err
			}
			val, err = rt.resumeWith(cmd, inst, res)
			if err != nil {
				return nil, err
			}

		case "rename_file":
			ov, hasO, err := rt.cmdField(inst, "old_path")
			if err != nil {
				return nil, err
			}
			nv, hasN, err := rt.cmdField(inst, "new_path")
			if err != nil {
				return nil, err
			}
			if !hasO || !hasN {
				return nil, fmt.Errorf("host command \"rename_file\" requires `old_path` and `new_path`")
			}
			oldP, ok1 := ov.(StrVal)
			newP, ok2 := nv.(StrVal)
			if !ok1 || !ok2 {
				return nil, fmt.Errorf("host command \"rename_file\" expects Str paths")
			}
			renErr := os.Rename(oldP.V, newP.V)
			if renErr != nil {
				// Windows fallback if destination exists and Rename failed to overwrite.
				if _, statErr := os.Stat(newP.V); statErr == nil {
					_ = os.Remove(newP.V)
					renErr = os.Rename(oldP.V, newP.V)
				}
			}
			var res Value
			if renErr != nil {
				res, err = rt.makeResultNode("err", StrVal{V: renErr.Error()})
			} else {
				res, err = rt.makeResultNode("ok", nilVal)
			}
			if err != nil {
				return nil, err
			}
			val, err = rt.resumeWith(cmd, inst, res)
			if err != nil {
				return nil, err
			}

		case "remove_file":
			pv, has, err := rt.cmdField(inst, "path")
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, fmt.Errorf("host command \"remove_file\" requires string field `path`")
			}
			p, ok := pv.(StrVal)
			if !ok {
				return nil, fmt.Errorf("host command \"remove_file\" `path` must be Str, got %s", pv.TypeName())
			}
			remErr := os.Remove(p.V)
			var res Value
			if remErr != nil && !errors.Is(remErr, os.ErrNotExist) {
				res, err = rt.makeResultNode("err", StrVal{V: remErr.Error()})
			} else {
				res, err = rt.makeResultNode("ok", nilVal)
			}
			if err != nil {
				return nil, err
			}
			val, err = rt.resumeWith(cmd, inst, res)
			if err != nil {
				return nil, err
			}

		case "file_exists":
			pv, has, err := rt.cmdField(inst, "path")
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, fmt.Errorf("host command \"file_exists\" requires string field `path`")
			}
			p, ok := pv.(StrVal)
			if !ok {
				return nil, fmt.Errorf("host command \"file_exists\" `path` must be Str, got %s", pv.TypeName())
			}
			_, statErr := os.Stat(p.V)
			val, err = rt.resumeWith(cmd, inst, boxBool(statErr == nil))
			if err != nil {
				return nil, err
			}

		case "same_file":
			// Compare file identities (including aliases and hard links). Missing
			// destinations do not alias an existing input; other errors propagate.
			var paths [2]string
			for i, key := range []string{"path", "other_path"} {
				v, _, e := rt.cmdField(inst, key)
				if e != nil {
					return nil, e
				}
				path, ok := v.(StrVal)
				if !ok {
					return nil, fmt.Errorf("same_file: %s must be Str", key)
				}
				paths[i] = path.V
			}
			a, statErr := os.Stat(paths[0])
			var b os.FileInfo
			if statErr == nil {
				b, statErr = os.Stat(paths[1])
				if errors.Is(statErr, os.ErrNotExist) {
					statErr = nil
				}
			}
			var res Value
			if statErr != nil {
				res, err = rt.makeResultNode("err", StrVal{V: statErr.Error()})
			} else {
				res, err = rt.makeResultNode("ok", boxBool(b != nil && os.SameFile(a, b)))
			}
			if err != nil {
				return nil, err
			}
			val, err = rt.resumeWith(cmd, inst, res)
			if err != nil {
				return nil, err
			}

		case "file_size":
			pv, has, err := rt.cmdField(inst, "path")
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, fmt.Errorf("host command \"file_size\" requires string field `path`")
			}
			p, ok := pv.(StrVal)
			if !ok {
				return nil, fmt.Errorf("host command \"file_size\" `path` must be Str, got %s", pv.TypeName())
			}
			info, statErr := os.Stat(p.V)
			var res Value
			if statErr != nil {
				res, err = rt.makeResultNode("err", StrVal{V: statErr.Error()})
			} else if info.IsDir() {
				res, err = rt.makeResultNode("err", StrVal{V: fmt.Sprintf("%q is a directory", p.V)})
			} else {
				res, err = rt.makeResultNode("ok", boxInt(info.Size()))
			}
			if err != nil {
				return nil, err
			}
			val, err = rt.resumeWith(cmd, inst, res)
			if err != nil {
				return nil, err
			}

		case "mkdir_all":
			pv, has, err := rt.cmdField(inst, "path")
			if err != nil {
				return nil, err
			}
			if !has {
				return nil, fmt.Errorf("host command \"mkdir_all\" requires string field `path`")
			}
			p, ok := pv.(StrVal)
			if !ok {
				return nil, fmt.Errorf("host command \"mkdir_all\" `path` must be Str, got %s", pv.TypeName())
			}
			mkErr := os.MkdirAll(p.V, 0o755)
			var res Value
			if mkErr != nil {
				res, err = rt.makeResultNode("err", StrVal{V: mkErr.Error()})
			} else {
				res, err = rt.makeResultNode("ok", nilVal)
			}
			if err != nil {
				return nil, err
			}
			val, err = rt.resumeWith(cmd, inst, res)
			if err != nil {
				return nil, err
			}

		default:
			return nil, fmt.Errorf("unknown host command %q", cmd)
		}
	}
}
