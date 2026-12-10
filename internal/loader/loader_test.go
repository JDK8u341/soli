package loader_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JDK8u341/soli/internal/ast"
	"github.com/JDK8u341/soli/internal/checker"
	"github.com/JDK8u341/soli/internal/eval"
	"github.com/JDK8u341/soli/internal/loader"
)

func TestLoaderDiamondAndIgnoreImportedEntry(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	write("lib/base.soli", `
def base {
    fn val() { 40 }
}
entry standalone base():
`)
	write("lib/a.soli", `
import "./base.soli"
def mod_a(using base;) { fn val() { base:val() + 1 } }
`)
	write("lib/b.soli", `
import "./base.soli"
def mod_b(using base;) { fn val() { base:val() + 2 } }
`)
	mainPath := write("cmd/main.soli", `
import "../lib/a.soli"
import "../lib/b.soli"
def main(using mod_a; using mod_b;) {
    fn : { mod_a:val() + mod_b:val() }
}
entry prod main():
`)

	prog, err := loader.LoadFile(mainPath)
	if err != nil {
		t.Fatalf("LoadFile failed: %v", err)
	}
	entryCount := 0
	for _, d := range prog.Decls {
		if _, ok := d.(*ast.EntryDecl); ok {
			entryCount++
		}
	}
	if entryCount != 1 {
		t.Fatalf("expected exactly 1 root entry, got %d", entryCount)
	}
	if err := checker.Check(prog); err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	rt := eval.New(prog)
	val, err := rt.RunEntry("prod")
	if err != nil {
		t.Fatalf("RunEntry failed: %v", err)
	}
	if val.Display() != "83" {
		t.Fatalf("got %s, want 83", val.Display())
	}
}

func TestLoaderDetectsImportCycle(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "a.soli"), []byte("import \"./b.soli\"\ndef a { fn : { 1 } }\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "b.soli"), []byte("import \"./a.soli\"\ndef b { fn : { 2 } }\n"), 0o644)

	_, err := loader.LoadFile(filepath.Join(dir, "a.soli"))
	if err == nil || !strings.Contains(err.Error(), "import cycle") {
		t.Fatalf("expected import cycle error, got %v", err)
	}
}
