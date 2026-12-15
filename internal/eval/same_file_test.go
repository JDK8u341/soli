package eval_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestSameFileDialogue(t *testing.T) {
	dir := t.TempDir()
	src, other, link := filepath.Join(dir, "input"), filepath.Join(dir, "other"), filepath.Join(dir, "alias")
	for _, path := range []string{src, other} {
		if err := os.WriteFile(path, []byte("identical content"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	test := func(a, b, want string) {
		t.Helper()
		program := fmt.Sprintf(`def done(r){is(r,result.ok): ? host.done(r.value) : host.done("error")}
 entry host.same_file(%q,%q,done)`, filepath.ToSlash(a), filepath.ToSlash(b))
		_, _, _, v, err := runWithConfig(t, program, "", nil)
		if err != nil || v.Display() != want {
			t.Fatalf("same_file(%q,%q): %v %v", a, b, v, err)
		}
	}
	test(src, src, "true")
	test(src, other, "false")
	test(src, link, "false")
	test(link, src, "error")
	if err := os.Link(src, link); err == nil {
		test(src, link, "true")
	}
}
