package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestTypeCommandsDoNotExecuteDialogue(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "entry.soli")
	target := filepath.Join(dir, "result.txt")
	program := fmt.Sprintf(`def done(r) { host.done() }
entry host.write_file(%s, "ok", done)`, strconv.Quote(filepath.ToSlash(target)))
	if err := os.WriteFile(file, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	if cmdCheck([]string{file}, true) != 0 || cmdCheck([]string{"--types", file}, false) != 0 {
		t.Fatal("type inspection failed")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("type inspection executed a command", err)
	}
	if cmdRun([]string{"--types", file}) != 0 {
		t.Fatal("typed execution failed")
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "ok" {
		t.Fatal("missing Dialogue output", err)
	}
}

func TestTypeErrorBeforeAnyIO(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "entry.soli")
	target := filepath.Join(dir, "should-not-exist.txt")
	program := fmt.Sprintf(`def bad(r) { int.is_even(3) ? host.done() : host.exit(1) }
entry host.write_file(%s, "unexpected", bad)`, strconv.Quote(filepath.ToSlash(target)))
	if err := os.WriteFile(file, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	if cmdCheck([]string{"--types", file}, false) != 1 {
		t.Fatal("expected static rejection")
	}
	if cmdRun([]string{"--types", file}) != 1 {
		t.Fatal("expected typed run to fail")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("type error detected only after writing", err)
	}
	if cmdCheck([]string{file}, false) != 0 {
		t.Fatal("legacy structural check changed")
	}
}
