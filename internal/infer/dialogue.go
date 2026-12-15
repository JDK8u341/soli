package infer

import (
	"strings"

	"github.com/JDK8u341/soli/internal/token"
)

func (s *solver) isCommand(t *typ) bool {
	return t.kind == "Node" && t.decl != nil && t.decl.Result == nil && s.library[t.name] == t.decl && strings.HasPrefix(t.name, "host.")
}

// Interpret only command shapes. The host itself is never called.
func (s *solver) dialogue(p token.Pos, v *typ, seen map[*typ]bool) {
	for _, cmd := range v.variants() {
		if seen[cmd] || !s.isCommand(cmd) {
			continue
		}
		seen[cmd] = true
		if len(seen) > 16384 {
			s.limit("Dialogue continuation growth")
		}
		var fn *typ
		for i, name := range cmd.decl.Params {
			a := cmd.args[i]
			switch name {
			case "then":
				fn = a
			case "key", "path", "other_path", "old_path", "new_path":
				s.expect(p, cmd.name+"."+name, a, "Str")
			case "fd":
				want := "Int"
				if cmd.name == "host.close_fd" {
					want = "Int|Nil"
				}
				s.expect(p, cmd.name+".fd", a, want)
			case "code", "n":
				s.expect(p, cmd.name+"."+name, a, "Int")
			}
		}
		var arg *typ
		switch cmd.name {
		case "host.done", "host.exit":
			continue
		case "host.args":
			arg = s.list(str)
		case "host.env_get":
			arg = s.join(str, nilT)
		case "host.env_all":
			arg = s.list(s.tuple(str, str))
		case "host.clock_ms", "host.clock_sec":
			arg = integer
		case "host.clock_iso":
			arg = str
		case "host.read_fd", "host.read_stdin", "host.rand_bytes":
			arg = bytesT
		case "host.open_read", "host.open_write", "host.file_size":
			arg = s.result(integer)
		case "host.same_file":
			arg = s.result(boolean)
		case "host.read_file":
			arg = s.result(bytesT)
		case "host.file_exists":
			arg = boolean
		case "host.write_fd", "host.flush_fd", "host.write_file", "host.rename_file", "host.remove_file", "host.mkdir_all":
			arg = s.result(nilT)
		case "host.flush", "host.write_stdout", "host.write_stderr", "host.close_fd":
			for _, next := range fn.variants() {
				if next == nilT {
					continue
				}
				if !s.isCommand(next) {
					next = s.trigger(p, next)
				}
				s.dialogue(p, next, seen)
			}
			continue
		default:
			s.fail(p, "missing Dialogue contract for %s", cmd.name)
		}
		s.dialogue(p, s.callback(p, fn, arg), seen)
	}
}
